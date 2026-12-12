(() => {
  const state = {
    instances: [],
    activeId: null,
    activeTab: 'dashboard',
    snapshot: null,
    activeMeta: null,
    configLoadedForId: null,
    settingsLoaded: false,
    pollTimer: null,
    logTimer: null,
    rawLogContent: '',
  };

  const $ = (id) => document.getElementById(id);

  function toast(msg, type = 'ok') {
    const el = document.createElement('div');
    el.className = `toast ${type}`;
    el.textContent = msg;
    $('toastContainer').appendChild(el);
    setTimeout(() => el.remove(), 3600);
  }

  async function api(path, opts = {}) {
    const res = await fetch(path, {
      headers: { 'Content-Type': 'application/json', ...(opts.headers || {}) },
      ...opts,
    });
    const text = await res.text();
    let data = {};
    try { data = text ? JSON.parse(text) : {}; } catch (_) { data = { raw: text }; }
    if (!res.ok) {
      throw new Error(data.error || `HTTP ${res.status}`);
    }
    return data;
  }

  function esc(s) {
    return String(s ?? '')
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;');
  }

  function fmtBytes(n) {
    const v = Number(n) || 0;
    if (v < 1024) return `${v.toFixed(0)} B`;
    if (v < 1024 ** 2) return `${(v / 1024).toFixed(1)} KB`;
    if (v < 1024 ** 3) return `${(v / 1024 ** 2).toFixed(2)} MB`;
    return `${(v / 1024 ** 3).toFixed(2)} GB`;
  }

  function fmtRate(bps) {
    return `${fmtBytes(bps)}/s`;
  }

  function fmtUptime(sec) {
    const s = Math.max(0, Math.floor(Number(sec) || 0));
    const d = Math.floor(s / 86400);
    const h = Math.floor((s % 86400) / 3600);
    const m = Math.floor((s % 3600) / 60);
    const r = s % 60;
    if (d > 0) return `${d}天 ${h}时 ${m}分`;
    if (h > 0) return `${h}时 ${m}分 ${r}秒`;
    if (m > 0) return `${m}分 ${r}秒`;
    return `${r}秒`;
  }

  function statusLabel(st) {
    switch (st) {
      case 'running': return '运行中';
      case 'starting': return '启动中';
      case 'restarting': return '重启中';
      case 'error': return '异常';
      default: return '已停止';
    }
  }

  function switchTab(tab) {
    state.activeTab = tab;
    document.querySelectorAll('.nav-item').forEach((b) => {
      b.classList.toggle('active', b.dataset.tab === tab);
    });
    document.querySelectorAll('.tab-panel').forEach((p) => {
      p.classList.toggle('active', p.id === `tab-${tab}`);
    });
    if (tab === 'config' && state.activeId) {
      loadConfigForm(state.activeId, false);
    } else if (tab === 'tools' || tab === 'routes') {
      loadExtras();
    } else if (tab === 'logs') {
      loadLogs();
    } else if (tab === 'system') {
      loadSystem(false);
    }
  }

  async function refreshInstances() {
    try {
      const data = await api('/api/instances');
      state.instances = data.instances || [];
      $('pollDot').classList.remove('offline');
      $('pollStatus').textContent = `已同步 ${new Date().toLocaleTimeString()}`;

      if (!state.activeId || !state.instances.some((x) => x.meta.id === state.activeId)) {
        state.activeId = state.instances.length > 0 ? state.instances[0].meta.id : null;
      }
      renderInstanceList();
      if (state.activeId) {
        await refreshActiveDetail();
      } else {
        renderEmptyActive();
      }
    } catch (e) {
      $('pollDot').classList.add('offline');
      $('pollStatus').textContent = '连接中断';
    }
  }

  function renderInstanceList() {
    const wrap = $('instanceList');
    if (state.instances.length === 0) {
      wrap.innerHTML = '<div class="empty-hint">暂无实例，点击右上角 ＋ 创建</div>';
      return;
    }
    wrap.innerHTML = state.instances.map((item) => {
      const active = item.meta.id === state.activeId ? 'active' : '';
      const st = item.process?.status || 'stopped';
      const sub = item.ipv4 || item.meta.rpc_portal || item.meta.id;
      return `
        <button class="inst-item ${active}" data-inst-id="${esc(item.meta.id)}">
          <div class="inst-item-main">
            <span class="status-dot ${esc(st)}"></span>
            <div style="min-width:0">
              <div class="inst-name">${esc(item.meta.name)}</div>
              <div class="inst-sub">${esc(sub)}</div>
            </div>
          </div>
          <span class="inst-sub">${item.peer_summary?.remote_total ?? 0}p</span>
        </button>`;
    }).join('');

    wrap.querySelectorAll('.inst-item').forEach((btn) => {
      btn.addEventListener('click', () => {
        const id = btn.dataset.instId;
        if (id !== state.activeId) {
          state.activeId = id;
          state.configLoadedForId = null;
          renderInstanceList();
          refreshActiveDetail();
          if (state.activeTab === 'config') loadConfigForm(id, true);
          if (state.activeTab === 'tools' || state.activeTab === 'routes') loadExtras();
          if (state.activeTab === 'logs') loadLogs();
        }
      });
    });
  }

  function renderEmptyActive() {
    $('activeInstanceTitle').textContent = '暂无实例';
    $('activeStatusPill').className = 'status-pill stopped';
    $('activeStatusPill').textContent = '未配置';
    $('activeIPv4Chip').style.display = 'none';
    $('activePIDChip').style.display = 'none';
    $('activeUptimeChip').style.display = 'none';
    $('btnStart').disabled = true;
    $('btnStop').disabled = true;
    $('btnRestart').disabled = true;
  }

  async function refreshActiveDetail() {
    if (!state.activeId) return;
    try {
      const data = await api(`/api/instances/${encodeURIComponent(state.activeId)}`);
      state.activeMeta = data.meta;
      state.snapshot = data.snapshot;
      renderTopbar();
      renderDashboard();
      renderPeersAndTopology();
      renderRoutes();
      $('promEndpointUrl').textContent = `${location.origin}/api/instances/${state.activeId}/prometheus`;
    } catch (e) {
      // ignore transient poll failure
    }
  }

  function renderTopbar() {
    const meta = state.activeMeta;
    const snap = state.snapshot;
    const proc = snap?.process || {};
    const st = proc.status || 'stopped';

    $('activeInstanceTitle').textContent = meta?.name || state.activeId;
    const pill = $('activeStatusPill');
    pill.className = `status-pill ${st}`;
    pill.textContent = statusLabel(st);

    const ip = snap?.node?.ipv4_addr;
    if (ip) {
      $('activeIPv4Chip').style.display = '';
      $('activeIPv4Chip').textContent = `IP ${ip}`;
    } else {
      $('activeIPv4Chip').style.display = 'none';
    }

    if (proc.running && proc.pid) {
      $('activePIDChip').style.display = '';
      $('activePIDChip').textContent = `PID ${proc.pid}`;
      $('activeUptimeChip').style.display = '';
      $('activeUptimeChip').textContent = `运行 ${fmtUptime(proc.uptime_sec)}`;
    } else {
      $('activePIDChip').style.display = 'none';
      $('activeUptimeChip').style.display = 'none';
    }

    $('btnStart').disabled = !!proc.running;
    $('btnStop').disabled = !proc.running && st !== 'restarting' && st !== 'starting';
    $('btnRestart').disabled = false;

    const banner = $('alertBanner');
    const errMsg = proc.last_error || (proc.running && !snap?.rpc_reachable ? `RPC (${meta?.rpc_portal}) 暂不可达：${snap?.rpc_error || ''}` : '');
    if (errMsg) {
      banner.style.display = '';
      banner.textContent = errMsg;
    } else {
      banner.style.display = 'none';
    }
  }

  function renderDashboard() {
    const snap = state.snapshot;
    const proc = snap?.process || {};
    const ps = snap?.peer_summary || {};
    const rates = snap?.current_rates || {};
    const node = snap?.node;

    $('kpiPeers').textContent = `${ps.remote_total ?? 0}`;
    $('kpiPeersSub').textContent = `P2P 直连 ${ps.p2p ?? 0} · Relay 中继 ${ps.relay ?? 0}`;

    $('kpiThroughput').textContent = `${fmtRate(rates.rx_bps || 0)} / ${fmtRate(rates.tx_bps || 0)}`;
    $('kpiTrafficTotal').textContent = `累计 RX ${fmtBytes(rates.rx_bytes_total)} · TX ${fmtBytes(rates.tx_bytes_total)} · 转发 ${fmtBytes(rates.fwd_bytes_total)}`;

    if (node?.stun_info) {
      $('kpiNat').textContent = node.stun_info.udp_nat_name || 'Unknown';
      const ips = (node.stun_info.public_ip || []).join(', ') || '未检测到公网 IP';
      $('kpiPublicIP').textContent = `TCP: ${node.stun_info.tcp_nat_name || '-'} · ${ips}`;
    } else {
      $('kpiNat').textContent = '-';
      $('kpiPublicIP').textContent = proc.running ? '等待 STUN 探测' : '实例未运行';
    }

    $('kpiMemory').textContent = proc.running && proc.usage?.rss_bytes ? fmtBytes(proc.usage.rss_bytes) : '-';
    $('kpiCoreInfo').textContent = `${node?.version || 'EasyTier'} · 线程 ${proc.usage?.threads || 0} · 重启 ${proc.restart_count || 0}`;

    renderTrafficChart(snap?.history || []);
    renderLocalNodeDetails(node, state.activeMeta);
    renderDashPeers(snap?.peers || []);
  }

  function renderTrafficChart(history) {
    const wrap = $('trafficChartWrap');
    if (!history || history.length < 2) {
      wrap.innerHTML = '<div class="empty-hint">等待更多采样点生成实时曲线...</div>';
      return;
    }
    const W = 760, H = 210, padL = 62, padR = 16, padT = 14, padB = 26;
    const plotW = W - padL - padR;
    const plotH = H - padT - padB;

    let maxVal = 1024;
    for (const pt of history) {
      maxVal = Math.max(maxVal, pt.rx_bps || 0, pt.tx_bps || 0, pt.fwd_bps || 0);
    }
    maxVal *= 1.15;

    const toX = (i) => padL + (i / (history.length - 1)) * plotW;
    const toY = (v) => padT + plotH - (Math.min(v, maxVal) / maxVal) * plotH;

    const buildLine = (key) => history.map((pt, i) => `${i === 0 ? 'M' : 'L'}${toX(i).toFixed(1)},${toY(pt[key] || 0).toFixed(1)}`).join(' ');
    const buildArea = (key) => {
      const line = buildLine(key);
      return `${line} L${toX(history.length - 1).toFixed(1)},${(padT + plotH).toFixed(1)} L${padL},${(padT + plotH).toFixed(1)} Z`;
    };

    const gridLines = [0, 0.25, 0.5, 0.75, 1].map((f) => {
      const y = padT + plotH * (1 - f);
      const val = fmtRate(maxVal * f);
      return `<line x1="${padL}" y1="${y.toFixed(1)}" x2="${W - padR}" y2="${y.toFixed(1)}" stroke="#e2e8f0" stroke-dasharray="3,3" />
              <text x="${padL - 8}" y="${(y + 4).toFixed(1)}" text-anchor="end" fill="#64748b" font-size="10.5">${esc(val)}</text>`;
    }).join('');

    const firstTs = new Date(history[0].ts * 1000).toLocaleTimeString();
    const midTs = new Date(history[Math.floor(history.length / 2)].ts * 1000).toLocaleTimeString();
    const lastTs = new Date(history[history.length - 1].ts * 1000).toLocaleTimeString();

    wrap.innerHTML = `
      <svg viewBox="0 0 ${W} ${H}" preserveAspectRatio="none">
        ${gridLines}
        <path d="${buildArea('rx_bps')}" fill="rgba(13,148,136,0.14)" />
        <path d="${buildArea('tx_bps')}" fill="rgba(37,99,235,0.10)" />
        <path d="${buildLine('fwd_bps')}" fill="none" stroke="#f59e0b" stroke-width="2" />
        <path d="${buildLine('tx_bps')}" fill="none" stroke="#2563eb" stroke-width="2" />
        <path d="${buildLine('rx_bps')}" fill="none" stroke="#0d9488" stroke-width="2.2" />
        <text x="${padL}" y="${H - 6}" fill="#64748b" font-size="10.5">${esc(firstTs)}</text>
        <text x="${padL + plotW / 2}" y="${H - 6}" text-anchor="middle" fill="#64748b" font-size="10.5">${esc(midTs)}</text>
        <text x="${W - padR}" y="${H - 6}" text-anchor="end" fill="#64748b" font-size="10.5">${esc(lastTs)}</text>
      </svg>`;
  }

  function renderLocalNodeDetails(node, meta) {
    const el = $('localNodeDetails');
    if (!node) {
      el.innerHTML = '<div class="empty-hint">实例未运行或 RPC 不可达</div>';
      return;
    }
    const listeners = (node.listeners || []).filter((l) => !l.startsWith('ring://')).join('<br>') || '-';
    const flags = Object.entries(node.feature_flag || {})
      .filter(([, v]) => v)
      .map(([k]) => `<span class="badge" style="margin:2px">${esc(k)}</span>`)
      .join(' ') || '-';

    el.innerHTML = `
      <div class="kv-row"><span class="kv-k">主机名</span><span class="kv-v">${esc(node.hostname)}</span></div>
      <div class="kv-row"><span class="kv-k">虚拟 IPv4</span><span class="kv-v">${esc(node.ipv4_addr || '(仅中继 / 无 IP)')}</span></div>
      <div class="kv-row"><span class="kv-k">Peer ID</span><span class="kv-v">${esc(node.peer_id)}</span></div>
      <div class="kv-row"><span class="kv-k">RPC 地址</span><span class="kv-v">${esc(meta?.rpc_portal || '-')}</span></div>
      <div class="kv-row"><span class="kv-k">监听器</span><span class="kv-v">${listeners}</span></div>
      <div class="kv-row"><span class="kv-k">代理子网</span><span class="kv-v">${esc((node.proxy_cidrs || []).join(', ') || '-')}</span></div>
      <div class="kv-row"><span class="kv-k">启用特性</span><span class="kv-v" style="font-family:inherit">${flags}</span></div>
    `;
  }

  function costBadge(cost) {
    const c = (cost || '').toLowerCase();
    if (c === 'local') return '<span class="badge badge-local">Local</span>';
    if (c === 'p2p') return '<span class="badge badge-p2p">P2P 直连</span>';
    if (c.startsWith('relay')) return `<span class="badge badge-relay">${esc(cost)}</span>`;
    return `<span class="badge">${esc(cost || '-')}</span>`;
  }

  function latBadge(lat) {
    if (!lat || lat === '-') return '-';
    const v = parseFloat(lat);
    if (Number.isNaN(v)) return esc(lat);
    const cls = v < 40 ? 'badge-good' : v < 120 ? 'badge-mid' : 'badge-bad';
    return `<span class="${cls}">${v.toFixed(1)} ms</span>`;
  }

  function renderDashPeers(peers) {
    const body = $('dashPeersBody');
    const remote = peers.filter((p) => (p.cost || '').toLowerCase() !== 'local');
    if (remote.length === 0) {
      body.innerHTML = '<tr><td colspan="4" class="empty-cell">暂无已连接的远程节点</td></tr>';
      return;
    }
    body.innerHTML = remote.slice(0, 8).map((p) => `
      <tr>
        <td><strong>${esc(p.hostname || '-')}</strong><div class="mono" style="color:#64748b">${esc(p.ipv4 || p.cidr || '-')}</div></td>
        <td>${costBadge(p.cost)}</td>
        <td>${latBadge(p.lat_ms)}</td>
        <td class="mono">${esc(p.tunnel_proto || '-')}</td>
      </tr>`).join('');
  }

  function renderPeersAndTopology() {
    const peers = state.snapshot?.peers || [];
    const body = $('peersTableBody');
    if (peers.length === 0) {
      body.innerHTML = '<tr><td colspan="10" class="empty-cell">暂无节点数据</td></tr>';
    } else {
      body.innerHTML = peers.map((p) => `
        <tr>
          <td><strong>${esc(p.hostname || '-')}</strong></td>
          <td class="mono">${esc(p.ipv4 || p.cidr || '-')}</td>
          <td>${costBadge(p.cost)}</td>
          <td>${latBadge(p.lat_ms)}</td>
          <td class="mono">${esc(p.loss_rate || '-')}</td>
          <td class="mono">${esc(p.tunnel_proto || '-')}</td>
          <td>${esc(p.nat_type || '-')}</td>
          <td class="mono">${esc(p.rx_bytes || '-')}</td>
          <td class="mono">${esc(p.tx_bytes || '-')}</td>
          <td class="mono">${esc(p.version || '-')}</td>
        </tr>`).join('');
    }
    renderTopologySVG(peers);
  }

  function renderTopologySVG(peers) {
    const wrap = $('topologyWrap');
    $('topoSummaryBadge').textContent = `${peers.length} 节点`;
    if (!peers || peers.length === 0) {
      wrap.innerHTML = '<div class="empty-hint">运行实例后自动绘制拓扑</div>';
      return;
    }
    const local = peers.find((p) => (p.cost || '').toLowerCase() === 'local') || { hostname: state.activeMeta?.name || 'NAS', ipv4: '' };
    const remotes = peers.filter((p) => (p.cost || '').toLowerCase() !== 'local');

    const W = 760, H = 340, cx = W / 2, cy = H / 2;
    const radius = Math.min(W, H) * 0.36;

    let lines = '';
    let nodes = '';
    remotes.forEach((p, idx) => {
      const angle = (2 * Math.PI * idx) / Math.max(remotes.length, 1) - Math.PI / 2;
      const x = cx + Math.cos(angle) * radius * 1.45;
      const y = cy + Math.sin(angle) * radius;
      const isP2P = (p.cost || '').toLowerCase() === 'p2p';
      const stroke = isP2P ? '#16a34a' : '#d97706';
      const dash = isP2P ? '' : 'stroke-dasharray="6,4"';
      const mx = (cx + x) / 2;
      const my = (cy + y) / 2;
      const latLabel = p.lat_ms && p.lat_ms !== '-' ? `${parseFloat(p.lat_ms).toFixed(0)}ms` : p.cost;

      lines += `<line x1="${cx}" y1="${cy}" x2="${x.toFixed(1)}" y2="${y.toFixed(1)}" stroke="${stroke}" stroke-width="2" ${dash} opacity="0.8" />
                <rect x="${(mx - 24).toFixed(1)}" y="${(my - 10).toFixed(1)}" width="48" height="18" rx="4" fill="#fff" stroke="${stroke}" stroke-width="1" />
                <text x="${mx.toFixed(1)}" y="${(my + 3).toFixed(1)}" text-anchor="middle" fill="${stroke}" font-size="10.5" font-weight="600">${esc(latLabel)}</text>`;

      nodes += `<g transform="translate(${x.toFixed(1)},${y.toFixed(1)})">
                  <rect x="-66" y="-22" width="132" height="44" rx="9" fill="#ffffff" stroke="${stroke}" stroke-width="1.8" />
                  <text x="0" y="-4" text-anchor="middle" fill="#0f172a" font-size="12" font-weight="700">${esc((p.hostname || p.id).slice(0, 16))}</text>
                  <text x="0" y="13" text-anchor="middle" fill="#64748b" font-size="10.5" font-family="monospace">${esc(p.ipv4 || '-')}</text>
                </g>`;
    });

    const centerNode = `
      <g transform="translate(${cx},${cy})">
        <rect x="-74" y="-26" width="148" height="52" rx="11" fill="#0f766e" stroke="#0d9488" stroke-width="2" />
        <text x="0" y="-4" text-anchor="middle" fill="#ffffff" font-size="13" font-weight="700">${esc((local.hostname || 'NAS').slice(0, 18))}</text>
        <text x="0" y="14" text-anchor="middle" fill="#ccfbf1" font-size="11" font-family="monospace">${esc(local.ipv4 || 'Local NAS')}</text>
      </g>`;

    wrap.innerHTML = `<svg viewBox="0 0 ${W} ${H}">${lines}${nodes}${centerNode}</svg>`;
  }

  function renderRoutes() {
    const routes = state.snapshot?.routes || [];
    const body = $('routesTableBody');
    if (routes.length === 0) {
      body.innerHTML = '<tr><td colspan="7" class="empty-cell">暂无路由数据</td></tr>';
      return;
    }
    body.innerHTML = routes.map((r) => `
      <tr>
        <td><strong>${esc(r.hostname || '-')}</strong></td>
        <td class="mono">${esc(r.ipv4 || '-')}</td>
        <td class="mono">${esc(r.proxy_cidrs || '-')}</td>
        <td>${esc(r.next_hop_hostname || '-')} <span class="mono" style="color:#64748b">${esc(r.next_hop_ipv4 || '')}</span></td>
        <td class="mono">${r.path_len} 跳 / ${r.path_latency} ms</td>
        <td>${esc(r.next_hop_hostname_lat_first || '-')} (${r.path_latency_lat_first} ms)</td>
        <td class="mono">${esc(r.version || '-')}</td>
      </tr>`).join('');
  }

  // Config tab (explicitly loaded on demand, never overwritten by polling!)
  async function loadConfigForm(id, force = false) {
    if (!id) return;
    if (!force && state.configLoadedForId === id) return;
    try {
      const data = await api(`/api/instances/${encodeURIComponent(id)}/config`);
      state.configLoadedForId = id;
      $('cfgName').value = data.meta.name || '';
      $('cfgDesc').value = data.meta.description || '';
      $('cfgAutoStart').checked = !!data.meta.auto_start;
      $('cfgTomlEditor').value = data.config_toml || '';
      $('cfgPathHint').textContent = `日志目录: ${data.log_dir || ''} · RPC: ${data.meta.rpc_portal || ''}`;
      $('cfgCheckResult').style.display = 'none';

      const sel = $('backupSelect');
      sel.innerHTML = '<option value="">历史备份恢复...</option>' +
        (data.backups || []).map((b) => `<option value="${esc(b.name)}">${esc(b.name)} (${fmtBytes(b.size)})</option>`).join('');
    } catch (e) {
      toast(`加载配置失败: ${e.message}`, 'err');
    }
  }

  async function checkConfigOnly() {
    if (!state.activeId) return;
    const box = $('cfgCheckResult');
    box.style.display = '';
    box.className = 'check-result';
    box.textContent = '正在调用 easytier-core --check-config 校验...';
    try {
      const res = await api(`/api/instances/${encodeURIComponent(state.activeId)}/config/check`, {
        method: 'POST',
        body: JSON.stringify({ config_toml: $('cfgTomlEditor').value }),
      });
      if (res.valid) {
        box.className = 'check-result ok';
        box.textContent = `✓ 配置校验通过！（检测到 RPC 地址：${res.rpc_portal}）`;
      } else {
        box.className = 'check-result err';
        box.textContent = `✕ ${res.error}`;
      }
    } catch (e) {
      box.className = 'check-result err';
      box.textContent = `✕ ${e.message}`;
    }
  }

  async function saveConfig(restart) {
    if (!state.activeId) return;
    const box = $('cfgCheckResult');
    try {
      const res = await api(`/api/instances/${encodeURIComponent(state.activeId)}`, {
        method: 'PUT',
        body: JSON.stringify({
          name: $('cfgName').value.trim(),
          description: $('cfgDesc').value.trim(),
          auto_start: $('cfgAutoStart').checked,
          config_toml: $('cfgTomlEditor').value,
          restart,
        }),
      });
      box.style.display = '';
      if (res.restart_error) {
        box.className = 'check-result err';
        box.textContent = `配置已保存，但重启失败: ${res.restart_error}`;
        toast(`重启失败: ${res.restart_error}`, 'err');
      } else {
        box.className = 'check-result ok';
        box.textContent = restart ? '✓ 配置校验通过、已保存并成功重启实例！' : '✓ 配置校验通过并已保存！';
        toast(restart ? '已保存并重启' : '配置已保存', 'ok');
      }
      await loadConfigForm(state.activeId, true);
      await refreshInstances();
    } catch (e) {
      box.style.display = '';
      box.className = 'check-result err';
      box.textContent = `✕ ${e.message}`;
      toast(e.message, 'err');
    }
  }

  function applyQuickGen() {
    const hostname = $('qgHostname').value.trim() || 'synology-nas';
    const netName = $('qgNetName').value.trim() || 'my-net';
    const netSecret = $('qgNetSecret').value.trim() || 'change-me';
    const ipv4 = $('qgIPv4').value.trim();
    const peers = $('qgPeers').value.split(',').map((s) => s.trim()).filter(Boolean);
    const cidrs = $('qgProxyCidrs').value.split(',').map((s) => s.trim()).filter(Boolean);
    const listeners = $('qgListeners').value.split(',').map((s) => s.trim()).filter(Boolean);
    const rpcPortal = $('qgRpcPortal').value.trim() || '127.0.0.1:15888';
    const noTun = $('qgNoTun').checked;
    const latFirst = $('qgLatencyFirst').checked;

    const lines = [
      `hostname = "${hostname}"`,
      `instance_name = "${($('cfgName').value.trim() || netName)}"`,
      ipv4 ? `ipv4 = "${ipv4}"` : `# ipv4 未指定，启用 DHCP`,
      `dhcp = ${ipv4 ? 'false' : 'true'}`,
      `listeners = [`,
      ...listeners.map((l) => `    "${l}",`),
      `]`,
      `rpc_portal = "${rpcPortal}"`,
      `rpc_portal_whitelist = "127.0.0.1,::1/128"`,
      `console_log_level = "warn"`,
      `file_log_level = "info"`,
      `file_log_size = 20`,
      `file_log_count = 3`,
      ``,
      `[network_identity]`,
      `network_name = "${netName}"`,
      `network_secret = "${netSecret}"`,
      ``,
    ];
    for (const p of peers) {
      lines.push(`[[peer]]`, `uri = "${p}"`, ``);
    }
    for (const c of cidrs) {
      lines.push(`[[proxy_network]]`, `cidr = "${c}"`, ``);
    }
    lines.push(
      `[flags]`,
      `default_protocol = "udp"`,
      `no_tun = ${noTun ? 'true' : 'false'}`,
      `multi_thread = true`,
      `latency_first = ${latFirst ? 'true' : 'false'}`,
      `use_smoltcp = true`,
      ``
    );
    $('cfgTomlEditor').value = lines.join('\n');
    $('quickGenBox').style.display = 'none';
    toast('已生成配置到编辑器，请检查后点击校验并保存');
  }

  // Runtime tools & extras
  async function loadExtras() {
    if (!state.activeId) return;
    try {
      const ex = await api(`/api/instances/${encodeURIComponent(state.activeId)}/extras`);
      const pretty = (v) => JSON.stringify(v, null, 2);
      $('proxyStatusBox').textContent = pretty(ex.proxy);
      $('vpnPortalBox').textContent = pretty(ex.vpn_portal);
      $('toolConnBox').textContent = pretty(ex.connectors);
      $('toolMapBox').textContent = pretty(ex.mapped_listeners);
      $('toolPfBox').textContent = pretty(ex.port_forwards);
      $('toolPeerCenterBox').textContent = pretty(ex.peer_center);
      $('toolAclBox').textContent = pretty(ex.acl);
      if (ex.logger && typeof ex.logger.level !== 'undefined') {
        const map = ['off', 'error', 'warn', 'info', 'debug', 'trace'];
        $('currentLoggerChip').textContent = `当前: ${map[ex.logger.level] ?? ex.logger.level}`;
      }
    } catch (e) {
      const msg = e.message;
      ['proxyStatusBox', 'vpnPortalBox', 'toolConnBox', 'toolMapBox', 'toolPfBox', 'toolPeerCenterBox', 'toolAclBox'].forEach((id) => {
        $(id).textContent = msg;
      });
    }
  }

  // Logs
  async function loadLogs() {
    if (!state.activeId) return;
    const sel = $('logFileSelect');
    const chosen = sel.value || '';
    const lines = $('logLinesSelect').value || '200';
    try {
      const q = new URLSearchParams({ lines });
      if (chosen) q.set('file', chosen);
      const data = await api(`/api/instances/${encodeURIComponent(state.activeId)}/logs?${q.toString()}`);
      const files = data.files || [];
      sel.innerHTML = files.length
        ? files.map((f) => `<option value="${esc(f.name)}" ${f.name === data.active_file ? 'selected' : ''}>${esc(f.name)} (${fmtBytes(f.size)})</option>`).join('')
        : '<option value="">无日志文件</option>';
      state.rawLogContent = data.content || '';
      renderFilteredLogs();
    } catch (e) {
      $('logViewer').textContent = `加载日志失败: ${e.message}`;
    }
  }

  function renderFilteredLogs() {
    const kw = $('logFilterInput').value.trim().toLowerCase();
    const viewer = $('logViewer');
    if (!state.rawLogContent) {
      viewer.textContent = '暂无日志内容';
      return;
    }
    if (!kw) {
      viewer.textContent = state.rawLogContent;
    } else {
      const matched = state.rawLogContent.split('\n').filter((l) => l.toLowerCase().includes(kw));
      viewer.textContent = matched.length ? matched.join('\n') : '(无匹配行)';
    }
    viewer.scrollTop = viewer.scrollHeight;
  }

  // System & TUN
  async function loadSystem(forceSettings = false) {
    try {
      const data = await api('/api/system');
      const sys = data.system || {};
      $('sidebarVersion').textContent = `v${data.app_version} · ${sys.dsm_version || sys.os}`;

      $('systemInfoList').innerHTML = `
        <div class="kv-row"><span class="kv-k">套件版本</span><span class="kv-v">SynoEasyTier v${esc(data.app_version)}</span></div>
        <div class="kv-row"><span class="kv-k">宿主系统</span><span class="kv-v">${esc(sys.dsm_version || sys.os)} (${esc(sys.arch)})</span></div>
        <div class="kv-row"><span class="kv-k">内核版本</span><span class="kv-v">${esc(sys.kernel || '-')}</span></div>
        <div class="kv-row"><span class="kv-k">运行 UID</span><span class="kv-v">${esc(sys.uid)} ${sys.uid === 0 ? '(root)' : '(DSM 7 非特权套件用户)'}</span></div>
        <div class="kv-row"><span class="kv-k">easytier-core</span><span class="kv-v">${esc(sys.core_version || '-')}</span></div>
        <div class="kv-row"><span class="kv-k">easytier-cli</span><span class="kv-v">${esc(sys.cli_version || '-')}</span></div>
        <div class="kv-row"><span class="kv-k">数据目录</span><span class="kv-v">${esc(data.data_dir || '-')}</span></div>
      `;

      const pill = $('tunStatusPill');
      if (sys.tun_ready) {
        pill.className = 'status-pill running';
        pill.textContent = 'TUN 已就绪';
      } else {
        pill.className = 'status-pill starting';
        pill.textContent = '仅 no_tun 模式可用';
      }

      const checkItem = (title, ok, yesText, noText) => `
        <div class="tun-check-item">
          <div class="tun-check-title">${title}</div>
          <div class="tun-check-val ${ok ? 'ok' : 'no'}">${ok ? `✓ ${yesText}` : `✕ ${noText}`}</div>
        </div>`;

      $('tunChecksGrid').innerHTML =
        checkItem('/lib/modules/tun.ko', sys.tun_module_exist, '内核模块存在', '未找到模块') +
        checkItem('/dev/net/tun 设备', sys.tun_device_exist, '设备已创建', '尚未创建') +
        checkItem('/dev/net/tun 权限', sys.tun_writable, '当前用户可读写', '无读写权限') +
        checkItem('CAP_NET_ADMIN', sys.core_has_net_cap, '已赋予网络能力', '未赋予能力');

      if (!state.settingsLoaded || forceSettings) {
        state.settingsLoaded = true;
        $('setPollSec').value = data.settings?.poll_interval_sec ?? 5;
        $('setHistSize').value = data.settings?.history_size ?? 180;
      }
    } catch (e) {
      // ignore
    }
  }

  async function lifecycleOp(op) {
    if (!state.activeId) return;
    try {
      await api(`/api/instances/${encodeURIComponent(state.activeId)}/${op}`, { method: 'POST' });
      const label = op === 'start' ? '已启动' : op === 'stop' ? '已停止' : '已重启';
      toast(`实例 ${label}`, 'ok');
      await refreshInstances();
    } catch (e) {
      toast(e.message, 'err');
      await refreshInstances();
    }
  }

  // Event bindings
  function bindEvents() {
    document.querySelectorAll('.nav-item').forEach((btn) => {
      btn.addEventListener('click', () => switchTab(btn.dataset.tab));
    });
    document.querySelectorAll('[data-jump]').forEach((btn) => {
      btn.addEventListener('click', () => switchTab(btn.dataset.jump));
    });

    $('btnStart').addEventListener('click', () => lifecycleOp('start'));
    $('btnStop').addEventListener('click', () => lifecycleOp('stop'));
    $('btnRestart').addEventListener('click', () => lifecycleOp('restart'));
    $('btnRefresh').addEventListener('click', async () => {
      if (state.activeId) {
        await api(`/api/instances/${encodeURIComponent(state.activeId)}/poll`, { method: 'POST' }).catch(() => {});
      }
      await refreshInstances();
      if (state.activeTab === 'tools' || state.activeTab === 'routes') loadExtras();
      if (state.activeTab === 'logs') loadLogs();
      toast('已刷新实时状态');
    });

    // Config
    $('btnCheckConfig').addEventListener('click', checkConfigOnly);
    $('btnSaveConfig').addEventListener('click', () => saveConfig(false));
    $('btnSaveAndRestart').addEventListener('click', () => saveConfig(true));
    $('btnToggleQuickGen').addEventListener('click', () => {
      const box = $('quickGenBox');
      box.style.display = box.style.display === 'none' ? '' : 'none';
    });
    $('btnCloseQuickGen').addEventListener('click', () => { $('quickGenBox').style.display = 'none'; });
    $('btnApplyQuickGen').addEventListener('click', applyQuickGen);

    $('backupSelect').addEventListener('change', async (e) => {
      const name = e.target.value;
      if (!name || !state.activeId) return;
      try {
        const data = await api(`/api/instances/${encodeURIComponent(state.activeId)}/backups/${encodeURIComponent(name)}`);
        $('cfgTomlEditor').value = data.config_toml || '';
        toast(`已载入备份 ${name} 到编辑器（尚未保存）`);
      } catch (err) {
        toast(err.message, 'err');
      }
      e.target.value = '';
    });

    $('importTomlFile').addEventListener('change', (e) => {
      const file = e.target.files?.[0];
      if (!file) return;
      const reader = new FileReader();
      reader.onload = () => {
        $('cfgTomlEditor').value = String(reader.result || '');
        toast(`已导入 ${file.name} 到编辑器，请点击校验并保存`);
      };
      reader.readAsText(file);
      e.target.value = '';
    });

    $('btnDeleteInstance').addEventListener('click', async () => {
      if (!state.activeId) return;
      if (!confirm(`确定停止并永久删除实例 "${state.activeMeta?.name || state.activeId}" 吗？`)) return;
      try {
        await api(`/api/instances/${encodeURIComponent(state.activeId)}`, { method: 'DELETE' });
        toast('实例已删除');
        state.activeId = null;
        state.configLoadedForId = null;
        await refreshInstances();
        switchTab('dashboard');
      } catch (e) {
        toast(e.message, 'err');
      }
    });

    // Tools
    $('btnReloadExtras1').addEventListener('click', loadExtras);
    $('btnReloadExtras2').addEventListener('click', loadExtras);
    $('btnRefreshTools1').addEventListener('click', loadExtras);
    $('btnRefreshTools2').addEventListener('click', loadExtras);

    const callTool = async (endpoint, payload, okMsg) => {
      if (!state.activeId) return;
      try {
        await api(`/api/instances/${encodeURIComponent(state.activeId)}/${endpoint}`, {
          method: 'POST',
          body: JSON.stringify(payload),
        });
        toast(okMsg);
        await loadExtras();
      } catch (e) {
        toast(e.message, 'err');
      }
    };

    $('btnAddConn').addEventListener('click', () => callTool('connector', { action: 'add', uri: $('toolConnUri').value }, '已添加连接器'));
    $('btnRemoveConn').addEventListener('click', () => callTool('connector', { action: 'remove', uri: $('toolConnUri').value }, '已移除连接器'));
    $('btnAddMap').addEventListener('click', () => callTool('mapped-listener', { action: 'add', uri: $('toolMapUri').value }, '已添加映射监听'));
    $('btnRemoveMap').addEventListener('click', () => callTool('mapped-listener', { action: 'remove', uri: $('toolMapUri').value }, '已移除映射监听'));
    $('btnAddPf').addEventListener('click', () => callTool('port-forward', {
      action: 'add', proto: $('toolPfProto').value, bind_addr: $('toolPfBind').value, dst_addr: $('toolPfDst').value,
    }, '已添加端口转发'));
    $('btnRemovePf').addEventListener('click', () => callTool('port-forward', {
      action: 'remove', proto: $('toolPfProto').value, bind_addr: $('toolPfBind').value, dst_addr: $('toolPfDst').value,
    }, '已移除端口转发'));
    $('btnSetLogLevel').addEventListener('click', () => callTool('logger', { level: $('toolLogLevel').value }, '日志级别已更新'));

    $('btnRunStun').addEventListener('click', async () => {
      if (!state.activeId) return;
      const box = $('stunOutputBox');
      box.textContent = '正在向 STUN 服务器发起 NAT 探测，请稍候...';
      try {
        const res = await api(`/api/instances/${encodeURIComponent(state.activeId)}/stun`, { method: 'POST' });
        box.textContent = res.output || '(无输出)';
      } catch (e) {
        box.textContent = `STUN 测试失败: ${e.message}`;
      }
    });

    // Logs
    $('btnRefreshLogs').addEventListener('click', loadLogs);
    $('logFileSelect').addEventListener('change', loadLogs);
    $('logLinesSelect').addEventListener('change', loadLogs);
    $('logFilterInput').addEventListener('input', renderFilteredLogs);

    // System
    $('btnSaveSettings').addEventListener('click', async () => {
      try {
        await api('/api/settings', {
          method: 'PUT',
          body: JSON.stringify({
            poll_interval_sec: Number($('setPollSec').value),
            history_size: Number($('setHistSize').value),
          }),
        });
        toast('采集设置已保存');
        await loadSystem(true);
      } catch (e) {
        toast(e.message, 'err');
      }
    });

    $('btnCopyTunCmd').addEventListener('click', async () => {
      const cmd = $('tunSetupCmd').textContent;
      try {
        await navigator.clipboard.writeText(cmd);
        toast('已复制 TUN 授权脚本命令');
      } catch (_) {
        toast('请手动选中上方命令复制', 'err');
      }
    });

    // Create Modal
    const closeModal = () => { $('createModal').style.display = 'none'; };
    $('btnOpenCreateModal').addEventListener('click', () => {
      $('newInstName').value = '';
      $('newInstId').value = '';
      $('newInstDesc').value = '';
      $('newInstToml').value = '';
      $('newInstAutoStart').checked = true;
      $('newInstStartNow').checked = false;
      $('createModal').style.display = 'flex';
    });
    $('btnCloseCreateModal').addEventListener('click', closeModal);
    $('btnCancelCreate').addEventListener('click', closeModal);
    $('btnConfirmCreate').addEventListener('click', async () => {
      try {
        const res = await api('/api/instances', {
          method: 'POST',
          body: JSON.stringify({
            id: $('newInstId').value.trim(),
            name: $('newInstName').value.trim(),
            description: $('newInstDesc').value.trim(),
            config_toml: $('newInstToml').value,
            auto_start: $('newInstAutoStart').checked,
            start_now: $('newInstStartNow').checked,
          }),
        });
        closeModal();
        state.activeId = res.meta.id;
        state.configLoadedForId = null;
        if (res.start_error) {
          toast(`已创建，但启动失败: ${res.start_error}`, 'err');
        } else {
          toast(`实例 ${res.meta.name} 创建成功`);
        }
        await refreshInstances();
      } catch (e) {
        toast(e.message, 'err');
      }
    });
  }

  async function init() {
    bindEvents();
    await loadSystem(true);
    await refreshInstances();
    state.pollTimer = setInterval(() => {
      refreshInstances();
      if (state.activeTab === 'logs' && $('logAutoRefresh').checked) {
        loadLogs();
      }
    }, 5000);
  }

  init();
})();
