    // 首次进入向导（4 步）：修改密码与安全入口 → 启用服务 → 计费规则 → 测试用户。

import { esc, rateUnitOptions, serviceDescText } from './pure.js';
import { S, serviceDefs, protocolName, $, api, showApp, loadData } from './core.js';

    const SETUP_STEPS = [
      { n: 1, title: '管理员密码与安全入口' },
      { n: 2, title: '启用的服务' },
      { n: 3, title: '计费规则' },
      { n: 4, title: '测试用户' }
    ];
    const SETUP_ENTRY_ALPHABET = 'abcdefghjkmnpqrstuvwxyz23456789';

    function setupRandomEntry() {
      let out = '';
      const buf = new Uint8Array(8);
      (window.crypto || window.msCrypto).getRandomValues(buf);
      for (let i = 0; i < buf.length; i++) out += SETUP_ENTRY_ALPHABET[buf[i] % SETUP_ENTRY_ALPHABET.length];
      return out;
    }

    function setupRandomPSK() {
      const chars = 'ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789';
      let out = '';
      const buf = new Uint8Array(20);
      (window.crypto || window.msCrypto).getRandomValues(buf);
      for (let i = 0; i < buf.length; i++) out += chars[buf[i] % chars.length];
      return out;
    }

    function setupRandomUsername() {
      let out = 'test';
      const buf = new Uint8Array(4);
      (window.crypto || window.msCrypto).getRandomValues(buf);
      for (let i = 0; i < buf.length; i++) out += SETUP_ENTRY_ALPHABET[buf[i] % SETUP_ENTRY_ALPHABET.length];
      return out;
    }

    function setupRandomUserPass() {
      const chars = 'ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789';
      let out = '';
      const buf = new Uint8Array(12);
      (window.crypto || window.msCrypto).getRandomValues(buf);
      for (let i = 0; i < buf.length; i++) out += chars[buf[i] % chars.length];
      return out;
    }

    function showSetup(reconfigure) {
      const view = $('#setup-view');
      if (!view) return;
      $('#login-view').hidden = true;
      $('#app').hidden = true;
      view.hidden = false;
      document.body.classList.add('setup-active');
      if (!S.setup) S.setup = { step: 1, data: null, rules: [], addedRule: '', addedUser: '', error: '', busy: false, reconfigure: !!reconfigure };
      const sub = view.querySelector('.brand-sub');
      if (sub) sub.textContent = S.setup.reconfigure ? '配置向导' : '首次设置向导';
      loadSetupState();
    }

    function hideSetup() {
      const view = $('#setup-view');
      if (view) view.hidden = true;
      document.body.classList.remove('setup-active');
    }

    async function loadSetupState() {
      try {
        const [data, rules, status] = await Promise.all([
          api('/api/setup'),
          api('/api/billing/rules').catch(() => ({ rules: [] })),
          api('/api/status').catch(() => null)
        ]);
        if (status) S.status = status;
        S.setup.data = data;
        S.setup.rules = (rules && rules.rules) || [];
        if (data && data.setup_completed && !S.setup.reconfigure) { // 已在其他标签页完成
          hideSetup(); S.setup = null; showApp(); await loadData();
          return;
        }
        renderSetup();
      } catch (e) {
        S.setup.error = e.message;
        renderSetup();
      }
    }

    function setupStepBar(cur) {
      return `<ol class="setup-stepbar">${SETUP_STEPS.map((s) => `<li class="setup-step ${cur === s.n ? 'current' : cur > s.n ? 'done' : ''}"><span class="setup-step-num">${cur > s.n ? '✓' : s.n}</span><span class="setup-step-title">${esc(s.title)}</span></li>`).join('')}</ol>`;
    }

    function renderSetup() {
      const body = $('#setup-body');
      if (!body || !S.setup) return;
      const st = S.setup;
      const d = st.data || {};
      const err = $('#setup-error');
      if (err) err.textContent = st.error || '';
      const step = st.step;
      let html = '';
      if (!st.data) {
        html = '<p class="subtle">正在读取设置状态…</p>';
      } else if (step === 1) {
        const host = d.host || location.hostname;
        const port = d.panel_port || Number(location.port) || 80;
        const needPw = !!d.initial_password;
        const pwBlock = (needPw || st.reconfigure)
          ? `<p class="subtle">${needPw ? '当前使用的是安装时随机生成的管理员密码，请设置一个新密码。' : '如需修改管理员密码请填写，留空则保持当前密码。'}</p>
               <div class="field field-md"><label for="setup-new-password">新管理员密码</label><input id="setup-new-password" type="password" autocomplete="new-password" placeholder="4-64 位，不含空白/引号/反斜杠${needPw ? '' : '，留空保持'}" ${needPw ? 'required' : ''}></div>
               <div class="field field-md"><label for="setup-new-password2">确认新密码</label><input id="setup-new-password2" type="password" autocomplete="new-password" ${needPw ? 'required' : ''}></div>`
          : `<p class="subtle">管理员密码已设置。</p>`;
        html = `<form id="setup-step1-form" autocomplete="off">
          <h2>第 1 步 · 管理员密码与安全入口</h2>
          ${pwBlock}
          <div class="setup-entry-block">
            <label class="switch"><input type="checkbox" id="setup-entry-enabled" ${d.entry_enabled ? 'checked' : ''}><span class="switch-track"></span><span><strong>启用安全入口</strong></span></label>
            <span class="field-hint">只有地址后带上安全入口才能打开面板。</span>
            <div class="field field-md"><label for="setup-entry-path">安全入口</label><div class="password-input-line"><input id="setup-entry-path" type="text" spellcheck="false" autocomplete="off" value="${esc(d.entry_path || '')}" placeholder="例如 ${esc(setupRandomEntry())}"><button type="button" id="setup-entry-gen">随机生成</button></div><span class="field-hint">6-32 位小写字母或数字；随机生成 8 位</span></div>
            <div class="subtle">安全访问地址：<code id="setup-entry-url">${esc(d.entry_url || '')}</code>。访问 <code>http://${esc(host)}:${esc(String(port))}/</code>（不带入口）会返回 404。之后可在「设置 → 安全入口」里修改或关闭。</div>
          </div>
          <div class="setup-actions"><button type="submit" class="primary" id="setup-step1-next">下一步</button></div>
        </form>`;
      } else if (step === 2) {
        const es = d.enabled_services || { openvpn: true, l2tp: true, wireguard: true };
        html = `<form id="setup-step2-form">
          <h2>第 2 步 · 选择要启用的服务</h2>
          <p class="subtle">勾选的协议会开机自启并立即启动；未勾选的会被停止并取消开机自启，之后可在「服务」页随时开启。</p>
          <div class="setup-service-list">
            ${['openvpn', 'l2tp', 'wireguard'].map((k) => `<label class="service-check setup-service-item"><input type="checkbox" data-setup-svc="${k}" ${es[k] ? 'checked' : ''}><span><strong>${esc(serviceDefs[k].name)}</strong><em>${esc(serviceDescText(k, S.status))}</em></span></label>`).join('')}
          </div>
          <p class="subtle">监听端口${st.reconfigure ? '' : '（安装时已随机分配非常用端口）'}：OpenVPN ${esc(String(d.openvpn_port || ''))} · L2TP ${esc(String(d.l2tp_port || ''))} · WireGuard ${esc(String(d.wireguard_port || ''))}。之后可在「服务」页逐个修改。</p>
          <div class="setup-actions"><button type="button" id="setup-step2-back">上一步</button><button type="submit" class="primary" id="setup-step2-next">下一步</button></div>
        </form>`;
      } else if (step === 3) {
        html = `<form id="setup-step3-form">
          <h2>第 3 步 · 添加计费规则</h2>
          <p class="subtle">已有 ${st.rules.length} 条规则（含系统默认规则）。可在这里再加一条，也可以留空直接点「下一步」。</p>
          ${st.addedRule ? `<div class="notice setup-ok">已添加规则「${esc(st.addedRule)}」，可继续添加或进入下一步。</div>` : ''}
          <div class="field-row">
            <div class="field field-md"><label for="setup-rule-name">规则名称</label><input id="setup-rule-name" type="text" placeholder="如 月付 100G" autocomplete="off"></div>
            <div class="field field-md"><label for="setup-rule-cycle">周期</label><select id="setup-rule-cycle">
              <option value="month">每月</option><option value="quarter">每季</option><option value="year">每年</option><option value="week">每周</option><option value="custom">自定义天数</option><option value="none">不限周期（流量套餐）</option>
            </select></div>
            <div class="field field-sm" id="setup-rule-days-field" hidden><label for="setup-rule-days">自定义天数</label><input id="setup-rule-days" type="number" min="1" max="366" step="1" value="30"><span class="field-hint">1-366</span></div>
          </div>
          <div class="field-row">
            <div class="field field-sm"><label for="setup-rule-quota">流量配额</label><input id="setup-rule-quota" type="number" min="0" step="0.1" value="100"><span class="field-hint">GiB，0 = 不限</span></div>
            <div class="field field-sm"><label for="setup-rule-price">单价</label><input id="setup-rule-price" type="number" min="0" step="0.01" value="0"><span class="field-hint">元/GB，0 = 不计费</span></div>
          </div>
          <div class="field-row">
            <div class="field field-md"><label for="setup-rule-up">上行限速</label><div class="unit-input"><input id="setup-rule-up" type="number" min="0" step="0.1" value="0"><select id="setup-rule-up-unit">${rateUnitOptions('Mbps')}</select></div><span class="field-hint">0 = 不限</span></div>
            <div class="field field-md"><label for="setup-rule-down">下行限速</label><div class="unit-input"><input id="setup-rule-down" type="number" min="0" step="0.1" value="0"><select id="setup-rule-down-unit">${rateUnitOptions('Mbps')}</select></div><span class="field-hint">0 = 不限</span></div>
          </div>
          <div class="setup-actions">
            <button type="button" id="setup-rule-add" class="push-left">添加这条规则</button>
            <button type="button" id="setup-step3-back">上一步</button>
            <button type="submit" class="primary" id="setup-step3-next">下一步</button>
          </div>
        </form>`;
      } else if (step === 4) {
        const es = d.enabled_services || { openvpn: true, l2tp: true, wireguard: true };
        const enabledKeys = ['openvpn', 'l2tp', 'wireguard'].filter((k) => es[k]);
        html = `<form id="setup-step4-form">
          <h2>第 4 步 · 添加测试用户</h2>
          <p class="subtle">创建后会开放已启用的协议：${enabledKeys.map((k) => esc(protocolName[k])).join('、') || '无'}。也可以留空直接点「完成」，稍后在「用户」页添加。</p>
          ${st.addedUser ? `<div class="notice setup-ok">已创建测试用户「${esc(st.addedUser)}」，认证信息可在「用户」页一键复制。</div>` : ''}
          <div class="field-row">
            <div class="field field-md"><label for="setup-user-name">用户名</label><input id="setup-user-name" type="text" placeholder="2-32 位字母/数字/_ . -" autocomplete="off"></div>
            <div class="field field-md"><label for="setup-user-pass">密码</label><input id="setup-user-pass" type="text" placeholder="4-64 位" autocomplete="off" value="${esc(st.userPass || '')}"></div>
          </div>
          <div class="actions-inline">
            <button type="button" id="setup-user-gen">随机生成</button>
            <span class="subtle">一次生成用户名、密码${es.l2tp ? '和 L2TP PSK' : ''}。</span>
          </div>
          <div class="field field-md"><label for="setup-user-rule">计费规则</label><select id="setup-user-rule"><option value="">不绑定规则（不限量）</option>${st.rules.map((r) => `<option value="${esc(r.id)}">${esc(r.name)}</option>`).join('')}</select></div>
          ${es.l2tp ? `<div class="field field-md"><label for="setup-user-l2tp-psk">该用户 L2TP 预共享密钥</label><input id="setup-user-l2tp-psk" type="text" spellcheck="false" autocomplete="off" value="${esc(st.userPSK || setupRandomPSK())}"><span class="field-hint">8-64 位</span></div>` : ''}
          <div class="field field-md"><label for="setup-user-note">备注</label><input id="setup-user-note" type="text" placeholder="如 测试账号" autocomplete="off"><span class="field-hint">可选</span></div>
          <div class="setup-actions">
            <button type="button" id="setup-user-add" class="push-left">添加这个用户</button>
            <button type="button" id="setup-step4-back">上一步</button>
            <button type="submit" class="primary" id="setup-step4-done">完成</button>
          </div>
        </form>`;
      }
      const stepsEl = $('#setup-steps');
      if (stepsEl) stepsEl.innerHTML = st.data ? setupStepBar(step) : '';
      body.innerHTML = (st.reconfigure ? '<div class="setup-reconfigure-bar"><button type="button" id="setup-cancel">返回控制台</button></div>' : '') + html;
      bindSetupStep(step);
    }

    function setupGoStep(step) {
      if (!S.setup) return;
      S.setup.step = step;
      S.setup.error = '';
      renderSetup();
      const view = $('#setup-view');
      if (view && view.scrollIntoView) view.scrollIntoView({ block: 'start' });
    }

    function setupFail(msg) {
      S.setup.error = msg || '操作失败';
      const err = $('#setup-error');
      if (err) err.textContent = S.setup.error;
    }

    function bindSetupStep(step) {
      const st = S.setup;
      const d = st.data || {};
      const cancel = $('#setup-cancel');
      if (cancel) cancel.addEventListener('click', () => { S.setup = null; hideSetup(); showApp(); loadData(); });
      const busy = (on) => { st.busy = on; document.querySelectorAll('#setup-body button').forEach((b) => { b.disabled = on; }); };
      if (step === 1) {
        const enabledBox = $('#setup-entry-enabled');
        const pathInput = $('#setup-entry-path');
        const urlEl = $('#setup-entry-url');
        const syncUrl = () => {
          if (!urlEl) return;
          const host = d.host || location.hostname;
          const port = d.panel_port || Number(location.port) || 80;
          urlEl.textContent = (enabledBox && enabledBox.checked && pathInput && pathInput.value.trim())
            ? `http://${host}:${port}/${pathInput.value.trim().toLowerCase()}` : '（安全入口未启用）';
        };
        if (enabledBox) enabledBox.addEventListener('change', syncUrl);
        if (pathInput) pathInput.addEventListener('input', syncUrl);
        const gen = $('#setup-entry-gen');
        if (gen) gen.addEventListener('click', () => { if (pathInput) pathInput.value = setupRandomEntry(); syncUrl(); });
        const form = $('#setup-step1-form');
        if (form) form.addEventListener('submit', async (ev) => {
          ev.preventDefault();
          st.error = '';
          const needPw = !!d.initial_password;
          const pw = ($('#setup-new-password') || {}).value || '';
          const pw2 = ($('#setup-new-password2') || {}).value || '';
          const wantPw = needPw || (st.reconfigure && !!pw);
          if (wantPw) {
            if (!pw) return setupFail('请输入新密码');
            if (pw.length < 4 || pw.length > 64 || /[\s"'\\]/.test(pw)) return setupFail('新密码长度 4-64，且不能含空白、引号或反斜杠');
            if (pw !== pw2) return setupFail('两次输入的新密码不一致');
          }
          const enabled = !!(enabledBox && enabledBox.checked);
          let path = pathInput ? pathInput.value.trim().toLowerCase() : '';
          if (enabled && !validEntryPathInput(path)) return setupFail('安全入口需为 6-32 位小写字母或数字（可点“随机生成”）');
          busy(true);
          try {
            if (wantPw) {
              await api('/api/setup/password', { method: 'POST', body: JSON.stringify({ new_password: pw }) });
              d.initial_password = false;
            }
            const res = await api('/api/security/entry', { method: 'PUT', body: JSON.stringify({ enabled, path }) });
            d.entry_enabled = res.enabled; d.entry_path = res.path; d.entry_url = res.url || '';
            setupGoStep(2);
          } catch (e) { setupFail(e.message); } finally { busy(false); }
        });
      } else if (step === 2) {
        const back = $('#setup-step2-back'); if (back) back.addEventListener('click', () => setupGoStep(1));
        const form = $('#setup-step2-form');
        if (form) form.addEventListener('submit', async (ev) => {
          ev.preventDefault();
          st.error = '';
          const services = {};
          document.querySelectorAll('[data-setup-svc]').forEach((el) => { services[el.dataset.setupSvc] = el.checked; });
          if (!Object.values(services).some(Boolean)) return setupFail('至少启用一个服务');
          busy(true);
          try {
            const res = await api('/api/setup/services', { method: 'POST', body: JSON.stringify({ services }) });
            d.enabled_services = res.enabled_services || services;
            setupGoStep(3);
          } catch (e) { setupFail(e.message); } finally { busy(false); }
        });
      } else if (step === 3) {
        const cycle = $('#setup-rule-cycle');
        const daysField = $('#setup-rule-days-field');
        const syncDays = () => { if (daysField && cycle) daysField.hidden = cycle.value !== 'custom'; };
        if (cycle) cycle.addEventListener('change', syncDays);
        syncDays();
        const collectRule = () => {
          const name = (($('#setup-rule-name') || {}).value || '').trim();
          if (!name) throw new Error('请填写规则名称');
          const quotaGiB = Number((($('#setup-rule-quota') || {}).value) || 0);
          if (!(quotaGiB >= 0)) throw new Error('流量配额格式错误');
          const price = Number((($('#setup-rule-price') || {}).value) || 0);
          const payload = {
            name,
            cycle_mode: cycle ? cycle.value : 'month',
            cycle_days: cycle && cycle.value === 'custom' ? Number((($('#setup-rule-days') || {}).value) || 0) : 0,
            quota_bytes: Math.round(quotaGiB * 1073741824),
            upload_kbps: rateToKbps((($('#setup-rule-up') || {}).value) || 0, (($('#setup-rule-up-unit') || {}).value) || 'Mbps'),
            download_kbps: rateToKbps((($('#setup-rule-down') || {}).value) || 0, (($('#setup-rule-down-unit') || {}).value) || 'Mbps'),
            price_per_gb_cents: Math.round(price * 100)
          };
          return payload;
        };
        const addBtn = $('#setup-rule-add');
        if (addBtn) addBtn.addEventListener('click', async () => {
          st.error = '';
          let payload;
          try { payload = collectRule(); } catch (e) { return setupFail(e.message); }
          busy(true);
          try {
            const res = await api('/api/billing/rules', { method: 'POST', body: JSON.stringify(payload) });
            const rule = (res && res.rule) || { id: '', name: payload.name };
            st.rules.push(rule);
            st.addedRule = rule.name || payload.name;
            setupGoStep(3);
          } catch (e) { setupFail(e.message); } finally { busy(false); }
        });
        const back = $('#setup-step3-back'); if (back) back.addEventListener('click', () => setupGoStep(2));
        const form = $('#setup-step3-form');
        if (form) form.addEventListener('submit', async (ev) => {
          ev.preventDefault();
          st.error = '';
          const ruleName = (($('#setup-rule-name') || {}).value || '').trim();
          if (!ruleName) { setupGoStep(4); return; }
          let payload;
          try { payload = collectRule(); } catch (e) { return setupFail(e.message); }
          busy(true);
          try {
            const res = await api('/api/billing/rules', { method: 'POST', body: JSON.stringify(payload) });
            const rule = (res && res.rule) || { id: '', name: payload.name };
            st.rules.push(rule);
            st.addedRule = rule.name || payload.name;
            setupGoStep(4);
          } catch (e) { setupFail(e.message); } finally { busy(false); }
        });
      } else if (step === 4) {
        const es = d.enabled_services || { openvpn: true, l2tp: true, wireguard: true };
        const enabledKeys = ['openvpn', 'l2tp', 'wireguard'].filter((k) => es[k]);
        const back = $('#setup-step4-back'); if (back) back.addEventListener('click', () => setupGoStep(3));
        const collectUser = () => {
          const username = (($('#setup-user-name') || {}).value || '').trim();
          const password = (($('#setup-user-pass') || {}).value || '').trim();
          if (!username) throw new Error('请填写用户名');
          if (!/^[A-Za-z0-9_.-]{2,32}$/.test(username)) throw new Error('用户名需为 2-32 位字母、数字或 _ . -');
          if (!password) throw new Error('请填写密码');
          if (password.length < 4 || password.length > 64 || /[\s"'\\]/.test(password)) throw new Error('密码长度 4-64，且不能含空白、引号或反斜杠');
          const pskEl = $('#setup-user-l2tp-psk');
          const payload = {
            username, password,
            allowed_services: enabledKeys,
            max_sessions: 1,
            note: (($('#setup-user-note') || {}).value || '').trim(),
            billing_rule_id: (($('#setup-user-rule') || {}).value || '')
          };
          if (es.l2tp) payload.l2tp_psk = pskEl ? pskEl.value.trim() : '';
          return payload;
        };
        const gen = $('#setup-user-gen');
        if (gen) gen.addEventListener('click', () => {
          const nameEl = $('#setup-user-name'), passEl = $('#setup-user-pass'), pskEl = $('#setup-user-l2tp-psk');
          if (nameEl) nameEl.value = setupRandomUsername();
          if (passEl) passEl.value = setupRandomUserPass();
          if (pskEl) pskEl.value = setupRandomPSK();
        });
        const addBtn = $('#setup-user-add');
        if (addBtn) addBtn.addEventListener('click', async () => {
          st.error = '';
          let payload;
          try { payload = collectUser(); } catch (e) { return setupFail(e.message); }
          busy(true);
          try {
            await api('/api/users', { method: 'POST', body: JSON.stringify(payload) });
            st.addedUser = payload.username;
            st.userPass = '';
            setupGoStep(4);
          } catch (e) { setupFail(e.message); } finally { busy(false); }
        });
        const finish = async (withUser) => {
          st.error = '';
          let payload = null;
          if (withUser) {
            const name = (($('#setup-user-name') || {}).value || '').trim();
            const pass = (($('#setup-user-pass') || {}).value || '').trim();
            if (name || pass) {
              try { payload = collectUser(); } catch (e) { return setupFail(e.message); }
              if (st.addedUser === payload.username) payload = null;
            }
          }
          busy(true);
          try {
            if (payload) {
              await api('/api/users', { method: 'POST', body: JSON.stringify(payload) });
              st.addedUser = payload.username;
            }
            await api('/api/setup/complete', { method: 'POST', body: JSON.stringify({}) });
            const wasRe = st.reconfigure;
            S.setup = null;
            hideSetup();
            showApp();
            goPage('overview');
            await loadData();
            showToast(wasRe ? '配置已更新' : '初始设置完成，已进入项目概览', 'success');
          } catch (e) { setupFail(e.message); busy(false); }
        };
        const form = $('#setup-step4-form');
        if (form) form.addEventListener('submit', (ev) => { ev.preventDefault(); finish(true); });
      }
    }


export {
  SETUP_STEPS,
  SETUP_ENTRY_ALPHABET,
  setupRandomEntry,
  setupRandomPSK,
  setupRandomUsername,
  setupRandomUserPass,
  showSetup,
  hideSetup,
  loadSetupState,
  setupStepBar,
  renderSetup,
  setupGoStep,
  setupFail,
  bindSetupStep,
};
