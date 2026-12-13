package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"syno-docker-portal/internal/config"
)

const (
	SessionCookieName   = "syno_portal_session"
	OIDCStateCookieName = "syno_portal_oidc_state"
)

type Session struct {
	User string `json:"u"`
	Mode string `json:"m"`
	Exp  int64  `json:"e"`
}

type DSMAuthResult struct {
	Success    bool
	RequireOTP bool
	ErrorMsg   string
}

type oidcDiscovery struct {
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	UserinfoEndpoint      string `json:"userinfo_endpoint"`
}

type Manager struct {
	secret     []byte
	httpClient *http.Client

	mu       sync.Mutex
	failures map[string][]time.Time
}

func NewManager(dataDir string) (*Manager, error) {
	secPath := filepath.Join(dataDir, ".session_secret")
	var secret []byte
	if raw, err := os.ReadFile(secPath); err == nil && len(raw) >= 32 {
		secret = raw[:32]
	} else {
		secret = make([]byte, 32)
		if _, err := rand.Read(secret); err != nil {
			return nil, err
		}
		_ = os.WriteFile(secPath, secret, 0o600)
	}

	return &Manager{
		secret: secret,
		httpClient: &http.Client{
			Timeout: 10 * time.Second,
			Transport: &http.Transport{
				TLSClientConfig: &tls.Config{InsecureSkipVerify: false},
			},
		},
		failures: map[string][]time.Time{},
	}, nil
}

// IsHTTPSRequest reports whether the client reached the portal over HTTPS (directly or via reverse proxy).
func IsHTTPSRequest(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		return true
	}
	return false
}

// ClientIP returns the remote IP (respecting X-Real-IP / X-Forwarded-For only when RemoteAddr is loopback/private).
func ClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(strings.TrimSpace(host))
	if ip != nil && (ip.IsLoopback() || isPrivateIP(ip)) {
		if xri := strings.TrimSpace(r.Header.Get("X-Real-IP")); xri != "" {
			return xri
		}
		if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
			parts := strings.Split(xff, ",")
			if first := strings.TrimSpace(parts[0]); first != "" {
				return first
			}
		}
	}
	return host
}

// IsLANRequest returns true ONLY for direct private-network IP access (not via reverse-proxied public domains).
func IsLANRequest(r *http.Request) bool {
	// Any reverse proxy forwarding header means the request came through an external/proxy entrypoint
	if r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("X-Real-IP") != "" || r.Header.Get("X-Forwarded-Host") != "" {
		return false
	}

	// Host must be a private/loopback IP or localhost (public domain access always requires auth)
	reqHost := r.Host
	if h, _, err := net.SplitHostPort(reqHost); err == nil {
		reqHost = h
	}
	reqHost = strings.Trim(reqHost, "[]")
	if !strings.EqualFold(reqHost, "localhost") {
		hostIP := net.ParseIP(reqHost)
		if hostIP == nil || (!hostIP.IsLoopback() && !isPrivateIP(hostIP)) {
			return false
		}
	}

	// Direct TCP peer IP must also be private or loopback
	remoteHost, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		remoteHost = r.RemoteAddr
	}
	remoteIP := net.ParseIP(strings.Trim(remoteHost, "[]"))
	if remoteIP == nil {
		return false
	}
	return remoteIP.IsLoopback() || isPrivateIP(remoteIP)
}

func isPrivateIP(ip net.IP) bool {
	if ip4 := ip.To4(); ip4 != nil {
		// 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, 100.64.0.0/10 (CGNAT/Tailscale/EasyTier), 169.254.0.0/16
		switch {
		case ip4[0] == 10:
			return true
		case ip4[0] == 172 && ip4[1] >= 16 && ip4[1] <= 31:
			return true
		case ip4[0] == 192 && ip4[1] == 168:
			return true
		case ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127:
			return true
		case ip4[0] == 169 && ip4[1] == 254:
			return true
		}
		return false
	}
	// IPv6 ULA fc00::/7 or link-local fe80::/10
	return len(ip) == net.IPv6len && ((ip[0]&0xfe) == 0xfc || (ip[0] == 0xfe && (ip[1]&0xc0) == 0x80))
}

func (m *Manager) RequiresAuth(r *http.Request, cfg config.AuthSettings) bool {
	if !cfg.Enabled {
		return false
	}
	if cfg.ExternalOnly && IsLANRequest(r) {
		return false
	}
	return true
}

func (m *Manager) IssueSession(w http.ResponseWriter, r *http.Request, user, mode string, hours int) error {
	if hours <= 0 {
		hours = 168
	}
	sess := Session{
		User: user,
		Mode: mode,
		Exp:  time.Now().Add(time.Duration(hours) * time.Hour).Unix(),
	}
	token, err := m.signToken(sess)
	if err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   IsHTTPSRequest(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   hours * 3600,
	})
	return nil
}

func (m *Manager) ClearSession(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   IsHTTPSRequest(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

func (m *Manager) VerifySession(r *http.Request) (Session, bool) {
	c, err := r.Cookie(SessionCookieName)
	if err != nil || c.Value == "" {
		return Session{}, false
	}
	sess, ok := m.verifyToken(c.Value)
	if !ok || time.Now().Unix() > sess.Exp {
		return Session{}, false
	}
	return sess, true
}

func (m *Manager) signToken(sess Session) (string, error) {
	payload, err := json.Marshal(sess)
	if err != nil {
		return "", err
	}
	p64 := base64.RawURLEncoding.EncodeToString(payload)
	mac := hmac.New(sha256.New, m.secret)
	mac.Write([]byte(p64))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return p64 + "." + sig, nil
}

func (m *Manager) verifyToken(token string) (Session, bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 2 {
		return Session{}, false
	}
	mac := hmac.New(sha256.New, m.secret)
	mac.Write([]byte(parts[0]))
	expected := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(parts[1]), []byte(expected)) {
		return Session{}, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return Session{}, false
	}
	var sess Session
	if err := json.Unmarshal(raw, &sess); err != nil || sess.User == "" {
		return Session{}, false
	}
	return sess, true
}

func (m *Manager) IsRateLimited(ip string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	cutoff := now.Add(-5 * time.Minute)
	list := m.failures[ip]
	kept := list[:0]
	for _, ts := range list {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	m.failures[ip] = kept
	return len(kept) >= 10
}

func (m *Manager) RecordFailure(ip string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failures[ip] = append(m.failures[ip], time.Now())
}

func (m *Manager) ResetFailures(ip string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.failures, ip)
}

func IsUserAllowed(user, allowedCSV string) bool {
	allowedCSV = strings.TrimSpace(allowedCSV)
	if allowedCSV == "" {
		return true
	}
	u := strings.ToLower(strings.TrimSpace(user))
	for _, item := range strings.Split(allowedCSV, ",") {
		if strings.ToLower(strings.TrimSpace(item)) == u {
			return true
		}
	}
	return false
}

// AuthenticateDSM validates credentials against Synology DSM's native SYNO.API.Auth (supports 2FA OTP).
func (m *Manager) AuthenticateDSM(ctx context.Context, cfg config.AuthSettings, account, password, otpCode string) (DSMAuthResult, error) {
	account = strings.TrimSpace(account)
	if account == "" || password == "" {
		return DSMAuthResult{ErrorMsg: "请输入群晖账号和密码"}, nil
	}
	if !IsUserAllowed(account, cfg.AllowedUsers) {
		return DSMAuthResult{ErrorMsg: "该账号不在允许访问的白名单中"}, nil
	}

	baseURL := strings.TrimRight(strings.TrimSpace(cfg.DSMURL), "/")
	if baseURL == "" {
		baseURL = "http://127.0.0.1:5000"
	}

	form := url.Values{
		"api":     {"SYNO.API.Auth"},
		"version": {"6"},
		"method":  {"login"},
		"account": {account},
		"passwd":  {password},
		"session": {"SynoDockerPortal"},
		"format":  {"sid"},
	}
	if strings.TrimSpace(otpCode) != "" {
		form.Set("otp_code", strings.TrimSpace(otpCode))
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/webapi/entry.cgi", strings.NewReader(form.Encode()))
	if err != nil {
		return DSMAuthResult{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := m.httpClient.Do(req)
	if err != nil {
		return DSMAuthResult{ErrorMsg: "无法连接本机 DSM 认证服务：" + err.Error()}, nil
	}
	defer resp.Body.Close()

	var body struct {
		Success bool `json:"success"`
		Data    struct {
			SID string `json:"sid"`
		} `json:"data"`
		Error struct {
			Code int `json:"code"`
		} `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil {
		return DSMAuthResult{ErrorMsg: "DSM 认证响应解析失败"}, nil
	}

	if body.Success {
		// Cleanly logout the temporary DSM API session
		if body.Data.SID != "" {
			go m.logoutDSM(baseURL, body.Data.SID)
		}
		return DSMAuthResult{Success: true}, nil
	}

	switch body.Error.Code {
	case 400:
		return DSMAuthResult{ErrorMsg: "群晖账号或密码错误"}, nil
	case 401:
		return DSMAuthResult{ErrorMsg: "该群晖账号已被停用"}, nil
	case 402:
		return DSMAuthResult{ErrorMsg: "权限不足"}, nil
	case 403:
		return DSMAuthResult{RequireOTP: true, ErrorMsg: "请输入 6 位两步验证（OTP）动态码"}, nil
	case 404:
		return DSMAuthResult{RequireOTP: true, ErrorMsg: "两步验证码错误，请重试"}, nil
	case 406:
		return DSMAuthResult{RequireOTP: true, ErrorMsg: "该账号已强制开启两步验证，请先在 DSM 中完成配置"}, nil
	case 407:
		return DSMAuthResult{ErrorMsg: "当前 IP 已被 DSM 封锁，请稍后再试"}, nil
	default:
		return DSMAuthResult{ErrorMsg: fmt.Sprintf("DSM 认证失败（错误码 %d）", body.Error.Code)}, nil
	}
}

func (m *Manager) logoutDSM(baseURL, sid string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	q := url.Values{
		"api":     {"SYNO.API.Auth"},
		"version": {"6"},
		"method":  {"logout"},
		"session": {"SynoDockerPortal"},
		"_sid":    {sid},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/webapi/entry.cgi?"+q.Encode(), nil)
	if err != nil {
		return
	}
	if resp, err := m.httpClient.Do(req); err == nil {
		resp.Body.Close()
	}
}

// OIDCStart initiates OIDC Authorization Code flow (compatible with Synology SSO Server).
func (m *Manager) OIDCStart(ctx context.Context, w http.ResponseWriter, r *http.Request, cfg config.AuthSettings, next string) (string, error) {
	disc, err := m.fetchOIDCDiscovery(ctx, cfg.OIDCIssuer)
	if err != nil {
		return "", err
	}
	if disc.AuthorizationEndpoint == "" {
		return "", errors.New("OIDC discovery missing authorization_endpoint")
	}

	stateBytes := make([]byte, 16)
	_, _ = rand.Read(stateBytes)
	state := hex.EncodeToString(stateBytes)

	if next == "" || !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") {
		next = "/"
	}
	cookieVal := state + "|" + next
	http.SetCookie(w, &http.Cookie{
		Name:     OIDCStateCookieName,
		Value:    base64.RawURLEncoding.EncodeToString([]byte(cookieVal)),
		Path:     "/",
		HttpOnly: true,
		Secure:   IsHTTPSRequest(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   600,
	})

	redirectURI := resolveRedirectURI(r, cfg)
	u, err := url.Parse(disc.AuthorizationEndpoint)
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("response_type", "code")
	q.Set("client_id", cfg.OIDCClientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("scope", "openid profile email")
	q.Set("state", state)
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// OIDCCallback verifies state, exchanges the code, and returns (username, nextURL).
func (m *Manager) OIDCCallback(ctx context.Context, w http.ResponseWriter, r *http.Request, cfg config.AuthSettings) (string, string, error) {
	stateParam := r.URL.Query().Get("state")
	code := r.URL.Query().Get("code")
	if code == "" || stateParam == "" {
		return "", "", errors.New("缺少 OIDC 回调参数 code 或 state")
	}

	c, err := r.Cookie(OIDCStateCookieName)
	if err != nil {
		return "", "", errors.New("OIDC 状态 Cookie 已过期，请重新登录")
	}
	http.SetCookie(w, &http.Cookie{Name: OIDCStateCookieName, Value: "", Path: "/", MaxAge: -1})

	rawState, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil {
		return "", "", errors.New("OIDC 状态校验失败")
	}
	parts := strings.SplitN(string(rawState), "|", 2)
	if len(parts) != 2 || !hmac.Equal([]byte(parts[0]), []byte(stateParam)) {
		return "", "", errors.New("OIDC state 不匹配")
	}
	next := parts[1]

	disc, err := m.fetchOIDCDiscovery(ctx, cfg.OIDCIssuer)
	if err != nil {
		return "", "", err
	}
	redirectURI := resolveRedirectURI(r, cfg)

	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"client_id":     {cfg.OIDCClientID},
		"client_secret": {cfg.OIDCClientSecret},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, disc.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := m.httpClient.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()

	var tok struct {
		AccessToken string `json:"access_token"`
		IDToken     string `json:"id_token"`
		Error       string `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&tok); err != nil {
		return "", "", err
	}
	if resp.StatusCode >= 400 || tok.Error != "" {
		return "", "", fmt.Errorf("OIDC 换取令牌失败: %s", tok.Error)
	}

	username := ""
	if disc.UserinfoEndpoint != "" && tok.AccessToken != "" {
		username = m.fetchOIDCUserinfo(ctx, disc.UserinfoEndpoint, tok.AccessToken)
	}
	if username == "" && tok.IDToken != "" {
		username = extractJWTUsername(tok.IDToken)
	}
	if username == "" {
		return "", "", errors.New("无法从 OIDC 响应中获取用户名")
	}
	if !IsUserAllowed(username, cfg.AllowedUsers) {
		return "", "", errors.New("该账号不在允许访问的白名单中")
	}
	return username, next, nil
}

func (m *Manager) fetchOIDCDiscovery(ctx context.Context, issuer string) (oidcDiscovery, error) {
	issuer = strings.TrimSpace(issuer)
	if issuer == "" {
		return oidcDiscovery{}, errors.New("未配置 OIDC Issuer 地址")
	}
	discURL := issuer
	if !strings.Contains(discURL, ".well-known/openid-configuration") {
		discURL = strings.TrimRight(discURL, "/") + "/.well-known/openid-configuration"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, discURL, nil)
	if err != nil {
		return oidcDiscovery{}, err
	}
	resp, err := m.httpClient.Do(req)
	if err != nil {
		return oidcDiscovery{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return oidcDiscovery{}, fmt.Errorf("OIDC discovery HTTP %d", resp.StatusCode)
	}
	var d oidcDiscovery
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&d); err != nil {
		return oidcDiscovery{}, err
	}
	return d, nil
}

func (m *Manager) fetchOIDCUserinfo(ctx context.Context, endpoint, accessToken string) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	resp, err := m.httpClient.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	var claims map[string]any
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&claims); err != nil {
		return ""
	}
	for _, k := range []string{"preferred_username", "username", "name", "email", "sub"} {
		if v, ok := claims[k].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func extractJWTUsername(idToken string) string {
	parts := strings.Split(idToken, ".")
	if len(parts) < 2 {
		return ""
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var claims map[string]any
	if err := json.Unmarshal(raw, &claims); err != nil {
		return ""
	}
	for _, k := range []string{"preferred_username", "username", "name", "email", "sub"} {
		if v, ok := claims[k].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func resolveRedirectURI(r *http.Request, cfg config.AuthSettings) string {
	if u := strings.TrimSpace(cfg.OIDCRedirectURL); u != "" {
		return u
	}
	scheme := "http"
	if IsHTTPSRequest(r) {
		scheme = "https"
	}
	host := r.Host
	if xfh := strings.TrimSpace(r.Header.Get("X-Forwarded-Host")); xfh != "" {
		host = xfh
	}
	return fmt.Sprintf("%s://%s/api/auth/oidc/callback", scheme, host)
}
