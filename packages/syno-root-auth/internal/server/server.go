package server

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"syno-root-auth/internal/client"
	"syno-root-auth/internal/dsm"
	"syno-root-auth/internal/protocol"
	"syno-root-auth/internal/server/web"
	"syno-root-auth/internal/store"
)

const (
	sessionCookieName = "syno_root_auth_sid"
	csrfHeaderName    = "X-SynoRoot-CSRF"
	sessionTTL        = 24 * time.Hour
	dsmCacheTTL       = 30 * time.Second
)

type Config struct {
	ListenAddr   string
	DataDir      string
	AdminSock    string
	BootstrapCmd string
	DSM          *dsm.Manager
}

type authSession struct {
	Authenticated bool
	Username      string
	Method        string // "dsm" or "password"
	SessionKey    string // used to bind CSRF token
}

type dsmCacheItem struct {
	Res       protocol.DSMAuthCheckResponse
	ExpiresAt time.Time
}

type failEntry struct {
	Count       int
	LockedUntil time.Time
}

type Server struct {
	cfg         Config
	authStore   *store.AuthStore
	adminClient *client.AdminClient
	dsm         *dsm.Manager
	staticFS    http.Handler

	dsmCacheMu sync.Mutex
	dsmCache   map[string]dsmCacheItem

	rateMu sync.Mutex
	fails  map[string]*failEntry
}

func New(cfg Config) (*Server, error) {
	if cfg.ListenAddr == "" {
		cfg.ListenAddr = protocol.DefaultListenAddr
	}
	if cfg.DataDir == "" {
		cfg.DataDir = "/var/packages/SynoRootAuth/var"
	}
	if cfg.AdminSock == "" {
		cfg.AdminSock = protocol.DefaultAdminSock
	}
	if cfg.BootstrapCmd == "" {
		cfg.BootstrapCmd = "/var/packages/SynoRootAuth/target/scripts/bootstrap-root.sh"
	}
	if cfg.DSM == nil {
		cfg.DSM = dsm.NewManager()
	}
	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}
	authStore, err := store.NewAuthStore(filepath.Join(cfg.DataDir, "auth.json"))
	if err != nil {
		return nil, fmt.Errorf("init auth store: %w", err)
	}
	// Ensure one-time setup token exists if password is not configured yet
	tokenPath := filepath.Join(cfg.DataDir, "setup.token")
	if !authStore.HasPassword() {
		if _, err := os.Stat(tokenPath); errors.Is(err, os.ErrNotExist) {
			_ = os.WriteFile(tokenPath, []byte(store.RandomHex(16)+"\n"), 0o600)
		}
	}

	subFS, err := fs.Sub(web.Assets, ".")
	if err != nil {
		return nil, err
	}

	return &Server{
		cfg:         cfg,
		authStore:   authStore,
		adminClient: client.NewAdminClient(cfg.AdminSock),
		dsm:         cfg.DSM,
		staticFS:    http.FileServer(http.FS(subFS)),
		dsmCache:    make(map[string]dsmCacheItem),
		fails:       make(map[string]*failEntry),
	}, nil
}

func (s *Server) AuthStore() *store.AuthStore {
	return s.authStore
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// Public / Auth routes
	mux.HandleFunc("GET /api/auth/status", s.handleAuthStatus)
	mux.HandleFunc("POST /api/auth/login", s.handleAuthLogin)
	mux.HandleFunc("POST /api/auth/setup", s.handleAuthSetup)
	mux.HandleFunc("POST /api/auth/logout", s.handleAuthLogout)

	// Authenticated routes
	mux.HandleFunc("POST /api/auth/password", s.requireAuth(true, s.handleChangePassword))
	mux.HandleFunc("POST /api/auth/dsm-toggle", s.requireAuth(true, s.handleToggleDSMAuth))

	mux.HandleFunc("GET /api/status", s.requireAuth(false, s.handleStatus))
	mux.HandleFunc("POST /api/settings", s.requireAuth(true, s.handleUpdateSettings))
	mux.HandleFunc("GET /api/packages", s.requireAuth(false, s.handleListPackages))
	mux.HandleFunc("POST /api/packages/native-root", s.requireAuth(true, s.handleNativeRoot))
	mux.HandleFunc("POST /api/packages/reconcile", s.requireAuth(true, s.handleReconcile))
	mux.HandleFunc("GET /api/packages/binaries", s.requireAuth(false, s.handlePackageBinaries))

	mux.HandleFunc("GET /api/policies", s.requireAuth(false, s.handleListPolicies))
	mux.HandleFunc("POST /api/policies", s.requireAuth(true, s.handleUpsertPolicy))
	mux.HandleFunc("DELETE /api/policies/{pkg}", s.requireAuth(true, s.handleDeletePolicy))

	mux.HandleFunc("GET /api/pending", s.requireAuth(false, s.handleListPending))
	mux.HandleFunc("POST /api/pending/{id}/decide", s.requireAuth(true, s.handleDecidePending))

	mux.HandleFunc("GET /api/scripts", s.requireAuth(false, s.handleListScripts))
	mux.HandleFunc("POST /api/scripts/run", s.requireAuth(true, s.handleRunScript))

	mux.HandleFunc("GET /api/capabilities", s.requireAuth(false, s.handleListCapabilities))
	mux.HandleFunc("POST /api/capabilities", s.requireAuth(true, s.handleApplyCapability))

	mux.HandleFunc("GET /api/audit", s.requireAuth(false, s.handleAudit))

	// Static Web UI
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" || r.URL.Path == "/index.html" {
			w.Header().Set("Cache-Control", "no-store")
		}
		s.staticFS.ServeHTTP(w, r)
	})

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		mux.ServeHTTP(w, r)
	})
}

func (s *Server) ListenAndServe(ctx context.Context) error {
	srv := &http.Server{
		Addr:              s.cfg.ListenAddr,
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()
	select {
	case <-ctx.Done():
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return srv.Shutdown(shutCtx)
	case err := <-errCh:
		return err
	}
}

// ---------------- Authentication & CSRF ----------------

func (s *Server) authenticateRequest(r *http.Request) authSession {
	// 1. Standalone password session cookie
	if c, err := r.Cookie(sessionCookieName); err == nil && c.Value != "" {
		if user, ok := s.verifySessionCookie(c.Value); ok {
			return authSession{
				Authenticated: true,
				Username:      user,
				Method:        "password",
				SessionKey:    c.Value,
			}
		}
	}

	// 2. DSM native admin session cookie ('id')
	if s.authStore.AllowDSMAuth() {
		if c, err := r.Cookie("id"); err == nil && c.Value != "" {
			ip := clientIP(r)
			res := s.verifyDSMCookieCached(r.Context(), c.Value, ip)
			if res.Authenticated && res.IsAdmin {
				return authSession{
					Authenticated: true,
					Username:      res.Username,
					Method:        "dsm",
					SessionKey:    "dsm:" + hashShort(c.Value),
				}
			}
		}
	}
	return authSession{}
}

func (s *Server) verifyDSMCookieCached(ctx context.Context, cookieID, ip string) protocol.DSMAuthCheckResponse {
	cacheKey := hashShort(cookieID + "|" + ip)
	s.dsmCacheMu.Lock()
	if item, ok := s.dsmCache[cacheKey]; ok && time.Now().Before(item.ExpiresAt) {
		s.dsmCacheMu.Unlock()
		return item.Res
	}
	s.dsmCacheMu.Unlock()

	// Primary: verify directly via DSM native synocgid.session.check.socket (srwxrwxrwx),
	// so DSM SSO works immediately even before daemon bootstrap or after SPK upgrade.
	res := s.dsm.VerifyDSMAuthCookie(ctx, cookieID, ip)
	if !res.Authenticated {
		if daemonRes, err := s.adminClient.VerifyDSMAuth(ctx, cookieID, ip); err == nil && daemonRes.Authenticated {
			res = daemonRes
		}
	}
	if res.Authenticated {
		s.dsmCacheMu.Lock()
		s.dsmCache[cacheKey] = dsmCacheItem{Res: res, ExpiresAt: time.Now().Add(dsmCacheTTL)}
		s.dsmCacheMu.Unlock()
	}
	return res
}

func (s *Server) makeSessionCookieValue(username string) string {
	exp := time.Now().Add(sessionTTL).Unix()
	nonce := store.RandomHex(12)
	payload := fmt.Sprintf("%s|%d|%s", username, exp, nonce)
	sig := s.hmacHex(payload)
	return payload + "|" + sig
}

func (s *Server) verifySessionCookie(val string) (string, bool) {
	parts := strings.Split(val, "|")
	if len(parts) != 4 {
		return "", false
	}
	payload := strings.Join(parts[:3], "|")
	expected := s.hmacHex(payload)
	if subtle.ConstantTimeCompare([]byte(parts[3]), []byte(expected)) != 1 {
		return "", false
	}
	exp, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return "", false
	}
	return parts[0], true
}

func (s *Server) csrfTokenFor(sessionKey string) string {
	return s.hmacHex("csrf|" + sessionKey)
}

func (s *Server) hmacHex(msg string) string {
	mac := hmac.New(sha256.New, s.authStore.SessionSecret())
	mac.Write([]byte(msg))
	return hex.EncodeToString(mac.Sum(nil))
}

func (s *Server) requireAuth(mutating bool, next func(http.ResponseWriter, *http.Request, authSession)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sess := s.authenticateRequest(r)
		if !sess.Authenticated {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "请先通过 DSM 管理员会话或独立密码登录"})
			return
		}
		if mutating {
			// Enforce same-host Origin/Referer if present
			if !sameHostOrigin(r) {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": "跨站请求被拒绝 (Origin 校验失败)"})
				return
			}
			gotCSRF := strings.TrimSpace(r.Header.Get(csrfHeaderName))
			wantCSRF := s.csrfTokenFor(sess.SessionKey)
			if gotCSRF == "" || subtle.ConstantTimeCompare([]byte(gotCSRF), []byte(wantCSRF)) != 1 {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": "CSRF 令牌校验失败，请刷新页面后重试"})
				return
			}
		}
		next(w, r, sess)
	}
}

func sameHostOrigin(r *http.Request) bool {
	allowedHosts := []string{normalizeHostPort(r.Host)}
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			if fh := strings.TrimSpace(r.Header.Get("X-Forwarded-Host")); fh != "" {
				allowedHosts = append(allowedHosts, normalizeHostPort(fh))
			}
		}
	}
	matchesAny := func(candidate string) bool {
		c := normalizeHostPort(candidate)
		for _, h := range allowedHosts {
			if h != "" && strings.EqualFold(c, h) {
				return true
			}
		}
		return false
	}

	origin := r.Header.Get("Origin")
	if origin != "" {
		u, err := url.Parse(origin)
		if err != nil || !matchesAny(u.Host) {
			return false
		}
	}
	ref := r.Header.Get("Referer")
	if origin == "" && ref != "" {
		u, err := url.Parse(ref)
		if err != nil || !matchesAny(u.Host) {
			return false
		}
	}
	return true
}

func normalizeHostPort(h string) string {
	h = strings.TrimSpace(h)
	h = strings.TrimSuffix(h, ":80")
	h = strings.TrimSuffix(h, ":443")
	return h
}

func (s *Server) checkRateLimit(ip string) error {
	s.rateMu.Lock()
	defer s.rateMu.Unlock()
	e, ok := s.fails[ip]
	if !ok {
		return nil
	}
	if time.Now().Before(e.LockedUntil) {
		rem := int(time.Until(e.LockedUntil).Seconds())
		return fmt.Errorf("失败次数过多，请 %d 秒后再试", rem)
	}
	return nil
}

func (s *Server) recordLoginFailure(ip string) {
	s.rateMu.Lock()
	defer s.rateMu.Unlock()
	e, ok := s.fails[ip]
	if !ok {
		e = &failEntry{}
		s.fails[ip] = e
	}
	e.Count++
	if e.Count >= 5 {
		e.LockedUntil = time.Now().Add(5 * time.Minute)
		e.Count = 0
	}
}

func (s *Server) clearLoginFailure(ip string) {
	s.rateMu.Lock()
	defer s.rateMu.Unlock()
	delete(s.fails, ip)
}

// ---------------- Auth Endpoints ----------------

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	sess := s.authenticateRequest(r)
	resp := map[string]any{
		"authenticated":  sess.Authenticated,
		"username":       sess.Username,
		"method":         sess.Method,
		"has_password":   s.authStore.HasPassword(),
		"allow_dsm_auth": s.authStore.AllowDSMAuth(),
		"version":        protocol.Version,
		"bootstrap_cmd":  s.cfg.BootstrapCmd,
	}
	if sess.Authenticated {
		resp["csrf_token"] = s.csrfTokenFor(sess.SessionKey)
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	if err := s.checkRateLimit(ip); err != nil {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": err.Error()})
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "无效请求"})
		return
	}
	if !s.authStore.HasPassword() {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "尚未设置独立管理密码，请先在 DSM 桌面打开本应用或使用初始化令牌设置密码"})
		return
	}
	if !s.authStore.VerifyPassword(req.Password) {
		s.recordLoginFailure(ip)
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "密码错误"})
		return
	}
	s.clearLoginFailure(ip)
	val := s.makeSessionCookieValue("admin")
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    val,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(sessionTTL.Seconds()),
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated": true,
		"username":      "admin",
		"method":        "password",
		"csrf_token":    s.csrfTokenFor(val),
	})
}

func (s *Server) handleAuthSetup(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	if err := s.checkRateLimit(ip); err != nil {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": err.Error()})
		return
	}
	if s.authStore.HasPassword() {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "独立密码已初始化，请直接登录"})
		return
	}
	var req struct {
		SetupToken string `json:"setup_token"`
		Password   string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "无效请求"})
		return
	}
	tokenPath := filepath.Join(s.cfg.DataDir, "setup.token")
	rawTok, err := os.ReadFile(tokenPath)
	if err != nil {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "未找到初始化令牌文件，请通过 DSM 管理员会话登录或运行 CLI 设置密码"})
		return
	}
	want := strings.TrimSpace(string(rawTok))
	got := strings.TrimSpace(req.SetupToken)
	if want == "" || subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
		s.recordLoginFailure(ip)
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "初始化令牌不正确"})
		return
	}
	if err := s.authStore.SetPassword(req.Password); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	_ = os.Remove(tokenPath)
	s.clearLoginFailure(ip)
	val := s.makeSessionCookieValue("admin")
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    val,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(sessionTTL.Seconds()),
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated": true,
		"username":      "admin",
		"method":        "password",
		"csrf_token":    s.csrfTokenFor(val),
	})
}

func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		MaxAge:   -1,
	})
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request, sess authSession) {
	var req struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "无效请求"})
		return
	}
	// If password already exists and user authenticated via password (not DSM admin), require current password
	if s.authStore.HasPassword() && sess.Method != "dsm" {
		if !s.authStore.VerifyPassword(req.CurrentPassword) {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "当前密码不正确"})
			return
		}
	}
	if err := s.authStore.SetPassword(req.NewPassword); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	_ = os.Remove(filepath.Join(s.cfg.DataDir, "setup.token"))
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleToggleDSMAuth(w http.ResponseWriter, r *http.Request, sess authSession) {
	var req struct {
		AllowDSMAuth bool `json:"allow_dsm_auth"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "无效请求"})
		return
	}
	if !req.AllowDSMAuth && !s.authStore.HasPassword() {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请先设置独立管理密码，再关闭 DSM 会话联动登录"})
		return
	}
	if err := s.authStore.SetAllowDSMAuth(req.AllowDSMAuth); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"allow_dsm_auth": req.AllowDSMAuth})
}

// ---------------- Proxy API Endpoints ----------------

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request, sess authSession) {
	st, err := s.adminClient.Status(r.Context())
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"daemon": protocol.DaemonStatus{
				Connected:      false,
				Version:        protocol.Version,
				AdminSockPath:  s.cfg.AdminSock,
				BrokerSockPath: protocol.DefaultBrokerSock,
			},
			"daemon_error":   err.Error(),
			"bootstrap_cmd":  s.cfg.BootstrapCmd,
			"has_password":   s.authStore.HasPassword(),
			"allow_dsm_auth": s.authStore.AllowDSMAuth(),
			"operator":       sess.Username,
			"auth_method":    sess.Method,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"daemon":         st,
		"bootstrap_cmd":  s.cfg.BootstrapCmd,
		"has_password":   s.authStore.HasPassword(),
		"allow_dsm_auth": s.authStore.AllowDSMAuth(),
		"operator":       sess.Username,
		"auth_method":    sess.Method,
	})
}

func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request, sess authSession) {
	var req protocol.SettingsUpdateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	req.Operator = sess.Method + ":" + sess.Username
	out, err := s.adminClient.UpdateSettings(r.Context(), req)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleListPackages(w http.ResponseWriter, r *http.Request, _ authSession) {
	pkgs, err := s.adminClient.ListPackages(r.Context())
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"packages": pkgs})
}

func (s *Server) handleNativeRoot(w http.ResponseWriter, r *http.Request, sess authSession) {
	var req protocol.NativeRootActionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	req.Operator = sess.Method + ":" + sess.Username
	out, err := s.adminClient.ApplyNativeRoot(r.Context(), req)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleReconcile(w http.ResponseWriter, r *http.Request, _ authSession) {
	if err := s.adminClient.Reconcile(r.Context()); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handlePackageBinaries(w http.ResponseWriter, r *http.Request, _ authSession) {
	pkg := r.URL.Query().Get("package")
	bins, err := s.adminClient.ListPackageBinaries(r.Context(), pkg)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"binaries": bins})
}

func (s *Server) handleListPolicies(w http.ResponseWriter, r *http.Request, _ authSession) {
	pols, err := s.adminClient.ListPolicies(r.Context())
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"policies": pols})
}

func (s *Server) handleUpsertPolicy(w http.ResponseWriter, r *http.Request, sess authSession) {
	var p protocol.BrokerPolicy
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	p.UpdatedBy = sess.Method + ":" + sess.Username
	out, err := s.adminClient.UpsertPolicy(r.Context(), p)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleDeletePolicy(w http.ResponseWriter, r *http.Request, sess authSession) {
	pkg := r.PathValue("pkg")
	if err := s.adminClient.DeletePolicy(r.Context(), pkg, sess.Method+":"+sess.Username); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func (s *Server) handleListPending(w http.ResponseWriter, r *http.Request, _ authSession) {
	list, err := s.adminClient.ListPending(r.Context())
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"pending": list})
}

func (s *Server) handleDecidePending(w http.ResponseWriter, r *http.Request, sess authSession) {
	id := r.PathValue("id")
	var dec protocol.ApproveDecisionRequest
	if err := json.NewDecoder(r.Body).Decode(&dec); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	dec.Operator = sess.Method + ":" + sess.Username
	out, err := s.adminClient.DecidePending(r.Context(), id, dec)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleListScripts(w http.ResponseWriter, r *http.Request, _ authSession) {
	inc := r.URL.Query().Get("content") == "1" || r.URL.Query().Get("content") == "true"
	scripts, err := s.adminClient.ListScripts(r.Context(), inc)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"scripts": scripts})
}

func (s *Server) handleRunScript(w http.ResponseWriter, r *http.Request, sess authSession) {
	var req protocol.ScriptRunRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	req.Operator = sess.Method + ":" + sess.Username
	out, err := s.adminClient.RunScript(r.Context(), req)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleListCapabilities(w http.ResponseWriter, r *http.Request, _ authSession) {
	caps, err := s.adminClient.ListCapabilities(r.Context())
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"capabilities": caps})
}

func (s *Server) handleApplyCapability(w http.ResponseWriter, r *http.Request, sess authSession) {
	var req protocol.CapabilityActionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	req.Operator = sess.Method + ":" + sess.Username
	out, err := s.adminClient.ApplyCapability(r.Context(), req)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleAudit(w http.ResponseWriter, r *http.Request, _ authSession) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	category := r.URL.Query().Get("category")
	target := r.URL.Query().Get("target")
	events, err := s.adminClient.QueryAudit(r.Context(), limit, category, target)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": events})
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	// Trust X-Real-IP only when proxied from local DSM CGI / loopback
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		if realIP := strings.TrimSpace(r.Header.Get("X-Real-IP")); realIP != "" {
			return realIP
		}
	}
	return host
}

func hashShort(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:12])
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
