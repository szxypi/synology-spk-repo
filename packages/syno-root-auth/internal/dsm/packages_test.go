package dsm

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"syno-root-auth/internal/protocol"
	"syno-root-auth/internal/store"
)

func setupFakePackagesRoot(t *testing.T) (*Manager, *store.Store, string) {
	t.Helper()
	root := t.TempDir()
	pkgDir := filepath.Join(root, "DemoApp")
	for _, sub := range []string{"conf", "target/scripts", "target/bin", "var"} {
		if err := os.MkdirAll(filepath.Join(pkgDir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	info := `package="DemoApp"
version="1.2.0-0001"
displayname="演示自研套件"
maintainer="szxypi"
description="测试套件"
`
	_ = os.WriteFile(filepath.Join(pkgDir, "INFO"), []byte(info), 0o644)
	_ = os.WriteFile(filepath.Join(pkgDir, "conf", "privilege"), []byte(`{"defaults":{"run-as":"package"}}`), 0o644)
	_ = os.WriteFile(filepath.Join(pkgDir, "enabled"), nil, 0o644)
	_ = os.WriteFile(filepath.Join(pkgDir, "target", "scripts", "setup-tun.sh"), []byte("#!/bin/sh\necho tun-ok\n"), 0o755)
	_ = os.WriteFile(filepath.Join(pkgDir, "target", "bin", "demo-core"), []byte("bin"), 0o755)

	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mgr := &Manager{
		PackagesRoot: root,
		DryRun:       true,
	}
	return mgr, st, root
}

func TestNativeRootGrantDriftAndRevoke(t *testing.T) {
	mgr, st, root := setupFakePackagesRoot(t)
	ctx := context.Background()

	pkgs, err := mgr.ListPackages(st)
	if err != nil || len(pkgs) != 1 {
		t.Fatalf("ListPackages failed: len=%d err=%v", len(pkgs), err)
	}
	if pkgs[0].RunAs != "package" || pkgs[0].IsOfficial {
		t.Fatalf("unexpected initial package: %+v", pkgs[0])
	}

	// Grant native root with auto_reapply
	_, err = mgr.ApplyNativeRoot(ctx, st, protocol.NativeRootActionRequest{
		PackageName: "DemoApp",
		Enable:      true,
		AutoReapply: true,
		Restart:     true,
		Operator:    "test",
	})
	if err != nil {
		t.Fatalf("ApplyNativeRoot enable failed: %v", err)
	}
	privPath := filepath.Join(root, "DemoApp", "conf", "privilege")
	if runAs, _ := InspectPrivilegeFile(privPath); runAs != "root" {
		t.Fatalf("expected run-as root, got %s", runAs)
	}

	// Simulate DSM SPK upgrade resetting conf/privilege back to package
	_ = os.WriteFile(privPath, []byte(`{"defaults":{"run-as":"package"}}`), 0o644)
	pol := st.GetNativeRoot("DemoApp")
	changed, _, err := mgr.ReapplyIfDrifted(ctx, st, pol)
	if err != nil || !changed {
		t.Fatalf("expected drift reapply, changed=%v err=%v", changed, err)
	}
	if runAs, _ := InspectPrivilegeFile(privPath); runAs != "root" {
		t.Fatalf("expected reapplied run-as root, got %s", runAs)
	}

	// Revoke native root
	_, err = mgr.ApplyNativeRoot(ctx, st, protocol.NativeRootActionRequest{
		PackageName: "DemoApp",
		Enable:      false,
		FixChown:    true,
		Restart:     true,
		Operator:    "test",
	})
	if err != nil {
		t.Fatalf("ApplyNativeRoot revoke failed: %v", err)
	}
	if runAs, _ := InspectPrivilegeFile(privPath); runAs != "package" {
		t.Fatalf("expected restored run-as package, got %s", runAs)
	}
}

func TestDiscoverScriptsAndHashPinning(t *testing.T) {
	mgr, st, root := setupFakePackagesRoot(t)
	scripts, err := mgr.DiscoverScripts(st, true)
	if err != nil || len(scripts) != 1 {
		t.Fatalf("expected 1 heuristic script, got %d err=%v", len(scripts), err)
	}
	sc := scripts[0]
	if sc.PackageName != "DemoApp" || sc.RelPath != "scripts/setup-tun.sh" {
		t.Fatalf("unexpected script: %+v", sc)
	}

	// Approve & run with matching SHA
	boot := true
	updated, _, exitCode, err := mgr.RunScript(context.Background(), st, protocol.ScriptRunRequest{
		PackageName: "DemoApp",
		RelPath:     sc.RelPath,
		ExpectedSHA: sc.SHA256,
		ExecuteNow:  true,
		RunOnBoot:   &boot,
		Operator:    "admin",
	})
	if err != nil || exitCode != 0 || !updated.RunOnBoot {
		t.Fatalf("RunScript failed: exit=%d err=%v updated=%+v", exitCode, err, updated)
	}

	// Modify script on disk -> expected SHA check should reject & discovery should flag hash_changed
	_ = os.WriteFile(filepath.Join(root, "DemoApp", "target", "scripts", "setup-tun.sh"), []byte("#!/bin/sh\necho tampered\n"), 0o755)
	if _, _, _, err := mgr.RunScript(context.Background(), st, protocol.ScriptRunRequest{
		PackageName: "DemoApp",
		RelPath:     sc.RelPath,
		ExpectedSHA: sc.SHA256,
		ExecuteNow:  true,
	}); err == nil {
		t.Fatalf("expected hash mismatch error")
	}

	scripts2, _ := mgr.DiscoverScripts(st, false)
	if len(scripts2) != 1 || !scripts2[0].HashChanged {
		t.Fatalf("expected HashChanged=true, got %+v", scripts2)
	}

	// Path traversal attempt must fail
	if _, _, _, err := mgr.RunScript(context.Background(), st, protocol.ScriptRunRequest{
		PackageName: "DemoApp",
		RelPath:     "../../etc/passwd",
		ExecuteNow:  true,
	}); err == nil {
		t.Fatalf("expected path traversal rejection")
	}
}
