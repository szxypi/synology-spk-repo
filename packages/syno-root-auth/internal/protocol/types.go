package protocol

import "time"

const (
	Version           = "1.0.1"
	DefaultAdminSock  = "/var/run/syno-root-auth/admin.sock"
	DefaultBrokerSock = "/var/run/syno-root-auth/broker.sock"
	DefaultStateDir   = "/var/lib/syno-root-auth"
	DefaultListenAddr = ":9880"
)

// CallerIdentity is verified by the Linux kernel via SO_PEERCRED + /proc.
type CallerIdentity struct {
	PID         int    `json:"pid"`
	UID         uint32 `json:"uid"`
	GID         uint32 `json:"gid"`
	Username    string `json:"username"`
	PackageName string `json:"package_name,omitempty"`
	ExePath     string `json:"exe_path,omitempty"`
	Cmdline     string `json:"cmdline,omitempty"`
}

// PackageInfo describes an installed DSM package and its privilege state.
type PackageInfo struct {
	Name              string `json:"name"`
	DisplayName       string `json:"display_name"`
	Version           string `json:"version"`
	Maintainer        string `json:"maintainer,omitempty"`
	Distributor       string `json:"distributor,omitempty"`
	Description       string `json:"description,omitempty"`
	IsOfficial        bool   `json:"is_official"`
	IsSelf            bool   `json:"is_self"`
	Enabled           bool   `json:"enabled"`
	Running           bool   `json:"running"`
	RunAs             string `json:"run_as"` // "root", "package", "mixed", "unknown"
	HasCtrlRoot       bool   `json:"has_ctrl_root"`
	ManagedRoot       bool   `json:"managed_root"`
	AutoReapply       bool   `json:"auto_reapply"`
	HasBackup         bool   `json:"has_backup"`
	IconBase64        string `json:"icon_base64,omitempty"`
	PrivilegePath     string `json:"privilege_path"`
	TargetPath        string `json:"target_path"`
	GrantedAt         string `json:"granted_at,omitempty"`
	GrantedBy         string `json:"granted_by,omitempty"`
	LastAutoReapplied string `json:"last_auto_reapplied,omitempty"`
	BrokerMode        string `json:"broker_mode,omitempty"` // "", "ask", "allow_prefixes", "allow_all", "deny"
}

// NativeRootPolicy records an admin-approved native root grant for a package.
type NativeRootPolicy struct {
	PackageName       string    `json:"package_name"`
	Enabled           bool      `json:"enabled"`
	AutoReapply       bool      `json:"auto_reapply"`
	GrantedAt         time.Time `json:"granted_at"`
	GrantedBy         string    `json:"granted_by"`
	LastAutoReapplied time.Time `json:"last_auto_reapplied,omitempty"`
	OriginalRunAs     string    `json:"original_run_as,omitempty"`
}

// BrokerPolicy controls what a package/caller may execute through broker.sock.
type BrokerPolicy struct {
	ID              string    `json:"id"`
	PackageName     string    `json:"package_name"` // primary identity, or "user:<name>"
	Mode            string    `json:"mode"`         // "ask", "allow_prefixes", "allow_all", "deny"
	AllowedCommands []string  `json:"allowed_commands,omitempty"`
	Note            string    `json:"note,omitempty"`
	ExpiresAt       *time.Time `json:"expires_at,omitempty"`
	UpdatedAt       time.Time `json:"updated_at"`
	UpdatedBy       string    `json:"updated_by,omitempty"`
}

// ScriptEntry represents a discovered or registered root script inside a package.
type ScriptEntry struct {
	ID          string    `json:"id"` // "<pkg>:<relpath>"
	PackageName string    `json:"package_name"`
	Name        string    `json:"name"`
	RelPath     string    `json:"rel_path"`
	AbsPath     string    `json:"abs_path"`
	Source      string    `json:"source"` // "manifest" or "heuristic"
	SHA256      string    `json:"sha256"`
	Size        int64     `json:"size"`
	Content     string    `json:"content,omitempty"`
	Approved    bool      `json:"approved"`
	PinnedHash  string    `json:"pinned_hash,omitempty"`
	HashChanged bool      `json:"hash_changed"`
	RunOnBoot   bool      `json:"run_on_boot"`
	LastRunAt   string    `json:"last_run_at,omitempty"`
	LastExit    *int      `json:"last_exit,omitempty"`
	LastOutput  string    `json:"last_output,omitempty"`
}

// ScriptPolicy persists approval and boot-run config for a script.
type ScriptPolicy struct {
	ID         string    `json:"id"`
	PackageName string   `json:"package_name"`
	RelPath    string    `json:"rel_path"`
	Approved   bool      `json:"approved"`
	PinnedHash string    `json:"pinned_hash"`
	RunOnBoot  bool      `json:"run_on_boot"`
	ApprovedBy string    `json:"approved_by,omitempty"`
	ApprovedAt time.Time `json:"approved_at,omitempty"`
	LastRunAt  time.Time `json:"last_run_at,omitempty"`
	LastExit   *int      `json:"last_exit,omitempty"`
	LastOutput string    `json:"last_output,omitempty"`
}

// CapabilityRule grants Linux file capabilities (setcap) to a package binary.
type CapabilityRule struct {
	ID          string    `json:"id"` // "<pkg>:<relpath>"
	PackageName string    `json:"package_name"`
	RelPath     string    `json:"rel_path"`
	AbsPath     string    `json:"abs_path"`
	Caps        string    `json:"caps"` // e.g. "cap_net_admin,cap_net_raw+ep"
	AutoReapply bool      `json:"auto_reapply"`
	CurrentCaps string    `json:"current_caps,omitempty"`
	Applied     bool      `json:"applied"`
	UpdatedAt   time.Time `json:"updated_at"`
	UpdatedBy   string    `json:"updated_by,omitempty"`
}

// PendingRequest represents a live Magisk-style interactive approval request from broker.sock.
type PendingRequest struct {
	ID          string         `json:"id"`
	Caller      CallerIdentity `json:"caller"`
	Command     string         `json:"command"`
	Args        []string       `json:"args,omitempty"`
	WorkDir     string         `json:"work_dir,omitempty"`
	Reason      string         `json:"reason,omitempty"`
	CreatedAt   time.Time      `json:"created_at"`
	ExpiresAt   time.Time      `json:"expires_at"`
	Status      string         `json:"status"` // "pending", "approved", "denied", "expired"
	Decision    string         `json:"decision,omitempty"`
	DecidedBy   string         `json:"decided_by,omitempty"`
}

// BrokerExecRequest is sent by a package/CLI over broker.sock.
type BrokerExecRequest struct {
	Command         string            `json:"command"`
	Args            []string          `json:"args,omitempty"`
	Stdin           string            `json:"stdin,omitempty"`
	Env             map[string]string `json:"env,omitempty"`
	WorkDir         string            `json:"work_dir,omitempty"`
	Reason          string            `json:"reason,omitempty"`
	TimeoutSec      int               `json:"timeout_sec,omitempty"`
	WaitApprovalSec int               `json:"wait_approval_sec,omitempty"`
}

// BrokerExecResponse is returned to the caller over broker.sock.
type BrokerExecResponse struct {
	Allowed    bool   `json:"allowed"`
	Status     string `json:"status"` // "executed", "denied", "pending_timeout", "locked", "error"
	RequestID  string `json:"request_id,omitempty"`
	ExitCode   int    `json:"exit_code"`
	Stdout     string `json:"stdout,omitempty"`
	Stderr     string `json:"stderr,omitempty"`
	DurationMs int64  `json:"duration_ms"`
	Message    string `json:"message,omitempty"`
}

// BrokerStatusResponse lets a client inspect its own verified identity and policy.
type BrokerStatusResponse struct {
	DaemonVersion string         `json:"daemon_version"`
	GlobalLocked  bool           `json:"global_locked"`
	Caller        CallerIdentity `json:"caller"`
	Policy        *BrokerPolicy  `json:"policy,omitempty"`
}

// ApproveDecisionRequest is sent from Web UI to resolve a PendingRequest.
type ApproveDecisionRequest struct {
	Action          string `json:"action"` // "allow_once", "allow_command", "allow_all", "deny", "deny_always"
	TTLMinutes      int    `json:"ttl_minutes,omitempty"`
	Note            string `json:"note,omitempty"`
	Operator        string `json:"operator,omitempty"`
}

// NativeRootActionRequest toggles native root on a DSM package.
type NativeRootActionRequest struct {
	PackageName string `json:"package_name"`
	Enable      bool   `json:"enable"`
	AutoReapply bool   `json:"auto_reapply"`
	Restart     bool   `json:"restart"`
	FixChown    bool   `json:"fix_chown"`
	Operator    string `json:"operator,omitempty"`
}

// ScriptRunRequest approves/runs/toggles boot for a package script.
type ScriptRunRequest struct {
	PackageName string `json:"package_name"`
	RelPath     string `json:"rel_path"`
	ExpectedSHA string `json:"expected_sha,omitempty"`
	ExecuteNow  bool   `json:"execute_now"`
	RunOnBoot   *bool  `json:"run_on_boot,omitempty"`
	Operator    string `json:"operator,omitempty"`
}

// CapabilityActionRequest applies or removes setcap on a package binary.
type CapabilityActionRequest struct {
	PackageName string `json:"package_name"`
	RelPath     string `json:"rel_path"`
	Caps        string `json:"caps"`
	AutoReapply bool   `json:"auto_reapply"`
	Remove      bool   `json:"remove"`
	Operator    string `json:"operator,omitempty"`
}

// AuditEvent records every security-relevant action.
type AuditEvent struct {
	ID         string         `json:"id"`
	Timestamp  time.Time      `json:"timestamp"`
	Category   string         `json:"category"` // "native_root", "broker", "script", "capability", "auth", "system"
	Action     string         `json:"action"`
	Actor      string         `json:"actor"`
	Target     string         `json:"target"`
	Command    string         `json:"command,omitempty"`
	Result     string         `json:"result"` // "allowed", "denied", "success", "error"
	Detail     string         `json:"detail,omitempty"`
	DurationMs int64          `json:"duration_ms,omitempty"`
	Caller     *CallerIdentity `json:"caller,omitempty"`
}

// DaemonStatus summarizes overall health and metrics.
type DaemonStatus struct {
	Connected       bool      `json:"connected"`
	Version         string    `json:"version"`
	PID             int       `json:"pid"`
	UID             int       `json:"uid"`
	StartedAt       time.Time `json:"started_at"`
	UptimeSec       int64     `json:"uptime_sec"`
	GlobalLocked    bool      `json:"global_locked"`
	DSMVersion      string    `json:"dsm_version"`
	Hostname        string    `json:"hostname"`
	BrokerSockPath  string    `json:"broker_sock_path"`
	AdminSockPath   string    `json:"admin_sock_path"`
	ManagedRootCnt  int       `json:"managed_root_count"`
	BrokerPolicyCnt int       `json:"broker_policy_count"`
	PendingCount    int       `json:"pending_count"`
	BootScriptCnt   int       `json:"boot_script_count"`
	CapRuleCnt      int       `json:"cap_rule_count"`
	WatchdogIntervalSec int   `json:"watchdog_interval_sec"`
}

// DSMAuthCheckRequest / Response lets serve verify DSM 'id' cookie via daemon.
type DSMAuthCheckRequest struct {
	CookieID   string `json:"cookie_id"`
	RemoteAddr string `json:"remote_addr"`
}

type DSMAuthCheckResponse struct {
	Authenticated bool   `json:"authenticated"`
	Username      string `json:"username,omitempty"`
	IsAdmin       bool   `json:"is_admin"`
	Reason        string `json:"reason,omitempty"`
}

// SettingsUpdateRequest updates global daemon settings.
type SettingsUpdateRequest struct {
	GlobalLocked        *bool `json:"global_locked,omitempty"`
	WatchdogIntervalSec *int  `json:"watchdog_interval_sec,omitempty"`
	DefaultWaitSec      *int  `json:"default_wait_sec,omitempty"`
	Operator            string `json:"operator,omitempty"`
}

// PackageManifest is an optional file a package can ship at target/conf/root-request.json.
type PackageManifest struct {
	Description    string                   `json:"description"`
	Scripts        []ManifestScript         `json:"scripts,omitempty"`
	Capabilities   []ManifestCapability     `json:"capabilities,omitempty"`
	BrokerCommands []string                 `json:"broker_commands,omitempty"`
}

type ManifestScript struct {
	Path      string `json:"path"`
	Name      string `json:"name"`
	RunOnBoot bool   `json:"run_on_boot"`
}

type ManifestCapability struct {
	Binary string `json:"binary"`
	Caps   string `json:"caps"`
}
