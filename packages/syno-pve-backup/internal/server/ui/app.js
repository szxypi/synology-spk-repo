(() => {
  const $ = (s) => document.querySelector(s);
  const $$ = (s) => Array.from(document.querySelectorAll(s));

  const state = {
    tab: "overview",
    nodes: [],
    schedules: [],
    vms: [],
    backups: [],
    jobs: [],
    pollTimer: null,
  };

  function esc(v) {
    return String(v ?? "").replace(/[&<>"']/g, (c) => ({
      "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;",
    }[c]));
  }

  function fmtBytes(b) {
    const n = Number(b || 0);
    if (n < 1024) return `${n} B`;
    if (n < 1024 ** 2) return `${(n / 1024).toFixed(1)} KB`;
    if (n < 1024 ** 3) return `${(n / 1024 ** 2).toFixed(1)} MB`;
    return `${(n / 1024 ** 3).toFixed(2)} GB`;
  }

  function fmtTime(iso) {
    if (!iso) return "-";
    const d = new Date(iso);
    if (Number.isNaN(d.getTime())) return iso;
    return d.toLocaleString("zh-CN", { hour12: false });
  }

  function statusBadge(st) {
    if (st === "success" || st === "running") {
      return `<span class="badge ${st === "success" ? "ok" : ""}">${st === "success" ? "成功" : "运行中"}</span>`;
    }
    if (st === "failed") return `<span class="badge err">失败</span>`;
    if (st === "canceled") return `<span class="badge warn">已取消</span>`;
    return `<span class="badge muted-bg">${esc(st || "-")}</span>`;
  }

  let toastTimer = null;
  function toast(msg, isErr = false) {
    const el = $("#toast");
    el.textContent = msg;
    el.classList.toggle("err", isErr);
    el.classList.remove("hidden");
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => el.classList.add("hidden"), 3800);
  }

  async function api(path, opts = {}) {
    const res = await fetch(path, {
      credentials: "same-origin",
      headers: { "Content-Type": "application/json", ...(opts.headers || {}) },
      ...opts,
    });
    const data = await res.json().catch(() => ({}));
    if (res.status === 401 && data.require_auth) {
      $("#login-screen").classList.remove("hidden");
      throw new Error(data.error || "请先登录");
    }
    if (!res.ok) throw new Error(data.error || `HTTP ${res.status}`);
    return data;
  }

  const titles = {
    overview: ["总览", "群晖 DSM 原生 Proxmox VE 无代理虚拟机备份与恢复套件"],
    vms: ["虚拟机与容器", "从 PVE 节点实时发现 QEMU VM 与 LXC 容器，勾选立即流式备份"],
    backups: ["备份库", "管理 NAS 上的归档文件、SHA256 校验与一键恢复回 PVE"],
    jobs: ["任务与日志", "实时查看备份/恢复进度、速率与详细日志"],
    schedules: ["定时计划", "按天 / 按周 / 固定间隔自动备份并自动清理旧版本"],
    nodes: ["PVE 节点", "管理 Proxmox VE API Token 与 SSH 免密连接"],
    settings: ["设置与密钥", "配置备份存储目录、DSM 登录认证与套件专用 SSH 密钥"],
  };

  function switchTab(tab) {
    state.tab = tab;
    $$(".nav-item").forEach((b) => b.classList.toggle("active", b.dataset.tab === tab));
    $$(".tab-panel").forEach((p) => p.classList.toggle("active", p.id === `tab-${tab}`));
    const [t, sub] = titles[tab] || ["", ""];
    $("#page-title").textContent = t;
    $("#page-subtitle").textContent = sub;
    refreshCurrent();
  }

  async function refreshCurrent() {
    try {
      if (state.tab === "overview") await loadOverview();
      else if (state.tab === "vms") { await loadNodes(); await loadVMs(); }
      else if (state.tab === "backups") await loadBackups();
      else if (state.tab === "jobs") await loadJobs();
      else if (state.tab === "schedules") { await loadNodes(); await loadSchedules(); }
      else if (state.tab === "nodes") await loadNodes();
      else if (state.tab === "settings") await loadSettings();
    } catch (e) {
      toast(e.message, true);
    }
  }

  async function loadOverview() {
    const d = await api("/api/overview");
    $("#app-version").textContent = `v${d.version}`;
    $("#stat-nodes").textContent = d.node_count;
    $("#stat-files").textContent = d.storage.total_files;
    $("#stat-bytes").textContent = fmtBytes(d.storage.total_bytes);
    $("#stat-running").textContent = d.running_jobs;
    $("#overview-storage-path").textContent = d.storage.backup_dir || "-";
    const badge = $("#overview-storage-badge");
    badge.textContent = d.storage.writable ? "可写正常" : "不可写";
    badge.className = `badge ${d.storage.writable ? "ok" : "err"}`;
    $("#overview-storage-err").textContent = d.storage.error || "";

    $("#overview-jobs").innerHTML = (d.recent_jobs || []).length
      ? d.recent_jobs.map((j) => `
        <div class="row-item">
          <div>
            <div><strong>${esc(j.kind === "restore" ? "恢复" : "备份")}</strong> · ${esc(j.node_name)} <span class="muted small">${esc(j.trigger)}</span></div>
            <div class="muted small">${esc(j.message || j.current_item || "-")} · ${fmtTime(j.started_at)}</div>
          </div>
          ${statusBadge(j.status)}
        </div>`).join("")
      : `<div class="empty">暂无任务记录</div>`;

    $("#overview-backups").innerHTML = (d.recent_backups || []).length
      ? d.recent_backups.map((b) => `
        <div class="row-item">
          <div style="min-width:0">
            <div class="mono small" style="word-break:break-all">${esc(b.filename)}</div>
            <div class="muted small">${fmtBytes(b.size_bytes)} · ${fmtTime(b.created_at)}</div>
          </div>
          <span class="badge ${b.verify_ok === false ? "err" : "ok"}">${b.verify_ok === false ? "异常" : "已校验"}</span>
        </div>`).join("")
      : `<div class="empty">暂无备份文件</div>`;
  }

  async function loadNodes() {
    const d = await api("/api/nodes");
    state.nodes = d.nodes || [];
    const opts = state.nodes.map((n) => `<option value="${esc(n.id)}">${esc(n.name)} (${esc(n.host)})</option>`).join("");
    for (const selId of ["#vm-node-select", "#sched-node", "#restore-node"]) {
      const sel = $(selId);
      const prev = sel.value;
      sel.innerHTML = opts || `<option value="">未添加节点</option>`;
      if (prev && state.nodes.some((n) => n.id === prev)) sel.value = prev;
    }

    const tbody = $("#nodes-table-body");
    if (!state.nodes.length) {
      tbody.innerHTML = `<tr><td colspan="6" class="empty">尚未添加 PVE 节点</td></tr>`;
      return;
    }
    tbody.innerHTML = state.nodes.map((n) => `
      <tr>
        <td><strong>${esc(n.name)}</strong></td>
        <td class="mono small">${esc(n.api_url)}</td>
        <td class="mono small">${esc(n.ssh_user)}@${esc(n.ssh_host)}:${esc(n.ssh_port)}</td>
        <td>${n.api_token_id ? `<span class="badge ok">${esc(n.api_token_id)}</span>` : `<span class="badge muted-bg">仅 SSH</span>`}</td>
        <td class="small">${esc(n.default_mode)} / ${esc(n.default_compress)}</td>
        <td>
          <div class="btn-row">
            <button class="btn small" data-node-test="${esc(n.id)}">测试</button>
            <button class="btn small" data-node-edit="${esc(n.id)}">编辑</button>
            <button class="btn small danger" data-node-del="${esc(n.id)}">删除</button>
          </div>
        </td>
      </tr>`).join("");
  }

  async function loadVMs() {
    const nodeId = $("#vm-node-select").value;
    const tbody = $("#vm-table-body");
    if (!nodeId) {
      tbody.innerHTML = `<tr><td colspan="8" class="empty">请先在「PVE 节点」中添加节点</td></tr>`;
      return;
    }
    tbody.innerHTML = `<tr><td colspan="8" class="empty">正在连接 PVE 读取列表...</td></tr>`;
    const d = await api(`/api/nodes/${encodeURIComponent(nodeId)}/vms`);
    state.vms = d.vms || [];
    const sb = $("#vm-source-badge");
    sb.textContent = `来源: ${String(d.source || "").toUpperCase()}`;
    sb.classList.remove("hidden");
    if (!state.vms.length) {
      tbody.innerHTML = `<tr><td colspan="8" class="empty">未发现虚拟机或容器</td></tr>`;
      return;
    }
    tbody.innerHTML = state.vms.map((v) => `
      <tr>
        <td><input type="checkbox" class="vm-check" value="${v.vmid}" ${v.template ? "" : "checked"} /></td>
        <td class="mono"><strong>${v.vmid}</strong></td>
        <td>${esc(v.name)}</td>
        <td><span class="badge muted-bg">${esc(v.type)}</span></td>
        <td><span class="badge ${v.status === "running" ? "ok" : "warn"}">${esc(v.status)}</span></td>
        <td class="small muted">${v.maxcpu}C / ${fmtBytes(v.maxmem)} / ${fmtBytes(v.maxdisk)}</td>
        <td>${v.backup_count} 份</td>
        <td class="small muted">${fmtTime(v.last_backup_at)}</td>
      </tr>`).join("");
  }

  async function loadBackups() {
    const d = await api("/api/backups");
    state.backups = d.backups || [];
    $("#backup-dir-label").textContent = d.storage.backup_dir || "";
    const tbody = $("#backups-table-body");
    if (!state.backups.length) {
      tbody.innerHTML = `<tr><td colspan="6" class="empty">备份库为空，前往「虚拟机与容器」立即执行首次备份</td></tr>`;
      return;
    }
    tbody.innerHTML = state.backups.map((b) => {
      const label = b.kind === "host" ? "宿主机配置" : `${(b.vm_type || "qemu").toUpperCase()} ${b.vmid || ""} ${esc(b.vm_name || "")}`;
      const vBadge = b.verify_ok === true ? `<span class="badge ok">SHA256 OK</span>`
        : b.verify_ok === false ? `<span class="badge err">校验失败</span>`
        : `<span class="badge muted-bg">未校验</span>`;
      return `
        <tr>
          <td class="mono small" style="word-break:break-all">${esc(b.filename)}</td>
          <td class="small">${label}</td>
          <td class="small">${fmtBytes(b.size_bytes)}</td>
          <td>${vBadge}</td>
          <td class="small muted">${fmtTime(b.created_at)}</td>
          <td>
            <div class="btn-row">
              ${b.kind === "host" ? "" : `<button class="btn small primary" data-bak-restore="${esc(b.filename)}" data-bak-vmid="${b.vmid || 100}" data-bak-node="${esc(b.node_id || "")}">恢复</button>`}
              <button class="btn small" data-bak-verify="${esc(b.filename)}">校验</button>
              ${b.log_filename ? `<button class="btn small" data-bak-log="${esc(b.filename)}">日志</button>` : ""}
              <a class="btn small" href="/api/backups/${encodeURIComponent(b.filename)}/download">下载</a>
              <button class="btn small danger" data-bak-del="${esc(b.filename)}">删除</button>
            </div>
          </td>
        </tr>`;
    }).join("");
  }

  async function loadJobs() {
    const d = await api("/api/jobs");
    state.jobs = d.jobs || [];
    const wrap = $("#jobs-list");
    if (!state.jobs.length) {
      wrap.innerHTML = `<div class="empty">暂无任务记录</div>`;
      return;
    }
    let hasRunning = false;
    wrap.innerHTML = state.jobs.map((j) => {
      if (j.status === "running") hasRunning = true;
      const meta = `${fmtBytes(j.bytes_done)}${j.speed_bps ? ` · ${fmtBytes(j.speed_bps)}/s` : ""} · ${j.duration_sec || 0}s · ${j.done_items}/${j.total_items}`;
      return `
        <div class="job-card">
          <div class="job-head">
            <div>
              <strong>${esc(j.kind === "restore" ? "恢复任务" : "备份任务")}</strong>
              <span class="muted small"> · ${esc(j.node_name)} · ${esc(j.trigger)} · ${fmtTime(j.started_at)}</span>
            </div>
            <div class="btn-row">
              <span class="small muted mono">${meta}</span>
              ${statusBadge(j.status)}
              ${j.status === "running" ? `<button class="btn small danger" data-job-cancel="${esc(j.id)}">取消</button>` : ""}
            </div>
          </div>
          <div class="small muted">${esc(j.current_item || j.message || "")}</div>
          ${(j.logs || []).length ? `<pre class="log-box">${esc(j.logs.slice(-40).join("\n"))}</pre>` : ""}
        </div>`;
    }).join("");

    clearTimeout(state.pollTimer);
    if (hasRunning && state.tab === "jobs") {
      state.pollTimer = setTimeout(loadJobs, 2000);
    }
  }

  const weekLabels = ["周日", "周一", "周二", "周三", "周四", "周五", "周六"];
  async function loadSchedules() {
    const d = await api("/api/schedules");
    state.schedules = d.schedules || [];
    const nodeName = (id) => (state.nodes.find((n) => n.id === id) || {}).name || id;
    const tbody = $("#schedules-table-body");
    if (!state.schedules.length) {
      tbody.innerHTML = `<tr><td colspan="8" class="empty">尚未配置自动备份计划</td></tr>`;
      return;
    }
    tbody.innerHTML = state.schedules.map((s) => {
      const cycle = s.kind === "daily" ? `每天 ${s.time_of_day}` : s.kind === "weekly" ? `每${weekLabels[s.weekday] || ""} ${s.time_of_day}` : `每 ${s.interval_hours} 小时`;
      const tgt = s.all_vms ? "全部 VM/LXC" : `VMID: ${(s.vmids || []).join(",")}`;
      return `
        <tr>
          <td><strong>${esc(s.name)}</strong></td>
          <td>${esc(nodeName(s.node_id))}</td>
          <td class="small">${esc(tgt)}${s.include_host_config ? " + 宿主机" : ""}</td>
          <td class="small">${esc(cycle)}</td>
          <td class="small">${esc(s.mode)} / ${esc(s.compress)} / 留 ${s.keep_count} 份</td>
          <td class="small muted">${fmtTime(s.last_run_at)} ${s.last_status ? statusBadge(s.last_status) : ""}</td>
          <td><span class="badge ${s.enabled ? "ok" : "muted-bg"}">${s.enabled ? "启用" : "停用"}</span></td>
          <td>
            <div class="btn-row">
              <button class="btn small primary" data-sched-run="${esc(s.id)}">立即执行</button>
              <button class="btn small" data-sched-edit="${esc(s.id)}">编辑</button>
              <button class="btn small danger" data-sched-del="${esc(s.id)}">删除</button>
            </div>
          </td>
        </tr>`;
    }).join("");
  }

  async function loadSettings() {
    const [d, k] = await Promise.all([api("/api/settings"), api("/api/ssh-key")]);
    $("#set-backup-dir").value = d.backup_dir || "";
    $("#set-keep-count").value = d.default_keep_count || 5;
    $("#set-auth-enabled").checked = !!d.auth.enabled;
    $("#set-auth-ext").checked = !!d.auth.external_only;
    $("#set-dsm-url").value = d.auth.dsm_url || "http://127.0.0.1:5000";
    $("#set-allowed-users").value = d.auth.allowed_users || "";
    $("#ssh-pubkey").value = k.public_key || "";
  }

  // Event bindings
  $$(".nav-item").forEach((b) => b.addEventListener("click", () => switchTab(b.dataset.tab)));
  $("#btn-refresh").addEventListener("click", refreshCurrent);
  $("#btn-load-vms").addEventListener("click", () => loadVMs().catch((e) => toast(e.message, true)));
  $("#vm-node-select").addEventListener("change", () => loadVMs().catch((e) => toast(e.message, true)));
  $("#vm-check-all").addEventListener("change", (e) => $$(".vm-check").forEach((c) => { c.checked = e.target.checked; }));

  $$("[data-close]").forEach((btn) => btn.addEventListener("click", () => $("#" + btn.dataset.close).classList.add("hidden")));

  $("#btn-backup-selected").addEventListener("click", async () => {
    const nodeId = $("#vm-node-select").value;
    if (!nodeId) return toast("请先选择 PVE 节点", true);
    const vmids = $$(".vm-check:checked").map((c) => Number(c.value));
    const includeHost = $("#bak-host-cfg").checked;
    if (!vmids.length && !includeHost) return toast("请至少勾选一台虚拟机或宿主机配置", true);
    try {
      await api(`/api/nodes/${encodeURIComponent(nodeId)}/backup`, {
        method: "POST",
        body: JSON.stringify({
          vmids,
          mode: $("#bak-mode").value,
          compress: $("#bak-compress").value,
          include_host_config: includeHost,
        }),
      });
      toast("备份任务已启动");
      switchTab("jobs");
    } catch (e) { toast(e.message, true); }
  });

  // Node modal
  $("#btn-new-node").addEventListener("click", () => {
    $("#node-modal-title").textContent = "添加 PVE 节点";
    $("#node-id").value = "";
    $("#node-name").value = "";
    $("#node-host").value = "";
    $("#node-api-port").value = "8006";
    $("#node-ssh-port").value = "22";
    $("#node-ssh-user").value = "root";
    $("#node-mode").value = "snapshot";
    $("#node-compress").value = "zstd";
    $("#node-token-id").value = "";
    $("#node-token-secret").value = "";
    $("#node-insecure-tls").checked = true;
    $("#node-host-config").checked = true;
    $("#node-modal").classList.remove("hidden");
  });

  $("#node-form").addEventListener("submit", async (e) => {
    e.preventDefault();
    const id = $("#node-id").value;
    const payload = {
      name: $("#node-name").value.trim(),
      host: $("#node-host").value.trim(),
      api_port: Number($("#node-api-port").value) || 8006,
      ssh_host: $("#node-host").value.trim(),
      ssh_port: Number($("#node-ssh-port").value) || 22,
      ssh_user: $("#node-ssh-user").value.trim() || "root",
      default_mode: $("#node-mode").value,
      default_compress: $("#node-compress").value,
      api_token_id: $("#node-token-id").value.trim(),
      api_token_secret: $("#node-token-secret").value,
      insecure_tls: $("#node-insecure-tls").checked,
      include_host_config: $("#node-host-config").checked,
    };
    try {
      await api(id ? `/api/nodes/${encodeURIComponent(id)}` : "/api/nodes", {
        method: id ? "PUT" : "POST",
        body: JSON.stringify(payload),
      });
      $("#node-modal").classList.add("hidden");
      toast("节点已保存");
      await loadNodes();
    } catch (err) { toast(err.message, true); }
  });

  $("#nodes-table-body").addEventListener("click", async (e) => {
    const t = e.target;
    if (t.dataset.nodeTest) {
      try {
        toast("正在测试连接...");
        const res = await api(`/api/nodes/${encodeURIComponent(t.dataset.nodeTest)}/test`, { method: "POST" });
        toast(res.reachable ? `连接成功: ${res.version} (发现 ${res.vm_count} 个 VM)` : `连接失败: ${res.ssh_error || res.api_error}`, !res.reachable);
      } catch (err) { toast(err.message, true); }
    } else if (t.dataset.nodeEdit) {
      const n = state.nodes.find((x) => x.id === t.dataset.nodeEdit);
      if (!n) return;
      $("#node-modal-title").textContent = "编辑 PVE 节点";
      $("#node-id").value = n.id;
      $("#node-name").value = n.name;
      $("#node-host").value = n.host;
      $("#node-api-port").value = n.api_port || 8006;
      $("#node-ssh-port").value = n.ssh_port || 22;
      $("#node-ssh-user").value = n.ssh_user || "root";
      $("#node-mode").value = n.default_mode || "snapshot";
      $("#node-compress").value = n.default_compress || "zstd";
      $("#node-token-id").value = n.api_token_id || "";
      $("#node-token-secret").value = "";
      $("#node-insecure-tls").checked = !!n.insecure_tls;
      $("#node-host-config").checked = !!n.include_host_config;
      $("#node-modal").classList.remove("hidden");
    } else if (t.dataset.nodeDel) {
      if (!confirm("确认删除该 PVE 节点？（已生成的备份文件不会被删除）")) return;
      await api(`/api/nodes/${encodeURIComponent(t.dataset.nodeDel)}`, { method: "DELETE" });
      toast("已删除节点");
      await loadNodes();
    }
  });

  // Backups table actions
  $("#backups-table-body").addEventListener("click", async (e) => {
    const t = e.target;
    try {
      if (t.dataset.bakVerify) {
        toast("正在计算 SHA256...");
        await api(`/api/backups/${encodeURIComponent(t.dataset.bakVerify)}/verify`, { method: "POST" });
        toast("校验通过 (SHA256 OK)");
        await loadBackups();
      } else if (t.dataset.bakLog) {
        const d = await api(`/api/backups/${encodeURIComponent(t.dataset.bakLog)}/log`);
        $("#log-modal-title").textContent = `备份日志: ${t.dataset.bakLog}`;
        $("#log-modal-content").textContent = d.log || "";
        $("#log-modal").classList.remove("hidden");
      } else if (t.dataset.bakDel) {
        if (!confirm(`确认永久删除 ${t.dataset.bakDel} 及其校验文件？`)) return;
        await api(`/api/backups/${encodeURIComponent(t.dataset.bakDel)}`, { method: "DELETE" });
        toast("已删除备份");
        await loadBackups();
      } else if (t.dataset.bakRestore) {
        await loadNodes();
        $("#restore-filename").value = t.dataset.bakRestore;
        $("#restore-file-label").textContent = t.dataset.bakRestore;
        $("#restore-vmid").value = t.dataset.bakVmid || 200;
        if (t.dataset.bakNode && state.nodes.some((n) => n.id === t.dataset.bakNode)) {
          $("#restore-node").value = t.dataset.bakNode;
        }
        $("#restore-force").checked = false;
        $("#restore-modal").classList.remove("hidden");
      }
    } catch (err) { toast(err.message, true); }
  });

  $("#restore-form").addEventListener("submit", async (e) => {
    e.preventDefault();
    const force = $("#restore-force").checked;
    if (force && !confirm("已勾选强制覆盖，目标 VMID 原有数据将被永久覆盖！确认继续？")) return;
    try {
      await api("/api/restore", {
        method: "POST",
        body: JSON.stringify({
          filename: $("#restore-filename").value,
          node_id: $("#restore-node").value,
          target_vmid: Number($("#restore-vmid").value),
          storage: $("#restore-storage").value.trim(),
          force,
        }),
      });
      $("#restore-modal").classList.add("hidden");
      toast("恢复任务已启动");
      switchTab("jobs");
    } catch (err) { toast(err.message, true); }
  });

  // Jobs cancel
  $("#jobs-list").addEventListener("click", async (e) => {
    const id = e.target.dataset.jobCancel;
    if (!id) return;
    try {
      await api(`/api/jobs/${encodeURIComponent(id)}/cancel`, { method: "POST" });
      toast("已发送取消信号");
      await loadJobs();
    } catch (err) { toast(err.message, true); }
  });

  // Schedule modal
  function syncSchedFields() {
    const k = $("#sched-kind").value;
    $("#sched-time-wrap").classList.toggle("hidden", k === "interval");
    $("#sched-week-wrap").classList.toggle("hidden", k !== "weekly");
    $("#sched-interval-wrap").classList.toggle("hidden", k !== "interval");
  }
  $("#sched-kind").addEventListener("change", syncSchedFields);

  $("#btn-new-schedule").addEventListener("click", async () => {
    await loadNodes();
    $("#sched-modal-title").textContent = "新建自动备份计划";
    $("#sched-id").value = "";
    $("#sched-name").value = "";
    $("#sched-kind").value = "daily";
    $("#sched-time").value = "03:00";
    $("#sched-weekday").value = "0";
    $("#sched-interval").value = "24";
    $("#sched-mode").value = "snapshot";
    $("#sched-compress").value = "zstd";
    $("#sched-keep").value = "7";
    $("#sched-vmids").value = "";
    $("#sched-all-vms").checked = true;
    $("#sched-host-config").checked = true;
    $("#sched-enabled").checked = true;
    syncSchedFields();
    $("#sched-modal").classList.remove("hidden");
  });

  $("#sched-form").addEventListener("submit", async (e) => {
    e.preventDefault();
    const id = $("#sched-id").value;
    const vmids = $("#sched-vmids").value.split(",").map((x) => Number(x.trim())).filter((n) => n > 0);
    try {
      await api(id ? `/api/schedules/${encodeURIComponent(id)}` : "/api/schedules", {
        method: id ? "PUT" : "POST",
        body: JSON.stringify({
          name: $("#sched-name").value.trim(),
          node_id: $("#sched-node").value,
          kind: $("#sched-kind").value,
          time_of_day: $("#sched-time").value.trim(),
          weekday: Number($("#sched-weekday").value),
          interval_hours: Number($("#sched-interval").value),
          mode: $("#sched-mode").value,
          compress: $("#sched-compress").value,
          keep_count: Number($("#sched-keep").value),
          all_vms: $("#sched-all-vms").checked,
          vmids,
          include_host_config: $("#sched-host-config").checked,
          enabled: $("#sched-enabled").checked,
        }),
      });
      $("#sched-modal").classList.add("hidden");
      toast("计划已保存");
      await loadSchedules();
    } catch (err) { toast(err.message, true); }
  });

  $("#schedules-table-body").addEventListener("click", async (e) => {
    const t = e.target;
    try {
      if (t.dataset.schedRun) {
        await api(`/api/schedules/${encodeURIComponent(t.dataset.schedRun)}/run`, { method: "POST" });
        toast("已触发执行");
        switchTab("jobs");
      } else if (t.dataset.schedEdit) {
        const s = state.schedules.find((x) => x.id === t.dataset.schedEdit);
        if (!s) return;
        await loadNodes();
        $("#sched-modal-title").textContent = "编辑自动备份计划";
        $("#sched-id").value = s.id;
        $("#sched-name").value = s.name;
        $("#sched-node").value = s.node_id;
        $("#sched-kind").value = s.kind;
        $("#sched-time").value = s.time_of_day || "03:00";
        $("#sched-weekday").value = String(s.weekday || 0);
        $("#sched-interval").value = String(s.interval_hours || 24);
        $("#sched-mode").value = s.mode;
        $("#sched-compress").value = s.compress;
        $("#sched-keep").value = s.keep_count;
        $("#sched-vmids").value = (s.vmids || []).join(",");
        $("#sched-all-vms").checked = !!s.all_vms;
        $("#sched-host-config").checked = !!s.include_host_config;
        $("#sched-enabled").checked = !!s.enabled;
        syncSchedFields();
        $("#sched-modal").classList.remove("hidden");
      } else if (t.dataset.schedDel) {
        if (!confirm("确认删除该定时计划？")) return;
        await api(`/api/schedules/${encodeURIComponent(t.dataset.schedDel)}`, { method: "DELETE" });
        toast("计划已删除");
        await loadSchedules();
      }
    } catch (err) { toast(err.message, true); }
  });

  // Settings
  $("#settings-form").addEventListener("submit", async (e) => {
    e.preventDefault();
    try {
      await api("/api/settings", {
        method: "PUT",
        body: JSON.stringify({
          backup_dir: $("#set-backup-dir").value.trim(),
          default_keep_count: Number($("#set-keep-count").value) || 5,
          auth: {
            enabled: $("#set-auth-enabled").checked,
            external_only: $("#set-auth-ext").checked,
            dsm_url: $("#set-dsm-url").value.trim(),
            allowed_users: $("#set-allowed-users").value.trim(),
            session_hours: 168,
          },
        }),
      });
      toast("设置已保存");
      await loadSettings();
    } catch (err) { toast(err.message, true); }
  });

  $("#btn-copy-pubkey").addEventListener("click", async () => {
    await navigator.clipboard.writeText($("#ssh-pubkey").value);
    toast("已复制公钥");
  });
  $("#btn-copy-install-cmd").addEventListener("click", async () => {
    const pub = $("#ssh-pubkey").value.trim();
    const cmd = `mkdir -p /root/.ssh && chmod 700 /root/.ssh && echo '${pub}' >> /root/.ssh/authorized_keys && chmod 600 /root/.ssh/authorized_keys`;
    await navigator.clipboard.writeText(cmd);
    toast("已复制 PVE 授权命令");
  });
  $("#btn-import-privkey").addEventListener("click", async () => {
    const key = $("#ssh-privkey-import").value.trim();
    if (!key) return toast("请粘贴私钥内容", true);
    try {
      const d = await api("/api/ssh-key/import", { method: "POST", body: JSON.stringify({ private_key: key }) });
      $("#ssh-pubkey").value = d.public_key || "";
      $("#ssh-privkey-import").value = "";
      toast("私钥已导入并更新公钥");
    } catch (err) { toast(err.message, true); }
  });

  // Login / logout
  $("#login-form").addEventListener("submit", async (e) => {
    e.preventDefault();
    $("#login-error").textContent = "";
    try {
      await api("/api/auth/login", {
        method: "POST",
        body: JSON.stringify({
          account: $("#login-account").value.trim(),
          password: $("#login-password").value,
          otp_code: $("#login-otp").value.trim(),
        }),
      });
      $("#login-screen").classList.add("hidden");
      await bootstrap();
    } catch (err) {
      $("#login-error").textContent = err.message;
      if (err.message.includes("OTP")) $("#login-otp-wrap").classList.remove("hidden");
    }
  });
  $("#btn-logout").addEventListener("click", async () => {
    await api("/api/auth/logout", { method: "POST" });
    location.reload();
  });

  async function bootstrap() {
    try {
      const st = await api("/api/auth/status");
      $("#app-version").textContent = `v${st.version}`;
      if (st.require_auth) {
        $("#login-screen").classList.remove("hidden");
        return;
      }
      if (st.logged_in && st.user) {
        $("#auth-user").textContent = `已登录: ${st.user}`;
        $("#btn-logout").classList.remove("hidden");
      }
      await loadOverview();
    } catch (e) {
      toast(e.message, true);
    }
  }

  bootstrap();
})();
