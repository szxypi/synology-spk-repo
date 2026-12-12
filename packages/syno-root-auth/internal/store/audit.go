package store

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"syno-root-auth/internal/protocol"
)

const maxAuditFileSize = 5 * 1024 * 1024 // 5 MiB

type AuditLog struct {
	mu   sync.Mutex
	path string
}

func NewAuditLog(path string) (*AuditLog, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	return &AuditLog{path: path}, nil
}

func (a *AuditLog) Append(ev protocol.AuditEvent) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if ev.ID == "" {
		ev.ID = RandomHex(8)
	}
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now()
	}
	if fi, err := os.Stat(a.path); err == nil && fi.Size() >= maxAuditFileSize {
		_ = os.Rename(a.path, a.path+".1")
	}
	f, err := os.OpenFile(a.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	line, err := json.Marshal(ev)
	if err != nil {
		return
	}
	_, _ = f.Write(append(line, '\n'))
}

func (a *AuditLog) Query(limit int, category, target string) []protocol.AuditEvent {
	a.mu.Lock()
	defer a.mu.Unlock()
	if limit <= 0 {
		limit = 200
	}
	if limit > 2000 {
		limit = 2000
	}
	f, err := os.Open(a.path)
	if err != nil {
		return []protocol.AuditEvent{}
	}
	defer f.Close()

	var all []protocol.AuditEvent
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var ev protocol.AuditEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			continue
		}
		if category != "" && ev.Category != category {
			continue
		}
		if target != "" && !strings.Contains(strings.ToLower(ev.Target), strings.ToLower(target)) &&
			!strings.Contains(strings.ToLower(ev.Command), strings.ToLower(target)) {
			continue
		}
		all = append(all, ev)
	}
	// Reverse to newest-first
	for i, j := 0, len(all)-1; i < j; i, j = i+1, j-1 {
		all[i], all[j] = all[j], all[i]
	}
	if len(all) > limit {
		all = all[:limit]
	}
	return all
}
