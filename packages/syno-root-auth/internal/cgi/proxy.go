package cgiproxy

import (
	"io"
	"net"
	"net/http"
	"net/http/cgi"
	"net/url"
	"os"
	"strings"
	"time"
)

// Serve runs a single CGI request (invoked by DSM synoscgi via /webman/3rdparty/SynoRootAuth/index.cgi)
// and reverse-proxies it to the local SynoRootAuth HTTP server (e.g. http://127.0.0.1:9880).
func Serve(targetBase string) error {
	if targetBase == "" {
		targetBase = "http://127.0.0.1:9880"
	}
	targetURL, err := url.Parse(targetBase)
	if err != nil {
		return err
	}
	scriptName := os.Getenv("SCRIPT_NAME")
	pathInfo := os.Getenv("PATH_INFO")
	origHost := os.Getenv("HTTP_HOST")
	remoteAddr := os.Getenv("REMOTE_ADDR")

	handler := NewHandler(targetURL, scriptName, pathInfo, origHost, remoteAddr)
	return cgi.Serve(handler)
}

// NewHandler constructs an http.Handler that proxies CGI requests to targetURL.
func NewHandler(targetURL *url.URL, scriptName, pathInfo, origHost, remoteAddr string) http.Handler {
	httpClient := &http.Client{
		Timeout: 120 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		backendPath, needSlashRedirect := ResolveBackendPath(r.URL.Path, scriptName, pathInfo)
		if needSlashRedirect && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
			loc := scriptName + "/"
			if r.URL.RawQuery != "" {
				loc += "?" + r.URL.RawQuery
			}
			http.Redirect(w, r, loc, http.StatusFound)
			return
		}

		outURL := *targetURL
		outURL.Path = backendPath
		outURL.RawQuery = r.URL.RawQuery

		outReq, err := http.NewRequestWithContext(r.Context(), r.Method, outURL.String(), r.Body)
		if err != nil {
			http.Error(w, "proxy request build failed: "+err.Error(), http.StatusBadGateway)
			return
		}
		if r.ContentLength >= 0 {
			outReq.ContentLength = r.ContentLength
		}

		copyHeaders(outReq.Header, r.Header)

		// Preserve original DSM Host so same-host Origin/Referer CSRF verification matches.
		host := origHost
		if host == "" {
			host = r.Host
		}
		if host != "" {
			outReq.Host = host
			outReq.Header.Set("X-Forwarded-Host", host)
		}

		clientIP := extractIP(remoteAddr)
		if clientIP == "" {
			clientIP = extractIP(r.RemoteAddr)
		}
		if clientIP != "" {
			outReq.Header.Set("X-Real-IP", clientIP)
		}

		resp, err := httpClient.Do(outReq)
		if err != nil {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`<!DOCTYPE html><html lang="zh-CN"><head><meta charset="utf-8"><title>SynoRootAuth</title></head><body style="font-family:sans-serif;padding:32px;background:#f3f5f9;color:#0f172a"><h2>SynoRootAuth 后台服务未启动</h2><p>无法连接到本地服务 (` + targetURL.Host + `)：` + err.Error() + `</p><p>请在套件中心确认 SynoRootAuth 已启动，然后刷新窗口。</p></body></html>`))
			return
		}
		defer resp.Body.Close()

		copyHeaders(w.Header(), resp.Header)
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	})
}

// ResolveBackendPath maps a DSM CGI URL path (e.g. /webman/3rdparty/SynoRootAuth/index.cgi/api/status)
// into the backend path (/api/status).
func ResolveBackendPath(reqPath, scriptName, pathInfo string) (string, bool) {
	if pathInfo != "" {
		if !strings.HasPrefix(pathInfo, "/") {
			return "/" + pathInfo, false
		}
		return pathInfo, false
	}
	if scriptName != "" && strings.HasPrefix(reqPath, scriptName) {
		rest := strings.TrimPrefix(reqPath, scriptName)
		if rest == "" {
			return "/", true
		}
		if !strings.HasPrefix(rest, "/") {
			return "/" + rest, false
		}
		return rest, false
	}
	if idx := strings.Index(reqPath, ".cgi"); idx >= 0 {
		rest := reqPath[idx+4:]
		if rest == "" {
			return "/", true
		}
		return rest, false
	}
	if reqPath == "" {
		return "/", false
	}
	return reqPath, false
}

var hopByHopHeaders = map[string]bool{
	"Connection":          true,
	"Keep-Alive":          true,
	"Proxy-Authenticate":  true,
	"Proxy-Authorization": true,
	"Te":                  true,
	"Trailers":            true,
	"Transfer-Encoding":   true,
	"Upgrade":             true,
}

func copyHeaders(dst, src http.Header) {
	for k, vals := range src {
		if hopByHopHeaders[http.CanonicalHeaderKey(k)] {
			continue
		}
		for _, v := range vals {
			dst.Add(k, v)
		}
	}
}

func extractIP(addr string) string {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return ""
	}
	if host, _, err := net.SplitHostPort(addr); err == nil {
		return host
	}
	return addr
}
