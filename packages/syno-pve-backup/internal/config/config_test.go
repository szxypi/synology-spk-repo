package config

import (
	"path/filepath"
	"testing"
)

func TestStoreCRUDAndSecretRedaction(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenStore(dir)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	saved, err := s.UpsertNode(Node{
		Name:           "pve",
		Host:           "192.168.50.254",
		APITokenID:     "root@pam!tok",
		APITokenSecret: "super-secret",
	}, true)
	if err != nil {
		t.Fatalf("UpsertNode: %v", err)
	}
	if saved.APITokenSecret != "" || !saved.HasAPITokenSecret {
		t.Fatalf("expected secret redacted, got %+v", saved)
	}

	// Updating without providing a new secret keeps existing secret
	_, err = s.UpsertNode(Node{
		ID:      saved.ID,
		Name:    "pve-renamed",
		Host:    "192.168.50.254",
		SSHPort: 2222,
	}, true)
	if err != nil {
		t.Fatalf("UpsertNode update: %v", err)
	}
	full, ok := s.GetNode(saved.ID)
	if !ok || full.APITokenSecret != "super-secret" || full.SSHPort != 2222 {
		t.Fatalf("expected secret preserved & port updated, got %+v", full)
	}

	// Validate backup dir
	bak := filepath.Join(dir, "custom-backups")
	if err := s.UpdateSettings(bak, 7, AuthSettings{Enabled: true, ExternalOnly: true}); err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}
	got := s.Get()
	if got.BackupDir != bak || got.DefaultKeepCount != 7 || !got.Auth.Enabled {
		t.Fatalf("unexpected settings: %+v", got)
	}
}

func TestValidateRejectsBadInputs(t *testing.T) {
	if err := ValidateBackupDir("relative/path"); err == nil {
		t.Fatal("expected error for relative backup dir")
	}
	if err := ValidateNode(Node{Name: "x", Host: "1.2.3.4", SSHUser: "root;id", SSHPort: 22, APIPort: 8006}); err == nil {
		t.Fatal("expected error for shell metachars in SSHUser")
	}
	if err := ValidateSchedule(Schedule{Name: "s", NodeID: "n", Kind: "daily", TimeOfDay: "25:99", KeepCount: 3, AllVMs: true}); err == nil {
		t.Fatal("expected error for invalid TimeOfDay")
	}
}
