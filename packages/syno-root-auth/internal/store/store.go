package store

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"syno-root-auth/internal/protocol"
)

const (
	pbkdf2Iterations = 120000
)

type State struct {
	GlobalLocked        bool                                   `json:"global_locked"`
	WatchdogIntervalSec int                                    `json:"watchdog_interval_sec"`
	DefaultWaitSec      int                                    `json:"default_wait_sec"`
	NativeRoot          map[string]*protocol.NativeRootPolicy  `json:"native_root"`
	BrokerPolicies      map[string]*protocol.BrokerPolicy      `json:"broker_policies"`
	ScriptPolicies      map[string]*protocol.ScriptPolicy      `json:"script_policies"`
	CapabilityRules     map[string]*protocol.CapabilityRule    `json:"capability_rules"`
}

type Store struct {
	mu         sync.RWMutex
	dir        string
	statePath  string
	backupDir  string
	state      *State
	audit      *AuditLog
}

func New(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create state dir: %w", err)
	}
	backupDir := filepath.Join(dir, "backups")
	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		return nil, fmt.Errorf("create backup dir: %w", err)
	}
	audit, err := NewAuditLog(filepath.Join(dir, "audit.jsonl"))
	if err != nil {
		return nil, err
	}
	s := &Store{
		dir:       dir,
		statePath: filepath.Join(dir, "state.json"),
		backupDir: backupDir,
		audit:     audit,
		state: &State{
			WatchdogIntervalSec: 15,
			DefaultWaitSec:      60,
			NativeRoot:          map[string]*protocol.NativeRootPolicy{},
			BrokerPolicies:      map[string]*protocol.BrokerPolicy{},
			ScriptPolicies:      map[string]*protocol.ScriptPolicy{},
			CapabilityRules:     map[string]*protocol.CapabilityRule{},
		},
	}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) Audit() *AuditLog {
	return s.audit
}

func (s *Store) BackupPath(pkgName string) string {
	safe := sanitizeFileComponent(pkgName)
	return filepath.Join(s.backupDir, safe+".privilege.orig.json")
}

func (s *Store) HasBackup(pkgName string) bool {
	_, err := os.Stat(s.BackupPath(pkgName))
	return err == nil
}

func (s *Store) SaveBackupIfAbsent(pkgName string, content []byte) error {
	p := s.BackupPath(pkgName)
	if _, err := os.Stat(p); err == nil {
		return nil
	}
	return atomicWriteFile(p, content, 0o600)
}

func (s *Store) ReadBackup(pkgName string) ([]byte, error) {
	return os.ReadFile(s.BackupPath(pkgName))
}

func (s *Store) load() error {
	data, err := os.ReadFile(s.statePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("read state: %w", err)
	}
	var st State
	if err := json.Unmarshal(data, &st); err != nil {
		return fmt.Errorf("parse state: %w", err)
	}
	if st.WatchdogIntervalSec <= 0 {
		st.WatchdogIntervalSec = 15
	}
	if st.DefaultWaitSec <= 0 {
		st.DefaultWaitSec = 60
	}
	if st.NativeRoot == nil {
		st.NativeRoot = map[string]*protocol.NativeRootPolicy{}
	}
	if st.BrokerPolicies == nil {
		st.BrokerPolicies = map[string]*protocol.BrokerPolicy{}
	}
	if st.ScriptPolicies == nil {
		st.ScriptPolicies = map[string]*protocol.ScriptPolicy{}
	}
	if st.CapabilityRules == nil {
		st.CapabilityRules = map[string]*protocol.CapabilityRule{}
	}
	s.state = &st
	return nil
}

func (s *Store) saveLocked() error {
	data, err := json.MarshalIndent(s.state, "", "  ")
	if err != nil {
		return err
	}
	return atomicWriteFile(s.statePath, data, 0o600)
}

func (s *Store) Snapshot() State {
	s.mu.RLock()
	defer s.mu.RUnlock()
	raw, _ := json.Marshal(s.state)
	var cp State
	_ = json.Unmarshal(raw, &cp)
	return cp
}

func (s *Store) IsGlobalLocked() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.state.GlobalLocked
}

func (s *Store) WatchdogInterval() time.Duration {
	s.mu.RLock()
	defer s.mu.RUnlock()
	sec := s.state.WatchdogIntervalSec
	if sec < 5 {
		sec = 5
	}
	return time.Duration(sec) * time.Second
}

func (s *Store) UpdateSettings(req protocol.SettingsUpdateRequest) (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if req.GlobalLocked != nil {
		s.state.GlobalLocked = *req.GlobalLocked
	}
	if req.WatchdogIntervalSec != nil {
		v := *req.WatchdogIntervalSec
		if v < 5 {
			v = 5
		}
		if v > 3600 {
			v = 3600
		}
		s.state.WatchdogIntervalSec = v
	}
	if req.DefaultWaitSec != nil {
		v := *req.DefaultWaitSec
		if v < 5 {
			v = 5
		}
		if v > 300 {
			v = 300
		}
		s.state.DefaultWaitSec = v
	}
	if err := s.saveLocked(); err != nil {
		return State{}, err
	}
	raw, _ := json.Marshal(s.state)
	var cp State
	_ = json.Unmarshal(raw, &cp)
	return cp, nil
}

func (s *Store) GetNativeRoot(pkgName string) *protocol.NativeRootPolicy {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p, ok := s.state.NativeRoot[pkgName]
	if !ok {
		return nil
	}
	cp := *p
	return &cp
}

func (s *Store) SetNativeRoot(p *protocol.NativeRootPolicy) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := *p
	s.state.NativeRoot[p.PackageName] = &cp
	return s.saveLocked()
}

func (s *Store) DeleteNativeRoot(pkgName string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.state.NativeRoot, pkgName)
	return s.saveLocked()
}

func (s *Store) ListNativeRoot() []*protocol.NativeRootPolicy {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*protocol.NativeRootPolicy, 0, len(s.state.NativeRoot))
	for _, p := range s.state.NativeRoot {
		cp := *p
		out = append(out, &cp)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PackageName < out[j].PackageName })
	return out
}

func (s *Store) GetBrokerPolicy(key string) *protocol.BrokerPolicy {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p, ok := s.state.BrokerPolicies[key]
	if !ok {
		return nil
	}
	cp := *p
	cp.AllowedCommands = append([]string(nil), p.AllowedCommands...)
	return &cp
}

func (s *Store) UpsertBrokerPolicy(p *protocol.BrokerPolicy) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p.ID == "" {
		p.ID = p.PackageName
	}
	cp := *p
	cp.AllowedCommands = dedupStrings(p.AllowedCommands)
	cp.UpdatedAt = time.Now()
	s.state.BrokerPolicies[p.PackageName] = &cp
	return s.saveLocked()
}

func (s *Store) DeleteBrokerPolicy(pkgName string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.state.BrokerPolicies, pkgName)
	return s.saveLocked()
}

func (s *Store) ListBrokerPolicies() []*protocol.BrokerPolicy {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*protocol.BrokerPolicy, 0, len(s.state.BrokerPolicies))
	for _, p := range s.state.BrokerPolicies {
		cp := *p
		cp.AllowedCommands = append([]string(nil), p.AllowedCommands...)
		out = append(out, &cp)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PackageName < out[j].PackageName })
	return out
}

func (s *Store) GetScriptPolicy(id string) *protocol.ScriptPolicy {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p, ok := s.state.ScriptPolicies[id]
	if !ok {
		return nil
	}
	cp := *p
	return &cp
}

func (s *Store) UpsertScriptPolicy(p *protocol.ScriptPolicy) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := *p
	s.state.ScriptPolicies[p.ID] = &cp
	return s.saveLocked()
}

func (s *Store) ListScriptPolicies() []*protocol.ScriptPolicy {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*protocol.ScriptPolicy, 0, len(s.state.ScriptPolicies))
	for _, p := range s.state.ScriptPolicies {
		cp := *p
		out = append(out, &cp)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (s *Store) UpsertCapabilityRule(r *protocol.CapabilityRule) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := *r
	cp.UpdatedAt = time.Now()
	s.state.CapabilityRules[r.ID] = &cp
	return s.saveLocked()
}

func (s *Store) DeleteCapabilityRule(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.state.CapabilityRules, id)
	return s.saveLocked()
}

func (s *Store) ListCapabilityRules() []*protocol.CapabilityRule {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*protocol.CapabilityRule, 0, len(s.state.CapabilityRules))
	for _, r := range s.state.CapabilityRules {
		cp := *r
		out = append(out, &cp)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// AuthConfig stores the Web UI standalone admin password hash and signing key.
type AuthConfig struct {
	PasswordHash  string `json:"password_hash,omitempty"`
	SessionSecret string `json:"session_secret"`
	AllowDSMAuth  bool   `json:"allow_dsm_auth"`
}

type AuthStore struct {
	mu   sync.RWMutex
	path string
	cfg  AuthConfig
}

func NewAuthStore(path string) (*AuthStore, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	as := &AuthStore{
		path: path,
		cfg: AuthConfig{
			AllowDSMAuth: true,
		},
	}
	data, err := os.ReadFile(path)
	if err == nil {
		_ = json.Unmarshal(data, &as.cfg)
	}
	if as.cfg.SessionSecret == "" {
		as.cfg.SessionSecret = RandomHex(32)
		if err := as.saveLocked(); err != nil {
			return nil, err
		}
	}
	return as, nil
}

func (a *AuthStore) saveLocked() error {
	data, err := json.MarshalIndent(a.cfg, "", "  ")
	if err != nil {
		return err
	}
	return atomicWriteFile(a.path, data, 0o600)
}

func (a *AuthStore) HasPassword() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.cfg.PasswordHash != ""
}

func (a *AuthStore) AllowDSMAuth() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.cfg.AllowDSMAuth
}

func (a *AuthStore) SetAllowDSMAuth(allow bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg.AllowDSMAuth = allow
	return a.saveLocked()
}

func (a *AuthStore) SessionSecret() []byte {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return []byte(a.cfg.SessionSecret)
}

func (a *AuthStore) SetPassword(password string) error {
	if len(password) < 8 {
		return errors.New("密码长度至少需要 8 位")
	}
	hash, err := HashPassword(password)
	if err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg.PasswordHash = hash
	return a.saveLocked()
}

func (a *AuthStore) VerifyPassword(password string) bool {
	a.mu.RLock()
	h := a.cfg.PasswordHash
	a.mu.RUnlock()
	if h == "" {
		return false
	}
	return VerifyPassword(password, h)
}

// HashPassword derives a PBKDF2-HMAC-SHA256 hash using pure Go standard library.
func HashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	dk := pbkdf2SHA256([]byte(password), salt, pbkdf2Iterations, 32)
	return fmt.Sprintf("pbkdf2$sha256$%d$%s$%s",
		pbkdf2Iterations,
		hex.EncodeToString(salt),
		hex.EncodeToString(dk),
	), nil
}

func VerifyPassword(password, encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 5 || parts[0] != "pbkdf2" || parts[1] != "sha256" {
		return false
	}
	iter, err := strconv.Atoi(parts[2])
	if err != nil || iter < 10000 {
		return false
	}
	salt, err := hex.DecodeString(parts[3])
	if err != nil {
		return false
	}
	want, err := hex.DecodeString(parts[4])
	if err != nil {
		return false
	}
	got := pbkdf2SHA256([]byte(password), salt, iter, len(want))
	return subtle.ConstantTimeCompare(got, want) == 1
}

// pbkdf2SHA256 implements RFC 2898 PBKDF2 with HMAC-SHA256 using only Go stdlib.
func pbkdf2SHA256(password, salt []byte, iter, keyLen int) []byte {
	hashLen := sha256.Size
	numBlocks := (keyLen + hashLen - 1) / hashLen
	dk := make([]byte, 0, numBlocks*hashLen)
	var blockIdx [4]byte
	for block := 1; block <= numBlocks; block++ {
		blockIdx[0] = byte(block >> 24)
		blockIdx[1] = byte(block >> 16)
		blockIdx[2] = byte(block >> 8)
		blockIdx[3] = byte(block)
		mac := hmac.New(sha256.New, password)
		mac.Write(salt)
		mac.Write(blockIdx[:])
		u := mac.Sum(nil)
		t := make([]byte, len(u))
		copy(t, u)
		for i := 1; i < iter; i++ {
			mac.Reset()
			mac.Write(u)
			u = mac.Sum(u[:0])
			for j := range t {
				t[j] ^= u[j]
			}
		}
		dk = append(dk, t...)
	}
	return dk[:keyLen]
}

func RandomHex(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func atomicWriteFile(path string, data []byte, perm os.FileMode) error {
	tmp := path + ".tmp." + RandomHex(6)
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

func sanitizeFileComponent(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "unknown"
	}
	return b.String()
}

func dedupStrings(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, v := range in {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}
