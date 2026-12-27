import { S, pageMeta, $, showToast, copyText, authRequest, showApp, loadVersion, boot, loadData, refreshUpdateStatus, refreshOverviewData, initRefreshControls, render, dismissProblems, toggleProblems } from './core.js';
import { renderHistoryGrid, drawHistoryCharts, loadHistoryRange, openHistoryDialog, readTheme, applyTheme, cycleTheme, refreshSystem, drawDashboardCharts, hideChartTips, updateChartTip, syncDashboardUI } from './dashboard.js';
import { syncUserRows, syncUserSelectionUI, syncEventRows, generateRandomPort } from './views.js';
import { openRuleDrawer, deleteBillingRule } from './views-billing.js';
import { openServiceAdvanced } from './views-services.js';
import { openDrawer, requestCloseDrawer } from './drawer.js';
import { showSetup } from './setup.js';
import { openUsernameDialog, submitUsername, openPasswordDialog, submitPassword, openWireGuardConfigDialog, openWireGuardQRDialog, toggleWireGuardQR, copyWireGuardQRConfig, resetWireGuardQRDialog, submitTOTPForm, resetTOTPDialog, openLoginTokenDialog, resetLoginTokenDialog, submitLoginTokenForm, copyLoginToken, openBackupImportDialog, resetBackupImportDialog, submitBackupImport } from './dialogs.js';
import { closeSession, copyUserAuthInfo, handleServiceAction, restartAllVPN, handleLogout, bulkUserAction } from './actions.js';
import { renderCommandResults, openCommand, runCommandIndex } from './command.js';

document.addEventListener('DOMContentLoaded', () => {
  S.theme = readTheme();
  applyTheme(S.theme);
  initRefreshControls();
  loadVersion();
  const themeButton = $('#theme-btn');
  if (themeButton) themeButton.addEventListener('click', cycleTheme);
  const loginForm = $('#login-form');
  const loginTOTPField = $('#login-totp-field');
  const loginTOTPInput = $('#login-totp');
  const loginTokenField = $('#login-token-field');
  const loginTokenInput = $('#login-token');
  const loginTokenToggle = $('#login-token-toggle');
  const loginUsernameField = $('#login-username-field');
  const loginPasswordField = $('#login-password-field');
  const loginUsernameInput = $('#login-username');
  const loginPasswordInput = $('#login-password');
  const loginSubmit = $('#login-submit');
  const loginTokenMode = () => !!(loginTokenField && !loginTokenField.hidden);
  const setLoginTokenMode = (useToken, focus) => {
    if (loginTokenField) loginTokenField.hidden = !useToken;
    if (loginTokenInput) {
      loginTokenInput.required = useToken;
      if (!useToken) loginTokenInput.value = '';
    }
    if (loginUsernameField) loginUsernameField.hidden = useToken;
    if (loginPasswordField) loginPasswordField.hidden = useToken;
    if (loginUsernameInput) loginUsernameInput.required = !useToken;
    if (loginPasswordInput) loginPasswordInput.required = !useToken;
    if (loginTOTPField) loginTOTPField.hidden = true;
    if (loginTOTPInput) loginTOTPInput.value = '';
    if (loginTokenToggle) loginTokenToggle.textContent = useToken ? '使用管理员账号密码登录' : '使用单次登录令牌';
    if (loginSubmit) loginSubmit.textContent = useToken ? '使用令牌登录' : '登录';
    if (focus) {
      const target = useToken ? loginTokenInput : loginUsernameInput;
      if (target) target.focus();
    }
  };
  if (loginTokenToggle) {
    loginTokenToggle.addEventListener('click', () => {
      const err = $('#login-error');
      if (err) err.textContent = '';
      setLoginTokenMode(!loginTokenMode(), true);
    });
  }
  const revealLoginTOTP = (focus) => {
    if (loginTOTPField) loginTOTPField.hidden = false;
    if (focus && loginTOTPInput) loginTOTPInput.focus();
  };
  loginForm.addEventListener('submit', async (ev) => {
    ev.preventDefault();
    const err = $('#login-error');
    err.textContent = '';
    if (loginTokenMode()) {
      const token = loginTokenInput ? loginTokenInput.value.trim() : '';
      if (!token) {
        err.textContent = '请输入单次登录令牌';
        if (loginTokenInput) loginTokenInput.focus();
        return;
      }
      try {
        const data = await authRequest('/api/auth/login-token/consume', { token });
        S.user = data.user; S.csrf = data.csrf;
        loginForm.reset();
        setLoginTokenMode(false);
        if (data.setup_completed === false) { showSetup(); return; }
        showApp();
        await loadData();
      } catch (e) {
        err.textContent = e.message;
        if (loginTokenInput && (e.code === 'auth.invalid_token' || e.code === 'auth.locked' || e.code === 'auth.session')) {
          loginTokenInput.focus();
          loginTokenInput.select();
        }
      }
      return;
    }
    const totpVisible = !!(loginTOTPField && !loginTOTPField.hidden);
    const totpCode = totpVisible && loginTOTPInput ? loginTOTPInput.value.replace(/[\s-]/g, '') : '';
    if (totpVisible && !/^\d{6}$/.test(totpCode)) {
      err.textContent = '请输入 6 位数字验证码';
      if (loginTOTPInput) loginTOTPInput.focus();
      return;
    }
    try {
      const data = await authRequest('/api/auth/login', {
        username: $('#login-username').value.trim(),
        password: $('#login-password').value,
        totp_code: totpCode
      });
      S.user = data.user; S.csrf = data.csrf;
      loginForm.reset();
      setLoginTokenMode(false);
      if (data.setup_completed === false) { showSetup(); return; }
      showApp();
      await loadData();
    } catch (e) {
      if (e.code === 'auth.totp_required') {
        err.textContent = '';
        revealLoginTOTP(true);
        if (loginTOTPInput) loginTOTPInput.select();
      } else if (e.code === 'auth.invalid_totp') {
        revealLoginTOTP(false);
        err.textContent = e.message;
        if (loginTOTPInput) { loginTOTPInput.focus(); loginTOTPInput.select(); }
      } else {
        err.textContent = e.message;
      }
    }
  });

  $('#account-btn').addEventListener('click', (ev) => {
    ev.stopPropagation();
    const menu = $('#account-menu');
    menu.hidden = !menu.hidden;
    $('#account-btn').setAttribute('aria-expanded', String(!menu.hidden));
  });
  document.addEventListener('keydown', (ev) => {
    if (ev.key !== 'Tab') return;
    const openDialogs = [...document.querySelectorAll('dialog[open]')];
    const container = openDialogs.pop();
    if (!container) return;
    const focusables = Array.from(container.querySelectorAll('a[href], button:not([disabled]), input:not([disabled]):not([type="hidden"]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])')).filter((el) => el.getClientRects().length && getComputedStyle(el).visibility !== 'hidden');
    if (!focusables.length) return;
    const first = focusables[0], last = focusables[focusables.length - 1];
    if (ev.shiftKey && (document.activeElement === first || !container.contains(document.activeElement))) { ev.preventDefault(); last.focus(); }
    else if (!ev.shiftKey && (document.activeElement === last || !container.contains(document.activeElement))) { ev.preventDefault(); first.focus(); }
  });
  // 只有可见表单里的编辑才算「未保存修改」；隐藏视图/已关闭弹窗不要打标。
  const markFormDirty = (ev) => {
    const form = ev.target && ev.target.closest ? ev.target.closest('form') : null;
    if (!form || form.id === 'login-form') return;
    if (!form.getClientRects().length || form.closest('dialog:not([open])')) return;
    form.dataset.dirty = '1';
  };
  document.addEventListener('input', markFormDirty);
  document.addEventListener('change', markFormDirty);
  document.addEventListener('click', (ev) => {
    if (ev.target.closest('#setup-btn')) { S.setup = null; showSetup(true); return; }
    if (ev.target.closest('#command-btn')) { openCommand(); return; }
    if (ev.target.closest('#command-close')) { const d = $('#command-dialog'); if (d) d.close(); return; }
    const cmdItem = ev.target.closest('[data-command-index]');
    if (cmdItem) { runCommandIndex(Number(cmdItem.dataset.commandIndex)); return; }
    if (ev.target.closest('#bulk-action')) return;
    if (!ev.target.closest('.account')) {
      $('#account-menu').hidden = true;
      $('#account-btn').setAttribute('aria-expanded', 'false');
    }
  });
  $('#username-cancel').addEventListener('click', () => $('#username-dialog').close());
  $('#username-form').addEventListener('submit', submitUsername);
  $('#password-menu').addEventListener('click', openPasswordDialog);
  $('#logout-menu').addEventListener('click', handleLogout);
  $('#password-cancel').addEventListener('click', () => $('#password-dialog').close());
  $('#password-form').addEventListener('submit', submitPassword);

  $('#confirm-cancel').addEventListener('click', () => {
    $('#confirm-dialog').close();
    if (S.confirmResolve) { S.confirmResolve(false); S.confirmResolve = null; }
  });
  $('#confirm-ok').addEventListener('click', () => {
    $('#confirm-dialog').close();
    if (S.confirmResolve) { S.confirmResolve(true); S.confirmResolve = null; }
  });
  $('#confirm-dialog').addEventListener('cancel', () => {
    if (S.confirmResolve) { S.confirmResolve(false); S.confirmResolve = null; }
  });
  $('#username-dialog').addEventListener('cancel', () => { $('#username-error').textContent = ''; });
  $('#username-dialog').addEventListener('close', () => {
    $('#username-error').textContent = '';
    const uf = $('#username-form');
    if (uf) delete uf.dataset.dirty;
  });
  $('#password-dialog').addEventListener('cancel', () => { $('#password-error').textContent = ''; });
  $('#password-dialog').addEventListener('close', () => {
    $('#password-error').textContent = '';
    const pf = $('#password-form');
    if (pf) delete pf.dataset.dirty;
  });
  const wgQrDialog = $('#wg-qr-dialog');
  if (wgQrDialog) {
    $('#wg-qr-close').addEventListener('click', () => wgQrDialog.close());
    $('#wg-qr-toggle').addEventListener('click', toggleWireGuardQR);
    $('#wg-qr-copy').addEventListener('click', copyWireGuardQRConfig);
    wgQrDialog.addEventListener('close', resetWireGuardQRDialog);
  }
  const backupImportDialog = $('#backup-import-dialog');
  if (backupImportDialog) {
    $('#backup-import-cancel').addEventListener('click', resetBackupImportDialog);
    $('#backup-import-form').addEventListener('submit', submitBackupImport);
    backupImportDialog.addEventListener('close', resetBackupImportDialog);
    backupImportDialog.addEventListener('cancel', (ev) => {
      const submit = $('#backup-import-submit');
      if (submit && submit.disabled) ev.preventDefault();
    });
    backupImportDialog.addEventListener('click', (ev) => {
      if (ev.target !== backupImportDialog) return;
      const submit = $('#backup-import-submit');
      if (!submit || !submit.disabled) backupImportDialog.close();
    });
  }
  const totpDialog = $('#totp-dialog');
  if (totpDialog) {
    $('#totp-cancel').addEventListener('click', () => totpDialog.close());
    $('#totp-form').addEventListener('submit', submitTOTPForm);
    totpDialog.addEventListener('close', resetTOTPDialog);
    const copyTOTP = async (inputSel, okMessage) => {
      const input = $(inputSel);
      const value = input ? input.value : '';
      if (!value) return;
      const ok = await copyText(value);
      showToast(ok ? okMessage : '复制失败，请手动选择文本', ok ? 'success' : 'error');
    };
    $('#totp-copy-secret').addEventListener('click', () => copyTOTP('#totp-secret', '绑定密钥已复制'));
    $('#totp-copy-uri').addEventListener('click', () => copyTOTP('#totp-uri', 'otpauth 链接已复制'));
  }

  const loginTokenDialog = $('#login-token-dialog');
  if (loginTokenDialog) {
    $('#login-token-cancel').addEventListener('click', () => loginTokenDialog.close());
    $('#login-token-form').addEventListener('submit', submitLoginTokenForm);
    $('#login-token-copy').addEventListener('click', copyLoginToken);
    loginTokenDialog.addEventListener('close', resetLoginTokenDialog);
    loginTokenDialog.addEventListener('click', (ev) => { if (ev.target === loginTokenDialog) loginTokenDialog.close(); });
  }

  $('#drawer-close').addEventListener('click', requestCloseDrawer);
  const drawerDialog = $('#drawer');
  if (drawerDialog) {
    // ESC 关闭走原生 dialog 的 cancel 事件：有未保存修改时先确认再关。
    drawerDialog.addEventListener('cancel', (ev) => { ev.preventDefault(); requestCloseDrawer(); });
    drawerDialog.addEventListener('click', (ev) => { if (ev.target === drawerDialog) requestCloseDrawer(); });
  }

  const mobileMoreDialog = $('#mobile-more-dialog');
  if (mobileMoreDialog) {
    const moreBtn = $('#mobile-more-btn');
    if (moreBtn) moreBtn.addEventListener('click', () => mobileMoreDialog.showModal());
    const moreClose = $('#mobile-more-close');
    if (moreClose) moreClose.addEventListener('click', () => mobileMoreDialog.close());
    mobileMoreDialog.addEventListener('click', (ev) => {
      if (ev.target === mobileMoreDialog || ev.target.closest('a[href^="#/"]')) mobileMoreDialog.close();
    });
    const closeMoreOnNav = () => { if (mobileMoreDialog.open) mobileMoreDialog.close(); };
    window.addEventListener('hashchange', closeMoreOnNav);
    window.addEventListener('popstate', closeMoreOnNav);
  }

  let pendingUpdateJump = false;
  const scrollToUpdateSection = () => {
    const section = $('#update-section');
    if (!section) return;
    if (typeof section.scrollIntoView === 'function') section.scrollIntoView({ behavior: 'smooth', block: 'start' });
    section.classList.remove('update-highlight');
    void section.offsetWidth;
    section.classList.add('update-highlight');
    setTimeout(() => section.classList.remove('update-highlight'), 1900);
  };
  const openUpdateSection = () => {
    if (!S.user) return;
    if (location.hash === '#/settings') {
      if (S.page !== 'settings') { S.page = 'settings'; render(); }
      requestAnimationFrame(scrollToUpdateSection);
      return;
    }
    pendingUpdateJump = true;
    location.hash = '#/settings';
  };
  document.addEventListener('click', (ev) => {
    if (ev.target.closest('#sidebar-update-hint')) {
      ev.preventDefault();
      openUpdateSection();
      return;
    }
    if (ev.target.closest('[data-toggle-problems]')) {
      toggleProblems();
      return;
    }
    if (ev.target.closest('[data-dismiss-problems]')) {
      dismissProblems(S.problems || []);
      showToast('已不再提示当前问题', 'success');
      return;
    }
    const userFilterChip = ev.target.closest('[data-user-filter-set]');
    if (userFilterChip) {
      S.userFilter = userFilterChip.dataset.userFilterSet || 'all';
      render();
      return;
    }
    const sessionFilterChip = ev.target.closest('[data-session-filter]');
    if (sessionFilterChip) {
      S.sessionFilter = sessionFilterChip.dataset.sessionFilter || 'all';
      render();
      return;
    }
    const eventLevelChip = ev.target.closest('[data-event-level]');
    if (eventLevelChip) {
      S.eventFilter = eventLevelChip.dataset.eventLevel || 'all';
      render();
      return;
    }
    const copyAuthBtn = ev.target.closest('[data-copy-auth]');
    if (copyAuthBtn) { copyUserAuthInfo(copyAuthBtn.dataset.copyAuth); return; }
    const billingUser = ev.target.closest('[data-open-billing]');
    if (billingUser) {
      openDrawer('edit', billingUser.dataset.openBilling, 'billing');
      return;
    }
    const openUser = ev.target.closest('[data-open-user]');
    if (openUser) { openDrawer('edit', openUser.dataset.openUser); return; }
    if (ev.target.closest('#add-user-btn')) { openDrawer('add'); return; }
    if (ev.target.closest('#add-rule-btn')) { openRuleDrawer('add'); return; }
    const editRuleBtn = ev.target.closest('[data-edit-rule]');
    if (editRuleBtn) { openRuleDrawer('edit', editRuleBtn.dataset.editRule); return; }
    const deleteRuleBtn = ev.target.closest('[data-delete-rule]');
    if (deleteRuleBtn) { deleteBillingRule(deleteRuleBtn.dataset.deleteRule); return; }
    const restartAll = ev.target.closest('#restart-all-vpn');
    if (restartAll) { restartAllVPN(restartAll); return; }
    if (ev.target.closest('#open-history-btn')) { openHistoryDialog(); return; }
    const svcBtn = ev.target.closest('[data-service-action]');
    if (svcBtn) { handleServiceAction(svcBtn); return; }
    const svcPortRandom = ev.target.closest('[data-service-port-random]');
    if (svcPortRandom) {
      const name = svcPortRandom.dataset.servicePortRandom;
      const input = document.querySelector(`[data-service-port-input="${name}"]`);
      const err = document.querySelector(`[data-service-port-error="${name}"]`);
      if (input) {
        input.value = generateRandomPort(name, input.value);
        if (err) err.textContent = '';
        input.focus();
        input.select();
      }
      return;
    }
    const svcAdvBtn = ev.target.closest('[data-service-advanced]');
    if (svcAdvBtn) { openServiceAdvanced(svcAdvBtn.dataset.serviceAdvanced); return; }
    const closeSessionBtn = ev.target.closest('[data-close-protocol]');
    if (closeSessionBtn) { closeSession(closeSessionBtn); return; }
    const copyBtn = ev.target.closest('[data-copy]');
    if (copyBtn) {
      const label = copyBtn.dataset.copyLabel;
      copyText(copyBtn.dataset.copy || '').then((ok) => showToast(ok ? (label ? label + ' 已复制' : '已复制') : '复制失败，请手动选择文本', ok ? 'success' : 'error'));
    }
  });

  document.addEventListener('input', (ev) => {
    if (ev.target.id === 'user-search') {
      S.userQuery = ev.target.value;
      syncUserRows();
    }
    if (ev.target.id === 'event-search') {
      S.eventQuery = ev.target.value;
      syncEventRows();
    }
  });
  document.addEventListener('change', (ev) => {
    if (ev.target.id === 'users-select-all') {
      document.querySelectorAll('.user-select').forEach((box) => {
        box.checked = ev.target.checked;
        if (box.checked) S.selectedUsers.add(box.dataset.selectUser); else S.selectedUsers.delete(box.dataset.selectUser);
      });
      syncUserSelectionUI();
      return;
    }
    if (ev.target.classList && ev.target.classList.contains('user-select')) {
      const name = ev.target.dataset.selectUser;
      if (ev.target.checked) S.selectedUsers.add(name); else S.selectedUsers.delete(name);
      syncUserSelectionUI();
      return;
    }
    if (ev.target.id === 'bulk-action') {
      const action = ev.target.value;
      ev.target.value = '';
      if (action) bulkUserAction(action);
      return;
    }
    if (ev.target.id === 'user-filter') {
      S.userFilter = ev.target.value;
      syncUserRows();
    }
    if (ev.target.id === 'session-filter') {
      S.sessionFilter = ev.target.value;
      render();
    }
    if (ev.target.id === 'event-filter') {
      S.eventFilter = ev.target.value;
      syncEventRows();
    }
    if (ev.target.id === 'event-category') {
      S.eventCategory = ev.target.value;
      syncEventRows();
    }
    if (ev.target.id === 'traffic-iface') {
      S.trafficIface = ev.target.value;
      syncDashboardUI();
    }
  });

  const commandDialog = $('#command-dialog');
  if (commandDialog) {
    commandDialog.addEventListener('click', (ev) => { if (ev.target === commandDialog) commandDialog.close(); });
    $('#command-input').addEventListener('input', renderCommandResults);
    $('#command-input').addEventListener('keydown', (ev) => {
      if (ev.key === 'Enter') { ev.preventDefault(); runCommandIndex(0); }
    });
    document.addEventListener('keydown', (ev) => {
      if ((ev.ctrlKey || ev.metaKey) && ev.key.toLowerCase() === 'k') { ev.preventDefault(); openCommand(); }
    });
  }
  const historyDialog = $('#history-dialog');
  if (historyDialog) {
    $('#history-close').addEventListener('click', () => historyDialog.close());
    historyDialog.addEventListener('click', (ev) => { if (ev.target === historyDialog) historyDialog.close(); });
    historyDialog.addEventListener('close', () => { S.history.points = []; S.history.loading = false; });
    historyDialog.querySelectorAll('[data-history-range]').forEach((btn) => {
      btn.addEventListener('click', () => {
        const range = btn.dataset.historyRange;
        if (S.history.range === range && S.history.points.length) return;
        S.history.range = range;
        S.history.points = [];
        S.history.loading = true;
        S.history.error = '';
        renderHistoryGrid();
        loadHistoryRange();
      });
    });
  }
  document.addEventListener('mousemove', updateChartTip);
  document.documentElement.addEventListener('mouseleave', hideChartTips);
  window.addEventListener('scroll', hideChartTips, { passive: true });
  const onRouteChange = () => {
    if (!S.user || document.body.classList.contains('setup-active')) return;
    const page = location.hash.replace(/^#\/?/, '') || 'overview';
    if (!pageMeta[page]) return;
    const jumpUpdate = pendingUpdateJump && page === 'settings';
    pendingUpdateJump = false;
    S.page = page;
    render();
    if (jumpUpdate) requestAnimationFrame(scrollToUpdateSection);
    // 切到概览页：自动刷新开着就立刻拉一次实时数据（含主机采样），否则只刷新
    // 主机采样。其它页面不做后台轮询，切到用户/计费/日志页时补一次全量刷新。
    if (page === 'overview') { if (S.autoRefresh) refreshOverviewData(); else refreshSystem(); }
    if (page === 'users' || page === 'billing' || page === 'logs') loadData(true);
  };
  window.addEventListener('hashchange', onRouteChange);
  window.addEventListener('popstate', onRouteChange);
  // 服务端每晚 00:00 自动检查更新；页面保持打开时每 5 分钟轻量同步一次状态，
  // 让左下角版本提示在跨过零点后也能出现。
  setInterval(refreshUpdateStatus, 5 * 60 * 1000);
  document.addEventListener('visibilitychange', () => {
    if (document.visibilityState === 'visible') refreshUpdateStatus();
  });
  window.addEventListener('resize', () => {
    if (S.user && S.page === 'overview') drawDashboardCharts();
    const historyDialog = $('#history-dialog');
    if (historyDialog && historyDialog.open) drawHistoryCharts();
  });
  boot();
});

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
  submitTOTPForm,
  resetTOTPDialog,
  openLoginTokenDialog,
  resetLoginTokenDialog,
  submitLoginTokenForm,
  copyLoginToken,
  openBackupImportDialog,
  resetBackupImportDialog,
  submitBackupImport,
} from './dialogs.js';
export {
  closeSession,
  copyUserAuthInfo,
  handleServiceAction,
  restartAllVPN,
  handleLogout,
  bulkUserAction,
} from './actions.js';
export {
  renderCommandResults,
  openCommand,
  runCommandIndex,
} from './command.js';
