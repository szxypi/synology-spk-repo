package server

import (
	"context"
	"embed"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"syno-pve-backup/internal/auth"
	"syno-pve-backup/internal/backup"
	"syno-pve-backup/internal/config"
	"syno-pve-backup/internal/pve"
)

//go:embed ui/*
var embeddedUI embed.FS

type Server struct {
	version   string
	store     *config.Store
	authMgr   *auth.Manager
	pveClient *pve.Client
	engine    *backup.Engine
	mux       *http.ServeMux
	uiFS      fs.FS
}

func New(version string, store *config.Store, authMgr *auth.Manager, pveClient *pve.Client, engine *backup.Engine) (*Server, error) {
	sub, err := fs.Sub(embeddedUI, "ui")
	if err != nil {
		return nil, err
	}
	s := &Server{
		version:   version,
		store:     store,
		authMgr:   authMgr,
		pveClient: pveClient,
		engine:    engine,
		mux:       http.NewServeMux(),
		uiFS:      sub,
	}
	s.routes()
	return s, nil
}

func (s *Server) Handler() http.Handler {
	return s.securityHeaders(s.mux)
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		if r.URL.Path == "/api/ping" {
			next.ServeHTTP(w, r)
			return
		}
		// CSRF protection on state-changing API requests
		if strings.HasPrefix(r.URL.Path, "/api/") && r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
			if !sameOriginOK(r) {
				writeJSON(w, http.StatusForbidden, map[string]any{"error": "跨站请求已被拒绝 (CSRF)"})
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func sameOriginOK(r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin != "" {
		u, err := url.Parse(origin)
		if err != nil {
			return false
		}
		return strings.EqualFold(u.Host, r.Host)
	}
	ref := strings.TrimSpace(r.Header.Get("Referer"))
	if ref != "" {
		u, err := url.Parse(ref)
		if err != nil {
			return false
		}
		return strings.EqualFold(u.Host, r.Host)
	}
	return true
}

func (s *Server) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cfg := s.store.Get()
		if !s.authMgr.RequiresAuth(r, cfg.Auth) {
			next(w, r)
			return
		}
		if _, ok := s.authMgr.VerifySession(r); !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "请先使用群晖 DSM 账号登录", "require_auth": true})
			return
		}
		next(w, r)
	}
}

func (s *Server) routes() {
	s.mux.HandleFunc("/api/ping", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "version": s.version})
	})

	s.mux.HandleFunc("/api/auth/status", s.handleAuthStatus)
	s.mux.HandleFunc("/api/auth/login", s.handleAuthLogin)
	s.mux.HandleFunc("/api/auth/logout", s.handleAuthLogout)

	s.mux.HandleFunc("/api/overview", s.requireAuth(s.handleOverview))
	s.mux.HandleFunc("/api/settings", s.requireAuth(s.handleSettings))
	s.mux.HandleFunc("/api/ssh-key", s.requireAuth(s.handleSSHKey))
	s.mux.HandleFunc("/api/ssh-key/import", s.requireAuth(s.handleSSHKeyImport))

	s.mux.HandleFunc("/api/nodes", s.requireAuth(s.handleNodes))
	s.mux.HandleFunc("/api/nodes/", s.requireAuth(s.handleNodeByID))

	s.mux.HandleFunc("/api/schedules", s.requireAuth(s.handleSchedules))
	s.mux.HandleFunc("/api/schedules/", s.requireAuth(s.handleScheduleByID))

	s.mux.HandleFunc("/api/backups", s.requireAuth(s.handleBackups))
	s.mux.HandleFunc("/api/backups/", s.requireAuth(s.handleBackupByName))

	s.mux.HandleFunc("/api/jobs", s.requireAuth(s.handleJobs))
	s.mux.HandleFunc("/api/jobs/", s.requireAuth(s.handleJobByID))
	s.mux.HandleFunc("/api/restore", s.requireAuth(s.handleRestore))

	fileServer := http.FileServer(http.FS(s.uiFS))
	s.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "接口不存在"})
			return
		}
		fileServer.ServeHTTP(w, r)
	})
}

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	cfg := s.store.Get()
	reqAuth := s.authMgr.RequiresAuth(r, cfg.Auth)
	sess, loggedIn := s.authMgr.VerifySession(r)
	writeJSON(w, http.StatusOK, map[string]any{
		"auth_enabled": cfg.Auth.Enabled,
		"require_auth": reqAuth && !loggedIn,
		"logged_in":    loggedIn,
		"user":         sess.User,
		"version":      s.version,
	})
}

func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "仅支持 POST"})
		return
	}
	ip := auth.ClientIP(r)
	if s.authMgr.IsRateLimited(ip) {
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "失败次数过多，请 5 分钟后再试"})
		return
	}
	var req struct {
		Account  string `json:"account"`
		Password string `json:"password"`
		OTPCode  string `json:"otp_code"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求格式错误"})
		return
	}
	cfg := s.store.Get()
	res, err := s.authMgr.AuthenticateDSM(r.Context(), cfg.Auth, req.Account, req.Password, req.OTPCode)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if !res.Success {
		s.authMgr.RecordFailure(ip)
		writeJSON(w, http.StatusUnauthorized, map[string]any{
			"error":       res.ErrorMsg,
			"require_otp": res.RequireOTP,
		})
		return
	}
	s.authMgr.ResetFailures(ip)
	if err := s.authMgr.IssueSession(w, r, req.Account, cfg.Auth.SessionHours); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "签发会话失败"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "user": req.Account})
}

func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	s.authMgr.ClearSession(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request) {
	cfg := s.store.GetRedacted()
	stats := s.engine.StorageStats()
	archives, _ := s.engine.ListArchives()
	jobs := s.engine.ListJobs()
	running := 0
	for _, j := range jobs {
		if j.Status == "running" {
			running++
		}
	}
	lastBackup := ""
	if len(archives) > 0 {
		lastBackup = archives[0].CreatedAt
	}
	pubKey, _ := s.pveClient.KeyManager().PublicKey()
	writeJSON(w, http.StatusOK, map[string]any{
		"version":       s.version,
		"node_count":    len(cfg.Nodes),
		"schedule_count": len(cfg.Schedules),
		"running_jobs":  running,
		"storage":       stats,
		"last_backup":   lastBackup,
		"ssh_public_key": pubKey,
		"recent_jobs":   sliceJobs(jobs, 8),
		"recent_backups": sliceArchives(archives, 8),
	})
}

func sliceJobs(jobs []backup.Job, n int) []backup.Job {
	if len(jobs) > n {
		return jobs[:n]
	}
	return jobs
}

func sliceArchives(list []backup.ArchiveItem, n int) []backup.ArchiveItem {
	if len(list) > n {
		return list[:n]
	}
	return list
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		cfg := s.store.GetRedacted()
		writeJSON(w, http.StatusOK, map[string]any{
			"backup_dir":         cfg.BackupDir,
			"default_keep_count": cfg.DefaultKeepCount,
			"auth":               cfg.Auth,
			"storage":            s.engine.StorageStats(),
		})
	case http.MethodPut, http.MethodPost:
		var req struct {
			BackupDir        string              `json:"backup_dir"`
			DefaultKeepCount int                 `json:"default_keep_count"`
			Auth             config.AuthSettings `json:"auth"`
		}
		if err := readJSON(r, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求格式错误"})
			return
		}
		if err := s.store.UpdateSettings(req.BackupDir, req.DefaultKeepCount, req.Auth); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		cfg := s.store.GetRedacted()
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":      true,
			"config":  cfg,
			"storage": s.engine.StorageStats(),
		})
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "不支持的方法"})
	}
}

func (s *Server) handleSSHKey(w http.ResponseWriter, r *http.Request) {
	km := s.pveClient.KeyManager()
	switch r.Method {
	case http.MethodGet:
		pub, err := km.EnsureKeypair()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"public_key": pub})
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "不支持的方法"})
	}
}

func (s *Server) handleSSHKeyImport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "仅支持 POST"})
		return
	}
	var req struct {
		PrivateKey string `json:"private_key"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求格式错误"})
		return
	}
	km := s.pveClient.KeyManager()
	if err := km.ImportPrivateKey(req.PrivateKey); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	pub, _ := km.PublicKey()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "public_key": pub})
}

func (s *Server) handleNodes(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{"nodes": s.store.GetRedacted().Nodes})
	case http.MethodPost:
		var node config.Node
		if err := readJSON(r, &node); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求格式错误"})
			return
		}
		saved, err := s.store.UpsertNode(node, true)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"node": saved})
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "不支持的方法"})
	}
}

func (s *Server) handleNodeByID(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/nodes/")
	id, action, _ := strings.Cut(rest, "/")
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "缺少节点 ID"})
		return
	}
	node, ok := s.store.GetNode(id)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "节点不存在"})
		return
	}

	switch action {
	case "":
		switch r.Method {
		case http.MethodPut:
			var updated config.Node
			if err := readJSON(r, &updated); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求格式错误"})
				return
			}
			updated.ID = id
			saved, err := s.store.UpsertNode(updated, true)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"node": saved})
		case http.MethodDelete:
			if err := s.store.DeleteNode(id); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		default:
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "不支持的方法"})
		}
	case "test":
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		writeJSON(w, http.StatusOK, s.pveClient.TestNode(ctx, node))
	case "vms":
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		vms, src, err := s.pveClient.ListVMs(ctx, node)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
			return
		}
		// Annotate last backup time for each VM
		archives, _ := s.engine.ListArchives()
		lastByVM := map[int]string{}
		countByVM := map[int]int{}
		for _, a := range archives {
			if a.Kind == "vm" && a.NodeID == node.ID {
				countByVM[a.VMID]++
				if lastByVM[a.VMID] == "" {
					lastByVM[a.VMID] = a.CreatedAt
				}
			}
		}
		type vmRow struct {
			pve.VMInfo
			LastBackupAt string `json:"last_backup_at,omitempty"`
			BackupCount  int    `json:"backup_count"`
		}
		rows := make([]vmRow, 0, len(vms))
		for _, v := range vms {
			rows = append(rows, vmRow{
				VMInfo:       v,
				LastBackupAt: lastByVM[v.VMID],
				BackupCount:  countByVM[v.VMID],
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{"source": src, "vms": rows})
	case "storages":
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		list, err := s.pveClient.ListStorages(ctx, node)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"storages": list})
	case "backup":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "仅支持 POST"})
			return
		}
		var req backup.BackupRequest
		if err := readJSON(r, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求格式错误"})
			return
		}
		req.NodeID = id
		req.Trigger = "manual"
		job, err := s.engine.StartBackup(context.Background(), req)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"job": job})
	default:
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "未知节点操作"})
	}
}

func (s *Server) handleSchedules(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{"schedules": s.store.Get().Schedules})
	case http.MethodPost:
		var sc config.Schedule
		if err := readJSON(r, &sc); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求格式错误"})
			return
		}
		saved, err := s.store.UpsertSchedule(sc)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"schedule": saved})
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "不支持的方法"})
	}
}

func (s *Server) handleScheduleByID(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/schedules/")
	id, action, _ := strings.Cut(rest, "/")
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "缺少计划 ID"})
		return
	}
	if action == "run" && r.Method == http.MethodPost {
		var target *config.Schedule
		for _, sc := range s.store.Get().Schedules {
			if sc.ID == id {
				cp := sc
				target = &cp
				break
			}
		}
		if target == nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "计划不存在"})
			return
		}
		job, err := s.engine.StartBackup(context.Background(), backup.BackupRequest{
			NodeID:            target.NodeID,
			VMIDs:             target.VMIDs,
			AllVMs:            target.AllVMs,
			Mode:              target.Mode,
			Compress:          target.Compress,
			KeepCount:         target.KeepCount,
			IncludeHostConfig: target.IncludeHostConfig,
			ScheduleID:        target.ID,
			Trigger:           "manual",
		})
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"job": job})
		return
	}
	switch r.Method {
	case http.MethodPut:
		var sc config.Schedule
		if err := readJSON(r, &sc); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求格式错误"})
			return
		}
		sc.ID = id
		saved, err := s.store.UpsertSchedule(sc)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"schedule": saved})
	case http.MethodDelete:
		if err := s.store.DeleteSchedule(id); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "不支持的方法"})
	}
}

func (s *Server) handleBackups(w http.ResponseWriter, r *http.Request) {
	items, err := s.engine.ListArchives()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"storage": s.engine.StorageStats(),
		"backups": items,
	})
}

func (s *Server) handleBackupByName(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/backups/")
	rawName, action, _ := strings.Cut(rest, "/")
	name, err := url.PathUnescape(rawName)
	if err != nil || name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "无效的备份文件名"})
		return
	}
	switch action {
	case "":
		if r.Method != http.MethodDelete {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "不支持的方法"})
			return
		}
		if err := s.engine.DeleteArchive(name); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case "verify":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "仅支持 POST"})
			return
		}
		m, err := s.engine.VerifyArchive(name)
		if err != nil {
			writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "manifest": m})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "manifest": m})
	case "log":
		txt, err := s.engine.ReadArchiveLog(name)
		if err != nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"log": txt})
	case "download":
		full, err := s.engine.ResolveArchivePath(name)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		st, err := os.Stat(full)
		if err != nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "文件不存在"})
			return
		}
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", strconv.FormatInt(st.Size(), 10))
		http.ServeFile(w, r, full)
	default:
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "未知备份操作"})
	}
}

func (s *Server) handleJobs(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"jobs": s.engine.ListJobs()})
}

func (s *Server) handleJobByID(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/jobs/")
	id, action, _ := strings.Cut(rest, "/")
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "缺少任务 ID"})
		return
	}
	if action == "cancel" && r.Method == http.MethodPost {
		if err := s.engine.CancelJob(id); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}
	job, ok := s.engine.GetJob(id)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "任务不存在"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": job})
}

func (s *Server) handleRestore(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "仅支持 POST"})
		return
	}
	var req backup.RestoreRequest
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求格式错误"})
		return
	}
	job, err := s.engine.StartRestore(context.Background(), req)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": job})
}

func readJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 4*1024*1024))
	return dec.Decode(dst)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
