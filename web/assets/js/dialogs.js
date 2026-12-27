import { S, $, showToast, flashCopied, copySuccessMessage, copyFailureMessage, copyWithFeedback, unwrapData, responseError, showLogin, api, apiText, loadData } from './core.js';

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

// 复制接入信息弹窗：所有用户（单服务或多服务）点「复制」都走这里。
// 每种协议一个分组：主按钮复制整项文本；OpenVPN 额外提供单项字段复制；
// WireGuard 额外提供「显示二维码」（关闭本弹窗并打开二维码弹窗，二维码自动加载）。
const AUTH_COPY_TOAST_LABELS = {
  openvpn: 'OpenVPN 接入信息',
  l2tp: 'L2TP/IPsec 连接信息',
  wireguard: 'WireGuard 配置',
};
const AUTH_COPY_PROTOCOL_SHORT = {
  openvpn: 'OpenVPN',
  l2tp: 'L2TP/IPsec',
  wireguard: 'WireGuard',
};

function authCopyDialog(items, onPick, options = {}) {
  const username = options && options.username ? String(options.username) : '';
  return new Promise((resolve) => {
    const dialog = document.createElement('dialog');
    dialog.className = 'dialog auth-copy-dialog';
    const form = document.createElement('form');
    form.method = 'dialog';
    const h2 = document.createElement('h2');
    h2.textContent = '复制接入信息';
    form.appendChild(h2);
    const sub = document.createElement('p');
    sub.className = 'subtle auth-copy-sub';
    sub.textContent = '点击下方按钮即可复制，可连续复制多项。';
    form.appendChild(sub);
    const list = document.createElement('div');
    list.className = 'auth-copy-list';
    const wireCopy = (btn, pick) => {
      btn.addEventListener('click', async () => {
        const ok = await onPick(pick);
        if (ok) flashCopied(btn);
      });
    };
    items.forEach((it) => {
      const group = document.createElement('div');
      group.className = 'auth-copy-group';
      if (it.protocol) group.dataset.protocol = it.protocol;
      const main = document.createElement('button');
      main.type = 'button';
      main.className = 'auth-copy-item';
      main.textContent = it.label;
      wireCopy(main, {
        label: it.label,
        text: it.text,
        hint: it.hint || '',
        toastLabel: AUTH_COPY_TOAST_LABELS[it.protocol] || it.label,
      });
      group.appendChild(main);
      const fields = it.fields || [];
      if (fields.length) {
        const caption = document.createElement('div');
        caption.className = 'subtle auth-copy-caption';
        const shortName = AUTH_COPY_PROTOCOL_SHORT[it.protocol] || '';
        caption.textContent = (shortName ? shortName + ' ' : '') + '单项复制（点一下直接复制，可连续复制）：';
        group.appendChild(caption);
        const row = document.createElement('div');
        row.className = 'auth-copy-fields';
        fields.forEach((f) => {
          const btn = document.createElement('button');
          btn.type = 'button';
          btn.textContent = f.label;
          btn.title = '复制' + f.label;
          wireCopy(btn, { label: f.label, text: f.value, toastLabel: f.label });
          row.appendChild(btn);
        });
        group.appendChild(row);
      }
      if (it.protocol === 'wireguard' && username) {
        const caption = document.createElement('div');
        caption.className = 'subtle auth-copy-caption';
        const shortName = AUTH_COPY_PROTOCOL_SHORT.wireguard;
        caption.textContent = shortName + ' 扫码导入（用手机 WireGuard 客户端扫描二维码）：';
        group.appendChild(caption);
        const row = document.createElement('div');
        row.className = 'auth-copy-fields auth-copy-qr-row';
        const qrBtn = document.createElement('button');
        qrBtn.type = 'button';
        qrBtn.className = 'auth-copy-qr-btn';
        qrBtn.textContent = '显示二维码';
        qrBtn.addEventListener('click', () => {
          dialog.close();
          openWireGuardQRDialog(username);
        });
        row.appendChild(qrBtn);
        group.appendChild(row);
      }
      list.appendChild(group);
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

// WireGuard 配置弹窗：支持复制配置文本与按需显示二维码。二维码由服务端按当前
// 配置文本实时生成，图片地址只包含用户名；私钥/预共享密钥仅存在于服务端响应
// 与画布中，关闭弹窗即清空 img.src，避免敏感配置留在 DOM 里。
let wgQRUser = '';
let wgQRVisible = false;

function clearWGQRImage() {
  const img = $('#wg-qr-image');
  if (img) {
    img.onload = null;
    img.onerror = null;
    img.hidden = true;
    img.removeAttribute('src');
  }
  const loading = $('#wg-qr-loading');
  if (loading) {
    loading.hidden = true;
    loading.textContent = '正在生成二维码…';
  }
}

function syncWGQRToggle() {
  const frame = $('#wg-qr-frame');
  if (frame) frame.hidden = !wgQRVisible;
  const toggle = $('#wg-qr-toggle');
  if (toggle) {
    toggle.textContent = wgQRVisible ? '收起二维码' : '显示二维码';
    toggle.setAttribute('aria-expanded', wgQRVisible ? 'true' : 'false');
  }
}

function hideWireGuardQR() {
  wgQRVisible = false;
  clearWGQRImage();
  const err = $('#wg-qr-error');
  if (err) err.textContent = '';
  syncWGQRToggle();
}

function showWireGuardQR() {
  const img = $('#wg-qr-image');
  if (!wgQRUser || !img) return;
  wgQRVisible = true;
  clearWGQRImage();
  const loading = $('#wg-qr-loading');
  const err = $('#wg-qr-error');
  if (err) err.textContent = '';
  if (loading) {
    loading.hidden = false;
    loading.textContent = '正在生成二维码…';
  }
  syncWGQRToggle();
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
  img.src = '/api/users/' + encodeURIComponent(wgQRUser) + '/wireguard-qr.svg';
}

function toggleWireGuardQR() {
  if (wgQRVisible) hideWireGuardQR();
  else showWireGuardQR();
}

function openWireGuardConfigDialog(username) {
  const dialog = $('#wg-qr-dialog');
  const img = $('#wg-qr-image');
  if (!dialog || !img || !username) return;
  $('#account-menu').hidden = true;
  wgQRUser = username;
  const userLabel = $('#wg-qr-user');
  if (userLabel) userLabel.textContent = wgQRUser;
  hideWireGuardQR();
  if (!dialog.open) dialog.showModal();
  setTimeout(() => $('#wg-qr-close')?.focus(), 20);
}

function openWireGuardQRDialog(username) {
  openWireGuardConfigDialog(username);
  if (wgQRUser) showWireGuardQR();
}

async function copyWireGuardQRConfig() {
  if (!wgQRUser) return;
  const btn = $('#wg-qr-copy');
  const err = $('#wg-qr-error');
  if (err) err.textContent = '';
  if (btn) btn.disabled = true;
  let text = '';
  try {
    text = await apiText('/api/users/' + encodeURIComponent(wgQRUser) + '/wireguard');
  } catch (e) {
    if (err) err.textContent = e.message;
    showToast(e.message, 'error');
    return;
  } finally {
    if (btn) btn.disabled = false;
  }
  if (!text.trim()) {
    if (err) err.textContent = 'WireGuard 配置为空';
    showToast(copyFailureMessage('WireGuard 配置', '配置为空'), 'error');
    return;
  }
  await copyWithFeedback(btn, text, {
    label: 'WireGuard 配置',
    onFail: () => {
      showToast(copyFailureMessage('WireGuard 配置', '已弹出手动复制窗口'), 'error');
      showTextDialog('WireGuard 配置（全选后 Ctrl+C / ⌘C 复制）', text);
    },
  });
}

function resetWireGuardQRDialog() {
  wgQRUser = '';
  hideWireGuardQR();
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

// 备份导入：文件对象只保存在内存，不进 DOM 属性；关闭弹窗或成功后清空引用与密码框。
let backupImportFile = null;
let backupImportBusy = false;

function formatBackupSize(bytes) {
  if (!Number.isFinite(bytes) || bytes < 0) return '—';
  if (bytes < 1024) return bytes + ' B';
  if (bytes < 1024 * 1024) return (bytes / 1024).toFixed(1) + ' KB';
  return (bytes / 1024 / 1024).toFixed(1) + ' MB';
}

function setBackupImportBusy(busy) {
  backupImportBusy = busy;
  const submit = $('#backup-import-submit');
  const cancel = $('#backup-import-cancel');
  if (submit) {
    submit.disabled = busy;
    submit.textContent = busy ? '正在导入…' : '导入并重启';
  }
  if (cancel) cancel.disabled = busy;
}

function openBackupImportDialog(file) {
  const dialog = $('#backup-import-dialog');
  if (!dialog || !file) return;
  $('#account-menu').hidden = true;
  backupImportFile = file;
  const form = $('#backup-import-form');
  if (form) { form.reset(); delete form.dataset.dirty; }
  const nameInput = $('#backup-import-filename');
  if (nameInput) nameInput.value = file.name || 'backup.zip';
  const meta = $('#backup-import-meta');
  if (meta) meta.textContent = `文件大小 ${formatBackupSize(file.size)} · 导入完成后面板会重启并要求重新登录`;
  const pw = $('#backup-import-password');
  if (pw) pw.value = '';
  const err = $('#backup-import-error');
  if (err) err.textContent = '';
  setBackupImportBusy(false);
  if (!dialog.open) dialog.showModal();
  setTimeout(() => { if (pw) pw.focus(); }, 20);
}

function resetBackupImportDialog() {
  backupImportFile = null;
  setBackupImportBusy(false);
  const dialog = $('#backup-import-dialog');
  if (dialog && dialog.open) dialog.close();
  const form = $('#backup-import-form');
  if (form) { form.reset(); delete form.dataset.dirty; }
  const pw = $('#backup-import-password');
  if (pw) pw.value = '';
  const nameInput = $('#backup-import-filename');
  if (nameInput) nameInput.value = '';
  const meta = $('#backup-import-meta');
  if (meta) meta.textContent = '';
  const err = $('#backup-import-error');
  if (err) err.textContent = '';
}

async function waitForPanelRestartThenLogin() {
  let sawDown = false;
  for (let i = 0; i < 90; i++) {
    await new Promise((resolve) => setTimeout(resolve, 1000));
    let res;
    try {
      res = await fetch('/api/me?_=' + Date.now(), { credentials: 'same-origin', cache: 'no-store' });
    } catch (_) {
      sawDown = true;
      continue;
    }
    if (res.status === 401) {
      showLogin();
      showToast('面板已重启，请使用备份中的管理员账号重新登录', 'success');
      return;
    }
    if (sawDown && res.ok) { location.reload(); return; }
    if (sawDown && res.status === 404) {
      showLogin();
      showToast('面板已重启；若安全入口或端口已变更，请改用备份中的访问地址登录', 'success');
      return;
    }
  }
  showLogin();
  showToast('面板重启超时，请刷新页面并使用备份中的管理员账号登录', 'error');
}

async function submitBackupImport(ev) {
  ev.preventDefault();
  if (backupImportBusy) return;
  const err = $('#backup-import-error');
  const pwInput = $('#backup-import-password');
  if (err) err.textContent = '';
  if (!backupImportFile) {
    if (err) err.textContent = '请重新选择备份文件';
    return;
  }
  const password = pwInput ? pwInput.value : '';
  if (!password) {
    if (err) err.textContent = '请输入当前管理员密码';
    if (pwInput) pwInput.focus();
    return;
  }
  setBackupImportBusy(true);
  let result = null;
  try {
    const body = new FormData();
    body.append('file', backupImportFile, backupImportFile.name || 'backup.zip');
    body.append('password', password);
    const headers = {};
    if (S.csrf) headers['X-CSRF-Token'] = S.csrf;
    let res;
    try {
      res = await fetch('/api/backup/import', {
        method: 'POST',
        credentials: 'same-origin',
        cache: 'no-store',
        headers,
        body,
      });
    } catch (_) {
      throw new Error('无法连接面板，请确认网络与访问地址后重试');
    }
    const text = await res.text();
    let data = null;
    if (text) { try { data = JSON.parse(text); } catch (_) { data = { error: text }; } }
    if (res.status === 401) {
      backupImportBusy = false;
      showLogin();
      return;
    }
    if (!res.ok) throw responseError(data, '导入失败 (' + res.status + ')');
    result = unwrapData(data) || {};
  } catch (e) {
    setBackupImportBusy(false);
    if (err) err.textContent = (e && e.message) || '导入失败';
    if (e && e.code === 'auth.wrong_password' && pwInput) {
      pwInput.focus();
      pwInput.select();
    }
    return;
  }
  setBackupImportBusy(false);
  if (pwInput) pwInput.value = '';
  backupImportFile = null;
  const dialog = $('#backup-import-dialog');
  if (dialog && dialog.open) dialog.close();
  else resetBackupImportDialog();
  showToast(result.message || '备份已导入', 'success');
  if (result.restarting) await waitForPanelRestartThenLogin();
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

// 管理员单次登录令牌：明文只显示在当前 readonly input 的 value 中，
// 不写 data-* 属性、不持久化；关闭弹窗或重置时立即清空。
let loginTokenBusy = false;
let loginTokenSeq = 0;

function setLoginTokenStep(showResult) {
  const passwordStep = $('#login-token-password-step');
  const resultStep = $('#login-token-result-step');
  if (passwordStep) passwordStep.hidden = showResult;
  if (resultStep) resultStep.hidden = !showResult;
  const title = $('#login-token-dialog-title');
  if (title) title.textContent = showResult ? '单次登录令牌' : '生成单次登录令牌';
  const submit = $('#login-token-submit');
  if (submit) submit.textContent = showResult ? '完成' : '生成令牌';
  const cancel = $('#login-token-cancel');
  if (cancel) cancel.hidden = showResult;
}

function resetLoginTokenDialog() {
  loginTokenBusy = false;
  loginTokenSeq += 1;
  const form = $('#login-token-form');
  if (form) { form.reset(); delete form.dataset.dirty; }
  const pw = $('#login-token-password');
  if (pw) pw.value = '';
  const valueInput = $('#login-token-value');
  if (valueInput) valueInput.value = '';
  const expiry = $('#login-token-expiry');
  if (expiry) expiry.textContent = '';
  const err = $('#login-token-error');
  if (err) err.textContent = '';
  setLoginTokenStep(false);
  const submit = $('#login-token-submit');
  if (submit) submit.disabled = false;
  const cancel = $('#login-token-cancel');
  if (cancel) cancel.hidden = false;
}

function openLoginTokenDialog() {
  const dialog = $('#login-token-dialog');
  if (!dialog) return;
  $('#account-menu').hidden = true;
  resetLoginTokenDialog();
  if (!dialog.open) dialog.showModal();
  setTimeout(() => { const pw = $('#login-token-password'); if (pw) pw.focus(); }, 20);
}

async function submitLoginTokenForm(ev) {
  ev.preventDefault();
  const dialog = $('#login-token-dialog');
  if (!dialog) return;
  const resultStep = $('#login-token-result-step');
  if (resultStep && !resultStep.hidden) { dialog.close(); return; }
  if (loginTokenBusy) return;
  const err = $('#login-token-error');
  const pwInput = $('#login-token-password');
  if (err) err.textContent = '';
  const password = pwInput ? pwInput.value : '';
  if (!password) {
    if (err) err.textContent = '请输入当前管理员密码';
    if (pwInput) pwInput.focus();
    return;
  }
  const btn = $('#login-token-submit');
  const seq = ++loginTokenSeq;
  loginTokenBusy = true;
  if (btn) { btn.disabled = true; btn.textContent = '生成中…'; }
  let res;
  try {
    res = await api('/api/auth/login-token', { method: 'POST', body: JSON.stringify({ password }) });
  } catch (e) {
    if (seq !== loginTokenSeq) return;
    loginTokenBusy = false;
    if (err) err.textContent = (e && e.message) || '生成令牌失败';
    if (btn) { btn.disabled = false; btn.textContent = '生成令牌'; }
    if (e && e.code === 'auth.wrong_password' && pwInput) {
      pwInput.focus();
      pwInput.select();
    }
    return;
  }
  if (seq !== loginTokenSeq) return;
  loginTokenBusy = false;
  const token = res && typeof res.token === 'string' ? res.token : '';
  if (!token) {
    if (err) err.textContent = '服务端未返回单次登录令牌';
    if (btn) { btn.disabled = false; btn.textContent = '生成令牌'; }
    return;
  }
  if (pwInput) pwInput.value = '';
  const tokenInput = $('#login-token-value');
  if (tokenInput) tokenInput.value = token;
  const expiry = $('#login-token-expiry');
  if (expiry) {
    const ttl = Number(res.ttl_seconds) > 0 ? Number(res.ttl_seconds) : 300;
    const minutes = Math.max(1, Math.round(ttl / 60));
    let until = '';
    const exp = new Date(res.expires_at);
    if (!Number.isNaN(exp.getTime())) until = '，有效期至 ' + exp.toLocaleTimeString('zh-CN', { hour12: false });
    expiry.textContent = `仅可使用一次，${minutes} 分钟内有效${until}；关闭弹窗后无法再次查看。`;
  }
  setLoginTokenStep(true);
  if (btn) { btn.disabled = false; btn.textContent = '完成'; }
  if (tokenInput) setTimeout(() => { tokenInput.focus(); tokenInput.select(); }, 20);
}

async function copyLoginToken() {
  const input = $('#login-token-value');
  const token = input ? input.value : '';
  if (!token) { showToast('没有可复制的单次登录令牌', 'error'); return; }
  await copyWithFeedback($('#login-token-copy'), token, { label: '单次登录令牌' });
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
  openWireGuardConfigDialog,
  openWireGuardQRDialog,
  toggleWireGuardQR,
  copyWireGuardQRConfig,
  resetWireGuardQRDialog,
  openTOTPDialog,
  resetTOTPDialog,
  submitTOTPForm,
  openLoginTokenDialog,
  resetLoginTokenDialog,
  submitLoginTokenForm,
  copyLoginToken,
  openBackupImportDialog,
  resetBackupImportDialog,
  submitBackupImport,
};
