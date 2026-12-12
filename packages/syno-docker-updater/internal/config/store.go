package config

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
	"strings"
	"sync"
	"time"
)

const (
	maxHistoryEntries = 300
	hashIterations    = 10000
)

type Store struct {
	mu           sync.RWMutex
	dataDir      string
	cfg          *AppConfig
	history      []HistoryEntry
	checkCache   map[string]CheckStatus // key: container_name
	lastRunByKey map[string]time.Time   // key: target_key or group:<id>
}

func NewStore(dataDir string) (*Store, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}
	s := &Store{
		dataDir:      dataDir,
		cfg:          DefaultConfig(),
		history:      []HistoryEntry{},
		checkCache:   map[string]CheckStatus{},
		lastRunByKey: map[string]time.Time{},
	}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) configPath() string  { return filepath.Join(s.dataDir, "config.json") }
func (s *Store) historyPath() string { return filepath.Join(s.dataDir, "history.json") }
func (s *Store) statePath() string   { return filepath.Join(s.dataDir, "state.json") }

type runtimeState struct {
	CheckCache   map[string]CheckStatus `json:"check_cache"`
	LastRunByKey map[string]time.Time   `json:"last_run_by_key"`
}

func (s *Store) load() error {
	if b, err := os.ReadFile(s.configPath()); err == nil {
		cfg := DefaultConfig()
		if err := json.Unmarshal(b, cfg); err != nil {
			return fmt.Errorf("parse config.json: %w", err)
		}
		if cfg.Targets == nil {
			cfg.Targets = map[string]*TargetConfig{}
		}
		if cfg.Groups == nil {
			cfg.Groups = []CustomGroup{}
		}
		if cfg.Notifications == nil {
			cfg.Notifications = []NotifyChannel{}
		}
		if cfg.Timezone == "" {
			cfg.Timezone = "Asia/Shanghai"
		}
		s.cfg = cfg
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	} else {
		if err := s.saveConfigLocked(); err != nil {
			return err
		}
	}

	if b, err := os.ReadFile(s.historyPath()); err == nil {
		_ = json.Unmarshal(b, &s.history)
	}
	if b, err := os.ReadFile(s.statePath()); err == nil {
		var st runtimeState
		if json.Unmarshal(b, &st) == nil {
			if st.CheckCache != nil {
				s.checkCache = st.CheckCache
			}
			if st.LastRunByKey != nil {
				s.lastRunByKey = st.LastRunByKey
			}
		}
	}
	return nil
}

func atomicWriteJSON(path string, v any, perm os.FileMode) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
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

func (s *Store) saveConfigLocked() error {
	return atomicWriteJSON(s.configPath(), s.cfg, 0o600)
}

func (s *Store) saveHistoryLocked() error {
	return atomicWriteJSON(s.historyPath(), s.history, 0o644)
}

func (s *Store) saveStateLocked() error {
	return atomicWriteJSON(s.statePath(), runtimeState{
		CheckCache:   s.checkCache,
		LastRunByKey: s.lastRunByKey,
	}, 0o644)
}

func (s *Store) GetConfig() AppConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	b, _ := json.Marshal(s.cfg)
	var cp AppConfig
	_ = json.Unmarshal(b, &cp)
	if cp.Targets == nil {
		cp.Targets = map[string]*TargetConfig{}
	}
	return cp
}

func (s *Store) UpdateConfig(fn func(*AppConfig) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, _ := json.Marshal(s.cfg)
	var draft AppConfig
	_ = json.Unmarshal(b, &draft)
	if draft.Targets == nil {
		draft.Targets = map[string]*TargetConfig{}
	}
	if err := fn(&draft); err != nil {
		return err
	}
	s.cfg = &draft
	return s.saveConfigLocked()
}

func (s *Store) AddOrUpdateHistory(entry HistoryEntry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.history {
		if s.history[i].ID == entry.ID {
			s.history[i] = entry
			_ = s.saveHistoryLocked()
			return
		}
	}
	s.history = append([]HistoryEntry{entry}, s.history...)
	if len(s.history) > maxHistoryEntries {
		s.history = s.history[:maxHistoryEntries]
	}
	_ = s.saveHistoryLocked()
}

func (s *Store) ListHistory(limit int) []HistoryEntry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if limit <= 0 || limit > len(s.history) {
		limit = len(s.history)
	}
	out := make([]HistoryEntry, limit)
	copy(out, s.history[:limit])
	return out
}

func (s *Store) ClearHistory() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.history = []HistoryEntry{}
	return s.saveHistoryLocked()
}

func (s *Store) SetCheckStatus(st CheckStatus) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.checkCache[st.ContainerName] = st
	_ = s.saveStateLocked()
}

func (s *Store) GetCheckCache() map[string]CheckStatus {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]CheckStatus, len(s.checkCache))
	for k, v := range s.checkCache {
		out[k] = v
	}
	return out
}

func (s *Store) GetLastRun(key string) time.Time {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.lastRunByKey[key]
}

func (s *Store) SetLastRun(key string, t time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastRunByKey[key] = t
	_ = s.saveStateLocked()
}

// ResolveEffectivePolicy computes the effective policy for a target key (compose:<name> or container:<name>).
func ResolveEffectivePolicy(cfg *AppConfig, targetKey string) EffectivePolicy {
	isCompose := strings.HasPrefix(targetKey, "compose:")
	eff := EffectivePolicy{
		Source:            "none",
		UseSynoStop:       cfg.UpdateDefaults.UseSynoStop,
		AutoRollback:      cfg.UpdateDefaults.AutoRollback,
		AutoPruneOldImage: cfg.UpdateDefaults.AutoPruneOldImage,
		SkipPinnedTags:    cfg.UpdateDefaults.SkipPinnedTags,
		HealthWaitSeconds: cfg.UpdateDefaults.HealthWaitSeconds,
	}

	var chosen *SchedulePolicy
	if tc, ok := cfg.Targets[targetKey]; ok && tc != nil && tc.OverridePolicy != nil {
		eff.Source = "target"
		cp := *tc.OverridePolicy
		chosen = &cp
	}

	if chosen == nil {
		// Check custom group membership (both via TargetConfig.GroupID and Group.Members)
		var grp *CustomGroup
		if tc, ok := cfg.Targets[targetKey]; ok && tc != nil && tc.GroupID != "" {
			for i := range cfg.Groups {
				if cfg.Groups[i].ID == tc.GroupID {
					grp = &cfg.Groups[i]
					break
				}
			}
		}
		if grp == nil {
			for i := range cfg.Groups {
				for _, m := range cfg.Groups[i].Members {
					if m == targetKey {
						grp = &cfg.Groups[i]
						break
					}
				}
				if grp != nil {
					break
				}
			}
		}
		if grp != nil {
			eff.Source = "group:" + grp.Name
			cp := grp.Policy
			chosen = &cp
		}
	}

	if chosen == nil {
		if isCompose && cfg.GlobalComposePolicy.Enabled {
			eff.Source = "global_compose"
			cp := cfg.GlobalComposePolicy
			chosen = &cp
		} else if !isCompose && cfg.GlobalContainerPolicy.Enabled {
			eff.Source = "global_container"
			cp := cfg.GlobalContainerPolicy
			chosen = &cp
		}
	}

	if chosen != nil {
		eff.Policy = *chosen
		if chosen.Mode == "" {
			eff.Policy.Mode = "update"
		}
		if chosen.UseSynoStop != nil {
			eff.UseSynoStop = *chosen.UseSynoStop
		}
		if chosen.AutoRollback != nil {
			eff.AutoRollback = *chosen.AutoRollback
		}
		if chosen.AutoPruneOldImage != nil {
			eff.AutoPruneOldImage = *chosen.AutoPruneOldImage
		}
		if chosen.SkipPinnedTags != nil {
			eff.SkipPinnedTags = *chosen.SkipPinnedTags
		}
		if chosen.HealthWaitSeconds != nil && *chosen.HealthWaitSeconds > 0 {
			eff.HealthWaitSeconds = *chosen.HealthWaitSeconds
		}
	}
	if eff.HealthWaitSeconds <= 0 {
		eff.HealthWaitSeconds = 45
	}
	return eff
}

// HashPassword derives an iterated salted HMAC-SHA256 password hash.
func HashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	dk := deriveKey([]byte(password), salt, hashIterations)
	return fmt.Sprintf("hmac-sha256$%d$%s$%s", hashIterations, hex.EncodeToString(salt), hex.EncodeToString(dk)), nil
}

func VerifyPassword(password, encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != "hmac-sha256" {
		return false
	}
	var iter int
	if _, err := fmt.Sscanf(parts[1], "%d", &iter); err != nil || iter < 1000 {
		return false
	}
	salt, err := hex.DecodeString(parts[2])
	if err != nil {
		return false
	}
	expected, err := hex.DecodeString(parts[3])
	if err != nil {
		return false
	}
	got := deriveKey([]byte(password), salt, iter)
	return subtle.ConstantTimeCompare(got, expected) == 1
}

func deriveKey(password, salt []byte, iter int) []byte {
	mac := hmac.New(sha256.New, password)
	mac.Write(salt)
	u := mac.Sum(nil)
	res := make([]byte, len(u))
	copy(res, u)
	for i := 1; i < iter; i++ {
		mac.Reset()
		mac.Write(u)
		u = mac.Sum(nil)
		for j := range res {
			res[j] ^= u[j]
		}
	}
	return res
}
