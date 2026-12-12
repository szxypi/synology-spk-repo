(() => {
  const state = {
    overview: null,
    history: [],
    activeTab: 'compose',
    expandedProjects: new Set(),
    expandedHistory: new Set(),
    pollTimer: null,
    settingsDirty: false,
    settingsRendered: false,
  };

  const WEEKDAYS = ['周日', '周一', '周二', '周三', '周四', '周五', '周六'];
  const GROUP_COLORS = ['#2563eb', '#059669', '#d97706', '#7c3aed', '#db2777', '#0891b2', '#dc2626'];

  const $ = (sel, root = document) => root.querySelector(sel);
  const $$ = (sel, root = document) => Array.from(root.querySelectorAll(sel));

  function esc(str) {
    return String(str ?? '').replace(/[&<>"']/g, s => ({
      '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;'
    }[s]));
  }

  function toast(msg, type = 'info') {
    const el = document.createElement('div');
    el.className = `toast ${type === 'error' ? 'toast-error' : type === 'success' ? 'toast-success' : ''}`;
    el.textContent = msg;
    $('#toast-container').appendChild(el);
    setTimeout(() => el.remove(), 3500);
  }

  async function api(url, opts = {}) {
    const res = await fetch(url, {
      headers: { 'Content-Type': 'application/json', ...(opts.headers || {}) },
      ...opts,
    });
    if (res.status === 401) {
      showLogin();
      throw new Error('请先登录');
    }
    const data = await res.json().catch(() => ({}));
    if (!res.ok) {
      throw new Error(data.error || `请求失败 (${res.status})`);
    }
    return data;
  }

  // Theme
  function initTheme() {
    const saved = localStorage.getItem('sdu_theme');
    if (saved) {
      document.documentElement.setAttribute('data-theme', saved);
    } else if (window.matchMedia('(prefers-color-scheme: dark)').matches) {
      document.documentElement.setAttribute('data-theme', 'dark');
    }
    $('#btn-theme').addEventListener('click', () => {
      const cur = document.documentElement.getAttribute('data-theme') === 'dark' ? 'light' : 'dark';
      document.documentElement.setAttribute('data-theme', cur);
      localStorage.setItem('sdu_theme', cur);
    });
  }

  // Auth
  function showLogin() {
    $('#login-overlay').classList.remove('hidden');
  }

  async function checkAuth() {
    const st = await api('/api/auth/status');
    if (st.enabled) {
      $('#btn-logout').classList.remove('hidden');
    } else {
      $('#btn-logout').classList.add('hidden');
    }
    if (!st.authenticated) {
      showLogin();
      return false;
    }
    $('#login-overlay').classList.add('hidden');
    return true;
  }

  // Modal helpers
  function openModal(title, bodyHTML, footerHTML, onMount) {
    $('#modal-title').textContent = title;
    $('#modal-body').innerHTML = bodyHTML;
    $('#modal-footer').innerHTML = footerHTML;
    $('#modal-overlay').classList.remove('hidden');
    if (onMount) onMount($('#modal-body'), $('#modal-footer'));
  }

  function closeModal() {
    $('#modal-overlay').classList.add('hidden');
  }

  function formatTime(iso) {
    if (!iso) return '-';
    const d = new Date(iso);
    if (isNaN(d.getTime())) return iso;
    const p = n => String(n).padStart(2, '0');
    return `${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`;
  }

  function describePolicy(eff) {
    if (!eff || !eff.policy || !eff.policy.enabled) {
      return '未开启自动调度';
    }
    const p = eff.policy;
    const mode = p.mode === 'check_only' ? '仅检查' : '自动更新';
    let when = '';
    switch (p.frequency) {
      case 'daily':
        when = `每天 ${p.time_of_day || '04:00'}`;
        break;
      case 'weekly': {
        const ds = (p.weekdays && p.weekdays.length ? p.weekdays : [0]).map(d => WEEKDAYS[d] || d).join('、');
        when = `每周${ds} ${p.time_of_day || '04:00'}`;
        break;
      }
      case 'monthly': {
        const ds = (p.month_days && p.month_days.length ? p.month_days : [1]).map(d => `${d}日`).join('、');
        when = `每月${ds} ${p.time_of_day || '04:00'}`;
        break;
      }
      case 'interval_hours':
        when = `每 ${p.interval_hours || 24} 小时`;
        break;
      case 'cron':
        when = `Cron: ${p.cron_expr}`;
        break;
      default:
        when = p.frequency;
    }
    return `${mode} · ${when}`;
  }

  function sourceLabel(src) {
    if (!src || src === 'none') return '';
    if (src === 'target') return '独立策略';
    if (src === 'global_compose') return '全局 Compose';
    if (src === 'global_container') return '全局容器';
    if (src.startsWith('group:')) return `分组: ${src.slice(6)}`;
    return src;
  }

  function statusBadge(st) {
    const map = {
      running: ['badge-primary', '执行中'],
      updated: ['badge-success', '已更新'],
      up_to_date: ['badge-muted', '已是最新'],
      available: ['badge-warn', '有新版本'],
      rolled_back: ['badge-warn', '已自动回滚'],
      failed: ['badge-danger', '失败'],
      skipped: ['badge-muted', '已跳过'],
    };
    const [cls, txt] = map[st] || ['badge-muted', st];
    return `<span class="badge ${cls}">${esc(txt)}</span>`;
  }

  async function loadOverview(opts = {}) {
    const { isPoll = false, forceSettings = false } = opts;
    try {
      const data = await api('/api/overview');
      state.overview = data;
      renderHeaderAndStats();
      renderComposeList();
      renderStandaloneList();
      renderGroupsList();
      if (state.activeTab === 'settings' && (forceSettings || (!isPoll && !state.settingsDirty) || !state.settingsRendered)) {
        renderSettings();
      }
      managePolling();
    } catch (e) {
      if (e.message !== '请先登录') toast(e.message, 'error');
    }
  }

  async function loadHistory() {
    try {
      const data = await api('/api/history?limit=100');
      state.history = data.items || [];
      renderHistoryList();
    } catch (e) {
      if (e.message !== '请先登录') toast(e.message, 'error');
    }
  }

  function managePolling() {
    const active = (state.overview && state.overview.active_jobs) || [];
    if (active.length > 0 && !state.pollTimer) {
      state.pollTimer = setInterval(async () => {
        await loadOverview({ isPoll: true });
        if (state.activeTab === 'history') await loadHistory();
      }, 2500);
    } else if (active.length === 0 && state.pollTimer) {
      clearInterval(state.pollTimer);
      state.pollTimer = null;
      if (state.activeTab === 'history') loadHistory();
    }
  }

  function renderHeaderAndStats() {
    const ov = state.overview;
    if (!ov) return;
    $('#app-ver').textContent = `v${ov.version}`;
    const env = ov.env || {};
    const banner = $('#helper-banner');
    if (env.mode === 'helper_disconnected') {
      banner.classList.remove('hidden');
      $('#env-status-line').innerHTML = `<span style="color:var(--danger)">Root Helper 未连接</span> · ${esc(env.error || '')}`;
    } else if (env.error) {
      banner.classList.add('hidden');
      $('#env-status-line').innerHTML = `<span style="color:var(--danger)">Docker 连接异常: ${esc(env.error)}</span>`;
    } else {
      banner.classList.add('hidden');
      const modeTxt = env.mode === 'direct_root' ? 'Direct Root 模式' : 'Root Helper 已连接';
      const synoTxt = env.syno_webapi_available ? 'synowebapi 零误报已就绪' : '标准 Docker 停机';
      $('#env-status-line').innerHTML =
        `<span style="color:var(--success);font-weight:600">● ${modeTxt}</span> · Docker ${esc(env.docker_version || '-')} · Compose ${esc(env.compose_version || '-')} · ${synoTxt}`;
    }

    const active = ov.active_jobs || [];
    const bar = $('#active-jobs-bar');
    if (active.length > 0) {
      bar.classList.remove('hidden');
      bar.innerHTML = `<span class="pulse-dot"></span> <strong>正在执行 ${active.length} 个任务：</strong> ` +
        active.map(j => `<span class="badge badge-primary">${j.action === 'update' ? '更新' : '检查'} ${esc(j.target_name)}</span>`).join(' ');
    } else {
      bar.classList.add('hidden');
    }

    const s = ov.stats || {};
    $('#stat-compose').textContent = s.compose_count ?? 0;
    $('#stat-standalone').textContent = s.standalone_count ?? 0;
    $('#stat-running').textContent = `${s.running_total ?? 0} / ${s.container_total ?? 0}`;
    $('#stat-groups').textContent = s.group_count ?? 0;
    $('#stat-updates').textContent = s.updates_available ?? 0;

    // Populate group filter dropdowns
    const groups = ov.groups || [];
    const optHTML = `<option value="">全部分组</option><option value="__none__">未分组</option>` +
      groups.map(g => `<option value="${esc(g.id)}">${esc(g.name)}</option>`).join('');
    for (const id of ['#filter-compose-group', '#filter-standalone-group']) {
      const sel = $(id);
      const prev = sel.value;
      sel.innerHTML = optHTML;
      sel.value = prev;
    }
  }

  function findGroupForTarget(key) {
    const ov = state.overview;
    if (!ov) return null;
    const tc = ov.targets && ov.targets[key];
    if (tc && tc.group_id) {
      const g = (ov.groups || []).find(x => x.id === tc.group_id);
      if (g) return g;
    }
    return (ov.groups || []).find(g => (g.members || []).includes(key)) || null;
  }

  function renderComposeList() {
    const ov = state.overview;
    if (!ov) return;
    const q = ($('#search-compose').value || '').toLowerCase().trim();
    const grpFilter = $('#filter-compose-group').value;
    const checkCache = ov.check_cache || {};
    const effMap = ov.effective_policies || {};
    const targets = ov.targets || {};

    const items = (ov.compose_projects || []).filter(p => {
      const g = findGroupForTarget(p.key);
      if (grpFilter === '__none__' && g) return false;
      if (grpFilter && grpFilter !== '__none__' && (!g || g.id !== grpFilter)) return false;
      if (!q) return true;
      const hay = [
        p.name, p.working_dir,
        ...(p.containers || []).map(c => `${c.name} ${c.compose_service} ${c.image}`),
        ...(p.disk_services || []).map(s => `${s.service_name} ${s.image}`)
      ].join(' ').toLowerCase();
      return hay.includes(q);
    });

    const wrap = $('#compose-list');
    if (items.length === 0) {
      wrap.innerHTML = `<div class="empty-state">没有匹配的 Docker Compose 项目</div>`;
      return;
    }

    wrap.innerHTML = items.map(p => {
      const g = findGroupForTarget(p.key);
      const eff = effMap[p.key];
      const tc = targets[p.key] || {};
      const excludedSet = new Set(tc.excluded_services || []);
      const expanded = state.expandedProjects.has(p.name);
      const hasUpdate = (p.containers || []).some(c => checkCache[c.name]?.update_available);
      const runBadge = p.running_count > 0
        ? `<span class="badge badge-success">运行 ${p.running_count}/${p.total_count}</span>`
        : `<span class="badge badge-muted">已停止 (${p.total_count})</span>`;

      let bodyHTML = '';
      if (expanded) {
        if ((p.containers || []).length > 0) {
          bodyHTML = `<div class="card-body"><div class="table-wrap"><table>
            <thead><tr><th>服务 / 容器</th><th>镜像</th><th>状态</th><th>更新检查</th><th>快捷操作</th></tr></thead>
            <tbody>
              ${p.containers.map(c => {
                const ck = checkCache[c.name];
                const svc = c.compose_service || c.name;
                const isExcl = excludedSet.has(svc) || excludedSet.has(c.name);
                let ckHTML = '<span class="muted">未检查</span>';
                if (isExcl) ckHTML = '<span class="badge badge-muted">已排除</span>';
                else if (ck) {
                  if (ck.error) ckHTML = `<span class="badge badge-danger" title="${esc(ck.error)}">检查失败</span>`;
                  else if (ck.update_available) ckHTML = `<span class="badge badge-warn">发现新版本 (${esc(ck.remote_digest || '')})</span>`;
                  else if (ck.pinned_skipped) ckHTML = `<span class="badge badge-muted">跳过固定版本</span>`;
                  else ckHTML = `<span class="badge badge-success">最新 · ${formatTime(ck.checked_at)}</span>`;
                }
                return `<tr>
                  <td><strong>${esc(svc)}</strong><div class="muted mono">${esc(c.name)}</div></td>
                  <td class="mono">${esc(c.image)} ${c.is_pinned_tag ? '<span class="badge badge-muted">固定版本</span>' : ''}</td>
                  <td><span class="badge ${c.state === 'running' ? 'badge-success' : 'badge-muted'}">${esc(c.status_text || c.state)}</span></td>
                  <td>${ckHTML}</td>
                  <td>
                    <button class="btn btn-ghost btn-sm" data-log-container="${esc(c.name)}">日志</button>
                    <button class="btn btn-ghost btn-sm" data-caction="restart" data-cname="${esc(c.name)}">重启</button>
                  </td>
                </tr>`;
              }).join('')}
            </tbody>
          </table></div></div>`;
        } else {
          bodyHTML = `<div class="card-body"><div class="muted">磁盘发现的 Compose 项目，当前尚未创建容器。配置中的服务：${(p.disk_services || []).map(s => `<span class="badge badge-muted">${esc(s.service_name)} (${esc(s.image || '-')})</span>`).join(' ') || '无'}</div></div>`;
        }
      }

      return `<div class="card">
        <div class="card-header">
          <div style="cursor:pointer;flex:1" data-toggle-project="${esc(p.name)}">
            <div class="card-title-row">
              <span>${expanded ? '▾' : '▸'}</span>
              <span class="card-title">${esc(p.name)}</span>
              ${runBadge}
              ${g ? `<span class="badge" style="background:${esc(g.color)}22;color:${esc(g.color)}">${esc(g.name)}</span>` : ''}
              ${hasUpdate ? '<span class="badge badge-warn">有可用更新</span>' : ''}
              ${p.discovered_from_disk ? '<span class="badge badge-muted">仅磁盘文件</span>' : ''}
            </div>
            <div class="card-meta">
              <span class="mono">${esc(p.working_dir || (p.config_files || []).join(', ') || '-')}</span>
              <span>策略：<strong>${esc(describePolicy(eff))}</strong>${eff && eff.source !== 'none' ? ` (${esc(sourceLabel(eff.source))})` : ''}</span>
              ${eff && eff.next_run_at ? `<span>下次计划：${formatTime(eff.next_run_at)}</span>` : ''}
            </div>
          </div>
          <div class="card-actions">
            <button class="btn btn-ghost btn-sm" data-policy-target="${esc(p.key)}" data-policy-type="compose" data-policy-name="${esc(p.name)}">策略设置</button>
            <button class="btn btn-secondary btn-sm" data-act="check" data-tt="compose" data-tn="${esc(p.name)}" ${p.containers.length === 0 ? 'disabled' : ''}>检查</button>
            <button class="btn btn-primary btn-sm" data-act="update" data-tt="compose" data-tn="${esc(p.name)}" ${p.containers.length === 0 ? 'disabled' : ''}>更新</button>
          </div>
        </div>
        ${bodyHTML}
      </div>`;
    }).join('');
  }

  function renderStandaloneList() {
    const ov = state.overview;
    if (!ov) return;
    const q = ($('#search-standalone').value || '').toLowerCase().trim();
    const grpFilter = $('#filter-standalone-group').value;
    const checkCache = ov.check_cache || {};
    const effMap = ov.effective_policies || {};

    const items = (ov.standalone_containers || []).filter(c => {
      const key = `container:${c.name}`;
      const g = findGroupForTarget(key);
      if (grpFilter === '__none__' && g) return false;
      if (grpFilter && grpFilter !== '__none__' && (!g || g.id !== grpFilter)) return false;
      if (!q) return true;
      return `${c.name} ${c.image}`.toLowerCase().includes(q);
    });

    const wrap = $('#standalone-list');
    if (items.length === 0) {
      wrap.innerHTML = `<div class="empty-state">没有匹配的独立 Docker 容器</div>`;
      return;
    }

    wrap.innerHTML = items.map(c => {
      const key = `container:${c.name}`;
      const g = findGroupForTarget(key);
      const eff = effMap[key];
      const ck = checkCache[c.name];
      return `<div class="card">
        <div class="card-header">
          <div style="flex:1">
            <div class="card-title-row">
              <span class="card-title">${esc(c.name)}</span>
              <span class="badge ${c.state === 'running' ? 'badge-success' : 'badge-muted'}">${esc(c.status_text || c.state)}</span>
              ${c.is_pinned_tag ? '<span class="badge badge-muted">固定版本</span>' : ''}
              ${g ? `<span class="badge" style="background:${esc(g.color)}22;color:${esc(g.color)}">${esc(g.name)}</span>` : ''}
              ${ck?.update_available ? '<span class="badge badge-warn">有可用更新</span>' : ''}
            </div>
            <div class="card-meta">
              <span class="mono">${esc(c.image)}</span>
              ${(c.ports || []).length ? `<span class="mono">端口: ${esc(c.ports.slice(0, 4).join(', '))}</span>` : ''}
              <span>策略：<strong>${esc(describePolicy(eff))}</strong>${eff && eff.source !== 'none' ? ` (${esc(sourceLabel(eff.source))})` : ''}</span>
              ${eff && eff.next_run_at ? `<span>下次计划：${formatTime(eff.next_run_at)}</span>` : ''}
            </div>
          </div>
          <div class="card-actions">
            <button class="btn btn-ghost btn-sm" data-log-container="${esc(c.name)}">日志</button>
            <button class="btn btn-ghost btn-sm" data-caction="${c.state === 'running' ? 'restart' : 'start'}" data-cname="${esc(c.name)}">${c.state === 'running' ? '重启' : '启动'}</button>
            <button class="btn btn-ghost btn-sm" data-policy-target="${esc(key)}" data-policy-type="container" data-policy-name="${esc(c.name)}">策略设置</button>
            <button class="btn btn-secondary btn-sm" data-act="check" data-tt="container" data-tn="${esc(c.name)}">检查</button>
            <button class="btn btn-primary btn-sm" data-act="update" data-tt="container" data-tn="${esc(c.name)}">更新</button>
          </div>
        </div>
      </div>`;
    }).join('');
  }

  function renderGroupsList() {
    const ov = state.overview;
    if (!ov) return;
    const groups = ov.groups || [];
    const nextRuns = ov.group_next_runs || {};
    const wrap = $('#groups-list');
    if (groups.length === 0) {
      wrap.innerHTML = `<div class="empty-state" style="grid-column:1/-1">还没有自定义分组。点击右上角「+ 新建分组」，把常用容器或 Compose 项目分组并设定统一更新窗口（例如「网络代理组 · 每周日 04:00」）。</div>`;
      return;
    }
    wrap.innerHTML = groups.map(g => {
      const eff = { policy: g.policy };
      const nr = nextRuns[g.id];
      const members = g.members || [];
      return `<div class="group-card" style="border-top-color:${esc(g.color || '#2563eb')}">
        <div style="display:flex;justify-content:space-between;align-items:flex-start;gap:10px">
          <div>
            <div class="card-title">${esc(g.name)}</div>
            <div class="muted" style="font-size:12px;margin-top:2px">${esc(g.description || '无描述')}</div>
          </div>
          <span class="badge ${g.policy?.enabled ? 'badge-success' : 'badge-muted'}">${g.policy?.enabled ? '调度启用' : '未启用'}</span>
        </div>
        <div style="font-size:13px">
          <div><strong>策略：</strong>${esc(describePolicy(eff))}</div>
          ${nr ? `<div class="muted" style="font-size:12px">下次执行：${formatTime(nr)}</div>` : ''}
        </div>
        <div class="member-chips">
          ${members.length ? members.map(m => {
            const isC = m.startsWith('compose:');
            return `<span class="badge ${isC ? 'badge-primary' : 'badge-muted'}">${isC ? 'Compose' : '容器'}: ${esc(m.split(':').slice(1).join(':'))}</span>`;
          }).join('') : '<span class="muted" style="font-size:12px">暂无成员</span>'}
        </div>
        <div class="card-actions" style="margin-top:auto;padding-top:6px;border-top:1px solid var(--border)">
          <button class="btn btn-secondary btn-sm" data-group-act="check" data-gid="${esc(g.id)}">检查整组</button>
          <button class="btn btn-primary btn-sm" data-group-act="update" data-gid="${esc(g.id)}">更新整组</button>
          <div style="flex:1"></div>
          <button class="btn btn-ghost btn-sm" data-edit-group="${esc(g.id)}">编辑</button>
          <button class="btn btn-danger btn-sm" data-del-group="${esc(g.id)}">删除</button>
        </div>
      </div>`;
    }).join('');
  }

  function renderHistoryList() {
    const wrap = $('#history-list');
    if (!state.history.length) {
      wrap.innerHTML = `<div class="empty-state">暂无检查或更新记录</div>`;
      return;
    }
    wrap.innerHTML = state.history.map(h => {
      const exp = state.expandedHistory.has(h.id);
      const dur = h.duration_ms ? `${(h.duration_ms / 1000).toFixed(1)}s` : '-';
      let body = '';
      if (exp) {
        body = `<div class="card-body">
          ${(h.items || []).length ? `<div class="table-wrap" style="margin-bottom:10px"><table>
            <thead><tr><th>容器</th><th>镜像</th><th>结果</th><th>说明</th></tr></thead>
            <tbody>${h.items.map(it => `<tr>
              <td class="mono">${esc(it.container_name)}</td>
              <td class="mono">${esc(it.image)}</td>
              <td>${statusBadge(it.status)}</td>
              <td>${esc(it.message || '')} ${it.proxy_used ? `<span class="badge badge-muted">代理: ${esc(it.proxy_used)}</span>` : ''}</td>
            </tr>`).join('')}</tbody>
          </table></div>` : ''}
          ${(h.logs || []).length ? `<div class="log-box">${esc(h.logs.join('\n'))}</div>` : '<div class="muted">无详细日志</div>'}
        </div>`;
      }
      return `<div class="card">
        <div class="card-header" style="cursor:pointer" data-toggle-history="${esc(h.id)}">
          <div style="flex:1">
            <div class="card-title-row">
              <span>${exp ? '▾' : '▸'}</span>
              <span class="card-title">${esc(h.target_name)}</span>
              <span class="badge badge-muted">${h.target_type === 'compose' ? 'Compose' : '独立容器'}</span>
              <span class="badge badge-muted">${h.trigger === 'schedule' ? '定时' : '手动'} · ${h.action === 'update' ? '更新' : '检查'}</span>
              ${statusBadge(h.status)}
              ${h.syno_stop_used ? '<span class="badge badge-success">synowebapi 零误报</span>' : ''}
            </div>
            <div class="card-meta">
              <span>${formatTime(h.started_at)}</span>
              <span>耗时 ${dur}</span>
              <span>${esc(h.summary || '')}</span>
            </div>
          </div>
        </div>
        ${body}
      </div>`;
    }).join('');
  }

  // Reusable Policy Form HTML builder
  function renderPolicyFieldsHTML(prefix, policy = {}, allowOverrideFlags = true) {
    const p = {
      enabled: false,
      mode: 'update',
      frequency: 'weekly',
      time_of_day: '04:00',
      weekdays: [0],
      month_days: [1],
      interval_hours: 24,
      cron_expr: '0 4 * * 0',
      ...policy,
    };
    const wdSet = new Set(p.weekdays && p.weekdays.length ? p.weekdays : [0]);
    return `
      <label class="checkbox-row">
        <input type="checkbox" id="${prefix}-enabled" ${p.enabled ? 'checked' : ''} />
        <strong>启用定时调度</strong>
      </label>
      <div id="${prefix}-body" class="${p.enabled ? '' : 'muted'}">
        <div class="field-row">
          <label class="field">
            <span>执行模式</span>
            <select id="${prefix}-mode">
              <option value="update" ${p.mode !== 'check_only' ? 'selected' : ''}>自动拉取并更新</option>
              <option value="check_only" ${p.mode === 'check_only' ? 'selected' : ''}>仅检查新版本（不重启）</option>
            </select>
          </label>
          <label class="field">
            <span>更新频次</span>
            <select id="${prefix}-freq">
              <option value="daily" ${p.frequency === 'daily' ? 'selected' : ''}>每天</option>
              <option value="weekly" ${p.frequency === 'weekly' ? 'selected' : ''}>每周指定星期</option>
              <option value="monthly" ${p.frequency === 'monthly' ? 'selected' : ''}>每月指定日期</option>
              <option value="interval_hours" ${p.frequency === 'interval_hours' ? 'selected' : ''}>每隔 N 小时</option>
              <option value="cron" ${p.frequency === 'cron' ? 'selected' : ''}>自定义 Cron 表达式</option>
            </select>
          </label>
          <label class="field" id="${prefix}-time-wrap">
            <span>执行时间 (HH:MM)</span>
            <input type="time" class="input" id="${prefix}-time" value="${esc(p.time_of_day || '04:00')}" />
          </label>
        </div>

        <div class="field" id="${prefix}-weekdays-wrap">
          <span>选择星期（可多选，再次点击取消）</span>
          <div class="pill-picker" id="${prefix}-weekdays">
            ${WEEKDAYS.map((name, idx) => `<span class="pill-toggle ${wdSet.has(idx) ? 'selected' : ''}" data-wd="${idx}">${name}</span>`).join('')}
          </div>
        </div>

        <label class="field" id="${prefix}-monthdays-wrap">
          <span>每月日期（逗号分隔，如 1,15）</span>
          <input type="text" class="input" id="${prefix}-monthdays" value="${esc((p.month_days && p.month_days.length ? p.month_days : [1]).join(','))}" />
        </label>

        <label class="field" id="${prefix}-interval-wrap">
          <span>间隔小时数</span>
          <input type="number" min="1" max="720" class="input" id="${prefix}-interval" value="${p.interval_hours || 24}" />
        </label>

        <label class="field" id="${prefix}-cron-wrap">
          <span>5 位 Cron 表达式（分 时 日 月 周，例如 <code>0 4 * * 0</code> 表示每周日 04:00）</span>
          <input type="text" class="input mono" id="${prefix}-cron" value="${esc(p.cron_expr || '0 4 * * 0')}" />
        </label>

        ${allowOverrideFlags ? `
        <div class="field-row" style="margin-top:8px">
          <label class="field">
            <span>synowebapi 零误报停机</span>
            <select id="${prefix}-syno">
              <option value="inherit" ${p.use_syno_stop == null ? 'selected' : ''}>跟随全局默认</option>
              <option value="true" ${p.use_syno_stop === true ? 'selected' : ''}>强制开启</option>
              <option value="false" ${p.use_syno_stop === false ? 'selected' : ''}>强制关闭</option>
            </select>
          </label>
          <label class="field">
            <span>失败自动回滚</span>
            <select id="${prefix}-rollback">
              <option value="inherit" ${p.auto_rollback == null ? 'selected' : ''}>跟随全局默认</option>
              <option value="true" ${p.auto_rollback === true ? 'selected' : ''}>强制开启</option>
              <option value="false" ${p.auto_rollback === false ? 'selected' : ''}>强制关闭</option>
            </select>
          </label>
          <label class="field">
            <span>跳过固定版本号标签</span>
            <select id="${prefix}-pinned">
              <option value="inherit" ${p.skip_pinned_tags == null ? 'selected' : ''}>跟随全局默认</option>
              <option value="true" ${p.skip_pinned_tags === true ? 'selected' : ''}>强制开启</option>
              <option value="false" ${p.skip_pinned_tags === false ? 'selected' : ''}>强制关闭</option>
            </select>
          </label>
        </div>` : ''}
      </div>
    `;
  }

  function bindPolicyForm(root, prefix, onDirty) {
    const syncVis = () => {
      const freq = $(`#${prefix}-freq`, root).value;
      $(`#${prefix}-time-wrap`, root).classList.toggle('hidden', freq === 'interval_hours' || freq === 'cron');
      $(`#${prefix}-weekdays-wrap`, root).classList.toggle('hidden', freq !== 'weekly');
      $(`#${prefix}-monthdays-wrap`, root).classList.toggle('hidden', freq !== 'monthly');
      $(`#${prefix}-interval-wrap`, root).classList.toggle('hidden', freq !== 'interval_hours');
      $(`#${prefix}-cron-wrap`, root).classList.toggle('hidden', freq !== 'cron');
    };
    const enabledEl = $(`#${prefix}-enabled`, root);
    const bodyEl = $(`#${prefix}-body`, root);
    if (enabledEl && bodyEl) {
      enabledEl.addEventListener('change', () => {
        bodyEl.classList.toggle('muted', !enabledEl.checked);
        if (onDirty) onDirty();
      });
    }
    $(`#${prefix}-freq`, root).addEventListener('change', () => {
      syncVis();
      if (onDirty) onDirty();
    });
    $$(`#${prefix}-weekdays .pill-toggle`, root).forEach(el => {
      el.addEventListener('click', () => {
        const selected = $$(`#${prefix}-weekdays .pill-toggle.selected`, root);
        if (el.classList.contains('selected') && selected.length <= 1) {
          toast('请至少保留选择一天，或先点击其他星期再取消', 'info');
          return;
        }
        el.classList.toggle('selected');
        if (onDirty) onDirty();
      });
    });
    syncVis();
  }

  function readPolicyForm(root, prefix, allowOverrideFlags = true) {
    const triBool = (selId) => {
      const el = $(`#${selId}`, root);
      if (!el || el.value === 'inherit') return null;
      return el.value === 'true';
    };
    const weekdays = $$(`#${prefix}-weekdays .pill-toggle.selected`, root).map(el => Number(el.dataset.wd));
    const monthDays = ($(`#${prefix}-monthdays`, root).value || '1')
      .split(',').map(x => parseInt(x.trim(), 10)).filter(n => n >= 1 && n <= 31);
    const policy = {
      enabled: $(`#${prefix}-enabled`, root).checked,
      mode: $(`#${prefix}-mode`, root).value,
      frequency: $(`#${prefix}-freq`, root).value,
      time_of_day: $(`#${prefix}-time`, root).value || '04:00',
      weekdays: weekdays.length ? weekdays : [0],
      month_days: monthDays.length ? monthDays : [1],
      interval_hours: parseInt($(`#${prefix}-interval`, root).value, 10) || 24,
      cron_expr: $(`#${prefix}-cron`, root).value.trim(),
    };
    if (allowOverrideFlags) {
      const sy = triBool(`${prefix}-syno`);
      const rb = triBool(`${prefix}-rollback`);
      const pn = triBool(`${prefix}-pinned`);
      if (sy !== null) policy.use_syno_stop = sy;
      if (rb !== null) policy.auto_rollback = rb;
      if (pn !== null) policy.skip_pinned_tags = pn;
    }
    return policy;
  }

  // Modal: Target Policy Editor
  function openTargetPolicyModal(key, type, name) {
    const ov = state.overview;
    const tc = (ov.targets && ov.targets[key]) || { key };
    const groups = ov.groups || [];
    const hasOverride = tc.override_policy != null;

    let excludedHTML = '';
    if (type === 'compose') {
      const proj = (ov.compose_projects || []).find(p => p.name === name);
      const svcs = (proj?.containers || []).map(c => c.compose_service || c.name);
      const exSet = new Set(tc.excluded_services || []);
      if (svcs.length > 0) {
        excludedHTML = `<div class="field">
          <span>排除以下服务（更新该项目时跳过，例如数据库）</span>
          <div class="pill-picker" id="tp-excluded">
            ${svcs.map(s => `<span class="pill-toggle ${exSet.has(s) ? 'selected' : ''}" data-svc="${esc(s)}">${esc(s)}</span>`).join('')}
          </div>
        </div>`;
      }
    }

    const bodyHTML = `
      <label class="field">
        <span>归属自定义分组</span>
        <select id="tp-group" class="input">
          <option value="">不归属任何分组</option>
          ${groups.map(g => `<option value="${esc(g.id)}" ${tc.group_id === g.id ? 'selected' : ''}>${esc(g.name)}</option>`).join('')}
        </select>
      </label>
      ${excludedHTML}
      <label class="checkbox-row" style="margin-top:12px">
        <input type="checkbox" id="tp-use-override" ${hasOverride ? 'checked' : ''} />
        <strong>为此${type === 'compose' ? '项目' : '容器'}配置独立更新策略（优先于分组和全局策略）</strong>
      </label>
      <div id="tp-override-box" class="${hasOverride ? '' : 'hidden'}" style="padding:12px;border:1px solid var(--border);border-radius:10px;background:var(--surface-2);margin-top:8px">
        ${renderPolicyFieldsHTML('tp', tc.override_policy || { enabled: true }, true)}
      </div>
      <label class="field" style="margin-top:12px">
        <span>备注</span>
        <input type="text" id="tp-note" class="input" value="${esc(tc.note || '')}" placeholder="可选备注" />
      </label>
    `;
    const footerHTML = `
      <button class="btn btn-ghost" id="tp-cancel">取消</button>
      <button class="btn btn-primary" id="tp-save">保存策略</button>
    `;
    openModal(`策略设置 · ${name}`, bodyHTML, footerHTML, (body, footer) => {
      bindPolicyForm(body, 'tp');
      $$('#tp-excluded .pill-toggle', body).forEach(el => el.addEventListener('click', () => el.classList.toggle('selected')));
      $('#tp-use-override', body).addEventListener('change', (e) => {
        $('#tp-override-box', body).classList.toggle('hidden', !e.target.checked);
      });
      $('#tp-cancel', footer).addEventListener('click', closeModal);
      $('#tp-save', footer).addEventListener('click', async () => {
        try {
          const useOv = $('#tp-use-override', body).checked;
          const payload = {
            key,
            group_id: $('#tp-group', body).value,
            override_policy: useOv ? readPolicyForm(body, 'tp', true) : null,
            excluded_services: $$('#tp-excluded .pill-toggle.selected', body).map(el => el.dataset.svc),
            note: $('#tp-note', body).value.trim(),
          };
          await api(`/api/targets/${encodeURIComponent(key)}`, { method: 'PUT', body: JSON.stringify(payload) });
          toast('策略已保存', 'success');
          closeModal();
          await loadOverview();
        } catch (e) {
          toast(e.message, 'error');
        }
      });
    });
  }

  // Modal: Group Editor
  function openGroupModal(existing) {
    const ov = state.overview;
    const grp = existing || {
      name: '',
      description: '',
      color: GROUP_COLORS[0],
      policy: { enabled: true, mode: 'update', frequency: 'weekly', time_of_day: '04:00', weekdays: [0] },
      members: [],
    };
    const memberSet = new Set(grp.members || []);
    const allTargets = [
      ...(ov.compose_projects || []).map(p => ({ key: p.key, label: `[Compose] ${p.name}` })),
      ...(ov.standalone_containers || []).map(c => ({ key: `container:${c.name}`, label: `[独立容器] ${c.name}` })),
    ];

    const bodyHTML = `
      <div class="field-row">
        <label class="field">
          <span>分组名称</span>
          <input type="text" id="gp-name" class="input" value="${esc(grp.name)}" placeholder="例如：核心网络、媒体服务" />
        </label>
        <label class="field">
          <span>标签颜色</span>
          <div class="pill-picker" id="gp-colors">
            ${GROUP_COLORS.map(c => `<span class="pill-toggle ${grp.color === c ? 'selected' : ''}" data-color="${c}" style="background:${c};color:#fff;border-color:${c}">${grp.color === c ? '✓' : ' '}</span>`).join('')}
          </div>
        </label>
      </div>
      <label class="field">
        <span>分组描述</span>
        <input type="text" id="gp-desc" class="input" value="${esc(grp.description || '')}" placeholder="可选" />
      </label>
      <div style="padding:12px;border:1px solid var(--border);border-radius:10px;background:var(--surface-2);margin-bottom:12px">
        ${renderPolicyFieldsHTML('gp', grp.policy, true)}
      </div>
      <div class="field">
        <span>分组成员（可混合选择 Compose 项目与独立容器）</span>
        <div class="member-picker" id="gp-members">
          ${allTargets.map(t => `<label class="member-item">
            <input type="checkbox" value="${esc(t.key)}" ${memberSet.has(t.key) ? 'checked' : ''} />
            <span>${esc(t.label)}</span>
          </label>`).join('') || '<div class="muted">暂无可选项目或容器</div>'}
        </div>
      </div>
    `;
    const footerHTML = `
      <button class="btn btn-ghost" id="gp-cancel">取消</button>
      <button class="btn btn-primary" id="gp-save">${existing ? '保存分组' : '创建分组'}</button>
    `;
    openModal(existing ? `编辑分组 · ${grp.name}` : '新建自定义分组', bodyHTML, footerHTML, (body, footer) => {
      bindPolicyForm(body, 'gp');
      let selectedColor = grp.color || GROUP_COLORS[0];
      $$('#gp-colors .pill-toggle', body).forEach(el => {
        el.addEventListener('click', () => {
          selectedColor = el.dataset.color;
          $$('#gp-colors .pill-toggle', body).forEach(x => { x.classList.remove('selected'); x.textContent = ' '; });
          el.classList.add('selected');
          el.textContent = '✓';
        });
      });
      $('#gp-cancel', footer).addEventListener('click', closeModal);
      $('#gp-save', footer).addEventListener('click', async () => {
        try {
          const members = $$('#gp-members input[type="checkbox"]:checked', body).map(x => x.value);
          const payload = {
            id: grp.id || '',
            name: $('#gp-name', body).value.trim(),
            description: $('#gp-desc', body).value.trim(),
            color: selectedColor,
            policy: readPolicyForm(body, 'gp', true),
            members,
          };
          if (existing) {
            await api(`/api/groups/${encodeURIComponent(existing.id)}`, { method: 'PUT', body: JSON.stringify(payload) });
            toast('分组已更新', 'success');
          } else {
            await api('/api/groups', { method: 'POST', body: JSON.stringify(payload) });
            toast('分组已创建', 'success');
          }
          closeModal();
          await loadOverview();
        } catch (e) {
          toast(e.message, 'error');
        }
      });
    });
  }

  // Modal: Container Logs
  async function openLogsModal(containerName) {
    openModal(`容器日志 · ${containerName}`, `<div class="muted">加载中...</div>`, `<button class="btn btn-ghost" id="lg-close">关闭</button>`, async (body, footer) => {
      $('#lg-close', footer).addEventListener('click', closeModal);
      try {
        const res = await api(`/api/containers/${encodeURIComponent(containerName)}/logs?tail=180`);
        body.innerHTML = `<div class="log-box">${esc(res.logs || '（暂无日志输出）')}</div>`;
      } catch (e) {
        body.innerHTML = `<div class="error-text">${esc(e.message)}</div>`;
      }
    });
  }

  function setSettingsDirty(dirty) {
    state.settingsDirty = dirty;
    const bar = $('#settings-dirty-bar');
    if (bar) bar.classList.toggle('hidden', !dirty);
  }

  // Settings Tab
  function renderSettings() {
    const cfg = state.overview?.config;
    if (!cfg) return;
    state.settingsRendered = true;
    state.settingsDirty = false;
    const container = $('#settings-container');
    const proxyRules = (cfg.proxy?.rules || []).map((r, i) => renderProxyRuleRow(r, i)).join('');
    const notifyItems = (cfg.notifications || []).map((n, i) => renderNotifyRow(n, i)).join('');

    container.innerHTML = `
      <div id="settings-dirty-bar" class="active-bar hidden" style="justify-content:space-between;position:sticky;top:10px;z-index:20">
        <span><strong>有未保存的全局设置修改</strong>（点击保存后生效）</span>
        <div style="display:flex;gap:8px">
          <button class="btn btn-ghost btn-sm" id="btn-discard-settings">撤销更改</button>
          <button class="btn btn-primary btn-sm" id="btn-save-settings-top">立即保存全局设置</button>
        </div>
      </div>

      <div class="section-card">
        <h3>1. 基础与安全更新默认项</h3>
        <p class="section-desc">所有未单独覆盖的项目和分组都会继承这里的默认行为。</p>
        <div class="field-row">
          <label class="field">
            <span>Compose 扫描目录（逗号分隔）</span>
            <input type="text" class="input mono" id="set-dirs" value="${esc((cfg.scan?.compose_dirs || []).join(', '))}" />
          </label>
          <label class="field">
            <span>时区</span>
            <input type="text" class="input" id="set-tz" value="${esc(cfg.timezone || 'Asia/Shanghai')}" />
          </label>
          <label class="field">
            <span>更新后健康检查超时（秒）</span>
            <input type="number" min="10" max="300" class="input" id="set-hwait" value="${cfg.update_defaults?.health_wait_seconds || 45}" />
          </label>
        </div>
        <label class="checkbox-row"><input type="checkbox" id="set-syno" ${cfg.update_defaults?.use_syno_stop ? 'checked' : ''} /> 更新前通过群晖 <code>synowebapi</code> 停机（彻底消除“容器意外停止”误报）</label>
        <label class="checkbox-row"><input type="checkbox" id="set-rb" ${cfg.update_defaults?.auto_rollback ? 'checked' : ''} /> 启动/健康校验失败时自动回滚至旧镜像/旧容器</label>
        <label class="checkbox-row"><input type="checkbox" id="set-prune" ${cfg.update_defaults?.auto_prune_old_image ? 'checked' : ''} /> 更新成功后自动清理被替换的旧镜像</label>
        <label class="checkbox-row"><input type="checkbox" id="set-pinned" ${cfg.update_defaults?.skip_pinned_tags ? 'checked' : ''} /> 默认跳过固定版本号标签（如 <code>postgres:14</code>、<code>v1.55.0</code>、<code>1.1.16</code>）</label>
        <label class="checkbox-row"><input type="checkbox" id="set-stopped" ${cfg.scan?.include_stopped ? 'checked' : ''} /> 展示已停止的容器和仅存在于磁盘的 Compose 项目</label>
      </div>

      <div class="section-card">
        <h3>2. 全局默认定时策略（按类型兜底）</h3>
        <p class="section-desc">当项目/容器未配独立策略且未加入自定义分组时生效（默认关闭，推荐按需开启）。</p>
        <div class="field-row">
          <div style="padding:12px;border:1px solid var(--border);border-radius:10px;background:var(--surface-2)">
            <div style="font-weight:700;margin-bottom:8px">全局 Compose 项目默认策略</div>
            ${renderPolicyFieldsHTML('gc', cfg.global_compose_policy, false)}
          </div>
          <div style="padding:12px;border:1px solid var(--border);border-radius:10px;background:var(--surface-2)">
            <div style="font-weight:700;margin-bottom:8px">全局独立容器默认策略</div>
            ${renderPolicyFieldsHTML('gs', cfg.global_container_policy, false)}
          </div>
        </div>
      </div>

      <div class="section-card">
        <h3>3. 按镜像源配置拉取代理</h3>
        <p class="section-desc">按从上到下顺序匹配（支持 <code>docker.io</code>、<code>ghcr.io</code>、<code>*.aliyuncs.com</code> 等通配）。填 <code>DIRECT</code> 或留空表示直连；匹配到代理的镜像将通过内置 Registry V2 客户端经代理拉取并导入，无需重启群晖 Docker 服务。</p>
        <label class="field" style="max-width:420px">
          <span>未命中规则时的默认代理（留空为直连）</span>
          <input type="text" class="input mono" id="set-defproxy" value="${esc(cfg.proxy?.default_proxy || '')}" placeholder="例如 http://192.168.50.240:6152" />
        </label>
        <div id="proxy-rules-box">${proxyRules}</div>
        <button class="btn btn-ghost btn-sm" id="btn-add-proxy">+ 添加代理规则</button>
      </div>

      <div class="section-card">
        <h3>4. 更新结果推送通知</h3>
        <p class="section-desc">支持 Webhook、Bark、Telegram、企业微信、钉钉，可一键发送测试消息。</p>
        <div id="notify-list-box">${notifyItems}</div>
        <button class="btn btn-ghost btn-sm" id="btn-add-notify">+ 添加通知通道</button>
      </div>

      <div style="display:flex;justify-content:flex-end">
        <button class="btn btn-primary" id="btn-save-settings">保存全部全局设置</button>
      </div>

      <div class="section-card">
        <h3>5. 面板登录密码保护</h3>
        <p class="section-desc">开启后访问本面板需先输入用户名和密码（适合开启反向代理或多人共享局域网时启用）。</p>
        <label class="checkbox-row"><input type="checkbox" id="auth-enabled" ${cfg.auth?.enabled ? 'checked' : ''} /> 启用登录保护</label>
        <div class="field-row" style="max-width:540px">
          <label class="field">
            <span>用户名</span>
            <input type="text" class="input" id="auth-user" value="${esc(cfg.auth?.username || 'admin')}" />
          </label>
          <label class="field">
            <span>新密码（至少 6 位，不改可留空）</span>
            <input type="password" class="input" id="auth-pass" placeholder="••••••" />
          </label>
        </div>
        <button class="btn btn-secondary btn-sm" id="btn-save-auth">保存登录保护设置</button>
      </div>
    `;

    const markDirty = () => setSettingsDirty(true);
    bindPolicyForm(container, 'gc', markDirty);
    bindPolicyForm(container, 'gs', markDirty);

    $$('input, select, textarea', container).forEach(el => {
      if (el.id && el.id.startsWith('auth-')) return;
      el.addEventListener('change', markDirty);
      if (el.type === 'text' || el.type === 'number') el.addEventListener('input', markDirty);
    });

    $('#btn-add-proxy', container).addEventListener('click', () => {
      const box = $('#proxy-rules-box', container);
      const div = document.createElement('div');
      div.innerHTML = renderProxyRuleRow({ id: 'r-' + Date.now(), enabled: true, registry_pattern: '', proxy_url: '', note: '' }, box.children.length);
      box.appendChild(div.firstElementChild);
      markDirty();
    });

    $('#btn-add-notify', container).addEventListener('click', () => {
      const box = $('#notify-list-box', container);
      const div = document.createElement('div');
      div.innerHTML = renderNotifyRow({ id: 'n-' + Date.now(), name: '新通知通道', type: 'bark', enabled: true, url: '', events: ['updated', 'failed', 'rolled_back'] }, box.children.length);
      box.appendChild(div.firstElementChild);
      markDirty();
    });

    const saveAllSettings = async () => {
      try {
        const rules = $$('#proxy-rules-box .dyn-row', container).map(row => ({
          id: row.dataset.id || ('r-' + Math.random().toString(36).slice(2, 8)),
          enabled: $('.pr-en', row).checked,
          registry_pattern: $('.pr-pat', row).value.trim(),
          proxy_url: $('.pr-url', row).value.trim(),
          note: $('.pr-note', row).value.trim(),
        })).filter(r => r.registry_pattern);

        const notifications = $$('#notify-list-box .dyn-row', container).map(readNotifyRow);

        const payload = {
          timezone: $('#set-tz', container).value.trim() || 'Asia/Shanghai',
          scan: {
            compose_dirs: $('#set-dirs', container).value.split(',').map(s => s.trim()).filter(Boolean),
            include_stopped: $('#set-stopped', container).checked,
          },
          update_defaults: {
            use_syno_stop: $('#set-syno', container).checked,
            health_wait_seconds: parseInt($('#set-hwait', container).value, 10) || 45,
            auto_rollback: $('#set-rb', container).checked,
            auto_prune_old_image: $('#set-prune', container).checked,
            skip_pinned_tags: $('#set-pinned', container).checked,
          },
          proxy: {
            default_proxy: $('#set-defproxy', container).value.trim(),
            rules,
          },
          notifications,
          global_compose_policy: readPolicyForm(container, 'gc', false),
          global_container_policy: readPolicyForm(container, 'gs', false),
        };
        await api('/api/config/settings', { method: 'PUT', body: JSON.stringify(payload) });
        setSettingsDirty(false);
        toast('全局设置已保存', 'success');
        await loadOverview({ forceSettings: true });
      } catch (e) {
        toast(e.message, 'error');
      }
    };

    $('#btn-save-settings', container).addEventListener('click', saveAllSettings);
    $('#btn-save-settings-top', container).addEventListener('click', saveAllSettings);
    $('#btn-discard-settings', container).addEventListener('click', () => renderSettings());

    $('#btn-save-auth', container).addEventListener('click', async () => {
      try {
        await api('/api/auth/password', {
          method: 'POST',
          body: JSON.stringify({
            enabled: $('#auth-enabled', container).checked,
            username: $('#auth-user', container).value.trim() || 'admin',
            password: $('#auth-pass', container).value,
          }),
        });
        toast('登录保护设置已保存', 'success');
        await checkAuth();
        await loadOverview({ forceSettings: true });
      } catch (e) {
        toast(e.message, 'error');
      }
    });
  }

  function renderProxyRuleRow(r) {
    return `<div class="rule-row dyn-row" data-id="${esc(r.id || '')}">
      <input type="checkbox" class="pr-en" ${r.enabled ? 'checked' : ''} title="启用规则" />
      <input type="text" class="input mono pr-pat" value="${esc(r.registry_pattern || '')}" placeholder="镜像源，如 docker.io" />
      <input type="text" class="input mono pr-url" value="${esc(r.proxy_url || '')}" placeholder="http://192.168.50.240:6152 或 DIRECT" />
      <input type="text" class="input pr-note" value="${esc(r.note || '')}" placeholder="备注" />
      <button class="btn btn-danger btn-sm" data-rm-row>删除</button>
    </div>`;
  }

  function renderNotifyRow(n) {
    const evs = new Set(n.events && n.events.length ? n.events : ['updated', 'failed', 'rolled_back']);
    return `<div class="dyn-row" data-id="${esc(n.id || '')}" style="border:1px solid var(--border);border-radius:10px;padding:12px;margin-bottom:10px;background:var(--surface-2)">
      <div class="field-row">
        <label class="field"><span>名称</span><input type="text" class="input nf-name" value="${esc(n.name || '')}" /></label>
        <label class="field"><span>类型</span>
          <select class="input nf-type">
            <option value="bark" ${n.type === 'bark' ? 'selected' : ''}>Bark</option>
            <option value="webhook" ${n.type === 'webhook' ? 'selected' : ''}>通用 Webhook</option>
            <option value="telegram" ${n.type === 'telegram' ? 'selected' : ''}>Telegram Bot</option>
            <option value="wecom" ${n.type === 'wecom' ? 'selected' : ''}>企业微信机器人</option>
            <option value="dingtalk" ${n.type === 'dingtalk' ? 'selected' : ''}>钉钉机器人</option>
          </select>
        </label>
        <label class="field"><span>推送地址 URL</span><input type="text" class="input mono nf-url" value="${esc(n.url || '')}" placeholder="Bark/Webhook URL（TG可留空）" /></label>
      </div>
      <div class="field-row">
        <label class="field"><span>Token / Bot Token（可选）</span><input type="text" class="input mono nf-token" value="${esc(n.token || '')}" /></label>
        <label class="field"><span>Chat ID（Telegram 必填）</span><input type="text" class="input mono nf-chat" value="${esc(n.chat_id || '')}" /></label>
        <label class="field"><span>加签 Secret（钉钉可选）</span><input type="text" class="input mono nf-secret" value="${esc(n.secret || '')}" /></label>
      </div>
      <div style="display:flex;flex-wrap:wrap;gap:12px;align-items:center;margin-top:6px">
        <label class="checkbox-row" style="margin:0"><input type="checkbox" class="nf-en" ${n.enabled ? 'checked' : ''} /> 启用</label>
        <label class="checkbox-row" style="margin:0"><input type="checkbox" class="nf-ev" value="updated" ${evs.has('updated') ? 'checked' : ''} /> 已更新</label>
        <label class="checkbox-row" style="margin:0"><input type="checkbox" class="nf-ev" value="failed" ${evs.has('failed') ? 'checked' : ''} /> 失败</label>
        <label class="checkbox-row" style="margin:0"><input type="checkbox" class="nf-ev" value="rolled_back" ${evs.has('rolled_back') ? 'checked' : ''} /> 已回滚</label>
        <label class="checkbox-row" style="margin:0"><input type="checkbox" class="nf-ev" value="available" ${evs.has('available') ? 'checked' : ''} /> 发现新版本</label>
        <div style="flex:1"></div>
        <button class="btn btn-secondary btn-sm" data-test-notify>发送测试</button>
        <button class="btn btn-danger btn-sm" data-rm-row>删除</button>
      </div>
    </div>`;
  }

  function readNotifyRow(row) {
    return {
      id: row.dataset.id || ('n-' + Math.random().toString(36).slice(2, 8)),
      name: $('.nf-name', row).value.trim() || '通知通道',
      type: $('.nf-type', row).value,
      enabled: $('.nf-en', row).checked,
      url: $('.nf-url', row).value.trim(),
      token: $('.nf-token', row).value.trim(),
      chat_id: $('.nf-chat', row).value.trim(),
      secret: $('.nf-secret', row).value.trim(),
      events: $$('.nf-ev:checked', row).map(x => x.value),
    };
  }

  // Event Wiring
  function bindEvents() {
    $('#login-form').addEventListener('submit', async (e) => {
      e.preventDefault();
      $('#login-err').classList.add('hidden');
      try {
        await api('/api/auth/login', {
          method: 'POST',
          body: JSON.stringify({
            username: $('#login-user').value.trim(),
            password: $('#login-pass').value,
          }),
        });
        $('#login-overlay').classList.add('hidden');
        $('#btn-logout').classList.remove('hidden');
        await loadOverview();
      } catch (err) {
        $('#login-err').textContent = err.message;
        $('#login-err').classList.remove('hidden');
      }
    });

    $('#btn-logout').addEventListener('click', async () => {
      await api('/api/auth/logout', { method: 'POST' });
      showLogin();
    });

    $('#modal-close').addEventListener('click', closeModal);
    $('#modal-overlay').addEventListener('click', (e) => {
      if (e.target === $('#modal-overlay')) closeModal();
    });

    $('#btn-copy-helper').addEventListener('click', () => {
      navigator.clipboard?.writeText($('#helper-cmd').textContent).then(() => toast('已复制命令', 'success'));
    });

    $$('.tab').forEach(btn => {
      btn.addEventListener('click', () => {
        state.activeTab = btn.dataset.tab;
        $$('.tab').forEach(t => t.classList.toggle('active', t === btn));
        $$('.panel').forEach(p => p.classList.toggle('active', p.id === `panel-${state.activeTab}`));
        if (state.activeTab === 'history') loadHistory();
        if (state.activeTab === 'settings' && (!state.settingsRendered || !state.settingsDirty)) renderSettings();
      });
    });

    // Bind settings dynamic row actions once (avoid duplicate listeners across re-renders)
    $('#settings-container').addEventListener('click', async (e) => {
      if (e.target.matches('[data-rm-row]')) {
        e.target.closest('.dyn-row').remove();
        setSettingsDirty(true);
      }
      if (e.target.matches('[data-test-notify]')) {
        const row = e.target.closest('.dyn-row');
        const ch = readNotifyRow(row);
        try {
          await api('/api/notifications/test', { method: 'POST', body: JSON.stringify(ch) });
          toast('测试通知已发送！', 'success');
        } catch (err) {
          toast(err.message, 'error');
        }
      }
    });

    $('#btn-refresh').addEventListener('click', () => {
      if (state.activeTab === 'settings' && state.settingsDirty) {
        if (!confirm('全局设置中有未保存的修改，刷新将丢弃这些更改，是否继续？')) return;
      }
      loadOverview({ forceSettings: true });
      if (state.activeTab === 'history') loadHistory();
    });

    $('#btn-check-all').addEventListener('click', async () => {
      try {
        const res = await api('/api/actions/check', { method: 'POST', body: JSON.stringify({ scope: 'all' }) });
        toast(`已加入检查队列（${(res.job_ids || []).length} 项）`, 'success');
        loadOverview();
      } catch (e) { toast(e.message, 'error'); }
    });

    $('#btn-check-compose-all').addEventListener('click', async () => {
      try {
        const res = await api('/api/actions/check', { method: 'POST', body: JSON.stringify({ scope: 'compose_all' }) });
        toast(`已加入 Compose 检查队列（${(res.job_ids || []).length} 项）`, 'success');
        loadOverview();
      } catch (e) { toast(e.message, 'error'); }
    });

    $('#btn-update-compose-all').addEventListener('click', async () => {
      if (!confirm('确认检查并更新全部运行中的 Compose 项目吗？（已开启跳过固定版本和自动回滚保护）')) return;
      try {
        const res = await api('/api/actions/update', { method: 'POST', body: JSON.stringify({ scope: 'compose_all' }) });
        toast(`已加入更新队列（${(res.job_ids || []).length} 项）`, 'success');
        loadOverview();
      } catch (e) { toast(e.message, 'error'); }
    });

    $('#btn-check-standalone-all').addEventListener('click', async () => {
      try {
        const res = await api('/api/actions/check', { method: 'POST', body: JSON.stringify({ scope: 'container_all' }) });
        toast(`已加入独立容器检查队列（${(res.job_ids || []).length} 项）`, 'success');
        loadOverview();
      } catch (e) { toast(e.message, 'error'); }
    });

    $('#btn-update-standalone-all').addEventListener('click', async () => {
      if (!confirm('确认检查并更新全部独立容器吗？')) return;
      try {
        const res = await api('/api/actions/update', { method: 'POST', body: JSON.stringify({ scope: 'container_all' }) });
        toast(`已加入更新队列（${(res.job_ids || []).length} 项）`, 'success');
        loadOverview();
      } catch (e) { toast(e.message, 'error'); }
    });

    $('#btn-prune').addEventListener('click', async () => {
      if (!confirm('确认清理所有未被使用的悬空 Docker 镜像吗？')) return;
      try {
        const res = await api('/api/actions/prune', { method: 'POST' });
        toast(res.output || '旧镜像清理完成', 'success');
      } catch (e) { toast(e.message, 'error'); }
    });

    $('#btn-new-group').addEventListener('click', () => openGroupModal(null));
    $('#btn-refresh-history').addEventListener('click', loadHistory);
    $('#btn-clear-history').addEventListener('click', async () => {
      if (!confirm('确认清空全部历史记录吗？')) return;
      try {
        await api('/api/history', { method: 'DELETE' });
        toast('历史记录已清空', 'success');
        loadHistory();
      } catch (e) { toast(e.message, 'error'); }
    });

    $('#search-compose').addEventListener('input', renderComposeList);
    $('#filter-compose-group').addEventListener('change', renderComposeList);
    $('#search-standalone').addEventListener('input', renderStandaloneList);
    $('#filter-standalone-group').addEventListener('change', renderStandaloneList);

    // Delegated clicks inside main content
    $('.main-content').addEventListener('click', async (e) => {
      const toggleProj = e.target.closest('[data-toggle-project]');
      if (toggleProj) {
        const name = toggleProj.dataset.toggleProject;
        if (state.expandedProjects.has(name)) state.expandedProjects.delete(name);
        else state.expandedProjects.add(name);
        renderComposeList();
        return;
      }

      const toggleHist = e.target.closest('[data-toggle-history]');
      if (toggleHist) {
        const id = toggleHist.dataset.toggleHistory;
        if (state.expandedHistory.has(id)) state.expandedHistory.delete(id);
        else state.expandedHistory.add(id);
        renderHistoryList();
        return;
      }

      const polBtn = e.target.closest('[data-policy-target]');
      if (polBtn) {
        openTargetPolicyModal(polBtn.dataset.policyTarget, polBtn.dataset.policyType, polBtn.dataset.policyName);
        return;
      }

      const actBtn = e.target.closest('[data-act]');
      if (actBtn) {
        const action = actBtn.dataset.act;
        const tt = actBtn.dataset.tt;
        const tn = actBtn.dataset.tn;
        if (action === 'update' && !confirm(`确认检查并更新 ${tn} 吗？`)) return;
        try {
          await api(`/api/actions/${action}`, {
            method: 'POST',
            body: JSON.stringify({ scope: 'target', target_type: tt, target_name: tn }),
          });
          toast(`已提交${action === 'update' ? '更新' : '检查'}任务：${tn}`, 'success');
          loadOverview();
        } catch (err) { toast(err.message, 'error'); }
        return;
      }

      const grpAct = e.target.closest('[data-group-act]');
      if (grpAct) {
        const action = grpAct.dataset.groupAct;
        const gid = grpAct.dataset.gid;
        if (action === 'update' && !confirm('确认更新该分组下的全部成员吗？')) return;
        try {
          const res = await api(`/api/actions/${action}`, {
            method: 'POST',
            body: JSON.stringify({ scope: 'group', group_id: gid }),
          });
          toast(`已提交分组${action === 'update' ? '更新' : '检查'}（${(res.job_ids || []).length} 项）`, 'success');
          loadOverview();
        } catch (err) { toast(err.message, 'error'); }
        return;
      }

      const editGrp = e.target.closest('[data-edit-group]');
      if (editGrp) {
        const g = (state.overview?.groups || []).find(x => x.id === editGrp.dataset.editGroup);
        if (g) openGroupModal(g);
        return;
      }

      const delGrp = e.target.closest('[data-del-group]');
      if (delGrp) {
        if (!confirm('确认删除该自定义分组吗？（不会影响容器运行，成员将变为未分组）')) return;
        try {
          await api(`/api/groups/${encodeURIComponent(delGrp.dataset.delGroup)}`, { method: 'DELETE' });
          toast('分组已删除', 'success');
          loadOverview();
        } catch (err) { toast(err.message, 'error'); }
        return;
      }

      const logBtn = e.target.closest('[data-log-container]');
      if (logBtn) {
        openLogsModal(logBtn.dataset.logContainer);
        return;
      }

      const cAct = e.target.closest('[data-caction]');
      if (cAct) {
        const action = cAct.dataset.caction;
        const cname = cAct.dataset.cname;
        if (!confirm(`确认通过群晖原生 API ${action === 'restart' ? '重启' : action === 'start' ? '启动' : '停止'}容器 ${cname} 吗？`)) return;
        try {
          await api('/api/actions/container', {
            method: 'POST',
            body: JSON.stringify({ container_name: cname, action }),
          });
          toast(`操作成功：${cname}`, 'success');
          loadOverview();
        } catch (err) { toast(err.message, 'error'); }
      }
    });
  }

  async function init() {
    initTheme();
    bindEvents();
    const ok = await checkAuth();
    if (ok) {
      await loadOverview();
    }
  }

  init();
})();
