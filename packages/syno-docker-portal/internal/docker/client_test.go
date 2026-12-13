package docker

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"testing"
)

func TestDockerDiscoveryOverUnixSocket(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "sdp-*")
	if err != nil {
		t.Fatalf("mkdirtemp: %v", err)
	}
	defer os.RemoveAll(dir)
	sockPath := dir + "/d.sock"
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	defer ln.Close()

	mux := http.NewServeMux()
	mux.HandleFunc("/version", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"Version": "24.0.9"})
	})
	mux.HandleFunc("/containers/json", func(w http.ResponseWriter, r *http.Request) {
		containers := []RawContainer{
			{
				ID:     "abcdef1234567890",
				Names:  []string{"/my-jellyfin"},
				Image:  "jellyfin/jellyfin:latest",
				State:  "running",
				Status: "Up 3 days",
				Ports: []RawPort{
					{IP: "::", PrivatePort: 8096, PublicPort: 8096, Type: "tcp"},
					{IP: "0.0.0.0", PrivatePort: 8096, PublicPort: 8096, Type: "tcp"},
					{IP: "0.0.0.0", PrivatePort: 7359, PublicPort: 7359, Type: "udp"},
				},
			},
			{
				ID:     "1122334455667788",
				Names:  []string{"/homeassistant"},
				Image:  "ghcr.io/home-assistant/home-assistant:stable",
				State:  "running",
				Status: "Up 1 day",
				HostConfig: RawHostConfig{
					NetworkMode: "host",
				},
			},
			{
				ID:     "9988776655443322",
				Names:  []string{"/pg-db"},
				Image:  "postgres:16-alpine",
				State:  "running",
				Status: "Up 5 days",
				Ports: []RawPort{
					{IP: "0.0.0.0", PrivatePort: 5432, PublicPort: 5432, Type: "tcp"},
				},
			},
			{
				ID:     "5544332211009988",
				Names:  []string{"/custom-labeled"},
				Image:  "nginx:alpine",
				State:  "exited",
				Status: "Exited (0) 2 hours ago",
				Labels: map[string]string{
					"syno.portal.name":     "个人博客",
					"syno.portal.url":      "https://blog.example.com",
					"syno.portal.category": "效率与笔记",
				},
			},
			{
				ID:     "7766554433221100",
				Names:  []string{"/subs-check"},
				Image:  "ghcr.io/beck-8/subs-check:latest",
				State:  "running",
				Status: "Up 1 day",
				Ports:  []RawPort{{IP: "0.0.0.0", PrivatePort: 8199, PublicPort: 8199, Type: "tcp"}},
			},
			{
				ID:     "8877665544332211",
				Names:  []string{"/sub-store-proxy"},
				Image:  "nginx:alpine",
				State:  "running",
				Status: "Up 1 day",
				Ports:  []RawPort{{IP: "0.0.0.0", PrivatePort: 80, PublicPort: 8891, Type: "tcp"}},
			},
			{
				ID:     "9988776655443311",
				Names:  []string{"/mtphotos_edge"},
				Image:  "ghcr.io/macbre/nginx-http3:latest",
				State:  "running",
				Status: "Up 1 day",
				HostConfig: RawHostConfig{
					NetworkMode: "host",
				},
			},
			{
				ID:     "1010101010101010",
				Names:  []string{"/vaultwarden-dev"},
				Image:  "vaultwarden/server:latest",
				State:  "running",
				Status: "Up 1 day",
				Ports:  []RawPort{{IP: "0.0.0.0", PrivatePort: 80, PublicPort: 30127, Type: "tcp"}},
			},
		}
		_ = json.NewEncoder(w).Encode(containers)
	})

	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	defer srv.Close()

	client := NewClient("unix://" + sockPath)
	st := client.CheckStatus(context.Background())
	if !st.Connected || st.DockerVersion != "24.0.9" {
		t.Fatalf("unexpected status: %+v", st)
	}

	apps, err := client.ListContainers(context.Background())
	if err != nil {
		t.Fatalf("ListContainers failed: %v", err)
	}
	if len(apps) != 8 {
		t.Fatalf("expected 8 containers, got %d", len(apps))
	}

	byKey := map[string]DiscoveredApp{}
	for _, a := range apps {
		byKey[a.Key] = a
	}

	jf := byKey["my-jellyfin"]
	if jf.Name != "Jellyfin" || jf.PrimaryPort != 8096 || jf.Category != "影音娱乐" || len(jf.Ports) != 2 {
		t.Fatalf("unexpected jellyfin discovery: %+v", jf)
	}

	ha := byKey["homeassistant"]
	if ha.PrimaryPort != 8123 || !ha.IsWebApp {
		t.Fatalf("expected host-mode Home Assistant default port 8123, got %+v", ha)
	}

	pg := byKey["pg-db"]
	if !pg.IsInfra || pg.IsWebApp {
		t.Fatalf("expected postgres to be marked infra non-web, got %+v", pg)
	}

	blog := byKey["custom-labeled"]
	if blog.Name != "个人博客" || blog.DefaultURL != "https://blog.example.com" || !blog.IsWebApp {
		t.Fatalf("unexpected label discovery: %+v", blog)
	}

	sc := byKey["subs-check"]
	if sc.Path != "/admin" || sc.PrimaryPort != 8199 {
		t.Fatalf("expected subs-check default path /admin, got %+v", sc)
	}

	ssp := byKey["sub-store-proxy"]
	if ssp.Name != "Sub-Store" || ssp.Icon != "sub-store" || ssp.PrimaryPort != 8891 {
		t.Fatalf("expected sub-store-proxy to match Sub-Store, got %+v", ssp)
	}

	mte := byKey["mtphotos_edge"]
	if !mte.IsInfra || mte.IsWebApp {
		t.Fatalf("expected mtphotos_edge to be marked infra sidecar (no duplicate), got %+v", mte)
	}

	vwd := byKey["vaultwarden-dev"]
	if vwd.Name != "Vaultwarden (Dev)" {
		t.Fatalf("expected Vaultwarden (Dev), got %+v", vwd)
	}
}
