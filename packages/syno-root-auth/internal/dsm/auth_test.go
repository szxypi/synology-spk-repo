package dsm

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"path/filepath"
	"testing"
)

func TestVerifyDSMAuthCookieViaSynocgid(t *testing.T) {
	sockPath := filepath.Join(t.TempDir(), "synocgid.session.check.socket")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("listen mock synocgid: %v", err)
	}
	defer ln.Close()

	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				raw, _ := io.ReadAll(conn)
				var req map[string]any
				_ = json.Unmarshal(raw, &req)
				sid, _ := req["szCgiId"].(string)
				switch sid {
				case "admin-sid":
					_, _ = conn.Write([]byte(`{"auth":2,"szName":"admin"}`))
				case "user-sid":
					_, _ = conn.Write([]byte(`{"auth":1,"szName":"guestuser"}`))
				default:
					_, _ = conn.Write([]byte(`{"auth":-5,"szName":""}`))
				}
			}(c)
		}
	}()

	mgr := &Manager{SynocgidSock: sockPath}
	ctx := context.Background()

	res1 := mgr.VerifyDSMAuthCookie(ctx, "admin-sid", "192.168.50.10")
	if !res1.Authenticated || !res1.IsAdmin || res1.Username != "admin" {
		t.Fatalf("expected admin auth success, got %+v", res1)
	}

	res2 := mgr.VerifyDSMAuthCookie(ctx, "user-sid", "192.168.50.10")
	if res2.Authenticated || res2.IsAdmin {
		t.Fatalf("expected non-admin rejected, got %+v", res2)
	}

	res3 := mgr.VerifyDSMAuthCookie(ctx, "bad-sid", "192.168.50.10")
	if res3.Authenticated {
		t.Fatalf("expected invalid sid rejected, got %+v", res3)
	}
}
