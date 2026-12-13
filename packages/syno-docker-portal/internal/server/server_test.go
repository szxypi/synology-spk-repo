package server

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"syno-docker-portal/internal/config"
	"syno-docker-portal/internal/docker"
)

func TestPortalAPI(t *testing.T) {
	// Mock Docker Engine on unix socket
	sockDir, err := os.MkdirTemp("/tmp", "sdp-*")
	if err != nil {
		t.Fatalf("mkdirtemp: %v", err)
	}
	defer os.RemoveAll(sockDir)
	sockPath := sockDir + "/d.sock"
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	defer ln.Close()

	dmux := http.NewServeMux()
	dmux.HandleFunc("/version", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"Version": "24.0.9"})
	})
	dmux.HandleFunc("/containers/json", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]docker.RawContainer{
			{
				ID:     "aaa111bbb222",
				Names:  []string{"/alist"},
				Image:  "xhofe/alist:latest",
				State:  "running",
				Status: "Up 2 hours",
				Ports:  []docker.RawPort{{IP: "0.0.0.0", PrivatePort: 5244, PublicPort: 5244, Type: "tcp"}},
			},
		})
	})
	dsrv := &http.Server{Handler: dmux}
	go dsrv.Serve(ln)
	defer dsrv.Close()

	store, err := config.NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defAuth := config.DefaultData().Settings.Auth
	_, err = store.UpdateSettings(config.Settings{
		PortalTitle:    "测试门户",
		DockerEndpoint: "unix://" + sockPath,
		Auth:           defAuth,
	})
	if err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}

	srv := New(store)

	// 1. GET /api/portal (LAN direct)
	req := httptest.NewRequest(http.MethodGet, "http://192.168.50.220:19880/api/portal", nil)
	req.RemoteAddr = "192.168.50.240:55555"
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp PortalResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !resp.Engine.Connected || len(resp.Apps) != 1 || resp.Apps[0].Name != "AList" || resp.Apps[0].Port != 5244 {
		t.Fatalf("unexpected portal response: %+v", resp)
	}

	// 2. PUT /api/overrides/alist
	ovBody, _ := json.Marshal(config.AppOverride{Name: "我的网盘", Pinned: true})
	req2 := httptest.NewRequest(http.MethodPut, "http://192.168.50.220:19880/api/overrides/alist", bytes.NewReader(ovBody))
	req2.RemoteAddr = "192.168.50.240:55555"
	rec2 := httptest.NewRecorder()
	srv.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("override failed: %d %s", rec2.Code, rec2.Body.String())
	}

	// 3. Verify override applied
	req3 := httptest.NewRequest(http.MethodGet, "http://192.168.50.220:19880/api/portal", nil)
	req3.RemoteAddr = "192.168.50.240:55555"
	rec3 := httptest.NewRecorder()
	srv.ServeHTTP(rec3, req3)
	var resp3 PortalResponse
	_ = json.Unmarshal(rec3.Body.Bytes(), &resp3)
	if resp3.Apps[0].Name != "我的网盘" || !resp3.Apps[0].Pinned {
		t.Fatalf("override not applied: %+v", resp3.Apps[0])
	}

	// 4. Verify index.html served & security headers present
	req4 := httptest.NewRequest(http.MethodGet, "/", nil)
	req4.RemoteAddr = "192.168.50.240:55555"
	req4.Host = "192.168.50.220:19880"
	rec4 := httptest.NewRecorder()
	srv.ServeHTTP(rec4, req4)
	if rec4.Code != http.StatusOK || !bytes.Contains(rec4.Body.Bytes(), []byte("Docker 应用门户")) {
		t.Fatalf("expected index.html, got %d", rec4.Code)
	}
	if rec4.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing security header X-Content-Type-Options")
	}

	// 5. External request must be blocked by auth middleware (401 for API, 302 /login for page)
	extAPI := httptest.NewRequest(http.MethodGet, "https://portal.singlife.top:20443/api/portal", nil)
	extAPI.RemoteAddr = "127.0.0.1:44444"
	extAPI.Header.Set("X-Forwarded-For", "1.2.3.4")
	recExtAPI := httptest.NewRecorder()
	srv.ServeHTTP(recExtAPI, extAPI)
	if recExtAPI.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for external unauthenticated API, got %d", recExtAPI.Code)
	}

	extPage := httptest.NewRequest(http.MethodGet, "https://portal.singlife.top:20443/", nil)
	extPage.RemoteAddr = "127.0.0.1:44444"
	extPage.Header.Set("X-Forwarded-For", "1.2.3.4")
	recExtPage := httptest.NewRecorder()
	srv.ServeHTTP(recExtPage, extPage)
	if recExtPage.Code != http.StatusFound || !bytes.Contains([]byte(recExtPage.Header().Get("Location")), []byte("/login")) {
		t.Fatalf("expected 302 to /login for external page, got %d loc=%q", recExtPage.Code, recExtPage.Header().Get("Location"))
	}

	// 6. Export & Import config (secrets stripped on export, preserved on import)
	_ = store.SetOverride("subs-check", config.AppOverride{APIKey: "top-secret-key", Pinned: true})
	expReq := httptest.NewRequest(http.MethodGet, "http://192.168.50.220:19880/api/config/export", nil)
	expReq.RemoteAddr = "192.168.50.240:55555"
	expRec := httptest.NewRecorder()
	srv.ServeHTTP(expRec, expReq)
	if expRec.Code != http.StatusOK {
		t.Fatalf("export failed: %d", expRec.Code)
	}
	if bytes.Contains(expRec.Body.Bytes(), []byte("top-secret-key")) {
		t.Fatalf("exported config must not leak APIKey")
	}

	impReq := httptest.NewRequest(http.MethodPost, "http://192.168.50.220:19880/api/config/import", bytes.NewReader(expRec.Body.Bytes()))
	impReq.RemoteAddr = "192.168.50.240:55555"
	impRec := httptest.NewRecorder()
	srv.ServeHTTP(impRec, impReq)
	if impRec.Code != http.StatusOK {
		t.Fatalf("import failed: %d %s", impRec.Code, impRec.Body.String())
	}
	if store.Snapshot().Overrides["subs-check"].APIKey != "top-secret-key" {
		t.Fatalf("expected existing APIKey to be preserved after secret-less import")
	}

	// 7. Order persistence & /api/probe
	ordReq := httptest.NewRequest(http.MethodPut, "http://192.168.50.220:19880/api/order", bytes.NewReader([]byte(`{"alist":1}`)))
	ordReq.RemoteAddr = "192.168.50.240:55555"
	ordRec := httptest.NewRecorder()
	srv.ServeHTTP(ordRec, ordReq)
	if ordRec.Code != http.StatusOK || store.Snapshot().Overrides["alist"].Order != 1 {
		t.Fatalf("order update failed: %d", ordRec.Code)
	}

	probeReq := httptest.NewRequest(http.MethodGet, "http://192.168.50.220:19880/api/probe", nil)
	probeReq.RemoteAddr = "192.168.50.240:55555"
	probeRec := httptest.NewRecorder()
	srv.ServeHTTP(probeRec, probeReq)
	if probeRec.Code != http.StatusOK {
		t.Fatalf("probe failed: %d", probeRec.Code)
	}
}

func TestRewriteProxiedHTML(t *testing.T) {
	in := `<!DOCTYPE html><html><head><link href="/static/css/app.css" rel="stylesheet"></head><body><a href="/admin/results">Results</a><script src="/static/app.js"></script></body></html>`
	out := rewriteProxiedHTML(in, "/app-proxy/subs-check", "secret-key-123")
	for _, want := range []string{
		`href="/app-proxy/subs-check/static/css/app.css"`,
		`src="/app-proxy/subs-check/static/app.js"`,
		`href="/app-proxy/subs-check/admin/results"`,
		`localStorage.setItem('apiKey', K)`,
		`"secret-key-123"`,
	} {
		if !bytes.Contains([]byte(out), []byte(want)) {
			t.Fatalf("expected %q in rewritten HTML, got:\n%s", want, out)
		}
	}
}
