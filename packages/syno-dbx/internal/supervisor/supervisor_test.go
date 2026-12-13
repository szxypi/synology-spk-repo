package supervisor

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"syno-dbx/internal/config"
)

func TestSupervisorStartStopQuiesceAndProbeHost(t *testing.T) {
	if ProbeHost("0.0.0.0") != "127.0.0.1" || ProbeHost("192.168.1.10") != "192.168.1.10" {
		t.Fatal("unexpected ProbeHost behavior")
	}

	dir := t.TempDir()
	store, err := config.NewStore(dir)
	if err != nil {
		t.Fatalf("NewStore failed: %v", err)
	}

	fakeBin := filepath.Join(dir, "fake-dbx.sh")
	script := "#!/bin/sh\necho 'fake dbx started'\ntrap 'exit 0' TERM INT\nwhile true; do sleep 1; done\n"
	if err := os.WriteFile(fakeBin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	sup := New(store, fakeBin)
	if err := sup.Start(); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if sup.Status().Running {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !sup.Status().Running {
		t.Fatalf("expected process running, got %+v", sup.Status())
	}

	var insideQuiesceRunning bool
	if err := sup.WithQuiesced(func() error {
		insideQuiesceRunning = sup.Status().Running
		return nil
	}); err != nil {
		t.Fatalf("WithQuiesced failed: %v", err)
	}
	if insideQuiesceRunning {
		t.Fatal("expected dbx-web to be stopped during WithQuiesced")
	}

	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if sup.Status().Running {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !sup.Status().Running {
		t.Fatalf("expected process resumed after WithQuiesced, got %+v", sup.Status())
	}

	if err := sup.Stop(); err != nil {
		t.Fatalf("Stop failed: %v", err)
	}
	if sup.Status().Running || sup.Status().Status != "stopped" {
		t.Fatalf("expected stopped after Stop(), got %+v", sup.Status())
	}
}
