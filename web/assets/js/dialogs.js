import { S, $, showToast, api } from './core.js';

function chooseDialog(title, options) {
  return new Promise((resolve) => {
    const dialog = document.createElement('dialog');
    dialog.className = 'dialog';
    const form = document.createElement('form');
    form.method = 'dialog';
    const h2 = document.createElement('h2');
    h2.textContent = title;
    form.appendChild(h2);
    const actions = document.createElement('div');
    actions.className = 'dialog-actions choose-actions';
    options.forEach((opt) => {
      const btn = document.createElement('button');
      btn.type = 'button';
      btn.textContent = opt.label;
      btn.addEventListener('click', () => { dialog.close(); resolve(opt.value); });
      actions.appendChild(btn);
    });
    const cancel = document.createElement('button');
    cancel.type = 'button';
    cancel.className = 'choose-cancel';
    cancel.textContent = '取消';
    cancel.addEventListener('click', () => { dialog.close(); resolve(null); });
    actions.appendChild(cancel);
    form.appendChild(actions);
    dialog.appendChild(form);
    dialog.addEventListener('close', () => { dialog.remove(); resolve(null); });
    document.body.appendChild(dialog);
    dialog.showModal();
  });
}

// Fallback when the clipboard is unavailable (non-secure http origin or
// blocked): show the text in a pre-selected textarea for manual copy.
function showTextDialog(title, text) {
  const dialog = document.createElement('dialog');
  dialog.className = 'dialog';
  dialog.style.width = 'min(720px, calc(100vw - 32px))';
  const form = document.createElement('form');
  form.method = 'dialog';
  const h2 = document.createElement('h2');
  h2.textContent = title;
  form.appendChild(h2);
  const area = document.createElement('textarea');
  area.value = text;
  area.readOnly = true;
  area.rows = 14;
  area.style.width = '100%';
  area.style.fontFamily = 'var(--font-mono, monospace)';
  area.style.fontSize = '12px';
  form.appendChild(area);
  const actions = document.createElement('div');
  actions.className = 'dialog-actions';
  const close = document.createElement('button');
  close.type = 'button';
  close.textContent = '关闭';
  close.addEventListener('click', () => dialog.close());
  actions.appendChild(close);
  form.appendChild(actions);
  dialog.appendChild(form);
  dialog.addEventListener('close', () => dialog.remove());
  document.body.appendChild(dialog);
  dialog.showModal();
  area.focus();
  area.select();
}

function authCopyDialog(items, onPick) {
  return new Promise((resolve) => {
    const dialog = document.createElement('dialog');
    dialog.className = 'dialog auth-copy-dialog';
    const form = document.createElement('form');
    form.method = 'dialog';
    const h2 = document.createElement('h2');
    h2.textContent = '复制哪种接入信息？';
    form.appendChild(h2);
    const list = document.createElement('div');
    list.className = 'auth-copy-list';
    const wireCopy = (btn, originalLabel, pick) => {
      let timer = null;
      btn.addEventListener('click', async () => {
        const ok = await onPick(pick);
        if (!ok) return;
        btn.classList.add('is-copied');
        btn.textContent = originalLabel + ' ✓';
        if (timer) clearTimeout(timer);
        timer = setTimeout(() => { btn.classList.remove('is-copied'); btn.textContent = originalLabel; }, 1200);
      });
    };
    const addButton = (label, cls, pick) => {
      const btn = document.createElement('button');
      btn.type = 'button';
      btn.className = cls || '';
      btn.textContent = label;
      wireCopy(btn, label, pick);
      list.appendChild(btn);
      return btn;
    };
    const openvpn = items.find((i) => i.protocol === 'openvpn') || null;
    if (openvpn) {
      addButton(openvpn.label, 'auth-copy-item', { label: openvpn.label, text: openvpn.text, hint: openvpn.hint });
      const fields = openvpn.fields || [];
      if (fields.length) {
        const caption = document.createElement('div');
        caption.className = 'subtle auth-copy-caption';
        caption.textContent = '也可以只复制单项（点一下直接复制，可连续复制）：';
        list.appendChild(caption);
        const row = document.createElement('div');
        row.className = 'auth-copy-fields';
        fields.forEach((f) => {
          const btn = document.createElement('button');
          btn.type = 'button';
          btn.textContent = f.label;
          btn.title = '复制' + f.label;
          wireCopy(btn, f.label, { label: f.label, text: f.value });
          row.appendChild(btn);
        });
        list.appendChild(row);
      }
    }
    items.filter((i) => i !== openvpn).forEach((it) => {
      addButton(it.label, 'auth-copy-item', { label: it.label, text: it.text, hint: it.hint });
    });
    form.appendChild(list);
    const actions = document.createElement('div');
    actions.className = 'dialog-actions';
    const cancel = document.createElement('button');
    cancel.type = 'button';
    cancel.className = 'choose-cancel';
    cancel.textContent = '关闭';
    cancel.addEventListener('click', () => dialog.close());
    actions.appendChild(cancel);
    form.appendChild(actions);
    dialog.appendChild(form);
    dialog.addEventListener('click', (ev) => { if (ev.target === dialog) dialog.close(); });
    dialog.addEventListener('close', () => { dialog.remove(); resolve(); });
    document.body.appendChild(dialog);
    dialog.showModal();
  });
}

function confirmDialog(title, message, confirmLabel = '确认') {
  return new Promise((resolve) => {
    S.confirmResolve = resolve;
    $('#confirm-title').textContent = title;
    $('#confirm-message').textContent = message;
    $('#confirm-ok').textContent = confirmLabel;
    $('#confirm-dialog').showModal();
  });
}

function openPasswordDialog() {
  $('#account-menu').hidden = true;
  const form = $('#password-form');
  form.reset();
  delete form.dataset.dirty;
  $('#password-error').textContent = '';
  $('#password-dialog').showModal();
  setTimeout(() => $('#old-password').focus(), 20);
}

async function submitPassword(ev) {
  ev.preventDefault();
  const oldPassword = $('#old-password').value;
  const newPassword = $('#new-password').value;
  const confirmed = $('#confirm-password').value;
  const err = $('#password-error');
  err.textContent = '';
  if (newPassword !== confirmed) { err.textContent = '两次新密码不一致'; return; }
  try {
    await api('/api/auth/password', { method: 'POST', body: JSON.stringify({ old_password: oldPassword, new_password: newPassword }) });
    delete $('#password-form').dataset.dirty;
    $('#password-dialog').close();
    showToast('管理员密码已更新', 'success');
  } catch (e) {
    err.textContent = e.message;
  }
}

export {
  chooseDialog,
  showTextDialog,
  authCopyDialog,
  confirmDialog,
  openPasswordDialog,
  submitPassword,
};
