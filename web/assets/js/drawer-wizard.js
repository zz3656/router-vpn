import { esc } from './pure.js';
import { S, $, showToast, api, loadData } from './core.js';
import { VPN_SERVICES, VPN_SERVICE_LABELS } from './dashboard.js';
import { generateRandomUsername, generateRandomPassword, generateRandomPSK } from './random.js';
import { billingRuleById, billingRuleSummary, billingRuleOptions } from './views-billing.js';
import { renderDrawer, requestCloseDrawer, closeDrawer } from './drawer.js';

function wizardDefaultState() {
  return {
    step: 1,
    services: [],
    username: generateRandomUsername(),
    password: generateRandomPassword(),
    psk: generateRandomPSK(),
    ruleId: '',
    maxSessions: '1',
    note: ''
  };
}

function updateWizardSummary() {
  const box = $('#wizard-summary');
  if (!box) return;
  const w = S.wizard || {};
  const services = (w.services || []).map((svc) => VPN_SERVICE_LABELS[svc] || svc);
  const rule = w.ruleId ? billingRuleById(w.ruleId) : null;
  const maxRaw = String(w.maxSessions == null ? '' : w.maxSessions).trim();
  const maxS = Number(maxRaw === '' ? '0' : maxRaw);
  box.innerHTML = `<strong>将创建</strong> · 用户：${esc(String(w.username || '').trim() || '—')} · 协议：${services.length ? esc(services.join('、')) : '<span class="danger-text">未选择</span>'} · 最大同时拨号：${maxS > 0 ? maxS + ' 路' : '不限'} · 计费：${rule ? esc(rule.name) : '自定义/不限'}${w.note ? ' · 备注：' + esc(w.note) : ''}`;
}

function updateWizardRuleSummary() {
  const el = $('#wizard-rule-summary');
  if (!el) return;
  const w = S.wizard || {};
  const rule = w.ruleId ? billingRuleById(w.ruleId) : null;
  el.textContent = rule ? billingRuleSummary(rule) : '不套用规则：创建后默认不限量、不限速、不扣费，可在用户计费中单独设置。';
}

// 新建用户向导：3 步（协议 → 凭据 → 计费与限制），所有输入保存在 S.wizard 里，
// 这样自动刷新/重渲染不会丢草稿。
function renderAddWizard() {
  if (!S.wizard) S.wizard = wizardDefaultState();
  const w = S.wizard;
  const step = Number(w.step) || 1;
  $('#drawer-title').textContent = '添加用户';
  $('#drawer-sub').textContent = `第 ${step} 步 / 共 3 步`;
  const labels = ['选择协议', '凭据', '计费与限制'];
  const stepsHtml = `<ol class="wizard-steps">${labels.map((label, i) => `<li class="wizard-step${i + 1 === step ? ' active' : (i + 1 < step ? ' done' : '')}"><span class="wizard-step-no">${i + 1}</span><span>${esc(label)}</span></li>`).join('')}</ol>`;
  let panel = '';
  if (step === 1) {
    panel = `<div class="drawer-section">
        <h3>选择要开通的协议</h3>
        <div class="service-checks" id="wizard-services">${VPN_SERVICES.map((svc) => `<label class="service-check"><input type="checkbox" class="wizard-service" value="${svc}"${w.services.includes(svc) ? ' checked' : ''}><span>${esc(VPN_SERVICE_LABELS[svc])}</span></label>`).join('')}</div>
        <div class="subtle">至少选择一项。OpenVPN：账号密码 + 每用户独立客户端证书；L2TP/IPsec：PSK + 账号密码；WireGuard：独立密钥。未勾选的服务不可连接。</div>
      </div>`;
  } else if (step === 2) {
    const l2tp = w.services.includes('l2tp');
    panel = `<div class="drawer-section">
        <h3>填写接入凭据</h3>
        <div class="field-row">
          <div class="field field-md"><label for="wizard-username">用户名</label><input id="wizard-username" autocomplete="off" placeholder="2-32 位字母、数字、下划线、点或横线" value="${esc(w.username)}"></div>
          <div class="field field-md"><label for="wizard-password">密码</label><div class="password-input-line"><input id="wizard-password" type="password" autocomplete="new-password" placeholder="4-64 位，不含空白和引号" value="${esc(w.password)}"></div></div>
        </div>
        ${l2tp ? `<div class="field field-md"><label for="wizard-psk">L2TP 预共享密钥</label><div class="password-input-line"><input id="wizard-psk" type="password" autocomplete="off" placeholder="8-64 位，不含空白、引号或反斜杠" value="${esc(w.psk)}"><button type="button" id="wizard-psk-toggle">显示</button></div><div class="subtle">已选择 L2TP/IPsec，该用户的 L2TP 拨号需使用这个预共享密钥。</div></div>` : '<div class="subtle">所选协议无需再填其他凭据：OpenVPN 会自动生成独立 CA 与客户端证书，WireGuard 会自动生成密钥。</div>'}
        <div class="actions-inline"><button type="button" id="wizard-random">随机生成</button><span class="subtle">一次生成用户名、密码${l2tp ? '和 PSK' : ''}。</span></div>
      </div>`;
  } else {
    panel = `<div class="drawer-section">
        <h3>计费与限制</h3>
        <div class="field field-md"><label for="wizard-rule">计费规则</label><select id="wizard-rule">${billingRuleOptions(w.ruleId, '不套用规则（不限量 / 自定义）')}</select>
          <div class="subtle" id="wizard-rule-summary"></div>
          ${(S.billingRules || []).length ? '' : '<div class="subtle">还没有计费规则，可先到“计费”页创建。</div>'}
        </div>
        <div class="field field-sm"><label for="wizard-max-sessions">最大同时拨号数</label><input id="wizard-max-sessions" type="number" min="0" max="100" step="1" value="${esc(w.maxSessions)}"><span class="field-hint">OpenVPN + L2TP，0 = 不限制；新账号默认 1。同时在线超过此数量时自动断开较早建立的会话。</span></div>
        <div class="field field-md"><label for="wizard-note">备注</label><input id="wizard-note" maxlength="100" autocomplete="off" placeholder="可选，例如：客户姓名 / 用途 / 到期说明" value="${esc(w.note)}"></div>
        <div class="notice" id="wizard-summary" aria-live="polite"></div>
      </div>`;
  }
  $('#drawer-body').innerHTML = `${stepsHtml}${panel}
    <p class="form-error" id="wizard-error" role="alert"></p>
    <div class="wizard-actions">
      <button type="button" id="wizard-cancel">取消</button>
      ${step > 1 ? '<button type="button" id="wizard-prev">上一步</button>' : ''}
      ${step < 3 ? '<button type="button" class="primary" id="wizard-next">下一步</button>' : '<button type="button" class="primary" id="wizard-create">创建用户</button>'}
    </div>`;

  document.querySelectorAll('.wizard-service').forEach((cb) => cb.addEventListener('change', () => {
    w.services = Array.from(document.querySelectorAll('.wizard-service:checked')).map((el) => el.value);
    S.drawerDirty = true;
  }));
  const nameEl = $('#wizard-username');
  if (nameEl) nameEl.addEventListener('input', () => { w.username = nameEl.value; S.drawerDirty = true; });
  const pwEl = $('#wizard-password');
  if (pwEl) pwEl.addEventListener('input', () => { w.password = pwEl.value; S.drawerDirty = true; });
  const pskEl = $('#wizard-psk');
  if (pskEl) pskEl.addEventListener('input', () => { w.psk = pskEl.value; S.drawerDirty = true; });
  const pskToggle = $('#wizard-psk-toggle');
  if (pskToggle && pskEl) pskToggle.addEventListener('click', () => {
    const hidden = pskEl.type === 'password';
    pskEl.type = hidden ? 'text' : 'password';
    pskToggle.textContent = hidden ? '隐藏' : '显示';
  });
  const randBtn = $('#wizard-random');
  if (randBtn) randBtn.addEventListener('click', () => {
    w.username = generateRandomUsername();
    w.password = generateRandomPassword();
    w.psk = generateRandomPSK();
    if (nameEl) nameEl.value = w.username;
    if (pwEl) { pwEl.value = w.password; pwEl.type = 'text'; }
    if (pskEl) { pskEl.value = w.psk; pskEl.type = 'text'; if (pskToggle) pskToggle.textContent = '隐藏'; }
    S.drawerDirty = true;
  });
  const ruleSel = $('#wizard-rule');
  if (ruleSel) ruleSel.addEventListener('change', () => { w.ruleId = ruleSel.value; updateWizardRuleSummary(); updateWizardSummary(); S.drawerDirty = true; });
  const maxEl = $('#wizard-max-sessions');
  if (maxEl) maxEl.addEventListener('input', () => { w.maxSessions = maxEl.value; updateWizardSummary(); S.drawerDirty = true; });
  const noteEl = $('#wizard-note');
  if (noteEl) noteEl.addEventListener('input', () => { w.note = noteEl.value; updateWizardSummary(); S.drawerDirty = true; });
  if (step === 3) { updateWizardRuleSummary(); updateWizardSummary(); }
  $('#wizard-cancel').addEventListener('click', requestCloseDrawer);
  const prevBtn = $('#wizard-prev');
  if (prevBtn) prevBtn.addEventListener('click', () => { w.step = Math.max(1, step - 1); renderDrawer(); });
  const nextBtn = $('#wizard-next');
  if (nextBtn) nextBtn.addEventListener('click', () => {
    if (!validateWizardStep(step)) return;
    w.step = step + 1;
    renderDrawer();
  });
  const createBtn = $('#wizard-create');
  if (createBtn) createBtn.addEventListener('click', submitWizardUser);
  if (step === 2) setTimeout(() => { const el = $('#wizard-username'); if (el) el.focus(); }, 20);
}

function validateWizardStep(step) {
  const w = S.wizard || {};
  const err = $('#wizard-error');
  const fail = (msg) => { if (err) err.textContent = msg; return false; };
  if (step === 1) {
    if (!(w.services || []).length) return fail('请至少选择一项开通服务（OpenVPN / L2TP / WireGuard）');
  } else if (step === 2) {
    const name = String(w.username || '').trim();
    if (!/^[A-Za-z0-9_.-]{2,32}$/.test(name)) return fail('用户名只能是 2-32 位字母、数字、下划线、点或横线');
    const pw = String(w.password || '');
    if (pw.length < 4 || pw.length > 64 || /[\s"'\\]/.test(pw)) return fail('密码需要 4-64 位，且不能包含空白或引号');
    if ((w.services || []).includes('l2tp')) {
      const psk = String(w.psk || '').trim();
      if (psk.length < 8 || psk.length > 64 || /[\s"\\]/.test(psk)) return fail('L2TP 预共享密钥需要 8-64 位，不能包含空白、引号或反斜杠');
    }
  } else {
    const raw = String(w.maxSessions == null ? '' : w.maxSessions).trim();
    const ms = Number(raw === '' ? '1' : raw);
    if (!Number.isInteger(ms) || ms < 0 || ms > 100) return fail('最大同时拨号数需要 0-100 的整数');
  }
  if (err) err.textContent = '';
  return true;
}

async function submitWizardUser() {
  const w = S.wizard;
  if (!w) return;
  if (!validateWizardStep(1) || !validateWizardStep(2) || !validateWizardStep(3)) return;
  const btn = $('#wizard-create');
  if (btn) btn.disabled = true;
  const maxRaw = String(w.maxSessions == null ? '' : w.maxSessions).trim();
  const payload = {
    username: String(w.username || '').trim(),
    password: String(w.password || ''),
    l2tp_psk: (w.services || []).includes('l2tp') ? String(w.psk || '').trim() : '',
    note: String(w.note || '').trim(),
    billing_rule_id: w.ruleId || '',
    allowed_services: w.services || [],
    max_sessions: Number(maxRaw === '' ? '1' : maxRaw)
  };
  try {
    await api('/api/users', { method: 'POST', body: JSON.stringify(payload) });
    const message = payload.billing_rule_id ? '用户已创建并套用计费规则' : '用户已创建';
    closeDrawer();
    showToast(message, 'success');
    // 新建用户后清掉搜索/筛选，保证列表立刻能看到刚创建的用户
    // （否则搜索词或「在线」等筛选仍生效，新用户会被过滤掉看起来像没刷新）。
    S.userQuery = '';
    S.userFilter = 'all';
    await loadData();
  } catch (err) {
    const e = $('#wizard-error');
    if (e) e.textContent = err.message;
  } finally {
    if (btn) btn.disabled = false;
  }
}

export {
  wizardDefaultState,
  updateWizardSummary,
  updateWizardRuleSummary,
  renderAddWizard,
  validateWizardStep,
  submitWizardUser,
};
