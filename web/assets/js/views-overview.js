import { esc, overviewVerdict } from './pure.js';
import { S, serviceDefs, $, stateLabel, stateClass, refreshControlsHtml, syncSessionsUI, renderProblems } from './core.js';
import { sessionTable, eventList, renderResourcesSection, renderMonitorSection, renderHostSection, renderInterfaceSection, syncDashboardUI } from './dashboard.js';

function renderOverview() {
  const services = S.status ? S.status.services : {};
  const summary = overviewVerdict(S.status);
  const defs = summary.keys;
  const activeSessions = S.sessions.filter((s) => s.online);
  const verdictState = verdictClass(services, defs);
  const onlineUsers = new Set(activeSessions.map((s) => s.username).filter(Boolean)).size;
  const pills = defs.map((k) => {
    const cls = stateClass(services[k]);
    return `<span class="protocol-pill ${cls}" data-protocol="${k}"><span class="dot ${cls}" aria-hidden="true"></span><strong>${esc(serviceDefs[k].name)}</strong> · ${stateLabel(services[k])}</span>`;
  }).join('');
  return `<section class="health-rail">
    <div class="health-main">
      <div class="health-verdict ${verdictState.cls}" id="health-verdict" title="${esc(summary.verdict)}"><span class="dot" aria-hidden="true"></span>${esc(verdictState.label)}</div>
      <span class="health-sep" aria-hidden="true"></span>
      <div class="health-pills" id="health-pills">${pills}</div>
    </div>
    <div class="health-meta">
      <span>服务器 <code id="health-host">${esc(S.status ? S.status.public_host : '—')}</code></span>
      <span id="health-users"><b>${onlineUsers}</b> / ${S.users.length} 用户在线</span>
      <a class="link" href="#/connections" id="health-sessions"><b>${activeSessions.length}</b> 个会话</a>
      <button type="button" class="btn ghost icon" id="open-history-btn" title="历史趋势" aria-label="查看历史趋势"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" style="width:15px;height:15px"><circle cx="12" cy="12" r="8.5"/><path d="M12 7v5l3 2"/></svg></button>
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

// 状态栏结论：全部正常 / 部分异常 / 未运行（详情见 title）
function verdictClass(services, keys) {
  const states = keys.map((k) => stateClass(services[k]));
  if (!keys.length) return { cls: 'warn', label: '未启用服务' };
  if (states.every((s) => s === 'running')) return { cls: 'ok', label: '全部正常' };
  if (states.some((s) => s === 'failed')) return { cls: 'bad', label: '部分异常' };
  return { cls: 'warn', label: '未全部运行' };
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
      return `<span class="protocol-pill ${cls}" data-protocol="${k}"><span class="dot ${cls}" aria-hidden="true"></span><strong>${esc(serviceDefs[k].name)}</strong> · ${stateLabel(services[k])}</span>`;
    }).join('');
  }
  const host = $('#health-host');
  if (host) host.textContent = S.status.public_host || '—';
  const verdict = overviewVerdict(S.status);
  const vc = verdictClass(services, verdict.keys);
  const verdictBox = $('#health-verdict');
  if (verdictBox) {
    verdictBox.className = `health-verdict ${vc.cls}`;
    verdictBox.title = verdict.verdict;
    verdictBox.lastChild.textContent = vc.label;
  }
  const online = S.sessions.filter((s) => s.online);
  const users = $('#health-users');
  if (users) users.innerHTML = `<b>${new Set(online.map((s) => s.username).filter(Boolean)).size}</b> / ${S.users.length} 用户在线`;
  const sessions = $('#health-sessions');
  if (sessions) sessions.innerHTML = `<b>${online.length}</b> 个会话`;
}

function syncOverviewLive() {
  if (S.page !== 'overview' || S.loading) return;
  syncHealthRail();
  if (typeof syncDashboardUI === 'function') syncDashboardUI();
  if (typeof syncSessionsUI === 'function') syncSessionsUI();
  renderProblems();
}

export {
  renderOverview,
  syncHealthRail,
  syncOverviewLive,
};
