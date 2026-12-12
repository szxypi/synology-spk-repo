package store

import (
	"path/filepath"
	"testing"

	"syno-root-auth/internal/protocol"
)

func TestPasswordHashAndVerify(t *testing.T) {
	hash, err := HashPassword("StrongPass#2026")
	if err != nil {
		t.Fatalf("HashPassword failed: %v", err)
	}
	if !VerifyPassword("StrongPass#2026", hash) {
		t.Fatalf("expected valid password to verify")
	}
	if VerifyPassword("WrongPass", hash) {
		t.Fatalf("expected wrong password to fail")
	}
}

func TestStorePersistenceAndAudit(t *testing.T) {
	dir := t.TempDir()
	st, err := New(dir)
	if err != nil {
		t.Fatalf("New store failed: %v", err)
	}

	if err := st.SaveBackupIfAbsent("DemoPkg", []byte(`{"defaults":{"run-as":"package"}}`)); err != nil {
		t.Fatalf("SaveBackupIfAbsent: %v", err)
	}
	// Second call should not overwrite original backup
	if err := st.SaveBackupIfAbsent("DemoPkg", []byte(`{"defaults":{"run-as":"root"}}`)); err != nil {
		t.Fatalf("second SaveBackupIfAbsent: %v", err)
	}
	gotBackup, err := st.ReadBackup("DemoPkg")
	if err != nil || string(gotBackup) != `{"defaults":{"run-as":"package"}}` {
		t.Fatalf("unexpected backup: %s, err=%v", string(gotBackup), err)
	}

	if err := st.UpsertBrokerPolicy(&protocol.BrokerPolicy{
		PackageName:     "DemoPkg",
		Mode:            "allow_prefixes",
		AllowedCommands: []string{"/usr/local/bin/docker", "/usr/local/bin/docker"},
	}); err != nil {
		t.Fatalf("UpsertBrokerPolicy: %v", err)
	}

	st.Audit().Append(protocol.AuditEvent{
		Category: "broker",
		Action:   "exec",
		Actor:    "DemoPkg",
		Target:   "DemoPkg",
		Command:  "/usr/local/bin/docker ps",
		Result:   "allowed",
	})

	// Reload from disk
	st2, err := New(dir)
	if err != nil {
		t.Fatalf("reload store failed: %v", err)
	}
	pol := st2.GetBrokerPolicy("DemoPkg")
	if pol == nil || pol.Mode != "allow_prefixes" || len(pol.AllowedCommands) != 1 {
		t.Fatalf("unexpected reloaded policy: %+v", pol)
	}
	events := st2.Audit().Query(10, "broker", "Demo")
	if len(events) != 1 || events[0].Command != "/usr/local/bin/docker ps" {
		t.Fatalf("unexpected audit events: %+v", events)
	}
}

func TestAuthStore(t *testing.T) {
	p := filepath.Join(t.TempDir(), "auth.json")
	as, err := NewAuthStore(p)
	if err != nil {
		t.Fatalf("NewAuthStore: %v", err)
	}
	if as.HasPassword() {
		t.Fatalf("expected no password initially")
	}
	if err := as.SetPassword("short"); err == nil {
		t.Fatalf("expected error for short password")
	}
	if err := as.SetPassword("ValidPassword123"); err != nil {
		t.Fatalf("SetPassword failed: %v", err)
	}
	if !as.VerifyPassword("ValidPassword123") {
		t.Fatalf("VerifyPassword failed")
	}
}
