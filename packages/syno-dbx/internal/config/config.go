package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

const (
	DefaultConsoleAddr  = ":9885"
	DefaultDBXPort      = 4224
	DefaultDBXBindAddr  = "0.0.0.0"
	DefaultBasePath     = "/"
	DefaultCaptchaMode  = "auto"
	DefaultMaxUploadMB  = 1024
	DefaultRustLog      = "dbx_web=info,tower_http=info"
	DefaultDockerSocket = "unix:///var/run/docker.sock"
)

// AuthSettings controls access to the SynoDBX management console (:9885).
// Note that DBX itself (:4224) enforces its own independent login protection.
type AuthSettings struct {
	Enabled      bool   `json:"enabled"`
	ExternalOnly bool   `json:"external_only"`
	DSMURL       string `json:"dsm_url"`
	SessionHours int    `json:"session_hours"`
	AllowedUsers string `json:"allowed_users,omitempty"`
}

// DBXSettings holds runtime settings translated into dbx-web-bin environment variables.
type DBXSettings struct {
	AutoStart             bool   `json:"auto_start"`
	Port                  int    `json:"port"`
	BindAddr              string `json:"bind_addr"`
	PublicBasePath        string `json:"public_base_path"`
	Password              string `json:"password,omitempty"`
	DisablePassword       bool   `json:"disable_password"`
	DisablePasswordViewer bool   `json:"disable_password_viewer"`
	CaptchaMode           string `json:"captcha_mode"` // auto | always | off
	WebCookieSecure       bool   `json:"web_cookie_secure"`
	MaxUploadMB           int    `json:"max_upload_mb"`
	WebMCPToken           string `json:"web_mcp_token,omitempty"`
	WebMCPAllowedHosts    string `json:"web_mcp_allowed_hosts,omitempty"`
	WebMCPAllowedOrigins  string `json:"web_mcp_allowed_origins,omitempty"`
	BackupRoot            string `json:"backup_root,omitempty"`
	JavaBin               string `json:"java_bin,omitempty"`
	DocsNotesRoots        string `json:"docs_notes_roots,omitempty"`
	RustLog               string `json:"rust_log"`
}

// Settings holds both the DBX engine settings and SynoDBX console settings.
type Settings struct {
	DBX            DBXSettings  `json:"dbx"`
	DockerEndpoint string       `json:"docker_endpoint"`
	Auth           AuthSettings `json:"auth"`
}

// PublicSettings is a redacted view safe to return to the UI (masks secrets while indicating presence).
type PublicDBXSettings struct {
	AutoStart             bool   `json:"auto_start"`
	Port                  int    `json:"port"`
	BindAddr              string `json:"bind_addr"`
	PublicBasePath        string `json:"public_base_path"`
	HasPassword           bool   `json:"has_password"`
	Password              string `json:"password,omitempty"` // always empty on GET; accepted on PUT
	ClearPassword         bool   `json:"clear_password,omitempty"`
	DisablePassword       bool   `json:"disable_password"`
	DisablePasswordViewer bool   `json:"disable_password_viewer"`
	CaptchaMode           string `json:"captcha_mode"`
	WebCookieSecure       bool   `json:"web_cookie_secure"`
	MaxUploadMB           int    `json:"max_upload_mb"`
	HasWebMCPToken        bool   `json:"has_web_mcp_token"`
	WebMCPToken           string `json:"web_mcp_token,omitempty"` // masked or provided on PUT
	ClearWebMCPToken      bool   `json:"clear_web_mcp_token,omitempty"`
	WebMCPAllowedHosts    string `json:"web_mcp_allowed_hosts,omitempty"`
	WebMCPAllowedOrigins  string `json:"web_mcp_allowed_origins,omitempty"`
	BackupRoot            string `json:"backup_root,omitempty"`
	JavaBin               string `json:"java_bin,omitempty"`
	DocsNotesRoots        string `json:"docs_notes_roots,omitempty"`
	RustLog               string `json:"rust_log"`
}

type PublicSettings struct {
	DBX            PublicDBXSettings `json:"dbx"`
	DockerEndpoint string            `json:"docker_endpoint"`
	Auth           AuthSettings      `json:"auth"`
}

func DefaultSettings() Settings {
	return Settings{
		DBX: DBXSettings{
			AutoStart:      true,
			Port:           DefaultDBXPort,
			BindAddr:       DefaultDBXBindAddr,
			PublicBasePath: DefaultBasePath,
			CaptchaMode:    DefaultCaptchaMode,
			MaxUploadMB:    DefaultMaxUploadMB,
			RustLog:        DefaultRustLog,
		},
		DockerEndpoint: DefaultDockerSocket,
		Auth: AuthSettings{
			Enabled:      true,
			ExternalOnly: true,
			DSMURL:       "http://127.0.0.1:5000",
			SessionHours: 168,
		},
	}
}

// Store persists SynoDBX configuration inside $SYNOPKG_PKGVAR/config.json.
type Store struct {
	mu       sync.RWMutex
	dataDir  string
	filePath string
	settings Settings
}

func NewStore(dataDir string) (*Store, error) {
	if strings.TrimSpace(dataDir) == "" {
		dataDir = "./data"
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(dataDir, "dbx-data"), 0o700); err != nil {
		return nil, err
	}

	s := &Store{
		dataDir:  dataDir,
		filePath: filepath.Join(dataDir, "config.json"),
		settings: DefaultSettings(),
	}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) DataDir() string {
	return s.dataDir
}

func (s *Store) DBXDataDir() string {
	return filepath.Join(s.dataDir, "dbx-data")
}

func (s *Store) ConfigPath() string {
	return s.filePath
}

func (s *Store) load() error {
	raw, err := os.ReadFile(s.filePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return s.saveLocked()
		}
		return err
	}
	var loaded Settings
	if err := json.Unmarshal(raw, &loaded); err != nil {
		return fmt.Errorf("parse config.json: %w", err)
	}
	s.settings = normalizeSettings(loaded)
	return nil
}

func (s *Store) saveLocked() error {
	data, err := json.MarshalIndent(s.settings, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.filePath + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.filePath)
}

func (s *Store) Get() Settings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.settings
}

func (s *Store) GetPublic() PublicSettings {
	cfg := s.Get()
	return PublicSettings{
		DBX: PublicDBXSettings{
			AutoStart:             cfg.DBX.AutoStart,
			Port:                  cfg.DBX.Port,
			BindAddr:              cfg.DBX.BindAddr,
			PublicBasePath:        cfg.DBX.PublicBasePath,
			HasPassword:           cfg.DBX.Password != "",
			DisablePassword:       cfg.DBX.DisablePassword,
			DisablePasswordViewer: cfg.DBX.DisablePasswordViewer,
			CaptchaMode:           cfg.DBX.CaptchaMode,
			WebCookieSecure:       cfg.DBX.WebCookieSecure,
			MaxUploadMB:           cfg.DBX.MaxUploadMB,
			HasWebMCPToken:        cfg.DBX.WebMCPToken != "",
			WebMCPAllowedHosts:    cfg.DBX.WebMCPAllowedHosts,
			WebMCPAllowedOrigins:  cfg.DBX.WebMCPAllowedOrigins,
			BackupRoot:            cfg.DBX.BackupRoot,
			JavaBin:               cfg.DBX.JavaBin,
			DocsNotesRoots:        cfg.DBX.DocsNotesRoots,
			RustLog:               cfg.DBX.RustLog,
		},
		DockerEndpoint: cfg.DockerEndpoint,
		Auth:           cfg.Auth,
	}
}

// UpdatePublic validates and saves user-submitted public settings while preserving existing secrets unless explicitly changed.
func (s *Store) UpdatePublic(in PublicSettings) (Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	next := s.settings
	next.DBX.AutoStart = in.DBX.AutoStart
	next.DBX.Port = in.DBX.Port
	next.DBX.BindAddr = in.DBX.BindAddr
	next.DBX.PublicBasePath = in.DBX.PublicBasePath
	next.DBX.DisablePassword = in.DBX.DisablePassword
	next.DBX.DisablePasswordViewer = in.DBX.DisablePasswordViewer
	next.DBX.CaptchaMode = in.DBX.CaptchaMode
	next.DBX.WebCookieSecure = in.DBX.WebCookieSecure
	next.DBX.MaxUploadMB = in.DBX.MaxUploadMB
	next.DBX.WebMCPAllowedHosts = in.DBX.WebMCPAllowedHosts
	next.DBX.WebMCPAllowedOrigins = in.DBX.WebMCPAllowedOrigins
	next.DBX.BackupRoot = in.DBX.BackupRoot
	next.DBX.JavaBin = in.DBX.JavaBin
	next.DBX.DocsNotesRoots = in.DBX.DocsNotesRoots
	next.DBX.RustLog = in.DBX.RustLog

	if in.DBX.ClearPassword {
		next.DBX.Password = ""
	} else if strings.TrimSpace(in.DBX.Password) != "" {
		next.DBX.Password = in.DBX.Password
	}

	if in.DBX.ClearWebMCPToken {
		next.DBX.WebMCPToken = ""
	} else if strings.TrimSpace(in.DBX.WebMCPToken) != "" {
		next.DBX.WebMCPToken = strings.TrimSpace(in.DBX.WebMCPToken)
	}

	if strings.TrimSpace(in.DockerEndpoint) != "" {
		next.DockerEndpoint = strings.TrimSpace(in.DockerEndpoint)
	}
	next.Auth = in.Auth

	next = normalizeSettings(next)
	if err := ValidateSettings(next); err != nil {
		return Settings{}, err
	}

	s.settings = next
	if err := s.saveLocked(); err != nil {
		return Settings{}, err
	}
	return next, nil
}

// UpdateRaw replaces settings directly (used by init-config).
func (s *Store) UpdateRaw(next Settings) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	next = normalizeSettings(next)
	if err := ValidateSettings(next); err != nil {
		return err
	}
	s.settings = next
	return s.saveLocked()
}

// RotateWebMCPToken generates a new high-entropy bearer token and persists it.
func (s *Store) RotateWebMCPToken() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	tok := "dbx_" + hex.EncodeToString(buf)
	s.settings.DBX.WebMCPToken = tok
	if err := s.saveLocked(); err != nil {
		return "", err
	}
	return tok, nil
}

func normalizeSettings(s Settings) Settings {
	if s.DBX.Port <= 0 {
		s.DBX.Port = DefaultDBXPort
	}
	s.DBX.BindAddr = strings.TrimSpace(s.DBX.BindAddr)
	if s.DBX.BindAddr == "" {
		s.DBX.BindAddr = DefaultDBXBindAddr
	}
	s.DBX.PublicBasePath = normalizeBasePath(s.DBX.PublicBasePath)
	s.DBX.CaptchaMode = strings.ToLower(strings.TrimSpace(s.DBX.CaptchaMode))
	switch s.DBX.CaptchaMode {
	case "auto", "always", "off":
	default:
		s.DBX.CaptchaMode = DefaultCaptchaMode
	}
	if s.DBX.MaxUploadMB <= 0 {
		s.DBX.MaxUploadMB = DefaultMaxUploadMB
	}
	s.DBX.RustLog = strings.TrimSpace(s.DBX.RustLog)
	if s.DBX.RustLog == "" {
		s.DBX.RustLog = DefaultRustLog
	}
	s.DBX.BackupRoot = strings.TrimSpace(s.DBX.BackupRoot)
	s.DBX.JavaBin = strings.TrimSpace(s.DBX.JavaBin)
	s.DBX.DocsNotesRoots = strings.TrimSpace(s.DBX.DocsNotesRoots)
	s.DBX.WebMCPToken = strings.TrimSpace(s.DBX.WebMCPToken)
	s.DBX.WebMCPAllowedHosts = strings.TrimSpace(s.DBX.WebMCPAllowedHosts)
	s.DBX.WebMCPAllowedOrigins = strings.TrimSpace(s.DBX.WebMCPAllowedOrigins)

	s.DockerEndpoint = strings.TrimSpace(s.DockerEndpoint)
	if s.DockerEndpoint == "" {
		s.DockerEndpoint = DefaultDockerSocket
	}
	s.Auth.DSMURL = strings.TrimSpace(s.Auth.DSMURL)
	if s.Auth.DSMURL == "" {
		s.Auth.DSMURL = "http://127.0.0.1:5000"
	}
	if s.Auth.SessionHours <= 0 {
		s.Auth.SessionHours = 168
	}
	return s
}

func normalizeBasePath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" || p == "/" {
		return "/"
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	p = strings.TrimRight(p, "/")
	if p == "" {
		return "/"
	}
	return p
}

// ValidateSettings checks network, path, and DBX-specific invariants before persisting.
func ValidateSettings(s Settings) error {
	if s.DBX.Port < 1 || s.DBX.Port > 65535 {
		return fmt.Errorf("DBX 监听端口必须在 1-65535 之间（当前: %d）", s.DBX.Port)
	}
	if s.DBX.Port == 9885 {
		return errors.New("DBX 端口不能与 SynoDBX 套件控制台端口 (9885) 冲突")
	}
	if net.ParseIP(s.DBX.BindAddr) == nil {
		return fmt.Errorf("DBX_BIND_ADDR 必须是合法 IP 地址（如 0.0.0.0 或 127.0.0.1），当前: %q", s.DBX.BindAddr)
	}
	if strings.ContainsAny(s.DBX.PublicBasePath, " \t\r\n?#") {
		return errors.New("DBX_PUBLIC_BASE_PATH 不能包含空格、? 或 #")
	}
	if s.DBX.MaxUploadMB < 1 || s.DBX.MaxUploadMB > 65536 {
		return fmt.Errorf("最大上传大小应在 1-65536 MB 之间")
	}
	if s.DBX.WebMCPToken != "" && strings.ContainsAny(s.DBX.WebMCPToken, " \t\r\n") {
		return errors.New("DBX_WEB_MCP_TOKEN 不能包含空白字符")
	}
	if s.DBX.BackupRoot != "" && !filepath.IsAbs(s.DBX.BackupRoot) {
		return errors.New("DBX_BACKUP_ROOT 必须是绝对路径")
	}
	if s.DBX.JavaBin != "" && !filepath.IsAbs(s.DBX.JavaBin) {
		return errors.New("DBX_JAVA_BIN 必须是绝对路径")
	}
	return nil
}

// BuildDBXEnv constructs the clean environment slice for dbx-web-bin.
// Note: DBX_PASSWORD is only emitted when non-empty, because dbx-web hashes any present DBX_PASSWORD env var.
func BuildDBXEnv(baseEnv []string, dataDir string, s DBXSettings) []string {
	s = normalizeSettings(Settings{DBX: s}).DBX
	envMap := make(map[string]string, len(baseEnv)+16)
	for _, kv := range baseEnv {
		if k, v, ok := strings.Cut(kv, "="); ok {
			envMap[k] = v
		}
	}

	// Clear any inherited DBX_* overrides so config.json is authoritative.
	for k := range envMap {
		if strings.HasPrefix(k, "DBX_") {
			delete(envMap, k)
		}
	}

	dbxDataDir := filepath.Join(dataDir, "dbx-data")
	envMap["DBX_PORT"] = strconv.Itoa(s.Port)
	envMap["DBX_BIND_ADDR"] = s.BindAddr
	envMap["DBX_DATA_DIR"] = dbxDataDir
	envMap["DBX_PUBLIC_BASE_PATH"] = s.PublicBasePath
	envMap["DBX_WEB_CAPTCHA"] = s.CaptchaMode
	envMap["DBX_MAX_UPLOAD_MB"] = strconv.Itoa(s.MaxUploadMB)
	envMap["RUST_LOG"] = s.RustLog

	if s.BackupRoot != "" {
		envMap["DBX_BACKUP_ROOT"] = s.BackupRoot
	} else {
		envMap["DBX_BACKUP_ROOT"] = filepath.Join(dbxDataDir, "backups")
	}

	if s.DisablePassword {
		envMap["DBX_DISABLE_PASSWORD"] = "1"
	} else if s.Password != "" {
		envMap["DBX_PASSWORD"] = s.Password
	}

	if s.DisablePasswordViewer {
		envMap["DBX_DISABLE_PASSWORD_VIEWER"] = "1"
	}
	if s.WebCookieSecure {
		envMap["DBX_WEB_COOKIE_SECURE"] = "1"
	}
	if s.WebMCPToken != "" {
		envMap["DBX_WEB_MCP_TOKEN"] = s.WebMCPToken
		if s.WebMCPAllowedHosts != "" {
			envMap["DBX_WEB_MCP_ALLOWED_HOSTS"] = s.WebMCPAllowedHosts
		}
		if s.WebMCPAllowedOrigins != "" {
			envMap["DBX_WEB_MCP_ALLOWED_ORIGINS"] = s.WebMCPAllowedOrigins
		}
	}
	if s.JavaBin != "" {
		envMap["DBX_JAVA_BIN"] = s.JavaBin
	}
	if s.DocsNotesRoots != "" {
		envMap["DBX_DOCS_NOTES_ROOTS"] = s.DocsNotesRoots
	}

	out := make([]string, 0, len(envMap))
	for k, v := range envMap {
		out = append(out, k+"="+v)
	}
	return out
}
