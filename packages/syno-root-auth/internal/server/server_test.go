package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"syno-root-auth/internal/dsm"
)

func TestServerAuthSetupLoginAndCSRF(t *testing.T) {
	dataDir := t.TempDir()
	srv, err := New(Config{
		DataDir:   dataDir,
		AdminSock: filepath.Join(dataDir, "nonexistent.sock"),
		DSM:       &dsm.Manager{DryRun: true},
	})
	if err != nil {
		t.Fatalf("server.New failed: %v", err)
	}
	h := srv.Handler()

	// 1. Unauthenticated /api/status -> 401
	req := httptest.NewRequest(http.MethodGet, "/api/status", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rec.Code)
	}

	// 2. Read generated setup.token and complete first-time password setup
	tokBytes, err := os.ReadFile(filepath.Join(dataDir, "setup.token"))
	if err != nil {
		t.Fatalf("expected setup.token to be created: %v", err)
	}
	setupBody, _ := json.Marshal(map[string]string{
		"setup_token": strings.TrimSpace(string(tokBytes)),
		"password":    "MySuperSecret2026!",
	})
	req = httptest.NewRequest(http.MethodPost, "/api/auth/setup", bytes.NewReader(setupBody))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected setup 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var setupResp struct {
		Authenticated bool   `json:"authenticated"`
		CSRFToken     string `json:"csrf_token"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &setupResp)
	cookies := rec.Result().Cookies()
	if !setupResp.Authenticated || setupResp.CSRFToken == "" || len(cookies) == 0 {
		t.Fatalf("invalid setup response: %+v cookies=%d", setupResp, len(cookies))
	}

	// 3. Authenticated GET /api/status works even in degraded/unbootstrapped mode
	req = httptest.NewRequest(http.MethodGet, "/api/status", nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for /api/status, got %d", rec.Code)
	}

	// 4. Mutating POST without CSRF header -> 403
	req = httptest.NewRequest(http.MethodPost, "/api/auth/dsm-toggle", strings.NewReader(`{"allow_dsm_auth":false}`))
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without CSRF token, got %d", rec.Code)
	}

	// 5. Mutating POST with valid CSRF header -> 200
	req = httptest.NewRequest(http.MethodPost, "/api/auth/dsm-toggle", strings.NewReader(`{"allow_dsm_auth":false}`))
	for _, c := range cookies {
		req.AddCookie(c)
	}
	req.Header.Set(csrfHeaderName, setupResp.CSRFToken)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 with valid CSRF token, got %d: %s", rec.Code, rec.Body.String())
	}
}
