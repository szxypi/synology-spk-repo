package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"syno-pve-backup/internal/auth"
	"syno-pve-backup/internal/backup"
	"syno-pve-backup/internal/config"
	"syno-pve-backup/internal/pve"
)

func TestServerPingAuthAndCSRF(t *testing.T) {
	dir := t.TempDir()
	store, err := config.OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	authMgr, err := auth.NewManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	km, err := pve.NewKeyManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	pc := pve.NewClient(km)
	eng := backup.NewEngine(store, pc)
	srv, err := New("1.0.0-test", store, authMgr, pc, eng)
	if err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()

	// Ping OK
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/ping", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("ping code=%d", rr.Code)
	}

	// CSRF blocked on cross-origin POST
	req := httptest.NewRequest(http.MethodPost, "http://192.168.50.220:9886/api/nodes", bytes.NewBufferString(`{"name":"p","host":"1.2.3.4"}`))
	req.Header.Set("Origin", "https://evil.example")
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("expected 403 CSRF, got %d", rr.Code)
	}

	// Create node via same-origin POST
	req = httptest.NewRequest(http.MethodPost, "http://192.168.50.220:9886/api/nodes", bytes.NewBufferString(`{"name":"pve","host":"192.168.50.254","api_token_secret":"sec"}`))
	req.Header.Set("Origin", "http://192.168.50.220:9886")
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("create node code=%d body=%s", rr.Code, rr.Body.String())
	}
	var resp struct {
		Node config.Node `json:"node"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Node.APITokenSecret != "" || !resp.Node.HasAPITokenSecret {
		t.Fatalf("secret leaked: %+v", resp.Node)
	}

	// Root UI serves HTML
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/", nil))
	if rr.Code != http.StatusOK || !bytes.Contains(rr.Body.Bytes(), []byte("SynoPVEBackup")) {
		t.Fatalf("index html failed: code=%d", rr.Code)
	}
}
