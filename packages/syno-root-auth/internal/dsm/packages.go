package dsm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"syno-root-auth/internal/protocol"
	"syno-root-auth/internal/store"
)

const SelfPackageName = "SynoRootAuth"

type Manager struct {
	PackagesRoot string
	VersionFile  string
	SynopkgBin   string
	SystemctlBin string
	SetcapBin    string
	GetcapBin    string
	AuthCGIBin   string
	SynocgidSock string
	DryRun       bool // true in unit tests to skip real synopkg/systemctl calls
}

func NewManager() *Manager {
	return &Manager{
		PackagesRoot: "/var/packages",
		VersionFile:  "/etc.defaults/VERSION",
		SynopkgBin:   "/usr/syno/bin/synopkg",
		SystemctlBin: findFirstExecutable([]string{"/bin/systemctl", "/usr/bin/systemctl"}),
		SetcapBin:    findFirstExecutable([]string{"/usr/bin/setcap", "/sbin/setcap", "/usr/sbin/setcap", "/bin/setcap"}),
		GetcapBin:    findFirstExecutable([]string{"/usr/bin/getcap", "/sbin/getcap", "/usr/sbin/getcap", "/bin/getcap"}),
		AuthCGIBin:   "/usr/syno/synoman/webman/authenticate.cgi",
		SynocgidSock: DefaultSynocgidCheckSock,
	}
}

func findFirstExecutable(paths []string) string {
	for _, p := range paths {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return p
		}
	}
	if len(paths) > 0 {
		return paths[0]
	}
	return ""
}

func (m *Manager) DSMVersion() string {
	fields, err := ParseINFOFile(m.VersionFile)
	if err != nil {
		return "unknown"
	}
	ver := fields["productversion"]
	build := fields["buildnumber"]
	fix := fields["smallfixnumber"]
	if ver == "" {
		return "unknown"
	}
	out := "DSM " + ver
	if build != "" {
		out += "-" + build
	}
	if fix != "" && fix != "0" {
		out += " Update " + fix
	}
	return out
}

// ParseINFOFile parses key="value" lines from Synology INFO or VERSION files.
func ParseINFOFile(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	res := make(map[string]string)
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 2*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq <= 0 {
			continue
		}
		k := strings.TrimSpace(line[:eq])
		v := strings.TrimSpace(line[eq+1:])
		if len(v) >= 2 && ((v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'')) {
			v = v[1 : len(v)-1]
		}
		res[k] = v
	}
	return res, sc.Err()
}

// ListPackages scans /var/packages and merges store policy metadata.
func (m *Manager) ListPackages(st *store.Store) ([]protocol.PackageInfo, error) {
	entries, err := os.ReadDir(m.PackagesRoot)
	if err != nil {
		return nil, fmt.Errorf("read packages root: %w", err)
	}
	var out []protocol.PackageInfo
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		pkgName := ent.Name()
		if strings.HasPrefix(pkgName, ".") {
			continue
		}
		infoPath := filepath.Join(m.PackagesRoot, pkgName, "INFO")
		if _, err := os.Stat(infoPath); err != nil {
			continue
		}
		pkg, err := m.InspectPackage(pkgName, st)
		if err != nil {
			continue
		}
		out = append(out, pkg)
	}
	// Sort: non-official first, then self-developed / managed, then alphabetical.
	sort.Slice(out, func(i, j int) bool {
		if out[i].IsOfficial != out[j].IsOfficial {
			return !out[i].IsOfficial
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}

func (m *Manager) InspectPackage(pkgName string, st *store.Store) (protocol.PackageInfo, error) {
	if !IsValidPackageName(pkgName) {
		return protocol.PackageInfo{}, fmt.Errorf("invalid package name: %q", pkgName)
	}
	pkgDir := filepath.Join(m.PackagesRoot, pkgName)
	fields, err := ParseINFOFile(filepath.Join(pkgDir, "INFO"))
	if err != nil {
		return protocol.PackageInfo{}, err
	}

	displayName := fields["displayname_chs"]
	if displayName == "" {
		displayName = fields["displayname"]
	}
	if displayName == "" {
		displayName = pkgName
	}

	maintainer := fields["maintainer"]
	distributor := fields["distributor"]
	isOfficial := isSynologyOfficial(maintainer, distributor)

	privPath := filepath.Join(pkgDir, "conf", "privilege")
	runAs, hasCtrlRoot := InspectPrivilegeFile(privPath)

	_, enabledErr := os.Stat(filepath.Join(pkgDir, "enabled"))
	enabled := enabledErr == nil
	running := m.IsPackageRunning(pkgName, enabled)

	icon := fields["package_icon"]
	if icon == "" {
		icon = loadFallbackIconBase64(filepath.Join(pkgDir, "target"))
	}

	info := protocol.PackageInfo{
		Name:          pkgName,
		DisplayName:   displayName,
		Version:       fields["version"],
		Maintainer:    maintainer,
		Distributor:   distributor,
		Description:   fields["description"],
		IsOfficial:    isOfficial,
		IsSelf:        pkgName == SelfPackageName,
		Enabled:       enabled,
		Running:       running,
		RunAs:         runAs,
		HasCtrlRoot:   hasCtrlRoot,
		IconBase64:    icon,
		PrivilegePath: privPath,
		TargetPath:    filepath.Join(pkgDir, "target"),
	}

	if st != nil {
		info.HasBackup = st.HasBackup(pkgName)
		if np := st.GetNativeRoot(pkgName); np != nil {
			info.ManagedRoot = np.Enabled
			info.AutoReapply = np.AutoReapply
			if !np.GrantedAt.IsZero() {
				info.GrantedAt = np.GrantedAt.Format(time.RFC3339)
			}
			info.GrantedBy = np.GrantedBy
			if !np.LastAutoReapplied.IsZero() {
				info.LastAutoReapplied = np.LastAutoReapplied.Format(time.RFC3339)
			}
		}
		if bp := st.GetBrokerPolicy(pkgName); bp != nil {
			info.BrokerMode = bp.Mode
		}
	}
	return info, nil
}

func isSynologyOfficial(maintainer, distributor string) bool {
	m := strings.ToLower(strings.TrimSpace(maintainer))
	d := strings.ToLower(strings.TrimSpace(distributor))
	return strings.Contains(m, "synology") || strings.Contains(d, "synology")
}

func loadFallbackIconBase64(targetDir string) string {
	candidates := []string{
		filepath.Join(targetDir, "ui", "images", "icon_72.png"),
		filepath.Join(targetDir, "ui", "images", "icon_64.png"),
		filepath.Join(targetDir, "images", "icon_72.png"),
	}
	for _, p := range candidates {
		data, err := os.ReadFile(p)
		if err == nil && len(data) > 0 && len(data) < 256*1024 {
			return base64.StdEncoding.EncodeToString(data)
		}
	}
	return ""
}

// InspectPrivilegeFile reads conf/privilege and reports effective defaults.run-as and whether ctrl-script has root.
func InspectPrivilegeFile(path string) (string, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "unknown", false
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		return "unknown", false
	}
	runAs := "package"
	if defs, ok := doc["defaults"].(map[string]any); ok {
		if v, ok := defs["run-as"].(string); ok && v != "" {
			runAs = v
		}
	}
	hasCtrlRoot := false
	if ctrls, ok := doc["ctrl-script"].([]any); ok {
		for _, item := range ctrls {
			if m, ok := item.(map[string]any); ok {
				if v, _ := m["run-as"].(string); v == "root" {
					hasCtrlRoot = true
				}
			}
		}
	}
	if runAs == "package" && hasCtrlRoot {
		return "mixed", true
	}
	return runAs, hasCtrlRoot
}

// PatchPrivilegeToRoot updates conf/privilege so defaults.run-as is "root" and any ctrl-script overrides don't force non-root.
func PatchPrivilegeToRoot(orig []byte) ([]byte, string, error) {
	doc := make(map[string]any)
	if len(bytes.TrimSpace(orig)) > 0 {
		if err := json.Unmarshal(orig, &doc); err != nil {
			return nil, "", fmt.Errorf("parse conf/privilege: %w", err)
		}
	}
	origRunAs := "package"
	defs, ok := doc["defaults"].(map[string]any)
	if !ok {
		defs = make(map[string]any)
		doc["defaults"] = defs
	} else if v, ok := defs["run-as"].(string); ok && v != "" {
		origRunAs = v
	}
	defs["run-as"] = "root"

	if ctrls, ok := doc["ctrl-script"].([]any); ok {
		for _, item := range ctrls {
			if cm, ok := item.(map[string]any); ok {
				cm["run-as"] = "root"
			}
		}
	}
	out, err := json.MarshalIndent(doc, "", "    ")
	if err != nil {
		return nil, origRunAs, err
	}
	out = append(out, '\n')
	return out, origRunAs, nil
}

// ApplyNativeRoot enables or revokes native root execution for a DSM package.
func (m *Manager) ApplyNativeRoot(ctx context.Context, st *store.Store, req protocol.NativeRootActionRequest) (string, error) {
	if !IsValidPackageName(req.PackageName) {
		return "", fmt.Errorf("invalid package name: %q", req.PackageName)
	}
	if req.PackageName == SelfPackageName {
		return "", errors.New("SynoRootAuth 自身通过独立 systemd root 守护进程运行，无需修改自身 conf/privilege")
	}
	pkgDir := filepath.Join(m.PackagesRoot, req.PackageName)
	privPath := filepath.Join(pkgDir, "conf", "privilege")
	if _, err := os.Stat(pkgDir); err != nil {
		return "", fmt.Errorf("套件 %s 不存在", req.PackageName)
	}

	if req.Enable {
		orig, err := os.ReadFile(privPath)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("读取 conf/privilege 失败: %w", err)
		}
		if len(orig) > 0 {
			if err := st.SaveBackupIfAbsent(req.PackageName, orig); err != nil {
				return "", fmt.Errorf("备份原始 privilege 失败: %w", err)
			}
		}
		patched, origRunAs, err := PatchPrivilegeToRoot(orig)
		if err != nil {
			return "", err
		}
		if err := os.MkdirAll(filepath.Dir(privPath), 0o755); err != nil {
			return "", err
		}
		if err := writeFileAtomic(privPath, patched, 0o644); err != nil {
			return "", fmt.Errorf("写入 conf/privilege 失败: %w", err)
		}
		pol := &protocol.NativeRootPolicy{
			PackageName:   req.PackageName,
			Enabled:       true,
			AutoReapply:   req.AutoReapply,
			GrantedAt:     time.Now(),
			GrantedBy:     req.Operator,
			OriginalRunAs: origRunAs,
		}
		if err := st.SetNativeRoot(pol); err != nil {
			return "", err
		}
		detail := "已将 conf/privilege 切换为 run-as: root"
		if req.Restart {
			if out, err := m.RestartPackage(ctx, req.PackageName); err != nil {
				return detail + "；重启失败: " + err.Error(), err
			} else if out != "" {
				detail += " 并重启套件"
			}
		}
		return detail, nil
	}

	// Revoke native root
	var restoreData []byte
	if backup, err := st.ReadBackup(req.PackageName); err == nil && len(backup) > 0 {
		restoreData = backup
	} else {
		restoreData = []byte("{\n    \"defaults\": {\n        \"run-as\": \"package\"\n    }\n}\n")
	}
	if err := writeFileAtomic(privPath, restoreData, 0o644); err != nil {
		return "", fmt.Errorf("恢复 conf/privilege 失败: %w", err)
	}
	if err := st.DeleteNativeRoot(req.PackageName); err != nil {
		return "", err
	}
	detail := "已恢复 conf/privilege 为原始权限"
	if req.FixChown {
		if fixed := m.FixPackageOwnership(req.PackageName); fixed != "" {
			detail += "；" + fixed
		}
	}
	if req.Restart {
		if _, err := m.RestartPackage(ctx, req.PackageName); err != nil {
			return detail + "；重启失败: " + err.Error(), err
		}
		detail += " 并重启套件"
	}
	return detail, nil
}

// ReapplyIfDrifted checks if an auto_reapply package lost root privilege (e.g., after SPK upgrade) and restores it.
func (m *Manager) ReapplyIfDrifted(ctx context.Context, st *store.Store, pol *protocol.NativeRootPolicy) (bool, string, error) {
	if pol == nil || !pol.Enabled || !pol.AutoReapply {
		return false, "", nil
	}
	pkgDir := filepath.Join(m.PackagesRoot, pol.PackageName)
	if _, err := os.Stat(pkgDir); err != nil {
		return false, "", nil // package uninstalled
	}
	privPath := filepath.Join(pkgDir, "conf", "privilege")
	runAs, _ := InspectPrivilegeFile(privPath)
	if runAs == "root" {
		return false, "", nil
	}
	orig, _ := os.ReadFile(privPath)
	patched, _, err := PatchPrivilegeToRoot(orig)
	if err != nil {
		return false, "", err
	}
	if err := writeFileAtomic(privPath, patched, 0o644); err != nil {
		return false, "", err
	}
	pol.LastAutoReapplied = time.Now()
	_ = st.SetNativeRoot(pol)

	_, enabledErr := os.Stat(filepath.Join(pkgDir, "enabled"))
	if enabledErr == nil {
		if _, err := m.RestartPackage(ctx, pol.PackageName); err != nil {
			return true, "检测到套件升级重置权限，已重新写入 root，但重启失败: " + err.Error(), err
		}
		return true, "检测到套件升级重置权限，已自动重新授予 root 并重启套件", nil
	}
	return true, "检测到套件升级重置权限，已自动重新写入 root（套件当前未启用，未重启）", nil
}

func (m *Manager) IsPackageRunning(pkgName string, enabledFallback bool) bool {
	if m.DryRun {
		return enabledFallback
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	if m.SystemctlBin != "" {
		cmd := exec.CommandContext(ctx, m.SystemctlBin, "is-active", "--quiet", "pkgctl-"+pkgName+".service")
		if err := cmd.Run(); err == nil {
			return true
		}
	}
	if m.SynopkgBin != "" {
		cmd := exec.CommandContext(ctx, m.SynopkgBin, "status", pkgName)
		if err := cmd.Run(); err == nil {
			return true
		}
	}
	return false
}

func (m *Manager) RestartPackage(ctx context.Context, pkgName string) (string, error) {
	if !IsValidPackageName(pkgName) {
		return "", fmt.Errorf("invalid package name")
	}
	if m.DryRun {
		return "dry-run restart ok", nil
	}
	runCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	if m.SynopkgBin != "" {
		cmd := exec.CommandContext(runCtx, m.SynopkgBin, "restart", pkgName)
		out, err := cmd.CombinedOutput()
		if err == nil {
			return strings.TrimSpace(string(out)), nil
		}
		// Fallback to stop + start
		_ = exec.CommandContext(runCtx, m.SynopkgBin, "stop", pkgName).Run()
		out2, err2 := exec.CommandContext(runCtx, m.SynopkgBin, "start", pkgName).CombinedOutput()
		if err2 == nil {
			return strings.TrimSpace(string(out2)), nil
		}
		return strings.TrimSpace(string(out) + "\n" + string(out2)), fmt.Errorf("synopkg restart failed: %w", err2)
	}
	return "", errors.New("synopkg binary not found")
}

func (m *Manager) FixPackageOwnership(pkgName string) string {
	if m.DryRun {
		return "dry-run chown ok"
	}
	u, err := user.Lookup(pkgName)
	if err != nil {
		return ""
	}
	uid, err1 := strconv.Atoi(u.Uid)
	gid, err2 := strconv.Atoi(u.Gid)
	if err1 != nil || err2 != nil {
		return ""
	}
	fixed := 0
	for _, sub := range []string{"var", "tmp", "etc"} {
		linkPath := filepath.Join(m.PackagesRoot, pkgName, sub)
		realDir, err := filepath.EvalSymlinks(linkPath)
		if err != nil {
			continue
		}
		_ = filepath.WalkDir(realDir, func(path string, d os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return nil
			}
			_ = os.Lchown(path, uid, gid)
			return nil
		})
		fixed++
	}
	if fixed > 0 {
		return fmt.Sprintf("已将 var/tmp/etc 属主修复回 %s", pkgName)
	}
	return ""
}

func IsValidPackageName(name string) bool {
	if name == "" || len(name) > 128 || name == "." || name == ".." {
		return false
	}
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			continue
		}
		return false
	}
	return true
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	tmp := path + ".syno-root-tmp." + store.RandomHex(5)
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	_ = f.Sync()
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}
