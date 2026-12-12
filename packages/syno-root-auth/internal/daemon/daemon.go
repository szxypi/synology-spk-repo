package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"syno-root-auth/internal/dsm"
	"syno-root-auth/internal/peercred"
	"syno-root-auth/internal/protocol"
	"syno-root-auth/internal/store"
)

type callerCtxKey struct{}

type Config struct {
	AdminSock      string
	BrokerSock     string
	AdminGroup     string
	AllowedAdminUIDs []uint32
	StateDir       string
	RunBootOnStart bool
	DSM            *dsm.Manager
}

type pendingDecision struct {
	Allowed bool
	Reason  string
}

type pendingEntry struct {
	Req        protocol.PendingRequest
	DecisionCh chan pendingDecision
}

type Daemon struct {
	cfg        Config
	store      *store.Store
	dsm        *dsm.Manager
	startedAt  time.Time

	adminLn    net.Listener
	brokerLn   net.Listener
	adminSrv   *http.Server
	brokerSrv  *http.Server

	pendingMu  sync.Mutex
	pending    map[string]*pendingEntry

	stopCh     chan struct{}
	stopOnce   sync.Once
}

func New(cfg Config) (*Daemon, error) {
	if cfg.StateDir == "" {
		cfg.StateDir = protocol.DefaultStateDir
	}
	if cfg.AdminSock == "" {
		cfg.AdminSock = protocol.DefaultAdminSock
	}
	if cfg.BrokerSock == "" {
		cfg.BrokerSock = protocol.DefaultBrokerSock
	}
	if cfg.DSM == nil {
		cfg.DSM = dsm.NewManager()
	}
	st, err := store.New(cfg.StateDir)
	if err != nil {
		return nil, err
	}
	return &Daemon{
		cfg:       cfg,
		store:     st,
		dsm:       cfg.DSM,
		startedAt: time.Now(),
		pending:   make(map[string]*pendingEntry),
		stopCh:    make(chan struct{}),
	}, nil
}

func (d *Daemon) Start(ctx context.Context) error {
	if err := d.prepareSocketDir(d.cfg.AdminSock); err != nil {
		return err
	}
	if err := d.prepareSocketDir(d.cfg.BrokerSock); err != nil {
		return err
	}
	_ = os.Remove(d.cfg.AdminSock)
	_ = os.Remove(d.cfg.BrokerSock)

	adminLn, err := net.Listen("unix", d.cfg.AdminSock)
	if err != nil {
		return fmt.Errorf("listen admin sock %s: %w", d.cfg.AdminSock, err)
	}
	if err := d.configureAdminSockPermissions(d.cfg.AdminSock); err != nil {
		adminLn.Close()
		return err
	}
	d.adminLn = adminLn

	brokerLn, err := net.Listen("unix", d.cfg.BrokerSock)
	if err != nil {
		adminLn.Close()
		return fmt.Errorf("listen broker sock %s: %w", d.cfg.BrokerSock, err)
	}
	if err := os.Chmod(d.cfg.BrokerSock, 0o666); err != nil {
		adminLn.Close()
		brokerLn.Close()
		return fmt.Errorf("chmod broker sock: %w", err)
	}
	d.brokerLn = brokerLn

	d.adminSrv = &http.Server{
		Handler:     d.adminRoutes(),
		ConnContext: d.attachCallerContext,
		ReadHeaderTimeout: 10 * time.Second,
	}
	d.brokerSrv = &http.Server{
		Handler:     d.brokerRoutes(),
		ConnContext: d.attachCallerContext,
		ReadHeaderTimeout: 10 * time.Second,
	}

	d.store.Audit().Append(protocol.AuditEvent{
		Category: "system",
		Action:   "daemon_start",
		Actor:    "system",
		Target:   "syno-root-authd",
		Result:   "success",
		Detail:   fmt.Sprintf("version=%s pid=%d uid=%d", protocol.Version, os.Getpid(), os.Getuid()),
	})

	if d.cfg.RunBootOnStart {
		go d.runBootTasks(ctx)
	}
	go d.watchdogLoop(ctx)

	errCh := make(chan error, 2)
	go func() {
		if err := d.adminSrv.Serve(d.adminLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- fmt.Errorf("admin server: %w", err)
		}
	}()
	go func() {
		if err := d.brokerSrv.Serve(d.brokerLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- fmt.Errorf("broker server: %w", err)
		}
	}()

	select {
	case <-ctx.Done():
		d.Shutdown()
		return nil
	case <-d.stopCh:
		d.Shutdown()
		return nil
	case err := <-errCh:
		d.Shutdown()
		return err
	}
}

func (d *Daemon) Shutdown() {
	d.stopOnce.Do(func() {
		close(d.stopCh)
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if d.adminSrv != nil {
			_ = d.adminSrv.Shutdown(shutCtx)
		}
		if d.brokerSrv != nil {
			_ = d.brokerSrv.Shutdown(shutCtx)
		}
		_ = os.Remove(d.cfg.AdminSock)
		_ = os.Remove(d.cfg.BrokerSock)
	})
}

func (d *Daemon) prepareSocketDir(sockPath string) error {
	dir := filepath.Dir(sockPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("mkdir %s: %w", dir, err)
	}
	return nil
}

func (d *Daemon) configureAdminSockPermissions(sockPath string) error {
	if d.cfg.AdminGroup != "" {
		if grp, err := user.LookupGroup(d.cfg.AdminGroup); err == nil {
			if gid, err := strconv.Atoi(grp.Gid); err == nil {
				_ = os.Chown(sockPath, 0, gid)
			}
		}
	}
	return os.Chmod(sockPath, 0o660)
}

func (d *Daemon) attachCallerContext(ctx context.Context, c net.Conn) context.Context {
	id, err := peercred.FromConn(c, d.dsm.PackagesRoot)
	if err != nil {
		id = protocol.CallerIdentity{Username: "unknown", PackageName: "unknown"}
	}
	return context.WithValue(ctx, callerCtxKey{}, id)
}

func callerFromContext(ctx context.Context) protocol.CallerIdentity {
	if v, ok := ctx.Value(callerCtxKey{}).(protocol.CallerIdentity); ok {
		return v
	}
	return protocol.CallerIdentity{Username: "unknown", PackageName: "unknown"}
}

func (d *Daemon) isAuthorizedAdminPeer(caller protocol.CallerIdentity) bool {
	if caller.UID == 0 || caller.UID == uint32(os.Getuid()) {
		return true
	}
	for _, uid := range d.cfg.AllowedAdminUIDs {
		if caller.UID == uid {
			return true
		}
	}
	if d.cfg.AdminGroup != "" {
		if u, err := user.Lookup(d.cfg.AdminGroup); err == nil {
			if uid, err := strconv.ParseUint(u.Uid, 10, 32); err == nil && caller.UID == uint32(uid) {
				return true
			}
		}
		if caller.Username == d.cfg.AdminGroup {
			return true
		}
	}
	return false
}

func (d *Daemon) runBootTasks(ctx context.Context) {
	// Give DSM a moment if started very early in boot
	d.runWatchdogOnce(ctx)
	d.dsm.RunBootScripts(ctx, d.store)
}

func (d *Daemon) watchdogLoop(ctx context.Context) {
	for {
		interval := d.store.WatchdogInterval()
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-d.stopCh:
			timer.Stop()
			return
		case <-timer.C:
			d.runWatchdogOnce(ctx)
			d.cleanupExpiredPending()
		}
	}
}

func (d *Daemon) runWatchdogOnce(ctx context.Context) {
	for _, pol := range d.store.ListNativeRoot() {
		changed, detail, err := d.dsm.ReapplyIfDrifted(ctx, d.store, pol)
		if changed {
			res := "success"
			if err != nil {
				res = "error"
			}
			d.store.Audit().Append(protocol.AuditEvent{
				Category: "native_root",
				Action:   "auto_reapply",
				Actor:    "system:watchdog",
				Target:   pol.PackageName,
				Result:   res,
				Detail:   detail,
			})
		}
	}
	d.dsm.ReapplyCapabilities(ctx, d.store)
}

func (d *Daemon) cleanupExpiredPending() {
	now := time.Now()
	d.pendingMu.Lock()
	defer d.pendingMu.Unlock()
	for id, entry := range d.pending {
		if entry.Req.Status == "pending" && now.After(entry.Req.ExpiresAt) {
			entry.Req.Status = "expired"
		}
		if now.Sub(entry.Req.CreatedAt) > 15*time.Minute {
			delete(d.pending, id)
		}
	}
}

// ---------------- Admin Socket Routes ----------------

func (d *Daemon) adminRoutes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /admin/status", d.handleAdminStatus)
	mux.HandleFunc("POST /admin/settings", d.handleAdminSettings)
	mux.HandleFunc("POST /admin/dsm-auth", d.handleAdminDSMAuth)
	mux.HandleFunc("GET /admin/packages", d.handleAdminPackages)
	mux.HandleFunc("POST /admin/packages/native-root", d.handleAdminNativeRoot)
	mux.HandleFunc("POST /admin/packages/reconcile", d.handleAdminReconcile)
	mux.HandleFunc("GET /admin/packages/binaries", d.handleAdminPackageBinaries)
	mux.HandleFunc("GET /admin/policies", d.handleAdminListPolicies)
	mux.HandleFunc("POST /admin/policies", d.handleAdminUpsertPolicy)
	mux.HandleFunc("DELETE /admin/policies/{pkg}", d.handleAdminDeletePolicy)
	mux.HandleFunc("GET /admin/pending", d.handleAdminListPending)
	mux.HandleFunc("POST /admin/pending/{id}/decide", d.handleAdminDecidePending)
	mux.HandleFunc("GET /admin/scripts", d.handleAdminListScripts)
	mux.HandleFunc("POST /admin/scripts/run", d.handleAdminRunScript)
	mux.HandleFunc("GET /admin/capabilities", d.handleAdminListCapabilities)
	mux.HandleFunc("POST /admin/capabilities", d.handleAdminApplyCapability)
	mux.HandleFunc("GET /admin/audit", d.handleAdminAudit)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		caller := callerFromContext(r.Context())
		if !d.isAuthorizedAdminPeer(caller) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "unauthorized admin peer"})
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func (d *Daemon) handleAdminStatus(w http.ResponseWriter, r *http.Request) {
	snap := d.store.Snapshot()
	host, _ := os.Hostname()
	bootCnt := 0
	for _, sp := range snap.ScriptPolicies {
		if sp.Approved && sp.RunOnBoot {
			bootCnt++
		}
	}
	d.pendingMu.Lock()
	pendingCnt := 0
	for _, p := range d.pending {
		if p.Req.Status == "pending" && time.Now().Before(p.Req.ExpiresAt) {
			pendingCnt++
		}
	}
	d.pendingMu.Unlock()

	writeJSON(w, http.StatusOK, protocol.DaemonStatus{
		Connected:           true,
		Version:             protocol.Version,
		PID:                 os.Getpid(),
		UID:                 os.Getuid(),
		StartedAt:           d.startedAt,
		UptimeSec:           int64(time.Since(d.startedAt).Seconds()),
		GlobalLocked:        snap.GlobalLocked,
		DSMVersion:          d.dsm.DSMVersion(),
		Hostname:            host,
		BrokerSockPath:      d.cfg.BrokerSock,
		AdminSockPath:       d.cfg.AdminSock,
		ManagedRootCnt:      len(snap.NativeRoot),
		BrokerPolicyCnt:     len(snap.BrokerPolicies),
		PendingCount:        pendingCnt,
		BootScriptCnt:       bootCnt,
		CapRuleCnt:          len(snap.CapabilityRules),
		WatchdogIntervalSec: snap.WatchdogIntervalSec,
	})
}

func (d *Daemon) handleAdminSettings(w http.ResponseWriter, r *http.Request) {
	var req protocol.SettingsUpdateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	st, err := d.store.UpdateSettings(req)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	d.store.Audit().Append(protocol.AuditEvent{
		Category: "system",
		Action:   "update_settings",
		Actor:    fallbackActor(req.Operator),
		Target:   "daemon",
		Result:   "success",
		Detail:   fmt.Sprintf("global_locked=%v watchdog=%ds", st.GlobalLocked, st.WatchdogIntervalSec),
	})
	writeJSON(w, http.StatusOK, st)
}

func (d *Daemon) handleAdminDSMAuth(w http.ResponseWriter, r *http.Request) {
	var req protocol.DSMAuthCheckRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	res := d.dsm.VerifyDSMAuthCookie(r.Context(), req.CookieID, req.RemoteAddr)
	writeJSON(w, http.StatusOK, res)
}

func (d *Daemon) handleAdminPackages(w http.ResponseWriter, r *http.Request) {
	pkgs, err := d.dsm.ListPackages(d.store)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"packages": pkgs})
}

func (d *Daemon) handleAdminNativeRoot(w http.ResponseWriter, r *http.Request) {
	var req protocol.NativeRootActionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	start := time.Now()
	detail, err := d.dsm.ApplyNativeRoot(r.Context(), d.store, req)
	action := "revoke_root"
	if req.Enable {
		action = "grant_root"
	}
	res := "success"
	if err != nil {
		res = "error"
	}
	d.store.Audit().Append(protocol.AuditEvent{
		Category:   "native_root",
		Action:     action,
		Actor:      fallbackActor(req.Operator),
		Target:     req.PackageName,
		Result:     res,
		Detail:     detail,
		DurationMs: time.Since(start).Milliseconds(),
	})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error(), "detail": detail})
		return
	}
	pkg, _ := d.dsm.InspectPackage(req.PackageName, d.store)
	writeJSON(w, http.StatusOK, map[string]any{"detail": detail, "package": pkg})
}

func (d *Daemon) handleAdminReconcile(w http.ResponseWriter, r *http.Request) {
	d.runWatchdogOnce(r.Context())
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (d *Daemon) handleAdminPackageBinaries(w http.ResponseWriter, r *http.Request) {
	pkg := r.URL.Query().Get("package")
	bins := d.dsm.ListPackageBinaries(pkg)
	writeJSON(w, http.StatusOK, map[string]any{"binaries": bins})
}

func (d *Daemon) handleAdminListPolicies(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"policies": d.store.ListBrokerPolicies()})
}

func (d *Daemon) handleAdminUpsertPolicy(w http.ResponseWriter, r *http.Request) {
	var p protocol.BrokerPolicy
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	p.PackageName = strings.TrimSpace(p.PackageName)
	if p.PackageName == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "package_name 不能为空"})
		return
	}
	switch p.Mode {
	case "ask", "allow_prefixes", "allow_all", "deny":
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "无效的策略模式: " + p.Mode})
		return
	}
	if err := d.store.UpsertBrokerPolicy(&p); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	d.store.Audit().Append(protocol.AuditEvent{
		Category: "broker",
		Action:   "upsert_policy",
		Actor:    fallbackActor(p.UpdatedBy),
		Target:   p.PackageName,
		Result:   "success",
		Detail:   fmt.Sprintf("mode=%s allowed=%d", p.Mode, len(p.AllowedCommands)),
	})
	writeJSON(w, http.StatusOK, p)
}

func (d *Daemon) handleAdminDeletePolicy(w http.ResponseWriter, r *http.Request) {
	pkg := r.PathValue("pkg")
	operator := r.URL.Query().Get("operator")
	if err := d.store.DeleteBrokerPolicy(pkg); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	d.store.Audit().Append(protocol.AuditEvent{
		Category: "broker",
		Action:   "delete_policy",
		Actor:    fallbackActor(operator),
		Target:   pkg,
		Result:   "success",
	})
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func (d *Daemon) handleAdminListPending(w http.ResponseWriter, r *http.Request) {
	d.cleanupExpiredPending()
	d.pendingMu.Lock()
	list := make([]protocol.PendingRequest, 0, len(d.pending))
	for _, e := range d.pending {
		list = append(list, e.Req)
	}
	d.pendingMu.Unlock()
	sort.Slice(list, func(i, j int) bool { return list[i].CreatedAt.After(list[j].CreatedAt) })
	writeJSON(w, http.StatusOK, map[string]any{"pending": list})
}

func (d *Daemon) handleAdminDecidePending(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var dec protocol.ApproveDecisionRequest
	if err := json.NewDecoder(r.Body).Decode(&dec); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	d.pendingMu.Lock()
	entry, ok := d.pending[id]
	if !ok {
		d.pendingMu.Unlock()
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "待审批请求不存在或已过期"})
		return
	}
	if entry.Req.Status != "pending" {
		d.pendingMu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]string{"error": "该请求已被处理: " + entry.Req.Status})
		return
	}

	var allowed bool
	switch dec.Action {
	case "allow_once", "allow_command", "allow_all":
		allowed = true
		entry.Req.Status = "approved"
	case "deny", "deny_always":
		allowed = false
		entry.Req.Status = "denied"
	default:
		d.pendingMu.Unlock()
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "无效的审批动作: " + dec.Action})
		return
	}
	entry.Req.Decision = dec.Action
	entry.Req.DecidedBy = fallbackActor(dec.Operator)
	reqCopy := entry.Req
	ch := entry.DecisionCh
	d.pendingMu.Unlock()

	// Persist durable policy if requested
	target := reqCopy.Caller.PackageName
	var expiresAt *time.Time
	if dec.TTLMinutes > 0 {
		t := time.Now().Add(time.Duration(dec.TTLMinutes) * time.Minute)
		expiresAt = &t
	}
	switch dec.Action {
	case "allow_command":
		existing := d.store.GetBrokerPolicy(target)
		if existing == nil {
			existing = &protocol.BrokerPolicy{PackageName: target, Mode: "allow_prefixes"}
		}
		if existing.Mode != "allow_all" {
			existing.Mode = "allow_prefixes"
		}
		existing.AllowedCommands = append(existing.AllowedCommands, reqCopy.Command)
		existing.UpdatedBy = reqCopy.DecidedBy
		if expiresAt != nil {
			existing.ExpiresAt = expiresAt
		}
		if dec.Note != "" {
			existing.Note = dec.Note
		}
		_ = d.store.UpsertBrokerPolicy(existing)
	case "allow_all":
		_ = d.store.UpsertBrokerPolicy(&protocol.BrokerPolicy{
			PackageName: target,
			Mode:        "allow_all",
			Note:        dec.Note,
			ExpiresAt:   expiresAt,
			UpdatedBy:   reqCopy.DecidedBy,
		})
	case "deny_always":
		_ = d.store.UpsertBrokerPolicy(&protocol.BrokerPolicy{
			PackageName: target,
			Mode:        "deny",
			Note:        dec.Note,
			UpdatedBy:   reqCopy.DecidedBy,
		})
	}

	select {
	case ch <- pendingDecision{Allowed: allowed, Reason: dec.Action}:
	default:
	}

	d.store.Audit().Append(protocol.AuditEvent{
		Category: "broker",
		Action:   "approve_decision:" + dec.Action,
		Actor:    reqCopy.DecidedBy,
		Target:   target,
		Command:  formatCmd(reqCopy.Command, reqCopy.Args),
		Result:   reqCopy.Status,
		Detail:   reqCopy.Reason,
		Caller:   &reqCopy.Caller,
	})
	writeJSON(w, http.StatusOK, reqCopy)
}

func (d *Daemon) handleAdminListScripts(w http.ResponseWriter, r *http.Request) {
	includeContent := r.URL.Query().Get("content") == "1" || r.URL.Query().Get("content") == "true"
	scripts, err := d.dsm.DiscoverScripts(d.store, includeContent)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"scripts": scripts})
}

func (d *Daemon) handleAdminRunScript(w http.ResponseWriter, r *http.Request) {
	var req protocol.ScriptRunRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	start := time.Now()
	se, output, exitCode, err := d.dsm.RunScript(r.Context(), d.store, req)
	action := "approve_script"
	if req.ExecuteNow {
		action = "run_script"
	}
	res := "success"
	detail := fmt.Sprintf("exit=%d run_on_boot=%v", exitCode, se.RunOnBoot)
	if err != nil {
		res = "error"
		detail = err.Error()
	}
	d.store.Audit().Append(protocol.AuditEvent{
		Category:   "script",
		Action:     action,
		Actor:      fallbackActor(req.Operator),
		Target:     req.PackageName + ":" + req.RelPath,
		Result:     res,
		Detail:     detail,
		DurationMs: time.Since(start).Milliseconds(),
	})
	if err != nil && !req.ExecuteNow {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	errMsg := ""
	if err != nil {
		errMsg = err.Error()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"script":    se,
		"output":    output,
		"exit_code": exitCode,
		"error":     errMsg,
	})
}

func (d *Daemon) handleAdminListCapabilities(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"capabilities": d.dsm.ListCapabilities(d.store)})
}

func (d *Daemon) handleAdminApplyCapability(w http.ResponseWriter, r *http.Request) {
	var req protocol.CapabilityActionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	rule, err := d.dsm.ApplyCapability(r.Context(), d.store, req)
	action := "grant_cap"
	if req.Remove {
		action = "revoke_cap"
	}
	res := "success"
	detail := req.Caps
	if err != nil {
		res = "error"
		detail = err.Error()
	}
	d.store.Audit().Append(protocol.AuditEvent{
		Category: "capability",
		Action:   action,
		Actor:    fallbackActor(req.Operator),
		Target:   req.PackageName + ":" + req.RelPath,
		Result:   res,
		Detail:   detail,
	})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, rule)
}

func (d *Daemon) handleAdminAudit(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	category := r.URL.Query().Get("category")
	target := r.URL.Query().Get("target")
	events := d.store.Audit().Query(limit, category, target)
	writeJSON(w, http.StatusOK, map[string]any{"events": events})
}

// ---------------- Broker Socket Routes (for all DSM packages) ----------------

func (d *Daemon) brokerRoutes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/status", d.handleBrokerStatus)
	mux.HandleFunc("POST /v1/exec", d.handleBrokerExec)
	return mux
}

func (d *Daemon) handleBrokerStatus(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	pol := d.store.GetBrokerPolicy(caller.PackageName)
	writeJSON(w, http.StatusOK, protocol.BrokerStatusResponse{
		DaemonVersion: protocol.Version,
		GlobalLocked:  d.store.IsGlobalLocked(),
		Caller:        caller,
		Policy:        pol,
	})
}

func (d *Daemon) handleBrokerExec(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	var req protocol.BrokerExecRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2*1024*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, protocol.BrokerExecResponse{
			Status: "error", Message: "invalid json: " + err.Error(),
		})
		return
	}
	req.Command = strings.TrimSpace(req.Command)
	if req.Command == "" {
		writeJSON(w, http.StatusBadRequest, protocol.BrokerExecResponse{
			Status: "error", Message: "command is required",
		})
		return
	}

	resolvedCmd, err := resolveExecutable(req.Command)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, protocol.BrokerExecResponse{
			Status: "error", Message: err.Error(),
		})
		return
	}

	if d.store.IsGlobalLocked() {
		d.store.Audit().Append(protocol.AuditEvent{
			Category: "broker",
			Action:   "exec",
			Actor:    caller.PackageName,
			Target:   caller.PackageName,
			Command:  formatCmd(resolvedCmd, req.Args),
			Result:   "denied",
			Detail:   "全局熔断锁已开启",
			Caller:   &caller,
		})
		writeJSON(w, http.StatusForbidden, protocol.BrokerExecResponse{
			Allowed: false, Status: "locked", Message: "SynoRootAuth 全局熔断锁已开启，拒绝所有提权请求",
		})
		return
	}

	decision, polReason := d.evaluateBrokerPolicy(caller, resolvedCmd)
	switch decision {
	case "deny":
		d.store.Audit().Append(protocol.AuditEvent{
			Category: "broker",
			Action:   "exec",
			Actor:    caller.PackageName,
			Target:   caller.PackageName,
			Command:  formatCmd(resolvedCmd, req.Args),
			Result:   "denied",
			Detail:   polReason,
			Caller:   &caller,
		})
		writeJSON(w, http.StatusForbidden, protocol.BrokerExecResponse{
			Allowed: false, Status: "denied", Message: polReason,
		})
		return
	case "allow":
		d.executeAndRespond(w, r.Context(), caller, resolvedCmd, req, polReason)
		return
	case "ask":
		waitSec := req.WaitApprovalSec
		if waitSec <= 0 {
			waitSec = d.store.Snapshot().DefaultWaitSec
		}
		if waitSec > 180 {
			waitSec = 180
		}
		entry := d.enqueuePending(caller, resolvedCmd, req, time.Duration(waitSec)*time.Second)
		timer := time.NewTimer(time.Duration(waitSec) * time.Second)
		defer timer.Stop()

		select {
		case dec := <-entry.DecisionCh:
			if !dec.Allowed {
				writeJSON(w, http.StatusForbidden, protocol.BrokerExecResponse{
					Allowed: false, Status: "denied", RequestID: entry.Req.ID, Message: "管理员已拒绝此次提权请求",
				})
				return
			}
			d.executeAndRespond(w, r.Context(), caller, resolvedCmd, req, "approved:"+dec.Reason)
			return
		case <-timer.C:
			d.markPendingExpired(entry.Req.ID)
			d.store.Audit().Append(protocol.AuditEvent{
				Category: "broker",
				Action:   "exec",
				Actor:    caller.PackageName,
				Target:   caller.PackageName,
				Command:  formatCmd(resolvedCmd, req.Args),
				Result:   "denied",
				Detail:   "等待管理员审批超时",
				Caller:   &caller,
			})
			writeJSON(w, http.StatusAccepted, protocol.BrokerExecResponse{
				Allowed: false, Status: "pending_timeout", RequestID: entry.Req.ID,
				Message: fmt.Sprintf("等待管理员在 SynoRootAuth Web 面板审批超时（请求 ID: %s）", entry.Req.ID),
			})
			return
		case <-r.Context().Done():
			d.markPendingExpired(entry.Req.ID)
			return
		}
	}
}

func (d *Daemon) evaluateBrokerPolicy(caller protocol.CallerIdentity, resolvedCmd string) (string, string) {
	// Root caller itself is allowed unless explicitly denied
	pol := d.store.GetBrokerPolicy(caller.PackageName)
	if pol == nil {
		if caller.UID == 0 {
			return "allow", "caller is uid 0"
		}
		return "ask", "no matching broker policy"
	}
	if pol.ExpiresAt != nil && time.Now().After(*pol.ExpiresAt) {
		return "ask", "policy expired"
	}
	switch pol.Mode {
	case "deny":
		return "deny", "策略禁止该套件发起 Root 请求"
	case "allow_all":
		return "allow", "policy:allow_all"
	case "allow_prefixes":
		for _, allowed := range pol.AllowedCommands {
			allowed = strings.TrimSpace(allowed)
			if allowed == "" {
				continue
			}
			if allowed == "*" {
				return "allow", "policy:wildcard"
			}
			if allowed == resolvedCmd {
				return "allow", "policy:allow_command"
			}
			if filepath.Clean(allowed) == resolvedCmd {
				return "allow", "policy:allow_command"
			}
		}
		return "ask", "command not in allow_prefixes whitelist"
	default:
		return "ask", "policy:ask"
	}
}

func (d *Daemon) enqueuePending(caller protocol.CallerIdentity, resolvedCmd string, req protocol.BrokerExecRequest, ttl time.Duration) *pendingEntry {
	now := time.Now()
	id := "req-" + store.RandomHex(6)
	entry := &pendingEntry{
		Req: protocol.PendingRequest{
			ID:        id,
			Caller:    caller,
			Command:   resolvedCmd,
			Args:      req.Args,
			WorkDir:   req.WorkDir,
			Reason:    req.Reason,
			CreatedAt: now,
			ExpiresAt: now.Add(ttl),
			Status:    "pending",
		},
		DecisionCh: make(chan pendingDecision, 1),
	}
	d.pendingMu.Lock()
	d.pending[id] = entry
	d.pendingMu.Unlock()
	log.Printf("[broker] pending approval %s from %s (uid=%d pid=%d): %s", id, caller.PackageName, caller.UID, caller.PID, formatCmd(resolvedCmd, req.Args))
	return entry
}

func (d *Daemon) markPendingExpired(id string) {
	d.pendingMu.Lock()
	defer d.pendingMu.Unlock()
	if e, ok := d.pending[id]; ok && e.Req.Status == "pending" {
		e.Req.Status = "expired"
	}
}

func (d *Daemon) executeAndRespond(w http.ResponseWriter, ctx context.Context, caller protocol.CallerIdentity, resolvedCmd string, req protocol.BrokerExecRequest, policyNote string) {
	timeoutSec := req.TimeoutSec
	if timeoutSec <= 0 {
		timeoutSec = 30
	}
	if timeoutSec > 600 {
		timeoutSec = 600
	}
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second)
	defer cancel()

	start := time.Now()
	cmd := exec.CommandContext(runCtx, resolvedCmd, req.Args...)
	if req.WorkDir != "" {
		cmd.Dir = req.WorkDir
	}
	// Clean baseline environment plus requested vars (filtering dangerous LD_PRELOAD/LD_LIBRARY_PATH)
	env := []string{
		"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
		"HOME=/root",
		"SYNO_ROOT_CALLER_PKG=" + caller.PackageName,
		"SYNO_ROOT_CALLER_UID=" + strconv.FormatUint(uint64(caller.UID), 10),
	}
	for k, v := range req.Env {
		ku := strings.ToUpper(k)
		if strings.HasPrefix(ku, "LD_") || ku == "PATH" || ku == "IFS" || ku == "ENV" || ku == "BASH_ENV" {
			continue
		}
		env = append(env, k+"="+v)
	}
	cmd.Env = env
	if req.Stdin != "" {
		cmd.Stdin = strings.NewReader(req.Stdin)
	}

	var stdout, stderr limitedBuffer
	stdout.limit = 512 * 1024
	stderr.limit = 256 * 1024
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	durMs := time.Since(start).Milliseconds()
	exitCode := 0
	if err != nil {
		exitCode = 1
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			exitCode = exitErr.ExitCode()
		}
	}

	auditRes := "allowed"
	if err != nil {
		auditRes = fmt.Sprintf("exit:%d", exitCode)
	}
	d.store.Audit().Append(protocol.AuditEvent{
		Category:   "broker",
		Action:     "exec",
		Actor:      caller.PackageName,
		Target:     caller.PackageName,
		Command:    formatCmd(resolvedCmd, req.Args),
		Result:     auditRes,
		Detail:     policyNote,
		DurationMs: durMs,
		Caller:     &caller,
	})

	writeJSON(w, http.StatusOK, protocol.BrokerExecResponse{
		Allowed:    true,
		Status:     "executed",
		ExitCode:   exitCode,
		Stdout:     stdout.String(),
		Stderr:     stderr.String(),
		DurationMs: durMs,
	})
}

func resolveExecutable(cmd string) (string, error) {
	if strings.ContainsAny(cmd, "\x00\n\r") {
		return "", errors.New("invalid characters in command")
	}
	var path string
	if filepath.IsAbs(cmd) {
		path = filepath.Clean(cmd)
	} else {
		p, err := exec.LookPath(cmd)
		if err != nil {
			return "", fmt.Errorf("未找到可执行文件 %q: %w", cmd, err)
		}
		path = filepath.Clean(p)
	}
	// Verify the target exists and is a regular file (following symlinks via os.Stat),
	// while preserving the cleaned path (e.g. /bin/echo) so multi-call binaries like
	// busybox/kmod receive the expected argv[0] and distinct applets don't alias in whitelists.
	fi, err := os.Stat(path)
	if err != nil || fi.IsDir() {
		return "", fmt.Errorf("无效的可执行文件路径: %s", path)
	}
	return path, nil
}

type limitedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	rem := b.limit - b.buf.Len()
	if rem > 0 {
		if len(p) <= rem {
			b.buf.Write(p)
		} else {
			b.buf.Write(p[:rem])
			b.truncated = true
		}
	} else {
		b.truncated = true
	}
	return len(p), nil
}

func (b *limitedBuffer) String() string {
	s := b.buf.String()
	if b.truncated {
		s += "\n... [output truncated]"
	}
	return s
}

func formatCmd(cmd string, args []string) string {
	if len(args) == 0 {
		return cmd
	}
	return cmd + " " + strings.Join(args, " ")
}

func fallbackActor(s string) string {
	if strings.TrimSpace(s) == "" {
		return "admin"
	}
	return s
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
