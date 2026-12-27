import { uiSummaryStrip } from './components.js';
import { esc, fmtBytes, rateToKbps, kbpsToMbpsText, rateUnitOptions, rateUnitLabel } from './pure.js';
import { S, $, showToast, api, loadData } from './core.js';
import { fmtMoney } from './dashboard.js';
import { renderDrawer, showModalDialog, requestCloseDrawer, closeDrawer } from './drawer.js';
import { confirmDialog } from './dialogs.js';

    function billingRuleById(id) {
      return (S.billingRules || []).find((r) => r.id === id) || null;
    }

    function normalizeBillingCycleMode(mode) {
      if (mode === 'custom' || mode === 'none' || mode === 'week' || mode === 'quarter' || mode === 'year' || mode === 'month') return mode;
      return 'month';
    }

    function billingCycleText(mode, days) {
      if (mode === 'none') return '流量套餐（不限时间）';
      if (mode === 'week') return '周期套餐·自然周';
      if (mode === 'quarter') return '周期套餐·自然季度';
      if (mode === 'year') return '周期套餐·自然年';
      if (mode === 'custom') return `自定义 ${Number(days || 0)} 天（旧）`;
      return '周期套餐·自然月';
    }

    function billingCycleOptions(selectedMode) {
      const sel = normalizeBillingCycleMode(selectedMode);
      const opt = (value, label) => `<option value="${value}" ${sel === value ? 'selected' : ''}>${label}</option>`;
      let html = `<optgroup label="流量套餐">${opt('none', '不限时间（用完为止）')}</optgroup>`;
      html += `<optgroup label="周期套餐">${opt('week', '自然周')}${opt('month', '自然月')}${opt('quarter', '自然季度')}${opt('year', '自然年')}`;
      if (sel === 'custom') html += opt('custom', '自定义天数（旧）');
      html += '</optgroup>';
      return html;
    }

    // 切换单位下拉时把输入框数值换算成新单位，保持实际速率不变。
    function convertRateInput(inputId, selectId, stateKey, unitKey) {
      const inputEl = document.getElementById(inputId);
      const sel = document.getElementById(selectId);
      if (!inputEl || !sel) return;
      const prev = sel.dataset.prevUnit || 'mbps';
      const next = sel.value;
      if (prev !== next) {
        const kbps = rateToKbps(inputEl.value, prev);
        inputEl.value = next === 'kbps' ? String(kbps) : kbpsToMbpsText(kbps);
        sel.dataset.prevUnit = next;
      }
      if (stateKey && S.ruleWizard) S.ruleWizard[stateKey] = inputEl.value;
      if (unitKey && S.ruleWizard) S.ruleWizard[unitKey] = sel.value;
    }

    function billingRuleSummary(rule) {
      if (!rule) return '不套用规则：流量不限量、不限速、不按金额扣费（可在用户计费中单独设置）';
      const parts = [];
      if (rule.cycle_mode === 'none') {
        parts.push(rule.quota_bytes > 0 ? `流量套餐 ${fmtBytes(rule.quota_bytes)}（不限时间）` : '流量套餐（不限量、不限时间）');
      } else {
        parts.push(billingCycleText(rule.cycle_mode, rule.cycle_days));
        parts.push(rule.quota_bytes > 0 ? `配额 ${fmtBytes(rule.quota_bytes)}/周期` : '流量不限量');
      }
      const up = Number(rule.upload_kbps || 0), down = Number(rule.download_kbps || 0);
      parts.push(up > 0 || down > 0 ? `带宽 ↑${up > 0 ? kbpsToMbpsText(up) + ' Mbps' : '不限'} / ↓${down > 0 ? kbpsToMbpsText(down) + ' Mbps' : '不限'}` : '不限速');
      parts.push(rule.price_per_gb_cents > 0 ? `${fmtMoney(rule.price_per_gb_cents)}/GB` : '不按金额扣费');
      return parts.join(' · ');
    }

    function billingRuleOptions(selectedId, customLabel) {
      let html = `<option value="">${esc(customLabel || '自定义（不套用规则）')}</option>`;
      (S.billingRules || []).forEach((rule) => {
        html += `<option value="${esc(rule.id)}" ${rule.id === selectedId ? 'selected' : ''}>${esc(rule.name)}</option>`;
      });
      return html;
    }

    function renderBilling() {
      const rules = S.billingRules || [];
      const countFor = (id) => S.users.filter((u) => u.billing_rule_id === id).length;
      const namesFor = (id) => S.users.filter((u) => u.billing_rule_id === id).map((u) => u.username).join('、');
      const rows = rules.map((r) => {
        const up = Number(r.upload_kbps || 0), down = Number(r.download_kbps || 0);
        const bw = up > 0 || down > 0 ? `↑ ${up > 0 ? kbpsToMbpsText(up) + ' Mbps' : '不限'}<br>↓ ${down > 0 ? kbpsToMbpsText(down) + ' Mbps' : '不限'}` : '<span class="muted">不限速</span>';
        const quota = r.quota_bytes > 0 ? fmtBytes(r.quota_bytes) : '<span class="muted">不限量</span>';
        const price = r.price_per_gb_cents > 0 ? `${fmtMoney(r.price_per_gb_cents)}/GiB` : '<span class="muted">不扣费</span>';
        const users = countFor(r.id);
        return `<tr>
          <td data-label="规则名称"><strong>${esc(r.name)}</strong>${r.description ? `<div class="subtle">${esc(r.description)}</div>` : ''}</td>
          <td data-label="套餐类型 / 周期">${billingCycleText(r.cycle_mode, r.cycle_days)}</td>
          <td data-label="流量配额">${quota}</td>
          <td data-label="带宽限制" class="subtle">${bw}</td>
          <td data-label="流量单价">${price}</td>
          <td data-label="套用用户">${users} 人${users > 0 ? `<div class="subtle">${esc(namesFor(r.id))}</div>` : ''}</td>
          <td data-label="操作"><div class="row-actions"><button type="button" data-edit-rule="${esc(r.id)}">编辑</button><button type="button" class="danger" data-delete-rule="${esc(r.id)}">删除</button></div></td>
        </tr>`;
      }).join('');
      const assignedUsers = S.users.filter((u) => u.billing_rule_id).length;
      const limitedRules = rules.filter((r) => Number(r.upload_kbps || 0) > 0 || Number(r.download_kbps || 0) > 0).length;
      const pricedRules = rules.filter((r) => Number(r.price_per_gb_cents || 0) > 0).length;
      const billingSummary = uiSummaryStrip([
        { label: '规则总数', value: `${rules.length} 条` },
        { label: '已套用用户', value: `${assignedUsers} / ${S.users.length} 人` },
        { label: '限速规则', value: `${limitedRules} 条` },
        { label: '按量计费规则', value: `${pricedRules} 条` }
      ], 'billing-summary', '计费规则概览');
      return `<section class="section">
        ${billingSummary}
        <div class="section-head"><h2>计费规则</h2><span class="subtle">规则是模板：添加用户时选择套用；编辑规则会同步到仍在套用该规则的用户</span></div>
        <div class="toolbar">
          <span class="count">共 ${rules.length} 条规则</span>
          <button class="primary" type="button" id="add-rule-btn">新建规则</button>
        </div>
        ${rules.length ? `<div class="panel table-wrap"><table class="rules-table">
          <thead><tr><th>规则名称</th><th>套餐类型 / 周期</th><th>流量配额</th><th>带宽限制</th><th>流量单价</th><th>套用用户</th><th>操作</th></tr></thead>
          <tbody>${rows}</tbody>
        </table></div>` : `<div class="panel"><div class="empty"><strong>还没有计费规则</strong>点击“新建规则”设置周期、流量配额、带宽限制和流量单价，然后在添加用户时选择套用。</div></div>`}
        <div class="subtle" style="margin-top:12px">规则只定义周期/配额/带宽/单价，不包含余额；余额与充值在“用户 → 修改 → 计费与配额”里设置。删除规则前需要先把使用它的用户改派为其它规则或取消套用。</div>
      </section>`;
    }

    function openRuleDrawer(mode, ruleId) {
      S.drawerReturnFocus = document.activeElement;
      S.drawer = mode === 'edit' ? { mode: 'rule-edit', ruleId } : { mode: 'rule-add' };
      S.ruleWizard = mode === 'edit' ? null : ruleWizardDefault();
      S.drawerDirty = false;
      renderDrawer();
      showModalDialog();
    }

    function renderRuleDrawer() {
      const isEdit = S.drawer.mode === 'rule-edit';
      if (!isEdit) { renderRuleWizard(); return; }
      const rule = billingRuleById(S.drawer.ruleId);
      if (!rule) return closeDrawer();
      $('#drawer-title').textContent = '编辑计费规则';
      $('#drawer-sub').textContent = '设置周期、流量配额、带宽限制和流量单价';
      const mode = rule ? normalizeBillingCycleMode(rule.cycle_mode) : 'month';
      const days = rule && rule.cycle_days ? rule.cycle_days : 30;
      const quotaGB = rule && rule.quota_bytes > 0 ? (rule.quota_bytes / 1073741824).toFixed(2).replace(/\.?0+$/, '') : '0';
      const priceYuan = rule ? (Number(rule.price_per_gb_cents || 0) / 100).toFixed(2) : '0.00';
      const body = $('#drawer-body');
      body.innerHTML = `<form id="rule-form" class="stack billing-form">
        <div class="field field-md"><label for="rule-name">规则名称</label><input id="rule-name" type="text" maxlength="40" placeholder="例如：标准 100G / 月" value="${esc(rule ? rule.name : '')}" required></div>
        <div class="field field-md"><label for="rule-description">说明</label><input id="rule-description" type="text" maxlength="200" placeholder="例如：适合普通办公用户" value="${esc(rule ? rule.description || '' : '')}"><span class="field-hint">可选</span></div>
        <div class="field-row">
          <div class="field field-md"><label for="rule-cycle-mode">套餐类型 / 周期</label><select id="rule-cycle-mode">
            ${billingCycleOptions(mode)}
          </select></div>
          <div class="field field-sm" id="rule-cycle-days-wrap" ${mode === 'custom' ? '' : 'hidden'}><label for="rule-cycle-days">自定义天数</label><input id="rule-cycle-days" type="number" min="1" max="366" step="1" value="${esc(days)}"><span class="field-hint">1-366</span></div>
        </div>
        <div class="field field-sm"><label for="rule-quota">每周期流量配额</label><input id="rule-quota" type="number" min="0" step="0.01" value="${esc(quotaGB)}"><span class="field-hint">GiB，0 = 不限量</span></div>
        <div class="field-row">
          <div class="field field-md"><label for="rule-upload">上行限制</label><div class="unit-input"><input id="rule-upload" type="number" min="0" step="1" value="${esc(rule ? kbpsToMbpsText(rule.upload_kbps) : 0)}"><select id="rule-upload-unit" data-prev-unit="mbps" aria-label="上行列速单位">${rateUnitOptions('mbps')}</select></div><span class="field-hint">0 = 不限速</span></div>
          <div class="field field-md"><label for="rule-download">下行限制</label><div class="unit-input"><input id="rule-download" type="number" min="0" step="1" value="${esc(rule ? kbpsToMbpsText(rule.download_kbps) : 0)}"><select id="rule-download-unit" data-prev-unit="mbps" aria-label="下行限速单位">${rateUnitOptions('mbps')}</select></div><span class="field-hint">0 = 不限速</span></div>
        </div>
        <div class="field field-sm"><label for="rule-price">流量单价</label><input id="rule-price" type="number" min="0" step="0.01" value="${esc(priceYuan)}"><span class="field-hint">元/GiB，0 = 不按金额扣费</span></div>
        <p class="form-error" id="rule-error" role="alert"></p>
        <div class="form-actions split">
          <div class="form-actions-start">${isEdit ? '<button type="button" class="danger" id="delete-rule-btn">删除规则</button>' : ''}</div>
          <div class="form-actions-end">
            <button type="button" id="rule-cancel">取消</button>
            <button type="submit" class="primary">${isEdit ? '保存规则' : '创建规则'}</button>
          </div>
        </div>
      </form>
      <div class="notice" style="margin-top:14px">添加用户时可在下拉框选择此规则；在用户“修改 → 计费与配额”里也可以切换规则。取消套用后用户保留当前数值并变为自定义。</div>`;
      const modeSelect = $('#rule-cycle-mode');
      if (modeSelect) modeSelect.addEventListener('change', () => {
        const wrap = $('#rule-cycle-days-wrap');
        if (wrap) wrap.hidden = modeSelect.value !== 'custom';
      });
      const form = $('#rule-form');
      if (form) form.addEventListener('submit', saveBillingRule);
      const ruleUpUnit = $('#rule-upload-unit');
      if (ruleUpUnit) ruleUpUnit.addEventListener('change', () => convertRateInput('rule-upload', 'rule-upload-unit'));
      const ruleDownUnit = $('#rule-download-unit');
      if (ruleDownUnit) ruleDownUnit.addEventListener('change', () => convertRateInput('rule-download', 'rule-download-unit'));
      const del = $('#delete-rule-btn');
      if (del) del.addEventListener('click', () => deleteBillingRule(S.drawer.ruleId));
      const cancel = $('#rule-cancel');
      if (cancel) cancel.addEventListener('click', requestCloseDrawer);
      setTimeout(() => { const name = $('#rule-name'); if (name) name.focus(); }, 20);
    }

    function ruleWizardDefault() {
      return { step: 1, name: '', description: '', cycleMode: 'month', quotaGb: '0', upload: '0', download: '0', uploadUnit: 'mbps', downloadUnit: 'mbps', price: '0' };
    }

    function ruleWizardSummary() {
      const box = $('#rule-wizard-summary');
      if (!box) return;
      const w = S.ruleWizard || {};
      const quota = Number(w.quotaGb || 0);
      const up = Number(w.upload || 0);
      const down = Number(w.download || 0);
      const price = Number(w.price || 0);
      box.innerHTML = `<strong>将创建</strong> · 名称：${esc(w.name || '（未填写）')} · 周期：${esc(billingCycleText(w.cycleMode, 0))} · 流量配额：${quota > 0 ? esc(fmtBytes(Math.round(quota * 1073741824))) : '不限量'} · 限速：${up > 0 || down > 0 ? `↑${up > 0 ? esc(up + rateUnitLabel(w.uploadUnit)) : '不限'} / ↓${down > 0 ? esc(down + rateUnitLabel(w.downloadUnit)) : '不限'}` : '不限速'} · 单价：${price > 0 ? esc(fmtMoney(Math.round(price * 100)) + '/GiB') : '不按金额扣费'}`;
    }

    function renderRuleWizard() {
      if (!S.ruleWizard) S.ruleWizard = ruleWizardDefault();
      const w = S.ruleWizard;
      const step = Number(w.step) || 1;
      $('#drawer-title').textContent = '新建计费规则';
      $('#drawer-sub').textContent = `第 ${step} 步 / 共 3 步`;
      const labels = ['基本与周期', '流量与限速', '单价与确认'];
      const stepsHtml = `<ol class="wizard-steps">${labels.map((label, i) => `<li class="wizard-step${i + 1 === step ? ' active' : (i + 1 < step ? ' done' : '')}"><span class="wizard-step-no">${i + 1}</span><span>${esc(label)}</span></li>`).join('')}</ol>`;
      let panel = '';
      if (step === 1) {
        panel = `<div class="drawer-section">
            <h3>规则名称与周期</h3>
            <div class="field field-md"><label for="rule-wizard-name">规则名称</label><input id="rule-wizard-name" type="text" maxlength="40" placeholder="例如：标准 100G / 月" value="${esc(w.name)}"></div>
            <div class="field field-md"><label for="rule-wizard-desc">说明</label><input id="rule-wizard-desc" type="text" maxlength="200" placeholder="例如：适合普通网吧客户" value="${esc(w.description)}"><span class="field-hint">可选</span></div>
            <div class="field field-md"><label for="rule-wizard-cycle">套餐类型 / 周期</label><select id="rule-wizard-cycle">${billingCycleOptions(w.cycleMode)}</select>
              <div class="subtle">周期套餐在自然周/月/季度/年结束后自动清零并恢复；流量套餐（不限时间）用完为止。</div></div>
          </div>`;
      } else if (step === 2) {
        const unlimitedLabel = w.cycleMode === 'none' ? '总流量配额' : '每周期流量配额';
        panel = `<div class="drawer-section">
            <h3>流量配额与限速</h3>
            <div class="field field-sm"><label for="rule-wizard-quota">${esc(unlimitedLabel)}</label><input id="rule-wizard-quota" type="number" min="0" step="0.01" value="${esc(w.quotaGb)}"><span class="field-hint">GiB；0 = 不限量。</span></div>
            <div class="field-row">
              <div class="field field-md"><label for="rule-wizard-upload">上行限制</label><div class="unit-input"><input id="rule-wizard-upload" type="number" min="0" step="1" value="${esc(w.upload)}"><select id="rule-wizard-upload-unit" data-prev-unit="${esc(w.uploadUnit || 'mbps')}" aria-label="上行限速单位">${rateUnitOptions(w.uploadUnit)}</select></div><span class="field-hint">0 = 不限速</span></div>
              <div class="field field-md"><label for="rule-wizard-download">下行限制</label><div class="unit-input"><input id="rule-wizard-download" type="number" min="0" step="1" value="${esc(w.download)}"><select id="rule-wizard-download-unit" data-prev-unit="${esc(w.downloadUnit || 'mbps')}" aria-label="下行限速单位">${rateUnitOptions(w.downloadUnit)}</select></div><span class="field-hint">0 = 不限速</span></div>
            </div>
            <div class="subtle">配额是流量（双向之和，达到后自动停用该用户，新周期后恢复）。限速是带宽速率，右侧可选单位：1 Mbps（兆） = 1000 kbit/s，10 兆宽带填 10 Mbps（约 1.25 MB/s）；0 表示不限速。</div>
          </div>`;
      } else {
        panel = `<div class="drawer-section">
            <h3>流量单价与确认</h3>
            <div class="field field-sm"><label for="rule-wizard-price">流量单价</label><input id="rule-wizard-price" type="number" min="0" step="0.01" value="${esc(w.price)}">
              <span class="field-hint">元/GiB；0 = 不按金额扣费。大于 0 时按实际用量从用户预付费余额里扣费，余额不足会自动停用。</span></div>
            <div class="notice" id="rule-wizard-summary" aria-live="polite"></div>
          </div>`;
      }
      $('#drawer-body').innerHTML = `${stepsHtml}${panel}
        <p class="form-error" id="rule-wizard-error" role="alert"></p>
        <div class="wizard-actions">
          <button type="button" id="rule-wizard-cancel">取消</button>
          ${step > 1 ? '<button type="button" id="rule-wizard-prev">上一步</button>' : ''}
          ${step < 3 ? '<button type="button" class="primary" id="rule-wizard-next">下一步</button>' : '<button type="button" class="primary" id="rule-wizard-create">创建规则</button>'}
        </div>`;

      const nameEl = $('#rule-wizard-name');
      if (nameEl) nameEl.addEventListener('input', () => { w.name = nameEl.value; S.drawerDirty = true; });
      const descEl = $('#rule-wizard-desc');
      if (descEl) descEl.addEventListener('input', () => { w.description = descEl.value; S.drawerDirty = true; });
      const cycleEl = $('#rule-wizard-cycle');
      if (cycleEl) cycleEl.addEventListener('change', () => { w.cycleMode = cycleEl.value; S.drawerDirty = true; });
      const quotaEl = $('#rule-wizard-quota');
      if (quotaEl) quotaEl.addEventListener('input', () => { w.quotaGb = quotaEl.value; S.drawerDirty = true; });
      const upEl = $('#rule-wizard-upload');
      if (upEl) upEl.addEventListener('input', () => { w.upload = upEl.value; S.drawerDirty = true; });
      const downEl = $('#rule-wizard-download');
      if (downEl) downEl.addEventListener('input', () => { w.download = downEl.value; S.drawerDirty = true; });
      const upUnitEl = $('#rule-wizard-upload-unit');
      if (upUnitEl) upUnitEl.addEventListener('change', () => { convertRateInput('rule-wizard-upload', 'rule-wizard-upload-unit', 'upload', 'uploadUnit'); S.drawerDirty = true; });
      const downUnitEl = $('#rule-wizard-download-unit');
      if (downUnitEl) downUnitEl.addEventListener('change', () => { convertRateInput('rule-wizard-download', 'rule-wizard-download-unit', 'download', 'downloadUnit'); S.drawerDirty = true; });
      const priceEl = $('#rule-wizard-price');
      if (priceEl) priceEl.addEventListener('input', () => { w.price = priceEl.value; ruleWizardSummary(); S.drawerDirty = true; });
      if (step === 3) ruleWizardSummary();
      $('#rule-wizard-cancel').addEventListener('click', requestCloseDrawer);
      const prevBtn = $('#rule-wizard-prev');
      if (prevBtn) prevBtn.addEventListener('click', () => { w.step = Math.max(1, step - 1); renderDrawer(); });
      const nextBtn = $('#rule-wizard-next');
      if (nextBtn) nextBtn.addEventListener('click', () => {
        if (!validateRuleWizardStep(step)) return;
        w.step = step + 1;
        renderDrawer();
      });
      const createBtn = $('#rule-wizard-create');
      if (createBtn) createBtn.addEventListener('click', submitRuleWizard);
      if (step === 1) setTimeout(() => { const el = $('#rule-wizard-name'); if (el) el.focus(); }, 20);
    }

    function validateRuleWizardStep(step) {
      const w = S.ruleWizard || {};
      const err = $('#rule-wizard-error');
      const fail = (msg) => { if (err) err.textContent = msg; return false; };
      if (step === 1) {
        if (!String(w.name || '').trim()) return fail('请填写规则名称');
        if (String(w.name).trim().length > 40) return fail('规则名称最多 40 个字符');
      } else if (step === 2) {
        const quota = Number(w.quotaGb || 0);
        const up = Number(w.upload || 0);
        const down = Number(w.download || 0);
        if (!Number.isFinite(quota) || quota < 0) return fail('流量配额不能为负数');
        if (!Number.isFinite(up) || up < 0 || !Number.isFinite(down) || down < 0) return fail('带宽限制不能为负数');
      } else {
        if (!Number.isFinite(Number(w.price || 0)) || Number(w.price || 0) < 0) return fail('流量单价不能为负数');
      }
      if (err) err.textContent = '';
      return true;
    }

    async function submitRuleWizard() {
      const w = S.ruleWizard;
      if (!w) return;
      if (!validateRuleWizardStep(1) || !validateRuleWizardStep(2) || !validateRuleWizardStep(3)) return;
      const btn = $('#rule-wizard-create');
      if (btn) btn.disabled = true;
      const payload = {
        name: String(w.name || '').trim(),
        description: String(w.description || '').trim(),
        quota_bytes: Math.round(Number(w.quotaGb || 0) * 1073741824),
        cycle_mode: w.cycleMode || 'month',
        cycle_days: 0,
        upload_kbps: rateToKbps(w.upload, w.uploadUnit),
        download_kbps: rateToKbps(w.download, w.downloadUnit),
        price_per_gb_cents: Math.round(Number(w.price || 0) * 100)
      };
      try {
        await api('/api/billing/rules', { method: 'POST', body: JSON.stringify(payload) });
        S.ruleWizard = null;
        closeDrawer();
        showToast('计费规则已创建', 'success');
        await loadData();
      } catch (e) {
        const err = $('#rule-wizard-error');
        if (err) err.textContent = e.message;
      } finally {
        if (btn) btn.disabled = false;
      }
    }

    async function saveBillingRule(ev) {
      ev.preventDefault();
      const isEdit = S.drawer && S.drawer.mode === 'rule-edit';
      const err = $('#rule-error');
      if (err) err.textContent = '';
      const fail = (msg) => { if (err) err.textContent = msg; };
      const name = $('#rule-name').value.trim();
      const description = $('#rule-description').value.trim();
      const cycleMode = $('#rule-cycle-mode').value;
      const cycleDays = Math.round(Number($('#rule-cycle-days').value || 0));
      const quotaGB = Number($('#rule-quota').value || 0);
      const upload = Number($('#rule-upload').value || 0);
      const download = Number($('#rule-download').value || 0);
      const priceYuan = Number($('#rule-price').value || 0);
      if (!name) return fail('请填写规则名称');
      if (cycleMode === 'custom' && (!Number.isFinite(cycleDays) || cycleDays < 1 || cycleDays > 366)) return fail('自定义周期需要 1 到 366 天');
      if (!Number.isFinite(quotaGB) || quotaGB < 0) return fail('流量配额不能为负数');
      if (!Number.isFinite(upload) || upload < 0 || !Number.isFinite(download) || download < 0) return fail('带宽限制不能为负数');
      if (!Number.isFinite(priceYuan) || priceYuan < 0) return fail('流量单价不能为负数');
      const payload = {
        name, description, quota_bytes: Math.round(quotaGB * 1073741824),
        cycle_mode: cycleMode, cycle_days: cycleMode === 'custom' ? cycleDays : 0,
        upload_kbps: rateToKbps(upload, ($('#rule-upload-unit') || {}).value || 'mbps'), download_kbps: rateToKbps(download, ($('#rule-download-unit') || {}).value || 'mbps'),
        price_per_gb_cents: Math.round(priceYuan * 100)
      };
      try {
        const url = isEdit ? '/api/billing/rules/' + encodeURIComponent(S.drawer.ruleId) : '/api/billing/rules';
        const res = await api(url, { method: isEdit ? 'PUT' : 'POST', body: JSON.stringify(payload) });
        closeDrawer();
        showToast(isEdit ? `规则已保存${res.updated_users ? `，已同步 ${res.updated_users} 个用户` : ''}` : '计费规则已创建', 'success');
        await loadData();
      } catch (e) {
        fail(e.message);
      }
    }

    async function deleteBillingRule(ruleId) {
      const rule = billingRuleById(ruleId);
      if (!rule) return;
      const ok = await confirmDialog('删除计费规则“' + rule.name + '”？', '只有未套用到用户的规则可以删除；如果仍有用户使用，请先在用户计费中改派或取消套用。', '删除规则');
      if (!ok) return;
      try {
        await api('/api/billing/rules/' + encodeURIComponent(ruleId), { method: 'DELETE' });
        showToast('计费规则已删除', 'success');
        await loadData();
      } catch (e) {
        showToast(e.message, 'error');
      }
    }



export {
  billingRuleById,
  normalizeBillingCycleMode,
  billingCycleText,
  billingCycleOptions,
  convertRateInput,
  billingRuleSummary,
  billingRuleOptions,
  renderBilling,
  openRuleDrawer,
  renderRuleDrawer,
  ruleWizardDefault,
  ruleWizardSummary,
  renderRuleWizard,
  validateRuleWizardStep,
  submitRuleWizard,
  saveBillingRule,
  deleteBillingRule,
};
