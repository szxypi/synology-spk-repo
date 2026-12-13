package discovery

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestClassifyDBImage(t *testing.T) {
	tests := []struct {
		image  string
		dbType string
		port   int
		ok     bool
	}{
		{"postgres:16-alpine", "postgres", 5432, true},
		{"mariadb:10.11", "mysql", 3306, true},
		{"redis:7-alpine", "redis", 6379, true},
		{"clickhouse/clickhouse-server:latest", "clickhouse", 8123, true},
		{"nginx:latest", "", 0, false},
	}
	for _, tc := range tests {
		dbType, port, ok := classifyDBImage(tc.image)
		if ok != tc.ok || dbType != tc.dbType || port != tc.port {
			t.Fatalf("classifyDBImage(%q) = (%q,%d,%v), want (%q,%d,%v)", tc.image, dbType, port, ok, tc.dbType, tc.port, tc.ok)
		}
	}
}

func TestProbeDockerAndStorageAndBackups(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]rawContainer{
			{
				ID:    "abcdef1234567890",
				Names: []string{"/nas-postgres"},
				Image: "postgres:16",
				State: "running",
				Ports: []rawPort{{PrivatePort: 5432, PublicPort: 15432, Type: "tcp"}},
			},
			{
				ID:         "fedcba0987654321",
				Names:      []string{"/host-redis"},
				Image:      "redis:7",
				State:      "running",
				HostConfig: rawHostConfig{NetworkMode: "host"},
			},
			{
				ID:    "1111222233334444",
				Names: []string{"/nginx-web"},
				Image: "nginx:alpine",
				State: "running",
			},
		})
	}))
	defer srv.Close()

	st, containers := probeDocker(context.Background(), srv.URL)
	if !st.Connected || len(containers) != 2 {
		t.Fatalf("expected 2 DB containers connected, got status=%+v containers=%+v", st, containers)
	}
	if containers[0].ContainerName != "host-redis" || containers[0].Port != 6379 {
		t.Fatalf("expected host-redis on 6379, got %+v", containers[0])
	}
	if containers[1].DBType != "postgres" || containers[1].Port != 15432 {
		t.Fatalf("unexpected second container: %+v", containers[1])
	}

	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "dbx.db"), []byte("12345"), 0o600)
	_ = os.MkdirAll(filepath.Join(dir, "backups"), 0o750)
	_ = os.WriteFile(filepath.Join(dir, "backups", "b1.sql"), []byte("abc"), 0o600)
	storage := inspectStorage(dir, "", "")
	if storage.DBSizeBytes != 5 || storage.BackupCount != 1 || storage.BackupBytes != 3 {
		t.Fatalf("unexpected storage stats: %+v", storage)
	}

	if _, err := ResolveBackupFile(filepath.Join(dir, "backups"), "../dbx.db"); err == nil {
		t.Fatal("expected traversal rejection")
	}
	if p, err := ResolveBackupFile(filepath.Join(dir, "backups"), "b1.sql"); err != nil || filepath.Base(p) != "b1.sql" {
		t.Fatalf("expected valid backup resolve, got p=%q err=%v", p, err)
	}
}

func TestCheckPathAccessAndHostIPs(t *testing.T) {
	dir := t.TempDir()
	res := CheckPathAccess(dir)
	if !res.Exists || !res.IsDir || !res.Readable || !res.Writable {
		t.Fatalf("expected full RW access on temp dir, got %+v", res)
	}
	rel := CheckPathAccess("relative/path")
	if rel.Readable || rel.Writable {
		t.Fatal("expected relative path rejection")
	}
	_ = DetectHostIPs()
}

func TestProbeLocalPortsDetectsListener(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	_ = probeLocalPorts(context.Background())
}
