package config

import (
	"testing"
)

func TestStorePersistence(t *testing.T) {
	dir := t.TempDir()
	store, err := NewStore(dir)
	if err != nil {
		t.Fatalf("NewStore failed: %v", err)
	}

	s, err := store.UpdateSettings(Settings{
		PortalTitle:     "我的群晖门户",
		DockerEndpoint:  "http://127.0.0.1:2375",
		DefaultHost:     "nas.local",
		DefaultProtocol: "https",
		ShowStopped:     false,
		ShowNonWeb:      false,
		ViewMode:        "card",
		Theme:           "dark",
		AutoRefreshSec:  15,
	})
	if err != nil {
		t.Fatalf("UpdateSettings failed: %v", err)
	}
	if s.PortalTitle != "我的群晖门户" || s.Theme != "dark" {
		t.Fatalf("unexpected settings: %+v", s)
	}

	if err := store.SetOverride("jellyfin", AppOverride{
		Name:   "家庭影院",
		Port:   8096,
		Pinned: true,
	}); err != nil {
		t.Fatalf("SetOverride failed: %v", err)
	}

	if err := store.UpsertCustomApp(CustomApp{
		ID:       "dsm",
		Name:     "群晖 DSM",
		URL:      "http://192.168.1.10:5000",
		Category: "系统与运维",
	}); err != nil {
		t.Fatalf("UpsertCustomApp failed: %v", err)
	}

	// Reload from disk
	reloaded, err := NewStore(dir)
	if err != nil {
		t.Fatalf("reload failed: %v", err)
	}
	snap := reloaded.Snapshot()
	if snap.Settings.PortalTitle != "我的群晖门户" {
		t.Fatalf("expected persisted title, got %q", snap.Settings.PortalTitle)
	}
	if ov, ok := snap.Overrides["jellyfin"]; !ok || ov.Name != "家庭影院" || !ov.Pinned {
		t.Fatalf("expected persisted override, got %+v", ov)
	}
	if len(snap.CustomApps) != 1 || snap.CustomApps[0].ID != "dsm" {
		t.Fatalf("expected persisted custom app, got %+v", snap.CustomApps)
	}

	if err := reloaded.DeleteOverride("jellyfin"); err != nil {
		t.Fatalf("DeleteOverride failed: %v", err)
	}
	if err := reloaded.DeleteCustomApp("dsm"); err != nil {
		t.Fatalf("DeleteCustomApp failed: %v", err)
	}
	snap2 := reloaded.Snapshot()
	if len(snap2.Overrides) != 0 || len(snap2.CustomApps) != 0 {
		t.Fatalf("expected empty after deletes: %+v", snap2)
	}
}
