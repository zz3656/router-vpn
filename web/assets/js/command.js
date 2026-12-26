import { esc } from './pure.js';
import { S, pageMeta, $, goPage } from './core.js';
import { openDrawer } from './drawer.js';

function renderCommandResults() {
  const q = ($('#command-input') && $('#command-input').value.trim().toLowerCase()) || '';
  const items = [];
  Object.entries(pageMeta).forEach(([key, meta]) => {
    if (!q || meta.title.toLowerCase().includes(q) || meta.sub.toLowerCase().includes(q) || key.includes(q)) {
      items.push({ type: 'page', key, label: meta.title, sub: meta.sub });
    }
  });
  if (q) {
    (S.users || []).filter((u) => u.username.toLowerCase().includes(q) || (u.note || '').toLowerCase().includes(q)).slice(0, 8)
      .forEach((u) => items.push({ type: 'user', key: u.username, label: u.username, sub: '用户' + (u.note ? ' · ' + u.note : '') }));
  }
  const actions = [
    { label: '新建用户', sub: '打开添加用户弹窗', run: () => openDrawer('add') },
    { label: '服务配置', sub: '打开服务页：端口、开机自启、LZO', run: () => goPage('services') },
    { label: '系统监控与接口状态', sub: '概览页定位到主机与面板', run: () => { goPage('overview'); setTimeout(() => { const d = document.querySelector('.host-sections'); if (d) d.scrollIntoView({ block: 'start' }); }, 50); } }
  ].filter((a) => !q || a.label.toLowerCase().includes(q) || a.sub.toLowerCase().includes(q));
  actions.forEach((a) => items.push({ type: 'action', ...a }));
  S.commandItems = items;
  const box = $('#command-results');
  if (!box) return;
  box.innerHTML = items.length ? items.map((it, i) => `<button type="button" class="command-item" role="option" data-command-index="${i}"><span><strong>${esc(it.label)}</strong><small>${esc(it.sub)}</small></span><span class="muted">${it.type === 'page' ? '页面' : it.type === 'user' ? '用户' : '操作'}</span></button>`).join('') : '<div class="empty">没有匹配的页面、用户或操作</div>';
}

function openCommand() {
  const dialog = $('#command-dialog');
  if (!dialog) return;
  $('#command-input').value = '';
  renderCommandResults();
  dialog.showModal();
  setTimeout(() => $('#command-input').focus(), 20);
}

function runCommandIndex(index) {
  const item = (S.commandItems || [])[index];
  if (!item) return;
  const dialog = $('#command-dialog');
  if (dialog && dialog.open) dialog.close();
  if (item.type === 'page') goPage(item.key);
  else if (item.type === 'user') { if (S.page !== 'users') goPage('users'); openDrawer('edit', item.key); }
  else if (typeof item.run === 'function') item.run();
}

export {
  renderCommandResults,
  openCommand,
  runCommandIndex,
};
