package supervisor

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"syno-dbx/internal/config"
)

const (
	maxLogLines    = 600
	maxLogFileSize = 10 * 1024 * 1024
)

// ProcessStatus describes the live status of the managed dbx-web-bin process.
type ProcessStatus struct {
	Running        bool       `json:"running"`
	Status         string     `json:"status"` // stopped | starting | running | restarting | error
	PID            int        `json:"pid"`
	Port           int        `json:"port"`
	BindAddr       string     `json:"bind_addr"`
	BasePath       string     `json:"base_path"`
	Healthy        bool       `json:"healthy"`
	LatencyMS      int64      `json:"latency_ms"`
	LastProbeError string     `json:"last_probe_error,omitempty"`
	RSSMB          float64    `json:"rss_mb"`
	OpenFDs        int        `json:"open_fds"`
	StartedAt      *time.Time `json:"started_at,omitempty"`
	UptimeSec      int64      `json:"uptime_sec"`
	RestartCount   int        `json:"restart_count"`
	LastExitCode   int        `json:"last_exit_code"`
	LastError      string     `json:"last_error,omitempty"`
	BinPath        string     `json:"bin_path"`
	BinExists      bool       `json:"bin_exists"`
}

// Supervisor manages the lifecycle, logs, and health of dbx-web-bin.
type Supervisor struct {
	store   *config.Store
	binPath string
	logPath string

	ctx    context.Context
	cancel context.CancelFunc

	opMu         sync.Mutex
	mu           sync.Mutex
	cmd          *exec.Cmd
	pid          int
	status       string
	startedAt    time.Time
	restartCount int
	lastExitCode int
	lastError    string
	wantRunning  bool
	healthy      bool
	latencyMS    int64
	probeErr     string
	stopCh       chan struct{}
	doneCh       chan struct{}

	logMu sync.RWMutex
	logs  []string
}

func New(store *config.Store, binPath string) *Supervisor {
	ctx, cancel := context.WithCancel(context.Background())
	return &Supervisor{
		store:   store,
		binPath: binPath,
		logPath: filepath.Join(store.DataDir(), "dbx-web.log"),
		ctx:     ctx,
		cancel:  cancel,
		status:  "stopped",
	}
}

func (s *Supervisor) LogPath() string {
	return s.logPath
}

func (s *Supervisor) StartIfEnabled() {
	if s.store.Get().DBX.AutoStart {
		if err := s.Start(); err != nil {
			log.Printf("supervisor: auto-start dbx-web failed: %v", err)
		}
	}
}

func (s *Supervisor) Start() error {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	return s.startLocked()
}

func (s *Supervisor) startLocked() error {
	s.mu.Lock()
	if s.wantRunning {
		s.mu.Unlock()
		return nil
	}
	if _, err := os.Stat(s.binPath); err != nil {
		s.status = "error"
		s.lastError = fmt.Sprintf("未找到 dbx-web 二进制: %v", err)
		s.mu.Unlock()
		return err
	}
	s.wantRunning = true
	s.lastError = ""
	stopCh := make(chan struct{})
	doneCh := make(chan struct{})
	s.stopCh = stopCh
	s.doneCh = doneCh
	s.mu.Unlock()

	go s.runLoop(stopCh, doneCh)
	return nil
}

func (s *Supervisor) Stop() error {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	return s.stopLocked()
}

func (s *Supervisor) stopLocked() error {
	s.mu.Lock()
	if !s.wantRunning && s.doneCh == nil {
		s.status = "stopped"
		s.healthy = false
		s.mu.Unlock()
		return nil
	}
	s.wantRunning = false
	stopCh := s.stopCh
	doneCh := s.doneCh
	cmd := s.cmd
	if stopCh != nil {
		select {
		case <-stopCh:
		default:
			close(stopCh)
		}
	}
	s.mu.Unlock()

	terminateCmd(cmd)

	if doneCh != nil {
		select {
		case <-doneCh:
		case <-time.After(10 * time.Second):
		}
	}
	return nil
}

func (s *Supervisor) Restart() error {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if err := s.stopLocked(); err != nil {
		return err
	}
	return s.startLocked()
}

// WithQuiesced pauses dbx-web cleanly during fn() (e.g., consistent SQLite snapshot or restore),
// then resumes dbx-web automatically if it was previously running.
func (s *Supervisor) WithQuiesced(fn func() error) error {
	s.opMu.Lock()
	defer s.opMu.Unlock()

	s.mu.Lock()
	wasRunning := s.wantRunning
	s.mu.Unlock()

	if wasRunning {
		s.appendLog("[syno-dbx] pausing dbx-web for consistent data snapshot/restore...")
		if err := s.stopLocked(); err != nil {
			return err
		}
	}

	fnErr := fn()

	if wasRunning {
		if err := s.startLocked(); err != nil && fnErr == nil {
			return err
		}
	}
	return fnErr
}

func (s *Supervisor) Shutdown() {
	s.cancel()
	_ = s.Stop()
}

func (s *Supervisor) Status() ProcessStatus {
	cfg := s.store.Get().DBX
	s.mu.Lock()
	st := ProcessStatus{
		Running:        s.pid > 0 && (s.status == "running" || s.status == "starting"),
		Status:         s.status,
		PID:            s.pid,
		Port:           cfg.Port,
		BindAddr:       cfg.BindAddr,
		BasePath:       cfg.PublicBasePath,
		Healthy:        s.healthy,
		LatencyMS:      s.latencyMS,
		LastProbeError: s.probeErr,
		RestartCount:   s.restartCount,
		LastExitCode:   s.lastExitCode,
		LastError:      s.lastError,
		BinPath:        s.binPath,
	}
	if !s.startedAt.IsZero() && st.Running {
		t := s.startedAt
		st.StartedAt = &t
		st.UptimeSec = int64(time.Since(s.startedAt).Seconds())
	}
	pid := s.pid
	s.mu.Unlock()

	if _, err := os.Stat(s.binPath); err == nil {
		st.BinExists = true
	}
	if pid > 0 {
		st.RSSMB = readProcRSSMB(pid)
		st.OpenFDs = readProcOpenFDs(pid)
	}
	return st
}

func (s *Supervisor) Logs(limit int) []string {
	s.logMu.RLock()
	defer s.logMu.RUnlock()

	if limit <= 0 || limit > len(s.logs) {
		limit = len(s.logs)
	}
	start := len(s.logs) - limit
	out := make([]string, limit)
	copy(out, s.logs[start:])
	return out
}

func (s *Supervisor) appendLog(line string) {
	ts := time.Now().Format("2006-01-02 15:04:05")
	entry := ts + " " + line

	s.logMu.Lock()
	s.logs = append(s.logs, entry)
	if len(s.logs) > maxLogLines {
		s.logs = s.logs[len(s.logs)-maxLogLines:]
	}
	s.logMu.Unlock()

	if fi, err := os.Stat(s.logPath); err == nil && fi.Size() > maxLogFileSize {
		_ = os.Rename(s.logPath, s.logPath+".1")
	}
	if f, err := os.OpenFile(s.logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o640); err == nil {
		_, _ = f.WriteString(entry + "\n")
		_ = f.Close()
	}
}

func (s *Supervisor) runLoop(stopCh <-chan struct{}, doneCh chan<- struct{}) {
	defer func() {
		s.mu.Lock()
		s.cmd = nil
		s.pid = 0
		s.healthy = false
		s.latencyMS = 0
		s.probeErr = ""
		if !s.wantRunning {
			s.status = "stopped"
		}
		s.doneCh = nil
		s.stopCh = nil
		s.mu.Unlock()
		close(doneCh)
	}()

	backoff := time.Second
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-stopCh:
			return
		default:
		}

		cfg := s.store.Get().DBX
		if cfg.BackupRoot != "" {
			if err := os.MkdirAll(cfg.BackupRoot, 0o750); err != nil {
				s.appendLog(fmt.Sprintf("[syno-dbx] WARN: create backup root %s failed: %v", cfg.BackupRoot, err))
			}
		}

		s.mu.Lock()
		s.status = "starting"
		s.healthy = false
		s.probeErr = ""
		s.mu.Unlock()

		cmd := exec.Command(s.binPath)
		cmd.Dir = s.store.DataDir()
		cmd.Env = config.BuildDBXEnv(os.Environ(), s.store.DataDir(), cfg)
		configureCmdSysProcAttr(cmd)

		stdout, err := cmd.StdoutPipe()
		if err != nil {
			s.setStartError(err)
			if !s.waitBackoff(stopCh, backoff) {
				return
			}
			backoff = min(backoff*2, 30*time.Second)
			continue
		}
		stderr, err := cmd.StderrPipe()
		if err != nil {
			s.setStartError(err)
			if !s.waitBackoff(stopCh, backoff) {
				return
			}
			backoff = min(backoff*2, 30*time.Second)
			continue
		}

		if err := cmd.Start(); err != nil {
			s.setStartError(err)
			s.appendLog(fmt.Sprintf("[syno-dbx] ERROR: start dbx-web failed: %v", err))
			if !s.waitBackoff(stopCh, backoff) {
				return
			}
			backoff = min(backoff*2, 30*time.Second)
			continue
		}

		s.mu.Lock()
		s.cmd = cmd
		s.pid = cmd.Process.Pid
		s.status = "running"
		s.startedAt = time.Now()
		s.lastError = ""
		s.mu.Unlock()
		s.appendLog(fmt.Sprintf("[syno-dbx] started dbx-web (pid=%d, listen=%s:%d%s)", cmd.Process.Pid, cfg.BindAddr, cfg.Port, cfg.PublicBasePath))

		var logWG sync.WaitGroup
		logWG.Add(2)
		go func() { defer logWG.Done(); s.drainPipe(stdout) }()
		go func() { defer logWG.Done(); s.drainPipe(stderr) }()

		probeStop := make(chan struct{})
		go s.probeLoop(probeStop, cfg)

		waitErr := cmd.Wait()
		close(probeStop)
		logWG.Wait()

		exitCode := 0
		if waitErr != nil {
			if exitErr, ok := waitErr.(*exec.ExitError); ok {
				exitCode = exitErr.ExitCode()
			} else {
				exitCode = 1
			}
		}

		s.mu.Lock()
		s.cmd = nil
		s.pid = 0
		s.healthy = false
		s.latencyMS = 0
		s.lastExitCode = exitCode
		want := s.wantRunning
		if !want {
			s.status = "stopped"
			s.probeErr = ""
			s.mu.Unlock()
			s.appendLog("[syno-dbx] dbx-web stopped cleanly")
			return
		}
		s.status = "restarting"
		s.restartCount++
		if waitErr != nil {
			s.lastError = waitErr.Error()
		}
		s.mu.Unlock()

		s.appendLog(fmt.Sprintf("[syno-dbx] WARN: dbx-web exited unexpectedly (code=%d), restarting in %s", exitCode, backoff))
		if !s.waitBackoff(stopCh, backoff) {
			return
		}
		if time.Since(s.startedAt) > 30*time.Second {
			backoff = time.Second
		} else {
			backoff = min(backoff*2, 30*time.Second)
		}
	}
}

func (s *Supervisor) setStartError(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status = "error"
	s.lastError = err.Error()
	s.restartCount++
}

func (s *Supervisor) waitBackoff(stopCh <-chan struct{}, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-s.ctx.Done():
		return false
	case <-stopCh:
		return false
	case <-t.C:
		return true
	}
}

func (s *Supervisor) drainPipe(r io.Reader) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), 512*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line != "" {
			s.appendLog(line)
		}
	}
}

// ProbeHost returns the local host address to contact dbx-web based on its bind address.
func ProbeHost(bindAddr string) string {
	host := strings.TrimSpace(bindAddr)
	if host == "" || host == "0.0.0.0" || host == "::" {
		return "127.0.0.1"
	}
	return host
}

func (s *Supervisor) probeLoop(stopCh <-chan struct{}, cfg config.DBXSettings) {
	host := ProbeHost(cfg.BindAddr)
	basePath := cfg.PublicBasePath
	if basePath == "/" {
		basePath = ""
	}
	probeURL := fmt.Sprintf("http://%s%s/api/ping", net.JoinHostPort(host, strconv.Itoa(cfg.Port)), basePath)
	client := &http.Client{Timeout: 2 * time.Second}

	probe := func() {
		start := time.Now()
		resp, err := client.Get(probeURL)
		lat := time.Since(start).Milliseconds()
		var ok bool
		var errMsg string
		if err != nil {
			errMsg = err.Error()
		} else {
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode < 500 {
				ok = true
			} else {
				errMsg = fmt.Sprintf("HTTP %d", resp.StatusCode)
			}
		}
		s.mu.Lock()
		if s.pid > 0 {
			s.healthy = ok
			s.probeErr = errMsg
			if ok {
				s.latencyMS = lat
			} else {
				s.latencyMS = 0
			}
		}
		s.mu.Unlock()
	}

	select {
	case <-stopCh:
		return
	case <-time.After(500 * time.Millisecond):
		probe()
	}

	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-stopCh:
			return
		case <-s.ctx.Done():
			return
		case <-ticker.C:
			probe()
		}
	}
}

func terminateCmd(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	pid := cmd.Process.Pid
	// Signal the entire process group (-pid) first so child workers/JDBC agents exit cleanly too.
	if err := syscall.Kill(-pid, syscall.SIGTERM); err != nil {
		_ = cmd.Process.Signal(syscall.SIGTERM)
	}
	deadline := time.Now().Add(7 * time.Second)
	for time.Now().Before(deadline) {
		if err := cmd.Process.Signal(syscall.Signal(0)); err != nil {
			return
		}
		time.Sleep(150 * time.Millisecond)
	}
	if err := syscall.Kill(-pid, syscall.SIGKILL); err != nil {
		_ = cmd.Process.Kill()
	}
}

func readProcRSSMB(pid int) float64 {
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(line, "VmRSS:") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				if kb, err := strconv.ParseFloat(fields[1], 64); err == nil {
					return float64(int(kb/1024*10)) / 10.0
				}
			}
		}
	}
	return 0
}

func readProcOpenFDs(pid int) int {
	entries, err := os.ReadDir(fmt.Sprintf("/proc/%d/fd", pid))
	if err != nil {
		return 0
	}
	return len(entries)
}
