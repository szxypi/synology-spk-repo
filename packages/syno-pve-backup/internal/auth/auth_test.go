package auth

import (
	"net/http/httptest"
	"testing"

	"syno-pve-backup/internal/config"
)

func TestSessionAndLANCheck(t *testing.T) {
	mgr, err := NewManager(t.TempDir())
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	req := httptest.NewRequest("GET", "http://192.168.50.220:9886/", nil)
	req.RemoteAddr = "192.168.50.141:54321"
	if !IsLANRequest(req) {
		t.Fatal("expected LAN request")
	}
	if mgr.RequiresAuth(req, config.AuthSettings{Enabled: true, ExternalOnly: true}) {
		t.Fatal("expected LAN bypass when ExternalOnly=true")
	}
	req.Header.Set("X-Forwarded-For", "1.2.3.4")
	if IsLANRequest(req) {
		t.Fatal("expected proxied request NOT treated as LAN")
	}

	rr := httptest.NewRecorder()
	if err := mgr.IssueSession(rr, req, "singlife", 1); err != nil {
		t.Fatalf("IssueSession: %v", err)
	}
	r2 := httptest.NewRequest("GET", "http://192.168.50.220:9886/", nil)
	for _, c := range rr.Result().Cookies() {
		r2.AddCookie(c)
	}
	sess, ok := mgr.VerifySession(r2)
	if !ok || sess.User != "singlife" {
		t.Fatalf("unexpected session: %+v ok=%v", sess, ok)
	}
}
