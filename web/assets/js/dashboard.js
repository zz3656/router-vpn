import { servicePort, esc, fmtBytes, fmtTime, serviceDescText } from './pure.js';
import { S, THEME_MODES, THEME_LABELS, serviceDefs, protocolName, $, stateLabel, stateClass, showToast, api, historyCharts } from './core.js';

    function historyFormat(unit, value) {
      const v = Number(value);
      if (value == null || !Number.isFinite(v)) return '—';
      if (unit === 'percent') return `${v.toFixed(0)}%`;
      if (unit === 'rate') return fmtRate(v);
      if (unit === 'bytes') return fmtBytes(v);
      if (unit === 'decimal') return v.toFixed(2);
      return Math.round(v).toLocaleString('zh-CN');
    }

    function historyAxisLabel(ts) {
      if (S.history.range === '6h' || S.history.range === '24h' || S.history.range === '7d') {
        const d = new Date(ts * 1000);
        return `${String(d.getMonth() + 1).padStart(2, '0')}/${String(d.getDate()).padStart(2, '0')} ${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`;
      }
      return fmtClock(ts);
    }

    function renderHistoryGrid() {
      const grid = $('#history-grid');
      if (!grid) return;
      document.querySelectorAll('[data-history-range]').forEach((btn) => {
        btn.setAttribute('aria-pressed', btn.dataset.historyRange === S.history.range ? 'true' : 'false');
      });
      const err = $('#history-error');
      if (err) err.textContent = S.history.error || '';
      const points = S.history.points || [];
      if (!points.length) {
        grid.innerHTML = S.history.loading
          ? '<div class="empty history-empty"><strong>正在读取历史数据…</strong>最长保留 7 天；最近 1 小时为 2 秒采样，更长范围为 1 分钟均值，均持久化到磁盘。</div>'
          : '<div class="empty history-empty"><strong>暂无历史数据</strong>面板刚启动时还没有积累到所选区间的采样点；可以稍后再打开，或切换到更短的时间范围。</div>';
        return;
      }
      grid.innerHTML = historyCharts.map((chart) => `<article class="history-chart">
        <div class="history-chart-head">
          <span class="history-chart-title">${esc(chart.title)}</span>
          <span class="history-legend">${chart.lines.map((l) => `<span><i class="history-swatch" style="background:${l.color}"></i>${esc(l.label)}</span>`).join('')}</span>
        </div>
        <canvas id="history-chart-${chart.key}" role="img" aria-label="${esc(chart.title)} 历史趋势"></canvas>
        <div class="history-chart-foot"><span id="history-from-${chart.key}">—</span><span>峰值 <b id="history-peak-${chart.key}">—</b></span><span id="history-to-${chart.key}">—</span></div>
      </article>`).join('');
      drawHistoryCharts();
    }

    function drawHistoryCharts() {
      const dialog = $('#history-dialog');
      if (!dialog || !dialog.open) return;
      const points = S.history.points || [];
      historyCharts.forEach((chart) => {
        const canvas = $(`#history-chart-${chart.key}`);
        if (!canvas) return;
        const times = points.map((p) => p.t);
        const series = chart.lines.map((l) => ({
          values: points.map((p) => Number(p[l.metric]) || 0),
          color: cssColor(l.color, '#2563eb'),
          fill: false,
          label: l.label
        }));
        const opts = {
          floor: chart.unit === 'percent' ? 100 : 1,
          emptyText: '正在读取历史数据…',
          ariaLabel: `${chart.title} 历史趋势`,
          tickLabel: historyAxisLabel
        };
        if (chart.max) opts.max = chart.max;
        if (chart.unit === 'percent') opts.formatY = (v) => `${Math.round(v)}%`;
        else if (chart.unit === 'rate') opts.formatY = fmtRate;
        else if (chart.unit === 'bytes') opts.formatY = fmtBytes;
        else if (chart.unit === 'decimal') opts.formatY = (v) => v.toFixed(2);
        else opts.formatY = (v) => String(Math.round(v));
        drawLineChart(canvas, times, series, opts);
        const from = $(`#history-from-${chart.key}`), to = $(`#history-to-${chart.key}`), peak = $(`#history-peak-${chart.key}`);
        if (from) from.textContent = times.length ? historyAxisLabel(times[0]) : '—';
        if (to) to.textContent = times.length ? historyAxisLabel(times[times.length - 1]) : '—';
        if (peak) {
          let peakValue = null;
          chart.lines.forEach((l) => points.forEach((p) => {
            const v = Number(p[l.metric]) || 0;
            if (peakValue == null || v > peakValue) peakValue = v;
          }));
          peak.textContent = historyFormat(chart.unit, peakValue);
        }
      });
    }

    async function loadHistoryRange() {
      const range = S.history.range;
      S.history.loading = true;
      S.history.error = '';
      try {
        const data = await api('/api/system/history?range=' + encodeURIComponent(range));
        if (S.history.range !== range) return;
        S.history.points = data.points || [];
        S.history.resolution = Number(data.resolution_seconds) || 0;
      } catch (err) {
        if (S.history.range !== range) return;
        S.history.points = [];
        S.history.error = err.message;
      } finally {
        if (S.history.range === range) {
          S.history.loading = false;
          renderHistoryGrid();
        }
      }
    }

    function openHistoryDialog() {
      const dialog = $('#history-dialog');
      if (!dialog) return;
      S.history.points = [];
      S.history.error = '';
      S.history.loading = true;
      if (!dialog.open) dialog.showModal();
      renderHistoryGrid();
      const selected = dialog.querySelector('[data-history-range][aria-pressed="true"]');
      if (selected) selected.focus();
      loadHistoryRange();
    }

    function renderSkeleton() {
      return '<div class="panel"><div class="skeleton-row"><div class="skeleton w-40"></div></div><div class="skeleton-row"><div class="skeleton w-60"></div></div><div class="skeleton-row"><div class="skeleton"></div></div><div class="skeleton-row"><div class="skeleton w-40"></div></div></div>';
    }

    function serviceRow(svc, compact = false) {
      const def = serviceDefs[svc.key] || { name: svc.key, desc: '', note: '' };
      const cls = stateClass(svc);
      const active = cls === 'running';
      const host = S.status ? S.status.public_host : '—';
      const portOf = (key) => svc.port || servicePort(key, S.status);
      const ovpnPort = portOf('openvpn');
      const l2tpPort = portOf('l2tp');
      const wgPort = portOf('wireguard');
      const ovpnProto = String(((S.status && S.status.openvpn_advanced) || {}).proto || 'udp').toUpperCase();
      const desc = serviceDescText(svc.key, S.status);
      const endpoint = svc.key === 'openvpn'
        ? `${esc(host)}:${ovpnPort}/${ovpnProto.toLowerCase()}`
        : svc.key === 'l2tp'
          ? `${esc(host)}:${l2tpPort}/udp`
          : `${esc(host)}:${wgPort}/udp`;
      const actionButton = (action, label, primary = false) =>
        `<button type="button" ${action === 'stop' ? 'class="danger" ' : primary ? 'class="primary" ' : ''}data-service-name="${esc(svc.key)}" data-service-action="${action}">${label}</button>`;
      const compactActions = compact
        ? `<div class="service-actions"><a class="link" href="#/services">管理</a></div>`
        : `<div class="service-actions">${active ? actionButton('stop', '停止') + actionButton('restart', '重启') : cls === 'failed' ? actionButton('restart', '重启', true) + actionButton('stop', '停止') : actionButton('start', '启动', true)}</div>`;
      return `<div class="service-row ${compact ? 'overview' : ''}">
        <div><div class="service-name">${esc(def.name)}</div><div class="service-desc">${esc(desc)}</div></div>
        <div class="service-endpoint"><code>${endpoint}</code>${compact ? '' : `<div class="service-unit">${esc(svc.unit || '')}</div>`}</div>
        <div class="service-status-cell"><span class="status ${cls}"><span class="dot ${cls}"></span>${stateLabel(svc)}</span>${compact ? '' : `<div class="subtle" style="margin-top:6px">${svc.enabled ? '开机自启已启用' : '开机自启未启用'}</div>`}</div>
        ${compactActions}
      </div>`;
    }

    const VPN_SERVICES = ['openvpn', 'l2tp', 'wireguard'];
    const VPN_SERVICE_LABELS = { openvpn: 'OpenVPN', l2tp: 'L2TP/IPsec', wireguard: 'WireGuard' };

    function userServices(u) {
      const explicit = Array.isArray(u && u.allowed_services) ? u.allowed_services.filter((x) => VPN_SERVICE_LABELS[x]) : [];
      return explicit.length ? explicit : VPN_SERVICES.slice();
    }

    function serviceChecksHtml(selected, inputClass) {
      const set = new Set(selected || []);
      return VPN_SERVICES.map((svc) => `<label class="service-check"><input type="checkbox" class="${inputClass}" value="${svc}" ${set.has(svc) ? 'checked' : ''}><span>${VPN_SERVICE_LABELS[svc]}</span></label>`).join('');
    }

    function serviceBadgesHtml(u) {
      return userServices(u).map((svc) => `<span class="service-badge proto-${svc}">${VPN_SERVICE_LABELS[svc]}</span>`).join('');
    }

    function sessionTable(sessions) {
      if (!sessions.length) return '<div class="empty"><strong>当前没有在线会话</strong>路由器或客户端连接后会显示在这里。</div>';
      return `<div class="panel table-wrap"><table class="session-table">
        <thead><tr><th>用户 / 协议</th><th>隧道 IP</th><th>来源</th><th>连接时间 / 在线时长</th><th>实时速率</th><th>累计流量</th><th>操作</th></tr></thead>
        <tbody>${sessions.map((s) => {
          let action = '<span class="muted">—</span>';
          if (s.protocol === 'l2tp' && s.interface) {
            action = `<button type="button" class="link-btn danger" data-close-protocol="l2tp" data-close-session="${esc(s.interface)}" data-close-user="${esc(s.username || '')}">断开</button>`;
          } else if (s.protocol === 'openvpn') {
            action = `<button type="button" class="link-btn danger" data-close-protocol="openvpn" data-close-client-id="${esc(s.client_id || '')}" data-close-user="${esc(s.username || '')}">断开</button>`;
          } else if (s.protocol === 'wireguard' && s.wg_public_key) {
            action = `<button type="button" class="link-btn danger" data-close-protocol="wireguard" data-close-wg-key="${esc(s.wg_public_key)}" data-close-user="${esc(s.username || '')}">断开</button>`;
          }
          const source = `${esc(s.remote_ip || s.remote || '—')}${s.remote_port ? ':' + esc(s.remote_port) : ''}`;
          return `<tr>
          <td data-label="用户 / 协议"><div class="user-cell">${s.username ? `<strong>${esc(s.username)}</strong>` : '<span class="muted">—</span>'}<div class="service-badges"><span class="badge proto-${esc(s.protocol)}">${esc(protocolName[s.protocol] || s.protocol)}</span></div>${s.interface ? `<span class="subtle">${esc(s.interface)}</span>` : ''}</div></td>
          <td data-label="隧道 IP"><code>${esc(s.tunnel_ip || '—')}</code></td>
          <td data-label="来源"><code>${source}</code></td>
          <td data-label="连接时间 / 在线时长" class="muted"><div title="连接时间 ${esc(fmtTime(s.since))}">在线 ${esc(fmtDuration(Number(s.online_seconds) || 0))}</div><div class="subtle">${esc(fmtTime(s.since))}</div></td>
          <td data-label="实时速率"><div class="rate-pair"><span class="rx">↓ ${fmtRate(s.rx_rate)}</span><span class="tx">↑ ${fmtRate(s.tx_rate)}</span></div>${Number(s.probe_samples) > 0 ? `<div class="subtle">探测丢包 ${Math.round(Number(s.probe_loss_pct) || 0)}% · RTT ${Number(s.probe_rtt_ms) > 0 ? Math.round(Number(s.probe_rtt_ms)) + 'ms' : '—'}</div>` : ''}</td>
          <td data-label="累计流量"><div>本次 ↓ ${fmtBytes(s.bytes_rx)} · ↑ ${fmtBytes(s.bytes_tx)}</div><div class="subtle">本期 ↓ ${fmtBytes(s.period_rx_bytes || 0)} · ↑ ${fmtBytes(s.period_tx_bytes || 0)}${s.quota_bytes ? ` / ${fmtBytes(s.quota_bytes)}` : ''}</div></td>
          <td data-label="操作">${action}</td>
        </tr>`;
        }).join('')}</tbody></table></div>`;
    }

    const EVENT_CATEGORY_LABELS = { all: '全部分类', system: '系统', auth: '认证', client: '客户端', user: '用户', service: '服务', billing: '计费', settings: '设置', audit: '审计' };

    function eventList(events, limit = 8, emptyTitle = '暂无事件', emptyBody = '客户端上下线、登录、配置变更和服务操作会记录在这里。') {
      if (!events.length) return `<div class="empty"><strong>${esc(emptyTitle)}</strong>${esc(emptyBody)}</div>`;
      return `<ul class="events event-list-panel">${events.slice(0, limit).map((e) => {
        const category = e.category || 'system';
        const label = EVENT_CATEGORY_LABELS[category] || category;
        const details = e.details ? `<div class="event-details">${esc(e.details)}</div>` : '';
        return `<li class="event">
        <span class="event-time">${esc(fmtTime(e.time))}</span>
        <span class="dot ${esc(e.level)}"></span>
        <span class="event-message"><span class="event-category">${esc(label)}</span>${esc(e.message)}${details}</span>
      </li>`; }).join('')}</ul>`;
    }

    function fmtRate(bytesPerSecond) {
      return fmtBytes(Math.max(0, Math.round(Number(bytesPerSecond) || 0))) + '/s';
    }

    function fmtMoney(cents) {
      const v = Number(cents || 0) / 100;
      return (v < 0 ? '-¥' : '¥') + Math.abs(v).toFixed(2);
    }

    function fmtDuration(seconds) {
      seconds = Math.max(0, Math.floor(Number(seconds) || 0));
      const days = Math.floor(seconds / 86400);
      const hours = Math.floor((seconds % 86400) / 3600);
      const minutes = Math.floor((seconds % 3600) / 60);
      const secs = seconds % 60;
      const pad = (n) => String(n).padStart(2, '0');
      if (days > 0) return `${days} 天 ${pad(hours)}:${pad(minutes)}:${pad(secs)}`;
      return `${pad(hours)}:${pad(minutes)}:${pad(secs)}`;
    }

    function fmtUptime(seconds) {
      seconds = Math.max(0, Math.floor(Number(seconds) || 0));
      const days = Math.floor(seconds / 86400);
      const hours = Math.floor((seconds % 86400) / 3600);
      const minutes = Math.floor((seconds % 3600) / 60);
      if (days > 0) return `${days} 天 ${hours} 小时`;
      if (hours > 0) return `${hours} 小时 ${minutes} 分`;
      return `${minutes} 分钟`;
    }

    function fmtClock(seconds) {
      return new Date(Number(seconds) * 1000).toLocaleTimeString('zh-CN', { hour12: false });
    }

    function cssColor(name, fallback) {
      // 调用方可能传 'var(--accent)' 这样的 CSS 变量引用，先剥掉 var() 外壳再读取。
      const token = String(name || '').trim().replace(/^var\(\s*(--[^)\s]+)\s*\)$/, '$1');
      const value = getComputedStyle(document.documentElement).getPropertyValue(token).trim();
      return value || fallback;
    }

    function readTheme() {
      try {
        const value = localStorage.getItem('rv_theme');
        if (THEME_MODES.includes(value)) return value;
      } catch (_) {}
      return 'dark';
    }

    function applyTheme(mode, persist = false) {
      if (!THEME_MODES.includes(mode)) mode = 'dark';
      S.theme = mode;
      const root = document.documentElement;
      if (mode === 'dark') root.removeAttribute('data-theme');
      else root.dataset.theme = mode;
      root.style.colorScheme = mode === 'light' ? 'light' : 'dark';
      const themeMeta = document.querySelector('meta[name="theme-color"]');
      if (themeMeta) themeMeta.setAttribute('content', mode === 'ultra' ? '#000000' : mode === 'light' ? '#eef1f0' : '#0a0d0e');
      const button = $('#theme-btn');
      if (button) {
        button.title = `切换主题（当前：${THEME_LABELS[mode]}）`;
        button.setAttribute('aria-label', `切换主题，当前${THEME_LABELS[mode]}`);
      }
      const label = $('#theme-label');
      if (label) label.textContent = THEME_LABELS[mode];
      if (persist) {
        try { localStorage.setItem('rv_theme', mode); } catch (_) {}
      }
      if (S.user && S.page === 'overview' && S.system) syncDashboardUI();
      const historyDialog = $('#history-dialog');
      if (historyDialog && historyDialog.open) drawHistoryCharts();
    }

    function cycleTheme() {
      const next = THEME_MODES[(THEME_MODES.indexOf(S.theme) + 1) % THEME_MODES.length];
      applyTheme(next, true);
      showToast(`主题：${THEME_LABELS[next]}`, 'info');
    }

    function poolWatermarkDetails(svc) {
      const total = Math.max(0, Number(svc && svc.pool_total) || 0);
      const used = Math.max(0, Math.min(total, Number(svc && svc.pool_used) || 0));
      const rawPercent = Number(svc && svc.pool_percent);
      const percent = Number.isFinite(rawPercent)
        ? Math.max(0, Math.min(100, rawPercent))
        : (total ? Math.round((used * 1000) / total) / 10 : 0);
      const free = Math.max(0, total - used);
      const scope = svc && svc.pool_scope === 'allocated' ? 'allocated' : 'online';
      const level = percent >= 92 ? 'high' : percent >= 75 ? 'warn' : 'ok';
      return {
        start: (svc && svc.pool_start) || '—',
        end: (svc && svc.pool_end) || '—',
        total, used, free, percent, scope, level
      };
    }

    // 地址池水位条：概览页用卡片形态（card=true），服务页嵌在协议卡片里。
    function poolWatermarkHtml(key, svc, card = false) {
      const def = serviceDefs[key] || { name: key };
      const p = poolWatermarkDetails(svc || {});
      const pctText = p.total ? `${p.percent.toFixed(1)}%` : '—';
      const fillStyle = `width:${p.percent.toFixed(1)}%;${p.used > 0 ? 'min-width:4px;' : ''}`;
      const scopeText = p.scope === 'allocated' ? '已分配' : '在线占用';
      const tag = card ? 'article' : 'div';
      const cls = card ? 'panel pool-card' : 'pool-meter';
      return `<${tag} class="${cls} pool-${p.level}" data-pool-service="${esc(key)}">
        <div class="pool-head">
          <span class="${card ? 'pool-title' : 'pool-subtitle'}">${esc(card ? def.name : '地址池水位')}</span>
          <strong class="pool-percent">${pctText}</strong>
        </div>
        <div class="pool-track" role="progressbar" aria-label="${esc(def.name)} 地址池水位" aria-valuemin="0" aria-valuemax="100" aria-valuenow="${Math.round(p.percent)}">
          <span class="pool-fill" style="${fillStyle}"></span>
        </div>
        <div class="pool-foot">
          <span class="pool-range mono">${esc(p.start)}–${esc(p.end)}</span>
          <span class="pool-usage">${scopeText} <strong>${p.used}</strong> / ${p.total} · 剩余 ${p.free}</span>
        </div>
      </${tag}>`;
    }

    // 服务页卡片内的单行水位（轨道 + 用量），替代整行 pool-meter，让协议卡更紧凑
    function poolInlineHtml(key, svc) {
      const def = serviceDefs[key] || { name: key };
      const p = poolWatermarkDetails(svc || {});
      const fillStyle = `width:${p.percent.toFixed(1)}%;${p.used > 0 ? 'min-width:4px;' : ''}`;
      return `<div class="pool-inline pool-${p.level}" data-pool-service="${esc(key)}" title="${esc(def.name)} 地址池 ${p.start}–${p.end}">
        <div class="pool-track" role="progressbar" aria-label="${esc(def.name)} 地址池水位" aria-valuemin="0" aria-valuemax="100" aria-valuenow="${Math.round(p.percent)}"><span class="pool-fill" style="${fillStyle}"></span></div>
        <span class="pool-inline-text mono"><strong>${p.used}</strong> / ${p.total} · ${p.percent.toFixed(1)}%</span>
      </div>`;
    }

    function poolCardsHtml(services) {
      const list = services || {};
      return VPN_SERVICES.map((key) => poolWatermarkHtml(key, list[key] || {}, true)).join('');
    }

    function interfaceRows(interfaces) {
      if (!interfaces || !interfaces.length) {
        return '<tr><td colspan="5"><div class="empty"><strong>暂无接口数据</strong>等待系统采样。</div></td></tr>';
      }
      return interfaces.map((item) => {
        const cls = item.up ? 'online' : 'stopped';
        const state = item.up ? '在线' : '离线';
        const ipv4 = item.ipv4 && item.ipv4.length ? item.ipv4.join(', ') : '—';
        const speed = item.speed_mbps ? ` · ${item.speed_mbps} Mbps` : '';
        return `<tr>
          <td><span class="iface-name mono">${esc(item.name)}</span><span class="subtle">${esc(item.role)}${esc(speed)}</span></td>
          <td><span class="status ${cls}"><span class="dot ${cls}"></span>${state}</span></td>
          <td><code>${esc(ipv4)}</code></td>
          <td><div class="rate-pair"><span class="rx">↓ ${fmtRate(item.rx_bps)}</span><span class="tx">↑ ${fmtRate(item.tx_bps)}</span></div></td>
          <td class="subtle">↓ ${fmtBytes(item.rx_bytes)} · ↑ ${fmtBytes(item.tx_bytes)}</td>
        </tr>`;
      }).join('');
    }

    function niceCeiling(value) {
      if (!Number.isFinite(value) || value <= 0) return 1024;
      const magnitude = Math.pow(10, Math.floor(Math.log10(value)));
      const fraction = value / magnitude;
      let nice = 10;
      if (fraction <= 1) nice = 1;
      else if (fraction <= 2) nice = 2;
      else if (fraction <= 5) nice = 5;
      return nice * magnitude;
    }

    async function refreshSystem() {
      if (!S.user || S.page !== 'overview' || S.systemBusy || document.visibilityState === 'hidden') return;
      S.systemBusy = true;
      try {
        const data = await api('/api/system');
        if (!S.user) return;
        S.system = data;
        if (S.page === 'overview') syncDashboardUI();
      } catch (_) {
        // 保留上一帧；会话失效由 api() 统一切回登录页。
      } finally {
        S.systemBusy = false;
      }
    }

    function resourceIcon(key) {
      const icons = {
        cpu: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true"><rect x="6" y="6" width="12" height="12" rx="2"/><path d="M9 2v4M15 2v4M9 18v4M15 18v4M2 9h4M2 15h4M18 9h4M18 15h4"/></svg>',
        mem: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true"><rect x="3" y="7" width="18" height="10" rx="2"/><path d="M7 17v3M12 17v3M17 17v3M7 10v4M12 10v4M17 10v4"/></svg>',
        swap: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true"><path d="M4 8h15l-3-3M20 16H5l3 3"/></svg>',
        disk: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true"><rect x="4" y="5" width="16" height="14" rx="2"/><path d="M4 10h16M8 15h.01M11 15h.01"/></svg>'
      };
      return icons[key] || '';
    }

    function resourceCard(key, label) {
      return `<article class="resource-card">
        <div class="resource-head"><span class="resource-icon" aria-hidden="true">${resourceIcon(key)}</span><span>${label}</span></div>
        <div class="resource-value"><strong id="res-${key}-value">—</strong><span class="resource-unit" id="res-${key}-unit">%</span></div>
        <div class="resource-detail" id="res-${key}-detail">—</div>
        <div class="resource-foot"><span id="res-${key}-min">最低 —</span><span id="res-${key}-max">最高 —</span></div>
        <canvas id="spark-${key}" role="img" aria-label="${label} 最近趋势"></canvas>
      </article>`;
    }

    function renderResourcesSection() {
      return `<section class="section">
        <div class="section-head"><h2>资源监控</h2><span class="subtle" id="resource-updated"></span></div>
        <div class="resource-grid">
          ${resourceCard('cpu', 'CPU')}
          ${resourceCard('mem', 'RAM')}
          ${resourceCard('swap', 'Swap')}
          ${resourceCard('disk', '存储')}
        </div>
      </section>`;
    }

    function pickMonitorTrafficTarget() {
      const interfaces = (S.system && S.system.interfaces) || [];
      if (S.trafficIface === '__all__' || interfaces.some((item) => item.name === S.trafficIface)) return S.trafficIface;
      const wan = interfaces.find((item) => item.role === 'WAN');
      S.trafficIface = wan ? wan.name : '__all__';
      return S.trafficIface;
    }

    function trafficSelectOptions() {
      const interfaces = (S.system && S.system.interfaces) || [];
      const selected = pickMonitorTrafficTarget();
      const all = `<option value="__all__" ${selected === '__all__' ? 'selected' : ''}>全部接口</option>`;
      return all + interfaces.map((item) => `<option value="${esc(item.name)}" ${item.name === selected ? 'selected' : ''}>${esc(item.role)} · ${esc(item.name)}</option>`).join('');
    }

    function renderMonitorSection() {
      return `<section class="section">
        <div class="section-head"><h2>实时监控</h2><span class="subtle" id="monitor-updated">接口吞吐与主机 TCP/UDP 连接</span></div>
        <div class="monitor-grid">
          <div class="panel traffic-panel">
            <div class="monitor-head">
              <div>
                <div class="monitor-title">接口流量</div>
                <div class="monitor-sub">所选接口的实时吞吐</div>
              </div>
              <div class="traffic-tools">
                <div class="traffic-legend" aria-hidden="true"><span><i class="legend-swatch rx"></i>下行</span><span><i class="legend-swatch tx"></i>上行</span></div>
                <select id="traffic-iface" aria-label="选择流量接口">${trafficSelectOptions()}</select>
              </div>
            </div>
            <div class="traffic-summary">
              <div class="traffic-rate rx"><span class="label">下行 RX</span><strong class="value" id="traffic-rx">—</strong></div>
              <div class="traffic-rate tx"><span class="label">上行 TX</span><strong class="value" id="traffic-tx">—</strong></div>
              <div class="traffic-meta" id="traffic-meta">—</div>
            </div>
            <div class="traffic-chart-wrap"><canvas id="traffic-chart" role="img" aria-label="接口流量趋势图">接口流量趋势图</canvas><div class="chart-tip" id="traffic-tip" hidden></div></div>
            <div class="traffic-foot">
              <div><span class="label">累计发送</span><strong id="traffic-sent">—</strong></div>
              <div><span class="label">累计接收</span><strong id="traffic-recv">—</strong></div>
              <div><span class="label">区间峰值</span><strong id="traffic-peak">—</strong></div>
            </div>
          </div>
          <div class="panel connections-panel">
            <div class="connections-head">
              <div class="monitor-title">主机 TCP/UDP 连接</div>
              <div class="connections-total"><strong id="conn-total">—</strong><span>当前连接数</span></div>
              <div class="connections-legend"><span><i class="legend-swatch tcp"></i>主机 TCP <b id="conn-tcp">—</b></span><span><i class="legend-swatch udp"></i>主机 UDP <b id="conn-udp">—</b></span></div>
            </div>
            <div class="connections-chart-wrap"><canvas id="connections-chart" role="img" aria-label="主机连接趋势图">主机连接趋势图</canvas><div class="chart-tip" id="connections-tip" hidden></div></div>
          </div>
        </div>
      </section>`;
    }

    function renderHostSection() {
      return `<section class="section">
        <div class="section-head"><h2>主机与面板</h2><span class="subtle" id="sys-updated"></span></div>
        <div class="panel">
          <div class="host-strip-grid">
            <div class="host-cell">
              <div class="host-cell-head">运行时间</div>
              <div class="host-pair">
                <div><span>面板</span><strong id="panel-uptime">—</strong></div>
                <div><span>主机</span><strong id="sys-uptime">—</strong></div>
              </div>
            </div>
            <div class="host-cell">
              <div class="host-cell-head">面板进程</div>
              <div class="host-pair">
                <div><span>内存</span><strong id="panel-mem">—</strong></div>
                <div><span>协程</span><strong id="sys-goroutines">—</strong></div>
              </div>
            </div>
            <div class="host-cell">
              <div class="host-cell-head">服务器地址</div>
              <div class="host-pair">
                <div><span>IPv4</span><strong class="mono" id="sys-ipv4">—</strong></div>
                <div><span>IPv6</span><strong class="mono" id="sys-ipv6">—</strong></div>
              </div>
            </div>
          </div>
        </div>
      </section>`;
    }

    function renderInterfaceSection() {
      const interfaces = (S.system && S.system.interfaces) || [];
      return `<section class="section">
        <div class="section-head"><h2>接口与地址池</h2><span class="subtle" id="iface-summary"></span></div>
        <div class="panel table-wrap"><table class="interface-table">
          <thead><tr><th>接口</th><th>状态</th><th>IPv4</th><th>实时速率</th><th>累计流量</th></tr></thead>
          <tbody id="interface-body">${interfaceRows(interfaces)}</tbody>
        </table></div>
        <div class="pool-grid" id="pool-grid">${poolCardsHtml(S.status ? S.status.services : {})}</div>
      </section>`;
    }

    function statsRange(values) {
      const clean = (values || []).map(Number).filter(Number.isFinite);
      if (!clean.length) return { min: 0, max: 0 };
      return { min: Math.min(...clean), max: Math.max(...clean) };
    }

    function usageTextColor(percent) {
      if (percent >= 92) return cssColor('--red', '#b42318');
      if (percent >= 75) return cssColor('--amber', '#b45309');
      return cssColor('--ink', '#1d2939');
    }

    function usageLineColor(percent) {
      if (percent >= 92) return cssColor('--red', '#b42318');
      if (percent >= 75) return cssColor('--amber', '#b45309');
      return cssColor('--accent', '#2563eb');
    }

    function trafficSeriesPoints() {
      const history = (S.system && S.system.history) || [];
      return history.map((point) => {
        if (S.trafficIface === '__all__') {
          let rx = 0, tx = 0;
          Object.values(point.interfaces || {}).forEach((value) => {
            rx += Number(value.rx_bps) || 0;
            tx += Number(value.tx_bps) || 0;
          });
          return { t: point.time, rx, tx };
        }
        const value = point.interfaces && point.interfaces[S.trafficIface];
        return { t: point.time, rx: value ? Number(value.rx_bps) || 0 : 0, tx: value ? Number(value.tx_bps) || 0 : 0 };
      });
    }

    function connectionSeriesPoints() {
      return ((S.system && S.system.history) || []).map((point) => ({
        t: point.time,
        tcp: Number(point.tcp_connections) || 0,
        udp: Number(point.udp_connections) || 0
      }));
    }

    function resourceSeries(key) {
      return ((S.system && S.system.history) || []).map((point) => Number(point[`${key}_percent`]) || 0);
    }

    function drawLineChart(canvas, times, series, options = {}) {
      if (!canvas) return;
      canvas.__chartMeta = null;
      const rect = canvas.getBoundingClientRect();
      const width = Math.floor(rect.width);
      const height = Math.floor(rect.height);
      if (width < 20 || height < 20) return;
      const dpr = window.devicePixelRatio || 1;
      const pixelWidth = Math.round(width * dpr);
      const pixelHeight = Math.round(height * dpr);
      if (canvas.width !== pixelWidth || canvas.height !== pixelHeight) {
        canvas.width = pixelWidth;
        canvas.height = pixelHeight;
      }
      const ctx = canvas.getContext('2d');
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
      ctx.clearRect(0, 0, width, height);
      ctx.font = '12px -apple-system, BlinkMacSystemFont, "Segoe UI", "PingFang SC", "Microsoft YaHei", sans-serif';
      const safeTimes = Array.isArray(times) ? times : [];
      const hasData = safeTimes.length >= 2 && series.some((item) => item.values && item.values.length >= 2);
      if (!hasData) {
        ctx.textAlign = 'center';
        ctx.fillStyle = cssColor('--muted', '#586174');
        ctx.fillText(options.emptyText || '正在采样…', width / 2, height / 2);
        if (options.ariaLabel) canvas.setAttribute('aria-label', options.ariaLabel);
        return;
      }
      const left = 68, right = 14, top = 12, bottom = 26;
      const plotWidth = width - left - right;
      const plotHeight = height - top - bottom;
      if (plotWidth <= 0 || plotHeight <= 0) return;
      let maxValue = Number(options.floor) || 1;
      series.forEach((item) => {
        (item.values || []).forEach((value) => { maxValue = Math.max(maxValue, Number(value) || 0); });
      });
      maxValue = Number(options.max) > 0 ? niceCeiling(Number(options.max)) : niceCeiling(maxValue);
      const yAt = (value) => top + plotHeight - Math.min(1, Math.max(0, Number(value) / maxValue)) * plotHeight;
      ctx.strokeStyle = cssColor('--line', '#e4e7ec');
      ctx.fillStyle = cssColor('--muted', '#586174');
      ctx.lineWidth = 1;
      for (let i = 0; i <= 4; i++) {
        const value = (maxValue * i) / 4;
        const y = Math.round(yAt(value)) + 0.5;
        ctx.beginPath();
        ctx.moveTo(left, y);
        ctx.lineTo(left + plotWidth, y);
        ctx.stroke();
        ctx.textAlign = 'right';
        ctx.fillText((options.formatY || ((v) => String(v)))(value), left - 8, y + 4);
      }
      const lastIndex = safeTimes.length - 1;
      const xAt = (index) => left + (lastIndex > 0 ? (index / lastIndex) * plotWidth : plotWidth);
      series.forEach((item) => {
        const values = item.values || [];
        if (values.length < 2) return;
        const color = item.color || cssColor('--accent', '#2563eb');
        if (item.fill !== false) {
          ctx.beginPath();
          values.forEach((value, index) => {
            const x = xAt(index), y = yAt(value);
            if (index === 0) ctx.moveTo(x, y);
            else ctx.lineTo(x, y);
          });
          ctx.lineTo(xAt(values.length - 1), top + plotHeight);
          ctx.lineTo(xAt(0), top + plotHeight);
          ctx.closePath();
          ctx.globalAlpha = 0.07;
          ctx.fillStyle = color;
          ctx.fill();
          ctx.globalAlpha = 1;
        }
        ctx.beginPath();
        values.forEach((value, index) => {
          const x = xAt(index), y = yAt(value);
          if (index === 0) ctx.moveTo(x, y);
          else ctx.lineTo(x, y);
        });
        ctx.strokeStyle = color;
        ctx.lineWidth = 2;
        ctx.lineJoin = 'round';
        ctx.lineCap = 'round';
        ctx.stroke();
        ctx.lineWidth = 1;
      });
      const tickCount = Math.min(width < 420 ? 3 : 4, safeTimes.length);
      for (let i = 0; i < tickCount; i++) {
        const index = Math.round((lastIndex * i) / (tickCount - 1));
        const x = xAt(index);
        ctx.textAlign = i === 0 ? 'left' : (i === tickCount - 1 ? 'right' : 'center');
        ctx.fillStyle = cssColor('--muted', '#586174');
        const tickLabel = options.tickLabel ? options.tickLabel(safeTimes[index]) : fmtClock(safeTimes[index]);
        ctx.fillText(i === tickCount - 1 ? '现在' : tickLabel, x, height - 8);
      }
      canvas.__chartMeta = { left, right, times: safeTimes, series, formatY: options.formatY || ((v) => String(v)) };
      if (options.ariaLabel) canvas.setAttribute('aria-label', options.ariaLabel);
    }

    function drawSparkline(canvas, values, color) {
      if (!canvas) return;
      const rect = canvas.getBoundingClientRect();
      const width = Math.floor(rect.width);
      const height = Math.floor(rect.height);
      if (width < 8 || height < 8) return;
      const dpr = window.devicePixelRatio || 1;
      const pixelWidth = Math.round(width * dpr);
      const pixelHeight = Math.round(height * dpr);
      if (canvas.width !== pixelWidth || canvas.height !== pixelHeight) {
        canvas.width = pixelWidth;
        canvas.height = pixelHeight;
      }
      const ctx = canvas.getContext('2d');
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
      ctx.clearRect(0, 0, width, height);
      if (!values || values.length < 2) return;
      const clean = values.map(Number).filter(Number.isFinite);
      if (clean.length < 2) return;
      const lo = Math.min(...clean), hi = Math.max(...clean);
      const pad = (hi - lo) * 0.12 || 1;
      const top = 3, bottom = height - 3;
      const yAt = (value) => top + (Math.max(lo, Math.min(hi, value)) - (lo - pad)) / ((hi + pad) - (lo - pad)) * (bottom - top);
      const xAt = (index) => (index / (values.length - 1)) * width;
      const mean = clean.reduce((sum, value) => sum + value, 0) / clean.length;
      ctx.strokeStyle = color;
      ctx.globalAlpha = 0.24;
      ctx.setLineDash([3, 3]);
      ctx.lineWidth = 1;
      ctx.beginPath();
      ctx.moveTo(0, yAt(mean));
      ctx.lineTo(width, yAt(mean));
      ctx.stroke();
      ctx.setLineDash([]);
      ctx.globalAlpha = 0.06;
      ctx.beginPath();
      values.forEach((value, index) => {
        const x = xAt(index), y = yAt(Number(value));
        if (index === 0) ctx.moveTo(x, y);
        else ctx.lineTo(x, y);
      });
      ctx.lineTo(width, bottom);
      ctx.lineTo(0, bottom);
      ctx.closePath();
      ctx.fillStyle = color;
      ctx.fill();
      ctx.globalAlpha = 1;
      ctx.beginPath();
      values.forEach((value, index) => {
        const x = xAt(index), y = yAt(Number(value));
        if (index === 0) ctx.moveTo(x, y);
        else ctx.lineTo(x, y);
      });
      ctx.strokeStyle = color;
      ctx.lineWidth = 1.75;
      ctx.lineJoin = 'round';
      ctx.lineCap = 'round';
      ctx.stroke();
      const lastX = xAt(values.length - 1), lastY = yAt(Number(values[values.length - 1]));
      ctx.beginPath();
      ctx.arc(lastX - 2, lastY, 2, 0, Math.PI * 2);
      ctx.fillStyle = color;
      ctx.fill();
    }

    function drawDashboardCharts() {
      const accent = cssColor('--accent', '#2563eb');
      const green = cssColor('--green', '#15803d');
      const amber = cssColor('--amber', '#b45309');
      const canvas = $('#traffic-chart');
      if (canvas) {
        const points = trafficSeriesPoints();
        const times = points.map((point) => point.t);
        const rx = points.map((point) => point.rx);
        const tx = points.map((point) => point.tx);
        drawLineChart(canvas, times, [
          { values: rx, color: accent, fill: true, label: '下行 RX' },
          { values: tx, color: cssColor('--proto-l2tp', '#a78bfa'), fill: true, label: '上行 TX' }
        ], {
          floor: 1024,
          formatY: fmtRate,
          emptyText: '正在采集接口流量…',
          ariaLabel: `接口流量趋势，下行 ${fmtRate(rx[rx.length - 1] || 0)}，上行 ${fmtRate(tx[tx.length - 1] || 0)}`
        });
      }
      const connCanvas = $('#connections-chart');
      if (connCanvas) {
        const points = connectionSeriesPoints();
        const times = points.map((point) => point.t);
        const tcp = points.map((point) => point.tcp);
        const udp = points.map((point) => point.udp);
        drawLineChart(connCanvas, times, [
          { values: tcp, color: accent, fill: false, label: 'TCP' },
          { values: udp, color: amber, fill: false, label: 'UDP' }
        ], {
          floor: 10,
          formatY: (value) => String(Math.round(value)),
          emptyText: '正在采集连接数…',
          ariaLabel: `主机连接趋势，TCP ${tcp[tcp.length - 1] || 0}，UDP ${udp[udp.length - 1] || 0}`
        });
      }
      const system = S.system;
      ['cpu', 'mem', 'swap', 'disk'].forEach((key) => {
        const values = key === 'swap' && !(system && system.swap_total) ? [] : resourceSeries(key);
        const percent = Number(system ? system[`${key}_percent`] : 0) || 0;
        drawSparkline($(`#spark-${key}`), values, usageLineColor(percent));
      });
    }

    function hideChartTips() {
      ['traffic-tip', 'connections-tip'].forEach((id) => {
        const tip = $('#' + id);
        if (tip) tip.hidden = true;
      });
    }

    function updateChartTip(ev) {
      const target = ev.target;
      const tipId = target && target.id === 'traffic-chart'
        ? 'traffic-tip'
        : (target && target.id === 'connections-chart' ? 'connections-tip' : '');
      if (!tipId) {
        hideChartTips();
        return;
      }
      const tip = $('#' + tipId);
      const meta = target.__chartMeta;
      if (!tip || !meta || !meta.times || meta.times.length < 2) {
        hideChartTips();
        return;
      }
      const rect = target.getBoundingClientRect();
      const plotWidth = rect.width - meta.left - meta.right;
      const x = ev.clientX - rect.left;
      if (plotWidth <= 0 || x < meta.left - 6 || x > rect.width - meta.right + 6) {
        tip.hidden = true;
        return;
      }
      const ratio = Math.min(1, Math.max(0, (x - meta.left) / plotWidth));
      const index = Math.round(ratio * (meta.times.length - 1));
      const lines = meta.series.filter((item) => item.values && item.values.length > index).map((item) =>
        `<span><i style="background:${esc(item.color || cssColor('--accent', '#2563eb'))}"></i>${esc(item.label || '')} <b>${esc(meta.formatY(Number(item.values[index]) || 0))}</b></span>`
      ).join('');
      tip.innerHTML = `<strong>${esc(fmtClock(meta.times[index]))}</strong>${lines}`;
      tip.hidden = false;
      const wrapperRect = tip.parentElement.getBoundingClientRect();
      const left = Math.min(Math.max(ev.clientX - wrapperRect.left, 72), Math.max(72, wrapperRect.width - 72));
      tip.style.left = left + 'px';
    }

    function syncDashboardUI() {
      const poolGrid = $('#pool-grid');
      if (poolGrid) {
        const poolHtml = poolCardsHtml(S.status ? S.status.services : {});
        if (poolGrid.innerHTML !== poolHtml) poolGrid.innerHTML = poolHtml;
      }
      const system = S.system;
      if (!system) return;
      const interfaces = system.interfaces || [];
      pickMonitorTrafficTarget();
      const select = $('#traffic-iface');
      if (select) {
        const options = trafficSelectOptions();
        if (select.innerHTML !== options) select.innerHTML = options;
        select.value = S.trafficIface;
      }
      const loads = Array.isArray(system.load) ? system.load.map((value) => Number(value).toFixed(2)).join(' / ') : '—';
      const setCard = (key, detail) => {
        const percent = Number(system[`${key}_percent`]) || 0;
        const disabled = key === 'swap' && !system.swap_total;
        const value = $(`#res-${key}-value`);
        if (value) {
          value.textContent = disabled ? '—' : percent.toFixed(1);
          value.style.color = disabled ? cssColor('--muted', '#58636f') : usageTextColor(percent);
        }
        const unit = $(`#res-${key}-unit`);
        if (unit) unit.textContent = disabled ? '' : '%';
        const detailEl = $(`#res-${key}-detail`);
        if (detailEl) detailEl.textContent = detail;
        const range = statsRange(resourceSeries(key));
        const min = $(`#res-${key}-min`), max = $(`#res-${key}-max`);
        if (min) min.textContent = disabled ? '' : `最低 ${Math.round(range.min)}%`;
        if (max) max.textContent = disabled ? '' : `最高 ${Math.round(range.max)}%`;
      };
      setCard('cpu', `${system.cpu_cores || '—'} 核 · 负载 ${loads}`);
      setCard('mem', `${fmtBytes(system.mem_used)} / ${fmtBytes(system.mem_total)}`);
      setCard('swap', system.swap_total ? `${fmtBytes(system.swap_used)} / ${fmtBytes(system.swap_total)}` : '未启用');
      setCard('disk', `${fmtBytes(system.disk_used)} / ${fmtBytes(system.disk_total)}`);
      if ($('#resource-updated')) $('#resource-updated').textContent = `更新于 ${fmtClock(system.time)}`;
      const allInterfaces = S.trafficIface === '__all__';
      const iface = interfaces.find((item) => item.name === S.trafficIface);
      let rx = 0, tx = 0, rxBytes = 0, txBytes = 0;
      if (allInterfaces) {
        interfaces.forEach((item) => {
          rx += Number(item.rx_bps) || 0;
          tx += Number(item.tx_bps) || 0;
          rxBytes += Number(item.rx_bytes) || 0;
          txBytes += Number(item.tx_bytes) || 0;
        });
      } else if (iface) {
        rx = Number(iface.rx_bps) || 0;
        tx = Number(iface.tx_bps) || 0;
        rxBytes = Number(iface.rx_bytes) || 0;
        txBytes = Number(iface.tx_bytes) || 0;
      }
      if ($('#traffic-rx')) $('#traffic-rx').textContent = fmtRate(rx);
      if ($('#traffic-tx')) $('#traffic-tx').textContent = fmtRate(tx);
      if ($('#traffic-meta')) $('#traffic-meta').textContent = allInterfaces
        ? `全部接口 · ${interfaces.length} 个`
        : (iface ? `${iface.role} · ${iface.name} · ${iface.up ? '在线' : '离线'}` : '等待接口采样');
      const points = trafficSeriesPoints();
      const peakRx = Math.max(0, ...points.map((point) => point.rx));
      const peakTx = Math.max(0, ...points.map((point) => point.tx));
      if ($('#traffic-sent')) $('#traffic-sent').textContent = fmtBytes(txBytes);
      if ($('#traffic-recv')) $('#traffic-recv').textContent = fmtBytes(rxBytes);
      if ($('#traffic-peak')) $('#traffic-peak').textContent = `↓ ${fmtRate(peakRx)} · ↑ ${fmtRate(peakTx)}`;
      const tcp = Number(system.tcp_connections) || 0;
      const udp = Number(system.udp_connections) || 0;
      if ($('#conn-total')) $('#conn-total').textContent = (tcp + udp).toLocaleString('zh-CN');
      if ($('#conn-tcp')) $('#conn-tcp').textContent = tcp.toLocaleString('zh-CN');
      if ($('#conn-udp')) $('#conn-udp').textContent = udp.toLocaleString('zh-CN');
      if ($('#sys-updated')) $('#sys-updated').textContent = `主机 ${system.hostname || '—'} · ${fmtClock(system.time)}`;
      if ($('#panel-uptime')) $('#panel-uptime').textContent = fmtUptime(system.panel_uptime_seconds);
      if ($('#sys-uptime')) $('#sys-uptime').textContent = fmtUptime(system.uptime_seconds);
      if ($('#panel-mem')) $('#panel-mem').textContent = fmtBytes(system.panel_memory_bytes);
      if ($('#sys-goroutines')) $('#sys-goroutines').textContent = Number(system.goroutines || 0).toLocaleString('zh-CN');
      if ($('#sys-ipv4')) $('#sys-ipv4').textContent = (system.ipv4 && system.ipv4[0]) || '—';
      if ($('#sys-ipv6')) $('#sys-ipv6').textContent = (system.ipv6 && system.ipv6[0]) || '—';
      if ($('#iface-summary')) $('#iface-summary').textContent = `${interfaces.length} 个接口 · ${interfaces.filter((item) => item.up).length} 个在线`;
      const body = $('#interface-body');
      if (body) body.innerHTML = interfaceRows(interfaces);
      drawDashboardCharts();
    }



export {
  historyFormat,
  historyAxisLabel,
  renderHistoryGrid,
  drawHistoryCharts,
  loadHistoryRange,
  openHistoryDialog,
  renderSkeleton,
  serviceRow,
  VPN_SERVICES,
  VPN_SERVICE_LABELS,
  userServices,
  serviceChecksHtml,
  serviceBadgesHtml,
  sessionTable,
  EVENT_CATEGORY_LABELS,
  eventList,
  fmtRate,
  fmtMoney,
  fmtDuration,
  fmtUptime,
  fmtClock,
  cssColor,
  readTheme,
  applyTheme,
  cycleTheme,
  interfaceRows,
  poolWatermarkHtml,
  poolInlineHtml,
  poolCardsHtml,
  niceCeiling,
  refreshSystem,
  resourceIcon,
  resourceCard,
  renderResourcesSection,
  pickMonitorTrafficTarget,
  trafficSelectOptions,
  renderMonitorSection,
  renderHostSection,
  renderInterfaceSection,
  statsRange,
  usageTextColor,
  usageLineColor,
  trafficSeriesPoints,
  connectionSeriesPoints,
  resourceSeries,
  drawLineChart,
  drawSparkline,
  drawDashboardCharts,
  hideChartTips,
  updateChartTip,
  syncDashboardUI,
};
