package server

import (
	"context"
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"syno-docker-portal/internal/auth"
	"syno-docker-portal/internal/config"
	"syno-docker-portal/internal/docker"
	"syno-docker-portal/internal/synology"
)

//go:embed all:web
var webFS embed.FS

type PortalApp struct {
	Key            string               `json:"key"`
	Source         string               `json:"source"` // "docker" or "custom"
	CustomID       string               `json:"custom_id,omitempty"`
	ContainerID    string               `json:"container_id,omitempty"`
	ContainerName  string               `json:"container_name,omitempty"`
	Name           string               `json:"name"`
	Image          string               `json:"image,omitempty"`
	State          string               `json:"state"`
	Status         string               `json:"status,omitempty"`
	NetworkMode    string               `json:"network_mode,omitempty"`
	ComposeProject string               `json:"compose_project,omitempty"`
	Category       string               `json:"category"`
	Icon           string               `json:"icon"`
	Description    string               `json:"description,omitempty"`
	URL            string               `json:"url,omitempty"`
	DomainURL      string               `json:"domain_url,omitempty"`
	ProxyURL       string               `json:"proxy_url,omitempty"`
	HasAutoKey     bool                 `json:"has_auto_key,omitempty"`
	Protocol       string               `json:"protocol"`
	Port           int                  `json:"port"`
	Path           string               `json:"path,omitempty"`
	Ports          []docker.PortMapping `json:"ports,omitempty"`
	IsWebApp       bool                 `json:"is_web_app"`
	IsInfra        bool                 `json:"is_infra"`
	Pinned         bool                 `json:"pinned"`
	Hidden         bool                 `json:"hidden"`
	Order          int                  `json:"order"`
	HasOverride    bool                 `json:"has_override"`
}

type PortalStats struct {
	Total   int `json:"total"`
	Running int `json:"running"`
	Stopped int `json:"stopped"`
	WebApps int `json:"web_apps"`
	Hidden  int `json:"hidden"`
	Custom  int `json:"custom"`
}

type PortalResponse struct {
	Engine   docker.EngineStatus `json:"engine"`
	Settings config.Settings     `json:"settings"`
	AuthUser string              `json:"auth_user,omitempty"`
	IsLAN    bool                `json:"is_lan"`
	Apps     []PortalApp         `json:"apps"`
	Stats    PortalStats         `json:"stats"`
	Now      string              `json:"now"`
}

type Server struct {
	store       *config.Store
	authMgr     *auth.Manager
	mux         *http.ServeMux
	handler     http.Handler
	probeCache  probeCache
	keyCacheMu  sync.RWMutex
	apiKeyCache map[string]string // containerID -> inspected API key
}

func New(store *config.Store) *Server {
	authMgr, err := auth.NewManager(store.DataDir())
	if err != nil {
		panic(err)
	}
	s := &Server{
		store:       store,
		authMgr:     authMgr,
		mux:         http.NewServeMux(),
		apiKeyCache: map[string]string{},
	}
	s.routes()
	s.handler = withSecurityHeaders(s.withAuth(s.mux))
	return s
}

func withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if !strings.HasPrefix(p, "/app-proxy/") {
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("Referrer-Policy", "same-origin")
			w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		}
		if strings.HasPrefix(p, "/app-icons/") || strings.HasPrefix(p, "/favicon.") {
			w.Header().Set("Cache-Control", "public, max-age=604800, immutable")
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.handler.ServeHTTP(w, r)
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /api/health", s.handleHealth)
	s.mux.HandleFunc("GET /login", s.handleLoginPage)
	s.mux.HandleFunc("GET /api/auth/status", s.handleAuthStatus)
	s.mux.HandleFunc("POST /api/auth/login", s.handleAuthLogin)
	s.mux.HandleFunc("POST /api/auth/logout", s.handleAuthLogout)
	s.mux.HandleFunc("GET /api/auth/oidc/login", s.handleOIDCLogin)
	s.mux.HandleFunc("GET /api/auth/oidc/callback", s.handleOIDCCallback)
	s.mux.HandleFunc("GET /api/portal", s.handlePortal)
	s.mux.HandleFunc("GET /api/probe", s.handleProbe)
	s.mux.HandleFunc("GET /api/config/export", s.handleExportConfig)
	s.mux.HandleFunc("POST /api/config/import", s.handleImportConfig)
	s.mux.HandleFunc("PUT /api/settings", s.handleUpdateSettings)
	s.mux.HandleFunc("PUT /api/overrides/{key}", s.handleSetOverride)
	s.mux.HandleFunc("DELETE /api/overrides/{key}", s.handleDeleteOverride)
	s.mux.HandleFunc("POST /api/custom-apps", s.handleUpsertCustomApp)
	s.mux.HandleFunc("DELETE /api/custom-apps/{id}", s.handleDeleteCustomApp)
	s.mux.HandleFunc("PUT /api/order", s.handleUpdateOrder)
	s.mux.HandleFunc("POST /api/icons/upload", s.handleUploadIcon)
	s.mux.HandleFunc("GET /icons/{name}", s.handleServeIcon)
	s.mux.HandleFunc("/app-proxy/{key}/{rest...}", s.handleAppProxy)
	s.mux.HandleFunc("/app-proxy/{key}", s.handleAppProxy)

	sub, err := fs.Sub(webFS, "web")
	if err != nil {
		panic(err)
	}
	fileServer := http.FileServer(http.FS(sub))
	s.mux.Handle("/", fileServer)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":   true,
		"time": time.Now().Format(time.RFC3339),
	})
}

func (s *Server) handlePortal(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()

	snap := s.store.Snapshot()
	client := docker.NewClient(snap.Settings.DockerEndpoint)
	engineStatus := client.CheckStatus(ctx)
	proxies := synology.LoadReverseProxies("")

	var discovered []docker.DiscoveredApp
	if engineStatus.Connected {
		list, err := client.ListContainers(ctx)
		if err != nil {
			engineStatus.Connected = false
			engineStatus.ErrorCode = "list_failed"
			engineStatus.ErrorMessage = err.Error()
		} else {
			discovered = list
		}
	}

	apps := make([]PortalApp, 0, len(discovered)+len(snap.CustomApps))
	stats := PortalStats{}

	for _, d := range discovered {
		ov, hasOv := snap.Overrides[d.Key]
		pa := PortalApp{
			Key:            d.Key,
			Source:         "docker",
			ContainerID:    d.ContainerID,
			ContainerName:  d.ContainerName,
			Name:           d.Name,
			Image:          d.Image,
			State:          d.State,
			Status:         d.Status,
			NetworkMode:    d.NetworkMode,
			ComposeProject: d.ComposeProject,
			Category:       d.Category,
			Icon:           d.Icon,
			Description:    d.Description,
			URL:            d.DefaultURL,
			Protocol:       d.Protocol,
			Port:           d.PrimaryPort,
			Path:           d.Path,
			Ports:          d.Ports,
			IsWebApp:       d.IsWebApp,
			IsInfra:        d.IsInfra,
			Hidden:         d.LabelHidden,
			HasOverride:    hasOv,
		}
		if hasOv {
			if ov.Name != "" {
				pa.Name = ov.Name
			}
			if ov.URL != "" {
				pa.URL = ov.URL
				pa.IsWebApp = true
			}
			if ov.Protocol == "http" || ov.Protocol == "https" {
				pa.Protocol = ov.Protocol
			}
			if ov.Port > 0 {
				pa.Port = ov.Port
				pa.IsWebApp = true
			}
			if ov.Path != "" {
				pa.Path = ov.Path
			}
			if ov.Icon != "" {
				pa.Icon = ov.Icon
			}
			if ov.Category != "" {
				pa.Category = ov.Category
			}
			if ov.Description != "" {
				pa.Description = ov.Description
			}
			pa.Pinned = ov.Pinned
			pa.Hidden = ov.Hidden
			pa.Order = ov.Order
			if strings.TrimSpace(ov.APIKey) != "" {
				pa.HasAutoKey = true
			}
		}

		if !pa.HasAutoKey && pa.State == "running" && strings.Contains(strings.ToLower(pa.Image+" "+pa.ContainerName), "subs-check") {
			if s.cachedInspectAPIKey(ctx, client, pa.ContainerID, pa.ContainerName) != "" {
				pa.HasAutoKey = true
			}
		}

		if pa.HasAutoKey && pa.Port > 0 {
			p := pa.Path
			if p == "" {
				p = "/"
			}
			pa.ProxyURL = "/app-proxy/" + url.PathEscape(pa.Key) + p
		}

		if rule, ok := proxies.Match(pa.Port, pa.ContainerName, pa.Name); ok && !pa.IsInfra {
			domURL := rule.FrontendURL
			if pa.Path != "" {
				domURL = strings.TrimRight(domURL, "/") + pa.Path
			}
			pa.DomainURL = domURL
			if pa.Port == 0 && rule.BackendPort > 0 {
				pa.Port = rule.BackendPort
			}
			pa.IsWebApp = true
		}

		stats.Total++
		if pa.State == "running" {
			stats.Running++
		} else {
			stats.Stopped++
		}
		if pa.IsWebApp {
			stats.WebApps++
		}
		if pa.Hidden {
			stats.Hidden++
		}

		apps = append(apps, pa)
	}

	for _, ca := range snap.CustomApps {
		cat := ca.Category
		if cat == "" {
			cat = "自定义"
		}
		apps = append(apps, PortalApp{
			Key:         "custom:" + ca.ID,
			Source:      "custom",
			CustomID:    ca.ID,
			Name:        ca.Name,
			State:       "running",
			Status:      "自定义应用",
			Category:    cat,
			Icon:        ca.Icon,
			Description: ca.Description,
			URL:         ca.URL,
			IsWebApp:    true,
			Pinned:      ca.Pinned,
			Order:       ca.Order,
		})
		stats.Custom++
		stats.WebApps++
	}

	sort.SliceStable(apps, func(i, j int) bool {
		if apps[i].Pinned != apps[j].Pinned {
			return apps[i].Pinned
		}
		if (apps[i].Order > 0) != (apps[j].Order > 0) {
			return apps[i].Order > 0
		}
		if apps[i].Order != apps[j].Order {
			return apps[i].Order < apps[j].Order
		}
		iRun := apps[i].State == "running"
		jRun := apps[j].State == "running"
		if iRun != jRun {
			return iRun
		}
		if apps[i].IsWebApp != apps[j].IsWebApp {
			return apps[i].IsWebApp
		}
		return strings.ToLower(apps[i].Name) < strings.ToLower(apps[j].Name)
	})

	safeSettings := snap.Settings
	safeSettings.Auth.OIDCClientSecret = ""
	sess, _ := s.authMgr.VerifySession(r)

	writeJSON(w, http.StatusOK, PortalResponse{
		Engine:   engineStatus,
		Settings: safeSettings,
		AuthUser: sess.User,
		IsLAN:    auth.IsLANRequest(r),
		Apps:     apps,
		Stats:    stats,
		Now:      time.Now().Format(time.RFC3339),
	})
}

func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var req config.Settings
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	prev := s.store.Snapshot().Settings
	if strings.TrimSpace(req.Auth.OIDCClientSecret) == "" {
		req.Auth.OIDCClientSecret = prev.Auth.OIDCClientSecret
	}
	updated, err := s.store.UpdateSettings(req)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	updated.Auth.OIDCClientSecret = ""
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleSetOverride(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	if key == "" {
		writeError(w, http.StatusBadRequest, "missing key")
		return
	}
	var ov config.AppOverride
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&ov); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if strings.TrimSpace(ov.APIKey) == "" {
		if prev, ok := s.store.Snapshot().Overrides[key]; ok && prev.APIKey != "" {
			ov.APIKey = prev.APIKey
		}
	}
	if err := s.store.SetOverride(key, ov); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleDeleteOverride(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	if key == "" {
		writeError(w, http.StatusBadRequest, "missing key")
		return
	}
	if err := s.store.DeleteOverride(key); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleUpsertCustomApp(w http.ResponseWriter, r *http.Request) {
	var app config.CustomApp
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&app); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if strings.TrimSpace(app.ID) == "" {
		app.ID = randomHex(6)
	}
	app.Name = strings.TrimSpace(app.Name)
	app.URL = strings.TrimSpace(app.URL)
	if app.Name == "" || app.URL == "" {
		writeError(w, http.StatusBadRequest, "应用名称和访问地址不能为空")
		return
	}
	if err := s.store.UpsertCustomApp(app); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, app)
}

func (s *Server) handleDeleteCustomApp(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		writeError(w, http.StatusBadRequest, "missing id")
		return
	}
	if err := s.store.DeleteCustomApp(id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) cachedInspectAPIKey(ctx context.Context, client *docker.Client, containerID, containerName string) string {
	if containerID != "" {
		s.keyCacheMu.RLock()
		val, ok := s.apiKeyCache[containerID]
		s.keyCacheMu.RUnlock()
		if ok {
			return val
		}
	}
	val := client.InspectContainerAPIKey(ctx, containerName)
	if containerID != "" {
		s.keyCacheMu.Lock()
		s.apiKeyCache[containerID] = val
		s.keyCacheMu.Unlock()
	}
	return val
}

func (s *Server) handleExportConfig(w http.ResponseWriter, r *http.Request) {
	snap := s.store.Snapshot()
	// Strip secrets before exporting backup JSON
	snap.Settings.Auth.OIDCClientSecret = ""
	for k, ov := range snap.Overrides {
		ov.APIKey = ""
		snap.Overrides[k] = ov
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="syno-docker-portal-backup.json"`)
	w.Header().Set("Cache-Control", "no-store")
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(snap)
}

func (s *Server) handleImportConfig(w http.ResponseWriter, r *http.Request) {
	var in config.Data
	if err := json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "备份文件 JSON 格式无效: "+err.Error())
		return
	}
	if err := s.store.ImportData(in); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleUpdateOrder(w http.ResponseWriter, r *http.Request) {
	var order map[string]int
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&order); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if err := s.store.UpdateOrder(order); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleUploadIcon(w http.ResponseWriter, r *http.Request) {
	const maxSize = 2 << 20 // 2 MB
	if err := r.ParseMultipartForm(maxSize); err != nil {
		writeError(w, http.StatusBadRequest, "文件过大或格式错误（最大 2MB）")
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "缺少文件字段 file")
		return
	}
	defer file.Close()

	ext := strings.ToLower(filepath.Ext(header.Filename))
	switch ext {
	case ".png", ".jpg", ".jpeg", ".webp", ".svg", ".ico":
	default:
		writeError(w, http.StatusBadRequest, "仅支持 PNG / JPG / WEBP / SVG / ICO 图标文件")
		return
	}

	data, err := io.ReadAll(io.LimitReader(file, maxSize+1))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if len(data) > maxSize {
		writeError(w, http.StatusBadRequest, "图标文件不能超过 2MB")
		return
	}

	name := fmt.Sprintf("icon_%s%s", randomHex(8), ext)
	dst := filepath.Join(s.store.IconsDir(), name)
	if err := os.WriteFile(dst, data, 0o644); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"url": "/icons/" + name,
	})
}

func (s *Server) handleServeIcon(w http.ResponseWriter, r *http.Request) {
	name := filepath.Base(r.PathValue("name"))
	if name == "" || name == "." || name == "/" || strings.Contains(name, "..") {
		http.NotFound(w, r)
		return
	}
	full := filepath.Join(s.store.IconsDir(), name)
	http.ServeFile(w, r, full)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
