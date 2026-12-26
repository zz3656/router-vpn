import { uiSummaryStrip, uiFilterChips } from './components.js';
import { DEFAULT_SERVICE_PORTS, servicePort, esc, fmtBytes, fmtTime, overviewVerdict, validEntryPathInput, planSummary, releaseNotesHTML } from './pure.js';
import { S, serviceDefs, $, stateLabel, stateClass, onlineUsers, showToast, copyText, unwrapData, api, loadData, refreshControlsHtml, syncSessionsUI, render, resetDismissedProblems, renderProblems } from './core.js';
import { userServices, serviceBadgesHtml, sessionTable, EVENT_CATEGORY_LABELS, eventList, fmtRate, renderResourcesSection, renderMonitorSection, renderHostSection, renderInterfaceSection, syncDashboardUI } from './dashboard.js';
import { setupRandomEntry } from './setup.js';
import { confirmDialog, openPasswordDialog } from './main.js';

    function renderOverview() {
      const services = S.status ? S.status.services : {};
      const summary = overviewVerdict(S.status);
      const defs = summary.keys;
      const activeSessions = S.sessions.filter((s) => s.online);
      const pills = defs.map((k) => {
        const cls = stateClass(services[k]);
        return `<span class="protocol-pill ${cls}"><span class="dot ${cls}" aria-hidden="true"></span><strong>${esc(serviceDefs[k].name)}</strong> · ${stateLabel(services[k])}</span>`;
      }).join('');
      return `<section class="health-rail">
        <div class="health-main">
          <div class="health-pills" id="health-pills">${pills}</div>
        </div>
        <div class="health-meta">
          <span>服务器 <code id="health-host">${esc(S.status ? S.status.public_host : '—')}</code></span>
          <span id="health-users">${S.users.length} 个用户</span>
          <a class="link" href="#/connections" id="health-sessions">${activeSessions.length} 个在线会话</a>
          <button type="button" class="btn" id="open-history-btn">历史趋势</button>
          ${refreshControlsHtml()}
        </div>
      </section>
      ${renderResourcesSection()}
      ${renderMonitorSection()}
      <section class="section">
        <div class="section-head"><h2>在线会话</h2><a class="link" href="#/connections">查看全部</a></div>
        <div id="sessions-live">${sessionTable(activeSessions)}</div>
      </section>
      <div class="host-sections">
        ${renderHostSection()}
        ${renderInterfaceSection()}
      </div>
      <section class="section">
        <div class="section-head"><h2>最近事件</h2><a class="link" href="#/logs">查看全部</a></div>
        ${eventList(S.events, 5)}
      </section>`;
    }

    // 实时刷新（每 2 秒轮询）时概览页只做局部更新：健康胶囊与计数、仪表盘数值与
    // 图表、在线会话表、问题横幅各自就地重绘，不再整页重建 #view —— 概览页的
    // 滚动位置、焦点、canvas 与已展开内容都不再被刷新打断（Phase 6a）。
    function syncHealthRail() {
      if (!S.status) return;
      const services = S.status.services || {};
      const pillsBox = $('#health-pills');
      if (pillsBox) {
        const defs = overviewVerdict(S.status).keys;
        pillsBox.innerHTML = defs.map((k) => {
          const cls = stateClass(services[k]);
          return `<span class="protocol-pill ${cls}"><span class="dot ${cls}" aria-hidden="true"></span><strong>${esc(serviceDefs[k].name)}</strong> · ${stateLabel(services[k])}</span>`;
        }).join('');
      }
      const host = $('#health-host');
      if (host) host.textContent = S.status.public_host || '—';
      const users = $('#health-users');
      if (users) users.textContent = `${S.users.length} 个用户`;
      const sessions = $('#health-sessions');
      if (sessions) sessions.textContent = `${S.sessions.filter((s) => s.online).length} 个在线会话`;
    }

    function syncOverviewLive() {
      if (S.page !== 'overview' || S.loading) return;
      syncHealthRail();
      if (typeof syncDashboardUI === 'function') syncDashboardUI();
      if (typeof syncSessionsUI === 'function') syncSessionsUI();
      renderProblems();
    }

    function renderUsers() {
      const count = S.users.length;
      const online = onlineUsers();
      const stats = {
        all: S.users.length,
        online: S.users.filter((u) => u.enabled && online.has(u.username)).length,
        offline: S.users.filter((u) => u.enabled && !online.has(u.username)).length,
        disabled: S.users.filter((u) => !u.enabled && u.disabled_reason !== 'quota').length,
        quota: S.users.filter((u) => !u.enabled && u.disabled_reason === 'quota').length
      };
      const userChips = uiFilterChips([
        { value: 'all', label: '全部', count: stats.all },
        { value: 'online', label: '在线', count: stats.online },
        { value: 'offline', label: '离线', count: stats.offline },
        { value: 'disabled', label: '手动停用', count: stats.disabled },
        { value: 'quota', label: '配额耗尽', count: stats.quota }
      ], S.userFilter, 'data-user-filter-set', '按用户状态筛选');
      return `${userChips}
        <div class="toolbar">
          <div class="search"><input id="user-search" type="search" placeholder="搜索用户名、备注或隧道 IP" value="${esc(S.userQuery)}" aria-label="搜索用户"></div>
          <button class="primary" type="button" id="add-user-btn">添加用户</button>
          <select id="bulk-action" aria-label="批量操作用户" title="先勾选用户，再选择批量操作" disabled>
            <option value="" selected>批量操作</option>
            <option value="enable">启用</option>
            <option value="disable">停用</option>
            <option value="delete">删除</option>
          </select>
          <span class="count" id="users-count">${count} 个用户</span>
        </div>
        <div class="panel table-wrap"><table class="users-table">
          <thead><tr><th class="col-select"><input type="checkbox" id="users-select-all" aria-label="选择当前筛选下的全部用户"></th><th>用户名</th><th>状态</th><th>L2TP / IPsec IP</th><th>WireGuard IP</th><th>本期流量</th><th></th></tr></thead>
          <tbody id="users-body"></tbody>
        </table></div>
        <details class="section-fold">
          <summary>说明：字段与计费口径<span class="subtle">展开查看</span></summary>
          <div class="subtle" style="padding-bottom:14px">点击“修改”查看状态、开通服务、拨号限制与备注，并在弹窗的“计费与配额”里设置周期/配额/限速或充值。新账号必须至少开通一项服务；未勾选的服务不可连接。本期流量为账号计费周期累计（双向），重连不清零。</div>
        </details>`;
    }

    function userRows() {
      const online = onlineUsers();
      const q = S.userQuery.trim().toLowerCase();
      const rows = S.users.filter((u) => {
        if (q && !u.username.toLowerCase().includes(q) && !(u.note || '').toLowerCase().includes(q) && !(u.l2tp_address || '').toLowerCase().includes(q) && !(u.wg_address || '').toLowerCase().includes(q)) return false;
        if (S.userFilter === 'disabled' && (u.enabled || u.disabled_reason === 'quota')) return false;
        if (S.userFilter === 'quota' && !(!u.enabled && u.disabled_reason === 'quota')) return false;
        if (S.userFilter === 'online' && !(u.enabled && online.has(u.username))) return false;
        if (S.userFilter === 'offline' && !(u.enabled && !online.has(u.username))) return false;
        return true;
      });
      if (!rows.length) return `<tr><td colspan="7"><div class="empty"><strong>没有匹配的用户</strong>${S.users.length ? '调整搜索条件或筛选条件。' : '点击“添加用户”创建第一个账号。'}</div></td></tr>`;
      return rows.map((u) => {
        let state = '离线', cls = 'offline';
        const uu = S.usage[u.username] || {};
        const total = Number(uu.total_bytes || 0);
        const quota = Number((uu.quota_bytes != null ? uu.quota_bytes : u.quota_bytes) || 0);
        const usageText = quota > 0
          ? `${fmtBytes(total)} / ${fmtBytes(quota)} · ${Math.min(100, total * 100 / quota).toFixed(0)}%`
          : `${fmtBytes(total)} · 不限量`;
        if (!u.enabled) { state = '已停用'; cls = 'disabled'; }
        else if (online.has(u.username)) { state = '在线'; cls = 'online'; }
        const l2tpAllowed = userServices(u).includes('l2tp');
        const wgAllowed = userServices(u).includes('wireguard');
        const liveL2TPSession = (S.sessions || []).find((sess) => sess.online && sess.protocol === 'l2tp' && sess.username === u.username);
        const reason = !u.enabled && u.disabled_reason === 'quota' ? '流量配额已用尽' 
          : !u.enabled && u.disabled_reason === 'balance' ? '预付费余额不足' : '';
        return `<tr>
          <td class="col-select"><input type="checkbox" class="user-select" data-select-user="${esc(u.username)}" aria-label="选择用户 ${esc(u.username)}" ${S.selectedUsers.has(u.username) ? 'checked' : ''}></td>
          <td class="user-cell"><button type="button" class="link-btn" data-open-user="${esc(u.username)}">${esc(u.username)}</button>${u.note ? `<div class="subtle user-note-line" title="${esc(u.note)}">${esc(u.note)}</div>` : ''}<div class="user-meta-line"><span class="service-badges">${serviceBadgesHtml(u)}</span><span class="subtle">${u.max_sessions > 0 ? `最多 ${u.max_sessions} 路` : '拨号不限'}</span></div></td>
          <td data-label="状态"><span class="badge ${cls}"${reason ? ` title="${esc(reason)}"` : ''}>${state}</span>${reason ? `<div class="subtle">${esc(reason)}</div>` : ''}</td>
          <td data-label="L2TP IP">${l2tpAllowed ? (liveL2TPSession && liveL2TPSession.tunnel_ip ? `<code>${esc(liveL2TPSession.tunnel_ip)}</code>` : '<span class="muted">动态分配</span>') : '<span class="muted">未开通</span>'}</td>
          <td data-label="WireGuard IP">${wgAllowed ? `<code>${esc(u.wg_address || '—')}</code>` : '<span class="muted">未开通</span>'}</td>
          <td class="subtle" data-label="本期流量">${esc(usageText)}</td>
          <td data-label="操作"><div class="row-actions"><button type="button" class="primary" data-copy-auth="${esc(u.username)}" title="复制接入信息：爱快填写项 / 单项凭据（静态密钥、CA、客户端证书、私钥）">复制</button><button type="button" data-open-user="${esc(u.username)}">修改</button></div></td>
        </tr>`;
      }).join('');
    }

    function syncUserRows() {
      const body = $('#users-body');
      if (body) body.innerHTML = userRows();
      const count = $('#users-count');
      if (count) count.textContent = S.users.length + ' 个用户';
      syncUserSelectionUI();
    }

    function syncUserSelectionUI() {
      const existing = new Set((S.users || []).map((u) => u.username));
      Array.from(S.selectedUsers).forEach((name) => { if (!existing.has(name)) S.selectedUsers.delete(name); });
      const n = S.selectedUsers.size;
      const select = $('#bulk-action');
      if (select) {
        select.disabled = n === 0;
        if (n === 0) select.value = '';
      }
      const count = $('#users-count');
      if (count) count.textContent = n ? `已选 ${n} 个 · 共 ${S.users.length} 个用户` : `${S.users.length} 个用户`;
      const all = $('#users-select-all');
      if (all) {
        const boxes = Array.from(document.querySelectorAll('.user-select'));
        all.checked = boxes.length > 0 && boxes.every((b) => b.checked);
      }
    }

    function filteredSessions() {
      return S.sessions.filter((s) => s.online && (S.sessionFilter === 'all' || s.protocol === S.sessionFilter));
    }

    // 在线会话页的统计条与协议筛选计数：首屏渲染与 2 秒局部刷新共用。
    function connectionsSummaryParts() {
      const allSessions = (S.sessions || []).filter((sess) => sess.online);
      const counts = { all: allSessions.length, openvpn: 0, l2tp: 0, wireguard: 0 };
      allSessions.forEach((sess) => { if (counts[sess.protocol] !== undefined) counts[sess.protocol]++; });
      const totalRx = allSessions.reduce((sum, sess) => sum + Number(sess.rx_rate || 0), 0);
      const totalTx = allSessions.reduce((sum, sess) => sum + Number(sess.tx_rate || 0), 0);
      return { allSessions, counts, totalRx, totalTx };
    }

    function connectionsSummaryStrip() {
      const { allSessions, counts, totalRx, totalTx } = connectionsSummaryParts();
      return uiSummaryStrip([
        { label: '在线会话', value: `${allSessions.length} 个` },
        { label: 'OpenVPN', value: `${counts.openvpn} 个` },
        { label: 'L2TP / IPsec', value: `${counts.l2tp} 个` },
        { label: 'WireGuard', value: `${counts.wireguard} 个` },
        { label: '实时总吞吐', value: `↓ ${fmtRate(totalRx)} · ↑ ${fmtRate(totalTx)}` }
      ], 'connections-summary', '在线会话概览');
    }

    function connectionsSessionChips() {
      const { counts } = connectionsSummaryParts();
      const labels = [['all', '全部'], ['openvpn', 'OpenVPN'], ['l2tp', 'L2TP / IPsec'], ['wireguard', 'WireGuard']];
      return uiFilterChips(labels.map(([value, label]) => ({ value, label, count: counts[value] })), S.sessionFilter, 'data-session-filter', '按协议筛选在线会话');
    }

    // 在线会话页实时局部刷新（Phase 6b）：统计条、协议筛选计数、会话表与问题横幅
    // 各自就地重绘，不重建整页（折叠的说明与滚动不动）。
    function syncConnectionsLive() {
      if (S.page !== 'connections' || S.loading) return;
      document.querySelectorAll('.connections-summary').forEach((el) => {
        const tpl = document.createElement('template');
        tpl.innerHTML = connectionsSummaryStrip().trim();
        const fresh = tpl.content.firstElementChild;
        if (fresh) el.replaceWith(fresh);
      });
      document.querySelectorAll('[data-session-filter]').forEach((chip) => {
        const { counts } = connectionsSummaryParts();
        const n = counts[chip.dataset.sessionFilter];
        const span = chip.querySelector('span');
        if (span && n !== undefined) span.textContent = String(n);
      });
      if (typeof syncSessionsUI === 'function') syncSessionsUI();
      renderProblems();
    }

    function renderConnections() {
      const sessions = filteredSessions();
      const connSummary = connectionsSummaryStrip();
      const sessionChips = connectionsSessionChips();
      return `${connSummary}
        ${sessionChips}
        <div class="toolbar">
          <span class="count" id="session-count">${sessions.length} 个在线会话</span>
        </div>
        <div id="sessions-live">${sessionTable(sessions)}</div>
        <details class="section-fold">
          <summary>说明：会话来源与流量口径<span class="subtle">展开查看</span></summary>
          <div class="subtle" style="padding-bottom:14px">会话来自 OpenVPN 状态文件、WireGuard 对端握手和 PPP 接口。实时速率是每秒流量（B/s）；“本次连接累计”从本次连接建立起算（重连归零），“本期累计”是账号当前计费周期累计（含本次连接，重连不清零）。</div>
        </details>`;
    }

    function filteredEvents() {
      const query = S.eventQuery.trim().toLowerCase();
      return S.events.filter((e) => {
        if (S.eventFilter !== 'all' && e.level !== S.eventFilter) return false;
        const category = e.category || 'system';
        if (S.eventCategory !== 'all' && category !== S.eventCategory) return false;
        const haystack = `${e.message || ''} ${e.details || ''} ${EVENT_CATEGORY_LABELS[category] || category}`.toLowerCase();
        if (query && !haystack.includes(query)) return false;
        return true;
      });
    }

    function renderLogs() {
      const counts = { all: (S.events || []).length, info: 0, warn: 0, error: 0 };
      (S.events || []).forEach((e) => { if (counts[e.level] !== undefined) counts[e.level]++; });
      const levels = [['all', '全部'], ['info', '信息'], ['warn', '警告'], ['error', '错误']];
      const levelChips = uiFilterChips(levels.map(([value, label]) => ({ value, label, count: counts[value] })), S.eventFilter, 'data-event-level', '按事件级别筛选');
      const categoryOptions = Object.entries(EVENT_CATEGORY_LABELS)
        .map(([value, label]) => `<option value="${value}" ${S.eventCategory === value ? 'selected' : ''}>${label}</option>`).join('');
      const latestEvent = (S.events || [])[0];
      const logSummary = uiSummaryStrip([
        { label: '事件总数', value: `${counts.all} 条` },
        { label: '警告', value: `${counts.warn} 条` },
        { label: '错误', value: `${counts.error} 条` },
        { label: '最近事件', value: latestEvent ? fmtTime(latestEvent.time) : '—' }
      ], 'log-summary', '日志概览');
      return `${logSummary}${levelChips}
        <div class="toolbar">
          <select id="event-category" aria-label="筛选事件分类">${categoryOptions}</select>
          <div class="search"><input id="event-search" type="search" placeholder="搜索事件内容或详情" value="${esc(S.eventQuery)}" aria-label="搜索事件"></div>
          <span class="count" id="event-count"></span>
        </div>
        <div id="event-log"></div>
        <details class="section-fold">
          <summary>说明：事件存储与保留策略<span class="subtle">展开查看</span></summary>
          <div class="subtle" style="padding-bottom:14px">事件持久化在服务端 events.json，保留最近 1000 条；包含级别、分类、时间和服务端结构化详情（客户端、隧道 IP、接口、来源地址、流量计数等）。</div>
        </details>`;
    }

    function syncEventRows() {
      const target = $('#event-log');
      if (!target) return;
      const events = filteredEvents();
      target.innerHTML = eventList(events, 1000, '没有匹配的事件', '调整级别、分类或搜索条件。');
      const count = $('#event-count');
      if (count) count.textContent = `${events.length} / ${S.events.length} 条事件`;
    }

    function generateRandomPassword(length = 16) {
      const groups = ['ABCDEFGHJKLMNPQRSTUVWXYZ', 'abcdefghijkmnopqrstuvwxyz', '23456789'];
      const all = groups.join('');
      const out = [];
      const rnd = (n) => {
        const arr = new Uint32Array(1);
        crypto.getRandomValues(arr);
        return arr[0] % n;
      };
      for (const g of groups) out.push(g[rnd(g.length)]);
      while (out.length < length) out.push(all[rnd(all.length)]);
      for (let i = out.length - 1; i > 0; i--) {
        const j = rnd(i + 1);
        [out[i], out[j]] = [out[j], out[i]];
      }
      return out.join('');
    }

    function generateRandomUsername(length = 8) {
      const letters = 'abcdefghjkmnpqrstuvwxyz';
      const chars = letters + '23456789';
      const rnd = (n) => {
        const arr = new Uint32Array(1);
        crypto.getRandomValues(arr);
        return arr[0] % n;
      };
      const existing = new Set((S.users || []).map((u) => String(u.username || '').toLowerCase()));
      for (let attempt = 0; attempt < 100; attempt++) {
        let name = letters[rnd(letters.length)];
        while (name.length < length) name += chars[rnd(chars.length)];
        if (!existing.has(name)) return name;
      }
      return 'user' + String(Date.now()).slice(-6);
    }

    function generateRandomPSK(length = 32) {
      const chars = 'ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789';
      const rnd = (n) => {
        const arr = new Uint32Array(1);
        crypto.getRandomValues(arr);
        return arr[0] % n;
      };
      let out = '';
      while (out.length < length) out += chars[rnd(chars.length)];
      return out;
    }

    function generateRandomPort(service, currentPort) {
      const commonPorts = new Set([
        20, 21, 22, 23, 25, 53, 67, 68, 69, 80, 110, 123, 143, 389, 443, 465, 587, 636, 993, 995,
        1080, 1433, 1521, 1702, 1723, 1883, 2049, 2181, 2375, 2376, 3000, 3128, 3306,
        3389, 4443, 4500, 5000, 5432, 5672, 5900, 6379, 6443, 7000, 7890, 7897, 8000, 8008, 8080,
        8081, 8443, 8888, 9000, 9090, 9200, 9300, 9418, 10000, 10086, 10443, 11211, 12345, 20000,
        27017, 30000, 40000, 50000, 60000,
        ...Object.values(DEFAULT_SERVICE_PORTS)
      ]);
      const services = (S.status && S.status.services) || {};
      const used = new Set();
      for (const [key, svc] of Object.entries(services)) {
        if (key !== service && svc && Number(svc.port)) used.add(Number(svc.port));
      }
      if (Number(currentPort)) used.add(Number(currentPort));
      const rnd = (n) => {
        const arr = new Uint32Array(1);
        crypto.getRandomValues(arr);
        return arr[0] % n;
      };
      const isUncommon = (port) => {
        const s = String(port);
        if (commonPorts.has(port) || used.has(port)) return false;
        if (/(.)\1\1/.test(s)) return false;
        if (/(012|123|234|345|456|567|678|789|987|876|765|654|543|432|321|210)/.test(s)) return false;
        if (/(00|11|22|33|44|55|66|77|88|99)$/.test(s)) return false;
        if (port % 1000 === 0 || port % 100 === 0) return false;
        return true;
      };
      for (let i = 0; i < 500; i++) {
        const port = 10000 + rnd(50000); // 5 位端口：10000-59999
        if (isUncommon(port)) return port;
      }
      for (let port = 10001; port < 60000; port += 2) {
        if (isUncommon(port)) return port;
      }
      return 28471;
    }

    function renderSettings() {
      const status = S.status || {};
      const host = status.public_host || '';
      const ovpnPort = servicePort('openvpn', status);
      const l2tpPort = servicePort('l2tp', status);
      const wgPort = servicePort('wireguard', status);
      const panelPort = Number(status.panel_port || 8080);
      const dns = (status.dns || []).join(', ');
      const wgPublic = status.wg_server_public_key || '';
      const ca = status.openvpn_ca || '';
      const upd = S.update || {};
      const entryEnabled = !!status.entry_enabled;
      const entryPath = status.entry_path || '';
      const entryUrl = entryEnabled && entryPath ? `http://${host}:${panelPort}/${entryPath}` : '';
      const currentVersion = upd.current_version || (S.status && S.status.version) || '';
      const latestVersion = upd.latest_version || '';
      const updateAvailable = !!upd.update_available;
      const updateBusy = !!upd.checking || !!upd.applying;
      const updateStatusText = upd.checking ? '正在检查…' : upd.applying ? '正在更新…'
        : updateAvailable ? `发现新版本 v${latestVersion}` : (latestVersion ? '已是最新版本' : '尚未检查');
      const updateNotes = upd.release_notes || '';
      return `<section class="section">
          <div class="section-head"><h2>服务器设置</h2><span class="subtle">修改后保存会重写配置</span></div>
          <form id="settings-form" class="panel settings-form">
            <div class="settings-grid">
              <div class="field">
                <label for="settings-host">公网访问地址</label>
                <input id="settings-host" type="text" value="${esc(host)}" placeholder="172.16.0.2" autocomplete="off" required>
                <span class="subtle">IP 或域名，不含端口；用于客户端配置和 L2TP 本地标识。</span>
              </div>
              <div class="field">
                <label for="settings-dns">DNS 服务器</label>
                <input id="settings-dns" type="text" value="${esc(dns)}" placeholder="223.5.5.5, 119.29.29.29" autocomplete="off" required>
                <span class="subtle">IPv4，逗号或空格分隔，最多 4 个。</span>
              </div>
              <div class="field">
                <label for="settings-panel-port">面板监听端口</label>
                <div class="password-input-line"><input id="settings-panel-port" type="number" min="1024" max="65535" step="1" value="${panelPort}" inputmode="numeric"><button type="button" id="settings-panel-port-random" title="随机生成非常用端口">随机</button></div>
                <span class="field-hint">范围 1024–65535。保存后自动放行防火墙并重启面板；当前页面会跳转到新端口。请勿与 VPN 服务端口或 500/4500 冲突。</span>
              </div>
            </div>
            <p class="subtle">保存后，DNS 变化会重启运行中的 OpenVPN，公网地址变化会重启运行中的 L2TP/IPsec，面板端口变化会重启面板服务；现有客户端需要重连。公网地址变化不会自动重新签发 OpenVPN 服务端证书。各协议监听端口请在“服务”页面分别修改。</p>
            <p class="form-error" id="settings-error" role="alert"></p>
            <div class="settings-actions">
              <button class="primary" type="submit" id="settings-save">保存设置</button>
              <span class="subtle">当前管理地址：<code>${esc(host)}:${panelPort}</code></span>
            </div>
          </form>
        </section>
        <section class="section" id="entry-section">
          <div class="section-head"><h2>安全入口</h2><span class="subtle">开启后只有地址带安全入口才能打开面板，未带入口返回 404</span></div>
          <form class="panel settings-form" id="entry-form" autocomplete="off">
            <label class="service-check"><input type="checkbox" id="entry-enabled" ${entryEnabled ? 'checked' : ''}><span>启用安全入口</span></label>
            <div class="field-row">
              <div class="field"><label for="entry-path">安全入口</label><input id="entry-path" type="text" spellcheck="false" autocomplete="off" value="${esc(entryPath)}" placeholder="至少 6 位"><span class="field-hint">6-32 位小写字母或数字</span></div>
              <div class="field"><label>&nbsp;</label><button type="button" id="entry-gen">随机生成</button></div>
            </div>
            <div class="subtle">安全访问地址：<code id="entry-url">${esc(entryUrl || '（未启用）')}</code> ${entryUrl ? `<button type="button" class="btn-sm" data-copy="${esc(entryUrl)}">复制</button>` : ''}</div>
            <div class="subtle">修改或重新生成后旧入口与旧访问 cookie 立即失效；当前浏览器会自动拿到新入口 cookie，其它设备需用新地址访问。</div>
            <p class="form-error" id="entry-error" role="alert"></p>
            <div class="settings-actions"><button type="submit" class="primary" id="entry-save">保存安全入口</button></div>
          </form>
        </section>
        <section class="section" id="update-section">
          <div class="section-head"><h2>版本更新</h2><span class="subtle">每天 00:00 自动检查 GitHub Releases</span></div>
          <div class="panel update-panel">
            <div class="info-list">
              <div class="info-row"><span class="info-label">当前版本</span><code>v${esc(currentVersion || '—')}</code><span class="subtle">${esc(updateStatusText)}</span></div>
              <div class="info-row"><span class="info-label">最新版本</span><code>${latestVersion ? 'v' + esc(latestVersion) : '—'}</code><span class="subtle">${upd.published_at ? '发布日期 ' + esc(String(upd.published_at).slice(0, 10)) : ''}</span></div>
              <div class="info-row"><span class="info-label">上次检查</span><span class="subtle">${upd.checked_at ? esc(fmtTime(upd.checked_at)) : '尚未检查'}</span><span class="subtle">下次自动检查：${upd.next_check_at ? esc(fmtTime(upd.next_check_at)) : '—'}</span></div>
              ${upd.error ? `<div class="info-row"><span class="info-label">检查结果</span><span class="form-error">${esc(upd.error)}</span></div>` : ''}
            </div>
            <div class="update-actions">
              <button type="button" id="update-check" ${updateBusy ? 'disabled' : ''}>${upd.checking ? '检查中…' : '立即检查'}</button>
              ${updateAvailable ? `<button type="button" class="primary" id="update-apply" ${updateBusy ? 'disabled' : ''}>${upd.applying ? '更新中…' : '立即更新到 v' + esc(latestVersion)}</button>` : ''}
            </div>
            ${latestVersion ? `<details class="update-notes" ${updateAvailable ? 'open' : ''}>
              <summary>版本说明 v${esc(latestVersion)}</summary>
              <div class="release-notes">${releaseNotesHTML(updateNotes)}</div>
              ${upd.release_url ? `<p class="subtle"><a href="${esc(upd.release_url)}" target="_blank" rel="noopener noreferrer">在 GitHub Releases 查看</a></p>` : ''}
            </details>` : ''}
            <p class="subtle update-hint">更新会从 GitHub 下载最新 Release 二进制并自动重启面板；VPN 服务与在线连接不会中断。</p>
            <p class="form-error" id="update-error" role="alert"></p>
          </div>
        </section>
        <section class="section">
          <div class="section-head"><h2>问题提示</h2><span class="subtle">页面顶部黄色提醒的显示设置</span></div>
          <div class="panel info-list">
            <div class="info-row"><span class="info-label">已忽略的问题提示</span><span class="subtle">点击“不再提示”后当前同类问题将不再显示</span><button type="button" id="reset-dismissed-problems">恢复显示</button></div>
          </div>
        </section>
        <section class="section">
          <div class="section-head"><h2>访问信息与凭据</h2><span class="subtle">凭据只显示在当前页面</span></div>
          <div class="panel info-list">
            <div class="info-row"><span class="info-label">旧账号兼容 PSK</span><span class="subtle">仅用于尚未设置个人 PSK 的旧账号；新用户请在用户详情复制个人 L2TP PSK。点“显示”或“复制”时才向服务端索取，并记入审计日志</span><div class="password-line"><code id="settings-compat-psk">••••••••</code><button type="button" id="toggle-settings-psk">显示</button><button type="button" id="copy-settings-psk">复制</button></div></div>
            <div class="info-row"><span class="info-label">WireGuard 服务端公钥</span><code>${esc(wgPublic || '—')}</code><button type="button" data-copy="${esc(wgPublic)}">复制</button></div>
            <div class="info-row"><span class="info-label">OpenVPN CA</span><span class="subtle">公用 CA（所有客户端共用，用来验证服务器证书）；客户端配置内已包含</span><span class="actions-inline"><button type="button" data-copy="${esc(ca)}">一键复制 CA</button><a class="btn" href="/api/ca">下载 CA</a></span></div>
            <div class="info-row"><span class="info-label">管理员密码</span><span class="subtle">修改后其他已登录会话会失效</span><button type="button" id="settings-password-btn">修改密码</button></div>
            <div class="info-row"><span class="info-label">数据自动备份</span><span class="subtle">每次保存前保留上一版 <code>state.json.bak</code>，并按天下发快照到 <code>/var/lib/router-vpn/backup/state-YYYYMMDD.json</code>（保留 7 天）</span></div>
          </div>
        </section>
        <section class="section">
          <div class="section-head"><h2>路由器接入指南</h2><span class="subtle">按客户端类型查看步骤</span></div>
          <div class="guide-list">
            <details class="guide-item">
              <summary>爱快 OpenVPN</summary>
              <div class="guide-body"><ol>
                <li>在用户详情点“一键复制认证信息”可直接拿到完整 OpenVPN 接入信息（含该用户专属客户端证书）；若要手动配置爱快，需填服务器/端口、用户名密码、CA（公用）、客户端证书、客户端私钥和 TLS Auth，不要配置 tls-crypt。也可直接下载该用户的 .ovpn（以上内容已内嵌）。</li>
                <li>服务端使用 UDP ${ovpnPort}。爱快客户端必须在“线路”选择可用的 WAN，并在“添加路由”中至少加入 <code>10.8.0.0/24</code>，否则可能拨号成功但拿不到数据；如当前网络屏蔽了默认端口，可在“服务”页修改 OpenVPN 端口并重新保存客户端配置。</li>
                <li>把配置导入设备后测试访问 <code>10.8.0.1</code>；如需访问其他网段，再追加对应的目标路由。</li>
              </ol></div>
            </details>
            <details class="guide-item">
              <summary>爱快 L2TP/IPsec</summary>
              <div class="guide-body"><ol>
                <li>服务器填 <code>${esc(host)}</code>，端口 <code>${l2tpPort}</code>；预共享密钥使用用户详情里该用户的 L2TP PSK（每个用户独立），账号密码使用用户详情中的凭据。</li>
                <li>IKE 提议包含 MODP3072。服务端使用 IKEv1、PSK + CHAP/MSCHAPv2。</li>
                <li>当前爱快客户端可能因 keepalive 周期性重拨；这是已知兼容性问题，服务端已提高 xl2tpd 重试上限。</li>
              </ol></div>
            </details>
            <details class="guide-item">
              <summary>RouterOS</summary>
              <div class="guide-body"><ol>
                <li>OpenVPN：账号密码 + 客户端证书认证，导入 CA、该用户客户端证书与私钥（或直接用下载的 .ovpn），不要配置 tls-crypt；按需添加路由 <code>10.8.0.0/24</code>。</li>
                <li>L2TP/IPsec：服务器填 <code>${esc(host)}</code>，端口 <code>${l2tpPort}</code>，在用户详情复制该用户的 L2TP PSK 和账号密码；IPsec IKE 仍使用 UDP 500/4500。</li>
                <li>WireGuard：导入用户详情下载的配置，确认 Endpoint 端口为 <code>${wgPort}</code>、AllowedIPs 符合你的分流策略。</li>
              </ol></div>
            </details>
            <details class="guide-item">
              <summary>WireGuard 客户端与通用说明</summary>
              <div class="guide-body"><ol>
                <li>在用户详情下载 WireGuard 配置并导入客户端；如果只访问特定网段，请调整 AllowedIPs。</li>
                <li>爱快免费版不提供 WireGuard 客户端；请使用支持 WireGuard 的 OpenWrt、RouterOS、电脑或手机客户端。</li>
                <li>对外使用前，请在防火墙放行 UDP ${ovpnPort}、${l2tpPort}、500、4500、${wgPort}，并为面板启用 HTTPS。</li>
              </ol></div>
            </details>
          </div>
        </section>`;
    }

    async function waitForPanelPort(port) {
      const url = `${location.protocol}//${location.hostname}:${port}/`;
      for (let i = 0; i < 30; i++) {
        await new Promise((resolve) => setTimeout(resolve, 700));
        try {
          await fetch(url, { mode: 'no-cors', cache: 'no-store' });
          location.href = url;
          return;
        } catch (_) {}
      }
      location.href = url;
    }

    async function saveSettings(ev) {
      ev.preventDefault();
      const err = $('#settings-error');
      const host = $('#settings-host').value.trim();
      const dns = $('#settings-dns').value.split(/[,\s]+/).map((s) => s.trim()).filter(Boolean);
      const panelPortInput = $('#settings-panel-port');
      const panelPort = Number(panelPortInput ? panelPortInput.value.trim() : ((S.status && S.status.panel_port) || 8080));
      err.textContent = '';
      if (!Number.isInteger(panelPort) || panelPort < 1024 || panelPort > 65535) {
        err.textContent = '面板端口需为 1024-65535 之间的整数';
        return;
      }
      const panelChanged = panelPort !== Number((S.status && S.status.panel_port) || 8080);
      const button = $('#settings-save');
      button.disabled = true;
      try {
        const body = { public_host: host, dns, panel_port: panelPort };
        // 先预览（dry_run）：影响面由后端计划给出，界面不再猜「改了 DNS 大概要重启」。
        const preview = await api('/api/settings', { method: 'PUT', body: JSON.stringify({ ...body, dry_run: true }) });
        const impact = planSummary(preview && preview.plan);
        if (impact.needsConfirm) {
          const ok = await confirmDialog(
            panelChanged ? '修改面板监听端口？' : '保存全局设置？',
            impact.text + (panelChanged ? '；请确保该端口未被防火墙或其它服务占用。' : ''),
            panelChanged ? '保存并重启面板' : '保存设置'
          );
          if (!ok) return;
        }
        await api('/api/settings', { method: 'PUT', body: JSON.stringify(body) });
        const settingsFormEl = $('#settings-form');
        if (settingsFormEl) delete settingsFormEl.dataset.dirty;
        if (panelChanged) {
          showToast(`面板端口已改为 ${panelPort}，正在重启并跳转…`, 'success');
          waitForPanelPort(panelPort);
          return;
        }
        showToast('设置已保存', 'success');
        await loadData();
      } catch (e) {
        err.textContent = e.message;
      } finally {
        const current = $('#settings-save');
        if (current) current.disabled = false;
      }
    }

    async function checkForUpdate() {
      const err = $('#update-error');
      const btn = $('#update-check');
      if (err) err.textContent = '';
      if (btn) { btn.disabled = true; btn.textContent = '检查中…'; }
      try {
        const res = await api('/api/update/check', { method: 'POST' });
        S.update = res;
        render();
        showToast(res && res.update_available ? `发现新版本 v${res.latest_version}` : '已检查更新', 'success');
      } catch (e) {
        if (err) err.textContent = e.message;
        showToast(e.message, 'error');
        const b = $('#update-check'); if (b) b.disabled = false;
      }
    }

    async function applyUpdate() {
      const err = $('#update-error');
      const upd = S.update || {};
      const target = upd.latest_version || '';
      if (!target) return;
      const ok = await confirmDialog(`更新到 v${target}？`, '将从 GitHub Releases 下载最新二进制并替换面板程序，随后自动重启面板；已运行的 VPN 服务不会中断。', '立即更新');
      if (!ok) return;
      if (err) err.textContent = '';
      const btn = $('#update-apply');
      if (btn) { btn.disabled = true; btn.textContent = '更新中…'; }
      let res;
      try {
        res = await api('/api/update/apply', { method: 'POST' });
      } catch (e) {
        if (err) err.textContent = e.message;
        showToast(e.message, 'error');
        const b = $('#update-apply'); if (b) b.disabled = false;
        return;
      }
      if (res && res.restarting === false) {
        showToast(res.message || '当前已是最新版本', 'success');
        await loadData();
        return;
      }
      showToast(`正在更新到 v${target}，面板重启后自动刷新…`, 'success');
      await new Promise((resolve) => setTimeout(resolve, 1500));
      for (let i = 0; i < 80; i++) {
        try {
          const r = await fetch('/api/version?_=' + Date.now(), { cache: 'no-store' });
          if (r.ok) {
            const data = unwrapData(await r.json()) || {};
            if (String(data.version || '').replace(/^v/i, '') === String(target).replace(/^v/i, '')) {
              location.reload();
              return;
            }
          }
        } catch (_) {}
        await new Promise((resolve) => setTimeout(resolve, 1000));
      }
      if (err) err.textContent = '面板重启超时，请刷新页面确认版本。';
      showToast('面板重启超时，请刷新页面确认版本', 'error');
    }

    function bindSettingsPage() {
      const form = $('#settings-form');
      if (form) form.addEventListener('submit', saveSettings);
      const updateCheckBtn = $('#update-check');
      if (updateCheckBtn) updateCheckBtn.addEventListener('click', checkForUpdate);
      const updateApplyBtn = $('#update-apply');
      if (updateApplyBtn) updateApplyBtn.addEventListener('click', applyUpdate);
      const portRandom = $('#settings-panel-port-random');
      if (portRandom) portRandom.addEventListener('click', () => {
        const input = $('#settings-panel-port');
        if (input) input.value = generateRandomPort('panel', input.value);
      });
      // 全局兼容 PSK 不再随 /api/status、/api/settings 下发（那两个端点每 2 秒
      // 轮询一次）：点「显示」「复制」时才读 GET /api/settings/l2tp-psk，服务端
      // 每次读取都写审计事件。
      const compatPSK = $('#settings-compat-psk');
      const togglePSKBtn = $('#toggle-settings-psk');
      const copyPSKBtn = $('#copy-settings-psk');
      const fetchCompatPSK = async () => {
        const data = await api('/api/settings/l2tp-psk');
        return String((data && data.l2tp_psk) || '');
      };
      if (compatPSK && togglePSKBtn) togglePSKBtn.addEventListener('click', async () => {
        if (compatPSK.textContent !== '••••••••') {
          compatPSK.textContent = '••••••••';
          togglePSKBtn.textContent = '显示';
          return;
        }
        togglePSKBtn.disabled = true;
        try {
          compatPSK.textContent = (await fetchCompatPSK()) || '—';
          togglePSKBtn.textContent = '隐藏';
        } catch (err) {
          showToast(err.message, 'error');
        } finally {
          togglePSKBtn.disabled = false;
        }
      });
      if (copyPSKBtn) copyPSKBtn.addEventListener('click', async () => {
        copyPSKBtn.disabled = true;
        try {
          const value = await fetchCompatPSK();
          if (!value) { showToast('当前没有全局兼容 PSK', 'error'); return; }
          const ok = await copyText(value);
          showToast(ok ? '兼容 PSK 已复制' : '复制失败，请手动选择文本', ok ? 'success' : 'error');
        } catch (err) {
          showToast(err.message, 'error');
        } finally {
          copyPSKBtn.disabled = false;
        }
      });
      const passwordBtn = $('#settings-password-btn');
      if (passwordBtn) passwordBtn.addEventListener('click', openPasswordDialog);
      const entryForm = $('#entry-form');
      if (entryForm) {
        const en = $('#entry-enabled');
        const ep = $('#entry-path');
        const urlEl = $('#entry-url');
        const host = (S.status && S.status.public_host) || location.hostname;
        const port = (S.status && S.status.panel_port) || Number(location.port) || 80;
        const syncEntryUrl = () => {
          if (!urlEl) return;
          const path = (ep && ep.value.trim().toLowerCase()) || '';
          urlEl.textContent = (en && en.checked && path) ? `http://${host}:${port}/${path}` : '（未启用）';
        };
        if (en) en.addEventListener('change', syncEntryUrl);
        if (ep) ep.addEventListener('input', syncEntryUrl);
        const gen = $('#entry-gen');
        if (gen) gen.addEventListener('click', () => { if (ep) ep.value = setupRandomEntry(); syncEntryUrl(); });
        entryForm.addEventListener('submit', async (ev) => {
          ev.preventDefault();
          const err = $('#entry-error');
          if (err) err.textContent = '';
          const enabled = !!(en && en.checked);
          const path = (ep && ep.value.trim().toLowerCase()) || '';
          if (enabled && !validEntryPathInput(path)) { if (err) err.textContent = '安全入口需为 6-32 位小写字母或数字（可点“随机生成”）'; return; }
          if (enabled && !(S.status && S.status.entry_enabled)) {
            const ok = await confirmDialog('启用安全入口？', '启用后必须用带安全入口的地址访问面板（当前浏览器会自动记住新地址）；旧的无入口地址会返回 404。', '启用安全入口');
            if (!ok) return;
          }
          try {
            const res = await api('/api/security/entry', { method: 'PUT', body: JSON.stringify({ enabled, path }) });
            delete entryForm.dataset.dirty;
            showToast(res && res.enabled ? '安全入口已保存' : '安全入口已关闭', 'success');
            await loadData();
            if (S.status) { S.status.entry_enabled = res.enabled; S.status.entry_path = res.path; }
            render();
          } catch (e) { if (err) err.textContent = e.message; }
        });
      }
      const resetProblemsBtn = $('#reset-dismissed-problems');
      if (resetProblemsBtn) resetProblemsBtn.addEventListener('click', () => {
        resetDismissedProblems();
        showToast('已恢复显示问题提示', 'success');
      });
    }



export {
  renderOverview,
  syncHealthRail,
  syncOverviewLive,
  renderUsers,
  userRows,
  syncUserRows,
  syncUserSelectionUI,
  filteredSessions,
  connectionsSummaryParts,
  connectionsSummaryStrip,
  connectionsSessionChips,
  syncConnectionsLive,
  renderConnections,
  filteredEvents,
  renderLogs,
  syncEventRows,
  generateRandomPassword,
  generateRandomUsername,
  generateRandomPSK,
  generateRandomPort,
  renderSettings,
  waitForPanelPort,
  saveSettings,
  checkForUpdate,
  applyUpdate,
  bindSettingsPage,
};
