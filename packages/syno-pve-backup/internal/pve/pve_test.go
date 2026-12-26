package pve

import (
	"strings"
	"testing"
)

func TestCommandBuilders(t *testing.T) {
	cmd, err := BuildVzdumpCommand(101, "snapshot", "zstd")
	if err != nil || cmd != "vzdump 101 --mode snapshot --compress zstd --stdout" {
		t.Fatalf("unexpected vzdump cmd: %q err=%v", cmd, err)
	}
	if _, err := BuildVzdumpCommand(0, "snapshot", "zstd"); err == nil {
		t.Fatal("expected error for vmid=0")
	}
	if _, err := BuildVzdumpCommand(101, "bad", "zstd"); err == nil {
		t.Fatal("expected error for bad mode")
	}

	rc, err := BuildRestoreCommand("qemu", 201, "local-lvm", ".vma.zst", false)
	if err != nil || !strings.Contains(rc, "zstd -d -c | qmrestore - 201 --storage local-lvm") {
		t.Fatalf("unexpected restore cmd: %q err=%v", rc, err)
	}
	if _, err := BuildRestoreCommand("qemu", 201, "local;rm", ".vma.zst", false); err == nil {
		t.Fatal("expected error for invalid storage")
	}
	lc, err := BuildRestoreCommand("lxc", 300, "local-lvm", ".tar.zst", true)
	if err != nil || !strings.Contains(lc, "pct restore 300") || !strings.Contains(lc, "--force 1") {
		t.Fatalf("unexpected lxc restore cmd: %q err=%v", lc, err)
	}
}
