package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const DefaultDockerEndpoint = "unix:///var/run/docker.sock"

type AuthSettings struct {
	Enabled          bool   `json:"enabled"`
	ExternalOnly     bool   `json:"external_only"`
	Mode             string `json:"mode"` // "dsm" or "oidc"
	DSMURL           string `json:"dsm_url"`
	SessionHours     int    `json:"session_hours"`
	AllowedUsers     string `json:"allowed_users,omitempty"`
	OIDCIssuer       string `json:"oidc_issuer,omitempty"`
	OIDCClientID     string `json:"oidc_client_id,omitempty"`
	OIDCClientSecret string `json:"oidc_client_secret,omitempty"`
	OIDCRedirectURL  string `json:"oidc_redirect_url,omitempty"`
}

type Settings struct {
	PortalTitle     string       `json:"portal_title"`
	DockerEndpoint  string       `json:"docker_endpoint"`
	DefaultHost     string       `json:"default_host"`
	DefaultProtocol string       `json:"default_protocol"`
	PreferDomain    bool         `json:"prefer_domain"`
	ShowStopped     bool         `json:"show_stopped"`
	ShowNonWeb      bool         `json:"show_non_web"`
	ViewMode        string       `json:"view_mode"`
	Theme           string       `json:"theme"`
	Style           string       `json:"style"`
	AutoRefreshSec  int          `json:"auto_refresh_sec"`
	Auth            AuthSettings `json:"auth"`
}

type AppOverride struct {
	Name        string `json:"name,omitempty"`
	URL         string `json:"url,omitempty"`
	Protocol    string `json:"protocol,omitempty"`
	Port        int    `json:"port,omitempty"`
	Path        string `json:"path,omitempty"`
	Icon        string `json:"icon,omitempty"`
	Category    string `json:"category,omitempty"`
	Description string `json:"description,omitempty"`
	APIKey      string `json:"api_key,omitempty"`
	Pinned      bool   `json:"pinned,omitempty"`
	Hidden      bool   `json:"hidden,omitempty"`
	Order       int    `json:"order,omitempty"`
}

type CustomApp struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	URL         string `json:"url"`
	Icon        string `json:"icon,omitempty"`
	Category    string `json:"category,omitempty"`
	Description string `json:"description,omitempty"`
	APIKey      string `json:"api_key,omitempty"`
	Pinned      bool   `json:"pinned,omitempty"`
	Order       int    `json:"order,omitempty"`
}

type Data struct {
	Settings   Settings               `json:"settings"`
	Overrides  map[string]AppOverride `json:"overrides"`
	CustomApps []CustomApp            `json:"custom_apps"`
}

func DefaultData() Data {
	return Data{
		Settings: Settings{
			PortalTitle:     "Docker 应用门户",
			DockerEndpoint:  DefaultDockerEndpoint,
			DefaultHost:     "",
			DefaultProtocol: "http",
			PreferDomain:    true,
			ShowStopped:     true,
			ShowNonWeb:      true,
			ViewMode:        "grid",
			Theme:           "auto",
			Style:           "sonoma",
			AutoRefreshSec:  30,
			Auth: AuthSettings{
				Enabled:      true,
				ExternalOnly: true,
				Mode:         "dsm",
				DSMURL:       "http://127.0.0.1:5000",
				SessionHours: 168,
			},
		},
		Overrides:  map[string]AppOverride{},
		CustomApps: []CustomApp{},
	}
}

type Store struct {
	mu       sync.RWMutex
	dataDir  string
	filePath string
	data     Data
}

func NewStore(dataDir string) (*Store, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(dataDir, "icons"), 0o755); err != nil {
		return nil, err
	}
	s := &Store{
		dataDir:  dataDir,
		filePath: filepath.Join(dataDir, "config.json"),
		data:     DefaultData(),
	}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) DataDir() string {
	return s.dataDir
}

func (s *Store) IconsDir() string {
	return filepath.Join(s.dataDir, "icons")
}

func (s *Store) load() error {
	raw, err := os.ReadFile(s.filePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return s.saveLocked()
		}
		return err
	}
	d := DefaultData()
	if err := json.Unmarshal(raw, &d); err != nil {
		return err
	}
	normalizeData(&d)
	s.data = d
	return nil
}

func normalizeData(d *Data) {
	if d.Settings.PortalTitle == "" {
		d.Settings.PortalTitle = "Docker 应用门户"
	}
	if d.Settings.DockerEndpoint == "" {
		d.Settings.DockerEndpoint = DefaultDockerEndpoint
	}
	if d.Settings.DefaultProtocol != "http" && d.Settings.DefaultProtocol != "https" {
		d.Settings.DefaultProtocol = "http"
	}
	if d.Settings.ViewMode != "grid" && d.Settings.ViewMode != "card" {
		d.Settings.ViewMode = "grid"
	}
	if d.Settings.Theme != "auto" && d.Settings.Theme != "light" && d.Settings.Theme != "dark" {
		d.Settings.Theme = "auto"
	}
	switch d.Settings.Style {
	case "sonoma", "dsm", "bento", "cyber", "nord":
	default:
		d.Settings.Style = "sonoma"
	}
	if d.Settings.AutoRefreshSec < 0 {
		d.Settings.AutoRefreshSec = 0
	}
	if d.Settings.Auth.Mode != "dsm" && d.Settings.Auth.Mode != "oidc" {
		d.Settings.Auth.Mode = "dsm"
	}
	if strings.TrimSpace(d.Settings.Auth.DSMURL) == "" {
		d.Settings.Auth.DSMURL = "http://127.0.0.1:5000"
	}
	if d.Settings.Auth.SessionHours <= 0 {
		d.Settings.Auth.SessionHours = 168
	}
	if d.Overrides == nil {
		d.Overrides = map[string]AppOverride{}
	}
	if d.CustomApps == nil {
		d.CustomApps = []CustomApp{}
	}
}

func (s *Store) saveLocked() error {
	raw, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.filePath + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.filePath)
}

func (s *Store) Snapshot() Data {
	s.mu.RLock()
	defer s.mu.RUnlock()

	cp := Data{
		Settings:   s.data.Settings,
		Overrides:  make(map[string]AppOverride, len(s.data.Overrides)),
		CustomApps: make([]CustomApp, len(s.data.CustomApps)),
	}
	for k, v := range s.data.Overrides {
		cp.Overrides[k] = v
	}
	copy(cp.CustomApps, s.data.CustomApps)
	return cp
}

func (s *Store) UpdateSettings(settings Settings) (Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.Settings = settings
	normalizeData(&s.data)
	if err := s.saveLocked(); err != nil {
		return Settings{}, err
	}
	return s.data.Settings, nil
}

func (s *Store) SetOverride(key string, ov AppOverride) error {
	if key == "" {
		return errors.New("override key is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.Overrides[key] = ov
	return s.saveLocked()
}

func (s *Store) DeleteOverride(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.data.Overrides, key)
	return s.saveLocked()
}

func (s *Store) UpsertCustomApp(app CustomApp) error {
	if app.ID == "" || app.Name == "" || app.URL == "" {
		return errors.New("id, name and url are required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.data.CustomApps {
		if s.data.CustomApps[i].ID == app.ID {
			s.data.CustomApps[i] = app
			return s.saveLocked()
		}
	}
	s.data.CustomApps = append(s.data.CustomApps, app)
	return s.saveLocked()
}

func (s *Store) DeleteCustomApp(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.data.CustomApps[:0]
	for _, a := range s.data.CustomApps {
		if a.ID != id {
			out = append(out, a)
		}
	}
	s.data.CustomApps = out
	return s.saveLocked()
}


func (s *Store) UpdateOrder(order map[string]int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, idx := range order {
		matchedCustom := false
		for i := range s.data.CustomApps {
			if "custom:"+s.data.CustomApps[i].ID == key {
				s.data.CustomApps[i].Order = idx
				matchedCustom = true
				break
			}
		}
		if !matchedCustom {
			ov := s.data.Overrides[key]
			ov.Order = idx
			s.data.Overrides[key] = ov
		}
	}
	return s.saveLocked()
}

// ImportData replaces non-secret settings, overrides, and custom apps from a backup JSON payload.
// Existing API keys and OIDC client secret are preserved when omitted in the imported payload.
func (s *Store) ImportData(in Data) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if strings.TrimSpace(in.Settings.Auth.OIDCClientSecret) == "" {
		in.Settings.Auth.OIDCClientSecret = s.data.Settings.Auth.OIDCClientSecret
	}
	for k, ov := range in.Overrides {
		if strings.TrimSpace(ov.APIKey) == "" {
			if prev, ok := s.data.Overrides[k]; ok && prev.APIKey != "" {
				ov.APIKey = prev.APIKey
				in.Overrides[k] = ov
			}
		}
	}
	normalizeData(&in)
	s.data = in
	return s.saveLocked()
}

