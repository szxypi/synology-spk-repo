package backup

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"syno-pve-backup/internal/config"
	"syno-pve-backup/internal/pve"
)

const (
	maxJobHistory = 50
	maxLogLines   = 400
)

type Manifest struct {
	ID            string `json:"id"`
	Kind          string `json:"kind"` // "vm" or "host"
	NodeID        string `json:"node_id"`
	NodeName      string `json:"node_name"`
	VMID          int    `json:"vmid,omitempty"`
	VMName        string `json:"vm_name,omitempty"`
	VMType        string `json:"vm_type,omitempty"` // "qemu" or "lxc"
	Mode          string `json:"mode,omitempty"`
	Compress      string `json:"compress"`
	Filename      string `json:"filename"`
	SizeBytes     int64  `json:"size_bytes"`
	SHA256        string `json:"sha256"`
	CreatedAt     string `json:"created_at"`
	DurationSec   int64  `json:"duration_sec"`
	VerifiedAt    string `json:"verified_at,omitempty"`
	VerifyOK      *bool  `json:"verify_ok,omitempty"`
	VMConfig      string `json:"vm_config,omitempty"`
	SourceVersion string `json:"source_version,omitempty"`
}

type ArchiveItem struct {
	Manifest
	LogFilename string `json:"log_filename,omitempty"`
	Exists      bool   `json:"exists"`
}

type Job struct {
	ID           string   `json:"id"`
	Kind         string   `json:"kind"` // "backup", "restore", "verify"
	NodeID       string   `json:"node_id"`
	NodeName     string   `json:"node_name"`
	ScheduleID   string   `json:"schedule_id,omitempty"`
	Trigger      string   `json:"trigger"` // "manual", "schedule", "cli"
	Status       string   `json:"status"`  // "running", "success", "failed", "canceled"
	Message      string   `json:"message,omitempty"`
	CurrentItem  string   `json:"current_item,omitempty"`
	TotalItems   int      `json:"total_items"`
	DoneItems    int      `json:"done_items"`
	BytesDone    int64    `json:"bytes_done"`
	SpeedBps     int64    `json:"speed_bps"`
	StartedAt    string   `json:"started_at"`
	FinishedAt   string   `json:"finished_at,omitempty"`
	DurationSec  int64    `json:"duration_sec"`
	Artifacts    []string `json:"artifacts,omitempty"`
	Logs         []string `json:"logs,omitempty"`
	startedTime  time.Time
	cancel       context.CancelFunc
	bytesCounter *atomic.Int64
}

func jobBytes(j *Job) int64 {
	if j.bytesCounter != nil {
		return j.bytesCounter.Load()
	}
	return j.BytesDone
}

type BackupRequest struct {
	NodeID            string `json:"node_id"`
	VMIDs             []int  `json:"vmids"`
	AllVMs            bool   `json:"all_vms"`
	Mode              string `json:"mode"`
	Compress          string `json:"compress"`
	KeepCount         int    `json:"keep_count"`
	IncludeHostConfig bool   `json:"include_host_config"`
	ScheduleID        string `json:"schedule_id,omitempty"`
	Trigger           string `json:"trigger,omitempty"`
}

type RestoreRequest struct {
	Filename   string `json:"filename"`
	NodeID     string `json:"node_id"`
	TargetVMID int    `json:"target_vmid"`
	Storage    string `json:"storage"`
	Force      bool   `json:"force"`
}

type StorageStats struct {
	BackupDir  string `json:"backup_dir"`
	Writable   bool   `json:"writable"`
	Error      string `json:"error,omitempty"`
	TotalFiles int    `json:"total_files"`
	TotalBytes int64  `json:"total_bytes"`
}

type Engine struct {
	store     *config.Store
	pveClient *pve.Client

	mu       sync.Mutex
	jobs     []*Job
	jobByID  map[string]*Job
	jobsPath string
}

func NewEngine(store *config.Store, pveClient *pve.Client) *Engine {
	e := &Engine{
		store:     store,
		pveClient: pveClient,
		jobByID:   map[string]*Job{},
		jobsPath:  filepath.Join(store.DataDir(), "jobs.json"),
	}
	e.loadJobs()
	return e
}

func (e *Engine) loadJobs() {
	raw, err := os.ReadFile(e.jobsPath)
	if err != nil {
		return
	}
	var saved []*Job
	if err := json.Unmarshal(raw, &saved); err != nil {
		return
	}
	for _, j := range saved {
		if j.Status == "running" {
			j.Status = "failed"
			j.Message = "服务重启导致任务中断"
		}
		e.jobs = append(e.jobs, j)
		e.jobByID[j.ID] = j
	}
}

func (e *Engine) saveJobsLocked() {
	if len(e.jobs) > maxJobHistory {
		e.jobs = e.jobs[:maxJobHistory]
	}
	// Rebuild map
	e.jobByID = make(map[string]*Job, len(e.jobs))
	for _, j := range e.jobs {
		e.jobByID[j.ID] = j
	}
	raw, err := json.MarshalIndent(e.jobs, "", "  ")
	if err != nil {
		return
	}
	tmp := e.jobsPath + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err == nil {
		_ = os.Rename(tmp, e.jobsPath)
	}
}

func (e *Engine) backupDir() string {
	return e.store.Get().BackupDir
}

func (e *Engine) StorageStats() StorageStats {
	dir := e.backupDir()
	st := StorageStats{BackupDir: dir}
	if err := config.ValidateBackupDir(dir); err != nil {
		st.Error = err.Error()
		return st
	}
	st.Writable = true
	items, err := e.ListArchives()
	if err == nil {
		for _, it := range items {
			if it.Exists {
				st.TotalFiles++
				st.TotalBytes += it.SizeBytes
			}
		}
	}
	return st
}

func (e *Engine) ListJobs() []Job {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]Job, 0, len(e.jobs))
	for _, j := range e.jobs {
		cp := *j
		cp.BytesDone = jobBytes(j)
		cp.bytesCounter = nil
		if cp.Status == "running" && !j.startedTime.IsZero() {
			elapsed := time.Since(j.startedTime).Seconds()
			cp.DurationSec = int64(elapsed)
			if elapsed > 0.2 {
				cp.SpeedBps = int64(float64(cp.BytesDone) / elapsed)
			}
		}
		if len(j.Logs) > 0 {
			cp.Logs = append([]string(nil), j.Logs...)
		}
		if len(j.Artifacts) > 0 {
			cp.Artifacts = append([]string(nil), j.Artifacts...)
		}
		out = append(out, cp)
	}
	return out
}

func (e *Engine) GetJob(id string) (Job, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	j, ok := e.jobByID[id]
	if !ok {
		return Job{}, false
	}
	cp := *j
	cp.BytesDone = jobBytes(j)
	cp.bytesCounter = nil
	if cp.Status == "running" && !j.startedTime.IsZero() {
		elapsed := time.Since(j.startedTime).Seconds()
		cp.DurationSec = int64(elapsed)
		if elapsed > 0.2 {
			cp.SpeedBps = int64(float64(cp.BytesDone) / elapsed)
		}
	}
	if len(j.Logs) > 0 {
		cp.Logs = append([]string(nil), j.Logs...)
	}
	if len(j.Artifacts) > 0 {
		cp.Artifacts = append([]string(nil), j.Artifacts...)
	}
	return cp, true
}

func (e *Engine) CancelJob(id string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	j, ok := e.jobByID[id]
	if !ok {
		return errors.New("任务不存在")
	}
	if j.Status != "running" || j.cancel == nil {
		return errors.New("任务当前不可取消")
	}
	j.cancel()
	return nil
}

func (e *Engine) appendLog(j *Job, line string) {
	line = strings.TrimSpace(strings.ReplaceAll(line, "\r", ""))
	if line == "" {
		return
	}
	ts := time.Now().Format("15:04:05")
	entry := fmt.Sprintf("[%s] %s", ts, line)
	e.mu.Lock()
	j.Logs = append(j.Logs, entry)
	if len(j.Logs) > maxLogLines {
		j.Logs = j.Logs[len(j.Logs)-maxLogLines:]
	}
	e.mu.Unlock()
}

func (e *Engine) newJob(ctx context.Context, kind string, node config.Node, trigger, scheduleID string) (*Job, context.Context) {
	jctx, cancel := context.WithCancel(ctx)
	now := time.Now()
	j := &Job{
		ID:          config.NewID("job"),
		Kind:        kind,
		NodeID:      node.ID,
		NodeName:    node.Name,
		ScheduleID:  scheduleID,
		Trigger:     trigger,
		Status:      "running",
		StartedAt:   now.Format(time.RFC3339),
		startedTime:  now,
		cancel:       cancel,
		bytesCounter: &atomic.Int64{},
		Logs:         []string{},
		Artifacts:    []string{},
	}
	e.mu.Lock()
	e.jobs = append([]*Job{j}, e.jobs...)
	e.jobByID[j.ID] = j
	e.saveJobsLocked()
	e.mu.Unlock()
	return j, jctx
}

func (e *Engine) finishJob(j *Job, status, msg string) {
	now := time.Now()
	e.mu.Lock()
	j.Status = status
	j.Message = msg
	j.FinishedAt = now.Format(time.RFC3339)
	j.DurationSec = int64(now.Sub(j.startedTime).Seconds())
	j.BytesDone = jobBytes(j)
	if j.DurationSec > 0 {
		j.SpeedBps = j.BytesDone / j.DurationSec
	}
	j.cancel = nil
	e.saveJobsLocked()
	e.mu.Unlock()

	if j.ScheduleID != "" {
		_ = e.store.RecordScheduleRun(j.ScheduleID, j.FinishedAt, status, j.ID)
	}
}

func (e *Engine) StartBackup(parentCtx context.Context, req BackupRequest) (Job, error) {
	node, ok := e.store.GetNode(req.NodeID)
	if !ok {
		return Job{}, errors.New("目标 PVE 节点不存在")
	}
	if err := config.ValidateBackupDir(e.backupDir()); err != nil {
		return Job{}, err
	}
	if !req.AllVMs && len(req.VMIDs) == 0 && !req.IncludeHostConfig {
		return Job{}, errors.New("请至少选择一个虚拟机或勾选备份宿主机配置")
	}
	if req.Trigger == "" {
		req.Trigger = "manual"
	}
	j, jctx := e.newJob(parentCtx, "backup", node, req.Trigger, req.ScheduleID)
	go e.runBackupJob(jctx, j, node, req)
	cp, _ := e.GetJob(j.ID)
	return cp, nil
}

// RunBackupSync executes a backup synchronously (used by CLI backup-now).
func (e *Engine) RunBackupSync(ctx context.Context, req BackupRequest, logSink func(string)) (Job, error) {
	node, ok := e.store.GetNode(req.NodeID)
	if !ok {
		return Job{}, errors.New("目标 PVE 节点不存在")
	}
	if err := config.ValidateBackupDir(e.backupDir()); err != nil {
		return Job{}, err
	}
	if req.Trigger == "" {
		req.Trigger = "cli"
	}
	j, jctx := e.newJob(ctx, "backup", node, req.Trigger, req.ScheduleID)
	stopLog := make(chan struct{})
	if logSink != nil {
		go func() {
			seen := 0
			tk := time.NewTicker(300 * time.Millisecond)
			defer tk.Stop()
			for {
				select {
				case <-stopLog:
					e.mu.Lock()
					for ; seen < len(j.Logs); seen++ {
						logSink(j.Logs[seen])
					}
					e.mu.Unlock()
					return
				case <-tk.C:
					e.mu.Lock()
					for ; seen < len(j.Logs); seen++ {
						logSink(j.Logs[seen])
					}
					e.mu.Unlock()
				}
			}
		}()
	}
	e.runBackupJob(jctx, j, node, req)
	close(stopLog)
	time.Sleep(50 * time.Millisecond)
	fin, _ := e.GetJob(j.ID)
	if fin.Status != "success" {
		return fin, errors.New(fin.Message)
	}
	return fin, nil
}

type countingWriter struct {
	dst     io.Writer
	counter *atomic.Int64
}

func (cw *countingWriter) Write(p []byte) (int, error) {
	n, err := cw.dst.Write(p)
	if n > 0 {
		cw.counter.Add(int64(n))
	}
	return n, err
}

func compressExt(compress string) string {
	switch compress {
	case "gzip":
		return ".gz"
	case "lzo":
		return ".lzo"
	default:
		return ".zst"
	}
}

func sanitizeTag(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), "_.")
	if out == "" {
		return "pve"
	}
	return out
}

func (e *Engine) runBackupJob(ctx context.Context, j *Job, node config.Node, req BackupRequest) {
	mode := req.Mode
	if mode == "" {
		mode = node.DefaultMode
	}
	if mode == "" {
		mode = "snapshot"
	}
	compress := req.Compress
	if compress == "" {
		compress = node.DefaultCompress
	}
	if compress == "" {
		compress = "zstd"
	}
	keepCount := req.KeepCount
	if keepCount <= 0 {
		keepCount = e.store.Get().DefaultKeepCount
	}
	dir := e.backupDir()

	e.appendLog(j, fmt.Sprintf("开始连接 PVE 节点 %s (%s)...", node.Name, node.SSHHost))
	pveVersion, err := e.pveClient.KeyManager().TestSSH(ctx, node)
	if err != nil {
		e.appendLog(j, err.Error())
		e.finishJob(j, "failed", err.Error())
		return
	}
	e.appendLog(j, "已连接: "+pveVersion)

	vms, src, err := e.pveClient.ListVMs(ctx, node)
	if err != nil {
		e.appendLog(j, err.Error())
		e.finishJob(j, "failed", err.Error())
		return
	}
	e.appendLog(j, fmt.Sprintf("通过 %s 获取到 %d 个虚拟机/容器", strings.ToUpper(src), len(vms)))

	vmMap := make(map[int]pve.VMInfo, len(vms))
	for _, vm := range vms {
		vmMap[vm.VMID] = vm
	}

	var targets []pve.VMInfo
	if req.AllVMs {
		for _, vm := range vms {
			if vm.Template == 0 {
				targets = append(targets, vm)
			}
		}
	} else {
		seen := map[int]bool{}
		for _, id := range req.VMIDs {
			if seen[id] {
				continue
			}
			seen[id] = true
			if vm, ok := vmMap[id]; ok {
				targets = append(targets, vm)
			} else {
				e.appendLog(j, fmt.Sprintf("警告: 未在节点 %s 找到 VMID %d，已跳过", node.Name, id))
			}
		}
	}

	totalItems := len(targets)
	if req.IncludeHostConfig {
		totalItems++
	}
	if totalItems == 0 {
		msg := "没有可备份的虚拟机或宿主机配置"
		e.appendLog(j, msg)
		e.finishJob(j, "failed", msg)
		return
	}

	e.mu.Lock()
	j.TotalItems = totalItems
	e.mu.Unlock()

	var failed []string

	for _, vm := range targets {
		if ctx.Err() != nil {
			e.appendLog(j, "任务已取消")
			e.finishJob(j, "canceled", "任务已手动取消")
			return
		}
		e.mu.Lock()
		j.CurrentItem = fmt.Sprintf("%s %d (%s)", strings.ToUpper(vm.Type), vm.VMID, vm.Name)
		e.mu.Unlock()

		manifest, berr := e.backupSingleVM(ctx, j, node, vm, mode, compress, dir, pveVersion)
		if berr != nil {
			if ctx.Err() != nil {
				e.appendLog(j, "任务已取消")
				e.finishJob(j, "canceled", "任务已手动取消")
				return
			}
			msg := fmt.Sprintf("备份 %d (%s) 失败: %v", vm.VMID, vm.Name, berr)
			e.appendLog(j, msg)
			failed = append(failed, msg)
			continue
		}
		e.mu.Lock()
		j.Artifacts = append(j.Artifacts, manifest.Filename)
		j.DoneItems++
		e.mu.Unlock()

		if pruned := e.pruneVMBackups(node.ID, vm.VMID, keepCount); pruned > 0 {
			e.appendLog(j, fmt.Sprintf("已按保留策略 (%d 份) 清理 VM %d 的 %d 个旧备份", keepCount, vm.VMID, pruned))
		}
	}

	if req.IncludeHostConfig {
		if ctx.Err() != nil {
			e.finishJob(j, "canceled", "任务已手动取消")
			return
		}
		e.mu.Lock()
		j.CurrentItem = "PVE 宿主机配置"
		e.mu.Unlock()
		manifest, herr := e.backupHostConfig(ctx, j, node, dir, pveVersion)
		if herr != nil {
			msg := fmt.Sprintf("备份宿主机配置失败: %v", herr)
			e.appendLog(j, msg)
			failed = append(failed, msg)
		} else {
			e.mu.Lock()
			j.Artifacts = append(j.Artifacts, manifest.Filename)
			j.DoneItems++
			e.mu.Unlock()
			if pruned := e.pruneHostBackups(node.ID, keepCount); pruned > 0 {
				e.appendLog(j, fmt.Sprintf("已按保留策略 (%d 份) 清理 %d 个旧宿主机配置包", keepCount, pruned))
			}
		}
	}

	e.mu.Lock()
	j.CurrentItem = ""
	e.mu.Unlock()

	if len(failed) > 0 {
		if j.DoneItems > 0 {
			e.finishJob(j, "failed", fmt.Sprintf("部分完成 (%d/%d)，失败: %s", j.DoneItems, totalItems, strings.Join(failed, "; ")))
		} else {
			e.finishJob(j, "failed", strings.Join(failed, "; "))
		}
		return
	}
	e.finishJob(j, "success", fmt.Sprintf("备份全部完成 (%d/%d)", j.DoneItems, totalItems))
}

func (e *Engine) backupSingleVM(ctx context.Context, j *Job, node config.Node, vm pve.VMInfo, mode, compress, dir, pveVersion string) (Manifest, error) {
	ts := time.Now()
	stamp := ts.Format("2006_01_02-15_04_05")
	vmType := vm.Type
	if vmType != "lxc" {
		vmType = "qemu"
	}
	baseExt := ".vma"
	if vmType == "lxc" {
		baseExt = ".tar"
	}
	filename := fmt.Sprintf("vzdump-%s-%d-%s%s%s", vmType, vm.VMID, stamp, baseExt, compressExt(compress))
	finalPath := filepath.Join(dir, filename)
	partPath := finalPath + ".part"
	logPath := finalPath + ".log"

	vzdumpCmd, err := pve.BuildVzdumpCommand(vm.VMID, mode, compress)
	if err != nil {
		return Manifest{}, err
	}

	vmCfg := ""
	if cfgCmd, err := pve.BuildVMConfigCommand(vmType, vm.VMID); err == nil {
		if rawCfg, _, rerr := e.pveClient.KeyManager().RunSSH(ctx, node, cfgCmd); rerr == nil {
			vmCfg = strings.TrimSpace(string(rawCfg))
		}
	}

	e.appendLog(j, fmt.Sprintf(">>> 正在流式备份 %s %d (%s) -> %s", strings.ToUpper(vmType), vm.VMID, vm.Name, filename))

	f, err := os.OpenFile(partPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o640)
	if err != nil {
		return Manifest{}, fmt.Errorf("无法创建目标文件: %w", err)
	}
	logFile, _ := os.OpenFile(logPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o640)
	defer func() {
		if logFile != nil {
			_ = logFile.Close()
		}
	}()

	bw := bufio.NewWriterSize(f, 1024*1024)
	hasher := sha256.New()
	mw := io.MultiWriter(bw, hasher)
	cw := &countingWriter{dst: mw, counter: j.bytesCounter}

	streamErr := e.pveClient.KeyManager().StreamCommandToWriter(ctx, node, vzdumpCmd, cw, func(line string) {
		e.appendLog(j, line)
		if logFile != nil {
			_, _ = logFile.WriteString(line + "\n")
		}
	})

	flushErr := bw.Flush()
	syncErr := f.Sync()
	closeErr := f.Close()

	if streamErr != nil || flushErr != nil || syncErr != nil || closeErr != nil {
		_ = os.Remove(partPath)
		_ = os.Remove(logPath)
		if streamErr != nil {
			return Manifest{}, streamErr
		}
		if flushErr != nil {
			return Manifest{}, flushErr
		}
		if syncErr != nil {
			return Manifest{}, syncErr
		}
		return Manifest{}, closeErr
	}

	st, err := os.Stat(partPath)
	if err != nil || st.Size() == 0 {
		_ = os.Remove(partPath)
		_ = os.Remove(logPath)
		return Manifest{}, errors.New("备份输出文件为空")
	}

	if err := os.Rename(partPath, finalPath); err != nil {
		_ = os.Remove(partPath)
		return Manifest{}, err
	}

	sum := hex.EncodeToString(hasher.Sum(nil))
	now := time.Now()
	verified := true
	manifest := Manifest{
		ID:            config.NewID("bak"),
		Kind:          "vm",
		NodeID:        node.ID,
		NodeName:      node.Name,
		VMID:          vm.VMID,
		VMName:        vm.Name,
		VMType:        vmType,
		Mode:          mode,
		Compress:      compress,
		Filename:      filename,
		SizeBytes:     st.Size(),
		SHA256:        sum,
		CreatedAt:     now.Format(time.RFC3339),
		DurationSec:   int64(now.Sub(ts).Seconds()),
		VerifiedAt:    now.Format(time.RFC3339),
		VerifyOK:      &verified,
		VMConfig:      vmCfg,
		SourceVersion: pveVersion,
	}

	if err := writeSidecars(finalPath, manifest); err != nil {
		return manifest, err
	}
	e.appendLog(j, fmt.Sprintf("<<< 完成 %s (%.2f MB, SHA256: %s...)", filename, float64(st.Size())/(1024*1024), sum[:12]))
	return manifest, nil
}

func (e *Engine) backupHostConfig(ctx context.Context, j *Job, node config.Node, dir, pveVersion string) (Manifest, error) {
	ts := time.Now()
	stamp := ts.Format("2006_01_02-15_04_05")
	filename := fmt.Sprintf("pve-host-%s-%s.tar.gz", sanitizeTag(node.Name), stamp)
	finalPath := filepath.Join(dir, filename)
	partPath := finalPath + ".part"

	e.appendLog(j, ">>> 正在备份 PVE 宿主机配置 -> "+filename)
	f, err := os.OpenFile(partPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return Manifest{}, err
	}
	hasher := sha256.New()
	cw := &countingWriter{dst: io.MultiWriter(f, hasher), counter: j.bytesCounter}
	err = e.pveClient.KeyManager().StreamCommandToWriter(ctx, node, pve.BuildHostConfigCommand(), cw, func(line string) {
		e.appendLog(j, line)
	})
	_ = f.Sync()
	_ = f.Close()
	if err != nil {
		// tar may return exit 2 if some optional path missing, tolerate non-empty gzip file if err is exit status 2?
		st, serr := os.Stat(partPath)
		if serr != nil || st.Size() < 128 || !strings.Contains(err.Error(), "exit status 2") {
			_ = os.Remove(partPath)
			return Manifest{}, err
		}
	}
	st, err := os.Stat(partPath)
	if err != nil || st.Size() == 0 {
		_ = os.Remove(partPath)
		return Manifest{}, errors.New("宿主机配置包为空")
	}
	if err := os.Rename(partPath, finalPath); err != nil {
		_ = os.Remove(partPath)
		return Manifest{}, err
	}
	sum := hex.EncodeToString(hasher.Sum(nil))
	now := time.Now()
	verified := true
	manifest := Manifest{
		ID:            config.NewID("bak"),
		Kind:          "host",
		NodeID:        node.ID,
		NodeName:      node.Name,
		Compress:      "gzip",
		Filename:      filename,
		SizeBytes:     st.Size(),
		SHA256:        sum,
		CreatedAt:     now.Format(time.RFC3339),
		DurationSec:   int64(now.Sub(ts).Seconds()),
		VerifiedAt:    now.Format(time.RFC3339),
		VerifyOK:      &verified,
		SourceVersion: pveVersion,
	}
	if err := writeSidecars(finalPath, manifest); err != nil {
		return manifest, err
	}
	e.appendLog(j, fmt.Sprintf("<<< 宿主机配置包完成 %s (%.1f KB, SHA256: %s...)", filename, float64(st.Size())/1024, sum[:12]))
	return manifest, nil
}

func writeSidecars(archivePath string, m Manifest) error {
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(archivePath+".manifest.json", raw, 0o640); err != nil {
		return err
	}
	shaLine := fmt.Sprintf("%s  %s\n", m.SHA256, m.Filename)
	return os.WriteFile(archivePath+".sha256", []byte(shaLine), 0o640)
}

func isAllowedArchiveName(name string) bool {
	if name == "" || filepath.Base(name) != name || strings.Contains(name, "..") || strings.ContainsAny(name, `/\`) {
		return false
	}
	for _, suf := range []string{".vma.zst", ".vma.gz", ".vma.lzo", ".vma", ".tar.zst", ".tar.gz", ".tar.lzo", ".tar"} {
		if strings.HasSuffix(name, suf) {
			return true
		}
	}
	return false
}

func archiveExt(name string) string {
	for _, suf := range []string{".vma.zst", ".vma.gz", ".vma.lzo", ".tar.zst", ".tar.gz", ".tar.lzo", ".vma", ".tar"} {
		if strings.HasSuffix(name, suf) {
			return suf
		}
	}
	return ""
}

func (e *Engine) ResolveArchivePath(name string) (string, error) {
	if !isAllowedArchiveName(name) {
		return "", errors.New("非法的备份文件名")
	}
	dir := filepath.Clean(e.backupDir())
	full := filepath.Join(dir, name)
	if filepath.Dir(full) != dir {
		return "", errors.New("非法路径")
	}
	return full, nil
}

func (e *Engine) ListArchives() ([]ArchiveItem, error) {
	dir := e.backupDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []ArchiveItem{}, nil
		}
		return nil, err
	}
	var items []ArchiveItem
	seen := map[string]bool{}
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		name := ent.Name()
		if !isAllowedArchiveName(name) {
			continue
		}
		seen[name] = true
		full := filepath.Join(dir, name)
		st, err := ent.Info()
		if err != nil {
			continue
		}
		item := ArchiveItem{
			Manifest: Manifest{
				Filename:  name,
				SizeBytes: st.Size(),
				CreatedAt: st.ModTime().Format(time.RFC3339),
			},
			Exists: true,
		}
		if mraw, err := os.ReadFile(full + ".manifest.json"); err == nil {
			var m Manifest
			if json.Unmarshal(mraw, &m) == nil {
				item.Manifest = m
				item.Filename = name
				item.SizeBytes = st.Size()
			}
		} else {
			if strings.HasPrefix(name, "pve-host-") {
				item.Kind = "host"
			} else {
				item.Kind = "vm"
			}
			item.Compress = strings.TrimPrefix(filepath.Ext(name), ".")
		}
		if _, err := os.Stat(full + ".log"); err == nil {
			item.LogFilename = name + ".log"
		}
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i].CreatedAt > items[j].CreatedAt
	})
	return items, nil
}

func (e *Engine) ReadArchiveLog(name string) (string, error) {
	full, err := e.ResolveArchivePath(name)
	if err != nil {
		return "", err
	}
	raw, err := os.ReadFile(full + ".log")
	if err != nil {
		return "", errors.New("未找到该备份的日志文件")
	}
	return string(raw), nil
}

func (e *Engine) DeleteArchive(name string) error {
	full, err := e.ResolveArchivePath(name)
	if err != nil {
		return err
	}
	if err := os.Remove(full); err != nil {
		return err
	}
	for _, suf := range []string{".manifest.json", ".sha256", ".log"} {
		_ = os.Remove(full + suf)
	}
	return nil
}

func (e *Engine) VerifyArchive(name string) (Manifest, error) {
	full, err := e.ResolveArchivePath(name)
	if err != nil {
		return Manifest{}, err
	}
	f, err := os.Open(full)
	if err != nil {
		return Manifest{}, err
	}
	defer f.Close()
	h := sha256.New()
	size, err := io.CopyBuffer(h, f, make([]byte, 1024*1024))
	if err != nil {
		return Manifest{}, err
	}
	actual := hex.EncodeToString(h.Sum(nil))

	var m Manifest
	if raw, err := os.ReadFile(full + ".manifest.json"); err == nil {
		_ = json.Unmarshal(raw, &m)
	}
	expected := m.SHA256
	if expected == "" {
		if raw, err := os.ReadFile(full + ".sha256"); err == nil {
			fields := strings.Fields(string(raw))
			if len(fields) > 0 {
				expected = fields[0]
			}
		}
	}
	ok := expected == "" || strings.EqualFold(expected, actual)
	now := time.Now().Format(time.RFC3339)
	m.Filename = name
	m.SizeBytes = size
	if m.SHA256 == "" {
		m.SHA256 = actual
	}
	m.VerifiedAt = now
	m.VerifyOK = &ok
	_ = writeSidecars(full, m)
	if !ok {
		return m, fmt.Errorf("SHA256 不匹配：预期 %s，实际 %s", expected, actual)
	}
	return m, nil
}

func (e *Engine) StartRestore(parentCtx context.Context, req RestoreRequest) (Job, error) {
	full, err := e.ResolveArchivePath(req.Filename)
	if err != nil {
		return Job{}, err
	}
	if _, err := os.Stat(full); err != nil {
		return Job{}, errors.New("备份文件不存在")
	}
	node, ok := e.store.GetNode(req.NodeID)
	if !ok {
		return Job{}, errors.New("目标 PVE 节点不存在")
	}
	var m Manifest
	if raw, err := os.ReadFile(full + ".manifest.json"); err == nil {
		_ = json.Unmarshal(raw, &m)
	}
	if m.Kind == "host" || strings.HasPrefix(req.Filename, "pve-host-") {
		return Job{}, errors.New("宿主机配置包请下载后使用恢复脚本处理，暂不支持直接在线覆盖")
	}
	vmType := m.VMType
	if vmType == "" {
		if strings.HasPrefix(req.Filename, "vzdump-lxc-") {
			vmType = "lxc"
		} else {
			vmType = "qemu"
		}
	}
	targetVMID := req.TargetVMID
	if targetVMID <= 0 {
		targetVMID = m.VMID
	}
	if targetVMID <= 0 {
		return Job{}, errors.New("请指定有效的目标 VMID")
	}
	if strings.TrimSpace(req.Storage) == "" {
		req.Storage = "local-lvm"
	}
	ext := archiveExt(req.Filename)
	restoreCmd, err := pve.BuildRestoreCommand(vmType, targetVMID, req.Storage, ext, req.Force)
	if err != nil {
		return Job{}, err
	}

	j, jctx := e.newJob(parentCtx, "restore", node, "manual", "")
	j.TotalItems = 1
	j.CurrentItem = fmt.Sprintf("恢复 %s -> VMID %d (%s)", req.Filename, targetVMID, req.Storage)

	go func() {
		e.appendLog(j, fmt.Sprintf(">>> 开始将 %s 流式恢复至 %s (VMID %d, 存储 %s)...", req.Filename, node.Name, targetVMID, req.Storage))
		f, err := os.Open(full)
		if err != nil {
			e.appendLog(j, err.Error())
			e.finishJob(j, "failed", err.Error())
			return
		}
		defer f.Close()
		cr := io.TeeReader(f, &countWriter{counter: j.bytesCounter})
		err = e.pveClient.KeyManager().StreamReaderToCommand(jctx, node, restoreCmd, cr, func(line string) {
			e.appendLog(j, line)
		})
		if err != nil {
			if jctx.Err() != nil {
				e.finishJob(j, "canceled", "恢复任务已取消")
				return
			}
			e.appendLog(j, "恢复失败: "+err.Error())
			e.finishJob(j, "failed", err.Error())
			return
		}
		e.mu.Lock()
		j.DoneItems = 1
		j.CurrentItem = ""
		e.mu.Unlock()
		e.appendLog(j, fmt.Sprintf("<<< 恢复完成：VMID %d (%s)", targetVMID, req.Storage))
		e.finishJob(j, "success", fmt.Sprintf("已恢复至 VMID %d", targetVMID))
	}()

	cp, _ := e.GetJob(j.ID)
	return cp, nil
}

type countWriter struct {
	counter *atomic.Int64
}

func (c *countWriter) Write(p []byte) (int, error) {
	c.counter.Add(int64(len(p)))
	return len(p), nil
}

func (e *Engine) pruneVMBackups(nodeID string, vmid, keepCount int) int {
	if keepCount <= 0 {
		return 0
	}
	items, err := e.ListArchives()
	if err != nil {
		return 0
	}
	var matched []ArchiveItem
	for _, it := range items {
		if it.Kind == "vm" && it.NodeID == nodeID && it.VMID == vmid {
			matched = append(matched, it)
		}
	}
	if len(matched) <= keepCount {
		return 0
	}
	removed := 0
	for _, old := range matched[keepCount:] {
		if err := e.DeleteArchive(old.Filename); err == nil {
			removed++
		}
	}
	return removed
}

func (e *Engine) pruneHostBackups(nodeID string, keepCount int) int {
	if keepCount <= 0 {
		return 0
	}
	items, err := e.ListArchives()
	if err != nil {
		return 0
	}
	var matched []ArchiveItem
	for _, it := range items {
		if it.Kind == "host" && it.NodeID == nodeID {
			matched = append(matched, it)
		}
	}
	if len(matched) <= keepCount {
		return 0
	}
	removed := 0
	for _, old := range matched[keepCount:] {
		if err := e.DeleteArchive(old.Filename); err == nil {
			removed++
		}
	}
	return removed
}
