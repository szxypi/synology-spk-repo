package dsm

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"syno-root-auth/internal/protocol"
	"syno-root-auth/internal/store"
)

var validCapSpec = regexp.MustCompile(`^[a-z0-9_,=+\-]+$`)

// DiscoverScripts scans all installed packages for manifest-declared or heuristic root scripts.
func (m *Manager) DiscoverScripts(st *store.Store, includeContent bool) ([]protocol.ScriptEntry, error) {
	entries, err := os.ReadDir(m.PackagesRoot)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]protocol.ScriptEntry)

	for _, ent := range entries {
		if !ent.IsDir() || strings.HasPrefix(ent.Name(), ".") {
			continue
		}
		pkgName := ent.Name()
		if pkgName == SelfPackageName {
			continue
		}
		targetDir := filepath.Join(m.PackagesRoot, pkgName, "target")
		if _, err := os.Stat(targetDir); err != nil {
			continue
		}

		// 1. Check standardized manifest: target/conf/root-request.json or target/scripts/root-request.json
		for _, mp := range []string{
			filepath.Join(targetDir, "conf", "root-request.json"),
			filepath.Join(targetDir, "scripts", "root-request.json"),
		} {
			if raw, err := os.ReadFile(mp); err == nil {
				var mf protocol.PackageManifest
				if json.Unmarshal(raw, &mf) == nil {
					for _, ms := range mf.Scripts {
						rel := cleanRelPath(ms.Path)
						if rel == "" {
							continue
						}
						if se, ok := buildScriptEntry(pkgName, targetDir, rel, ms.Name, "manifest", st, includeContent); ok {
							seen[se.ID] = se
						}
					}
				}
			}
		}

		// 2. Heuristic scan under target/scripts/*.sh
		scriptsDir := filepath.Join(targetDir, "scripts")
		if files, err := os.ReadDir(scriptsDir); err == nil {
			for _, f := range files {
				if f.IsDir() {
					continue
				}
				name := f.Name()
				lower := strings.ToLower(name)
				if !strings.HasSuffix(lower, ".sh") {
					continue
				}
				if !isLikelyRootScript(lower) {
					continue
				}
				rel := filepath.Join("scripts", name)
				id := pkgName + ":" + rel
				if _, exists := seen[id]; exists {
					continue
				}
				if se, ok := buildScriptEntry(pkgName, targetDir, rel, name, "heuristic", st, includeContent); ok {
					seen[se.ID] = se
				}
			}
		}
	}

	out := make([]protocol.ScriptEntry, 0, len(seen))
	for _, v := range seen {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func isLikelyRootScript(lower string) bool {
	keywords := []string{"root", "tun", "setup", "init", "helper", "priv", "cap", "daemon", "bootstrap", "enable"}
	for _, kw := range keywords {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

func buildScriptEntry(pkgName, targetDir, relPath, name, source string, st *store.Store, includeContent bool) (protocol.ScriptEntry, bool) {
	absPath, err := resolveInsideTarget(targetDir, relPath)
	if err != nil {
		return protocol.ScriptEntry{}, false
	}
	fi, err := os.Stat(absPath)
	if err != nil || fi.IsDir() || fi.Size() > 512*1024 {
		return protocol.ScriptEntry{}, false
	}
	data, err := os.ReadFile(absPath)
	if err != nil {
		return protocol.ScriptEntry{}, false
	}
	sum := sha256.Sum256(data)
	hashHex := hex.EncodeToString(sum[:])

	if name == "" {
		name = filepath.Base(relPath)
	}
	se := protocol.ScriptEntry{
		ID:          pkgName + ":" + relPath,
		PackageName: pkgName,
		Name:        name,
		RelPath:     relPath,
		AbsPath:     absPath,
		Source:      source,
		SHA256:      hashHex,
		Size:        fi.Size(),
	}
	if includeContent {
		se.Content = string(data)
	}
	if st != nil {
		if pol := st.GetScriptPolicy(se.ID); pol != nil {
			se.Approved = pol.Approved
			se.PinnedHash = pol.PinnedHash
			se.RunOnBoot = pol.RunOnBoot
			se.HashChanged = pol.PinnedHash != "" && pol.PinnedHash != hashHex
			if !pol.LastRunAt.IsZero() {
				se.LastRunAt = pol.LastRunAt.Format(time.RFC3339)
			}
			se.LastExit = pol.LastExit
			se.LastOutput = pol.LastOutput
		}
	}
	return se, true
}

// RunScript verifies hash (if provided), saves approval/boot policy, and optionally executes the script as root.
func (m *Manager) RunScript(ctx context.Context, st *store.Store, req protocol.ScriptRunRequest) (protocol.ScriptEntry, string, int, error) {
	if !IsValidPackageName(req.PackageName) {
		return protocol.ScriptEntry{}, "", -1, fmt.Errorf("invalid package name")
	}
	rel := cleanRelPath(req.RelPath)
	if rel == "" {
		return protocol.ScriptEntry{}, "", -1, fmt.Errorf("invalid script path")
	}
	targetDir := filepath.Join(m.PackagesRoot, req.PackageName, "target")
	se, ok := buildScriptEntry(req.PackageName, targetDir, rel, filepath.Base(rel), "approved", st, false)
	if !ok {
		return protocol.ScriptEntry{}, "", -1, fmt.Errorf("script not found or outside package target")
	}
	if req.ExpectedSHA != "" && !strings.EqualFold(req.ExpectedSHA, se.SHA256) {
		return se, "", -1, fmt.Errorf("脚本 SHA-256 已变化，请重新预览确认后再执行")
	}

	pol := st.GetScriptPolicy(se.ID)
	if pol == nil {
		pol = &protocol.ScriptPolicy{
			ID:          se.ID,
			PackageName: req.PackageName,
			RelPath:     rel,
		}
	}
	pol.Approved = true
	pol.PinnedHash = se.SHA256
	pol.ApprovedBy = req.Operator
	pol.ApprovedAt = time.Now()
	if req.RunOnBoot != nil {
		pol.RunOnBoot = *req.RunOnBoot
	}

	var output string
	exitCode := 0
	var runErr error

	if req.ExecuteNow {
		if m.DryRun {
			output = "dry-run executed " + se.AbsPath
		} else {
			runCtx, cancel := context.WithTimeout(ctx, 120*time.Second)
			defer cancel()
			cmd := exec.CommandContext(runCtx, "/bin/sh", se.AbsPath)
			cmd.Dir = filepath.Dir(se.AbsPath)
			cmd.Env = []string{
				"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
				"SYNOPKG_PKGNAME=" + req.PackageName,
				"SYNOPKG_PKGDEST=" + targetDir,
				"SYNOPKG_PKGVAR=" + filepath.Join(m.PackagesRoot, req.PackageName, "var"),
			}
			outBytes, err := cmd.CombinedOutput()
			output = truncateString(string(outBytes), 16*1024)
			if err != nil {
				runErr = err
				exitCode = 1
				var exitErr *exec.ExitError
				if errors.As(err, &exitErr) {
					exitCode = exitErr.ExitCode()
				}
			}
		}
		pol.LastRunAt = time.Now()
		ec := exitCode
		pol.LastExit = &ec
		pol.LastOutput = output
	}

	if err := st.UpsertScriptPolicy(pol); err != nil {
		return se, output, exitCode, err
	}
	se.Approved = pol.Approved
	se.PinnedHash = pol.PinnedHash
	se.RunOnBoot = pol.RunOnBoot
	se.HashChanged = false
	if !pol.LastRunAt.IsZero() {
		se.LastRunAt = pol.LastRunAt.Format(time.RFC3339)
	}
	se.LastExit = pol.LastExit
	se.LastOutput = pol.LastOutput
	return se, output, exitCode, runErr
}

// RunBootScripts executes all approved run_on_boot scripts whose on-disk SHA-256 still matches the pinned hash.
func (m *Manager) RunBootScripts(ctx context.Context, st *store.Store) {
	for _, pol := range st.ListScriptPolicies() {
		if !pol.Approved || !pol.RunOnBoot || pol.PinnedHash == "" {
			continue
		}
		targetDir := filepath.Join(m.PackagesRoot, pol.PackageName, "target")
		se, ok := buildScriptEntry(pol.PackageName, targetDir, pol.RelPath, filepath.Base(pol.RelPath), "boot", st, false)
		if !ok {
			st.Audit().Append(protocol.AuditEvent{
				Category: "script",
				Action:   "boot_run",
				Actor:    "system:boot",
				Target:   pol.ID,
				Result:   "error",
				Detail:   "开机脚本不存在，跳过执行",
			})
			continue
		}
		if se.SHA256 != pol.PinnedHash {
			st.Audit().Append(protocol.AuditEvent{
				Category: "script",
				Action:   "boot_run",
				Actor:    "system:boot",
				Target:   pol.ID,
				Result:   "denied",
				Detail:   "脚本 SHA-256 发生变化，已拒绝自动执行，请到 Web 面板重新审阅",
			})
			continue
		}
		start := time.Now()
		_, out, code, err := m.RunScript(ctx, st, protocol.ScriptRunRequest{
			PackageName: pol.PackageName,
			RelPath:     pol.RelPath,
			ExpectedSHA: pol.PinnedHash,
			ExecuteNow:  true,
			Operator:    "system:boot",
		})
		res := "success"
		detail := fmt.Sprintf("exit=%d", code)
		if err != nil {
			res = "error"
			detail = fmt.Sprintf("exit=%d err=%v output=%s", code, err, truncateString(out, 300))
		}
		st.Audit().Append(protocol.AuditEvent{
			Category:   "script",
			Action:     "boot_run",
			Actor:      "system:boot",
			Target:     pol.ID,
			Result:     res,
			Detail:     detail,
			DurationMs: time.Since(start).Milliseconds(),
		})
	}
}

// ApplyCapability grants or removes Linux file capabilities via setcap.
func (m *Manager) ApplyCapability(ctx context.Context, st *store.Store, req protocol.CapabilityActionRequest) (protocol.CapabilityRule, error) {
	if !IsValidPackageName(req.PackageName) {
		return protocol.CapabilityRule{}, fmt.Errorf("invalid package name")
	}
	rel := cleanRelPath(req.RelPath)
	if rel == "" {
		return protocol.CapabilityRule{}, fmt.Errorf("invalid binary relpath")
	}
	targetDir := filepath.Join(m.PackagesRoot, req.PackageName, "target")
	absPath, err := resolveInsideTarget(targetDir, rel)
	if err != nil {
		return protocol.CapabilityRule{}, err
	}
	if fi, err := os.Stat(absPath); err != nil || fi.IsDir() {
		return protocol.CapabilityRule{}, fmt.Errorf("目标二进制不存在: %s", absPath)
	}
	id := req.PackageName + ":" + rel

	if req.Remove {
		if !m.DryRun && m.SetcapBin != "" {
			_ = exec.CommandContext(ctx, m.SetcapBin, "-r", absPath).Run()
		}
		_ = st.DeleteCapabilityRule(id)
		return protocol.CapabilityRule{ID: id, PackageName: req.PackageName, RelPath: rel, AbsPath: absPath}, nil
	}

	caps := strings.TrimSpace(req.Caps)
	if caps == "" || !validCapSpec.MatchString(caps) {
		return protocol.CapabilityRule{}, fmt.Errorf("无效的 capabilities 格式: %q（示例: cap_net_admin,cap_net_raw+ep）", caps)
	}
	if !m.DryRun {
		if m.SetcapBin == "" {
			return protocol.CapabilityRule{}, errors.New("未找到 setcap 命令")
		}
		cmd := exec.CommandContext(ctx, m.SetcapBin, caps, absPath)
		if out, err := cmd.CombinedOutput(); err != nil {
			return protocol.CapabilityRule{}, fmt.Errorf("setcap 失败: %v (%s)", err, strings.TrimSpace(string(out)))
		}
	}
	rule := protocol.CapabilityRule{
		ID:          id,
		PackageName: req.PackageName,
		RelPath:     rel,
		AbsPath:     absPath,
		Caps:        caps,
		AutoReapply: req.AutoReapply,
		CurrentCaps: m.ReadCapabilities(absPath),
		Applied:     true,
		UpdatedBy:   req.Operator,
	}
	if err := st.UpsertCapabilityRule(&rule); err != nil {
		return rule, err
	}
	return rule, nil
}

func (m *Manager) ReadCapabilities(absPath string) string {
	if m.DryRun || m.GetcapBin == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, m.GetcapBin, absPath).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func (m *Manager) ListCapabilities(st *store.Store) []protocol.CapabilityRule {
	rules := st.ListCapabilityRules()
	out := make([]protocol.CapabilityRule, 0, len(rules))
	for _, r := range rules {
		cp := *r
		cp.CurrentCaps = m.ReadCapabilities(cp.AbsPath)
		cp.Applied = cp.CurrentCaps != "" || m.DryRun
		out = append(out, cp)
	}
	return out
}

func (m *Manager) ReapplyCapabilities(ctx context.Context, st *store.Store) {
	for _, r := range st.ListCapabilityRules() {
		if !r.AutoReapply || r.Caps == "" {
			continue
		}
		if _, err := os.Stat(r.AbsPath); err != nil {
			continue
		}
		cur := m.ReadCapabilities(r.AbsPath)
		if cur != "" {
			continue
		}
		if !m.DryRun && m.SetcapBin != "" {
			if err := exec.CommandContext(ctx, m.SetcapBin, r.Caps, r.AbsPath).Run(); err == nil {
				st.Audit().Append(protocol.AuditEvent{
					Category: "capability",
					Action:   "auto_reapply",
					Actor:    "system:watchdog",
					Target:   r.ID,
					Command:  "setcap " + r.Caps + " " + r.AbsPath,
					Result:   "success",
					Detail:   "检测到二进制能力丢失，已自动重新授予",
				})
			}
		}
	}
}

// ListPackageBinaries returns candidate executables under target/bin for UI autocomplete.
func (m *Manager) ListPackageBinaries(pkgName string) []string {
	if !IsValidPackageName(pkgName) {
		return nil
	}
	targetDir := filepath.Join(m.PackagesRoot, pkgName, "target")
	var out []string
	for _, sub := range []string{"bin", "sbin", "tool"} {
		dir := filepath.Join(targetDir, sub)
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			out = append(out, filepath.Join(sub, e.Name()))
		}
	}
	sort.Strings(out)
	return out
}

func cleanRelPath(p string) string {
	p = strings.TrimSpace(strings.TrimPrefix(p, "/"))
	if p == "" {
		return ""
	}
	c := filepath.Clean(p)
	if c == "." || c == ".." || strings.HasPrefix(c, "../") || filepath.IsAbs(c) {
		return ""
	}
	return c
}

func resolveInsideTarget(targetDir, relPath string) (string, error) {
	realTarget, err := filepath.EvalSymlinks(targetDir)
	if err != nil {
		realTarget = filepath.Clean(targetDir)
	}
	joined := filepath.Join(realTarget, relPath)
	realJoined, err := filepath.EvalSymlinks(joined)
	if err != nil {
		realJoined = filepath.Clean(joined)
	}
	if !strings.HasPrefix(realJoined, realTarget+string(os.PathSeparator)) {
		return "", errors.New("path escapes package target directory")
	}
	return realJoined, nil
}

func truncateString(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "\n... [truncated]"
}
