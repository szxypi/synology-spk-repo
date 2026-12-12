package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStoreLifecycleAndBackups(t *testing.T) {
	dir := t.TempDir()
	store, err := NewStore(dir)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}

	meta, err := store.CreateInstance(InstanceMeta{
		ID:        "relay-1",
		Name:      "Home Relay",
		AutoStart: true,
	}, "")
	if err != nil {
		t.Fatalf("CreateInstance: %v", err)
	}
	if meta.RPCPortal != "127.0.0.1:15888" {
		t.Fatalf("expected default rpc_portal 127.0.0.1:15888, got %q", meta.RPCPortal)
	}

	raw, err := store.ReadInstanceTOML("relay-1")
	if err != nil || !strings.Contains(raw, "no_tun = true") {
		t.Fatalf("unexpected default toml: err=%v", err)
	}

	// Second instance should automatically pick next free RPC port
	meta2, err := store.CreateInstance(InstanceMeta{Name: "Second"}, "")
	if err != nil {
		t.Fatalf("CreateInstance 2: %v", err)
	}
	if meta2.RPCPortal != "127.0.0.1:15889" {
		t.Fatalf("expected second rpc_portal 127.0.0.1:15889, got %q", meta2.RPCPortal)
	}

	// Update TOML and verify automatic backup creation
	updated := strings.ReplaceAll(raw, "127.0.0.1:15888", "127.0.0.1:15900")
	newName := "Home Relay Updated"
	metaAfter, err := store.UpdateInstance("relay-1", &newName, nil, nil, &updated)
	if err != nil {
		t.Fatalf("UpdateInstance: %v", err)
	}
	if metaAfter.Name != newName || metaAfter.RPCPortal != "127.0.0.1:15900" {
		t.Fatalf("unexpected updated meta: %+v", metaAfter)
	}
	baks, err := store.ListBackups("relay-1")
	if err != nil || len(baks) != 1 {
		t.Fatalf("expected 1 backup, got %d (err=%v)", len(baks), err)
	}
	bakText, err := store.ReadBackup("relay-1", baks[0].Name)
	if err != nil || !strings.Contains(bakText, "127.0.0.1:15888") {
		t.Fatalf("unexpected backup content: err=%v", err)
	}

	// Verify config file permission is 0600
	info, err := os.Stat(filepath.Join(dir, "instances", "relay-1", "config.toml"))
	if err != nil {
		t.Fatalf("stat config.toml: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 perm on config.toml, got %o", info.Mode().Perm())
	}

	if err := store.DeleteInstance("relay-1"); err != nil {
		t.Fatalf("DeleteInstance: %v", err)
	}
	list, err := store.ListInstances()
	if err != nil || len(list) != 1 {
		t.Fatalf("expected 1 remaining instance, got %d (err=%v)", len(list), err)
	}
}

func TestParseHelpers(t *testing.T) {
	sample := "hostname = \"nas\"\r\ninstance_name = \"demo-net\"\r\nrpc_portal = \"0.0.0.0:15890\"\r\nfile_log_dir = \"/tmp/etlogs\"\r\n"
	norm := NormalizeLineEndings(sample)
	if strings.Contains(norm, "\r") {
		t.Fatalf("CRLF not normalized")
	}
	if got := ParseRPCPortal(norm); got != "127.0.0.1:15890" {
		t.Fatalf("ParseRPCPortal got %q", got)
	}
	if got := ParseFileLogDir(norm); got != "/tmp/etlogs" {
		t.Fatalf("ParseFileLogDir got %q", got)
	}
	if got := ParseInstanceName(norm); got != "demo-net" {
		t.Fatalf("ParseInstanceName got %q", got)
	}
	if err := ValidateInstanceID("../bad"); err == nil {
		t.Fatalf("expected invalid id error")
	}
}
