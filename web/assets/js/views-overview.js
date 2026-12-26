import { esc, overviewVerdict } from './pure.js';
import { S, serviceDefs, $, stateLabel, stateClass, refreshControlsHtml, syncSessionsUI, renderProblems } from './core.js';
import { sessionTable, eventList, renderResourcesSection, renderMonitorSection, renderHostSection, renderInterfaceSection, syncDashboardUI } from './dashboard.js';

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

export {
  renderOverview,
  syncHealthRail,
  syncOverviewLive,
};
