package synology

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadReverseProxies(t *testing.T) {
	sample := `{
  "rule-1": {
    "description": "vaultwarden",
    "backend": { "fqdn": "127.0.0.1", "port": 30124, "protocol": 0 },
    "frontend": { "fqdn": "www.singlife.top", "port": 30126, "protocol": 1 }
  },
  "rule-2": {
    "description": "mtphotos",
    "backend": { "fqdn": "127.0.0.1", "port": 8063, "protocol": 0 },
    "frontend": { "fqdn": "mt.singlife.top", "port": 20443, "protocol": 1 }
  },
  "rule-3": {
    "description": "karakeep",
    "backend": { "fqdn": "127.0.0.1", "port": 3030, "protocol": 0 },
    "frontend": { "fqdn": "keep.singlife.top", "port": 20443, "protocol": 1 }
  },
  "rule-remote": {
    "description": "clouddrive2",
    "backend": { "fqdn": "192.168.50.230", "port": 19798, "protocol": 0 },
    "frontend": { "fqdn": "video.singlife.top", "port": 20443, "protocol": 1 }
  },
  "version": 2
}`
	fp := filepath.Join(t.TempDir(), "ReverseProxy.json")
	if err := os.WriteFile(fp, []byte(sample), 0o644); err != nil {
		t.Fatal(err)
	}

	idx := LoadReverseProxies(fp)
	r1, ok := idx.Match(30124, "vaultwarden", "Vaultwarden")
	if !ok || r1.FrontendURL != "https://www.singlife.top:30126" {
		t.Fatalf("unexpected vaultwarden match: %+v (%v)", r1, ok)
	}

	r2, ok := idx.Match(8063, "mtphotos", "MT Photos")
	if !ok || r2.FrontendURL != "https://mt.singlife.top:20443" {
		t.Fatalf("unexpected mtphotos match: %+v (%v)", r2, ok)
	}

	r3, ok := idx.Match(3030, "karakeep-web", "Karakeep")
	if !ok || r3.FrontendURL != "https://keep.singlife.top:20443" {
		t.Fatalf("unexpected karakeep match: %+v (%v)", r3, ok)
	}

	// Remote backend should not match local Docker ports
	if _, ok := idx.Match(19798, "clouddrive2", "CloudDrive2"); ok {
		t.Fatalf("expected remote backend rule to be ignored")
	}
}
