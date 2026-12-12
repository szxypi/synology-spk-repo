package cgiproxy

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestResolveBackendPath(t *testing.T) {
	cases := []struct {
		reqPath    string
		scriptName string
		pathInfo   string
		wantPath   string
		wantRedir  bool
	}{
		{"/webman/3rdparty/SynoRootAuth/index.cgi", "/webman/3rdparty/SynoRootAuth/index.cgi", "", "/", true},
		{"/webman/3rdparty/SynoRootAuth/index.cgi/", "/webman/3rdparty/SynoRootAuth/index.cgi", "/", "/", false},
		{"/webman/3rdparty/SynoRootAuth/index.cgi/api/status", "/webman/3rdparty/SynoRootAuth/index.cgi", "/api/status", "/api/status", false},
		{"/webman/3rdparty/SynoRootAuth/index.cgi/style.css", "/webman/3rdparty/SynoRootAuth/index.cgi", "", "/style.css", false},
	}
	for _, tc := range cases {
		p, r := ResolveBackendPath(tc.reqPath, tc.scriptName, tc.pathInfo)
		if p != tc.wantPath || r != tc.wantRedir {
			t.Fatalf("ResolveBackendPath(%q,%q,%q) = (%q,%v), want (%q,%v)",
				tc.reqPath, tc.scriptName, tc.pathInfo, p, r, tc.wantPath, tc.wantRedir)
		}
	}
}

func TestCGIProxyForwardsCookiesHostAndRealIP(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, _ := r.Cookie("id")
		cookieVal := ""
		if c != nil {
			cookieVal = c.Value
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{
			"path":      r.URL.Path,
			"query":     r.URL.RawQuery,
			"host":      r.Host,
			"id_cookie": cookieVal,
			"real_ip":   r.Header.Get("X-Real-IP"),
			"csrf":      r.Header.Get("X-SynoRoot-CSRF"),
		})
	}))
	defer backend.Close()

	u, _ := url.Parse(backend.URL)
	h := NewHandler(u, "/webman/3rdparty/SynoRootAuth/index.cgi", "/api/status", "nas.local:5001", "192.168.50.99")

	req := httptest.NewRequest(http.MethodGet, "/webman/3rdparty/SynoRootAuth/index.cgi/api/status?foo=1", nil)
	req.AddCookie(&http.Cookie{Name: "id", Value: "dsm-session-xyz"})
	req.Header.Set("X-SynoRoot-CSRF", "tok-123")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var got map[string]string
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if got["path"] != "/api/status" || got["query"] != "foo=1" || got["host"] != "nas.local:5001" ||
		got["id_cookie"] != "dsm-session-xyz" || got["real_ip"] != "192.168.50.99" || got["csrf"] != "tok-123" {
		t.Fatalf("unexpected forwarded fields: %+v", got)
	}
}
