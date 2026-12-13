(() => {
  "use strict";

  const ICON_DEFS = {
    jellyfin: {
      bg: "linear-gradient(135deg, #aa5cc3 0%, #00a4dc 100%)",
      svg: '<svg viewBox="0 0 24 24" fill="currentColor"><path d="M12 2.5C9.2 2.5 3.3 13.6 4.7 16.5c1.4 2.9 13.2 2.9 14.6 0C20.7 13.6 14.8 2.5 12 2.5zm0 5.4c1.3 0 4 5.1 3.4 6.4-.6 1.3-6.2 1.3-6.8 0-.6-1.3 2.1-6.4 3.4-6.4z"/></svg>',
    },
    emby: {
      bg: "linear-gradient(135deg, #52b54b 0%, #2e8b57 100%)",
      svg: '<svg viewBox="0 0 24 24" fill="currentColor"><path d="M11.3 2.3 2.3 11.3a1 1 0 0 0 0 1.4l9 9a1 1 0 0 0 1.4 0l9-9a1 1 0 0 0 0-1.4l-9-9a1 1 0 0 0-1.4 0zM9.5 8.5l6.5 3.5-6.5 3.5v-7z"/></svg>',
    },
    plex: {
      bg: "linear-gradient(135deg, #e5a00d 0%, #c47900 100%)",
      svg: '<svg viewBox="0 0 24 24" fill="currentColor"><path d="M7 4h4.5l5.5 8-5.5 8H7l5.5-8L7 4z"/></svg>',
    },
    immich: {
      bg: "linear-gradient(135deg, #4250ff 0%, #e11d48 55%, #f59e0b 100%)",
      svg: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><rect x="3" y="4" width="18" height="16" rx="3"/><circle cx="9" cy="10" r="2"/><path d="m21 16-5-5-6 6-3-3-4 4"/></svg>',
    },
    photos: {
      bg: "linear-gradient(135deg, #ec4899 0%, #8b5cf6 100%)",
      svg: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><rect x="3" y="4" width="18" height="16" rx="3"/><circle cx="9" cy="10" r="2"/><path d="m21 16-5-5-6 6-3-3-4 4"/></svg>',
    },
    music: {
      bg: "linear-gradient(135deg, #f43f5e 0%, #fb7185 100%)",
      svg: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M9 18V5l12-2v13"/><circle cx="6" cy="18" r="3"/><circle cx="18" cy="16" r="3"/></svg>',
    },
    book: {
      bg: "linear-gradient(135deg, #d97706 0%, #b45309 100%)",
      svg: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M4 19.5A2.5 2.5 0 0 1 6.5 17H20"/><path d="M6.5 2H20v20H6.5A2.5 2.5 0 0 1 4 19.5v-15A2.5 2.5 0 0 1 6.5 2z"/></svg>',
    },
    video: {
      bg: "linear-gradient(135deg, #7c3aed 0%, #4f46e5 100%)",
      svg: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><rect x="2" y="5" width="20" height="14" rx="2.5"/><polygon points="10,9 16,12 10,15" fill="currentColor" stroke="none"/></svg>',
    },
    search: {
      bg: "linear-gradient(135deg, #0ea5e9 0%, #2563eb 100%)",
      svg: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2"><circle cx="11" cy="11" r="7"/><path d="m20 20-3.5-3.5"/></svg>',
    },
    qbittorrent: {
      bg: "linear-gradient(135deg, #38bdf8 0%, #1d4ed8 100%)",
      svg: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2"><path d="M12 4v12m0 0-4.5-4.5M12 16l4.5-4.5"/><path d="M5 19h14"/></svg>',
    },
    download: {
      bg: "linear-gradient(135deg, #0284c7 0%, #0369a1 100%)",
      svg: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2"><path d="M12 3v12m0 0-5-5m5 5 5-5"/><path d="M4 19h16"/></svg>',
    },
    alist: {
      bg: "linear-gradient(135deg, #06b6d4 0%, #3b82f6 100%)",
      svg: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2"><path d="M12 4 4.5 20h3.3l1.6-3.6h5.2L16.2 20h3.3L12 4zm-1.4 9.5L12 10l1.4 3.5h-2.8z" fill="currentColor" stroke="none"/></svg>',
    },
    cloud: {
      bg: "linear-gradient(135deg, #38bdf8 0%, #2563eb 100%)",
      svg: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M17.5 19H7a4.5 4.5 0 0 1-.4-9A6 6 0 0 1 18.2 8.5 4 4 0 0 1 17.5 19z"/></svg>',
    },
    nextcloud: {
      bg: "linear-gradient(135deg, #0082c9 0%, #005b96 100%)",
      svg: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2"><circle cx="12" cy="12" r="4.2"/><circle cx="5.2" cy="12" r="2.4"/><circle cx="18.8" cy="12" r="2.4"/></svg>',
    },
    folder: {
      bg: "linear-gradient(135deg, #f59e0b 0%, #ea580c 100%)",
      svg: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V7z"/></svg>',
    },
    sync: {
      bg: "linear-gradient(135deg, #0ea5e9 0%, #0d9488 100%)",
      svg: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M21 12a9 9 0 0 0-9-9 9 9 0 0 0-6.36 2.64L3 8"/><path d="M3 3v5h5"/><path d="M3 12a9 9 0 0 0 9 9 9 9 0 0 0 6.36-2.64L21 16"/><path d="M16 16h5v5"/></svg>',
    },
    vaultwarden: {
      bg: "linear-gradient(135deg, #175ddc 0%, #0f3d91 100%)",
      svg: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M12 3 4 6v6c0 5 3.4 8.4 8 10 4.6-1.6 8-5 8-10V6l-8-3z"/><path d="M12 7v11"/></svg>',
    },
    notes: {
      bg: "linear-gradient(135deg, #10b981 0%, #059669 100%)",
      svg: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z"/><polyline points="14 2 14 8 20 8"/><line x1="8" y1="13" x2="16" y2="13"/><line x1="8" y1="17" x2="13" y2="17"/></svg>',
    },
    doc: {
      bg: "linear-gradient(135deg, #ef4444 0%, #b91c1c 100%)",
      svg: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z"/><polyline points="14 2 14 8 20 8"/></svg>',
    },
    tools: {
      bg: "linear-gradient(135deg, #14b8a6 0%, #0f766e 100%)",
      svg: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M14.7 6.3a4 4 0 0 0-5.4 5.4l-5.6 5.6a1.5 1.5 0 0 0 2.1 2.1l5.6-5.6a4 4 0 0 0 5.4-5.4l-2.2 2.2-2.1-2.1 2.2-2.2z"/></svg>',
    },
    draw: {
      bg: "linear-gradient(135deg, #6366f1 0%, #4338ca 100%)",
      svg: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M12 19l7-7 3 3-7 7-3-3z"/><path d="M18 13l-1.5-7.5L2 2l3.5 14.5L13 18l5-5z"/></svg>',
    },
    rss: {
      bg: "linear-gradient(135deg, #f97316 0%, #ea580c 100%)",
      svg: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2"><path d="M4 11a9 9 0 0 1 9 9"/><path d="M4 4a16 16 0 0 1 16 16"/><circle cx="5" cy="19" r="1.5" fill="currentColor"/></svg>',
    },
    bookmark: {
      bg: "linear-gradient(135deg, #8b5cf6 0%, #6d28d9 100%)",
      svg: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M6 4h12a1 1 0 0 1 1 1v16l-7-4-7 4V5a1 1 0 0 1 1-1z"/></svg>',
    },
    homeassistant: {
      bg: "linear-gradient(135deg, #18bcf2 0%, #0284c7 100%)",
      svg: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="m3 10.5 9-7.5 9 7.5"/><path d="M5 9.5V20h14V9.5"/><path d="M12 20v-7m0 0-3-2.5M12 13l3-2.5"/></svg>',
    },
    flow: {
      bg: "linear-gradient(135deg, #ef4444 0%, #f97316 100%)",
      svg: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><circle cx="6" cy="6" r="2.5"/><circle cx="18" cy="12" r="2.5"/><circle cx="6" cy="18" r="2.5"/><path d="M8.5 6H12v6h3.5M8.5 18H12v-6"/></svg>',
    },
    camera: {
      bg: "linear-gradient(135deg, #475569 0%, #1e293b 100%)",
      svg: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M23 19a2 2 0 0 1-2 2H3a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h4l2-3h6l2 3h4a2 2 0 0 1 2 2z"/><circle cx="12" cy="13" r="4"/></svg>',
    },
    proxy: {
      bg: "linear-gradient(135deg, #10b981 0%, #0284c7 100%)",
      svg: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><circle cx="12" cy="12" r="9"/><path d="M3 12h18M12 3a14 14 0 0 1 0 18M12 3a14 14 0 0 0 0 18"/></svg>',
    },
    network: {
      bg: "linear-gradient(135deg, #0f766e 0%, #2563eb 100%)",
      svg: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><circle cx="12" cy="5" r="2.5"/><circle cx="5" cy="18" r="2.5"/><circle cx="19" cy="18" r="2.5"/><path d="M10.7 7.2 6.3 15.8M13.3 7.2l4.4 8.6M7.5 18h9"/></svg>',
    },
    shield: {
      bg: "linear-gradient(135deg, #16a34a 0%, #15803d 100%)",
      svg: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M12 3 4 6v6c0 5 3.4 8.4 8 10 4.6-1.6 8-5 8-10V6l-8-3z"/><path d="m9 12 2 2 4-4"/></svg>',
    },
    dashboard: {
      bg: "linear-gradient(135deg, #3b82f6 0%, #6366f1 100%)",
      svg: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><rect x="3" y="3" width="7" height="7" rx="1.5"/><rect x="14" y="3" width="7" height="7" rx="1.5"/><rect x="3" y="14" width="7" height="7" rx="1.5"/><rect x="14" y="14" width="7" height="7" rx="1.5"/></svg>',
    },
    ai: {
      bg: "linear-gradient(135deg, #8b5cf6 0%, #ec4899 100%)",
      svg: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M12 2l2.4 6.6L21 11l-6.6 2.4L12 20l-2.4-6.6L3 11l6.6-2.4L12 2z"/></svg>',
    },
    code: {
      bg: "linear-gradient(135deg, #334155 0%, #0f172a 100%)",
      svg: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2"><polyline points="16 18 22 12 16 6"/><polyline points="8 6 2 12 8 18"/></svg>',
    },
    portainer: {
      bg: "linear-gradient(135deg, #13bef9 0%, #0284c7 100%)",
      svg: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><rect x="3" y="11" width="5" height="4" rx="0.8"/><rect x="9.5" y="11" width="5" height="4" rx="0.8"/><rect x="9.5" y="5.5" width="5" height="4" rx="0.8"/><path d="M3 17.5c2 2.5 5 3.5 9 3.5s7-1.5 9-4.5c-1.5.5-3 .3-4-.5-1.2 1.2-3 1.5-5 1.5H3z"/></svg>',
    },
    docker: {
      bg: "linear-gradient(135deg, #2496ed 0%, #1d4ed8 100%)",
      svg: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><rect x="3" y="11" width="4.5" height="4" rx="0.6"/><rect x="8.8" y="11" width="4.5" height="4" rx="0.6"/><rect x="14.5" y="11" width="4.5" height="4" rx="0.6"/><rect x="8.8" y="6" width="4.5" height="4" rx="0.6"/><path d="M2.5 17.5C4.5 20 8 21 12 21c5 0 8.5-2 9.5-5-1.2.4-2.5.3-3.5-.3"/></svg>',
    },
    monitor: {
      bg: "linear-gradient(135deg, #10b981 0%, #047857 100%)",
      svg: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2"><polyline points="22 12 18 12 15 20 9 4 6 12 2 12"/></svg>',
    },
    terminal: {
      bg: "linear-gradient(135deg, #1e293b 0%, #0f172a 100%)",
      svg: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2"><polyline points="4 17 10 11 4 5"/><line x1="12" y1="19" x2="20" y2="19"/></svg>',
    },
    database: {
      bg: "linear-gradient(135deg, #64748b 0%, #334155 100%)",
      svg: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><ellipse cx="12" cy="5" rx="8" ry="3"/><path d="M4 5v14c0 1.66 3.58 3 8 3s8-1.34 8-3V5"/><path d="M4 12c0 1.66 3.58 3 8 3s8-1.34 8-3"/></svg>',
    },
  };

  const FALLBACK_GRADIENTS = [
    "linear-gradient(135deg, #2563eb 0%, #4f46e5 100%)",
    "linear-gradient(135deg, #0891b2 0%, #2563eb 100%)",
    "linear-gradient(135deg, #059669 0%, #0d9488 100%)",
    "linear-gradient(135deg, #7c3aed 0%, #db2777 100%)",
    "linear-gradient(135deg, #ea580c 0%, #d97706 100%)",
    "linear-gradient(135deg, #e11d48 0%, #f43f5e 100%)",
    "linear-gradient(135deg, #475569 0%, #1e293b 100%)",
  ];

  const STYLE_META = {
    sonoma: { label: "液态玻璃", swatch: "swatch-sonoma" },
    dsm: { label: "群晖原生", swatch: "swatch-dsm" },
    bento: { label: "极简暖白", swatch: "swatch-bento" },
    cyber: { label: "暗夜霓虹", swatch: "swatch-cyber" },
    nord: { label: "北欧极光", swatch: "swatch-nord" },
  };

  let realIcons = {};

  const state = {
    data: null,
    probes: {},
    dragKey: null,
    category: "全部",
    search: "",
    preferDomain: true,
    showStopped: true,
    showNonWeb: true,
    showHidden: false,
    viewMode: "grid",
    style: "sonoma",
    refreshTimer: null,
  };

  const $ = (id) => document.getElementById(id);

  function hashStr(str) {
    let h = 0;
    for (let i = 0; i < str.length; i++) {
      h = ((h << 5) - h + str.charCodeAt(i)) | 0;
    }
    return Math.abs(h);
  }

  function escapeHTML(str) {
    return String(str || "")
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;");
  }

  function resolveLanURL(app) {
    if (!app.port || app.port <= 0) return "";
    const proto = app.protocol === "https" ? "https" : "http";
    const host =
      (state.data && state.data.settings && state.data.settings.default_host && state.data.settings.default_host.trim()) ||
      window.location.hostname ||
      "localhost";
    const isDefaultPort = (proto === "http" && app.port === 80) || (proto === "https" && app.port === 443);
    const portPart = isDefaultPort ? "" : `:${app.port}`;
    const pathPart = app.path ? (app.path.startsWith("/") ? app.path : "/" + app.path) : "";
    return `${proto}://${host}${portPart}${pathPart}`;
  }

  function resolveAppURL(app) {
    if (app.url && app.url.trim()) {
      return app.url.trim();
    }
    if (app.proxy_url && app.proxy_url.trim()) {
      return app.proxy_url.trim();
    }
    if (state.preferDomain && app.domain_url && app.domain_url.trim()) {
      return app.domain_url.trim();
    }
    return resolveLanURL(app);
  }

  function renderIconHTML(app) {
    const icon = (app.icon || "").trim();
    if (icon.startsWith("http://") || icon.startsWith("https://") || icon.startsWith("/")) {
      return `<div class="app-icon-box real-icon"><img src="${escapeHTML(icon)}" alt="${escapeHTML(app.name)}" loading="lazy" /></div>`;
    }
    if (icon && realIcons[icon]) {
      return `<div class="app-icon-box real-icon"><img src="${escapeHTML(realIcons[icon])}" alt="${escapeHTML(app.name)}" loading="lazy" /></div>`;
    }
    if (icon && ICON_DEFS[icon]) {
      const def = ICON_DEFS[icon];
      return `<div class="app-icon-box" style="background: ${def.bg}">${def.svg}</div>`;
    }
    const grad = FALLBACK_GRADIENTS[hashStr(app.key || app.name) % FALLBACK_GRADIENTS.length];
    if (icon && [...icon].length <= 3) {
      return `<div class="app-icon-box" style="background: ${grad}">${escapeHTML(icon)}</div>`;
    }
    const initials = (app.name || app.container_name || "A").trim().slice(0, 2).toUpperCase();
    return `<div class="app-icon-box" style="background: ${grad}">${escapeHTML(initials)}</div>`;
  }

  function applyStyle(style) {
    const key = STYLE_META[style] ? style : "sonoma";
    state.style = key;
    document.documentElement.setAttribute("data-style", key);
    try {
      localStorage.setItem("syno_portal_style", key);
    } catch {}
    const meta = STYLE_META[key];
    const swatch = $("currentStyleSwatch");
    if (swatch) swatch.className = "style-swatch " + meta.swatch;
    const label = $("currentStyleLabel");
    if (label) label.textContent = meta.label;
    document.querySelectorAll("[data-style-pick]").forEach((el) => {
      el.classList.toggle("active", el.getAttribute("data-style-pick") === key);
    });
  }

  function showToast(msg) {
    const el = $("toast");
    el.textContent = msg;
    el.classList.remove("hidden");
    clearTimeout(showToast._t);
    showToast._t = setTimeout(() => el.classList.add("hidden"), 2600);
  }

  async function api(url, opts = {}) {
    const res = await fetch(url, opts);
    if (res.status === 401) {
      window.location.href = "/login?next=" + encodeURIComponent(window.location.pathname + window.location.search);
      throw new Error("需要登录");
    }
    const data = await res.json().catch(() => ({}));
    if (!res.ok) {
      throw new Error(data.error || `HTTP ${res.status}`);
    }
    return data;
  }

  async function fetchPortal(silent = false) {
    const btn = $("btnRefresh");
    if (!silent) btn.classList.add("spinning");
    try {
      const data = await api("/api/portal");
      const firstLoad = !state.data;
      state.data = data;

      if (firstLoad && data.settings) {
        state.preferDomain = data.settings.prefer_domain !== false;
        state.showStopped = !!data.settings.show_stopped;
        state.showNonWeb = !!data.settings.show_non_web;
        state.viewMode = data.settings.view_mode || "grid";
        $("togglePreferDomain").checked = state.preferDomain;
        $("toggleShowStopped").checked = state.showStopped;
        $("toggleShowNonWeb").checked = state.showNonWeb;
        applyStyle(data.settings.style || "sonoma");
        scheduleAutoRefresh(data.settings.auto_refresh_sec);
      }

      renderAll();
      fetchProbes(!silent);
    } catch (err) {
      showToast("加载失败：" + err.message);
    } finally {
      btn.classList.remove("spinning");
    }
  }

  async function fetchProbes(force = false) {
    try {
      const res = await fetch(force ? "/api/probe?force=1" : "/api/probe");
      if (!res.ok) return;
      const d = await res.json();
      if (d && d.probes) {
        state.probes = d.probes;
        renderAll();
      }
    } catch {}
  }

  function scheduleAutoRefresh(sec) {
    if (state.refreshTimer) {
      clearInterval(state.refreshTimer);
      state.refreshTimer = null;
    }
    if (sec && sec > 0) {
      state.refreshTimer = setInterval(() => {
        if (!document.hidden && $("editModal").classList.contains("hidden") && $("settingsModal").classList.contains("hidden")) {
          fetchPortal(true);
        }
      }, sec * 1000);
    }
  }

  function getFilteredApps() {
    if (!state.data || !state.data.apps) return [];
    const q = state.search.trim().toLowerCase();
    return state.data.apps.filter((app) => {
      if (app.hidden && !state.showHidden) return false;
      if (app.source === "docker") {
        if (app.state !== "running" && !state.showStopped) return false;
        if (!app.is_web_app && !state.showNonWeb) return false;
      }
      if (state.category !== "全部" && app.category !== state.category) return false;
      if (q) {
        const hay = `${app.name} ${app.container_name || ""} ${app.image || ""} ${app.category || ""} ${app.port || ""} ${app.description || ""}`.toLowerCase();
        if (!hay.includes(q)) return false;
      }
      return true;
    });
  }

  function renderAll() {
    if (!state.data) return;
    const { engine, settings, apps, stats } = state.data;

    const title = settings.portal_title || "Docker 应用门户";
    $("portalTitle").textContent = title;
    document.title = title;

    const logoutBtn = $("btnLogout");
    if (logoutBtn) {
      if (state.data.auth_user) {
        logoutBtn.classList.remove("hidden");
        logoutBtn.title = `当前用户：${state.data.auth_user}（点击退出登录）`;
      } else {
        logoutBtn.classList.add("hidden");
      }
    }

    // Header summary
    if (engine.connected) {
      const ver = engine.docker_version ? ` · Docker ${engine.docker_version}` : "";
      $("statusSummary").innerHTML = `<span class="dot-inline"></span>运行中 ${stats.running} / 总计 ${stats.total}${stats.custom ? ` · 自定义 ${stats.custom}` : ""}${ver}`;
      $("engineBanner").classList.add("hidden");
    } else {
      $("statusSummary").innerHTML = `<span class="dot-inline offline"></span>Docker 未连接`;
      $("engineBanner").classList.remove("hidden");
      $("bannerMessage").textContent = engine.error_message || "无法连接到 Docker Engine。";
      if (engine.error_code === "permission_denied") {
        $("bannerPermissionHelp").classList.remove("hidden");
      } else {
        $("bannerPermissionHelp").classList.add("hidden");
      }
    }

    // Categories
    const visibleBeforeCat = apps.filter((app) => {
      if (app.hidden && !state.showHidden) return false;
      if (app.source === "docker") {
        if (app.state !== "running" && !state.showStopped) return false;
        if (!app.is_web_app && !state.showNonWeb) return false;
      }
      return true;
    });

    const catMap = new Map();
    catMap.set("全部", visibleBeforeCat.length);
    for (const app of visibleBeforeCat) {
      const cat = app.category || "其他应用";
      catMap.set(cat, (catMap.get(cat) || 0) + 1);
    }
    if (!catMap.has(state.category)) {
      state.category = "全部";
    }

    const tabsHTML = [];
    for (const [cat, count] of catMap.entries()) {
      const active = cat === state.category ? "active" : "";
      tabsHTML.push(
        `<button class="cat-pill ${active}" data-cat="${escapeHTML(cat)}">${escapeHTML(cat)}<span class="cat-count">${count}</span></button>`
      );
    }
    $("categoryTabs").innerHTML = tabsHTML.join("");

    // Grid
    const grid = $("appGrid");
    grid.classList.toggle("card-mode", state.viewMode === "card");

    const filtered = getFilteredApps();
    if (filtered.length === 0) {
      grid.innerHTML = "";
      $("emptyState").classList.remove("hidden");
    } else {
      $("emptyState").classList.add("hidden");
      grid.innerHTML = filtered.map((app) => renderTile(app)).join("");
    }

    $("footerMeta").textContent = `上次更新：${new Date().toLocaleTimeString()}`;
  }

  function renderTile(app) {
    const targetURL = resolveAppURL(app);
    const isRunning = app.state === "running";
    const probe = state.probes[app.key];
    let statusClass = isRunning ? "running" : app.state === "restarting" || app.state === "paused" ? "restarting" : "stopped";
    if (isRunning && probe && !probe.reachable) {
      statusClass = "restarting";
    }
    const classes = ["app-tile"];
    if (!isRunning) classes.push("stopped");
    if (app.hidden) classes.push("is-hidden");

    const usingDomain = !app.url && !app.proxy_url && state.preferDomain && !!app.domain_url;
    const subText = targetURL
      ? app.proxy_url && !app.url
        ? `:${app.port} · 自动密钥`
        : usingDomain
          ? targetURL.replace(/^https?:\/\//, "").replace(/\/.*$/, "")
          : app.port > 0 && !app.url
            ? `:${app.port}`
            : targetURL.replace(/^https?:\/\//, "").replace(/\/$/, "")
      : app.source === "docker"
        ? "未配置端口"
        : "";

    const probeText = probe
      ? probe.reachable
        ? `可达 · ${probe.latency_ms}ms`
        : "端口暂未响应"
      : "";

    const tooltip = targetURL
      ? `${app.name}\n点击新标签页打开：${targetURL}${app.status ? `\n状态：${app.status}` : ""}${probeText ? `\n健康探测：${probeText}` : ""}`
      : `${app.name}\n未检测到 Web 端口，点击配置访问地址`;

    const pinHTML = app.pinned ? `<span class="pin-badge" title="已置顶">★</span>` : "";

    const editBtn = `
      <button class="tile-edit-btn" type="button" data-edit-key="${escapeHTML(app.key)}" title="编辑应用">
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
          <path d="M12 20h9"/><path d="M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4Z"/>
        </svg>
      </button>`;

    const infoHTML =
      state.viewMode === "card"
        ? `<div class="app-info">
             <div class="app-name">${escapeHTML(app.name)}</div>
             <div class="app-meta-line">${escapeHTML(app.description || app.image || targetURL || "未配置端口")}</div>
             <div class="app-meta-line">${escapeHTML(subText)}${probeText ? ` · ${escapeHTML(probeText)}` : ""}${app.status ? ` · ${escapeHTML(app.status)}` : ""}</div>
           </div>`
        : `<div class="app-name">${escapeHTML(app.name)}</div>
           <div class="app-sub">${escapeHTML(subText)}</div>`;

    const hrefAttr = targetURL ? `href="${escapeHTML(targetURL)}" target="_blank" rel="noopener noreferrer"` : `href="#" data-configure-key="${escapeHTML(app.key)}"`;

    return `
      <a class="${classes.join(" ")}" ${hrefAttr} draggable="true" data-key="${escapeHTML(app.key)}" title="${escapeHTML(tooltip)}">
        ${editBtn}
        <div class="app-icon-wrap">
          ${renderIconHTML(app)}
          ${pinHTML}
          <span class="status-dot ${statusClass}" title="${escapeHTML(probeText || app.status || app.state)}"></span>
        </div>
        ${infoHTML}
      </a>`;
  }

  function renderIconPicker(selected, filter = "") {
    const picker = $("iconPicker");
    const q = filter.trim().toLowerCase();
    const items = [];
    for (const [key, url] of Object.entries(realIcons)) {
      if (q && !key.toLowerCase().includes(q)) continue;
      const sel = key === selected ? "selected" : "";
      items.push(`<button type="button" class="icon-opt real-opt ${sel}" data-pick-icon="${escapeHTML(key)}" title="${escapeHTML(key)}"><img src="${escapeHTML(url)}" alt="${escapeHTML(key)}" loading="lazy" /></button>`);
    }
    for (const [key, def] of Object.entries(ICON_DEFS)) {
      if (realIcons[key]) continue;
      if (q && !key.toLowerCase().includes(q)) continue;
      const sel = key === selected ? "selected" : "";
      items.push(`<button type="button" class="icon-opt ${sel}" data-pick-icon="${key}" title="${key}" style="background:${def.bg}">${def.svg}</button>`);
    }
    picker.innerHTML = items.length ? items.join("") : `<div style="grid-column:1/-1;font-size:12px;color:var(--text-muted);padding:6px">无匹配图标</div>`;
  }

  function openEditModal(app) {
    const isCustom = !app || app.source === "custom";
    $("editModalTitle").textContent = !app ? "添加自定义应用" : isCustom ? "编辑自定义应用" : `编辑容器：${app.container_name}`;
    $("editKey").value = app ? app.key : "";
    $("editSource").value = isCustom ? "custom" : "docker";
    $("editCustomId").value = app && app.custom_id ? app.custom_id : "";

    $("editName").value = app ? app.name : "";
    $("editCategory").value = app ? app.category : "自定义";
    $("editDesc").value = app ? app.description || "" : "";
    $("editIcon").value = app ? app.icon || "" : "";
    $("editPinned").checked = app ? !!app.pinned : false;
    $("editHidden").checked = app ? !!app.hidden : false;

    if (isCustom) {
      $("dockerPortSection").classList.add("hidden");
      $("editApiKeyWrap").classList.add("hidden");
      $("editHiddenWrap").classList.add("hidden");
      $("dockerMetaInfo").classList.add("hidden");
      $("btnResetOverride").classList.add("hidden");
      $("btnDeleteCustom").classList.toggle("hidden", !app);
      $("editUrlLabel").textContent = "访问地址 *";
      $("editUrl").required = true;
      $("editUrl").value = app ? app.url || "" : "";
    } else {
      $("dockerPortSection").classList.remove("hidden");
      $("editApiKeyWrap").classList.remove("hidden");
      $("editHiddenWrap").classList.remove("hidden");
      $("btnDeleteCustom").classList.add("hidden");
      $("btnResetOverride").classList.toggle("hidden", !app.has_override);
      $("editUrlLabel").textContent = "完整自定义地址（填写后优先于上方端口）";
      $("editUrl").required = false;
      $("editProtocol").value = app.protocol === "https" ? "https" : "http";
      $("editPort").value = app.port > 0 ? String(app.port) : "";
      $("editPath").value = app.path || "";
      $("editUrl").value = app.url || "";
      $("editApiKey").value = "";
      $("editApiKey").placeholder = app.has_auto_key
        ? "已启用自动填充密钥（留空保持不变，填入新值可覆盖）"
        : "留空则尝试自动从容器读取；填入后打开即自动填充并登录";

      const portsRow = $("detectedPortsRow");
      const chips = [];
      if (app.domain_url) {
        chips.push(`<button type="button" class="port-chip" data-pick-url="${escapeHTML(app.domain_url)}">🌐 DSM反代：${escapeHTML(app.domain_url)}</button>`);
      }
      if (app.ports && app.ports.length > 0) {
        app.ports.forEach((p) => {
          chips.push(`<button type="button" class="port-chip" data-pick-port="${p.public_port}">:${p.public_port} → ${p.private_port}/${p.type}</button>`);
        });
      }
      if (chips.length > 0) {
        portsRow.classList.remove("hidden");
        portsRow.innerHTML = `<span>已检测入口：</span>` + chips.join("");
      } else {
        portsRow.classList.add("hidden");
        portsRow.innerHTML = "";
      }

      const meta = $("dockerMetaInfo");
      meta.classList.remove("hidden");
      meta.innerHTML =
        `容器：${escapeHTML(app.container_name)} (${escapeHTML(app.container_id)})<br>` +
        `镜像：${escapeHTML(app.image)}<br>` +
        `网络：${escapeHTML(app.network_mode || "-")} · 状态：${escapeHTML(app.status || app.state)}`;
    }

    $("iconSearchInput").value = "";
    renderIconPicker($("editIcon").value.trim(), "");
    $("editModal").classList.remove("hidden");
    $("editName").focus();
  }

  function openSettingsModal() {
    const s = (state.data && state.data.settings) || {};
    const a = s.auth || {};
    $("setTitle").value = s.portal_title || "Docker 应用门户";
    $("setEndpoint").value = s.docker_endpoint || "unix:///var/run/docker.sock";
    $("setDefaultHost").value = s.default_host || "";
    $("setRefresh").value = s.auto_refresh_sec ?? 30;
    $("setStyle").value = s.style || "sonoma";
    $("setViewMode").value = s.view_mode || "grid";
    $("setPreferDomain").checked = s.prefer_domain !== false;
    $("setShowStopped").checked = !!s.show_stopped;
    $("setShowNonWeb").checked = !!s.show_non_web;
    $("setAuthEnabled").checked = a.enabled !== false;
    $("setAuthExternalOnly").checked = a.external_only !== false;
    $("setAuthMode").value = a.mode || "dsm";
    $("setAuthAllowedUsers").value = a.allowed_users || "";
    $("setOidcIssuer").value = a.oidc_issuer || "";
    $("setOidcClientId").value = a.oidc_client_id || "";
    $("setOidcClientSecret").value = "";
    $("setOidcRedirect").value = a.oidc_redirect_url || "";
    $("oidcConfigSection").classList.toggle("hidden", $("setAuthMode").value !== "oidc");
    $("settingsModal").classList.remove("hidden");
  }

  function closeModal(id) {
    $(id).classList.add("hidden");
  }

  // Event bindings
  function bindEvents() {
    $("searchInput").addEventListener("input", (e) => {
      state.search = e.target.value;
      renderAll();
    });

    $("searchInput").addEventListener("keydown", (e) => {
      if (e.key === "Enter") {
        const list = getFilteredApps();
        if (list.length > 0) {
          const url = resolveAppURL(list[0]);
          if (url) {
            e.preventDefault();
            window.open(url, "_blank", "noopener,noreferrer");
            showToast(`正在打开 ${list[0].name}`);
          }
        }
      }
    });

    $("iconSearchInput").addEventListener("input", (e) => {
      renderIconPicker($("editIcon").value.trim(), e.target.value);
    });

    // Drag-and-Drop Reordering
    const grid = $("appGrid");
    grid.addEventListener("dragstart", (e) => {
      const tile = e.target.closest(".app-tile[data-key]");
      if (!tile) return;
      state.dragKey = tile.getAttribute("data-key");
      tile.classList.add("dragging");
      e.dataTransfer.effectAllowed = "move";
      e.dataTransfer.setData("text/plain", state.dragKey);
    });
    grid.addEventListener("dragend", () => {
      state.dragKey = null;
      grid.querySelectorAll(".dragging,.drag-over").forEach((el) => el.classList.remove("dragging", "drag-over"));
    });
    grid.addEventListener("dragover", (e) => {
      const tile = e.target.closest(".app-tile[data-key]");
      if (!tile || !state.dragKey) return;
      e.preventDefault();
      e.dataTransfer.dropEffect = "move";
      grid.querySelectorAll(".drag-over").forEach((el) => el.classList.remove("drag-over"));
      if (tile.getAttribute("data-key") !== state.dragKey) {
        tile.classList.add("drag-over");
      }
    });
    grid.addEventListener("drop", async (e) => {
      const tile = e.target.closest(".app-tile[data-key]");
      if (!tile || !state.dragKey) return;
      e.preventDefault();
      const targetKey = tile.getAttribute("data-key");
      const fromKey = state.dragKey;
      state.dragKey = null;
      if (!targetKey || targetKey === fromKey) return;

      const visible = getFilteredApps().map((a) => a.key);
      const fromIdx = visible.indexOf(fromKey);
      const toIdx = visible.indexOf(targetKey);
      if (fromIdx < 0 || toIdx < 0) return;
      visible.splice(fromIdx, 1);
      visible.splice(toIdx, 0, fromKey);

      const orderMap = {};
      visible.forEach((k, i) => {
        orderMap[k] = i + 1;
      });
      try {
        await api("/api/order", {
          method: "PUT",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify(orderMap),
        });
        showToast("图标排序已保存");
        fetchPortal(true);
      } catch (err) {
        showToast("保存排序失败：" + err.message);
      }
    });

    // Right-Click Context Menu
    const ctxMenu = $("contextMenu");
    function hideCtxMenu() {
      ctxMenu.classList.add("hidden");
    }
    document.addEventListener("click", hideCtxMenu);
    document.addEventListener("scroll", hideCtxMenu, true);

    grid.addEventListener("contextmenu", (e) => {
      const tile = e.target.closest(".app-tile[data-key]");
      if (!tile || !state.data) return;
      e.preventDefault();
      const key = tile.getAttribute("data-key");
      const app = state.data.apps.find((a) => a.key === key);
      if (!app) return;

      const primaryURL = resolveAppURL(app);
      const lanURL = resolveLanURL(app);
      const items = [];
      if (primaryURL) {
        items.push(`<button class="ctx-item" data-ctx="open" data-url="${escapeHTML(primaryURL)}">🔗 新标签页打开</button>`);
      }
      if (app.domain_url && app.domain_url !== primaryURL) {
        items.push(`<button class="ctx-item" data-ctx="open" data-url="${escapeHTML(app.domain_url)}">🌐 用反代域名打开</button>`);
      }
      if (lanURL && lanURL !== primaryURL) {
        items.push(`<button class="ctx-item" data-ctx="open" data-url="${escapeHTML(lanURL)}">🏠 用局域网地址打开</button>`);
      }
      if (primaryURL) {
        items.push(`<button class="ctx-item" data-ctx="copy" data-url="${escapeHTML(primaryURL)}">📋 复制访问地址</button>`);
      }
      items.push(`<div class="ctx-sep"></div>`);
      items.push(`<button class="ctx-item" data-ctx="pin" data-key="${escapeHTML(app.key)}">${app.pinned ? "☆ 取消置顶" : "★ 置顶显示"}</button>`);
      items.push(`<button class="ctx-item" data-ctx="edit" data-key="${escapeHTML(app.key)}">✎ 编辑应用</button>`);
      if (app.source === "docker") {
        items.push(`<button class="ctx-item danger" data-ctx="hide" data-key="${escapeHTML(app.key)}">${app.hidden ? "👁 取消隐藏" : "🙈 在门户中隐藏"}</button>`);
      }
      ctxMenu.innerHTML = items.join("");
      ctxMenu.classList.remove("hidden");
      const x = Math.min(e.clientX, window.innerWidth - ctxMenu.offsetWidth - 12);
      const y = Math.min(e.clientY, window.innerHeight - ctxMenu.offsetHeight - 12);
      ctxMenu.style.left = Math.max(8, x) + "px";
      ctxMenu.style.top = Math.max(8, y) + "px";
    });

    ctxMenu.addEventListener("click", async (e) => {
      const btn = e.target.closest("[data-ctx]");
      if (!btn) return;
      const act = btn.getAttribute("data-ctx");
      const key = btn.getAttribute("data-key");
      const url = btn.getAttribute("data-url");
      hideCtxMenu();

      if (act === "open" && url) {
        window.open(url, "_blank", "noopener,noreferrer");
      } else if (act === "copy" && url) {
        navigator.clipboard.writeText(url).then(() => showToast("地址已复制")).catch(() => showToast("复制失败"));
      } else if (act === "edit" && key) {
        const app = state.data.apps.find((a) => a.key === key);
        if (app) openEditModal(app);
      } else if ((act === "pin" || act === "hide") && key) {
        const app = state.data.apps.find((a) => a.key === key);
        if (!app) return;
        if (app.source === "custom") {
          await api("/api/custom-apps", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({
              id: app.custom_id,
              name: app.name,
              url: app.url,
              icon: app.icon,
              category: app.category,
              description: app.description,
              pinned: act === "pin" ? !app.pinned : app.pinned,
              order: app.order,
            }),
          });
        } else {
          await api(`/api/overrides/${encodeURIComponent(key)}`, {
            method: "PUT",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({
              name: app.has_override ? app.name : "",
              url: app.url || "",
              protocol: app.protocol,
              port: app.port,
              path: app.path || "",
              icon: app.icon || "",
              category: app.category || "",
              description: app.description || "",
              pinned: act === "pin" ? !app.pinned : app.pinned,
              hidden: act === "hide" ? !app.hidden : app.hidden,
              order: app.order,
            }),
          });
        }
        showToast(act === "pin" ? (app.pinned ? "已取消置顶" : "已置顶") : (app.hidden ? "已取消隐藏" : "已隐藏"));
        fetchPortal(true);
      }
    });

    // Import config backup JSON
    $("importConfigInput").addEventListener("change", async (e) => {
      const file = e.target.files && e.target.files[0];
      if (!file) return;
      try {
        const text = await file.text();
        await api("/api/config/import", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: text,
        });
        closeModal("settingsModal");
        showToast("配置备份已导入并恢复");
        fetchPortal(false);
      } catch (err) {
        showToast("导入失败：" + err.message);
      } finally {
        e.target.value = "";
      }
    });

    document.addEventListener("keydown", (e) => {
      if ((e.key === "/" || ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k")) &&
          document.activeElement.tagName !== "INPUT" &&
          document.activeElement.tagName !== "TEXTAREA") {
        e.preventDefault();
        $("searchInput").focus();
      } else if (e.key === "Escape") {
        if (!$("editModal").classList.contains("hidden")) {
          closeModal("editModal");
        } else if (!$("settingsModal").classList.contains("hidden")) {
          closeModal("settingsModal");
        } else if (state.search) {
          state.search = "";
          $("searchInput").value = "";
          renderAll();
        }
      }
    });

    $("categoryTabs").addEventListener("click", (e) => {
      const btn = e.target.closest("[data-cat]");
      if (!btn) return;
      state.category = btn.getAttribute("data-cat");
      renderAll();
    });

    $("togglePreferDomain").addEventListener("change", (e) => {
      state.preferDomain = e.target.checked;
      renderAll();
      if (state.data && state.data.settings) {
        state.data.settings.prefer_domain = state.preferDomain;
        api("/api/settings", {
          method: "PUT",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify(state.data.settings),
        }).catch(() => {});
      }
    });
    $("toggleShowStopped").addEventListener("change", (e) => {
      state.showStopped = e.target.checked;
      renderAll();
    });
    $("toggleShowNonWeb").addEventListener("change", (e) => {
      state.showNonWeb = e.target.checked;
      renderAll();
    });
    $("toggleShowHidden").addEventListener("change", (e) => {
      state.showHidden = e.target.checked;
      renderAll();
    });

    $("btnViewMode").addEventListener("click", async () => {
      state.viewMode = state.viewMode === "grid" ? "card" : "grid";
      renderAll();
      if (state.data && state.data.settings) {
        state.data.settings.view_mode = state.viewMode;
        api("/api/settings", {
          method: "PUT",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify(state.data.settings),
        }).catch(() => {});
      }
    });

    $("btnStyleMenu").addEventListener("click", (e) => {
      e.stopPropagation();
      $("stylePopover").classList.toggle("hidden");
    });

    $("stylePopover").addEventListener("click", (e) => {
      const btn = e.target.closest("[data-style-pick]");
      if (!btn) return;
      const chosen = btn.getAttribute("data-style-pick");
      applyStyle(chosen);
      $("stylePopover").classList.add("hidden");
      showToast(`已切换为「${STYLE_META[chosen].label}」风格`);
      if (state.data && state.data.settings) {
        state.data.settings.style = chosen;
        api("/api/settings", {
          method: "PUT",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify(state.data.settings),
        }).catch(() => {});
      }
    });

    document.addEventListener("click", (e) => {
      if (!e.target.closest("#styleSwitcher")) {
        $("stylePopover").classList.add("hidden");
      }
    });

    $("btnRefresh").addEventListener("click", () => fetchPortal(false));
    $("btnBannerRetry").addEventListener("click", () => fetchPortal(false));
    $("btnBannerSettings").addEventListener("click", openSettingsModal);
    $("btnSettings").addEventListener("click", openSettingsModal);
    $("btnAddCustom").addEventListener("click", () => openEditModal(null));
    $("btnLogout").addEventListener("click", async () => {
      await fetch("/api/auth/logout", { method: "POST" }).catch(() => {});
      window.location.href = "/login";
    });
    $("setAuthMode").addEventListener("change", (e) => {
      $("oidcConfigSection").classList.toggle("hidden", e.target.value !== "oidc");
    });

    $("btnCopySetupCmd").addEventListener("click", async () => {
      const txt = $("setupCmd").textContent;
      try {
        await navigator.clipboard.writeText(txt);
        showToast("授权命令已复制到剪贴板");
      } catch {
        showToast("复制失败，请手动选中命令复制");
      }
    });

    // Grid click delegation (edit button or unconfigured container)
    $("appGrid").addEventListener("click", (e) => {
      const editBtn = e.target.closest("[data-edit-key]");
      if (editBtn) {
        e.preventDefault();
        e.stopPropagation();
        const key = editBtn.getAttribute("data-edit-key");
        const app = state.data.apps.find((a) => a.key === key);
        if (app) openEditModal(app);
        return;
      }
      const cfgLink = e.target.closest("[data-configure-key]");
      if (cfgLink) {
        e.preventDefault();
        const key = cfgLink.getAttribute("data-configure-key");
        const app = state.data.apps.find((a) => a.key === key);
        if (app) {
          showToast("该容器未自动检测到 Web 端口，请手动指定端口或地址");
          openEditModal(app);
        }
      }
    });

    // Modal close buttons & backdrop click
    document.querySelectorAll("[data-close]").forEach((btn) => {
      btn.addEventListener("click", () => closeModal(btn.getAttribute("data-close")));
    });
    ["editModal", "settingsModal"].forEach((id) => {
      $(id).addEventListener("click", (e) => {
        if (e.target.id === id) closeModal(id);
      });
    });

    // Icon picker & detected port chips
    $("iconPicker").addEventListener("click", (e) => {
      const btn = e.target.closest("[data-pick-icon]");
      if (!btn) return;
      const val = btn.getAttribute("data-pick-icon");
      $("editIcon").value = val;
      renderIconPicker(val);
    });

    $("detectedPortsRow").addEventListener("click", (e) => {
      const urlBtn = e.target.closest("[data-pick-url]");
      if (urlBtn) {
        $("editUrl").value = urlBtn.getAttribute("data-pick-url");
        return;
      }
      const btn = e.target.closest("[data-pick-port]");
      if (!btn) return;
      $("editPort").value = btn.getAttribute("data-pick-port");
      $("editUrl").value = "";
    });

    // Upload custom icon
    $("iconFileInput").addEventListener("change", async (e) => {
      const file = e.target.files && e.target.files[0];
      if (!file) return;
      const fd = new FormData();
      fd.append("file", file);
      try {
        const res = await api("/api/icons/upload", { method: "POST", body: fd });
        $("editIcon").value = res.url;
        renderIconPicker("");
        showToast("图标上传成功");
      } catch (err) {
        showToast("上传失败：" + err.message);
      } finally {
        e.target.value = "";
      }
    });

    // Save edit / custom app form
    $("editForm").addEventListener("submit", async (e) => {
      e.preventDefault();
      const source = $("editSource").value;
      try {
        if (source === "custom") {
          const payload = {
            id: $("editCustomId").value.trim(),
            name: $("editName").value.trim(),
            url: $("editUrl").value.trim(),
            icon: $("editIcon").value.trim(),
            category: $("editCategory").value.trim() || "自定义",
            description: $("editDesc").value.trim(),
            api_key: $("editApiKey").value.trim(),
            pinned: $("editPinned").checked,
          };
          await api("/api/custom-apps", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify(payload),
          });
          showToast("自定义应用已保存");
        } else {
          const key = $("editKey").value;
          const portVal = parseInt($("editPort").value, 10);
          const payload = {
            name: $("editName").value.trim(),
            url: $("editUrl").value.trim(),
            protocol: $("editProtocol").value,
            port: Number.isFinite(portVal) && portVal > 0 ? portVal : 0,
            path: $("editPath").value.trim(),
            icon: $("editIcon").value.trim(),
            category: $("editCategory").value.trim(),
            description: $("editDesc").value.trim(),
            api_key: $("editApiKey").value.trim(),
            pinned: $("editPinned").checked,
            hidden: $("editHidden").checked,
          };
          await api(`/api/overrides/${encodeURIComponent(key)}`, {
            method: "PUT",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify(payload),
          });
          showToast("应用配置已保存");
        }
        closeModal("editModal");
        fetchPortal(false);
      } catch (err) {
        showToast("保存失败：" + err.message);
      }
    });

    $("btnResetOverride").addEventListener("click", async () => {
      const key = $("editKey").value;
      if (!key) return;
      try {
        await api(`/api/overrides/${encodeURIComponent(key)}`, { method: "DELETE" });
        closeModal("editModal");
        showToast("已恢复自动识别配置");
        fetchPortal(false);
      } catch (err) {
        showToast("重置失败：" + err.message);
      }
    });

    $("btnDeleteCustom").addEventListener("click", async () => {
      const id = $("editCustomId").value;
      if (!id) return;
      try {
        await api(`/api/custom-apps/${encodeURIComponent(id)}`, { method: "DELETE" });
        closeModal("editModal");
        showToast("自定义应用已删除");
        fetchPortal(false);
      } catch (err) {
        showToast("删除失败：" + err.message);
      }
    });

    // Save settings
    $("settingsForm").addEventListener("submit", async (e) => {
      e.preventDefault();
      const refreshVal = parseInt($("setRefresh").value, 10);
      const payload = {
        portal_title: $("setTitle").value.trim() || "Docker 应用门户",
        docker_endpoint: $("setEndpoint").value.trim() || "unix:///var/run/docker.sock",
        default_host: $("setDefaultHost").value.trim(),
        default_protocol: "http",
        prefer_domain: $("setPreferDomain").checked,
        show_stopped: $("setShowStopped").checked,
        show_non_web: $("setShowNonWeb").checked,
        view_mode: $("setViewMode").value,
        theme: "auto",
        style: $("setStyle").value,
        auto_refresh_sec: Number.isFinite(refreshVal) && refreshVal >= 0 ? refreshVal : 30,
        auth: {
          enabled: $("setAuthEnabled").checked,
          external_only: $("setAuthExternalOnly").checked,
          mode: $("setAuthMode").value,
          dsm_url: (state.data && state.data.settings && state.data.settings.auth && state.data.settings.auth.dsm_url) || "http://127.0.0.1:5000",
          session_hours: (state.data && state.data.settings && state.data.settings.auth && state.data.settings.auth.session_hours) || 168,
          allowed_users: $("setAuthAllowedUsers").value.trim(),
          oidc_issuer: $("setOidcIssuer").value.trim(),
          oidc_client_id: $("setOidcClientId").value.trim(),
          oidc_client_secret: $("setOidcClientSecret").value.trim(),
          oidc_redirect_url: $("setOidcRedirect").value.trim(),
        },
      };
      try {
        const updated = await api("/api/settings", {
          method: "PUT",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify(payload),
        });
        state.preferDomain = updated.prefer_domain !== false;
        state.showStopped = updated.show_stopped;
        state.showNonWeb = updated.show_non_web;
        state.viewMode = updated.view_mode;
        $("togglePreferDomain").checked = state.preferDomain;
        $("toggleShowStopped").checked = state.showStopped;
        $("toggleShowNonWeb").checked = state.showNonWeb;
        applyStyle(updated.style);
        scheduleAutoRefresh(updated.auto_refresh_sec);
        closeModal("settingsModal");
        showToast("门户设置已保存");
        fetchPortal(false);
      } catch (err) {
        showToast("保存设置失败：" + err.message);
      }
    });
  }

  applyStyle(localStorage.getItem("syno_portal_style") || "sonoma");
  bindEvents();
  fetch("/app-icons/manifest.json")
    .then((r) => (r.ok ? r.json() : {}))
    .then((m) => {
      realIcons = m || {};
    })
    .catch(() => {})
    .finally(() => fetchPortal(false));
})();
