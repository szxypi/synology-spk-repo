package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"syno-dbx/internal/config"
)

const SessionCookieName = "syno_dbx_session"

type Session struct {
	User string `json:"u"`
	Exp  int64  `json:"e"`
}

type DSMAuthResult struct {
	Success    bool
	RequireOTP bool
	ErrorMsg   string
}

type Manager struct {
	secret     []byte
	httpClient *http.Client

	mu       sync.Mutex
	failures map[string][]time.Time
}

func NewManager(dataDir string) (*Manager, error) {
	secPath := filepath.Join(dataDir, ".console_session_secret")
	var secret []byte
	if raw, err := os.ReadFile(secPath); err == nil && len(raw) >= 32 {
		secret = raw[:32]
	} else {
		secret = make([]byte, 32)
		if _, err := rand.Read(secret); err != nil {
			return nil, err
		}
		if err := os.WriteFile(secPath, secret, 0o600); err != nil {
			return nil, err
		}
	}

	return &Manager{
		secret: secret,
		httpClient: &http.Client{
			Timeout: 8 * time.Second,
		},
		failures: map[string][]time.Time{},
	}, nil
}

func IsHTTPSRequest(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	return strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func ClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	if ip != nil && (ip.IsLoopback() || isPrivateIP(ip)) {
		if xri := strings.TrimSpace(r.Header.Get("X-Real-IP")); xri != "" {
			return xri
		}
		if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
			if first, _, _ := strings.Cut(xff, ","); strings.TrimSpace(first) != "" {
				return strings.TrimSpace(first)
			}
		}
	}
	return host
}

// IsLANRequest returns true only for direct loopback/private-network IP access without reverse proxy headers.
func IsLANRequest(r *http.Request) bool {
	if r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("X-Real-IP") != "" || r.Header.Get("X-Forwarded-Host") != "" {
		return false
	}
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

func (m *Manager) IssueSession(w http.ResponseWriter, r *http.Request, user string, hours int) error {
	if hours <= 0 {
		hours = 168
	}
	sess := Session{
		User: user,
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
	p64, sig, ok := strings.Cut(token, ".")
	if !ok {
		return Session{}, false
	}
	mac := hmac.New(sha256.New, m.secret)
	mac.Write([]byte(p64))
	expected := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(sig), []byte(expected)) {
		return Session{}, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(p64)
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
	cutoff := time.Now().Add(-5 * time.Minute)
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

// AuthenticateDSM validates Synology DSM credentials via local SYNO.API.Auth.
func (m *Manager) AuthenticateDSM(ctx context.Context, cfg config.AuthSettings, account, password, otpCode string) (DSMAuthResult, error) {
	account = strings.TrimSpace(account)
	if account == "" || password == "" {
		return DSMAuthResult{ErrorMsg: "请输入群晖 DSM 账号和密码"}, nil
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
		"session": {"SynoDBX"},
		"format":  {"sid"},
	}
	if strings.TrimSpace(otpCode) != "" {
		form.Set("otp_code", strings.TrimSpace(otpCode))
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/webapi/auth.cgi", strings.NewReader(form.Encode()))
	if err != nil {
		return DSMAuthResult{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := m.httpClient.Do(req)
	if err != nil {
		return DSMAuthResult{ErrorMsg: fmt.Sprintf("无法连接本地 DSM 认证接口 (%s): %v", baseURL, err)}, nil
	}
	defer resp.Body.Close()

	var payload struct {
		Success bool `json:"success"`
		Error   struct {
			Code int `json:"code"`
		} `json:"error"`
		Data struct {
			SID string `json:"sid"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return DSMAuthResult{ErrorMsg: "解析 DSM 认证响应失败"}, nil
	}

	if payload.Success {
		if payload.Data.SID != "" {
			logoutForm := url.Values{
				"api":     {"SYNO.API.Auth"},
				"version": {"6"},
				"method":  {"logout"},
				"session": {"SynoDBX"},
				"_sid":    {payload.Data.SID},
			}
			lreq, lerr := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/webapi/auth.cgi", strings.NewReader(logoutForm.Encode()))
			if lerr == nil {
				lreq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				if lresp, err := m.httpClient.Do(lreq); err == nil {
					_ = lresp.Body.Close()
				}
			}
		}
		return DSMAuthResult{Success: true}, nil
	}

	switch payload.Error.Code {
	case 400:
		return DSMAuthResult{ErrorMsg: "群晖账号或密码错误"}, nil
	case 401:
		return DSMAuthResult{ErrorMsg: "该账号已被停用"}, nil
	case 403, 404, 406:
		return DSMAuthResult{RequireOTP: true, ErrorMsg: "请输入二步验证 (OTP) 动态口令"}, nil
	case 407:
		return DSMAuthResult{ErrorMsg: "登录失败次数过多，DSM 已临时锁定"}, nil
	default:
		return DSMAuthResult{ErrorMsg: fmt.Sprintf("DSM 认证失败 (错误码 %d)", payload.Error.Code)}, nil
	}
}
