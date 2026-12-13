const $ = (id) => document.getElementById(id);

let latestOverview = null;
let latestLogs = [];

function showToast(msg, isErr = false) {
  const el = $("toast");
  el.textContent = msg;
  el.style.borderColor = isErr ? "#ef4444" : "#3b82f6";
  el.classList.remove("hidden");
  clearTimeout(showToast._t);
  showToast._t = setTimeout(() => el.classList.add("hidden"), 3400);
}

async function api(url, opts = {}) {
  const resp = await fetch(url, {
    credentials: "same-origin",
    headers: { "Content-Type": "application/json", ...(opts.headers || {}) },
    ...opts,
  });
  if (resp.status === 401) {
    showLoginOverlay();
    throw new Error("未登录或会话已过期");
  }
  const data = await resp.json().catch(() => ({}));
  if (!resp.ok) {
    throw new Error(data.error || `HTTP ${resp.status}`);
  }
  return data;
}

function fmtBytes(bytes) {
  if (!bytes || bytes <= 0) return "0 B";
  const units = ["B", "KB", "MB", "GB"];
  let i = 0;
  let v = bytes;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return `${v.toFixed(i === 0 ? 0 : 1)} ${units[i]}`;
}

function fmtDuration(sec) {
  if (!sec || sec <= 0) return "-";
  const d = Math.floor(sec / 86400);
  const h = Math.floor((sec % 86400) / 3600);
  const m = Math.floor((sec % 3600) / 60);
  const s = sec % 60;
  if (d > 0) return `${d}天 ${h}小时`;
  if (h > 0) return `${h}小时 ${m}分`;
  if (m > 0) return `${m}分 ${s}秒`;
  return `${s}秒`;
}

function isSinglePortMode(cfg) {
  return cfg.public_base_path && cfg.public_base_path !== "/";
}

function dbxURL(cfg) {
  if (isSinglePortMode(cfg)) {
    return `${window.location.origin}${cfg.public_base_path}/`;
  }
  const proto = window.location.protocol === "https:" && cfg.web_cookie_secure ? "https:" : "http:";
  const host = window.location.hostname || "127.0.0.1";
  return `${proto}//${host}:${cfg.port}/`;
}

function showLoginOverlay() { $("login-overlay").classList.remove("hidden"); }
function hideLoginOverlay() { $("login-overlay").classList.add("hidden"); }

async function checkAuthAndBoot() {
  try {
    const st = await fetch("/api/auth/status", { credentials: "same-origin" }).then((r) => r.json());
    if (st.required && !st.authenticated) {
      showLoginOverlay();
      return;
    }
    hideLoginOverlay();
    $("btn-logout").classList.toggle("hidden", !st.authenticated || !st.required);
    await Promise.all([refreshOverview(), refreshBackups(), refreshLogs()]);
  } catch (err) {
    showToast(err.message, true);
  }
}

async function refreshOverview() {
  const data = await api("/api/overview");
  latestOverview = data;
  renderOverview(data);
  populateForms(data.settings);
}

function renderOverview(data) {
  const p = data.process;
  const dbx = data.settings.dbx;
  const st = data.discovery.storage;

  $("version-badge").textContent = `DBX v${data.dbx_version}`;
  $("mode-pill").classList.toggle("hidden", !isSinglePortMode(dbx));
  if (isSinglePortMode(dbx)) {
    $("mode-pill").textContent = `单端口代理 ${dbx.public_base_path}/`;
  }

  const pill = $("status-pill");
  if (p.running && p.healthy) {
    pill.textContent = "运行正常";
    pill.className = "pill pill-ok";
  } else if (p.running || p.status === "starting" || p.status === "restarting") {
    pill.textContent = p.status === "restarting" ? "重启中" : "启动中";
    pill.className = "pill pill-warn";
  } else {
    pill.textContent = "已停止";
    pill.className = "pill pill-bad";
  }

  const url = dbxURL(dbx);
  $("open-dbx-btn").href = url;
  $("info-dbxurl").textContent = url;

  $("m-status").textContent = p.running ? "运行中" : p.status === "error" ? "异常" : "已停止";
  $("m-pid").textContent = p.pid > 0 ? `PID: ${p.pid} · 重启 ${p.restart_count} 次` : (p.last_error || "进程未运行");
  $("m-port").textContent = `${dbx.bind_addr}:${dbx.port}`;
  $("m-health").textContent = p.healthy
    ? `HTTP 探针正常 (${p.latency_ms} ms)`
    : (p.last_probe_error ? `探针等待: ${p.last_probe_error}` : "HTTP 探针未就绪");
  $("m-rss").textContent = p.rss_mb > 0 ? `${p.rss_mb} MB${p.open_fds > 0 ? ` / ${p.open_fds} FDs` : ""}` : "-";
  $("m-uptime").textContent = `运行时长: ${fmtDuration(p.uptime_sec)}`;
  $("m-storage").textContent = `${fmtBytes(st.total_bytes)}${st.jdbc_installed ? " · JDBC" : ""}`;
  $("m-java").textContent = st.java_detected ? `Java: ${st.java_detected}` : "Java: 未检测到（按需安装）";

  $("info-datadir").textContent = st.data_dir;
  $("info-backuproot").textContent = `${st.backup_root}（${st.backup_count} 个文件 / ${fmtBytes(st.backup_bytes)}）`;
  $("info-dbsize").textContent = fmtBytes(st.db_size_bytes);

  const ips = data.discovery.host_ips || [];
  $("nas-ips-bar").classList.toggle("hidden", ips.length === 0);
  $("nas-ips-list").innerHTML = ips.map((ip) =>
    `<button class="ip-chip" type="button" onclick="copyText('${escapeHTML(ip)}')">${escapeHTML(ip)}</button>`
  ).join("");

  const localBox = $("local-db-list");
  const local = data.discovery.local_services || [];
  if (local.length === 0) {
    localBox.innerHTML = `<div class="empty-hint">未在本机 127.0.0.1 常见端口发现运行中的数据库服务。</div>`;
  } else {
    localBox.innerHTML = local.map((item) => `
      <div class="list-item">
        <div class="list-item-main">
          <div class="list-item-title">${escapeHTML(item.name)} <span class="pill pill-muted">${escapeHTML(item.db_type)}</span></div>
          <div class="list-item-sub">${escapeHTML(item.host)}:${item.port} · ${escapeHTML(item.note)}</div>
        </div>
        <button class="btn btn-ghost btn-sm" type="button" onclick="copyText('${item.host}:${item.port}')">复制地址</button>
      </div>
    `).join("");
  }

  const dockerBox = $("docker-db-box");
  const dk = data.discovery.docker;
  const containers = data.discovery.docker_containers || [];
  if (!dk.connected) {
    const extra = dk.error_code === "permission_denied"
      ? `<br/>如需启用容器发现，请在群晖 SSH 执行：<br/><code>sudo /var/packages/SynoDBX/target/scripts/setup-docker-access.sh</code>`
      : "";
    dockerBox.innerHTML = `<div class="empty-hint">${escapeHTML(dk.error_message || "Docker 未连接")}${extra}</div>`;
  } else if (containers.length === 0) {
    dockerBox.innerHTML = `<div class="empty-hint">已连接 Docker Engine，未发现常见数据库/中间件容器。</div>`;
  } else {
    dockerBox.innerHTML = containers.map((c) => `
      <div class="list-item">
        <div class="list-item-main">
          <div class="list-item-title">
            ${escapeHTML(c.container_name)}
            <span class="pill ${c.state === "running" ? "pill-ok" : "pill-muted"}">${escapeHTML(c.state)}</span>
            <span class="pill pill-muted">${escapeHTML(c.db_type)}</span>
            ${c.network_mode === "host" ? `<span class="pill pill-muted">host</span>` : ""}
          </div>
          <div class="list-item-sub">${escapeHTML(c.image)} · ${escapeHTML(c.host)}:${c.port}</div>
        </div>
        <button class="btn btn-ghost btn-sm" type="button" onclick="copyText('${c.host}:${c.port}')">复制地址</button>
      </div>
    `).join("");
  }

  renderMCPSnippet(dbx);
}

async function refreshBackups() {
  try {
    const res = await api("/api/backups");
    const box = $("backup-files-list");
    const files = res.files || [];
    if (files.length === 0) {
      box.innerHTML = `<div class="empty-hint">目录 <code>${escapeHTML(res.backup_root)}</code> 暂无备份文件。你可以在 DBX 工作台中创建或配置定时数据库备份。</div>`;
      return;
    }
    box.innerHTML = files.map((f) => {
      const enc = encodeURIComponent(f.name);
      const dt = new Date(f.mod_time).toLocaleString();
      return `
        <div class="list-item">
          <div class="list-item-main">
            <div class="list-item-title">${escapeHTML(f.name)}</div>
            <div class="list-item-sub">${fmtBytes(f.size)} · ${escapeHTML(dt)}</div>
          </div>
          <div class="btn-row">
            <a class="btn btn-secondary btn-sm" href="/api/backups/download/${enc}">下载</a>
            <button class="btn btn-danger-ghost btn-sm" type="button" onclick="deleteBackupFile('${enc}')">删除</button>
          </div>
        </div>
      `;
    }).join("");
  } catch (_) {}
}

window.deleteBackupFile = async (encodedName) => {
  const name = decodeURIComponent(encodedName);
  if (!confirm(`确定删除备份文件「${name}」？此操作不可撤销。`)) return;
  try {
    await api(`/api/backups/${encodedName}`, { method: "DELETE" });
    showToast(`已删除 ${name}`);
    await refreshBackups();
    await refreshOverview();
  } catch (err) {
    showToast(err.message, true);
  }
};

let formsDirty = false;
function populateForms(settings, force = false) {
  if (formsDirty && !force) return;
  const d = settings.dbx;
  const a = settings.auth;

  $("cfg-port").value = d.port;
  $("cfg-bind").value = d.bind_addr;
  $("cfg-basepath").value = d.public_base_path;
  $("cfg-upload").value = d.max_upload_mb;
  $("cfg-password").value = "";
  $("cfg-clear-password").checked = false;
  $("cfg-password-hint").textContent = d.has_password
    ? "当前状态：已配置环境变量固定密码（留空则保持不变）"
    : "当前状态：未设置固定密码（使用 DBX 网页首次初始化的密码）";
  $("cfg-captcha").value = d.captcha_mode || "auto";
  $("cfg-backup-root").value = d.backup_root || "";
  $("cfg-java-bin").value = d.java_bin || "";
  $("cfg-notes-roots").value = d.docs_notes_roots || "";
  $("cfg-rust-log").value = d.rust_log || "dbx_web=info,tower_http=info";
  $("cfg-autostart").checked = !!d.auto_start;
  $("cfg-disable-pw").checked = !!d.disable_password;
  $("cfg-disable-pw-viewer").checked = !!d.disable_password_viewer;
  $("cfg-cookie-secure").checked = !!d.web_cookie_secure;

  $("mcp-token").value = "";
  $("mcp-clear").checked = false;
  $("mcp-token-hint").textContent = d.has_web_mcp_token
    ? "当前状态：已启用环境变量 MCP Token（留空保持不变）"
    : "当前状态：未通过环境变量固定 Token（可在 DBX 网页设置或点击右上角生成）";
  $("mcp-hosts").value = d.web_mcp_allowed_hosts || "";
  $("mcp-origins").value = d.web_mcp_allowed_origins || "";

  $("auth-enabled").checked = !!a.enabled;
  $("auth-external-only").checked = !!a.external_only;
  $("auth-allowed-users").value = a.allowed_users || "";
  $("auth-dsm-url").value = a.dsm_url || "http://127.0.0.1:5000";
  $("cfg-docker-ep").value = settings.docker_endpoint || "unix:///var/run/docker.sock";
}

function collectSettingsPayload() {
  return {
    dbx: {
      auto_start: $("cfg-autostart").checked,
      port: Number($("cfg-port").value),
      bind_addr: $("cfg-bind").value,
      public_base_path: $("cfg-basepath").value.trim() || "/",
      password: $("cfg-password").value,
      clear_password: $("cfg-clear-password").checked,
      disable_password: $("cfg-disable-pw").checked,
      disable_password_viewer: $("cfg-disable-pw-viewer").checked,
      captcha_mode: $("cfg-captcha").value,
      web_cookie_secure: $("cfg-cookie-secure").checked,
      max_upload_mb: Number($("cfg-upload").value) || 1024,
      web_mcp_token: $("mcp-token").value.trim(),
      clear_web_mcp_token: $("mcp-clear").checked,
      web_mcp_allowed_hosts: $("mcp-hosts").value.trim(),
      web_mcp_allowed_origins: $("mcp-origins").value.trim(),
      backup_root: $("cfg-backup-root").value.trim(),
      java_bin: $("cfg-java-bin").value.trim(),
      docs_notes_roots: $("cfg-notes-roots").value.trim(),
      rust_log: $("cfg-rust-log").value.trim(),
    },
    docker_endpoint: $("cfg-docker-ep").value.trim(),
    auth: {
      enabled: $("auth-enabled").checked,
      external_only: $("auth-external-only").checked,
      dsm_url: $("auth-dsm-url").value.trim() || "http://127.0.0.1:5000",
      session_hours: 168,
      allowed_users: $("auth-allowed-users").value.trim(),
    },
  };
}

function renderMCPSnippet(dbx, overrideToken = null) {
  const url = isSinglePortMode(dbx)
    ? `${window.location.origin}${dbx.public_base_path}/mcp`
    : `http://${window.location.hostname || "127.0.0.1"}:${dbx.port}/mcp`;
  const tok = overrideToken || (dbx.has_web_mcp_token ? "<已配置 Token — 轮换后将显示新值>" : "<你的 MCP Bearer Token>");
  $("mcp-snippet").textContent = JSON.stringify({
    mcpServers: {
      "syno-dbx": {
        type: "streamable-http",
        url,
        headers: {
          Authorization: `Bearer ${tok}`,
        },
      },
    },
  }, null, 2);
}

async function saveSettings(restart) {
  try {
    const payload = collectSettingsPayload();
    const res = await api("/api/settings", {
      method: "PUT",
      body: JSON.stringify({ settings: payload, restart }),
    });
    formsDirty = false;
    populateForms(res.settings, true);
    await refreshOverview();
    showToast(restart ? "配置已保存并重启 DBX" : "配置已保存");
  } catch (err) {
    showToast(err.message, true);
  }
}

async function refreshLogs() {
  try {
    const res = await api("/api/logs?limit=300");
    latestLogs = res.lines || [];
    renderLogs();
  } catch (_) {}
}

function renderLogs() {
  const kw = $("log-filter").value.trim().toLowerCase();
  const filtered = kw ? latestLogs.filter((l) => l.toLowerCase().includes(kw)) : latestLogs;
  const view = $("logs-view");
  view.textContent = filtered.length ? filtered.join("\n") : "暂无日志输出";
  if ($("log-autofollow").checked) {
    view.scrollTop = view.scrollHeight;
  }
}

function escapeHTML(s) {
  return String(s || "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
}

window.copyText = async (text) => {
  try {
    await navigator.clipboard.writeText(text);
    showToast(`已复制: ${text}`);
  } catch {
    showToast("复制失败，请手动复制", true);
  }
};

document.querySelectorAll(".tab").forEach((btn) => {
  btn.addEventListener("click", () => {
    document.querySelectorAll(".tab").forEach((t) => t.classList.remove("active"));
    document.querySelectorAll(".tab-panel").forEach((p) => p.classList.remove("active"));
    btn.classList.add("active");
    $(`tab-${btn.dataset.tab}`).classList.add("active");
    if (btn.dataset.tab === "backups") refreshBackups();
  });
});

document.querySelectorAll("input, select").forEach((el) => {
  if (el.id !== "log-filter" && el.id !== "log-autofollow" && el.id !== "restore-file-input" && !el.closest("#login-form")) {
    el.addEventListener("input", () => { formsDirty = true; });
    el.addEventListener("change", () => { formsDirty = true; });
  }
});

document.querySelectorAll("[data-check-path]").forEach((btn) => {
  btn.addEventListener("click", async () => {
    const val = $(btn.dataset.checkPath).value.trim();
    const box = $("path-check-result");
    if (!val) {
      box.textContent = "请先填入要检测的绝对路径";
      box.classList.remove("hidden");
      return;
    }
    try {
      const res = await api("/api/system/check-path", {
        method: "POST",
        body: JSON.stringify({ path: val }),
      });
      box.textContent = `路径检测 [${res.path}]：${res.hint}（存在=${res.exists ? "是" : "否"}，可读=${res.readable ? "是" : "否"}，可写=${res.writable ? "是" : "否"}）`;
      box.classList.remove("hidden");
    } catch (err) {
      showToast(err.message, true);
    }
  });
});

$("btn-preset-singleport").addEventListener("click", () => {
  const curBase = $("cfg-basepath").value.trim();
  if (curBase === "/dbx") {
    $("cfg-basepath").value = "/";
    $("cfg-bind").value = "0.0.0.0";
    showToast("已切换回直连端口模式（请点击保存并重启生效）");
  } else {
    $("cfg-basepath").value = "/dbx";
    $("cfg-bind").value = "127.0.0.1";
    showToast("已预填单端口反代模式（请点击保存并重启生效）");
  }
  formsDirty = true;
});

$("restore-file-input").addEventListener("change", async (e) => {
  const file = e.target.files[0];
  e.target.value = "";
  if (!file) return;
  if (!confirm(`确定从「${file.name}」恢复整个 DBX 数据目录？当前未保存数据将被替换。`)) return;
  const fd = new FormData();
  fd.append("file", file);
  try {
    const resp = await fetch("/api/backup/restore", {
      method: "POST",
      credentials: "same-origin",
      body: fd,
    });
    const data = await resp.json().catch(() => ({}));
    if (!resp.ok) throw new Error(data.error || `HTTP ${resp.status}`);
    showToast(data.message || "恢复成功，DBX 已重启");
    setTimeout(() => { refreshOverview(); refreshBackups(); }, 1000);
  } catch (err) {
    showToast(err.message, true);
  }
});

$("login-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  $("login-error").classList.add("hidden");
  try {
    const resp = await fetch("/api/auth/login", {
      method: "POST",
      credentials: "same-origin",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        username: $("login-user").value.trim(),
        password: $("login-pass").value,
        otp_code: $("login-otp").value.trim(),
      }),
    });
    const data = await resp.json().catch(() => ({}));
    if (!resp.ok) {
      if (data.require_otp) {
        $("login-otp-wrap").classList.remove("hidden");
      }
      $("login-error").textContent = data.error || "登录失败";
      $("login-error").classList.remove("hidden");
      return;
    }
    hideLoginOverlay();
    await checkAuthAndBoot();
  } catch (err) {
    $("login-error").textContent = err.message;
    $("login-error").classList.remove("hidden");
  }
});

$("btn-logout").addEventListener("click", async () => {
  await fetch("/api/auth/logout", { method: "POST", credentials: "same-origin" });
  showLoginOverlay();
});

$("btn-start").addEventListener("click", async () => {
  try { await api("/api/service/start", { method: "POST" }); showToast("已发送启动指令"); setTimeout(refreshOverview, 900); }
  catch (e) { showToast(e.message, true); }
});
$("btn-stop").addEventListener("click", async () => {
  try { await api("/api/service/stop", { method: "POST" }); showToast("DBX 服务已停止"); setTimeout(refreshOverview, 500); }
  catch (e) { showToast(e.message, true); }
});
$("btn-restart").addEventListener("click", async () => {
  try { await api("/api/service/restart", { method: "POST" }); showToast("正在重启 DBX..."); setTimeout(refreshOverview, 1100); }
  catch (e) { showToast(e.message, true); }
});

$("btn-refresh-overview").addEventListener("click", () => refreshOverview().then(() => showToast("探测已刷新")));
$("btn-refresh-backups").addEventListener("click", () => refreshBackups().then(() => showToast("备份列表已刷新")));
$("settings-form").addEventListener("submit", (e) => { e.preventDefault(); saveSettings(true); });
$("btn-save-only").addEventListener("click", () => saveSettings(false));
$("btn-save-security").addEventListener("click", () => saveSettings(false));

$("btn-fill-host").addEventListener("click", () => {
  const port = isSinglePortMode(collectSettingsPayload().dbx)
    ? (window.location.port || (window.location.protocol === "https:" ? "443" : "80"))
    : ($("cfg-port").value || "4224");
  const hostPort = `${window.location.hostname}:${port}`;
  const cur = $("mcp-hosts").value.trim();
  if (!cur) $("mcp-hosts").value = hostPort;
  else if (!cur.includes(hostPort)) $("mcp-hosts").value = `${cur},${hostPort}`;
  formsDirty = true;
});

$("btn-rotate-mcp").addEventListener("click", async () => {
  try {
    if (!$("mcp-hosts").value.trim()) {
      const port = isSinglePortMode(collectSettingsPayload().dbx)
        ? (window.location.port || (window.location.protocol === "https:" ? "443" : "80"))
        : ($("cfg-port").value || "4224");
      $("mcp-hosts").value = `${window.location.hostname}:${port}`;
      await saveSettings(false);
    }
    const res = await api("/api/mcp/rotate-token", {
      method: "POST",
      body: JSON.stringify({ restart: true }),
    });
    populateForms(res.settings, true);
    renderMCPSnippet(res.settings.dbx, res.token);
    showToast("已生成新 MCP Token 并重启 DBX（请及时复制）");
  } catch (e) {
    showToast(e.message, true);
  }
});

$("btn-copy-mcp").addEventListener("click", () => window.copyText($("mcp-snippet").textContent));
$("btn-refresh-logs").addEventListener("click", refreshLogs);
$("btn-copy-logs").addEventListener("click", () => window.copyText($("logs-view").textContent));
$("log-filter").addEventListener("input", renderLogs);

setInterval(() => {
  if ($("login-overlay").classList.contains("hidden")) {
    refreshOverview().catch(() => {});
    if ($("log-autofollow").checked) refreshLogs();
  }
}, 5000);

checkAuthAndBoot();
