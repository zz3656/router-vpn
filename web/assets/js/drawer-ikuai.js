import { esc } from './pure.js';
import { S, $, showToast, copyText, flashCopied, copySuccessMessage, copyFailureMessage, api, loadData } from './core.js';
import { showTextDialog, confirmDialog } from './dialogs.js';
import { renderDrawer } from './drawer.js';

let ikuaiGuideState = { username: '', guide: null };
// 凭据只存 JS 内存里，按钮用引用 ID 复制；不要把私钥/密码/PSK 写进 DOM 属性。
let ikuaiCopySeq = 0;
let ikuaiCopyValues = new Map();

function resetIKuaiCopyValues() {
  ikuaiCopySeq = 0;
  ikuaiCopyValues = new Map();
}

function stashIKuaiCopy(value) {
  const ref = 'ikuai-' + (++ikuaiCopySeq);
  ikuaiCopyValues.set(ref, String(value ?? ''));
  return ref;
}

function ikuaiCompatClass(level) {
  return level === 'error' ? 'error' : level === 'warn' ? 'warn' : 'ok';
}

function ikuaiRowHtml(row) {
  const req = row.required ? ' <span class="muted">*</span>' : '';
  const label = `<td class="ikuai-label">${esc(row.label)}${req}</td>`;
  const source = row.source ? `<div class="subtle">来源：${esc(row.source)}</div>` : '';
  const note = row.note ? `<div class="subtle">${esc(row.note)}</div>` : '';
  let value = '';
  let actions = '';
  if (row.kind === 'pem') {
    const raw = String(row.value || '');
    const trimmed = raw.trim();
    const lines = trimmed ? trimmed.split('\n').length : 0;
    if (row.secret) {
      // 私钥 / 密码不渲染明文，只给复制。
      value = `<span class="muted">已隐藏（${lines} 行，仅可复制）</span>`;
    } else {
      const head = trimmed ? trimmed.split('\n')[0] : '（空）';
      value = `<code>${esc(head)}</code><span class="subtle">（共 ${lines} 行）</span><pre class="ikuai-pem" hidden>${esc(raw)}</pre>`;
    }
    if (row.copy) actions += `<button type="button" class="btn-sm" data-copy-ref="${esc(stashIKuaiCopy(raw))}" data-copy-label="${esc(row.label)}">复制</button>`;
    if (!row.secret) actions += '<button type="button" class="btn-sm" data-ikuai-toggle>展开</button>';
  } else if (row.kind === 'blank') {
    value = '<span class="muted">留空</span>';
  } else {
    const v = String(row.value == null ? '' : row.value);
    if (row.secret) {
      // 明文密码等敏感文本不渲染，只留复制按钮；值通过内存映射传递。
      value = v ? '<span class="muted">已隐藏（仅可复制）</span>' : '<span class="muted">—</span>';
    } else {
      value = v ? `<code>${esc(v)}</code>` : '<span class="muted">—</span>';
    }
    if (row.copy && v) actions += `<button type="button" class="btn-sm" data-copy-ref="${esc(stashIKuaiCopy(v))}" data-copy-label="${esc(row.label)}">复制</button>`;
  }
  return `<tr${row.emphasis ? ' class="ikuai-emphasis"' : ''}>${label}<td>${value}${source}${note}</td><td class="ikuai-actions">${actions}</td></tr>`;
}

function ikuaiGuideHtml(guide) {
  resetIKuaiCopyValues();
  const c = guide.compat || {};
  const warnings = (guide.warnings || []).length
    ? `<ul class="ikuai-guide-warnings">${guide.warnings.map((w) => `<li>${esc(w)}</li>`).join('')}</ul>`
    : '';
  const fix = c.fix ? `<div class="actions-inline"><button type="button" class="btn-sm" id="ikuai-guide-fix">${esc(c.fix.label)}</button></div>` : '';
  const sections = (guide.sections || []).map((sec) => `<div class="ikuai-guide-section">
      <h4>${esc(sec.title)}</h4>
      <table class="ikuai-guide-table">
        <thead><tr><th>爱快字段</th><th>填什么</th><th>操作</th></tr></thead>
        <tbody>${(sec.rows || []).map(ikuaiRowHtml).join('')}</tbody>
      </table>
    </div>`).join('');
  return `<div class="ikuai-compat ${ikuaiCompatClass(c.level)}">
      <strong>${esc(c.title || '')}</strong>
      ${c.detail ? `<div class="subtle">${esc(c.detail)}</div>` : ''}
      ${fix}
    </div>
    ${warnings}
    ${sections}
    <div class="actions-inline">
      <button type="button" id="ikuai-guide-copy-all">复制全部（文本）</button>
    </div>
    <div class="subtle">文本含该用户的客户端私钥与静态密钥，确认后再粘贴到爱快。</div>`;
}

function wireIKuaiGuide(box, username) {
  box.querySelectorAll('[data-ikuai-toggle]').forEach((btn) => btn.addEventListener('click', () => {
    const tr = btn.closest('tr');
    const pre = tr ? tr.querySelector('.ikuai-pem') : null;
    if (!pre) return;
    pre.hidden = !pre.hidden;
    btn.textContent = pre.hidden ? '展开' : '收起';
  }));
  const copyAll = box.querySelector('#ikuai-guide-copy-all');
  if (copyAll) copyAll.addEventListener('click', async () => {
    const guide = ikuaiGuideState.guide;
    if (!guide || ikuaiGuideState.username !== username) return;
    const ok = await confirmDialog('复制全部爱快填写项？', '文本包含该用户的客户端私钥与静态密钥，只应粘贴到受信任的路由器管理界面。', '复制全部');
    if (!ok) return;
    const done = await copyText(guide.text || '');
    if (done) {
      flashCopied(copyAll);
      showToast(copySuccessMessage('爱快填写项'), 'success');
    } else {
      showToast(copyFailureMessage('爱快填写项', '已弹出手动复制窗口'), 'error');
      showTextDialog('爱快填写项（全选后 Ctrl+C / ⌘C 复制）', guide.text || '');
    }
  });
  box.querySelectorAll('[data-copy-ref]').forEach((btn) => btn.addEventListener('click', async () => {
    const text = ikuaiCopyValues.get(btn.dataset.copyRef || '');
    if (text === undefined) return;
    const label = btn.dataset.copyLabel || '该字段';
    const ok = await copyText(text);
    if (ok) {
      flashCopied(btn);
      showToast(copySuccessMessage(label), 'success');
    } else {
      showToast(copyFailureMessage(label), 'error');
    }
  }));
  const fixBtn = box.querySelector('#ikuai-guide-fix');
  if (fixBtn) fixBtn.addEventListener('click', () => applyIKuaiGuideFix(username));
}

async function loadIKuaiGuide(username) {
  const box = $('#ikuai-guide-body');
  if (!box || !username) return;
  ikuaiGuideState = { username, guide: null };
  resetIKuaiCopyValues();
  try {
    const guide = await api('/api/users/' + encodeURIComponent(username) + '/ikuai-openvpn');
    // 抽屉可能已关闭或切到别的用户：丢弃过期响应，别把旧数据画进新抽屉。
    if (!document.body.contains(box) || !S.drawer || S.drawer.username !== username) return;
    ikuaiGuideState = { username, guide };
    box.className = '';
    box.innerHTML = ikuaiGuideHtml(guide);
    wireIKuaiGuide(box, username);
  } catch (e) {
    if (!document.body.contains(box)) return;
    box.className = 'subtle';
    box.textContent = '爱快填写向导加载失败：' + e.message;
  }
}

async function applyIKuaiGuideFix(username) {
  const guide = ikuaiGuideState.guide;
  const fix = guide && guide.compat && guide.compat.fix;
  if (!fix || ikuaiGuideState.username !== username) return;
  const ok = await confirmDialog('改为「仅客户端证书」？', '保存高级配置会重写 OpenVPN 配置并重启 OpenVPN 服务，当前所有 OpenVPN 连接会短暂中断后自动重连。旧客户端无需改配置（静态密钥模式本来就不发账号密码）。', '保存并重启');
  if (!ok) return;
  try {
    await api('/api/services/openvpn/fix-cert-only', { method: 'POST' });
    showToast('已改为仅客户端证书，OpenVPN 已重启', 'success');
    try { await loadData(); } catch (_) {}
    if (S.drawer && S.drawer.username === username) {
      if (S.drawerDirty) showToast('抽屉里有未保存的更改，向导未自动刷新', 'info');
      else renderDrawer();
    }
  } catch (e) {
    showToast(e.message, 'error');
  }
}

export {
  ikuaiGuideState,
  ikuaiCompatClass,
  ikuaiRowHtml,
  ikuaiGuideHtml,
  wireIKuaiGuide,
  loadIKuaiGuide,
  applyIKuaiGuideFix,
};
