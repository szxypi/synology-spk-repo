package server

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"syno-docker-updater/internal/config"
	"syno-docker-updater/internal/cron"
	"syno-docker-updater/internal/executor"
	"syno-docker-updater/internal/notify"
	"syno-docker-updater/internal/scheduler"
)

//go:embed ui/*
var uiFS embed.FS

const (
	AppVersion        = "1.0.2"
	sessionCookieName = "sdu_session"
)

type Server struct {
	store     *config.Store
	exec      executor.Executor
	sched     *scheduler.Scheduler
	secretKey []byte
}

func New(store *config.Store, exec executor.Executor, sched *scheduler.Scheduler) *Server {
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	return &Server{
		store:     store,
		exec:      exec,
		sched:     sched,
		secretKey: key,
	}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// Public endpoints
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/auth/status", s.handleAuthStatus)
	mux.HandleFunc("POST /api/auth/login", s.handleAuthLogin)
	mux.HandleFunc("POST /api/auth/logout", s.handleAuthLogout)

	// Protected API endpoints
	api := http.NewServeMux()
	api.HandleFunc("POST /api/auth/password", s.handleAuthPassword)
	api.HandleFunc("GET /api/overview", s.handleOverview)
	api.HandleFunc("GET /api/config", s.handleGetConfig)
	api.HandleFunc("PUT /api/config/settings", s.handlePutSettings)
	api.HandleFunc("POST /api/groups", s.handleCreateGroup)
	api.HandleFunc("PUT /api/groups/{id}", s.handleUpdateGroup)
	api.HandleFunc("DELETE /api/groups/{id}", s.handleDeleteGroup)
	api.HandleFunc("PUT /api/targets/{key}", s.handleUpdateTarget)
	api.HandleFunc("POST /api/actions/check", s.handleActionCheck)
	api.HandleFunc("POST /api/actions/update", s.handleActionUpdate)
	api.HandleFunc("POST /api/actions/container", s.handleContainerAction)
	api.HandleFunc("GET /api/containers/{name}/logs", s.handleContainerLogs)
	api.HandleFunc("POST /api/actions/prune", s.handlePruneImages)
	api.HandleFunc("POST /api/notifications/test", s.handleTestNotify)
	api.HandleFunc("GET /api/history", s.handleGetHistory)
	api.HandleFunc("DELETE /api/history", s.handleClearHistory)

	mux.Handle("/api/", s.authMiddleware(api))

	// Static embedded UI
	subFS, _ := fs.Sub(uiFS, "ui")
	fileServer := http.FileServer(http.FS(subFS))
	mux.Handle("/", fileServer)

	return mux
}

func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cfg := s.store.GetConfig()
		if !cfg.Auth.Enabled || cfg.Auth.PasswordHash == "" {
			next.ServeHTTP(w, r)
			return
		}
		if !s.isAuthenticated(r, cfg.Auth.Username) {
			writeJSONError(w, http.StatusUnauthorized, "未登录或登录已过期")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) signSession(username string, exp int64) string {
	payload := fmt.Sprintf("%s|%d", username, exp)
	mac := hmac.New(sha256.New, s.secretKey)
	mac.Write([]byte(payload))
	return payload + "|" + hex.EncodeToString(mac.Sum(nil))
}

func (s *Server) isAuthenticated(r *http.Request, expectedUser string) bool {
	c, err := r.Cookie(sessionCookieName)
	if err != nil {
		return false
	}
	parts := strings.Split(c.Value, "|")
	if len(parts) != 3 {
		return false
	}
	if parts[0] != expectedUser {
		return false
	}
	exp, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return false
	}
	expected := s.signSession(parts[0], exp)
	return hmac.Equal([]byte(c.Value), []byte(expected))
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"version": AppVersion,
		"time":    time.Now().Format(time.RFC3339),
	})
}

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	cfg := s.store.GetConfig()
	enabled := cfg.Auth.Enabled && cfg.Auth.PasswordHash != ""
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled":       enabled,
		"username":      cfg.Auth.Username,
		"authenticated": !enabled || s.isAuthenticated(r, cfg.Auth.Username),
	})
}

func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, 400, "请求格式无效")
		return
	}
	cfg := s.store.GetConfig()
	if !cfg.Auth.Enabled || cfg.Auth.PasswordHash == "" {
		writeJSON(w, 200, map[string]bool{"ok": true})
		return
	}
	if req.Username != cfg.Auth.Username || !config.VerifyPassword(req.Password, cfg.Auth.PasswordHash) {
		writeJSONError(w, http.StatusUnauthorized, "用户名或密码错误")
		return
	}
	exp := time.Now().Add(7 * 24 * time.Hour).Unix()
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    s.signSession(cfg.Auth.Username, exp),
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   7 * 86400,
	})
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		MaxAge:   -1,
	})
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) handleAuthPassword(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled  bool   `json:"enabled"`
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, 400, "请求格式无效")
		return
	}
	err := s.store.UpdateConfig(func(cfg *config.AppConfig) error {
		if req.Username != "" {
			cfg.Auth.Username = strings.TrimSpace(req.Username)
		}
		cfg.Auth.Enabled = req.Enabled
		if req.Enabled {
			if req.Password != "" {
				if len(req.Password) < 6 {
					return fmt.Errorf("密码长度至少 6 位")
				}
				h, err := config.HashPassword(req.Password)
				if err != nil {
					return err
				}
				cfg.Auth.PasswordHash = h
			} else if cfg.Auth.PasswordHash == "" {
				return fmt.Errorf("首次启用登录保护时必须设置密码")
			}
		}
		return nil
	})
	if err != nil {
		writeJSONError(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request) {
	cfg := s.store.GetConfig()
	loc := s.sched.Location()
	now := time.Now().In(loc)

	env := s.exec.Ping(r.Context())
	var composeProjects []executor.ComposeProjectInfo
	var standalone []executor.ContainerInfo
	discoverErr := ""

	if env.Error == "" {
		inv, err := s.exec.Discover(r.Context(), cfg.Scan.ComposeDirs, cfg.Scan.IncludeStopped)
		if err != nil {
			discoverErr = err.Error()
		} else {
			env = inv.Env
			composeProjects = inv.ComposeProjects
			standalone = inv.StandaloneContainers
		}
	}
	if composeProjects == nil {
		composeProjects = []executor.ComposeProjectInfo{}
	}
	if standalone == nil {
		standalone = []executor.ContainerInfo{}
	}

	effective := map[string]config.EffectivePolicy{}
	resolveAndAttach := func(key string) {
		eff := config.ResolveEffectivePolicy(&cfg, key)
		if eff.Policy.Enabled {
			last := s.store.GetLastRun(key)
			if nr, err := cron.NextRun(eff.Policy, now, last.In(loc)); err == nil && nr != nil {
				eff.NextRunAt = nr
			}
		}
		effective[key] = eff
	}

	for _, p := range composeProjects {
		resolveAndAttach(p.Key)
	}
	for _, c := range standalone {
		resolveAndAttach("container:" + c.Name)
	}

	// Compute NextRun for groups too
	groupNext := map[string]*time.Time{}
	for _, g := range cfg.Groups {
		if g.Policy.Enabled {
			if nr, err := cron.NextRun(g.Policy, now, time.Time{}); err == nil && nr != nil {
				groupNext[g.ID] = nr
			}
		}
	}

	checkCache := s.store.GetCheckCache()
	updatesAvail := 0
	for _, st := range checkCache {
		if st.UpdateAvail {
			updatesAvail++
		}
	}
	runningTotal := 0
	containerTotal := 0
	for _, p := range composeProjects {
		runningTotal += p.RunningCount
		containerTotal += len(p.Containers)
	}
	for _, c := range standalone {
		containerTotal++
		if c.State == "running" {
			runningTotal++
		}
	}

	// Hide password hash in overview response
	cfg.Auth.PasswordHash = ""

	writeJSON(w, http.StatusOK, map[string]any{
		"version":               AppVersion,
		"server_time":           now.Format(time.RFC3339),
		"env":                   env,
		"discover_error":        discoverErr,
		"compose_projects":      composeProjects,
		"standalone_containers": standalone,
		"groups":                cfg.Groups,
		"group_next_runs":       groupNext,
		"targets":               cfg.Targets,
		"effective_policies":    effective,
		"check_cache":           checkCache,
		"active_jobs":           s.sched.ActiveJobs(),
		"config":                cfg,
		"stats": map[string]int{
			"compose_count":     len(composeProjects),
			"standalone_count":  len(standalone),
			"container_total":   containerTotal,
			"running_total":     runningTotal,
			"group_count":       len(cfg.Groups),
			"updates_available": updatesAvail,
		},
	})
}

func (s *Server) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	cfg := s.store.GetConfig()
	cfg.Auth.PasswordHash = ""
	writeJSON(w, http.StatusOK, cfg)
}

func (s *Server) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Timezone              string                 `json:"timezone"`
		Scan                  config.ScanConfig      `json:"scan"`
		UpdateDefaults        config.UpdateDefaults  `json:"update_defaults"`
		Proxy                 config.ProxyConfig     `json:"proxy"`
		Notifications         []config.NotifyChannel `json:"notifications"`
		GlobalComposePolicy   config.SchedulePolicy  `json:"global_compose_policy"`
		GlobalContainerPolicy config.SchedulePolicy  `json:"global_container_policy"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, 400, "JSON 格式无效: "+err.Error())
		return
	}
	if err := cron.ValidatePolicy(req.GlobalComposePolicy); err != nil {
		writeJSONError(w, 400, "全局 Compose 策略无效: "+err.Error())
		return
	}
	if err := cron.ValidatePolicy(req.GlobalContainerPolicy); err != nil {
		writeJSONError(w, 400, "全局独立容器策略无效: "+err.Error())
		return
	}
	err := s.store.UpdateConfig(func(cfg *config.AppConfig) error {
		if req.Timezone != "" {
			cfg.Timezone = req.Timezone
		}
		cfg.Scan = req.Scan
		cfg.UpdateDefaults = req.UpdateDefaults
		if cfg.UpdateDefaults.HealthWaitSeconds <= 0 {
			cfg.UpdateDefaults.HealthWaitSeconds = 45
		}
		cfg.Proxy = req.Proxy
		if req.Notifications != nil {
			cfg.Notifications = req.Notifications
		}
		cfg.GlobalComposePolicy = req.GlobalComposePolicy
		cfg.GlobalContainerPolicy = req.GlobalContainerPolicy
		return nil
	})
	if err != nil {
		writeJSONError(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) handleCreateGroup(w http.ResponseWriter, r *http.Request) {
	var grp config.CustomGroup
	if err := json.NewDecoder(r.Body).Decode(&grp); err != nil {
		writeJSONError(w, 400, "JSON 格式无效")
		return
	}
	grp.Name = strings.TrimSpace(grp.Name)
	if grp.Name == "" {
		writeJSONError(w, 400, "分组名称不能为空")
		return
	}
	if err := cron.ValidatePolicy(grp.Policy); err != nil {
		writeJSONError(w, 400, "调度策略无效: "+err.Error())
		return
	}
	if grp.ID == "" {
		b := make([]byte, 6)
		_, _ = rand.Read(b)
		grp.ID = "grp-" + hex.EncodeToString(b)
	}
	if grp.Color == "" {
		grp.Color = "#3b82f6"
	}
	if grp.Members == nil {
		grp.Members = []string{}
	}
	err := s.store.UpdateConfig(func(cfg *config.AppConfig) error {
		syncGroupMembers(cfg, grp)
		cfg.Groups = append(cfg.Groups, grp)
		return nil
	})
	if err != nil {
		writeJSONError(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, grp)
}

func (s *Server) handleUpdateGroup(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var grp config.CustomGroup
	if err := json.NewDecoder(r.Body).Decode(&grp); err != nil {
		writeJSONError(w, 400, "JSON 格式无效")
		return
	}
	grp.ID = id
	grp.Name = strings.TrimSpace(grp.Name)
	if grp.Name == "" {
		writeJSONError(w, 400, "分组名称不能为空")
		return
	}
	if err := cron.ValidatePolicy(grp.Policy); err != nil {
		writeJSONError(w, 400, "调度策略无效: "+err.Error())
		return
	}
	err := s.store.UpdateConfig(func(cfg *config.AppConfig) error {
		found := false
		for i := range cfg.Groups {
			if cfg.Groups[i].ID == id {
				cfg.Groups[i] = grp
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("未找到分组 %s", id)
		}
		syncGroupMembers(cfg, grp)
		return nil
	})
	if err != nil {
		writeJSONError(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, grp)
}

func (s *Server) handleDeleteGroup(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	err := s.store.UpdateConfig(func(cfg *config.AppConfig) error {
		next := make([]config.CustomGroup, 0, len(cfg.Groups))
		for _, g := range cfg.Groups {
			if g.ID != id {
				next = append(next, g)
			}
		}
		cfg.Groups = next
		for _, tc := range cfg.Targets {
			if tc != nil && tc.GroupID == id {
				tc.GroupID = ""
			}
		}
		return nil
	})
	if err != nil {
		writeJSONError(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func syncGroupMembers(cfg *config.AppConfig, grp config.CustomGroup) {
	memberSet := map[string]bool{}
	for _, m := range grp.Members {
		memberSet[m] = true
	}
	// Remove these members from any other group
	for i := range cfg.Groups {
		if cfg.Groups[i].ID == grp.ID {
			continue
		}
		kept := make([]string, 0, len(cfg.Groups[i].Members))
		for _, m := range cfg.Groups[i].Members {
			if !memberSet[m] {
				kept = append(kept, m)
			}
		}
		cfg.Groups[i].Members = kept
	}
	// Sync TargetConfig.GroupID
	for k, tc := range cfg.Targets {
		if tc == nil {
			continue
		}
		if tc.GroupID == grp.ID && !memberSet[k] {
			tc.GroupID = ""
		}
	}
	for m := range memberSet {
		tc, ok := cfg.Targets[m]
		if !ok || tc == nil {
			tc = &config.TargetConfig{Key: m}
			cfg.Targets[m] = tc
		}
		tc.GroupID = grp.ID
	}
}

func (s *Server) handleUpdateTarget(w http.ResponseWriter, r *http.Request) {
	rawKey := r.PathValue("key")
	key, err := url.PathUnescape(rawKey)
	if err != nil || key == "" {
		writeJSONError(w, 400, "无效目标标识")
		return
	}
	var tc config.TargetConfig
	if err := json.NewDecoder(r.Body).Decode(&tc); err != nil {
		writeJSONError(w, 400, "JSON 格式无效")
		return
	}
	tc.Key = key
	if tc.OverridePolicy != nil {
		if err := cron.ValidatePolicy(*tc.OverridePolicy); err != nil {
			writeJSONError(w, 400, "调度策略无效: "+err.Error())
			return
		}
	}
	err = s.store.UpdateConfig(func(cfg *config.AppConfig) error {
		cfg.Targets[key] = &tc
		// Keep group.Members in sync
		for i := range cfg.Groups {
			filtered := make([]string, 0, len(cfg.Groups[i].Members))
			for _, m := range cfg.Groups[i].Members {
				if m != key {
					filtered = append(filtered, m)
				}
			}
			if cfg.Groups[i].ID == tc.GroupID {
				filtered = append(filtered, key)
			}
			cfg.Groups[i].Members = filtered
		}
		return nil
	})
	if err != nil {
		writeJSONError(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, tc)
}

func (s *Server) handleActionCheck(w http.ResponseWriter, r *http.Request) {
	s.handleEnqueue(w, r, "check")
}

func (s *Server) handleActionUpdate(w http.ResponseWriter, r *http.Request) {
	s.handleEnqueue(w, r, "update")
}

func (s *Server) handleEnqueue(w http.ResponseWriter, r *http.Request, action string) {
	var req struct {
		Scope      string `json:"scope"`       // target | group | all | compose_all | container_all
		TargetType string `json:"target_type"` // compose | container
		TargetName string `json:"target_name"`
		GroupID    string `json:"group_id"`
		ForcePull  bool   `json:"force_pull"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, 400, "JSON 格式无效")
		return
	}
	switch req.Scope {
	case "", "target":
		id, err := s.sched.EnqueueTarget("manual", action, req.TargetType, req.TargetName, req.ForcePull)
		if err != nil {
			writeJSONError(w, 400, err.Error())
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "job_ids": []string{id}})
	case "group":
		ids, err := s.sched.EnqueueGroup(r.Context(), "manual", action, req.GroupID, req.ForcePull)
		if err != nil {
			writeJSONError(w, 400, err.Error())
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "job_ids": ids})
	case "all":
		ids, err := s.sched.EnqueueAll(r.Context(), "manual", action, "")
		if err != nil {
			writeJSONError(w, 500, err.Error())
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "job_ids": ids})
	case "compose_all":
		ids, err := s.sched.EnqueueAll(r.Context(), "manual", action, "compose")
		if err != nil {
			writeJSONError(w, 500, err.Error())
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "job_ids": ids})
	case "container_all":
		ids, err := s.sched.EnqueueAll(r.Context(), "manual", action, "container")
		if err != nil {
			writeJSONError(w, 500, err.Error())
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "job_ids": ids})
	default:
		writeJSONError(w, 400, "不支持的 scope: "+req.Scope)
	}
}

func (s *Server) handleContainerAction(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ContainerName string `json:"container_name"`
		Action        string `json:"action"` // start | stop | restart
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, 400, "JSON 格式无效")
		return
	}
	cfg := s.store.GetConfig()
	if err := s.exec.ContainerAction(r.Context(), req.ContainerName, req.Action, cfg.UpdateDefaults.UseSynoStop); err != nil {
		writeJSONError(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) handleContainerLogs(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	tail := 150
	if t := r.URL.Query().Get("tail"); t != "" {
		if n, err := strconv.Atoi(t); err == nil && n > 0 {
			tail = n
		}
	}
	logs, err := s.exec.ContainerLogs(r.Context(), name, tail)
	if err != nil {
		writeJSONError(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]string{"logs": logs})
}

func (s *Server) handlePruneImages(w http.ResponseWriter, r *http.Request) {
	out, err := s.exec.PruneImages(r.Context())
	if err != nil {
		writeJSONError(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "output": out})
}

func (s *Server) handleTestNotify(w http.ResponseWriter, r *http.Request) {
	var ch config.NotifyChannel
	if err := json.NewDecoder(r.Body).Decode(&ch); err != nil {
		writeJSONError(w, 400, "JSON 格式无效")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	err := notify.SendOne(ctx, ch, notify.Event{
		Type:    "test",
		Title:   "[SynoDockerUpdater] 通知通道测试成功",
		Body:    fmt.Sprintf("来自群晖 Docker 更新套件的测试推送（%s）", time.Now().Format("2006-01-02 15:04:05")),
		Created: time.Now(),
	})
	if err != nil {
		writeJSONError(w, 400, "发送失败: "+err.Error())
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) handleGetHistory(w http.ResponseWriter, r *http.Request) {
	limit := 100
	if l := r.URL.Query().Get("limit"); l != "" {
		if n, err := strconv.Atoi(l); err == nil && n > 0 {
			limit = n
		}
	}
	writeJSON(w, 200, map[string]any{
		"items": s.store.ListHistory(limit),
	})
}

func (s *Server) handleClearHistory(w http.ResponseWriter, r *http.Request) {
	if err := s.store.ClearHistory(); err != nil {
		writeJSONError(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeJSONError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}
