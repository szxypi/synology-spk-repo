package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"time"

	"syno-docker-portal/internal/docker"
)

func (s *Server) handleAppProxy(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	rest := r.PathValue("rest")
	if key == "" {
		http.NotFound(w, r)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	snap := s.store.Snapshot()
	client := docker.NewClient(snap.Settings.DockerEndpoint)
	containers, err := client.ListContainers(ctx)
	if err != nil {
		http.Error(w, "无法连接 Docker: "+err.Error(), http.StatusBadGateway)
		return
	}

	var target *docker.DiscoveredApp
	for i := range containers {
		if containers[i].Key == key {
			target = &containers[i]
			break
		}
	}
	if target == nil {
		http.NotFound(w, r)
		return
	}

	ov := snap.Overrides[key]
	port := target.PrimaryPort
	if ov.Port > 0 {
		port = ov.Port
	}
	if port <= 0 {
		http.Error(w, "目标容器未配置端口", http.StatusBadRequest)
		return
	}

	apiKey := strings.TrimSpace(ov.APIKey)
	if apiKey == "" {
		apiKey = client.InspectContainerAPIKey(ctx, target.ContainerName)
	}

	proto := target.Protocol
	if ov.Protocol == "http" || ov.Protocol == "https" {
		proto = ov.Protocol
	}
	if proto != "https" {
		proto = "http"
	}

	upstreamURL, err := url.Parse(fmt.Sprintf("%s://127.0.0.1:%d", proto, port))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	prefix := "/app-proxy/" + url.PathEscape(key)
	targetPath := "/" + strings.TrimPrefix(rest, "/")

	rp := httputil.NewSingleHostReverseProxy(upstreamURL)
	origDirector := rp.Director
	rp.Director = func(req *http.Request) {
		origDirector(req)
		req.URL.Path = targetPath
		req.URL.RawPath = ""
		req.Host = upstreamURL.Host
		// Disable upstream compression so HTML rewriting works cleanly
		req.Header.Del("Accept-Encoding")
		if apiKey != "" && req.Header.Get("X-API-Key") == "" {
			req.Header.Set("X-API-Key", apiKey)
		}
	}

	rp.ModifyResponse = func(resp *http.Response) error {
		// Rewrite relative redirects to stay under prefix
		if loc := resp.Header.Get("Location"); loc != "" && strings.HasPrefix(loc, "/") && !strings.HasPrefix(loc, prefix) {
			resp.Header.Set("Location", prefix+loc)
		}

		ct := strings.ToLower(resp.Header.Get("Content-Type"))
		if !strings.Contains(ct, "text/html") {
			return nil
		}

		body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()
		if err != nil {
			return err
		}

		html := rewriteProxiedHTML(string(body), prefix, apiKey)
		out := []byte(html)
		resp.Body = io.NopCloser(bytes.NewReader(out))
		resp.ContentLength = int64(len(out))
		resp.Header.Set("Content-Length", strconv.Itoa(len(out)))
		resp.Header.Del("Content-Encoding")
		return nil
	}

	rp.ErrorHandler = func(rw http.ResponseWriter, req *http.Request, err error) {
		http.Error(rw, "代理请求失败: "+err.Error(), http.StatusBadGateway)
	}

	rp.ServeHTTP(w, r)
}

func rewriteProxiedHTML(html, prefix, apiKey string) string {
	// Rewrite root-relative static & navigation paths so assets and subpages stay under proxy prefix
	replacements := [][2]string{
		{`href="/static/`, `href="` + prefix + `/static/`},
		{`src="/static/`, `src="` + prefix + `/static/`},
		{`'/static/`, `'` + prefix + `/static/`},
		{`"/static/`, `"` + prefix + `/static/`},
		{`href="/admin`, `href="` + prefix + `/admin`},
		{`href="/sub`, `href="` + prefix + `/sub`},
	}
	for _, pair := range replacements {
		html = strings.ReplaceAll(html, pair[0], pair[1])
	}

	prefixJSON, _ := json.Marshal(prefix)
	keyJSON, _ := json.Marshal(apiKey)

	inject := fmt.Sprintf(`<script>
(function(){
  var P = %s;
  var K = %s;
  if (K) {
    try { localStorage.setItem('apiKey', K); } catch (e) {}
  }
  var origFetch = window.fetch;
  if (typeof origFetch === 'function') {
    window.fetch = function(input, init) {
      if (typeof input === 'string' && input.charAt(0) === '/' && input.indexOf(P + '/') !== 0) {
        input = P + input;
      } else if (input && typeof input === 'object' && typeof input.url === 'string') {
        try {
          var u = new URL(input.url, window.location.origin);
          if (u.origin === window.location.origin && u.pathname.charAt(0) === '/' && u.pathname.indexOf(P + '/') !== 0) {
            input = new Request(P + u.pathname + u.search, input);
          }
        } catch (e) {}
      }
      return origFetch.call(this, input, init);
    };
  }
})();
</script>`, string(prefixJSON), string(keyJSON))

	if idx := strings.Index(strings.ToLower(html), "<head>"); idx >= 0 {
		pos := idx + len("<head>")
		return html[:pos] + "\n" + inject + html[pos:]
	}
	return inject + html
}
