package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"syno-dbx/internal/config"
)

func TestSessionIssueVerifyAndLANCheck(t *testing.T) {
	mgr, err := NewManager(t.TempDir())
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "http://192.168.1.10:9885/", nil)
	req.RemoteAddr = "192.168.1.50:54321"
	if err := mgr.IssueSession(rec, req, "admin", 24); err != nil {
		t.Fatalf("IssueSession failed: %v", err)
	}

	res := rec.Result()
	req2 := httptest.NewRequest(http.MethodGet, "http://192.168.1.10:9885/api/overview", nil)
	for _, c := range res.Cookies() {
		req2.AddCookie(c)
	}
	sess, ok := mgr.VerifySession(req2)
	if !ok || sess.User != "admin" {
		t.Fatalf("expected valid session for admin, got ok=%v sess=%+v", ok, sess)
	}

	if !IsLANRequest(req) {
		t.Fatal("expected direct private IP request to be LAN")
	}

	extReq := httptest.NewRequest(http.MethodGet, "https://nas.example.com/", nil)
	extReq.RemoteAddr = "127.0.0.1:4444"
	extReq.Header.Set("X-Forwarded-For", "1.2.3.4")
	if IsLANRequest(extReq) {
		t.Fatal("expected proxied request not to be LAN")
	}
}

func TestAuthenticateDSM(t *testing.T) {
	dsm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		switch r.Form.Get("method") {
		case "login":
			if r.Form.Get("account") == "admin" && r.Form.Get("passwd") == "pass123" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"success": true,
					"data":    map[string]any{"sid": "mock-sid"},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": false,
				"error":   map[string]any{"code": 400},
			})
		case "logout":
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true})
		}
	}))
	defer dsm.Close()

	mgr, err := NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.AuthSettings{Enabled: true, DSMURL: dsm.URL}

	okRes, err := mgr.AuthenticateDSM(context.Background(), cfg, "admin", "pass123", "")
	if err != nil || !okRes.Success {
		t.Fatalf("expected DSM login success, got %+v err=%v", okRes, err)
	}
	badRes, err := mgr.AuthenticateDSM(context.Background(), cfg, "admin", "wrong", "")
	if err != nil || badRes.Success {
		t.Fatalf("expected DSM login failure, got %+v err=%v", badRes, err)
	}
}
