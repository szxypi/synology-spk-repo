package scheduler

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"syno-docker-updater/internal/config"
	"syno-docker-updater/internal/cron"
	"syno-docker-updater/internal/executor"
	"syno-docker-updater/internal/notify"
)

type JobRequest struct {
	ID         string
	Trigger    string // manual | schedule
	Action     string // check | update
	TargetType string // compose | container
	TargetName string
	ForcePull  bool
}

type ActiveJob struct {
	ID         string    `json:"id"`
	Trigger    string    `json:"trigger"`
	Action     string    `json:"action"`
	TargetKey  string    `json:"target_key"`
	TargetType string    `json:"target_type"`
	TargetName string    `json:"target_name"`
	StartedAt  time.Time `json:"started_at"`
}

type Scheduler struct {
	store *config.Store
	exec  executor.Executor

	queue  chan JobRequest
	mu     sync.Mutex
	active map[string]ActiveJob // targetKey -> ActiveJob
	queued map[string]bool
}

func New(store *config.Store, exec executor.Executor) *Scheduler {
	return &Scheduler{
		store:  store,
		exec:   exec,
		queue:  make(chan JobRequest, 128),
		active: map[string]ActiveJob{},
		queued: map[string]bool{},
	}
}

func (s *Scheduler) Start(ctx context.Context) {
	go s.worker(ctx)
	go s.ticker(ctx)
}

func (s *Scheduler) ActiveJobs() []ActiveJob {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]ActiveJob, 0, len(s.active))
	for _, j := range s.active {
		out = append(out, j)
	}
	return out
}

func (s *Scheduler) Location() *time.Location {
	cfg := s.store.GetConfig()
	if cfg.Timezone != "" {
		if loc, err := time.LoadLocation(cfg.Timezone); err == nil {
			return loc
		}
	}
	return time.Local
}

func (s *Scheduler) EnqueueTarget(trigger, action, targetType, targetName string, forcePull bool) (string, error) {
	if targetType != "compose" && targetType != "container" {
		return "", fmt.Errorf("无效目标类型: %s", targetType)
	}
	if action != "check" && action != "update" {
		return "", fmt.Errorf("无效动作: %s", action)
	}
	key := targetType + ":" + targetName
	s.mu.Lock()
	if s.queued[key] {
		s.mu.Unlock()
		return "", fmt.Errorf("目标 %s 已在任务队列中", key)
	}
	id := newID()
	s.queued[key] = true
	s.mu.Unlock()

	req := JobRequest{
		ID:         id,
		Trigger:    trigger,
		Action:     action,
		TargetType: targetType,
		TargetName: targetName,
		ForcePull:  forcePull,
	}
	select {
	case s.queue <- req:
		return id, nil
	default:
		s.mu.Lock()
		delete(s.queued, key)
		s.mu.Unlock()
		return "", fmt.Errorf("任务队列已满，请稍后再试")
	}
}

func (s *Scheduler) EnqueueGroup(ctx context.Context, trigger, action, groupID string, forcePull bool) ([]string, error) {
	cfg := s.store.GetConfig()
	var grp *config.CustomGroup
	for i := range cfg.Groups {
		if cfg.Groups[i].ID == groupID {
			grp = &cfg.Groups[i]
			break
		}
	}
	if grp == nil {
		return nil, fmt.Errorf("未找到分组: %s", groupID)
	}
	memberSet := map[string]bool{}
	for _, m := range grp.Members {
		memberSet[m] = true
	}
	for k, tc := range cfg.Targets {
		if tc != nil && tc.GroupID == groupID {
			memberSet[k] = true
		}
	}
	var ids []string
	for key := range memberSet {
		tt, tn, ok := splitTargetKey(key)
		if !ok {
			continue
		}
		if id, err := s.EnqueueTarget(trigger, action, tt, tn, forcePull); err == nil {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

func (s *Scheduler) EnqueueAll(ctx context.Context, trigger, action string, onlyType string) ([]string, error) {
	cfg := s.store.GetConfig()
	inv, err := s.exec.Discover(ctx, cfg.Scan.ComposeDirs, cfg.Scan.IncludeStopped)
	if err != nil {
		return nil, err
	}
	var ids []string
	if onlyType == "" || onlyType == "compose" {
		for _, p := range inv.ComposeProjects {
			if p.RunningCount == 0 && !cfg.Scan.IncludeStopped {
				continue
			}
			if len(p.Containers) == 0 {
				continue
			}
			if id, err := s.EnqueueTarget(trigger, action, "compose", p.Name, false); err == nil {
				ids = append(ids, id)
			}
		}
	}
	if onlyType == "" || onlyType == "container" {
		for _, c := range inv.StandaloneContainers {
			if c.State != "running" && !cfg.Scan.IncludeStopped {
				continue
			}
			if id, err := s.EnqueueTarget(trigger, action, "container", c.Name, false); err == nil {
				ids = append(ids, id)
			}
		}
	}
	return ids, nil
}

func (s *Scheduler) ticker(ctx context.Context) {
	// Align to the start of the next minute
	now := time.Now()
	nextMin := now.Truncate(time.Minute).Add(time.Minute)
	select {
	case <-ctx.Done():
		return
	case <-time.After(time.Until(nextMin)):
	}

	s.evaluateSchedules(ctx)
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.evaluateSchedules(ctx)
		}
	}
}

func (s *Scheduler) evaluateSchedules(ctx context.Context) {
	cfg := s.store.GetConfig()
	loc := s.Location()
	now := time.Now().In(loc)

	inv, err := s.exec.Discover(ctx, cfg.Scan.ComposeDirs, false)
	if err != nil {
		return
	}

	checkAndQueue := func(targetType, targetName string) {
		key := targetType + ":" + targetName
		eff := config.ResolveEffectivePolicy(&cfg, key)
		if !eff.Policy.Enabled {
			return
		}
		lastRun := s.store.GetLastRun(key)
		if !cron.IsDue(eff.Policy, now, lastRun.In(loc)) {
			return
		}
		action := "update"
		if eff.Policy.Mode == "check_only" {
			action = "check"
		}
		s.store.SetLastRun(key, now)
		if _, err := s.EnqueueTarget("schedule", action, targetType, targetName, false); err != nil {
			log.Printf("[scheduler] enqueue %s skipped: %v", key, err)
		} else {
			log.Printf("[scheduler] triggered %s %s (source=%s)", action, key, eff.Source)
		}
	}

	for _, p := range inv.ComposeProjects {
		if p.RunningCount > 0 {
			checkAndQueue("compose", p.Name)
		}
	}
	for _, c := range inv.StandaloneContainers {
		if c.State == "running" {
			checkAndQueue("container", c.Name)
		}
	}
}

func (s *Scheduler) worker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case job := <-s.queue:
			s.runJob(ctx, job)
		}
	}
}

func (s *Scheduler) runJob(ctx context.Context, job JobRequest) {
	key := job.TargetType + ":" + job.TargetName
	started := time.Now()

	s.mu.Lock()
	s.active[key] = ActiveJob{
		ID:         job.ID,
		Trigger:    job.Trigger,
		Action:     job.Action,
		TargetKey:  key,
		TargetType: job.TargetType,
		TargetName: job.TargetName,
		StartedAt:  started,
	}
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.active, key)
		delete(s.queued, key)
		s.mu.Unlock()
	}()

	cfg := s.store.GetConfig()
	eff := config.ResolveEffectivePolicy(&cfg, key)
	var excluded []string
	if tc, ok := cfg.Targets[key]; ok && tc != nil {
		excluded = tc.ExcludedServices
	}

	entry := config.HistoryEntry{
		ID:         job.ID,
		Trigger:    job.Trigger,
		Action:     job.Action,
		TargetKey:  key,
		TargetType: job.TargetType,
		TargetName: job.TargetName,
		Status:     "running",
		StartedAt:  started,
		Summary:    "正在执行...",
	}
	s.store.AddOrUpdateHistory(entry)

	opts := executor.UpdateOptions{
		UseSynoStop:       eff.UseSynoStop,
		AutoRollback:      eff.AutoRollback,
		AutoPruneOldImage: eff.AutoPruneOldImage,
		SkipPinnedTags:    eff.SkipPinnedTags,
		HealthWaitSeconds: eff.HealthWaitSeconds,
		ExcludedServices:  excluded,
		ForcePull:         job.ForcePull,
		ProxyConfig:       cfg.Proxy,
		ComposeDirs:       cfg.Scan.ComposeDirs,
	}

	var (
		res *executor.UpdateResult
		err error
	)
	if job.Action == "update" {
		res, err = s.exec.UpdateTarget(ctx, job.TargetType, job.TargetName, opts)
	} else {
		res, err = s.exec.CheckTarget(ctx, job.TargetType, job.TargetName, opts)
	}

	finished := time.Now()
	entry.FinishedAt = &finished
	entry.DurationMs = finished.Sub(started).Milliseconds()

	if err != nil {
		entry.Status = "failed"
		entry.Error = err.Error()
		entry.Summary = "执行异常: " + err.Error()
	} else {
		entry.Status = res.Status
		entry.Summary = res.Summary
		entry.Items = res.Items
		entry.Logs = res.Logs
		entry.SynoStopUsed = res.SynoStopUsed
		entry.RolledBack = res.RolledBack
		entry.Error = res.Error

		for _, it := range res.Items {
			st := config.CheckStatus{
				ContainerName: it.ContainerName,
				TargetKey:     key,
				Image:         it.Image,
				LocalDigest:   it.OldImageID,
				RemoteDigest:  it.RemoteDigest,
				UpdateAvail:   it.Status == "available",
				PinnedSkipped: it.Status == "skipped" && strings.Contains(it.Message, "固定版本"),
				CheckedAt:     finished,
			}
			if it.Status == "updated" {
				st.UpdateAvail = false
				st.LocalDigest = it.NewImageID
			}
			if it.Status == "failed" {
				st.Error = it.Message
			}
			s.store.SetCheckStatus(st)
		}
	}

	s.store.AddOrUpdateHistory(entry)
	s.store.SetLastRun(key, finished)

	// Send notifications for meaningful outcomes
	if entry.Status == "updated" || entry.Status == "failed" || entry.Status == "rolled_back" || entry.Status == "available" {
		title := fmt.Sprintf("[群晖Docker更新] %s: %s", entry.TargetName, statusTextCN(entry.Status))
		var lines []string
		lines = append(lines, fmt.Sprintf("目标: %s (%s)", entry.TargetName, entry.TargetType))
		lines = append(lines, fmt.Sprintf("结果: %s", entry.Summary))
		if entry.SynoStopUsed {
			lines = append(lines, "停机方式: 群晖原生 synowebapi（零误报）")
		}
		for _, it := range entry.Items {
			if it.Status == "updated" || it.Status == "failed" || it.Status == "rolled_back" || it.Status == "available" {
				lines = append(lines, fmt.Sprintf("- %s (%s): %s", it.ContainerName, it.Image, it.Message))
			}
		}
		errs := notify.Dispatch(ctx, cfg.Notifications, notify.Event{
			Type:    entry.Status,
			Title:   title,
			Body:    strings.Join(lines, "\n"),
			Entry:   &entry,
			Created: finished,
		})
		if len(errs) > 0 {
			log.Printf("[notify] errors: %s", strings.Join(errs, "; "))
		}
	}
}

func statusTextCN(st string) string {
	switch st {
	case "updated":
		return "已更新"
	case "available":
		return "发现新版本"
	case "rolled_back":
		return "更新失败已自动回滚"
	case "failed":
		return "更新失败"
	default:
		return st
	}
}

func splitTargetKey(key string) (string, string, bool) {
	idx := strings.Index(key, ":")
	if idx <= 0 || idx >= len(key)-1 {
		return "", "", false
	}
	return key[:idx], key[idx+1:], true
}

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
