package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"syno-easytier/internal/config"
	"syno-easytier/internal/easytier"
	"syno-easytier/internal/monitor"
	"syno-easytier/internal/supervisor"
)

func TestServerHealthAndInstancesAPI(t *testing.T) {
	store, err := config.NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	client := easytier.NewClient("/bin/true", "/bin/true")
	sup := supervisor.New(store, client)
	mon := monitor.New(store, sup, client)
	srv := New(store, sup, mon, client)
	h := srv.Handler()

	// 1. Health check
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/health", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/health status=%d", rec.Code)
	}

	// 2. Embedded UI root
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte("SynoEasyTier")) {
		t.Fatalf("GET / failed: code=%d", rec.Code)
	}

	// 3. Create instance (empty config generates default template)
	body := `{"id":"test-et","name":"Test ET","auto_start":true}`
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/instances", bytes.NewBufferString(body)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/instances code=%d body=%s", rec.Code, rec.Body.String())
	}

	// 4. List instances
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/instances", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/instances code=%d", rec.Code)
	}
	var listResp struct {
		Instances []InstanceListItem `json:"instances"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil || len(listResp.Instances) != 1 {
		t.Fatalf("unexpected list response: %s", rec.Body.String())
	}

	// 5. Get config
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/instances/test-et/config", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET config code=%d", rec.Code)
	}

	// 6. Update settings
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/api/settings", bytes.NewBufferString(`{"poll_interval_sec":10,"history_size":240}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/settings code=%d", rec.Code)
	}

	// 7. Delete instance
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/api/instances/test-et", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE instance code=%d", rec.Code)
	}
}
