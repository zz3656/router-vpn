import { uiSummaryStrip, uiFilterChips } from './components.js';
import { S, $, syncSessionsUI, renderProblems } from './core.js';
import { sessionTable, fmtRate } from './dashboard.js';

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

export {
  filteredSessions,
  connectionsSummaryParts,
  connectionsSummaryStrip,
  connectionsSessionChips,
  syncConnectionsLive,
  renderConnections,
};
