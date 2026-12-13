package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStorePersistenceAndSecretPreservation(t *testing.T) {
	dir := t.TempDir()
	store, err := NewStore(dir)
	if err != nil {
		t.Fatalf("NewStore failed: %v", err)
	}

	pub := store.GetPublic()
	if pub.DBX.Port != DefaultDBXPort {
		t.Fatalf("expected default port %d, got %d", DefaultDBXPort, pub.DBX.Port)
	}

	pub.DBX.Port = 14224
	pub.DBX.Password = "s3cr3t!"
	pub.DBX.WebMCPToken = "tok_abc"
	if _, err := store.UpdatePublic(pub); err != nil {
		t.Fatalf("UpdatePublic failed: %v", err)
	}

	// Subsequent update with empty Password/Token must preserve existing secrets.
	pub2 := store.GetPublic()
	if !pub2.DBX.HasPassword || pub2.DBX.Password != "" {
		t.Fatalf("expected HasPassword=true and masked Password, got %+v", pub2.DBX)
	}
	pub2.DBX.MaxUploadMB = 2048
	updated, err := store.UpdatePublic(pub2)
	if err != nil {
		t.Fatalf("UpdatePublic second call failed: %v", err)
	}
	if updated.DBX.Password != "s3cr3t!" || updated.DBX.WebMCPToken != "tok_abc" {
		t.Fatalf("expected secrets preserved, got password=%q token=%q", updated.DBX.Password, updated.DBX.WebMCPToken)
	}

	// Reload from disk and verify persistence.
	reloaded, err := NewStore(dir)
	if err != nil {
		t.Fatalf("reload NewStore failed: %v", err)
	}
	if reloaded.Get().DBX.Port != 14224 || reloaded.Get().DBX.MaxUploadMB != 2048 {
		t.Fatalf("unexpected reloaded settings: %+v", reloaded.Get().DBX)
	}
}

func TestBuildDBXEnvPasswordSemantics(t *testing.T) {
	dir := t.TempDir()

	// Empty password must NOT emit DBX_PASSWORD so dbx-web prompts on first Web visit.
	env1 := BuildDBXEnv([]string{"PATH=/usr/bin", "DBX_PASSWORD=stale"}, dir, DBXSettings{Port: 4224})
	for _, kv := range env1 {
		if strings.HasPrefix(kv, "DBX_PASSWORD=") {
			t.Fatalf("DBX_PASSWORD should not be set when empty, got %q", kv)
		}
	}

	// DisablePassword must suppress DBX_PASSWORD even if stored.
	env2 := BuildDBXEnv(nil, dir, DBXSettings{Port: 4224, Password: "abc", DisablePassword: true})
	var sawDisable, sawPass bool
	for _, kv := range env2 {
		if kv == "DBX_DISABLE_PASSWORD=1" {
			sawDisable = true
		}
		if strings.HasPrefix(kv, "DBX_PASSWORD=") {
			sawPass = true
		}
	}
	if !sawDisable || sawPass {
		t.Fatalf("expected DBX_DISABLE_PASSWORD=1 without DBX_PASSWORD (disable=%v pass=%v)", sawDisable, sawPass)
	}

	if _, err := os.Stat(filepath.Join(dir)); err != nil {
		t.Fatal(err)
	}
}

func TestValidateSettings(t *testing.T) {
	bad := DefaultSettings()
	bad.DBX.Port = 9885
	if err := ValidateSettings(bad); err == nil {
		t.Fatal("expected error for port conflict 9885")
	}

	bad = DefaultSettings()
	bad.DBX.BindAddr = "not-an-ip"
	if err := ValidateSettings(bad); err == nil {
		t.Fatal("expected error for invalid bind_addr")
	}
}
