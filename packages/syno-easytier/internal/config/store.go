package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Settings holds daemon-level configuration persisted in settings.json.
type Settings struct {
	PollIntervalSec int    `json:"poll_interval_sec"`
	HistorySize     int    `json:"history_size"`
	CoreBinary      string `json:"core_binary,omitempty"`
	CLIBinary       string `json:"cli_binary,omitempty"`
}

// InstanceMeta describes one managed EasyTier instance.
type InstanceMeta struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	AutoStart   bool      `json:"auto_start"`
	RPCPortal   string    `json:"rpc_portal"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// Store manages persistent settings and per-instance TOML configs in DataDir.
type Store struct {
	mu       sync.RWMutex
	dataDir  string
	settings Settings
}

var (
	validIDRe    = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,62}$`)
	rpcPortalRe  = regexp.MustCompile(`(?m)^\s*rpc_portal\s*=\s*"([^"]+)"`)
	fileLogDirRe = regexp.MustCompile(`(?m)^\s*file_log_dir\s*=\s*"([^"]+)"`)
	instNameRe   = regexp.MustCompile(`(?m)^\s*instance_name\s*=\s*"([^"]+)"`)
)

func DefaultSettings() Settings {
	return Settings{
		PollIntervalSec: 5,
		HistorySize:     180,
	}
}

func NewStore(dataDir string) (*Store, error) {
	if err := os.MkdirAll(filepath.Join(dataDir, "instances"), 0o755); err != nil {
		return nil, fmt.Errorf("create instances dir: %w", err)
	}
	s := &Store{
		dataDir:  dataDir,
		settings: DefaultSettings(),
	}
	if err := s.loadSettings(); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return s, nil
}

func (s *Store) DataDir() string {
	return s.dataDir
}

func (s *Store) SettingsPath() string {
	return filepath.Join(s.dataDir, "settings.json")
}

func (s *Store) InstanceDir(id string) string {
	return filepath.Join(s.dataDir, "instances", id)
}

func (s *Store) InstanceConfigPath(id string) string {
	return filepath.Join(s.InstanceDir(id), "config.toml")
}

func (s *Store) InstanceMetaPath(id string) string {
	return filepath.Join(s.InstanceDir(id), "meta.json")
}

func (s *Store) InstanceLogDir(id string) string {
	return filepath.Join(s.InstanceDir(id), "logs")
}

func (s *Store) InstanceConsoleLogPath(id string) string {
	return filepath.Join(s.InstanceLogDir(id), "console.log")
}

func (s *Store) loadSettings() error {
	b, err := os.ReadFile(s.SettingsPath())
	if err != nil {
		return err
	}
	var cfg Settings
	if err := json.Unmarshal(b, &cfg); err != nil {
		return err
	}
	if cfg.PollIntervalSec < 2 {
		cfg.PollIntervalSec = 5
	}
	if cfg.PollIntervalSec > 60 {
		cfg.PollIntervalSec = 60
	}
	if cfg.HistorySize < 30 {
		cfg.HistorySize = 180
	}
	if cfg.HistorySize > 720 {
		cfg.HistorySize = 720
	}
	s.settings = cfg
	return nil
}

func (s *Store) GetSettings() Settings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.settings
}

func (s *Store) SaveSettings(cfg Settings) error {
	if cfg.PollIntervalSec < 2 {
		cfg.PollIntervalSec = 2
	}
	if cfg.PollIntervalSec > 60 {
		cfg.PollIntervalSec = 60
	}
	if cfg.HistorySize < 30 {
		cfg.HistorySize = 30
	}
	if cfg.HistorySize > 720 {
		cfg.HistorySize = 720
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settings = cfg
	return writeAtomicJSON(s.SettingsPath(), cfg, 0o644)
}

func ValidateInstanceID(id string) error {
	if !validIDRe.MatchString(id) {
		return fmt.Errorf("实例 ID 仅支持字母、数字、下划线与连字符，且长度不超过 63")
	}
	return nil
}

func GenerateID(prefix string) string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	clean := regexp.MustCompile(`[^a-zA-Z0-9_-]+`).ReplaceAllString(prefix, "-")
	clean = strings.Trim(clean, "-_")
	if clean == "" {
		clean = "et"
	}
	if len(clean) > 24 {
		clean = clean[:24]
	}
	return strings.ToLower(clean) + "-" + hex.EncodeToString(b[:])
}

// ParseRPCPortal extracts rpc_portal from TOML text, falling back to 127.0.0.1:15888.
func ParseRPCPortal(tomlText string) string {
	m := rpcPortalRe.FindStringSubmatch(tomlText)
	if len(m) == 2 && strings.TrimSpace(m[1]) != "" {
		v := strings.TrimSpace(m[1])
		if strings.HasPrefix(v, "0.0.0.0:") {
			return "127.0.0.1:" + strings.TrimPrefix(v, "0.0.0.0:")
		}
		if !strings.Contains(v, ":") {
			return "127.0.0.1:" + v
		}
		return v
	}
	return "127.0.0.1:15888"
}

// ParseFileLogDir extracts file_log_dir from TOML text if set.
func ParseFileLogDir(tomlText string) string {
	m := fileLogDirRe.FindStringSubmatch(tomlText)
	if len(m) == 2 {
		return strings.TrimSpace(m[1])
	}
	return ""
}

// ParseInstanceName extracts instance_name from TOML text if set.
func ParseInstanceName(tomlText string) string {
	m := instNameRe.FindStringSubmatch(tomlText)
	if len(m) == 2 {
		return strings.TrimSpace(m[1])
	}
	return ""
}

// NormalizeLineEndings converts CRLF to LF for clean TOML handling.
func NormalizeLineEndings(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return s
}

// DefaultConfigTOML returns a safe DSM 7 no_tun template config.
func DefaultConfigTOML(name, rpcPortal, logDir string) string {
	if name == "" {
		name = "default"
	}
	if rpcPortal == "" {
		rpcPortal = "127.0.0.1:15888"
	}
	hostname, _ := os.Hostname()
	if hostname == "" {
		hostname = "synology-nas"
	}
	return fmt.Sprintf(`hostname = %q
instance_name = %q
ipv4 = "10.126.126.1/24"
dhcp = false
listeners = [
    "tcp://0.0.0.0:11010",
    "udp://0.0.0.0:11010",
    "wg://0.0.0.0:11011",
    "quic://0.0.0.0:11012",
]
rpc_portal = %q
rpc_portal_whitelist = "127.0.0.1,::1/128"
console_log_level = "warn"
file_log_level = "info"
file_log_dir = %q
file_log_size = 20
file_log_count = 3

[network_identity]
network_name = "my-easytier-net"
network_secret = "change-this-secret"

# 初始连接节点示例（按需取消注释或修改）
# [[peer]]
# uri = "tcp://public.easytier.top:11010"

# 子网代理示例（暴露局域网给组网内其他设备）
# [[proxy_network]]
# cidr = "192.168.1.0/24"

[flags]
default_protocol = "udp"
# 群晖 DSM 7 非 root 套件默认启用 no_tun = true 即可免特权运行（支持中继/子网代理/SOCKS5/端口转发）
# 如需内核 TUN 网卡模式，请先在「系统与 TUN」页按指引执行一次 TUN 授权脚本后再改为 false
no_tun = true
disable_ipv6 = false
multi_thread = true
latency_first = false
use_smoltcp = true
`, hostname, name, rpcPortal, logDir)
}

func (s *Store) ListInstances() ([]InstanceMeta, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	entries, err := os.ReadDir(filepath.Join(s.dataDir, "instances"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []InstanceMeta{}, nil
		}
		return nil, err
	}
	var list []InstanceMeta
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		meta, err := s.readMetaLocked(e.Name())
		if err != nil {
			continue
		}
		list = append(list, meta)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].CreatedAt.Equal(list[j].CreatedAt) {
			return list[i].ID < list[j].ID
		}
		return list[i].CreatedAt.Before(list[j].CreatedAt)
	})
	return list, nil
}

func (s *Store) GetInstance(id string) (InstanceMeta, error) {
	if err := ValidateInstanceID(id); err != nil {
		return InstanceMeta{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.readMetaLocked(id)
}

func (s *Store) readMetaLocked(id string) (InstanceMeta, error) {
	b, err := os.ReadFile(s.InstanceMetaPath(id))
	if err != nil {
		return InstanceMeta{}, err
	}
	var m InstanceMeta
	if err := json.Unmarshal(b, &m); err != nil {
		return InstanceMeta{}, err
	}
	if m.ID == "" {
		m.ID = id
	}
	if m.RPCPortal == "" {
		if raw, err := os.ReadFile(s.InstanceConfigPath(id)); err == nil {
			m.RPCPortal = ParseRPCPortal(string(raw))
		} else {
			m.RPCPortal = "127.0.0.1:15888"
		}
	}
	return m, nil
}

func (s *Store) ReadInstanceTOML(id string) (string, error) {
	if err := ValidateInstanceID(id); err != nil {
		return "", err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	b, err := os.ReadFile(s.InstanceConfigPath(id))
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func (s *Store) CreateInstance(meta InstanceMeta, tomlContent string) (InstanceMeta, error) {
	if meta.ID == "" {
		meta.ID = GenerateID(meta.Name)
	}
	if err := ValidateInstanceID(meta.ID); err != nil {
		return InstanceMeta{}, err
	}
	if strings.TrimSpace(meta.Name) == "" {
		meta.Name = meta.ID
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	dir := s.InstanceDir(meta.ID)
	if _, err := os.Stat(dir); err == nil {
		return InstanceMeta{}, fmt.Errorf("实例 %q 已存在", meta.ID)
	}
	if err := os.MkdirAll(s.InstanceLogDir(meta.ID), 0o755); err != nil {
		return InstanceMeta{}, err
	}

	if strings.TrimSpace(tomlContent) == "" {
		rpc := meta.RPCPortal
		if rpc == "" {
			rpc = s.nextAvailableRPCPortalLocked()
		}
		tomlContent = DefaultConfigTOML(meta.Name, rpc, s.InstanceLogDir(meta.ID))
	} else {
		tomlContent = NormalizeLineEndings(tomlContent)
	}

	meta.RPCPortal = ParseRPCPortal(tomlContent)
	now := time.Now().UTC()
	meta.CreatedAt = now
	meta.UpdatedAt = now

	if err := writeAtomicFile(s.InstanceConfigPath(meta.ID), []byte(tomlContent), 0o600); err != nil {
		return InstanceMeta{}, err
	}
	if err := writeAtomicJSON(s.InstanceMetaPath(meta.ID), meta, 0o644); err != nil {
		return InstanceMeta{}, err
	}
	return meta, nil
}

func (s *Store) UpdateInstance(id string, name, description *string, autoStart *bool, tomlContent *string) (InstanceMeta, error) {
	if err := ValidateInstanceID(id); err != nil {
		return InstanceMeta{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	meta, err := s.readMetaLocked(id)
	if err != nil {
		return InstanceMeta{}, err
	}
	if name != nil && strings.TrimSpace(*name) != "" {
		meta.Name = strings.TrimSpace(*name)
	}
	if description != nil {
		meta.Description = strings.TrimSpace(*description)
	}
	if autoStart != nil {
		meta.AutoStart = *autoStart
	}

	if tomlContent != nil {
		normalized := NormalizeLineEndings(*tomlContent)
		// Backup existing config before overwriting
		cfgPath := s.InstanceConfigPath(id)
		if oldBytes, err := os.ReadFile(cfgPath); err == nil && string(oldBytes) != normalized {
			bakDir := filepath.Join(s.InstanceDir(id), "backups")
			_ = os.MkdirAll(bakDir, 0o755)
			bakName := fmt.Sprintf("config-%s.toml", time.Now().Format("20060102-150405"))
			_ = os.WriteFile(filepath.Join(bakDir, bakName), oldBytes, 0o600)
			s.pruneBackupsLocked(bakDir, 15)
		}
		if err := writeAtomicFile(cfgPath, []byte(normalized), 0o600); err != nil {
			return InstanceMeta{}, err
		}
		meta.RPCPortal = ParseRPCPortal(normalized)
	}

	meta.UpdatedAt = time.Now().UTC()
	if err := writeAtomicJSON(s.InstanceMetaPath(id), meta, 0o644); err != nil {
		return InstanceMeta{}, err
	}
	return meta, nil
}

func (s *Store) DeleteInstance(id string) error {
	if err := ValidateInstanceID(id); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return os.RemoveAll(s.InstanceDir(id))
}

type BackupInfo struct {
	Name    string    `json:"name"`
	Size    int64     `json:"size"`
	ModTime time.Time `json:"mod_time"`
}

func (s *Store) ListBackups(id string) ([]BackupInfo, error) {
	if err := ValidateInstanceID(id); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	bakDir := filepath.Join(s.InstanceDir(id), "backups")
	entries, err := os.ReadDir(bakDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []BackupInfo{}, nil
		}
		return nil, err
	}
	var out []BackupInfo
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".toml") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, BackupInfo{
			Name:    e.Name(),
			Size:    info.Size(),
			ModTime: info.ModTime().UTC(),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].ModTime.After(out[j].ModTime)
	})
	return out, nil
}

func (s *Store) ReadBackup(id, backupName string) (string, error) {
	if err := ValidateInstanceID(id); err != nil {
		return "", err
	}
	if strings.Contains(backupName, "/") || strings.Contains(backupName, "\\") || strings.Contains(backupName, "..") || !strings.HasSuffix(backupName, ".toml") {
		return "", fmt.Errorf("非法备份文件名")
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	b, err := os.ReadFile(filepath.Join(s.InstanceDir(id), "backups", backupName))
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func (s *Store) pruneBackupsLocked(bakDir string, keep int) {
	entries, err := os.ReadDir(bakDir)
	if err != nil || len(entries) <= keep {
		return
	}
	type item struct {
		name string
		mod  time.Time
	}
	var items []item
	for _, e := range entries {
		if info, err := e.Info(); err == nil && !e.IsDir() {
			items = append(items, item{name: e.Name(), mod: info.ModTime()})
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].mod.After(items[j].mod) })
	for i := keep; i < len(items); i++ {
		_ = os.Remove(filepath.Join(bakDir, items[i].name))
	}
}

func (s *Store) nextAvailableRPCPortalLocked() string {
	used := map[string]bool{}
	entries, _ := os.ReadDir(filepath.Join(s.dataDir, "instances"))
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if m, err := s.readMetaLocked(e.Name()); err == nil && m.RPCPortal != "" {
			used[m.RPCPortal] = true
		}
	}
	for port := 15888; port < 15988; port++ {
		cand := fmt.Sprintf("127.0.0.1:%d", port)
		if !used[cand] {
			return cand
		}
	}
	return "127.0.0.1:15888"
}

func writeAtomicJSON(path string, v any, perm os.FileMode) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	return writeAtomicFile(path, b, perm)
}

func writeAtomicFile(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return os.Rename(tmpName, path)
}
