package backup

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"

	"syno-pve-backup/internal/config"
)

type Scheduler struct {
	store  *config.Store
	engine *Engine
	mu     sync.Mutex
	fired  map[string]string
}

func NewScheduler(store *config.Store, engine *Engine) *Scheduler {
	return &Scheduler{
		store:  store,
		engine: engine,
		fired:  map[string]string{},
	}
}

func (s *Scheduler) Run(ctx context.Context) {
	tk := time.NewTicker(30 * time.Second)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tk.C:
			s.tick(ctx, now)
		}
	}
}

func (s *Scheduler) tick(ctx context.Context, now time.Time) {
	cfg := s.store.Get()
	for _, sc := range cfg.Schedules {
		if !sc.Enabled {
			continue
		}
		key, due := ShouldRunSchedule(sc, now)
		if !due {
			continue
		}
		s.mu.Lock()
		if s.fired[sc.ID] == key {
			s.mu.Unlock()
			continue
		}
		s.fired[sc.ID] = key
		s.mu.Unlock()

		log.Printf("[scheduler] triggering schedule %s (%s)", sc.Name, sc.ID)
		_, err := s.engine.StartBackup(ctx, BackupRequest{
			NodeID:            sc.NodeID,
			VMIDs:             sc.VMIDs,
			AllVMs:            sc.AllVMs,
			Mode:              sc.Mode,
			Compress:          sc.Compress,
			KeepCount:         sc.KeepCount,
			IncludeHostConfig: sc.IncludeHostConfig,
			ScheduleID:        sc.ID,
			Trigger:           "schedule",
		})
		if err != nil {
			log.Printf("[scheduler] schedule %s start failed: %v", sc.Name, err)
			_ = s.store.RecordScheduleRun(sc.ID, now.Format(time.RFC3339), "failed", "")
		}
	}
}

func ShouldRunSchedule(sc config.Schedule, now time.Time) (string, bool) {
	if !sc.Enabled {
		return "", false
	}
	var lastRun time.Time
	if sc.LastRunAt != "" {
		if t, err := time.Parse(time.RFC3339, sc.LastRunAt); err == nil {
			lastRun = t.In(now.Location())
		}
	}

	switch sc.Kind {
	case "daily", "weekly":
		if sc.Kind == "weekly" && int(now.Weekday()) != sc.Weekday {
			return "", false
		}
		var hh, mm int
		if n, err := fmt.Sscanf(sc.TimeOfDay, "%d:%d", &hh, &mm); err != nil || n != 2 {
			return "", false
		}
		if now.Hour() != hh || now.Minute() != mm {
			return "", false
		}
		dayKey := now.Format("2006-01-02") + "_" + sc.TimeOfDay
		if !lastRun.IsZero() && lastRun.Format("2006-01-02") == now.Format("2006-01-02") {
			return "", false
		}
		return dayKey, true
	case "interval":
		if sc.IntervalHours <= 0 {
			return "", false
		}
		interval := time.Duration(sc.IntervalHours) * time.Hour
		if !lastRun.IsZero() && now.Sub(lastRun) < interval {
			return "", false
		}
		return now.Format("2006-01-02T15:04"), true
	default:
		return "", false
	}
}
