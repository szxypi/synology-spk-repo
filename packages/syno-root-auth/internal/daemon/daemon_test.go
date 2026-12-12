package daemon

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"syno-root-auth/internal/client"
	"syno-root-auth/internal/dsm"
	"syno-root-auth/internal/protocol"
)

func TestDaemonBrokerInteractiveApprovalAndGlobalLock(t *testing.T) {
	tmp := t.TempDir()
	adminSock := filepath.Join(tmp, "admin.sock")
	brokerSock := filepath.Join(tmp, "broker.sock")

	mgr := &dsm.Manager{
		PackagesRoot: filepath.Join(tmp, "pkgs"),
		DryRun:       true,
	}
	d, err := New(Config{
		AdminSock:      adminSock,
		BrokerSock:     brokerSock,
		StateDir:       filepath.Join(tmp, "state"),
		RunBootOnStart: false,
		DSM:            mgr,
	})
	if err != nil {
		t.Fatalf("daemon New: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		_ = d.Start(ctx)
	}()

	ac := client.NewAdminClient(adminSock)
	bc := client.NewBrokerClient(brokerSock)

	// Wait for daemon sockets to become ready
	var st protocol.DaemonStatus
	for i := 0; i < 30; i++ {
		if s, err := ac.Status(ctx); err == nil && s.Connected {
			st = s
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !st.Connected {
		t.Fatalf("daemon did not become ready")
	}

	// Force "ask" policy for our own test caller identity so we can test Magisk-style interactive approval
	bst, err := bc.Status(ctx)
	if err != nil {
		t.Fatalf("broker status failed: %v", err)
	}
	if _, err := ac.UpsertPolicy(ctx, protocol.BrokerPolicy{
		PackageName: bst.Caller.PackageName,
		Mode:        "ask",
	}); err != nil {
		t.Fatalf("UpsertPolicy ask failed: %v", err)
	}

	// Start broker exec asynchronously; it should block waiting for admin approval
	respCh := make(chan protocol.BrokerExecResponse, 1)
	errCh := make(chan error, 1)
	go func() {
		r, e := bc.Exec(ctx, protocol.BrokerExecRequest{
			Command:         "/bin/echo",
			Args:            []string{"hello-from-broker"},
			Reason:          "unit test approval",
			TimeoutSec:      10,
			WaitApprovalSec: 15,
		})
		if e != nil {
			errCh <- e
			return
		}
		respCh <- r
	}()

	// Poll admin pending list and approve with allow_command
	var pendingID string
	for i := 0; i < 30; i++ {
		list, err := ac.ListPending(ctx)
		if err == nil && len(list) > 0 && list[0].Status == "pending" {
			pendingID = list[0].ID
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if pendingID == "" {
		t.Fatalf("expected pending approval request to appear")
	}

	if _, err := ac.DecidePending(ctx, pendingID, protocol.ApproveDecisionRequest{
		Action:   "allow_command",
		Operator: "test-admin",
	}); err != nil {
		t.Fatalf("DecidePending failed: %v", err)
	}

	select {
	case err := <-errCh:
		t.Fatalf("broker exec error: %v", err)
	case resp := <-respCh:
		if !resp.Allowed || resp.ExitCode != 0 || strings.TrimSpace(resp.Stdout) != "hello-from-broker" {
			t.Fatalf("unexpected broker exec response: %+v", resp)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for approved broker exec")
	}

	// Second call to /bin/echo should now be auto-allowed immediately by allow_command policy
	resp2, err := bc.Exec(ctx, protocol.BrokerExecRequest{
		Command:         "/bin/echo",
		Args:            []string{"second-run"},
		WaitApprovalSec: 2,
	})
	if err != nil || !resp2.Allowed || strings.TrimSpace(resp2.Stdout) != "second-run" {
		t.Fatalf("expected auto-allowed second run, got resp=%+v err=%v", resp2, err)
	}

	// Enable global emergency lock -> must immediately deny even previously allowed commands
	locked := true
	if _, err := ac.UpdateSettings(ctx, protocol.SettingsUpdateRequest{GlobalLocked: &locked}); err != nil {
		t.Fatalf("enable global lock failed: %v", err)
	}
	resp3, err := bc.Exec(ctx, protocol.BrokerExecRequest{
		Command: "/bin/echo",
		Args:    []string{"should-block"},
	})
	if err != nil || resp3.Allowed || resp3.Status != "locked" {
		t.Fatalf("expected locked rejection, got resp=%+v err=%v", resp3, err)
	}
}
