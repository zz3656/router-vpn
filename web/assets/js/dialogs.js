import { S, $, showToast, copyText, api, apiText, loadData } from './core.js';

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

function openUsernameDialog() {
  $('#account-menu').hidden = true;
  const form = $('#username-form');
  form.reset();
  delete form.dataset.dirty;
  $('#username-error').textContent = '';
  $('#username-dialog').showModal();
  setTimeout(() => $('#admin-new-username').focus(), 20);
}

async function submitUsername(ev) {
  ev.preventDefault();
  const username = $('#admin-new-username').value.trim();
  const password = $('#username-password').value;
  const err = $('#username-error');
  err.textContent = '';
  const submit = $('#username-submit');
  if (submit) submit.disabled = true;
  try {
    const data = await api('/api/auth/username', { method: 'POST', body: JSON.stringify({ username, password }) });
    delete $('#username-form').dataset.dirty;
    S.user = (data && data.user) || username;
    const accountName = $('#account-name');
    if (accountName) accountName.textContent = S.user;
    const avatar = $('#avatar');
    if (avatar) avatar.textContent = (S.user || 'A').slice(0, 1).toUpperCase();
    const shown = $('#settings-admin-user');
    if (shown) shown.textContent = S.user;
    $('#username-dialog').close();
    showToast('管理员用户名已更新，下次登录请使用新用户名', 'success');
  } catch (e) {
    err.textContent = e.message;
    if (e.code === 'auth.wrong_password') {
      const pw = $('#username-password');
      if (pw) { pw.focus(); pw.select(); }
    }
  } finally {
    if (submit) submit.disabled = false;
  }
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

// WireGuard 配置二维码：二维码由服务端按当前配置文本实时生成，
// 图片地址只包含用户名；私钥/预共享密钥仅存在于服务端响应与画布中，
// 关闭弹窗即清空 img.src，避免敏感配置留在 DOM 里。
let wgQRUser = '';

function setWGQRLoading() {
  const img = $('#wg-qr-image');
  const loading = $('#wg-qr-loading');
  const err = $('#wg-qr-error');
  if (err) err.textContent = '';
  if (img) {
    img.onload = null;
    img.onerror = null;
    img.hidden = true;
    img.removeAttribute('src');
  }
  if (loading) {
    loading.hidden = false;
    loading.textContent = '正在生成二维码…';
  }
}

function openWireGuardQRDialog(username) {
  const dialog = $('#wg-qr-dialog');
  const img = $('#wg-qr-image');
  if (!dialog || !img || !username) return;
  $('#account-menu').hidden = true;
  wgQRUser = username;
  setWGQRLoading();
  const userLabel = $('#wg-qr-user');
  if (userLabel) userLabel.textContent = wgQRUser;
  const loading = $('#wg-qr-loading');
  const err = $('#wg-qr-error');
  img.onload = () => {
    img.hidden = false;
    if (loading) loading.hidden = true;
  };
  img.onerror = () => {
    img.hidden = true;
    if (loading) {
      loading.hidden = false;
      loading.textContent = '二维码生成失败';
    }
    if (err) err.textContent = '无法生成二维码，请改用下载配置或复制配置文本。';
  };
  if (!dialog.open) dialog.showModal();
  img.src = '/api/users/' + encodeURIComponent(wgQRUser) + '/wireguard-qr.svg';
  setTimeout(() => $('#wg-qr-close')?.focus(), 20);
}

async function copyWireGuardQRConfig() {
  if (!wgQRUser) return;
  const btn = $('#wg-qr-copy');
  const err = $('#wg-qr-error');
  if (err) err.textContent = '';
  if (btn) btn.disabled = true;
  try {
    const text = await apiText('/api/users/' + encodeURIComponent(wgQRUser) + '/wireguard');
    if (!text.trim()) {
      if (err) err.textContent = 'WireGuard 配置为空';
      return;
    }
    const ok = await copyText(text);
    showToast(ok ? 'WireGuard 配置已复制' : '复制失败，请下载配置文件', ok ? 'success' : 'error');
  } catch (e) {
    if (err) err.textContent = e.message;
    showToast(e.message, 'error');
  } finally {
    if (btn) btn.disabled = false;
  }
}

function resetWireGuardQRDialog() {
  wgQRUser = '';
  setWGQRLoading();
  const userLabel = $('#wg-qr-user');
  if (userLabel) userLabel.textContent = '';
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

// 管理员两步验证（TOTP）弹窗：未开启时走「密码 → 生成密钥 → 验证码确认」，
// 已开启时输入「当前密码 + 验证码」关闭。pending 密钥只保存在服务端内存，
// 这里仅在当前弹窗内展示 secret / otpauth 链接，关闭弹窗即清空。
const normalizeTOTPCode = (value) => String(value || '').replace(/[\s-]/g, '');
const isTOTPCode = (code) => /^\d{6}$/.test(code);
let totpFlow = { mode: '', secret: '', uri: '' };

function setTOTPStep(step) {
  const passwordStep = $('#totp-password-step');
  const enableStep = $('#totp-enable-step');
  const disableStep = $('#totp-disable-step');
  if (passwordStep) passwordStep.hidden = step !== 'setup';
  if (enableStep) enableStep.hidden = step !== 'enable';
  if (disableStep) disableStep.hidden = step !== 'disable';
}

function openTOTPDialog() {
  $('#account-menu').hidden = true;
  const form = $('#totp-form');
  form.reset();
  delete form.dataset.dirty;
  $('#totp-error').textContent = '';
  const secretInput = $('#totp-secret');
  const uriInput = $('#totp-uri');
  if (secretInput) secretInput.value = '';
  if (uriInput) uriInput.value = '';
  const enabled = !!(S.status && S.status.totp_enabled);
  totpFlow = { mode: enabled ? 'disable' : 'setup', secret: '', uri: '' };
  $('#totp-dialog-title').textContent = enabled ? '关闭管理员两步验证' : '开启管理员两步验证';
  $('#totp-submit').textContent = enabled ? '关闭两步验证' : '下一步';
  setTOTPStep(enabled ? 'disable' : 'setup');
  $('#totp-dialog').showModal();
  setTimeout(() => $(enabled ? '#totp-disable-password' : '#totp-password').focus(), 20);
}

function resetTOTPDialog() {
  const form = $('#totp-form');
  if (form) { form.reset(); delete form.dataset.dirty; }
  const err = $('#totp-error');
  if (err) err.textContent = '';
  const secretInput = $('#totp-secret');
  const uriInput = $('#totp-uri');
  if (secretInput) secretInput.value = '';
  if (uriInput) uriInput.value = '';
  totpFlow = { mode: '', secret: '', uri: '' };
  setTOTPStep('setup');
  $('#totp-dialog-title').textContent = '管理员两步验证';
  const btn = $('#totp-submit');
  if (btn) { btn.disabled = false; btn.textContent = '下一步'; }
}

function restartTOTPSetup(message) {
  totpFlow = { mode: 'setup', secret: '', uri: '' };
  const ids = ['totp-secret', 'totp-uri', 'totp-password', 'totp-code'];
  ids.forEach((id) => { const el = $('#' + id); if (el) el.value = ''; });
  $('#totp-dialog-title').textContent = '开启管理员两步验证';
  const btn = $('#totp-submit');
  if (btn) { btn.disabled = false; btn.textContent = '下一步'; }
  setTOTPStep('setup');
  const err = $('#totp-error');
  if (err) err.textContent = message || '';
  const pw = $('#totp-password');
  if (pw) pw.focus();
}

async function submitTOTPForm(ev) {
  ev.preventDefault();
  const err = $('#totp-error');
  if (err) err.textContent = '';
  const btn = $('#totp-submit');
  if (totpFlow.mode === 'setup') {
    const password = $('#totp-password').value;
    if (!password) { if (err) err.textContent = '请输入当前密码'; $('#totp-password').focus(); return; }
    if (btn) { btn.disabled = true; btn.textContent = '验证中…'; }
    try {
      const res = await api('/api/auth/totp/setup', { method: 'POST', body: JSON.stringify({ password }) });
      totpFlow = { mode: 'enable', secret: String((res && res.secret) || ''), uri: String((res && res.otpauth_uri) || '') };
      $('#totp-secret').value = totpFlow.secret;
      $('#totp-uri').value = totpFlow.uri;
      $('#totp-code').value = '';
      $('#totp-dialog-title').textContent = '完成两步验证绑定';
      setTOTPStep('enable');
      if (btn) { btn.disabled = false; btn.textContent = '确认开启'; }
      $('#totp-code').focus();
    } catch (e) {
      if (err) err.textContent = e.message;
      if (btn) { btn.disabled = false; btn.textContent = '下一步'; }
    }
    return;
  }
  if (totpFlow.mode === 'enable') {
    const code = normalizeTOTPCode($('#totp-code').value);
    if (!isTOTPCode(code)) { if (err) err.textContent = '请输入 6 位数字验证码'; $('#totp-code').focus(); $('#totp-code').select(); return; }
    if (btn) { btn.disabled = true; btn.textContent = '保存中…'; }
    try {
      await api('/api/auth/totp/enable', { method: 'POST', body: JSON.stringify({ code }) });
      delete $('#totp-form').dataset.dirty;
      $('#totp-dialog').close();
      showToast('管理员两步验证已开启', 'success');
      await loadData();
    } catch (e) {
      if (e.code === 'auth.totp_setup_expired' || e.code === 'auth.totp_setup_failed') {
        restartTOTPSetup(e.message);
        return;
      }
      if (e.code === 'auth.totp_already_enabled') {
        $('#totp-dialog').close();
        showToast(e.message, 'error');
        await loadData().catch(() => {});
        return;
      }
      if (err) err.textContent = e.message;
      if (btn) { btn.disabled = false; btn.textContent = '确认开启'; }
      if (e.code === 'auth.invalid_totp') { $('#totp-code').focus(); $('#totp-code').select(); }
    }
    return;
  }
  if (totpFlow.mode === 'disable') {
    const password = $('#totp-disable-password').value;
    const code = normalizeTOTPCode($('#totp-disable-code').value);
    if (!password) { if (err) err.textContent = '请输入当前密码'; $('#totp-disable-password').focus(); return; }
    if (!isTOTPCode(code)) { if (err) err.textContent = '请输入 6 位数字验证码'; $('#totp-disable-code').focus(); $('#totp-disable-code').select(); return; }
    if (btn) { btn.disabled = true; btn.textContent = '关闭中…'; }
    try {
      await api('/api/auth/totp/disable', { method: 'POST', body: JSON.stringify({ password, code }) });
      delete $('#totp-form').dataset.dirty;
      $('#totp-dialog').close();
      showToast('管理员两步验证已关闭', 'success');
      await loadData();
    } catch (e) {
      if (e.code === 'auth.totp_not_enabled') {
        $('#totp-dialog').close();
        showToast(e.message, 'error');
        await loadData().catch(() => {});
        return;
      }
      if (err) err.textContent = e.message;
      if (btn) { btn.disabled = false; btn.textContent = '关闭两步验证'; }
      if (e.code === 'auth.invalid_totp') { $('#totp-disable-code').focus(); $('#totp-disable-code').select(); }
      if (e.code === 'auth.wrong_password') { $('#totp-disable-password').focus(); $('#totp-disable-password').select(); }
    }
  }
}

export {
  chooseDialog,
  showTextDialog,
  authCopyDialog,
  confirmDialog,
  openUsernameDialog,
  submitUsername,
  openPasswordDialog,
  submitPassword,
  openWireGuardQRDialog,
  copyWireGuardQRConfig,
  resetWireGuardQRDialog,
  openTOTPDialog,
  resetTOTPDialog,
  submitTOTPForm,
};
