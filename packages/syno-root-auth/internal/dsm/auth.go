package dsm

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"os/exec"
	"os/user"
	"strings"
	"time"

	"syno-root-auth/internal/protocol"
)

const DefaultSynocgidCheckSock = "/var/run/synocgid/synocgid.session.check.socket"

// VerifyDSMAuthCookie validates a DSM 'id' session cookie.
// Primary path: DSM 7 native synocgid.session.check.socket (same verifier used by DSM synoscgi_socket.js,
// supports HTTPS/reverse-proxy sessions without IP-mismatch or SynoToken issues).
// Fallback path: /usr/syno/synoman/webman/authenticate.cgi.
func (m *Manager) VerifyDSMAuthCookie(ctx context.Context, cookieID, remoteAddr string) protocol.DSMAuthCheckResponse {
	cookieID = strings.TrimSpace(cookieID)
	if cookieID == "" || strings.ContainsAny(cookieID, ";\r\n ") {
		return protocol.DSMAuthCheckResponse{Authenticated: false, Reason: "missing or invalid cookie"}
	}

	// 1. Primary: synocgid native Unix socket
	sockPath := m.SynocgidSock
	if sockPath == "" {
		sockPath = DefaultSynocgidCheckSock
	}
	if _, err := os.Stat(sockPath); err == nil {
		if res, ok := verifyViaSynocgid(ctx, sockPath, cookieID, remoteAddr); ok {
			return res
		}
	}

	// 2. Fallback: authenticate.cgi
	return m.verifyViaAuthenticateCGI(ctx, cookieID, remoteAddr)
}

type synocgidCheckResponse struct {
	Auth   int    `json:"auth"`
	SzName string `json:"szName"`
}

func verifyViaSynocgid(ctx context.Context, sockPath, cookieID, remoteAddr string) (protocol.DSMAuthCheckResponse, bool) {
	if remoteAddr == "" {
		remoteAddr = "127.0.0.1"
	}
	dialer := net.Dialer{Timeout: 3 * time.Second}
	conn, err := dialer.DialContext(ctx, "unix", sockPath)
	if err != nil {
		return protocol.DSMAuthCheckResponse{}, false
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))

	payload := map[string]any{
		"szCgiId":            cookieID,
		"nameSize":           493,
		"bSkipTimeout":       true,
		"allowUsers":         31, // 1|2|4|8|16 (same mask used by DSM synoscgi_socket.js)
		"pszApiData":         `{"AllowRelay":false,"api":"SYNO.Core.Desktop.Timeout","method":"check"}`,
		"szEnvIp":            "::1",
		"cgi_sid":            cookieID,
		"cgi_phCookies":      map[string]string{"id": cookieID},
		"cgi_phOptions":      map[string]string{"app": "current.users", "synotoken": "--------"},
		"cgi_SYNO_REMOTE_IP": remoteAddr,
		"cgi_szSessFile":     "/usr/syno/etc/private/session/current.users",
		"cgi_szLockFile":     "/usr/syno/etc/private/session/current.users.lock",
		"cgi_szTimeDir":      "/usr/syno/etc/private/session/current.users.access.time",
		"cgi_szTempFile":     "/usr/syno/etc/private/session/current.users.tmp",
		"cgi_cgitimeout":     60,
		"cgi_bSkipCheckIP":   true,
	}
	rawReq, err := json.Marshal(payload)
	if err != nil {
		return protocol.DSMAuthCheckResponse{}, false
	}
	if _, err := conn.Write(rawReq); err != nil {
		return protocol.DSMAuthCheckResponse{}, false
	}
	if uc, ok := conn.(*net.UnixConn); ok {
		_ = uc.CloseWrite()
	}

	rawResp, err := io.ReadAll(io.LimitReader(conn, 64*1024))
	if err != nil || len(rawResp) == 0 {
		return protocol.DSMAuthCheckResponse{}, false
	}
	var parsed synocgidCheckResponse
	if err := json.Unmarshal(rawResp, &parsed); err != nil {
		return protocol.DSMAuthCheckResponse{}, false
	}
	username := strings.TrimSpace(parsed.SzName)
	if parsed.Auth <= 0 || username == "" {
		return protocol.DSMAuthCheckResponse{
			Authenticated: false,
			Reason:        "dsm session invalid or expired",
		}, true
	}
	// In DSM synocgid protocol, auth == 2 indicates administrator privilege.
	isAdmin := parsed.Auth == 2 || IsDSMUserAdmin(username)
	if !isAdmin {
		return protocol.DSMAuthCheckResponse{
			Authenticated: false,
			Username:      username,
			IsAdmin:       false,
			Reason:        "user is not in administrators group",
		}, true
	}
	return protocol.DSMAuthCheckResponse{
		Authenticated: true,
		Username:      username,
		IsAdmin:       true,
	}, true
}

func (m *Manager) verifyViaAuthenticateCGI(ctx context.Context, cookieID, remoteAddr string) protocol.DSMAuthCheckResponse {
	if m.AuthCGIBin == "" {
		return protocol.DSMAuthCheckResponse{Authenticated: false, Reason: "authenticate.cgi not available"}
	}
	if _, err := os.Stat(m.AuthCGIBin); err != nil {
		return protocol.DSMAuthCheckResponse{Authenticated: false, Reason: "authenticate.cgi not found"}
	}

	runCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	cmd := exec.CommandContext(runCtx, m.AuthCGIBin)
	cmd.Env = []string{
		"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
		"HTTP_COOKIE=id=" + cookieID,
		"REMOTE_ADDR=" + remoteAddr,
		"REQUEST_METHOD=GET",
	}
	out, err := cmd.Output()
	if err != nil {
		return protocol.DSMAuthCheckResponse{Authenticated: false, Reason: "authenticate.cgi failed"}
	}
	username := strings.TrimSpace(string(out))
	if username == "" {
		return protocol.DSMAuthCheckResponse{Authenticated: false, Reason: "dsm session invalid or expired"}
	}
	isAdmin := IsDSMUserAdmin(username)
	if !isAdmin {
		return protocol.DSMAuthCheckResponse{
			Authenticated: false,
			Username:      username,
			IsAdmin:       false,
			Reason:        "user is not in administrators group",
		}
	}
	return protocol.DSMAuthCheckResponse{
		Authenticated: true,
		Username:      username,
		IsAdmin:       true,
	}
}

// IsDSMUserAdmin checks whether username is root or in the DSM 'administrators' group.
func IsDSMUserAdmin(username string) bool {
	if username == "root" {
		return true
	}
	if u, err := user.Lookup(username); err == nil {
		if adminGrp, err := user.LookupGroup("administrators"); err == nil {
			if u.Gid == adminGrp.Gid {
				return true
			}
			if gids, err := u.GroupIds(); err == nil {
				for _, g := range gids {
					if g == adminGrp.Gid {
						return true
					}
				}
			}
		}
	}
	data, err := os.ReadFile("/etc/group")
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, "administrators:") {
			continue
		}
		parts := strings.Split(line, ":")
		if len(parts) < 4 {
			continue
		}
		for _, member := range strings.Split(parts[3], ",") {
			if strings.TrimSpace(member) == username {
				return true
			}
		}
	}
	return false
}
