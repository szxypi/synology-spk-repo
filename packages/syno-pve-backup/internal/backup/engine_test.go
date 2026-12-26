package backup

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
	"time"

	"syno-pve-backup/internal/config"
	"syno-pve-backup/internal/pve"
)

func TestArchiveVerifyDeleteAndPathTraversal(t *testing.T) {
	dir := t.TempDir()
	s, err := config.OpenStore(dir)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	km, _ := pve.NewKeyManager(dir)
	e := NewEngine(s, pve.NewClient(km))

	bakDir := s.Get().BackupDir
	if err := os.MkdirAll(bakDir, 0o750); err != nil {
		t.Fatal(err)
	}
	name := "vzdump-qemu-101-2026_12_26-12_00_00.vma.zst"
	data := []byte("fake-vma-zst-stream-payload")
	full := filepath.Join(bakDir, name)
	if err := os.WriteFile(full, data, 0o640); err != nil {
		t.Fatal(err)
	}
	h := sha256.Sum256(data)
	sum := hex.EncodeToString(h[:])
	if err := writeSidecars(full, Manifest{
		Kind:      "vm",
		NodeID:    "node-1",
		VMID:      101,
		VMType:    "qemu",
		Filename:  name,
		SizeBytes: int64(len(data)),
		SHA256:    sum,
		CreatedAt: time.Now().Format(time.RFC3339),
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := e.ResolveArchivePath("../secret.vma.zst"); err == nil {
		t.Fatal("expected traversal rejection")
	}
	if _, err := e.VerifyArchive(name); err != nil {
		t.Fatalf("VerifyArchive expected OK, got %v", err)
	}
	items, err := e.ListArchives()
	if err != nil || len(items) != 1 || items[0].VMID != 101 {
		t.Fatalf("ListArchives unexpected: %+v err=%v", items, err)
	}
	if err := os.WriteFile(full, []byte("corrupted"), 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := e.VerifyArchive(name); err == nil {
		t.Fatal("expected checksum mismatch error")
	}
	if err := e.DeleteArchive(name); err != nil {
		t.Fatalf("DeleteArchive: %v", err)
	}
	if items, _ := e.ListArchives(); len(items) != 0 {
		t.Fatalf("expected empty archive list, got %d", len(items))
	}
}

func TestShouldRunSchedule(t *testing.T) {
	now := time.Date(2026, 12, 26, 3, 0, 10, 0, time.Local)
	sc := config.Schedule{
		Enabled:   true,
		Kind:      "daily",
		TimeOfDay: "03:00",
	}
	if _, ok := ShouldRunSchedule(sc, now); !ok {
		t.Fatal("expected daily schedule due")
	}
	sc.LastRunAt = now.Format(time.RFC3339)
	if _, ok := ShouldRunSchedule(sc, now); ok {
		t.Fatal("expected daily schedule skipped after running today")
	}

	iv := config.Schedule{
		Enabled:       true,
		Kind:          "interval",
		IntervalHours: 6,
		LastRunAt:     now.Add(-5 * time.Hour).Format(time.RFC3339),
	}
	if _, ok := ShouldRunSchedule(iv, now); ok {
		t.Fatal("expected interval schedule not due yet")
	}
	iv.LastRunAt = now.Add(-7 * time.Hour).Format(time.RFC3339)
	if _, ok := ShouldRunSchedule(iv, now); !ok {
		t.Fatal("expected interval schedule due")
	}
}
