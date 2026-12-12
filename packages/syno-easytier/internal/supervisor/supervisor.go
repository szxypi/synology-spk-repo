package supervisor

import (
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"syno-easytier/internal/config"
	"syno-easytier/internal/easytier"
)

// ProcessState describes the runtime state of one managed easytier-core process.
type ProcessState struct {
	InstanceID   string             `json:"instance_id"`
	Running      bool               `json:"running"`
	Status       string             `json:"status"` // stopped, starting, running, restarting, error
	PID          int                `json:"pid"`
	StartedAt    *time.Time         `json:"started_at,omitempty"`
	UptimeSec    int64              `json:"uptime_sec"`
	RestartCount int                `json:"restart_count"`
	LastExitCode int                `json:"last_exit_code"`
	LastError    string             `json:"last_error,omitempty"`
	Usage        easytier.ProcUsage `json:"usage"`
}

type managedProc struct {
	mu           sync.Mutex
	id           string
	status       string
	cmd          *exec.Cmd
	pid          int
	startedAt    time.Time
	restartCount int
	lastExitCode int
	lastError    string
	wantRunning  bool
	stopCh       chan struct{}
	doneCh       chan struct{}
}

// Supervisor manages the lifecycle of all configured easytier-core instances.
type Supervisor struct {
	mu     sync.RWMutex
	store  *config.Store
	client *easytier.Client
	procs  map[string]*managedProc
	ctx    context.Context
	cancel context.CancelFunc
}

func New(store *config.Store, client *easytier.Client) *Supervisor {
	ctx, cancel := context.WithCancel(context.Background())
	return &Supervisor{
		store:  store,
		client: client,
		procs:  make(map[string]*managedProc),
		ctx:    ctx,
		cancel: cancel,
	}
}

// StartAutoInstances starts all instances marked auto_start=true on daemon startup.
func (s *Supervisor) StartAutoInstances() {
	list, err := s.store.ListInstances()
	if err != nil {
		log.Printf("supervisor: list instances failed: %v", err)
		return
	}
	for _, inst := range list {
		if inst.AutoStart {
			if err := s.Start(inst.ID); err != nil {
				log.Printf("supervisor: auto-start %s failed: %v", inst.ID, err)
			}
		}
	}
}

// StopAll gracefully stops all running easytier-core child processes.
func (s *Supervisor) StopAll() {
	s.cancel()
	s.mu.RLock()
	ids := make([]string, 0, len(s.procs))
	for id := range s.procs {
		ids = append(ids, id)
	}
	s.mu.RUnlock()

	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Add(1)
		go func(instID string) {
			defer wg.Done()
			_ = s.Stop(instID)
		}(id)
	}
	wg.Wait()
}

func (s *Supervisor) getOrCreate(id string) *managedProc {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.procs[id]
	if !ok {
		p = &managedProc{
			id:     id,
			status: "stopped",
		}
		s.procs[id] = p
	}
	return p
}

// Start validates config and launches easytier-core for the given instance.
func (s *Supervisor) Start(id string) error {
	if _, err := s.store.GetInstance(id); err != nil {
		return err
	}
	tomlContent, err := s.store.ReadInstanceTOML(id)
	if err != nil {
		return fmt.Errorf("读取配置文件失败: %w", err)
	}
	if err := s.client.CheckConfig(context.Background(), tomlContent); err != nil {
		return err
	}

	// Ensure log directory exists (both default instance log dir and configured file_log_dir if writable)
	if err := os.MkdirAll(s.store.InstanceLogDir(id), 0o755); err != nil {
		return fmt.Errorf("创建日志目录失败: %w", err)
	}
	if customLogDir := config.ParseFileLogDir(tomlContent); customLogDir != "" {
		_ = os.MkdirAll(customLogDir, 0o755)
	}

	p := s.getOrCreate(id)
	p.mu.Lock()
	if p.wantRunning && (p.status == "running" || p.status == "starting" || p.status == "restarting") {
		p.mu.Unlock()
		return nil
	}
	p.wantRunning = true
	p.status = "starting"
	p.lastError = ""
	p.restartCount = 0
	stopCh := make(chan struct{})
	doneCh := make(chan struct{})
	p.stopCh = stopCh
	p.doneCh = doneCh
	p.mu.Unlock()

	go s.runLoop(p, stopCh, doneCh)

	// Wait briefly to confirm immediate startup failure vs success
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		p.mu.Lock()
		st := p.status
		lastErr := p.lastError
		pid := p.pid
		p.mu.Unlock()
		if st == "running" && pid > 0 {
			return nil
		}
		if st == "error" || st == "stopped" {
			if lastErr != "" {
				return fmt.Errorf("启动失败: %s", lastErr)
			}
			return fmt.Errorf("进程启动后立即退出")
		}
		time.Sleep(100 * time.Millisecond)
	}
	return nil
}

// Stop terminates a running instance and waits for exit.
func (s *Supervisor) Stop(id string) error {
	s.mu.RLock()
	p, ok := s.procs[id]
	s.mu.RUnlock()
	if !ok {
		return nil
	}

	p.mu.Lock()
	if !p.wantRunning && p.pid == 0 {
		p.status = "stopped"
		p.mu.Unlock()
		return nil
	}
	p.wantRunning = false
	stopCh := p.stopCh
	doneCh := p.doneCh
	cmd := p.cmd
	p.mu.Unlock()

	if stopCh != nil {
		select {
		case <-stopCh:
		default:
			close(stopCh)
		}
	}

	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Signal(syscall.SIGTERM)
	}

	if doneCh != nil {
		select {
		case <-doneCh:
		case <-time.After(8 * time.Second):
			p.mu.Lock()
			if p.cmd != nil && p.cmd.Process != nil {
				_ = p.cmd.Process.Kill()
			}
			p.mu.Unlock()
			select {
			case <-doneCh:
			case <-time.After(2 * time.Second):
			}
		}
	}
	return nil
}

// Restart stops then starts the given instance.
func (s *Supervisor) Restart(id string) error {
	if err := s.Stop(id); err != nil {
		return err
	}
	time.Sleep(250 * time.Millisecond)
	return s.Start(id)
}

// Remove stops and forgets an instance from supervisor state.
func (s *Supervisor) Remove(id string) error {
	_ = s.Stop(id)
	s.mu.Lock()
	delete(s.procs, id)
	s.mu.Unlock()
	return nil
}

// State returns the live process state for one instance.
func (s *Supervisor) State(id string) ProcessState {
	s.mu.RLock()
	p, ok := s.procs[id]
	s.mu.RUnlock()
	if !ok {
		return ProcessState{
			InstanceID: id,
			Running:    false,
			Status:     "stopped",
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	running := p.status == "running" && p.pid > 0
	st := ProcessState{
		InstanceID:   id,
		Running:      running,
		Status:       p.status,
		PID:          p.pid,
		RestartCount: p.restartCount,
		LastExitCode: p.lastExitCode,
		LastError:    p.lastError,
	}
	if running && !p.startedAt.IsZero() {
		t := p.startedAt
		st.StartedAt = &t
		st.UptimeSec = int64(time.Since(p.startedAt).Seconds())
		st.Usage = easytier.ReadProcUsage(p.pid)
	}
	return st
}

func (s *Supervisor) runLoop(p *managedProc, stopCh, doneCh chan struct{}) {
	defer func() {
		p.mu.Lock()
		p.cmd = nil
		p.pid = 0
		if !p.wantRunning {
			p.status = "stopped"
		}
		p.mu.Unlock()
		close(doneCh)
	}()

	backoff := 2 * time.Second
	for {
		select {
		case <-stopCh:
			return
		case <-s.ctx.Done():
			return
		default:
		}

		cfgPath := s.store.InstanceConfigPath(p.id)
		consoleLogPath := s.store.InstanceConsoleLogPath(p.id)
		rotateIfLarge(consoleLogPath, 10*1024*1024)

		logFile, err := os.OpenFile(consoleLogPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			p.mu.Lock()
			p.status = "error"
			p.lastError = fmt.Sprintf("无法打开日志文件: %v", err)
			p.wantRunning = false
			p.mu.Unlock()
			return
		}
		_, _ = fmt.Fprintf(logFile, "\n[%s] === Starting easytier-core (-c %s) ===\n",
			time.Now().Format("2006-01-02 15:04:05"), cfgPath)

		cmd := exec.Command(s.client.CoreBin, "-c", cfgPath)
		cmd.Stdout = logFile
		cmd.Stderr = logFile
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

		if err := cmd.Start(); err != nil {
			_ = logFile.Close()
			p.mu.Lock()
			p.status = "error"
			p.lastError = fmt.Sprintf("启动进程失败: %v", err)
			p.wantRunning = false
			p.mu.Unlock()
			return
		}

		startTime := time.Now()
		p.mu.Lock()
		p.cmd = cmd
		p.pid = cmd.Process.Pid
		p.startedAt = startTime
		p.status = "running"
		p.lastError = ""
		p.mu.Unlock()

		log.Printf("supervisor: started easytier-core instance=%s pid=%d", p.id, cmd.Process.Pid)

		waitErr := cmd.Wait()
		_ = logFile.Close()

		exitCode := 0
		if waitErr != nil {
			if ee, ok := waitErr.(*exec.ExitError); ok {
				exitCode = ee.ExitCode()
			} else {
				exitCode = -1
			}
		}

		p.mu.Lock()
		p.cmd = nil
		p.pid = 0
		p.lastExitCode = exitCode
		want := p.wantRunning
		p.mu.Unlock()

		select {
		case <-stopCh:
			return
		case <-s.ctx.Done():
			return
		default:
		}

		if !want {
			return
		}

		// Unexpected exit: check if it ran long enough to reset backoff
		ranFor := time.Since(startTime)
		if ranFor > 30*time.Second {
			backoff = 2 * time.Second
		}

		tailErr := ReadLastNonEmptyLine(consoleLogPath)
		p.mu.Lock()
		p.restartCount++
		p.lastError = fmt.Sprintf("进程异常退出 (exit=%d): %s", exitCode, tailErr)
		if ranFor < 3*time.Second && p.restartCount >= 3 {
			// Avoid tight crash loop on broken config/port conflict
			p.status = "error"
			p.wantRunning = false
			p.mu.Unlock()
			log.Printf("supervisor: instance=%s crashed %d times rapidly, stopping auto-restart", p.id, p.restartCount)
			return
		}
		p.status = "restarting"
		p.mu.Unlock()

		log.Printf("supervisor: instance=%s exited (code=%d), restarting in %v", p.id, exitCode, backoff)
		timer := time.NewTimer(backoff)
		select {
		case <-stopCh:
			timer.Stop()
			return
		case <-s.ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		if backoff < 30*time.Second {
			backoff *= 2
			if backoff > 30*time.Second {
				backoff = 30 * time.Second
			}
		}
	}
}

func rotateIfLarge(path string, maxBytes int64) {
	info, err := os.Stat(path)
	if err != nil || info.Size() < maxBytes {
		return
	}
	_ = os.Rename(path, path+".1")
}

// LogFileInfo describes a viewable log file for an instance.
type LogFileInfo struct {
	Name    string    `json:"name"`
	Path    string    `json:"path"`
	Size    int64     `json:"size"`
	ModTime time.Time `json:"mod_time"`
}

// ListLogFiles returns console.log plus any EasyTier rotating file logs for an instance.
func (s *Supervisor) ListLogFiles(id string) []LogFileInfo {
	dirs := []string{s.store.InstanceLogDir(id)}
	if raw, err := s.store.ReadInstanceTOML(id); err == nil {
		if custom := config.ParseFileLogDir(raw); custom != "" && custom != dirs[0] {
			dirs = append(dirs, custom)
		}
	}

	seen := map[string]bool{}
	var out []LogFileInfo
	for _, d := range dirs {
		entries, err := os.ReadDir(d)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			full := filepath.Join(d, e.Name())
			if seen[full] {
				continue
			}
			info, err := e.Info()
			if err != nil {
				continue
			}
			seen[full] = true
			out = append(out, LogFileInfo{
				Name:    e.Name(),
				Path:    full,
				Size:    info.Size(),
				ModTime: info.ModTime().UTC(),
			})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].ModTime.After(out[j].ModTime)
	})
	return out
}

// ReadLogTail reads the last N lines of a whitelisted log file belonging to an instance.
func (s *Supervisor) ReadLogTail(id, fileName string, maxLines int) (string, string, error) {
	if maxLines <= 0 {
		maxLines = 200
	}
	if maxLines > 2000 {
		maxLines = 2000
	}
	files := s.ListLogFiles(id)
	if len(files) == 0 {
		return "", "", nil
	}
	target := files[0]
	if fileName != "" {
		found := false
		for _, f := range files {
			if f.Name == fileName {
				target = f
				found = true
				break
			}
		}
		if !found {
			return "", "", fmt.Errorf("未找到日志文件 %q", fileName)
		}
	}
	content, err := tailFile(target.Path, maxLines, 512*1024)
	return target.Name, content, err
}

func ReadLastNonEmptyLine(path string) string {
	txt, err := tailFile(path, 15, 16*1024)
	if err != nil {
		return ""
	}
	lines := strings.Split(txt, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line != "" && !strings.HasPrefix(line, "===") {
			if len(line) > 220 {
				return line[:220] + "..."
			}
			return line
		}
	}
	return ""
}

func tailFile(path string, maxLines int, maxBytes int64) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	size := info.Size()
	start := int64(0)
	if size > maxBytes {
		start = size - maxBytes
	}
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		return "", err
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return "", err
	}
	text := string(data)
	if start > 0 {
		if idx := strings.IndexByte(text, '\n'); idx >= 0 {
			text = text[idx+1:]
		}
	}
	lines := strings.Split(text, "\n")
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return strings.Join(lines, "\n"), nil
}
