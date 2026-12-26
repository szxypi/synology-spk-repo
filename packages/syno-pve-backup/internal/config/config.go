package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

const (
	DefaultListenPort = 9886
	DefaultKeepCount  = 5
)

var safeIDPattern = regexp.MustCompile(`^[a-zA-Z0-9._-]+$`)

type AuthSettings struct {
	Enabled      bool   `json:"enabled"`
	ExternalOnly bool   `json:"external_only"`
	DSMURL       string `json:"dsm_url"`
	AllowedUsers string `json:"allowed_users"`
	SessionHours int    `json:"session_hours"`
}

type Node struct {
	ID                 string `json:"id"`
	Name               string `json:"name"`
	Host               string `json:"host"`
	APIPort            int    `json:"api_port"`
	APIURL             string `json:"api_url"`
	InsecureTLS        bool   `json:"insecure_tls"`
	APITokenID         string `json:"api_token_id,omitempty"`
	APITokenSecret     string `json:"api_token_secret,omitempty"`
	SSHHost            string `json:"ssh_host"`
	SSHPort            int    `json:"ssh_port"`
	SSHUser            string `json:"ssh_user"`
	SSHKeyPath         string `json:"ssh_key_path,omitempty"`
	DefaultMode        string `json:"default_mode"`
	DefaultCompress    string `json:"default_compress"`
	IncludeHostConfig  bool   `json:"include_host_config"`
	Notes              string `json:"notes,omitempty"`
	HasAPITokenSecret  bool   `json:"has_api_token_secret,omitempty"`
}

type Schedule struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	Enabled           bool   `json:"enabled"`
	NodeID            string `json:"node_id"`
	AllVMs            bool   `json:"all_vms"`
	VMIDs             []int  `json:"vmids,omitempty"`
	Kind              string `json:"kind"` // "daily", "weekly", "interval"
	TimeOfDay         string `json:"time_of_day,omitempty"` // "03:00"
	Weekday           int    `json:"weekday"`               // 0=Sun..6=Sat for weekly
	IntervalHours     int    `json:"interval_hours,omitempty"`
	Mode              string `json:"mode"`     // "snapshot", "suspend", "stop"
	Compress          string `json:"compress"` // "zstd", "gzip", "lzo"
	KeepCount         int    `json:"keep_count"`
	IncludeHostConfig bool   `json:"include_host_config"`
	LastRunAt         string `json:"last_run_at,omitempty"`
	LastStatus        string `json:"last_status,omitempty"`
	LastJobID         string `json:"last_job_id,omitempty"`
}

type Config struct {
	BackupDir        string       `json:"backup_dir"`
	DefaultKeepCount int          `json:"default_keep_count"`
	Auth             AuthSettings `json:"auth"`
	Nodes            []Node       `json:"nodes"`
	Schedules        []Schedule   `json:"schedules"`
}

type Store struct {
	mu      sync.RWMutex
	dataDir string
	path    string
	cfg     Config
}

func DefaultConfig(dataDir string) Config {
	return Config{
		BackupDir:        filepath.Join(dataDir, "backups"),
		DefaultKeepCount: DefaultKeepCount,
		Auth: AuthSettings{
			Enabled:      false,
			ExternalOnly: false,
			DSMURL:       "http://127.0.0.1:5000",
			SessionHours: 168,
		},
		Nodes:     []Node{},
		Schedules: []Schedule{},
	}
}

func NewID(prefix string) string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	if prefix == "" {
		return hex.EncodeToString(b)
	}
	return prefix + "-" + hex.EncodeToString(b)
}

func OpenStore(dataDir string) (*Store, error) {
	if err := os.MkdirAll(dataDir, 0o750); err != nil {
		return nil, err
	}
	path := filepath.Join(dataDir, "config.json")
	s := &Store{
		dataDir: dataDir,
		path:    path,
		cfg:     DefaultConfig(dataDir),
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if err := s.saveLocked(); err != nil {
				return nil, err
			}
			return s, nil
		}
		return nil, err
	}
	var loaded Config
	if err := json.Unmarshal(raw, &loaded); err != nil {
		return nil, fmt.Errorf("解析配置文件失败: %w", err)
	}
	normalizeConfig(&loaded, dataDir)
	s.cfg = loaded
	return s, nil
}

func normalizeConfig(c *Config, dataDir string) {
	if strings.TrimSpace(c.BackupDir) == "" {
		c.BackupDir = filepath.Join(dataDir, "backups")
	}
	if c.DefaultKeepCount <= 0 {
		c.DefaultKeepCount = DefaultKeepCount
	}
	if strings.TrimSpace(c.Auth.DSMURL) == "" {
		c.Auth.DSMURL = "http://127.0.0.1:5000"
	}
	if c.Auth.SessionHours <= 0 {
		c.Auth.SessionHours = 168
	}
	if c.Nodes == nil {
		c.Nodes = []Node{}
	}
	if c.Schedules == nil {
		c.Schedules = []Schedule{}
	}
	for i := range c.Nodes {
		normalizeNode(&c.Nodes[i])
	}
	for i := range c.Schedules {
		normalizeSchedule(&c.Schedules[i], c.DefaultKeepCount)
	}
}

func normalizeNode(n *Node) {
	if n.ID == "" {
		n.ID = NewID("node")
	}
	n.Host = strings.TrimSpace(n.Host)
	if n.APIPort <= 0 {
		n.APIPort = 8006
	}
	if n.APIURL == "" && n.Host != "" {
		n.APIURL = fmt.Sprintf("https://%s:%d", n.Host, n.APIPort)
	}
	n.APIURL = strings.TrimRight(strings.TrimSpace(n.APIURL), "/")
	if n.SSHHost == "" {
		n.SSHHost = n.Host
	}
	if n.SSHPort <= 0 {
		n.SSHPort = 22
	}
	if n.SSHUser == "" {
		n.SSHUser = "root"
	}
	n.DefaultMode = normalizeMode(n.DefaultMode)
	n.DefaultCompress = normalizeCompress(n.DefaultCompress)
	n.HasAPITokenSecret = strings.TrimSpace(n.APITokenSecret) != ""
}

func normalizeSchedule(s *Schedule, defaultKeep int) {
	if s.ID == "" {
		s.ID = NewID("sched")
	}
	if s.Kind == "" {
		s.Kind = "daily"
	}
	if s.Kind == "daily" || s.Kind == "weekly" {
		if strings.TrimSpace(s.TimeOfDay) == "" {
			s.TimeOfDay = "03:00"
		}
	}
	if s.Kind == "interval" && s.IntervalHours <= 0 {
		s.IntervalHours = 24
	}
	if s.Weekday < 0 || s.Weekday > 6 {
		s.Weekday = 0
	}
	s.Mode = normalizeMode(s.Mode)
	s.Compress = normalizeCompress(s.Compress)
	if s.KeepCount <= 0 {
		s.KeepCount = defaultKeep
	}
}

func normalizeMode(m string) string {
	switch strings.ToLower(strings.TrimSpace(m)) {
	case "suspend":
		return "suspend"
	case "stop":
		return "stop"
	default:
		return "snapshot"
	}
}

func normalizeCompress(c string) string {
	switch strings.ToLower(strings.TrimSpace(c)) {
	case "gzip", "gz":
		return "gzip"
	case "lzo":
		return "lzo"
	default:
		return "zstd"
	}
}

func ValidateBackupDir(dir string) error {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return errors.New("备份目录不能为空")
	}
	if !filepath.IsAbs(dir) {
		return errors.New("备份目录必须为绝对路径")
	}
	cleaned := filepath.Clean(dir)
	if cleaned == "/" {
		return errors.New("备份目录不能是根目录 /")
	}
	if err := os.MkdirAll(cleaned, 0o750); err != nil {
		return fmt.Errorf("无法创建或访问目录 %s: %w", cleaned, err)
	}
	probe := filepath.Join(cleaned, ".synopve_write_test")
	if err := os.WriteFile(probe, []byte("ok"), 0o600); err != nil {
		return fmt.Errorf("目录 %s 不可写（请在 DSM 控制面板授予套件用户读写权限）: %w", cleaned, err)
	}
	_ = os.Remove(probe)
	return nil
}

func ValidateNode(n Node) error {
	if strings.TrimSpace(n.Name) == "" {
		return errors.New("节点名称不能为空")
	}
	if strings.TrimSpace(n.Host) == "" && strings.TrimSpace(n.SSHHost) == "" {
		return errors.New("节点地址不能为空")
	}
	if n.APIURL != "" {
		u, err := url.Parse(n.APIURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("无效的 PVE API 地址: %s", n.APIURL)
		}
	}
	if n.SSHPort < 1 || n.SSHPort > 65535 {
		return errors.New("SSH 端口必须在 1-65535 之间")
	}
	if n.APIPort < 1 || n.APIPort > 65535 {
		return errors.New("API 端口必须在 1-65535 之间")
	}
	if n.ID != "" && !safeIDPattern.MatchString(n.ID) {
		return errors.New("无效的节点 ID")
	}
	if strings.ContainsAny(n.SSHUser, " \t\r\n;&|$`()") || strings.ContainsAny(n.SSHHost, " \t\r\n;&|$`()") {
		return errors.New("SSH 主机或用户名包含非法字符")
	}
	return nil
}

func ValidateSchedule(s Schedule) error {
	if strings.TrimSpace(s.Name) == "" {
		return errors.New("计划名称不能为空")
	}
	if strings.TrimSpace(s.NodeID) == "" {
		return errors.New("必须选择目标 PVE 节点")
	}
	if !s.AllVMs && len(s.VMIDs) == 0 {
		return errors.New("请至少选择一个虚拟机或勾选备份全部")
	}
	switch s.Kind {
	case "daily", "weekly":
		var hh, mm int
		if n, err := fmt.Sscanf(strings.TrimSpace(s.TimeOfDay), "%d:%d", &hh, &mm); err != nil || n != 2 || hh < 0 || hh > 23 || mm < 0 || mm > 59 {
			return errors.New("执行时间格式应为 HH:MM（如 03:00）")
		}
	case "interval":
		if s.IntervalHours < 1 || s.IntervalHours > 720 {
			return errors.New("间隔小时数应在 1-720 之间")
		}
	default:
		return errors.New("不支持的计划类型")
	}
	if s.KeepCount < 1 || s.KeepCount > 365 {
		return errors.New("保留份数应在 1-365 之间")
	}
	return nil
}

func cloneNode(n Node) Node {
	return n
}

func redactNode(n Node) Node {
	out := n
	out.HasAPITokenSecret = strings.TrimSpace(n.APITokenSecret) != ""
	out.APITokenSecret = ""
	return out
}

func (s *Store) DataDir() string {
	return s.dataDir
}

func (s *Store) Get() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cloneLocked()
}

func (s *Store) GetRedacted() Config {
	cfg := s.Get()
	for i := range cfg.Nodes {
		cfg.Nodes[i] = redactNode(cfg.Nodes[i])
	}
	return cfg
}

func (s *Store) cloneLocked() Config {
	out := s.cfg
	out.Nodes = make([]Node, len(s.cfg.Nodes))
	copy(out.Nodes, s.cfg.Nodes)
	out.Schedules = make([]Schedule, len(s.cfg.Schedules))
	for i, sc := range s.cfg.Schedules {
		if len(sc.VMIDs) > 0 {
			sc.VMIDs = append([]int(nil), sc.VMIDs...)
		}
		out.Schedules[i] = sc
	}
	return out
}

func (s *Store) saveLocked() error {
	raw, err := json.MarshalIndent(s.cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func (s *Store) UpdateSettings(backupDir string, defaultKeep int, auth AuthSettings) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if strings.TrimSpace(backupDir) != "" {
		cleaned := filepath.Clean(strings.TrimSpace(backupDir))
		if err := ValidateBackupDir(cleaned); err != nil {
			return err
		}
		s.cfg.BackupDir = cleaned
	}
	if defaultKeep > 0 {
		if defaultKeep > 365 {
			return errors.New("默认保留份数应在 1-365 之间")
		}
		s.cfg.DefaultKeepCount = defaultKeep
	}
	if strings.TrimSpace(auth.DSMURL) != "" {
		auth.DSMURL = strings.TrimRight(strings.TrimSpace(auth.DSMURL), "/")
	} else {
		auth.DSMURL = "http://127.0.0.1:5000"
	}
	if auth.SessionHours <= 0 {
		auth.SessionHours = 168
	}
	s.cfg.Auth = auth
	return s.saveLocked()
}

func (s *Store) UpsertNode(n Node, keepExistingSecret bool) (Node, error) {
	normalizeNode(&n)
	if err := ValidateNode(n); err != nil {
		return Node{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.cfg.Nodes {
		if s.cfg.Nodes[i].ID == n.ID {
			if keepExistingSecret && strings.TrimSpace(n.APITokenSecret) == "" {
				n.APITokenSecret = s.cfg.Nodes[i].APITokenSecret
			}
			n.HasAPITokenSecret = strings.TrimSpace(n.APITokenSecret) != ""
			s.cfg.Nodes[i] = n
			if err := s.saveLocked(); err != nil {
				return Node{}, err
			}
			return redactNode(n), nil
		}
	}
	n.HasAPITokenSecret = strings.TrimSpace(n.APITokenSecret) != ""
	s.cfg.Nodes = append(s.cfg.Nodes, n)
	if err := s.saveLocked(); err != nil {
		return Node{}, err
	}
	return redactNode(n), nil
}

func (s *Store) DeleteNode(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := -1
	for i := range s.cfg.Nodes {
		if s.cfg.Nodes[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return errors.New("节点不存在")
	}
	s.cfg.Nodes = append(s.cfg.Nodes[:idx], s.cfg.Nodes[idx+1:]...)
	return s.saveLocked()
}

func (s *Store) GetNode(id string) (Node, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, n := range s.cfg.Nodes {
		if n.ID == id {
			return cloneNode(n), true
		}
	}
	return Node{}, false
}

func (s *Store) UpsertSchedule(sc Schedule) (Schedule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	normalizeSchedule(&sc, s.cfg.DefaultKeepCount)
	if err := ValidateSchedule(sc); err != nil {
		return Schedule{}, err
	}
	for i := range s.cfg.Schedules {
		if s.cfg.Schedules[i].ID == sc.ID {
			if sc.LastRunAt == "" {
				sc.LastRunAt = s.cfg.Schedules[i].LastRunAt
				sc.LastStatus = s.cfg.Schedules[i].LastStatus
				sc.LastJobID = s.cfg.Schedules[i].LastJobID
			}
			s.cfg.Schedules[i] = sc
			if err := s.saveLocked(); err != nil {
				return Schedule{}, err
			}
			return sc, nil
		}
	}
	s.cfg.Schedules = append(s.cfg.Schedules, sc)
	if err := s.saveLocked(); err != nil {
		return Schedule{}, err
	}
	return sc, nil
}

func (s *Store) RecordScheduleRun(id, runAt, status, jobID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.cfg.Schedules {
		if s.cfg.Schedules[i].ID == id {
			s.cfg.Schedules[i].LastRunAt = runAt
			s.cfg.Schedules[i].LastStatus = status
			s.cfg.Schedules[i].LastJobID = jobID
			return s.saveLocked()
		}
	}
	return nil
}

func (s *Store) DeleteSchedule(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := -1
	for i := range s.cfg.Schedules {
		if s.cfg.Schedules[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return errors.New("计划不存在")
	}
	s.cfg.Schedules = append(s.cfg.Schedules[:idx], s.cfg.Schedules[idx+1:]...)
	return s.saveLocked()
}
