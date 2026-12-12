(() => {
  const state = {
    csrfToken: "",
    auth: null,
    status: null,
    packages: [],
    policies: [],
    pending: [],
    scripts: [],
    capabilities: [],
    audit: [],
    pkgFilter: "thirdparty",
    pkgSearch: "",
    auditCat: "",
    auditSearch: "",
    activeTab: "packages",
    pollTimer: null,
  };

  const $ = (sel) => document.querySelector(sel);
  const $$ = (sel) => Array.from(document.querySelectorAll(sel));

  function esc(str) {
    return String(str ?? "")
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;");
  }

  function toast(msg, type = "ok") {
    const el = document.createElement("div");
    el.className = `toast ${type}`;
    el.textContent = msg;
    $("#toast-container").appendChild(el);
    setTimeout(() => el.remove(), 3800);
  }

  async function api(url, opts = {}) {
    // Use relative URL so requests work identically both at root (:9880) and
    // inside DSM desktop iframe (/webman/3rdparty/SynoRootAuth/index.cgi/).
    const resolvedUrl = url.startsWith("/") ? "." + url : url;
    const headers = Object.assign({}, opts.headers || {});
    if (opts.body !== undefined) {
      headers["Content-Type"] = "application/json";
    }
    if (opts.method && opts.method !== "GET" && state.csrfToken) {
      headers["X-SynoRoot-CSRF"] = state.csrfToken;
    }
    const resp = await fetch(resolvedUrl, {
      credentials: "same-origin",
      ...opts,
      headers,
      body: opts.body !== undefined ? JSON.stringify(opts.body) : undefined,
    });
    const data = await resp.json().catch(() => ({}));
    if (!resp.ok) {
      if (resp.status === 401 && url !== "/api/auth/login") {
        showAuthScreen();
      }
      throw new Error(data.error || `请求失败 (${resp.status})`);
    }
    return data;
  }

  // ---------------- Modal Helper ----------------
  function openModal(title, bodyHTML, footerButtons = []) {
    $("#modal-title").textContent = title;
    $("#modal-body").innerHTML = bodyHTML;
    const footer = $("#modal-footer");
    footer.innerHTML = "";
    footerButtons.forEach((btn) => {
      const b = document.createElement("button");
      b.className = `btn ${btn.cls || "btn-secondary"}`;
      b.textContent = btn.label;
      b.onclick = async () => {
        if (btn.onClick) {
          b.disabled = true;
          try {
            await btn.onClick();
          } finally {
            b.disabled = false;
          }
        } else {
          closeModal();
        }
      };
      footer.appendChild(b);
    });
    $("#modal-backdrop").classList.remove("hidden");
  }

  function closeModal() {
    $("#modal-backdrop").classList.add("hidden");
  }

  $("#modal-close").onclick = closeModal;
  $("#modal-backdrop").onclick = (e) => {
    if (e.target === $("#modal-backdrop")) closeModal();
  };

  // ---------------- Auth Lifecycle ----------------
  async function checkAuth() {
    const info = await api("/api/auth/status");
    state.auth = info;
    if (info.authenticated) {
      state.csrfToken = info.csrf_token || "";
      $("#auth-screen").classList.add("hidden");
      $("#app-shell").classList.remove("hidden");
      $("#operator-pill").textContent = `${info.method === "dsm" ? "DSM" : "密码"}: ${info.username}`;
      $("#cur-pw-wrap").classList.toggle("hidden", !info.has_password || info.method === "dsm");
      await loadAll();
      startPolling();
    } else {
      showAuthScreen(info);
    }
  }

  function showAuthScreen(info = state.auth || {}) {
    stopPolling();
    $("#app-shell").classList.add("hidden");
    $("#auth-screen").classList.remove("hidden");
    const hasPw = !!info.has_password;
    $("#login-form").classList.toggle("hidden", !hasPw);
    $("#setup-form").classList.toggle("hidden", hasPw);
    $("#login-error").classList.add("hidden");
    $("#setup-error").classList.add("hidden");
  }

  $("#login-form").onsubmit = async (e) => {
    e.preventDefault();
    const errEl = $("#login-error");
    errEl.classList.add("hidden");
    try {
      await api("/api/auth/login", { method: "POST", body: { password: $("#login-password").value } });
      $("#login-password").value = "";
      await checkAuth();
    } catch (err) {
      errEl.textContent = err.message;
      errEl.classList.remove("hidden");
    }
  };

  $("#setup-form").onsubmit = async (e) => {
    e.preventDefault();
    const errEl = $("#setup-error");
    errEl.classList.add("hidden");
    try {
      await api("/api/auth/setup", {
        method: "POST",
        body: { setup_token: $("#setup-token").value.trim(), password: $("#setup-password").value },
      });
      toast("独立密码初始化成功");
      await checkAuth();
    } catch (err) {
      errEl.textContent = err.message;
      errEl.classList.remove("hidden");
    }
  };

  $("#btn-retry-dsm").onclick = () => checkAuth();
  $("#btn-logout").onclick = async () => {
    await api("/api/auth/logout", { method: "POST" }).catch(() => {});
    if (state.auth && state.auth.method === "dsm") {
      toast("你当前是通过 DSM 管理员会话自动登录的，退出 DSM 后将同步失效", "ok");
    }
    await checkAuth();
  };

  // ---------------- Data Loading ----------------
  async function loadAll() {
    await loadStatus();
    if (state.status && state.status.daemon && state.status.daemon.connected) {
      await Promise.all([loadPackages(), loadPending(), loadPolicies(), loadScripts(), loadCapabilities(), loadAudit()]);
    }
  }

  async function loadStatus() {
    const data = await api("/api/status");
    state.status = data;
    const d = data.daemon || {};
    const pill = $("#daemon-pill");
    if (d.connected) {
      pill.className = "pill pill-ok";
      pill.textContent = `Root 守护进程在线 · UID ${d.uid}`;
      $("#bootstrap-banner").classList.add("hidden");
      $("#dsm-meta").textContent = `${d.dsm_version || "DSM 7"} · ${d.hostname || ""}`;
    } else {
      pill.className = "pill pill-danger";
      pill.textContent = "Root 守护进程未激活";
      $("#bootstrap-banner").classList.remove("hidden");
      $("#bootstrap-cmd-text").textContent = data.bootstrap_cmd || "/var/packages/SynoRootAuth/target/scripts/bootstrap-root.sh";
    }

    const lockBtn = $("#btn-global-lock");
    if (d.global_locked) {
      lockBtn.className = "btn btn-sm btn-danger";
      lockBtn.textContent = "🔒 已熔断锁定（点此解除）";
    } else {
      lockBtn.className = "btn btn-sm btn-outline";
      lockBtn.textContent = "🔓 正常授权中";
    }

    $("#stat-managed-root").textContent = d.managed_root_count ?? 0;
    $("#stat-broker-policies").textContent = d.broker_policy_count ?? 0;
    $("#stat-pending").textContent = d.pending_count ?? 0;
    $("#stat-boot-caps").textContent = `${d.boot_script_count ?? 0} / ${d.cap_rule_count ?? 0}`;
    updatePendingBadge(d.pending_count ?? 0);

    $("#chk-dsm-auth").checked = !!data.allow_dsm_auth;
    if (d.watchdog_interval_sec) $("#set-watchdog-sec").value = d.watchdog_interval_sec;

    $("#daemon-info-dl").innerHTML = `
      <dt>版本</dt><dd>v${esc(d.version || "-")}</dd>
      <dt>连接状态</dt><dd>${d.connected ? "已连接" : "未连接 (" + esc(data.daemon_error || "") + ")"}</dd>
      <dt>守护进程 PID / UID</dt><dd>${d.pid || "-"} / ${d.connected ? d.uid : "-"}</dd>
      <dt>运行时长</dt><dd>${formatDuration(d.uptime_sec || 0)}</dd>
      <dt>DSM 版本</dt><dd>${esc(d.dsm_version || "-")}</dd>
      <dt>Admin Socket</dt><dd>${esc(d.admin_sock_path || "-")}</dd>
      <dt>Broker Socket</dt><dd>${esc(d.broker_sock_path || "-")}</dd>
    `;
  }

  function updatePendingBadge(n) {
    const badge = $("#nav-pending-badge");
    badge.textContent = n;
    badge.classList.toggle("hidden", n <= 0);
  }

  function formatDuration(sec) {
    if (!sec) return "-";
    const d = Math.floor(sec / 86400);
    const h = Math.floor((sec % 86400) / 3600);
    const m = Math.floor((sec % 3600) / 60);
    if (d > 0) return `${d} 天 ${h} 小时 ${m} 分`;
    if (h > 0) return `${h} 小时 ${m} 分`;
    return `${m} 分 ${sec % 60} 秒`;
  }

  function fmtTime(iso) {
    if (!iso) return "-";
    const d = new Date(iso);
    if (isNaN(d.getTime())) return iso;
    return d.toLocaleString("zh-CN", { hour12: false });
  }

  // ---------------- Packages Tab ----------------
  async function loadPackages() {
    try {
      const data = await api("/api/packages");
      state.packages = data.packages || [];
      renderPackages();
    } catch (e) {
      $("#packages-list").innerHTML = `<div class="empty-state">加载套件失败：${esc(e.message)}</div>`;
    }
  }

  function renderPackages() {
    const kw = state.pkgSearch.trim().toLowerCase();
    const list = state.packages.filter((p) => {
      if (state.pkgFilter === "thirdparty" && p.is_official) return false;
      if (state.pkgFilter === "managed" && !p.managed_root && p.run_as !== "root") return false;
      if (kw) {
        const hay = `${p.name} ${p.display_name} ${p.maintainer} ${p.description}`.toLowerCase();
        if (!hay.includes(kw)) return false;
      }
      return true;
    });

    if (list.length === 0) {
      $("#packages-list").innerHTML = `<div class="empty-state">没有匹配的群晖套件</div>`;
      return;
    }

    $("#packages-list").innerHTML = list
      .map((p) => {
        const iconHtml = p.icon_base64
          ? `<img src="data:image/png;base64,${p.icon_base64}" alt="" />`
          : esc(p.name.slice(0, 2).toUpperCase());
        const isRoot = p.run_as === "root";
        const runAsPill = isRoot
          ? `<span class="pill pill-ok">root 运行</span>`
          : p.run_as === "mixed"
          ? `<span class="pill pill-warn">混合权限</span>`
          : `<span class="pill pill-muted">package 非 root</span>`;
        const statusPill = p.running
          ? `<span class="pill pill-info">运行中</span>`
          : `<span class="pill pill-muted">已停用</span>`;
        const autoPill = p.managed_root && p.auto_reapply ? `<span class="pill pill-ok">升级自动保活</span>` : "";
        const brokerPill = p.broker_mode ? `<span class="pill pill-info">Broker: ${esc(p.broker_mode)}</span>` : "";
        const offPill = p.is_official ? `<span class="pill pill-muted">群晖官方</span>` : `<span class="pill pill-warn">第三方/自研</span>`;

        let actionBtn = "";
        if (p.is_self) {
          actionBtn = `<span class="muted">本授权中心（独立 systemd 守护）</span>`;
        } else if (isRoot && p.managed_root) {
          actionBtn = `<button class="btn btn-sm btn-danger" data-revoke-pkg="${esc(p.name)}">撤销 Root</button>`;
        } else if (isRoot && !p.managed_root) {
          actionBtn = `<button class="btn btn-sm btn-outline" data-grant-pkg="${esc(p.name)}">纳管保活</button>`;
        } else {
          actionBtn = `<button class="btn btn-sm btn-primary" data-grant-pkg="${esc(p.name)}">一键授予 Root</button>`;
        }

        return `
          <div class="pkg-card ${isRoot ? "is-root" : ""}">
            <div class="pkg-head">
              <div class="pkg-icon">${iconHtml}</div>
              <div style="min-width:0;flex:1">
                <div class="pkg-title">${esc(p.display_name)}</div>
                <div class="pkg-meta">${esc(p.name)} · v${esc(p.version || "-")} ${p.maintainer ? "· " + esc(p.maintainer) : ""}</div>
              </div>
            </div>
            <div class="pkg-badges">
              ${runAsPill} ${statusPill} ${offPill} ${autoPill} ${brokerPill}
            </div>
            <div class="pkg-actions">
              <button class="btn btn-sm btn-ghost" data-policy-pkg="${esc(p.name)}">配置 Broker 策略</button>
              ${actionBtn}
            </div>
          </div>`;
      })
      .join("");

    $$("[data-grant-pkg]").forEach((btn) => {
      btn.onclick = () => showGrantModal(btn.getAttribute("data-grant-pkg"));
    });
    $$("[data-revoke-pkg]").forEach((btn) => {
      btn.onclick = () => showRevokeModal(btn.getAttribute("data-revoke-pkg"));
    });
    $$("[data-policy-pkg]").forEach((btn) => {
      btn.onclick = () => showPolicyModal(btn.getAttribute("data-policy-pkg"));
    });
  }

  function showGrantModal(pkgName) {
    openModal(
      `授予套件 Root 权限：${pkgName}`,
      `
        <div class="info-banner">
          将自动备份原始 <code>conf/privilege</code>，并修改为 <code>"run-as": "root"</code>，使 DSM 在启动该套件时直接以 root 身份运行。
        </div>
        <label class="toggle-row">
          <div><strong>升级自动保活（推荐）</strong><div class="muted">套件覆盖升级重置 privilege 后，守护进程将在 15 秒内自动恢复 root 并重启</div></div>
          <input type="checkbox" id="m-auto-reapply" checked />
        </label>
        <label class="toggle-row">
          <div><strong>立即重启目标套件生效</strong><div class="muted">通过 synopkg restart 重启以立即应用 root 身份</div></div>
          <input type="checkbox" id="m-restart" checked />
        </label>
      `,
      [
        { label: "取消", cls: "btn-secondary" },
        {
          label: "确认授予 Root",
          cls: "btn-primary",
          onClick: async () => {
            try {
              const res = await api("/api/packages/native-root", {
                method: "POST",
                body: {
                  package_name: pkgName,
                  enable: true,
                  auto_reapply: $("#m-auto-reapply").checked,
                  restart: $("#m-restart").checked,
                },
              });
              toast(res.detail || `已为 ${pkgName} 授予 Root`);
              closeModal();
              await Promise.all([loadStatus(), loadPackages(), loadAudit()]);
            } catch (err) {
              toast(err.message, "err");
            }
          },
        },
      ]
    );
  }

  function showRevokeModal(pkgName) {
    openModal(
      `撤销套件 Root 权限：${pkgName}`,
      `
        <div class="warn-banner">
          将从备份恢复该套件的原始 <code>conf/privilege</code> 并取消自动保活。
        </div>
        <label class="toggle-row">
          <div><strong>修复数据目录属主（推荐）</strong><div class="muted">将 <code>var/tmp/etc</code> 属主修复回套件用户，避免降权后因 root 文件导致启动失败</div></div>
          <input type="checkbox" id="m-fix-chown" checked />
        </label>
        <label class="toggle-row">
          <div><strong>立即重启目标套件</strong><div class="muted">重启以恢复非 root 运行身份</div></div>
          <input type="checkbox" id="m-restart" checked />
        </label>
      `,
      [
        { label: "取消", cls: "btn-secondary" },
        {
          label: "确认撤销",
          cls: "btn-danger",
          onClick: async () => {
            try {
              const res = await api("/api/packages/native-root", {
                method: "POST",
                body: {
                  package_name: pkgName,
                  enable: false,
                  fix_chown: $("#m-fix-chown").checked,
                  restart: $("#m-restart").checked,
                },
              });
              toast(res.detail || `已撤销 ${pkgName} 的 Root 权限`);
              closeModal();
              await Promise.all([loadStatus(), loadPackages(), loadAudit()]);
            } catch (err) {
              toast(err.message, "err");
            }
          },
        },
      ]
    );
  }

  // ---------------- Pending & Broker Policies ----------------
  async function loadPending() {
    try {
      const data = await api("/api/pending");
      state.pending = data.pending || [];
      const activeCount = state.pending.filter((r) => r.status === "pending").length;
      updatePendingBadge(activeCount);
      $("#stat-pending").textContent = activeCount;
      renderPending();
    } catch (_) {}
  }

  function renderPending() {
    const active = state.pending.filter((r) => r.status === "pending");
    if (active.length === 0) {
      $("#pending-list").innerHTML = `<div class="empty-state">当前没有待审批的实时提权请求</div>`;
      return;
    }
    $("#pending-list").innerHTML = active
      .map((req) => {
        const cmdLine = [req.command, ...(req.args || [])].join(" ");
        return `
          <div class="pending-card">
            <div style="display:flex;justify-content:space-between;align-items:center;gap:10px;flex-wrap:wrap">
              <div>
                <strong>套件 ${esc(req.caller.package_name)}</strong>
                <span class="muted">（用户 ${esc(req.caller.username)} · UID ${req.caller.uid} · PID ${req.caller.pid}）</span>
              </div>
              <span class="pill pill-warn">等待审批 · ${esc(req.id)}</span>
            </div>
            ${req.reason ? `<div style="margin-top:6px"><strong>申请原因：</strong>${esc(req.reason)}</div>` : ""}
            ${req.caller.exe_path ? `<div class="muted" style="margin-top:4px">调用程序：<code>${esc(req.caller.exe_path)}</code></div>` : ""}
            <div class="pending-cmd">${esc(cmdLine)}</div>
            <div class="pending-actions">
              <button class="btn btn-sm btn-primary" data-decide="${esc(req.id)}" data-act="allow_once">✓ 单次允许</button>
              <button class="btn btn-sm btn-primary" data-decide="${esc(req.id)}" data-act="allow_command">✓ 永久允许此命令</button>
              <button class="btn btn-sm btn-warn" data-decide="${esc(req.id)}" data-act="allow_all">⚡ 永久信任此套件</button>
              <button class="btn btn-sm btn-secondary" data-decide="${esc(req.id)}" data-act="deny">✕ 拒绝本次</button>
              <button class="btn btn-sm btn-danger" data-decide="${esc(req.id)}" data-act="deny_always">🚫 永久拒绝</button>
            </div>
          </div>`;
      })
      .join("");

    $$("[data-decide]").forEach((btn) => {
      btn.onclick = async () => {
        const id = btn.getAttribute("data-decide");
        const action = btn.getAttribute("data-act");
        try {
          await api(`/api/pending/${encodeURIComponent(id)}/decide`, { method: "POST", body: { action } });
          toast("已处理审批请求");
          await Promise.all([loadPending(), loadPolicies(), loadAudit(), loadStatus()]);
        } catch (err) {
          toast(err.message, "err");
        }
      };
    });
  }

  async function loadPolicies() {
    try {
      const data = await api("/api/policies");
      state.policies = data.policies || [];
      renderPolicies();
    } catch (_) {}
  }

  function renderPolicies() {
    if (state.policies.length === 0) {
      $("#policies-table-wrap").innerHTML = `<div class="empty-state">尚未配置任何 Broker 代理策略（默认策略：每次请求均实时弹窗询问管理员）</div>`;
      return;
    }
    const modeLabel = {
      allow_all: `<span class="pill pill-warn">完全信任 (全部命令)</span>`,
      allow_prefixes: `<span class="pill pill-ok">命令白名单</span>`,
      ask: `<span class="pill pill-info">每次询问</span>`,
      deny: `<span class="pill pill-danger">永久拒绝</span>`,
    };
    $("#policies-table-wrap").innerHTML = `
      <table>
        <thead>
          <tr><th>目标套件 / 身份</th><th>授权模式</th><th>允许命令白名单</th><th>备注 / 过期</th><th>操作</th></tr>
        </thead>
        <tbody>
          ${state.policies
            .map(
              (p) => `
            <tr>
              <td><strong>${esc(p.package_name)}</strong></td>
              <td>${modeLabel[p.mode] || esc(p.mode)}</td>
              <td><code>${esc((p.allowed_commands || []).join(", ") || (p.mode === "allow_all" ? "*" : "-"))}</code></td>
              <td>${esc(p.note || "-")}${p.expires_at ? `<div class="muted">到期: ${fmtTime(p.expires_at)}</div>` : ""}</td>
              <td style="white-space:nowrap">
                <button class="btn btn-sm btn-outline" data-edit-pol="${esc(p.package_name)}">编辑</button>
                <button class="btn btn-sm btn-ghost" data-del-pol="${esc(p.package_name)}">删除</button>
              </td>
            </tr>`
            )
            .join("")}
        </tbody>
      </table>`;

    $$("[data-edit-pol]").forEach((b) => (b.onclick = () => showPolicyModal(b.getAttribute("data-edit-pol"))));
    $$("[data-del-pol]").forEach((b) => {
      b.onclick = async () => {
        const pkg = b.getAttribute("data-del-pol");
        if (!confirm(`确定删除 ${pkg} 的 Broker 策略吗？删除后将恢复为“每次询问”。`)) return;
        try {
          await api(`/api/policies/${encodeURIComponent(pkg)}`, { method: "DELETE" });
          toast("策略已删除");
          await Promise.all([loadPolicies(), loadPackages(), loadStatus()]);
        } catch (err) {
          toast(err.message, "err");
        }
      };
    });
  }

  function showPolicyModal(pkgName = "") {
    const existing = state.policies.find((p) => p.package_name === pkgName) || {
      package_name: pkgName,
      mode: "allow_prefixes",
      allowed_commands: [],
      note: "",
    };
    const pkgOpts = state.packages.map((p) => `<option value="${esc(p.name)}">${esc(p.display_name)} (${esc(p.name)})</option>`).join("");

    openModal(
      pkgName ? `编辑 Broker 策略：${pkgName}` : "新增 Broker 授权策略",
      `
        <label class="field">
          <span>目标套件名（或 user:用户名）</span>
          <input id="pol-pkg" list="pkg-datalist" value="${esc(existing.package_name)}" placeholder="例如 SynoDockerUpdater" />
          <datalist id="pkg-datalist">${pkgOpts}</datalist>
        </label>
        <div class="filter-group">
          <button type="button" class="chip" id="tpl-docker">模板：Docker + synowebapi</button>
          <button type="button" class="chip" id="tpl-tun">模板：TUN 与网络能力</button>
          <button type="button" class="chip" id="tpl-full">模板：完全信任套件</button>
        </div>
        <label class="field">
          <span>授权模式</span>
          <select id="pol-mode">
            <option value="allow_prefixes" ${existing.mode === "allow_prefixes" ? "selected" : ""}>命令白名单（推荐：最小权限）</option>
            <option value="allow_all" ${existing.mode === "allow_all" ? "selected" : ""}>完全信任（允许任意 root 命令）</option>
            <option value="ask" ${existing.mode === "ask" ? "selected" : ""}>每次实时审批</option>
            <option value="deny" ${existing.mode === "deny" ? "selected" : ""}>永久拒绝</option>
          </select>
        </label>
        <label class="field">
          <span>允许命令绝对路径（每行一个，仅“命令白名单”模式生效）</span>
          <textarea id="pol-cmds" rows="5" placeholder="/usr/local/bin/docker&#10;/usr/syno/bin/synowebapi">${esc((existing.allowed_commands || []).join("\n"))}</textarea>
        </label>
        <label class="field">
          <span>备注</span>
          <input id="pol-note" value="${esc(existing.note || "")}" placeholder="可选说明" />
        </label>
      `,
      [
        { label: "取消", cls: "btn-secondary" },
        {
          label: "保存策略",
          cls: "btn-primary",
          onClick: async () => {
            const cmds = $("#pol-cmds")
              .value.split(/\r?\n/)
              .map((s) => s.trim())
              .filter(Boolean);
            try {
              await api("/api/policies", {
                method: "POST",
                body: {
                  package_name: $("#pol-pkg").value.trim(),
                  mode: $("#pol-mode").value,
                  allowed_commands: cmds,
                  note: $("#pol-note").value.trim(),
                },
              });
              toast("Broker 策略已保存");
              closeModal();
              await Promise.all([loadPolicies(), loadPackages(), loadStatus(), loadAudit()]);
            } catch (err) {
              toast(err.message, "err");
            }
          },
        },
      ]
    );

    $("#tpl-docker").onclick = () => {
      $("#pol-mode").value = "allow_prefixes";
      $("#pol-cmds").value = "/usr/local/bin/docker\n/usr/syno/bin/synowebapi\n/usr/syno/bin/synopkg";
      $("#pol-note").value = "Docker 容器与群晖 WebAPI 运维";
    };
    $("#tpl-tun").onclick = () => {
      $("#pol-mode").value = "allow_prefixes";
      $("#pol-cmds").value = "/sbin/insmod\n/sbin/modprobe\n/bin/mknod\n/bin/chmod\n/usr/bin/setcap\n/sbin/ip";
      $("#pol-note").value = "内核 TUN 网卡与网络能力初始化";
    };
    $("#tpl-full").onclick = () => {
      $("#pol-mode").value = "allow_all";
      $("#pol-note").value = "受信任的自研套件";
    };
  }

  // ---------------- Scripts & Capabilities ----------------
  async function loadScripts() {
    try {
      const data = await api("/api/scripts?content=1");
      state.scripts = data.scripts || [];
      renderScripts();
    } catch (_) {}
  }

  function renderScripts() {
    if (state.scripts.length === 0) {
      $("#scripts-list").innerHTML = `<div class="empty-state">暂未在已安装套件中发现 Root 脚本（可在套件的 target/conf/root-request.json 中声明）</div>`;
      return;
    }
    $("#scripts-list").innerHTML = state.scripts
      .map((s) => {
        const hashPill = s.hash_changed
          ? `<span class="pill pill-danger">⚠️ 脚本已变更（需重新审阅）</span>`
          : s.approved
          ? `<span class="pill pill-ok">已校验批准</span>`
          : `<span class="pill pill-muted">未批准</span>`;
        const bootPill = s.run_on_boot ? `<span class="pill pill-info">开机自启</span>` : "";
        const lastInfo = s.last_run_at ? `上次执行：${fmtTime(s.last_run_at)}（exit=${s.last_exit}）` : "尚未执行过";
        return `
          <div class="card">
            <div style="display:flex;justify-content:space-between;align-items:flex-start;gap:12px;flex-wrap:wrap">
              <div>
                <strong>${esc(s.package_name)}</strong> · <code>${esc(s.rel_path)}</code>
                <div class="muted" style="margin-top:4px">SHA-256: <code>${esc(s.sha256.slice(0, 16))}...</code> · ${lastInfo}</div>
              </div>
              <div class="pkg-badges">${hashPill} ${bootPill} <span class="pill pill-muted">${s.source === "manifest" ? "清单声明" : "自动发现"}</span></div>
            </div>
            <div style="display:flex;justify-content:flex-end;gap:8px;margin-top:12px">
              <button class="btn btn-sm btn-primary" data-preview-script="${esc(s.id)}">预览代码 &amp; 授权执行</button>
            </div>
          </div>`;
      })
      .join("");

    $$("[data-preview-script]").forEach((btn) => {
      btn.onclick = () => {
        const sc = state.scripts.find((x) => x.id === btn.getAttribute("data-preview-script"));
        if (sc) showScriptModal(sc);
      };
    });
  }

  function showScriptModal(sc) {
    openModal(
      `审阅并执行脚本：${sc.package_name}/${sc.rel_path}`,
      `
        <div class="muted">路径：<code>${esc(sc.abs_path)}</code><br/>SHA-256：<code>${esc(sc.sha256)}</code></div>
        <pre class="code-block" style="max-height:260px">${esc(sc.content || "")}</pre>
        <label class="toggle-row">
          <div><strong>允许开机自动执行（锁定当前 SHA-256）</strong><div class="muted">NAS 重启时由 Root 守护进程自动校验哈希并执行</div></div>
          <input type="checkbox" id="m-script-boot" ${sc.run_on_boot ? "checked" : ""} />
        </label>
        <div id="m-script-out-wrap" class="${sc.last_output ? "" : "hidden"}">
          <div class="muted" style="margin-bottom:4px">执行输出：</div>
          <pre id="m-script-out" class="code-block" style="max-height:180px">${esc(sc.last_output || "")}</pre>
        </div>
      `,
      [
        { label: "关闭", cls: "btn-secondary" },
        {
          label: "仅保存开机策略",
          cls: "btn-outline",
          onClick: async () => {
            try {
              await api("/api/scripts/run", {
                method: "POST",
                body: {
                  package_name: sc.package_name,
                  rel_path: sc.rel_path,
                  expected_sha: sc.sha256,
                  execute_now: false,
                  run_on_boot: $("#m-script-boot").checked,
                },
              });
              toast("已更新脚本开机策略并锁定哈希");
              await Promise.all([loadScripts(), loadStatus()]);
              closeModal();
            } catch (err) {
              toast(err.message, "err");
            }
          },
        },
        {
          label: "以 Root 立即执行",
          cls: "btn-primary",
          onClick: async () => {
            try {
              const res = await api("/api/scripts/run", {
                method: "POST",
                body: {
                  package_name: sc.package_name,
                  rel_path: sc.rel_path,
                  expected_sha: sc.sha256,
                  execute_now: true,
                  run_on_boot: $("#m-script-boot").checked,
                },
              });
              $("#m-script-out-wrap").classList.remove("hidden");
              $("#m-script-out").textContent = `[exit=${res.exit_code}]\n${res.output || "(无输出)"}`;
              if (res.exit_code === 0) {
                toast("脚本执行成功");
              } else {
                toast(`脚本返回非零退出码: ${res.exit_code}`, "err");
              }
              await Promise.all([loadScripts(), loadStatus(), loadAudit()]);
            } catch (err) {
              toast(err.message, "err");
            }
          },
        },
      ]
    );
  }

  async function loadCapabilities() {
    try {
      const data = await api("/api/capabilities");
      state.capabilities = data.capabilities || [];
      renderCapabilities();
    } catch (_) {}
  }

  function renderCapabilities() {
    if (state.capabilities.length === 0) {
      $("#caps-table-wrap").innerHTML = `<div class="empty-state">尚未配置任何 Linux File Capabilities 规则</div>`;
      return;
    }
    $("#caps-table-wrap").innerHTML = `
      <table>
        <thead>
          <tr><th>套件 / 二进制</th><th>目标能力 (setcap)</th><th>当前状态</th><th>升级保活</th><th>操作</th></tr>
        </thead>
        <tbody>
          ${state.capabilities
            .map(
              (c) => `
            <tr>
              <td><strong>${esc(c.package_name)}</strong><div class="muted"><code>${esc(c.rel_path)}</code></div></td>
              <td><code>${esc(c.caps)}</code></td>
              <td>${c.applied ? `<span class="pill pill-ok">已生效</span>` : `<span class="pill pill-warn">缺失</span>`}<div class="muted">${esc(c.current_caps || "")}</div></td>
              <td>${c.auto_reapply ? "是" : "否"}</td>
              <td><button class="btn btn-sm btn-danger" data-rm-cap="${esc(c.package_name)}" data-rm-rel="${esc(c.rel_path)}">移除</button></td>
            </tr>`
            )
            .join("")}
        </tbody>
      </table>`;

    $$("[data-rm-cap]").forEach((btn) => {
      btn.onclick = async () => {
        const pkg = btn.getAttribute("data-rm-cap");
        const rel = btn.getAttribute("data-rm-rel");
        if (!confirm(`确认移除 ${pkg}/${rel} 的 Linux 能力吗？`)) return;
        try {
          await api("/api/capabilities", { method: "POST", body: { package_name: pkg, rel_path: rel, remove: true } });
          toast("已移除能力");
          await Promise.all([loadCapabilities(), loadStatus(), loadAudit()]);
        } catch (err) {
          toast(err.message, "err");
        }
      };
    });
  }

  $("#btn-new-cap").onclick = () => {
    const pkgOpts = state.packages.map((p) => `<option value="${esc(p.name)}">${esc(p.display_name)} (${esc(p.name)})</option>`).join("");
    openModal(
      "授予套件二进制 Linux Capabilities",
      `
        <label class="field">
          <span>目标套件</span>
          <select id="cap-pkg"><option value="">-- 请选择套件 --</option>${pkgOpts}</select>
        </label>
        <label class="field">
          <span>二进制相对路径（target 下，例如 bin/easytier-core）</span>
          <input id="cap-rel" list="cap-bin-list" placeholder="bin/..." />
          <datalist id="cap-bin-list"></datalist>
        </label>
        <div class="filter-group">
          <button type="button" class="chip" id="cap-tpl-tun">TUN/路由 (net_admin+net_raw)</button>
          <button type="button" class="chip" id="cap-tpl-port">低端口监听 (net_bind_service)</button>
        </div>
        <label class="field">
          <span>Capabilities 表达式</span>
          <input id="cap-spec" value="cap_net_admin,cap_net_raw+ep" />
        </label>
        <label class="toggle-row">
          <div><strong>升级/重启后自动补发</strong><div class="muted">巡检发现能力丢失时自动重新执行 setcap</div></div>
          <input type="checkbox" id="cap-auto" checked />
        </label>
      `,
      [
        { label: "取消", cls: "btn-secondary" },
        {
          label: "立即授予",
          cls: "btn-primary",
          onClick: async () => {
            try {
              await api("/api/capabilities", {
                method: "POST",
                body: {
                  package_name: $("#cap-pkg").value,
                  rel_path: $("#cap-rel").value.trim(),
                  caps: $("#cap-spec").value.trim(),
                  auto_reapply: $("#cap-auto").checked,
                },
              });
              toast("已授予 Linux Capabilities");
              closeModal();
              await Promise.all([loadCapabilities(), loadStatus(), loadAudit()]);
            } catch (err) {
              toast(err.message, "err");
            }
          },
        },
      ]
    );

    $("#cap-pkg").onchange = async () => {
      const pkg = $("#cap-pkg").value;
      if (!pkg) return;
      try {
        const res = await api(`/api/packages/binaries?package=${encodeURIComponent(pkg)}`);
        $("#cap-bin-list").innerHTML = (res.binaries || []).map((b) => `<option value="${esc(b)}"></option>`).join("");
      } catch (_) {}
    };
    $("#cap-tpl-tun").onclick = () => ($("#cap-spec").value = "cap_net_admin,cap_net_raw+ep");
    $("#cap-tpl-port").onclick = () => ($("#cap-spec").value = "cap_net_bind_service+ep");
  };

  // ---------------- Audit Log ----------------
  async function loadAudit() {
    try {
      const q = new URLSearchParams({ limit: "200" });
      if (state.auditCat) q.set("category", state.auditCat);
      if (state.auditSearch.trim()) q.set("target", state.auditSearch.trim());
      const data = await api(`/api/audit?${q.toString()}`);
      state.audit = data.events || [];
      renderAudit();
    } catch (_) {}
  }

  function renderAudit() {
    if (state.audit.length === 0) {
      $("#audit-table-wrap").innerHTML = `<div class="empty-state">暂无审计记录</div>`;
      return;
    }
    $("#audit-table-wrap").innerHTML = `
      <table>
        <thead>
          <tr><th>时间</th><th>分类</th><th>动作</th><th>操作者</th><th>目标 / 命令</th><th>结果</th><th>详情</th></tr>
        </thead>
        <tbody>
          ${state.audit
            .map((e) => {
              const resCls = e.result === "success" || e.result === "allowed" || e.result === "approved"
                ? "pill-ok"
                : e.result === "denied"
                ? "pill-danger"
                : "pill-warn";
              return `
                <tr>
                  <td style="white-space:nowrap">${fmtTime(e.timestamp)}</td>
                  <td><span class="pill pill-muted">${esc(e.category)}</span></td>
                  <td><code>${esc(e.action)}</code></td>
                  <td>${esc(e.actor)}</td>
                  <td><strong>${esc(e.target)}</strong>${e.command ? `<div class="muted"><code>${esc(e.command)}</code></div>` : ""}</td>
                  <td><span class="pill ${resCls}">${esc(e.result)}</span>${e.duration_ms ? `<div class="muted">${e.duration_ms}ms</div>` : ""}</td>
                  <td>${esc(e.detail || "-")}</td>
                </tr>`;
            })
            .join("")}
        </tbody>
      </table>`;
  }

  // ---------------- Event Bindings ----------------
  $$(".nav-item").forEach((btn) => {
    btn.onclick = () => {
      const tab = btn.getAttribute("data-tab");
      state.activeTab = tab;
      $$(".nav-item").forEach((b) => b.classList.toggle("active", b === btn));
      $$(".tab-panel").forEach((p) => p.classList.toggle("hidden", p.id !== `tab-${tab}`));
      if (tab === "audit") loadAudit();
      if (tab === "scripts") { loadScripts(); loadCapabilities(); }
      if (tab === "broker") { loadPending(); loadPolicies(); }
    };
  });

  $$("[data-pkg-filter]").forEach((chip) => {
    chip.onclick = () => {
      state.pkgFilter = chip.getAttribute("data-pkg-filter");
      $$("[data-pkg-filter]").forEach((c) => c.classList.toggle("active", c === chip));
      renderPackages();
    };
  });
  $("#pkg-search").oninput = (e) => { state.pkgSearch = e.target.value; renderPackages(); };
  $("#btn-refresh-pkgs").onclick = () => loadPackages();
  $("#btn-reconcile").onclick = async () => {
    try {
      await api("/api/packages/reconcile", { method: "POST" });
      toast("已完成全部受管套件与能力保活校验");
      await Promise.all([loadPackages(), loadCapabilities(), loadAudit()]);
    } catch (err) {
      toast(err.message, "err");
    }
  };

  $$("[data-audit-cat]").forEach((chip) => {
    chip.onclick = () => {
      state.auditCat = chip.getAttribute("data-audit-cat");
      $$("[data-audit-cat]").forEach((c) => c.classList.toggle("active", c === chip));
      loadAudit();
    };
  });
  $("#audit-search").oninput = (e) => { state.auditSearch = e.target.value; loadAudit(); };
  $("#btn-refresh-audit").onclick = () => loadAudit();
  $("#btn-refresh-pending").onclick = () => loadPending();
  $("#btn-refresh-scripts").onclick = () => { loadScripts(); loadCapabilities(); };
  $("#btn-new-policy").onclick = () => showPolicyModal("");

  $("#btn-recheck-daemon").onclick = () => loadAll();
  $("#btn-copy-bootstrap").onclick = async () => {
    const txt = $("#bootstrap-cmd-text").textContent;
    await navigator.clipboard.writeText(txt).catch(() => {});
    toast("已复制一次性初始化命令");
  };

  $("#btn-global-lock").onclick = async () => {
    const cur = !!(state.status && state.status.daemon && state.status.daemon.global_locked);
    const next = !cur;
    if (next && !confirm("确认开启全局熔断锁吗？开启后将立即拒绝所有套件通过 Broker 发起的 Root 命令请求。")) return;
    try {
      await api("/api/settings", { method: "POST", body: { global_locked: next } });
      toast(next ? "已开启全局熔断锁" : "已解除全局熔断锁");
      await Promise.all([loadStatus(), loadAudit()]);
    } catch (err) {
      toast(err.message, "err");
    }
  };

  $("#form-password").onsubmit = async (e) => {
    e.preventDefault();
    try {
      await api("/api/auth/password", {
        method: "POST",
        body: {
          current_password: $("#set-cur-pw").value,
          new_password: $("#set-new-pw").value,
        },
      });
      $("#set-cur-pw").value = "";
      $("#set-new-pw").value = "";
      toast("独立管理密码已更新");
      await checkAuth();
    } catch (err) {
      toast(err.message, "err");
    }
  };

  $("#chk-dsm-auth").onchange = async (e) => {
    try {
      await api("/api/auth/dsm-toggle", { method: "POST", body: { allow_dsm_auth: e.target.checked } });
      toast("DSM 会话登录开关已保存");
    } catch (err) {
      e.target.checked = !e.target.checked;
      toast(err.message, "err");
    }
  };

  $("#btn-save-daemon-settings").onclick = async () => {
    try {
      await api("/api/settings", {
        method: "POST",
        body: {
          watchdog_interval_sec: parseInt($("#set-watchdog-sec").value, 10) || 15,
          default_wait_sec: parseInt($("#set-wait-sec").value, 10) || 60,
        },
      });
      toast("守护进程配置已保存");
      await loadStatus();
    } catch (err) {
      toast(err.message, "err");
    }
  };

  // ---------------- Background Polling ----------------
  function startPolling() {
    stopPolling();
    state.pollTimer = setInterval(async () => {
      if (document.hidden) return;
      try {
        await loadStatus();
        if (state.status && state.status.daemon && state.status.daemon.connected) {
          await loadPending();
        }
      } catch (_) {}
    }, 3500);
  }

  function stopPolling() {
    if (state.pollTimer) {
      clearInterval(state.pollTimer);
      state.pollTimer = null;
    }
  }

  checkAuth().catch((err) => {
    toast("初始化失败: " + err.message, "err");
  });
})();
