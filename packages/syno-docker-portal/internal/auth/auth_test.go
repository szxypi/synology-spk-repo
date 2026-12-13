package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"syno-docker-portal/internal/config"
)

func TestIsLANRequest(t *testing.T) {
	// 1. Direct LAN IP request
	r1 := httptest.NewRequest(http.MethodGet, "http://192.168.50.220:19880/", nil)
	r1.RemoteAddr = "192.168.50.240:54321"
	if !IsLANRequest(r1) {
		t.Fatal("expected direct LAN request to be LAN")
	}

	// 2. EasyTier / Tailscale CGNAT IP direct access
	r2 := httptest.NewRequest(http.MethodGet, "http://10.126.126.4:19880/", nil)
	r2.RemoteAddr = "10.126.126.5:54321"
	if !IsLANRequest(r2) {
		t.Fatal("expected EasyTier 10.x request to be LAN")
	}

	// 3. Reverse-proxied public domain (even from loopback) -> External!
	r3 := httptest.NewRequest(http.MethodGet, "https://portal.singlife.top:20443/", nil)
	r3.RemoteAddr = "127.0.0.1:44123"
	r3.Header.Set("X-Forwarded-For", "192.168.50.240")
	if IsLANRequest(r3) {
		t.Fatal("expected reverse-proxied public domain to be External")
	}

	// 4. Direct public IP -> External!
	r4 := httptest.NewRequest(http.MethodGet, "http://1.2.3.4:19880/", nil)
	r4.RemoteAddr = "8.8.8.8:12345"
	if IsLANRequest(r4) {
		t.Fatal("expected public IP request to be External")
	}
}

func TestSessionAndDSMAuth(t *testing.T) {
	mgr, err := NewManager(t.TempDir())
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	// Mock DSM entry.cgi
	dsm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		acc := r.FormValue("account")
		pwd := r.FormValue("passwd")
		otp := r.FormValue("otp_code")
		method := r.FormValue("method")
		if method == "logout" {
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true})
			return
		}
		if acc == "singlife" && pwd == "goodpass" {
			if otp == "" {
				_ = json.NewEncoder(w).Encode(map[string]any{"success": false, "error": map[string]int{"code": 403}})
				return
			}
			if otp == "123456" {
				_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": map[string]string{"sid": "mock-sid"}})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"success": false, "error": map[string]int{"code": 404}})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": false, "error": map[string]int{"code": 400}})
	}))
	defer dsm.Close()

	cfg := config.AuthSettings{
		Enabled:      true,
		ExternalOnly: true,
		Mode:         "dsm",
		DSMURL:       dsm.URL,
		SessionHours: 24,
	}

	// Wrong password
	res1, err := mgr.AuthenticateDSM(context.Background(), cfg, "singlife", "badpass", "")
	if err != nil || res1.Success || res1.RequireOTP {
		t.Fatalf("expected failure for wrong pass, got %+v %v", res1, err)
	}

	// 2FA required
	res2, err := mgr.AuthenticateDSM(context.Background(), cfg, "singlife", "goodpass", "")
	if err != nil || res2.Success || !res2.RequireOTP {
		t.Fatalf("expected RequireOTP, got %+v %v", res2, err)
	}

	// 2FA success
	res3, err := mgr.AuthenticateDSM(context.Background(), cfg, "singlife", "goodpass", "123456")
	if err != nil || !res3.Success {
		t.Fatalf("expected success with OTP, got %+v %v", res3, err)
	}

	// Issue & verify session cookie
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "https://portal.singlife.top:20443/api/auth/login", nil)
	if err := mgr.IssueSession(rec, req, "singlife", "dsm", 24); err != nil {
		t.Fatalf("IssueSession: %v", err)
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != SessionCookieName || !cookies[0].HttpOnly {
		t.Fatalf("unexpected cookies: %+v", cookies)
	}

	req2 := httptest.NewRequest(http.MethodGet, "https://portal.singlife.top:20443/api/portal", nil)
	req2.AddCookie(cookies[0])
	sess, ok := mgr.VerifySession(req2)
	if !ok || sess.User != "singlife" {
		t.Fatalf("VerifySession failed: %+v %v", sess, ok)
	}
}
