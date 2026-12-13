package server

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"syno-dbx/internal/config"
	"syno-dbx/internal/supervisor"
)

func buildTestTarGz(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		hdr := &tar.Header{
			Name:     name,
			Mode:     0o600,
			Size:     int64(len(body)),
			Typeflag: tar.TypeReg,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	_ = tw.Close()
	_ = gz.Close()
	return buf.Bytes()
}

func TestHealthOverviewCSRFAndBackupRestore(t *testing.T) {
	dir := t.TempDir()
	store, err := config.NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	sup := supervisor.New(store, filepath.Join(dir, "missing-dbx"))
	srv, err := New(store, sup)
	if err != nil {
		t.Fatal(err)
	}

	// 1. /api/health must always respond 200.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "http://192.168.1.10:9885/api/health", nil)
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /api/health, got %d", rec.Code)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("missing security header X-Content-Type-Options")
	}

	// 2. CSRF guard rejects mismatched Origin on mutating requests.
	csrfRec := httptest.NewRecorder()
	csrfReq := httptest.NewRequest(http.MethodPost, "http://192.168.1.10:9885/api/mcp/rotate-token", bytes.NewBufferString(`{}`))
	csrfReq.RemoteAddr = "192.168.1.20:54321"
	csrfReq.Header.Set("Origin", "https://evil.example.com")
	srv.ServeHTTP(csrfRec, csrfReq)
	if csrfRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on cross-origin POST, got %d", csrfRec.Code)
	}

	// 3. External proxied request to /api/overview must require DSM auth.
	extRec := httptest.NewRecorder()
	extReq := httptest.NewRequest(http.MethodGet, "https://nas.example.com/api/overview", nil)
	extReq.RemoteAddr = "127.0.0.1:4567"
	extReq.Header.Set("X-Forwarded-For", "8.8.8.8")
	srv.ServeHTTP(extRec, extReq)
	if extRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on external /api/overview, got %d", extRec.Code)
	}

	// 4. Direct LAN request succeeds and lists backups.
	lanRec := httptest.NewRecorder()
	lanReq := httptest.NewRequest(http.MethodGet, "http://192.168.1.10:9885/api/overview", nil)
	lanReq.RemoteAddr = "192.168.1.20:54321"
	srv.ServeHTTP(lanRec, lanReq)
	if lanRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on LAN /api/overview, got %d body=%s", lanRec.Code, lanRec.Body.String())
	}

	// 5. Export consistent snapshot.
	_ = os.WriteFile(filepath.Join(store.DBXDataDir(), "dbx.db"), []byte("sqlite-mock-v1"), 0o600)
	bakRec := httptest.NewRecorder()
	bakReq := httptest.NewRequest(http.MethodGet, "http://192.168.1.10:9885/api/backup/export?quiesce=1", nil)
	bakReq.RemoteAddr = "192.168.1.20:54321"
	srv.ServeHTTP(bakRec, bakReq)
	if bakRec.Code != http.StatusOK || bakRec.Header().Get("Content-Type") != "application/gzip" {
		t.Fatalf("expected gzip backup export, got code=%d type=%s", bakRec.Code, bakRec.Header().Get("Content-Type"))
	}

	// 6. ZipSlip path traversal restore must be rejected.
	badTar := buildTestTarGz(t, map[string]string{"../escape.txt": "pwn", "dbx.db": "x"})
	badRestRec := httptest.NewRecorder()
	badRestReq := httptest.NewRequest(http.MethodPost, "http://192.168.1.10:9885/api/backup/restore", bytes.NewReader(badTar))
	badRestReq.RemoteAddr = "192.168.1.20:54321"
	srv.ServeHTTP(badRestRec, badRestReq)
	if badRestRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on ZipSlip restore, got %d body=%s", badRestRec.Code, badRestRec.Body.String())
	}

	// 7. Valid restore replaces dbx.db atomically.
	goodTar := buildTestTarGz(t, map[string]string{"dbx.db": "sqlite-restored-v2", "secret.key": "k123"})
	goodRestRec := httptest.NewRecorder()
	goodRestReq := httptest.NewRequest(http.MethodPost, "http://192.168.1.10:9885/api/backup/restore", bytes.NewReader(goodTar))
	goodRestReq.RemoteAddr = "192.168.1.20:54321"
	srv.ServeHTTP(goodRestRec, goodRestReq)
	if goodRestRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on valid restore, got %d body=%s", goodRestRec.Code, goodRestRec.Body.String())
	}
	gotDB, err := os.ReadFile(filepath.Join(store.DBXDataDir(), "dbx.db"))
	if err != nil || string(gotDB) != "sqlite-restored-v2" {
		t.Fatalf("unexpected restored dbx.db: %q err=%v", string(gotDB), err)
	}
}

func TestSinglePortSubpathProxy(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{
			"path":  r.URL.Path,
			"proto": r.Header.Get("X-Forwarded-Proto"),
		})
	}))
	defer backend.Close()
	u, _ := url.Parse(backend.URL)
	port, _ := strconv.Atoi(u.Port())

	dir := t.TempDir()
	store, err := config.NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.DefaultSettings()
	cfg.DBX.Port = port
	cfg.DBX.BindAddr = "127.0.0.1"
	cfg.DBX.PublicBasePath = "/dbx"
	if err := store.UpdateRaw(cfg); err != nil {
		t.Fatal(err)
	}

	sup := supervisor.New(store, filepath.Join(dir, "missing-dbx"))
	srv, err := New(store, sup)
	if err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "https://nas.example.com/dbx/api/ping", nil)
	req.Header.Set("X-Forwarded-Proto", "https")
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"/dbx/api/ping"`) {
		t.Fatalf("expected proxied /dbx/api/ping response, got code=%d body=%s", rec.Code, rec.Body.String())
	}
}
