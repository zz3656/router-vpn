import { S, $ } from './core.js';
import { renderRuleDrawer } from './views-billing.js';
import { renderServiceAdvancedDrawer } from './views-services.js';
import { confirmDialog } from './dialogs.js';
import { renderUserDrawer } from './drawer-user.js';
import { renderAddWizard, wizardDefaultState } from './drawer-wizard.js';

function renderDrawer() {
  if (!S.drawer) return closeDrawer();
  if (S.drawer.mode === 'rule-add' || S.drawer.mode === 'rule-edit') { renderRuleDrawer(); return; }
  if (S.drawer.mode === 'service-advanced') { renderServiceAdvancedDrawer(); return; }
  const isAdd = S.drawer.mode === 'add';
  const user = isAdd ? null : S.users.find((u) => u.username === S.drawer.username);
  if (!isAdd && !user) return closeDrawer();
  if (isAdd) { renderAddWizard(); return; }
  renderUserDrawer(user);
}

function setDrawerTab(tab) {
  S.drawerTab = ['access', 'billing', 'credentials'].includes(tab) ? tab : 'access';
  document.querySelectorAll('[data-drawer-tab]').forEach((btn) => {
    const active = btn.dataset.drawerTab === S.drawerTab;
    btn.classList.toggle('active', active);
    btn.setAttribute('aria-selected', active ? 'true' : 'false');
  });
  document.querySelectorAll('[data-drawer-panel]').forEach((panel) => { panel.hidden = panel.dataset.drawerPanel !== S.drawerTab; });
  refreshSaveBar();
}

// 常驻底部保存栏：有修改时按钮可用，未修改时禁用并显示提示。
function refreshSaveBar() {
  const bar = $('#drawer-save-bar');
  if (!bar) return;
  const dirty = !!S.drawerDirty;
  const hint = $('#drawer-save-hint');
  const save = $('#drawer-save');
  const discard = $('#drawer-discard');
  if (hint) hint.textContent = dirty ? '有未保存的更改' : '没有未保存的更改';
  if (save) save.disabled = !dirty;
  if (discard) discard.disabled = !dirty;
}

function markDrawerDirty(ev) {
  if (!ev.target || !ev.target.closest) return;
  if (ev.target.closest('#reset-password-form') || ev.target.closest('#reset-l2tp-psk-form') || ev.target.closest('#recharge-form')) return;
  S.drawerDirty = true;
  refreshSaveBar();
}

function showModalDialog() {
  const d = $('#drawer');
  if (!d) return;
  if (!d.open) d.showModal();
  document.body.style.overflow = 'hidden';
}

function openDrawer(mode, username, tab) {
  S.drawerReturnFocus = document.activeElement;
  if (mode === 'add') S.wizard = wizardDefaultState();
  S.drawer = mode === 'add' ? { mode: 'add' } : { mode: 'edit', username };
  S.drawerTab = tab || 'access';
  S.drawerDirty = false;
  S.drawerSub = null; // 订阅令牌只对刚生成它的那次抽屉会话可见
  renderDrawer();
  showModalDialog();
  if (mode === 'edit') setTimeout(() => { const el = document.querySelector('[data-drawer-tab].active'); if (el) el.focus(); }, 20);
}

async function requestCloseDrawer() {
  if (S.drawerDirty) {
    const ok = await confirmDialog('放弃未保存修改？', '当前弹窗里有尚未保存的修改，关闭后将丢失。', '放弃修改');
    if (!ok) return;
  }
  closeDrawer();
}

function closeDrawer() {
  S.drawer = null;
  S.drawerDirty = false;
  S.wizard = null;
  S.creds = null; // 按需读取的凭据只活在抽屉打开期间
  S.drawerSub = null;
  const drawer = $('#drawer');
  if (drawer && drawer.open) drawer.close();
  document.body.style.overflow = '';
  const body = $('#drawer-body');
  if (body) body.innerHTML = '';
  if (S.drawerReturnFocus && typeof S.drawerReturnFocus.focus === 'function') {
    try { S.drawerReturnFocus.focus(); } catch (_) {}
  }
  S.drawerReturnFocus = null;
}

function drawerError(message) {
  const el = $('#drawer-error');
  if (el) el.textContent = message || '';
}

export {
  renderDrawer,
  setDrawerTab,
  refreshSaveBar,
  markDrawerDirty,
  showModalDialog,
  openDrawer,
  requestCloseDrawer,
  closeDrawer,
  drawerError,
};
export {
  saveUserUnified,
  syncBillingCycleFields,
  syncBillingRuleForm,
  saveUserBilling,
  rechargeUser,
  saveUserNote,
  saveUserServices,
  toggleUserEnabled,
  fetchUserCredentials,
  credentialValue,
  l2tpPSKSourceText,
  isMasked,
  toggleUserPassword,
  toggleUserL2TPPSK,
  copyUserCredential,
  resetUserL2TPPSK,
  resetUserPassword,
  rotateSubscription,
  revokeSubscription,
  copySubscriptionUrl,
  resetUserWG,
  deleteUser,
} from './drawer-user.js';
export {
  wizardDefaultState,
  updateWizardSummary,
  updateWizardRuleSummary,
  renderAddWizard,
  validateWizardStep,
  submitWizardUser,
} from './drawer-wizard.js';
export {
  ikuaiGuideState,
  ikuaiCompatClass,
  ikuaiRowHtml,
  ikuaiGuideHtml,
  wireIKuaiGuide,
  loadIKuaiGuide,
  applyIKuaiGuideFix,
} from './drawer-ikuai.js';
