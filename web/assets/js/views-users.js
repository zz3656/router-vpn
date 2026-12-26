import { uiFilterChips } from './components.js';
import { esc, fmtBytes } from './pure.js';
import { S, $, onlineUsers } from './core.js';
import { userServices, serviceBadgesHtml } from './dashboard.js';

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

export {
  renderUsers,
  userRows,
  syncUserRows,
  syncUserSelectionUI,
};
