package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"syno-docker-portal/internal/auth"
)

func (s *Server) withAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if isPublicPath(p) {
			next.ServeHTTP(w, r)
			return
		}

		snap := s.store.Snapshot()
		if !s.authMgr.RequiresAuth(r, snap.Settings.Auth) {
			next.ServeHTTP(w, r)
			return
		}

		if _, ok := s.authMgr.VerifySession(r); ok {
			next.ServeHTTP(w, r)
			return
		}

		// API endpoints return 401 JSON; page / proxy requests redirect to /login
		if strings.HasPrefix(p, "/api/") {
			writeJSON(w, http.StatusUnauthorized, map[string]any{
				"error":         "需要登录后访问",
				"auth_required": true,
			})
			return
		}

		target := r.URL.RequestURI()
		if target == "" || !strings.HasPrefix(target, "/") {
			target = "/"
		}
		http.Redirect(w, r, "/login?next="+url.QueryEscape(target), http.StatusFound)
	})
}

func isPublicPath(p string) bool {
	switch p {
	case "/api/health",
		"/api/auth/status",
		"/api/auth/login",
		"/api/auth/logout",
		"/api/auth/oidc/login",
		"/api/auth/oidc/callback",
		"/login",
		"/login.html",
		"/style.css",
		"/favicon.ico",
		"/favicon.svg",
		"/favicon.png":
		return true
	}
	return false
}

func (s *Server) handleLoginPage(w http.ResponseWriter, r *http.Request) {
	snap := s.store.Snapshot()
	// Already authenticated or LAN bypass -> go straight to next
	if !s.authMgr.RequiresAuth(r, snap.Settings.Auth) {
		http.Redirect(w, r, safeNextURL(r.URL.Query().Get("next")), http.StatusFound)
		return
	}
	if _, ok := s.authMgr.VerifySession(r); ok {
		http.Redirect(w, r, safeNextURL(r.URL.Query().Get("next")), http.StatusFound)
		return
	}
	data, err := webFS.ReadFile("web/login.html")
	if err != nil {
		http.Error(w, "login page missing", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	snap := s.store.Snapshot()
	cfg := snap.Settings.Auth
	isLAN := auth.IsLANRequest(r)
	requiresAuth := s.authMgr.RequiresAuth(r, cfg)
	sess, loggedIn := s.authMgr.VerifySession(r)

	writeJSON(w, http.StatusOK, map[string]any{
		"enabled":         cfg.Enabled,
		"external_only":   cfg.ExternalOnly,
		"mode":            cfg.Mode,
		"oidc_configured": cfg.OIDCIssuer != "" && cfg.OIDCClientID != "",
		"is_lan":          isLAN,
		"requires_auth":   requiresAuth,
		"authenticated":   loggedIn || !requiresAuth,
		"user":            sess.User,
		"portal_title":    snap.Settings.PortalTitle,
		"style":           snap.Settings.Style,
	})
}

func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	ip := auth.ClientIP(r)
	if s.authMgr.IsRateLimited(ip) {
		writeError(w, http.StatusTooManyRequests, "登录失败次数过多，请 5 分钟后再试")
		return
	}

	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		OTPCode  string `json:"otp_code"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式错误")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	cfg := s.store.Snapshot().Settings.Auth
	res, err := s.authMgr.AuthenticateDSM(ctx, cfg, req.Username, req.Password, req.OTPCode)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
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
	if err := s.authMgr.IssueSession(w, r, strings.TrimSpace(req.Username), "dsm", cfg.SessionHours); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":   true,
		"user": strings.TrimSpace(req.Username),
	})
}

func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	s.authMgr.ClearSession(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleOIDCLogin(w http.ResponseWriter, r *http.Request) {
	cfg := s.store.Snapshot().Settings.Auth
	if cfg.OIDCIssuer == "" || cfg.OIDCClientID == "" {
		http.Error(w, "尚未配置群晖 SSO Server（OIDC）参数，请先在局域网进入门户设置完成配置。", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	authURL, err := s.authMgr.OIDCStart(ctx, w, r, cfg, r.URL.Query().Get("next"))
	if err != nil {
		http.Error(w, "发起群晖 SSO 登录失败："+err.Error(), http.StatusBadGateway)
		return
	}
	http.Redirect(w, r, authURL, http.StatusFound)
}

func (s *Server) handleOIDCCallback(w http.ResponseWriter, r *http.Request) {
	cfg := s.store.Snapshot().Settings.Auth
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	user, next, err := s.authMgr.OIDCCallback(ctx, w, r, cfg)
	if err != nil {
		http.Redirect(w, r, "/login?error="+url.QueryEscape(err.Error()), http.StatusFound)
		return
	}
	if err := s.authMgr.IssueSession(w, r, user, "oidc", cfg.SessionHours); err != nil {
		http.Redirect(w, r, "/login?error="+url.QueryEscape(err.Error()), http.StatusFound)
		return
	}
	http.Redirect(w, r, safeNextURL(next), http.StatusFound)
}

func safeNextURL(next string) string {
	if next == "" || !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") {
		return "/"
	}
	return next
}
