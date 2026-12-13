package server

import (
	"archive/tar"
	"compress/gzip"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"syno-dbx/internal/auth"
	"syno-dbx/internal/config"
	"syno-dbx/internal/discovery"
	"syno-dbx/internal/supervisor"
)

//go:embed all:ui
var uiFS embed.FS

const (
	AppVersion       = "0.6.80-0002"
	DBXVersion       = "0.6.80"
	maxRestoreUpload = 512 << 20 // 512 MiB
)

type Server struct {
	store     *config.Store
	sup       *supervisor.Supervisor
	authMgr   *auth.Manager
	mux       *http.ServeMux
	uiHandler http.Handler
	handler   http.Handler
}

func New(store *config.Store, sup *supervisor.Supervisor) (*Server, error) {
	authMgr, err := auth.NewManager(store.DataDir())
	if err != nil {
		return nil, err
	}
	sub, err := fs.Sub(uiFS, "ui")
	if err != nil {
		return nil, err
	}
	s := &Server{
		store:     store,
		sup:       sup,
		authMgr:   authMgr,
		mux:       http.NewServeMux(),
		uiHandler: http.FileServer(http.FS(sub)),
	}
	s.registerRoutes()
	s.handler = s.withMiddleware(s.mux)
	return s, nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.handler.ServeHTTP(w, r)
}

func (s *Server) registerRoutes() {
	s.mux.HandleFunc("GET /api/health", s.handleHealth)
	s.mux.HandleFunc("GET /api/auth/status", s.handleAuthStatus)
	s.mux.HandleFunc("POST /api/auth/login", s.handleAuthLogin)
	s.mux.HandleFunc("POST /api/auth/logout", s.handleAuthLogout)

	s.mux.HandleFunc("GET /api/overview", s.handleOverview)
	s.mux.HandleFunc("POST /api/service/start", s.handleServiceStart)
	s.mux.HandleFunc("POST /api/service/stop", s.handleServiceStop)
	s.mux.HandleFunc("POST /api/service/restart", s.handleServiceRestart)
	s.mux.HandleFunc("PUT /api/settings", s.handleUpdateSettings)
	s.mux.HandleFunc("POST /api/mcp/rotate-token", s.handleRotateMCPToken)
	s.mux.HandleFunc("POST /api/system/check-path", s.handleCheckPath)
	s.mux.HandleFunc("GET /api/logs", s.handleLogs)
	s.mux.HandleFunc("GET /api/logs/download", s.handleDownloadLogs)
	s.mux.HandleFunc("GET /api/backup/export", s.handleExportBackup)
	s.mux.HandleFunc("POST /api/backup/restore", s.handleRestoreBackup)
	s.mux.HandleFunc("GET /api/backups", s.handleListBackups)
	s.mux.HandleFunc("GET /api/backups/download/{name}", s.handleDownloadBackupFile)
	s.mux.HandleFunc("DELETE /api/backups/{name}", s.handleDeleteBackupFile)

	// Root fallback handles both embedded console UI and optional single-port DBX subpath reverse proxy.
	s.mux.HandleFunc("/", s.handleRootOrProxy)
}

func (s *Server) withMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		cfg := s.store.Get()

		// Forward single-port subpath traffic directly to dbx-web so dbx-web controls its own security headers & auth/MCP.
		if isDBXSubpathRequest(p, cfg.DBX.PublicBasePath) {
			s.serveDBXProxy(w, r, cfg.DBX)
			return
		}

		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")

		if strings.HasPrefix(p, "/api/") && isMutatingMethod(r.Method) && !isSameOrigin(r) {
			writeErr(w, http.StatusForbidden, "跨站请求被拦截 (Origin/Referer 不匹配)")
			return
		}

		if p == "/api/health" || strings.HasPrefix(p, "/api/auth/") || !strings.HasPrefix(p, "/api/") {
			next.ServeHTTP(w, r)
			return
		}

		if s.authMgr.RequiresAuth(r, cfg.Auth) {
			if _, ok := s.authMgr.VerifySession(r); !ok {
				writeErr(w, http.StatusUnauthorized, "需要登录群晖 DSM 账号后才能执行此操作")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func isDBXSubpathRequest(reqPath, basePath string) bool {
	if basePath == "" || basePath == "/" {
		return false
	}
	return reqPath == basePath || strings.HasPrefix(reqPath, basePath+"/")
}

func isMutatingMethod(m string) bool {
	return m == http.MethodPost || m == http.MethodPut || m == http.MethodDelete || m == http.MethodPatch
}

func isSameOrigin(r *http.Request) bool {
	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" && origin != "null" {
		u, err := url.Parse(origin)
		return err == nil && strings.EqualFold(u.Host, r.Host)
	}
	if ref := strings.TrimSpace(r.Header.Get("Referer")); ref != "" {
		u, err := url.Parse(ref)
		return err == nil && strings.EqualFold(u.Host, r.Host)
	}
	return true
}

func (s *Server) handleRootOrProxy(w http.ResponseWriter, r *http.Request) {
	cfg := s.store.Get().DBX
	if isDBXSubpathRequest(r.URL.Path, cfg.PublicBasePath) {
		s.serveDBXProxy(w, r, cfg)
		return
	}
	s.uiHandler.ServeHTTP(w, r)
}

func (s *Server) serveDBXProxy(w http.ResponseWriter, r *http.Request, cfg config.DBXSettings) {
	targetHost := supervisor.ProbeHost(cfg.BindAddr)
	target, err := url.Parse("http://" + net.JoinHostPort(targetHost, strconv.Itoa(cfg.Port)))
	if err != nil {
		writeErr(w, http.StatusBadGateway, "DBX 代理地址无效")
		return
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.FlushInterval = -1
	origDirector := proxy.Director
	proxy.Director = func(req *http.Request) {
		origDirector(req)
		req.Host = r.Host
		if auth.IsHTTPSRequest(r) {
			req.Header.Set("X-Forwarded-Proto", "https")
		} else {
			req.Header.Set("X-Forwarded-Proto", "http")
		}
		req.Header.Set("X-Forwarded-Host", r.Host)
	}
	proxy.ErrorHandler = func(rw http.ResponseWriter, _ *http.Request, perr error) {
		writeErr(rw, http.StatusBadGateway, "DBX 引擎未就绪或已停止: "+perr.Error())
	}
	proxy.ServeHTTP(w, r)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": msg})
}

func decodeJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20))
	return dec.Decode(dst)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	st := s.sup.Status()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"app":         "SynoDBX",
		"version":     AppVersion,
		"dbx_version": DBXVersion,
		"dbx_running": st.Running,
		"dbx_healthy": st.Healthy,
		"time":        time.Now().UTC(),
	})
}

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	cfg := s.store.Get().Auth
	required := s.authMgr.RequiresAuth(r, cfg)
	sess, authed := s.authMgr.VerifySession(r)
	writeJSON(w, http.StatusOK, map[string]any{
		"required":      required,
		"authenticated": !required || authed,
		"user":          sess.User,
		"is_lan":        auth.IsLANRequest(r),
		"external_only": cfg.ExternalOnly,
		"enabled":       cfg.Enabled,
	})
}

func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	ip := auth.ClientIP(r)
	if s.authMgr.IsRateLimited(ip) {
		writeErr(w, http.StatusTooManyRequests, "登录失败次数过多，请 5 分钟后再试")
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		OTPCode  string `json:"otp_code"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "无效的登录请求")
		return
	}

	cfg := s.store.Get().Auth
	res, err := s.authMgr.AuthenticateDSM(r.Context(), cfg, req.Username, req.Password, req.OTPCode)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	if !res.Success {
		if !res.RequireOTP {
			s.authMgr.RecordFailure(ip)
		}
		writeJSON(w, http.StatusUnauthorized, map[string]any{
			"error":       res.ErrorMsg,
			"require_otp": res.RequireOTP,
		})
		return
	}

	s.authMgr.ResetFailures(ip)
	if err := s.authMgr.IssueSession(w, r, strings.TrimSpace(req.Username), cfg.SessionHours); err != nil {
		writeErr(w, http.StatusInternalServerError, "签发会话失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "user": strings.TrimSpace(req.Username)})
}

func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	s.authMgr.ClearSession(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request) {
	cfg := s.store.Get()
	pub := s.store.GetPublic()
	st := s.sup.Status()
	snap := discovery.Inspect(
		r.Context(),
		s.store.DBXDataDir(),
		cfg.DBX.BackupRoot,
		cfg.DockerEndpoint,
		cfg.DBX.JavaBin,
	)
	sess, _ := s.authMgr.VerifySession(r)

	writeJSON(w, http.StatusOK, map[string]any{
		"app":         "SynoDBX",
		"version":     AppVersion,
		"dbx_version": DBXVersion,
		"is_lan":      auth.IsLANRequest(r),
		"auth_user":   sess.User,
		"process":     st,
		"settings":    pub,
		"discovery":   snap,
		"now":         time.Now().UTC(),
	})
}

func (s *Server) handleServiceStart(w http.ResponseWriter, r *http.Request) {
	if err := s.sup.Start(); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "process": s.sup.Status()})
}

func (s *Server) handleServiceStop(w http.ResponseWriter, r *http.Request) {
	if err := s.sup.Stop(); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "process": s.sup.Status()})
}

func (s *Server) handleServiceRestart(w http.ResponseWriter, r *http.Request) {
	if err := s.sup.Restart(); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "process": s.sup.Status()})
}

func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Settings config.PublicSettings `json:"settings"`
		Restart  bool                  `json:"restart"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "解析配置失败: "+err.Error())
		return
	}

	if _, err := s.store.UpdatePublic(req.Settings); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	if req.Restart {
		if err := s.sup.Restart(); err != nil {
			writeErr(w, http.StatusInternalServerError, "配置已保存，但重启 DBX 失败: "+err.Error())
			return
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"settings": s.store.GetPublic(),
		"process":  s.sup.Status(),
	})
}

func (s *Server) handleRotateMCPToken(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Restart bool `json:"restart"`
	}
	_ = decodeJSON(r, &req)

	tok, err := s.store.RotateWebMCPToken()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if req.Restart && s.sup.Status().Running {
		if err := s.sup.Restart(); err != nil {
			writeErr(w, http.StatusInternalServerError, "Token 已生成，但重启 DBX 失败: "+err.Error())
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"token":    tok,
		"settings": s.store.GetPublic(),
		"process":  s.sup.Status(),
	})
}

func (s *Server) handleCheckPath(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path string `json:"path"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "无效的路径请求")
		return
	}
	writeJSON(w, http.StatusOK, discovery.CheckPathAccess(req.Path))
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	limit := 300
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 600 {
			limit = n
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"lines": s.sup.Logs(limit),
	})
}

func (s *Server) handleDownloadLogs(w http.ResponseWriter, r *http.Request) {
	filename := fmt.Sprintf("syno-dbx-logs-%s.log", time.Now().Format("20060102-150405"))
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	w.Header().Set("Cache-Control", "no-store")

	if f, err := os.Open(s.sup.LogPath()); err == nil {
		defer f.Close()
		_, _ = io.Copy(w, f)
		return
	}
	_, _ = io.WriteString(w, strings.Join(s.sup.Logs(600), "\n")+"\n")
}

// handleExportBackup creates a consistent tar.gz snapshot of dbx-data.
// When quiesce=1 (default), dbx-web is briefly paused to flush SQLite WAL before archiving, then resumed immediately.
func (s *Server) handleExportBackup(w http.ResponseWriter, r *http.Request) {
	dataDir := s.store.DBXDataDir()
	if _, err := os.Stat(dataDir); err != nil {
		writeErr(w, http.StatusNotFound, "DBX 数据目录不存在")
		return
	}

	quiesce := r.URL.Query().Get("quiesce") != "0"

	tmpFile, err := os.CreateTemp("", "syno-dbx-export-*.tar.gz")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "创建临时备份文件失败: "+err.Error())
		return
	}
	tmpPath := tmpFile.Name()
	_ = tmpFile.Close()
	defer os.Remove(tmpPath)

	buildArchive := func() error {
		return writeTarGzFromDir(dataDir, tmpPath)
	}

	if quiesce {
		err = s.sup.WithQuiesced(buildArchive)
	} else {
		err = buildArchive()
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "打包数据目录失败: "+err.Error())
		return
	}

	f, err := os.Open(tmpPath)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer f.Close()
	info, _ := f.Stat()

	filename := fmt.Sprintf("syno-dbx-backup-%s.tar.gz", time.Now().Format("20060102-150405"))
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	w.Header().Set("Cache-Control", "no-store")
	if info != nil {
		w.Header().Set("Content-Length", strconv.FormatInt(info.Size(), 10))
	}
	_, _ = io.Copy(w, f)
}

// handleRestoreBackup validates and atomically restores a dbx-data .tar.gz snapshot with rollback safety.
func (s *Server) handleRestoreBackup(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxRestoreUpload)

	var reader io.Reader
	ct := r.Header.Get("Content-Type")
	if strings.HasPrefix(ct, "multipart/form-data") {
		if err := r.ParseMultipartForm(32 << 20); err != nil {
			writeErr(w, http.StatusBadRequest, "读取上传文件失败: "+err.Error())
			return
		}
		file, _, err := r.FormFile("file")
		if err != nil {
			writeErr(w, http.StatusBadRequest, "请选择 .tar.gz 备份归档文件 (field=file)")
			return
		}
		defer file.Close()
		reader = file
	} else {
		defer r.Body.Close()
		reader = r.Body
	}

	dataDir := s.store.DBXDataDir()
	parentDir := filepath.Dir(dataDir)
	stagingDir, err := os.MkdirTemp(parentDir, ".dbx-restore-staging-*")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "创建恢复暂存目录失败: "+err.Error())
		return
	}
	cleanupStaging := true
	defer func() {
		if cleanupStaging {
			_ = os.RemoveAll(stagingDir)
		}
	}()

	if err := extractTarGzSafe(reader, stagingDir); err != nil {
		writeErr(w, http.StatusBadRequest, "备份包校验失败: "+err.Error())
		return
	}
	if fi, err := os.Stat(filepath.Join(stagingDir, "dbx.db")); err != nil || fi.IsDir() || fi.Size() == 0 {
		writeErr(w, http.StatusBadRequest, "无效的 DBX 备份归档：缺少核心数据库 dbx.db")
		return
	}
	_ = os.Chmod(stagingDir, 0o700)

	err = s.sup.WithQuiesced(func() error {
		rollbackDir := filepath.Join(parentDir, fmt.Sprintf(".dbx-data-prerestore-%d", time.Now().Unix()))
		hadOld := false
		if _, statErr := os.Stat(dataDir); statErr == nil {
			if err := os.Rename(dataDir, rollbackDir); err != nil {
				return fmt.Errorf("备份当前数据目录失败: %w", err)
			}
			hadOld = true
		}
		if err := os.Rename(stagingDir, dataDir); err != nil {
			if hadOld {
				_ = os.Rename(rollbackDir, dataDir)
			}
			return fmt.Errorf("切换恢复目录失败: %w", err)
		}
		cleanupStaging = false
		if hadOld {
			_ = os.RemoveAll(rollbackDir)
		}
		return nil
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"message": "数据目录已恢复，正在重新启动 DBX 引擎",
		"process": s.sup.Status(),
	})
}

func (s *Server) handleListBackups(w http.ResponseWriter, r *http.Request) {
	cfg := s.store.Get().DBX
	root := discovery.EffectiveBackupRoot(s.store.DBXDataDir(), cfg.BackupRoot)
	writeJSON(w, http.StatusOK, map[string]any{
		"backup_root": root,
		"files":       discovery.ListBackups(root),
	})
}

func (s *Server) handleDownloadBackupFile(w http.ResponseWriter, r *http.Request) {
	cfg := s.store.Get().DBX
	root := discovery.EffectiveBackupRoot(s.store.DBXDataDir(), cfg.BackupRoot)
	full, err := discovery.ResolveBackupFile(root, r.PathValue("name"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	f, err := os.Open(full)
	if err != nil {
		writeErr(w, http.StatusNotFound, "备份文件不存在")
		return
	}
	defer f.Close()
	info, _ := f.Stat()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filepath.Base(full)))
	w.Header().Set("Cache-Control", "no-store")
	if info != nil {
		w.Header().Set("Content-Length", strconv.FormatInt(info.Size(), 10))
	}
	_, _ = io.Copy(w, f)
}

func (s *Server) handleDeleteBackupFile(w http.ResponseWriter, r *http.Request) {
	cfg := s.store.Get().DBX
	root := discovery.EffectiveBackupRoot(s.store.DBXDataDir(), cfg.BackupRoot)
	full, err := discovery.ResolveBackupFile(root, r.PathValue("name"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := os.Remove(full); err != nil {
		writeErr(w, http.StatusNotFound, "删除失败: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func writeTarGzFromDir(srcDir, outPath string) error {
	out, err := os.OpenFile(outPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer out.Close()

	gz := gzip.NewWriter(out)
	tw := tar.NewWriter(gz)

	walkErr := filepath.WalkDir(srcDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(srcDir, path)
		if err != nil || rel == "." {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if d.IsDir() {
			hdr, err := tar.FileInfoHeader(info, "")
			if err != nil {
				return err
			}
			hdr.Name = filepath.ToSlash(rel) + "/"
			return tw.WriteHeader(hdr)
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		hdr, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		hdr.Name = filepath.ToSlash(rel)
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = io.Copy(tw, f)
		return err
	})

	if closeErr := tw.Close(); walkErr == nil {
		walkErr = closeErr
	}
	if closeErr := gz.Close(); walkErr == nil {
		walkErr = closeErr
	}
	return walkErr
}

func extractTarGzSafe(r io.Reader, destDir string) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return fmt.Errorf("不是有效的 gzip 归档: %w", err)
	}
	defer gz.Close()

	absDest, err := filepath.Abs(destDir)
	if err != nil {
		return err
	}

	tr := tar.NewReader(gz)
	var totalBytes int64
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("读取 tar 条目失败: %w", err)
		}
		clean := filepath.Clean(filepath.FromSlash(hdr.Name))
		if clean == "." || clean == "" {
			continue
		}
		if filepath.IsAbs(clean) || strings.HasPrefix(clean, ".."+string(filepath.Separator)) || clean == ".." {
			return fmt.Errorf("检测到非法路径条目: %s", hdr.Name)
		}
		target := filepath.Join(absDest, clean)
		if !strings.HasPrefix(target, absDest+string(filepath.Separator)) {
			return fmt.Errorf("路径越界: %s", hdr.Name)
		}

		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o700); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
				return err
			}
			f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
			if err != nil {
				return err
			}
			n, copyErr := io.Copy(f, io.LimitReader(tr, maxRestoreUpload))
			closeErr := f.Close()
			if copyErr != nil {
				return copyErr
			}
			if closeErr != nil {
				return closeErr
			}
			totalBytes += n
			if totalBytes > maxRestoreUpload {
				return errors.New("归档解压体积超出 512 MiB 上限")
			}
		default:
			return fmt.Errorf("安全策略拒绝非常规文件类型 (%v): %s", hdr.Typeflag, hdr.Name)
		}
	}
	return nil
}
