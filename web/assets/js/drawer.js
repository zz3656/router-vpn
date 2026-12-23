    function renderDrawer() {
      if (!S.drawer) return closeDrawer();
      if (S.drawer.mode === 'rule-add' || S.drawer.mode === 'rule-edit') { renderRuleDrawer(); return; }
      const isAdd = S.drawer.mode === 'add';
      const user = isAdd ? null : S.users.find((u) => u.username === S.drawer.username);
      if (!isAdd && !user) return closeDrawer();
      $('#drawer-title').textContent = isAdd ? '添加用户' : user.username;
      $('#drawer-sub').textContent = isAdd ? '选择开通的服务并设置拨号限制' : '用户详情与接入配置';
      const body = $('#drawer-body');
      if (isAdd) {
        body.innerHTML = `<form class="stack" id="add-user-form">
          <div class="form-section-title">接入凭据</div>
          <div class="field"><label for="new-user-name">用户名</label><input id="new-user-name" autocomplete="off" placeholder="2-32 位字母、数字、下划线、点或横线" value="${esc(generateRandomUsername())}" required></div>
          <div class="field"><label for="new-user-password">初始密码</label><div class="password-input-line"><input id="new-user-password" type="password" autocomplete="new-password" placeholder="4-64 位，不含空白和引号" value="${esc(generateRandomPassword())}" required><button type="button" id="new-user-random" title="同时随机生成用户名、密码和 L2TP 预共享密钥">随机</button></div><div class="subtle">点击“随机”会同时生成用户名、密码和 L2TP 预共享密钥。</div></div>
          <div class="field"><label for="new-user-l2tp-psk">L2TP 预共享密钥</label><div class="password-input-line"><input id="new-user-l2tp-psk" type="password" autocomplete="off" placeholder="8-64 位，不含空白、引号或反斜杠" value="${esc(generateRandomPSK())}"><button type="button" id="new-user-psk-toggle">显示</button></div><div class="subtle">仅勾选 L2TP 服务时生效；不勾选 L2TP 时此值不会被使用。</div></div>
          <div class="form-section-title">服务与限制</div>
          <div class="field"><label>开通服务（至少选择一项）</label>
            <div class="service-checks" id="new-user-services">${serviceChecksHtml([], 'new-user-service')}</div>
            <div class="subtle">未勾选的服务不会写入认证或对端配置，账号无法通过该协议连接；勾选后才会生成对应凭据和配置。</div>
          </div>
          <div class="field"><label for="new-user-max-sessions">最大同时拨号数（OpenVPN + L2TP，0 = 不限制）</label><input id="new-user-max-sessions" type="number" min="0" max="100" step="1" value="1"><div class="subtle">同时在线超过此数量时自动断开较早建立的会话；新账号默认 1。</div></div>
          <div class="form-section-title">计费与备注</div>
          <div class="field"><label for="new-user-rule">计费规则</label><select id="new-user-rule">${billingRuleOptions('', '不套用规则（不限量 / 自定义）')}</select>
            <div class="subtle" id="new-user-rule-summary">${esc(billingRuleSummary(null))}</div>
            ${(S.billingRules || []).length ? '' : '<div class="subtle">还没有计费规则，可先到“计费”页创建。</div>'}
          </div>
          <div class="field"><label for="new-user-note">备注</label><input id="new-user-note" maxlength="100" autocomplete="off" placeholder="可选，例如：客户姓名 / 用途 / 到期说明"></div>
          <div class="drawer-form-actions">
            <div class="notice" id="new-user-summary" aria-live="polite"></div>
            <p class="form-error" id="drawer-error" role="alert"></p>
            <div class="dialog-actions"><button type="button" id="drawer-cancel">取消</button><button class="primary" type="submit">创建用户</button></div>
          </div>
        </form>
        <div class="notice">创建用户会生成所选服务的接入凭据：OpenVPN 使用账号密码，L2TP/IPsec 使用 PSK + 账号密码，WireGuard 使用独立密钥。未勾选的服务不可连接。</div>`;
        $('#add-user-form').addEventListener('submit', addUserFromDrawer);
        $('#add-user-form').addEventListener('change', updateNewUserSummary);
        $('#add-user-form').addEventListener('input', updateNewUserSummary);
        updateNewUserSummary();
        const pskToggle = $('#new-user-psk-toggle');
        if (pskToggle) pskToggle.addEventListener('click', () => {
          const input = $('#new-user-l2tp-psk');
          if (!input) return;
          const hidden = input.type === 'password';
          input.type = hidden ? 'text' : 'password';
          pskToggle.textContent = hidden ? '隐藏' : '显示';
        });
        const randomBtn = $('#new-user-random');
        if (randomBtn) randomBtn.addEventListener('click', () => {
          $('#new-user-name').value = generateRandomUsername();
          $('#new-user-password').value = generateRandomPassword();
          $('#new-user-password').type = 'text';
          if ($('#new-user-l2tp-psk')) $('#new-user-l2tp-psk').value = generateRandomPSK();
        });
        const newRuleSelect = $('#new-user-rule');
        if (newRuleSelect) newRuleSelect.addEventListener('change', updateNewUserRuleSummary);
        $('#drawer-cancel').addEventListener('click', closeDrawer);
        setTimeout(() => $('#new-user-name').focus(), 20);
        return;
      }
      const uu = (S.usage && S.usage[user.username]) || {};
      const quota = Number((uu.quota_bytes != null ? uu.quota_bytes : user.quota_bytes) || 0);
      const total = Number(uu.total_bytes || 0);
      const pct = quota > 0 ? Math.min(100, total * 100 / quota) : 0;
      const cycleMode = uu.cycle_mode || user.cycle_mode || 'month';
      const cycleDays = uu.cycle_days || user.cycle_days || 30;
      const cycleAnchor = uu.cycle_anchor || user.cycle_anchor || '';
      const priceCents = Number((uu.price_per_gb_cents != null ? uu.price_per_gb_cents : user.price_per_gb_cents) || 0);
      const balanceCents = Number((uu.balance_cents != null ? uu.balance_cents : user.balance_cents) || 0);
      const uploadKbps = Number((uu.upload_kbps != null ? uu.upload_kbps : user.upload_kbps) || 0);
      const downloadKbps = Number((uu.download_kbps != null ? uu.download_kbps : user.download_kbps) || 0);
      const quotaGB = quota > 0 ? (quota / 1073741824).toFixed(2).replace(/\.?0+$/, '') : '0';
      const priceYuan = (priceCents / 100).toFixed(2);
      const barCls = quota > 0 && total >= quota ? 'over' : quota > 0 && pct >= 80 ? 'warn' : '';
      const cycleText = billingCycleText(cycleMode, cycleDays);
      const periodText = cycleMode === 'none' ? '长期有效（不按周期清零）' : (uu.period_start ? `${fmtTime(uu.period_start)} 至 ${fmtTime(uu.period_end)}` : '尚未产生记录');
      const disabledText = !user.enabled && user.disabled_reason === 'quota' ? '已因流量配额用尽自动停用'
        : !user.enabled && user.disabled_reason === 'balance' ? '已因预付费余额不足自动停用' : '';
      const ruleId = user.billing_rule_id || uu.billing_rule_id || '';
      const ruleLocked = ruleId ? ' disabled' : '';
      const currentRule = billingRuleById(ruleId);
      const ruleSummary = ruleId ? (currentRule ? billingRuleSummary(currentRule) : '规则已删除或不存在，请改选规则或切换为自定义') : '自定义：可直接修改下方周期、配额、带宽和单价。';
      const allowed = userServices(user);
      const openAllowed = allowed.includes('openvpn');
      const l2tpAllowed = allowed.includes('l2tp');
      const wgAllowed = allowed.includes('wireguard');
      const l2tpPSK = user.l2tp_psk || (S.status && S.status.l2tp_psk) || '';
      S.drawerDirty = false;
      const activeUserSessions = (S.sessions || []).filter((sess) => sess.online && sess.username === user.username);
      const activeL2TPSession = activeUserSessions.find((sess) => sess.protocol === 'l2tp');
      const userOnline = activeUserSessions.length > 0;
      const userStatusLabel = !user.enabled ? (disabledText || '已停用') : (userOnline ? '在线' : '离线');
      const userStatusClass = !user.enabled ? 'disabled' : (userOnline ? 'online' : 'offline');
      body.innerHTML = `<div class="drawer-user-summary">
          <span class="badge ${userStatusClass}">${esc(userStatusLabel)}</span>
          <span class="subtle">开通：${esc(allowed.map((svc) => VPN_SERVICE_LABELS[svc]).join(' / ') || '无')}</span>
          ${l2tpAllowed ? `<span class="subtle">L2TP ${esc(activeL2TPSession && activeL2TPSession.tunnel_ip ? activeL2TPSession.tunnel_ip : '动态分配')}</span>` : ''}
          ${wgAllowed ? `<span class="subtle">WireGuard ${esc(user.wg_address || '—')}</span>` : ''}
        </div>
        <div class="drawer-tabs" role="tablist" aria-label="用户详情分区">
          <button type="button" class="drawer-tab" data-drawer-tab="access" role="tab">接入与权限</button>
          <button type="button" class="drawer-tab" data-drawer-tab="billing" role="tab">计费与配额</button>
          <button type="button" class="drawer-tab" data-drawer-tab="credentials" role="tab">凭据与配置</button>
        </div>
        <div class="drawer-panel" data-drawer-panel="access">
          <p class="form-error" id="services-error" role="alert"></p>
          <div class="drawer-section">
            <h3>账号状态</h3>
            <label class="switch"><input type="checkbox" id="user-enabled" ${user.enabled ? 'checked' : ''}><span class="switch-track"></span><span>启用用户</span></label>
            <div class="subtle">${user.enabled ? '当前已启用' : '当前已停用'}${disabledText ? ' · ' + esc(disabledText) : ''}。停用后新连接会被拒绝；状态在点击“保存更改”后生效。</div>
          </div>
          <div class="drawer-section">
            <h3>当前在线会话</h3>
            ${activeUserSessions.length ? `<div class="user-session-list">${activeUserSessions.map((sess) => `<div class="user-session-item"><span class="badge accent">${esc((typeof protocolName !== 'undefined' && protocolName[sess.protocol]) || sess.protocol)}</span><code>${esc(sess.tunnel_ip || '—')}</code><span class="subtle">在线 ${esc(fmtDuration(Number(sess.online_seconds) || 0))}</span><span class="subtle">来源 ${esc(sess.remote_ip || '—')}${sess.remote_port ? ':' + esc(sess.remote_port) : ''}</span></div>`).join('')}</div>` : '<div class="subtle">当前没有在线会话。</div>'}
          </div>
          <div class="drawer-section">
            <h3 id="services-section-title">开通服务与拨号限制</h3>
            <div class="field"><label>开通服务（至少选择一项）</label>
              <div class="service-checks">${serviceChecksHtml(allowed, 'user-service')}</div>
              <div class="subtle">当前开通：${allowed.map((svc) => VPN_SERVICE_LABELS[svc]).join('、')}。未勾选的服务会从认证/对端配置移除，正在使用的该协议会话会被断开。</div>
            </div>
            <div class="field"><label for="user-max-sessions">最大同时拨号数（OpenVPN + L2TP，0 = 不限制）</label><input id="user-max-sessions" type="number" min="0" max="100" step="1" value="${Number(user.max_sessions || 0)}"><div class="subtle">超过上限时系统自动断开较早建立的会话；旧账号未设置时保持原有默认。</div></div>
          </div>
          <div class="drawer-section">
            <h3>备注</h3>
            <div class="field"><label for="user-note">备注信息</label><input id="user-note" maxlength="100" autocomplete="off" value="${esc(user.note || '')}" placeholder="例如：客户姓名 / 用途 / 到期说明"></div>
          </div>
        </div>
        <div class="drawer-panel" data-drawer-panel="billing" hidden>
          <p class="form-error" id="billing-error" role="alert"></p>
          <div class="drawer-section">
            <h3 id="billing-section-title">流量与计费规则</h3>
            <div class="usage-summary">
              <div class="subtle">${esc(cycleText)} · ${esc(periodText)}</div>
              <div style="margin-top:4px"><strong>${fmtBytes(total)}</strong>${quota > 0 ? ` / ${fmtBytes(quota)}（${pct.toFixed(1)}%）` : ' · 不限量'}</div>
              ${quota > 0 ? `<div class="usage-bar ${barCls}"><span style="width:${pct.toFixed(1)}%"></span></div>` : ''}
              <div class="subtle">本期 ↓ ${fmtBytes(uu.rx_bytes || 0)} · ↑ ${fmtBytes(uu.tx_bytes || 0)}</div>
              ${disabledText ? `<div class="subtle danger-text" style="margin-top:4px">${esc(disabledText)}</div>` : ''}
            </div>
            <div class="field"><label for="bill-rule-id">套用计费规则</label>
              <select id="bill-rule-id">${billingRuleOptions(ruleId, ruleId ? '自定义（取消套用规则）' : '自定义（不套用规则）')}</select>
              <div class="subtle" id="bill-rule-summary">${esc(ruleSummary)}</div>
            </div>
            <div class="field-row">
              <div class="field"><label for="bill-cycle-mode">套餐类型 / 周期</label><select id="bill-cycle-mode"${ruleLocked}>${billingCycleOptions(cycleMode)}</select></div>
              <div class="field" id="bill-cycle-days-wrap" ${cycleMode === 'custom' ? '' : 'hidden'}><label for="bill-cycle-days">自定义天数（1-366）</label><input id="bill-cycle-days" type="number" min="1" max="366" step="1" value="${esc(cycleDays)}"${ruleLocked}></div>
            </div>
            <div class="field" id="bill-cycle-anchor-wrap" ${cycleMode === 'custom' ? '' : 'hidden'}><label for="bill-cycle-anchor">自定义周期起始日（留空自动设为今天）</label><input id="bill-cycle-anchor" type="date" value="${esc(cycleAnchor)}"${ruleLocked}></div>
            <div class="field-row">
              <div class="field"><label for="bill-quota">每周期流量配额（GiB，0 = 不限量）</label><input id="bill-quota" type="number" min="0" step="0.01" value="${esc(quotaGB)}"${ruleLocked}></div>
              <div class="field"><label for="bill-price">流量单价（元/GiB，0 = 不按金额扣费）</label><input id="bill-price" type="number" min="0" step="0.01" value="${esc(priceYuan)}"${ruleLocked}></div>
            </div>
            <div class="field-row">
              <div class="field"><label for="bill-upload">上行限制（kbit/s，0 = 不限速）</label><input id="bill-upload" type="number" min="0" step="1" value="${esc(uploadKbps)}"${ruleLocked}></div>
              <div class="field"><label for="bill-download">下行限制（kbit/s，0 = 不限速）</label><input id="bill-download" type="number" min="0" step="1" value="${esc(downloadKbps)}"${ruleLocked}></div>
            </div>
            <div class="subtle">按双向流量累计；到达配额自动停用，新周期自动恢复（配额）或充值后恢复（余额）。周期/配额/限速的修改随底部“保存更改”提交。</div>
          </div>
          <div class="drawer-section">
            <h3>预付费余额与充值</h3>
            <div class="usage-summary">
              <div>预付费余额：<strong>${fmtMoney(balanceCents)}</strong></div>
              <form id="recharge-form" class="field-row" style="margin-top:8px">
                <div class="field"><label for="recharge-amount">管理员手工充值（元）</label><input id="recharge-amount" type="number" min="0.01" step="0.01" placeholder="例如 50"></div>
                <button type="submit">立即充值</button>
              </form>
              <p class="form-error" id="recharge-error" role="alert"></p>
              <div class="subtle">充值立即生效，不属于“保存更改”。</div>
            </div>
          </div>
        </div>
        <div class="drawer-panel" data-drawer-panel="credentials" hidden>
          <div class="drawer-section">
            <h3>账号凭据</h3>
            <div class="field"><label>当前密码</label><div class="password-line">
              <code class="password-value" id="user-password" data-password="${esc(user.password)}">••••••••</code>
              <button type="button" id="toggle-password">显示</button>
              <button type="button" data-copy="${esc(user.password)}">复制</button>
            </div></div>
            <div class="field-row">
              <div class="field"><label for="reset-password-input">设置新密码</label><div class="password-input-line"><input id="reset-password-input" type="password" autocomplete="new-password" placeholder="4-64 位，不含空白和引号" required><button type="button" id="reset-random-password" title="随机生成密码">随机</button></div></div>
              <button type="button" id="reset-password-submit" class="primary">重置密码</button>
            </div>
            <div class="field"><label>L2TP 预共享密钥（个人）</label><div class="password-line">
              <code class="password-value" id="user-l2tp-psk" data-psk="${esc(l2tpPSK)}">••••••••</code>
              <button type="button" id="toggle-l2tp-psk">显示</button>
              <button type="button" data-copy="${esc(l2tpPSK)}">复制</button>
            </div><div class="subtle">${l2tpAllowed ? '该用户独立的 L2TP/IPsec 预共享密钥。' : '未开通 L2TP，此密钥暂不生效。'}</div></div>
            <div class="field-row">
              <div class="field"><label for="reset-l2tp-psk-input">设置新 L2TP PSK</label><div class="password-input-line"><input id="reset-l2tp-psk-input" autocomplete="off" placeholder="8-64 位，不含空白、引号或反斜杠" required><button type="button" id="reset-random-l2tp-psk" title="随机生成 L2TP 预共享密钥">随机</button></div></div>
              <button type="button" id="reset-l2tp-psk-submit" class="primary">重置 PSK</button>
            </div>
            <p class="form-error" id="drawer-error" role="alert"></p>
            <div class="subtle">重置凭据立即生效并与“保存更改”无关，请确认后再操作。</div>
          </div>
          <div class="drawer-section">
            <h3>接入地址</h3>
            <dl class="kv">
              <dt>L2TP / IPsec</dt><dd>${l2tpAllowed ? '<span class="muted">动态分配（由服务地址池在拨号时分配）</span>' : '<span class="muted">未开通</span>'}</dd>
              <dt>WireGuard</dt><dd>${wgAllowed ? `<code>${esc(user.wg_address || '—')}</code>` : '<span class="muted">未开通</span>'}</dd>
              <dt>OpenVPN</dt><dd>${openAllowed ? `<code>${esc(user.username)}@${esc(S.status.public_host)}</code>` : '<span class="muted">未开通</span>'}</dd>
              <dt>L2TP PSK</dt><dd><span class="muted">已遮罩，可在上方显示或复制</span></dd>
              <dt>OpenVPN CA</dt><dd><button type="button" class="link-btn" data-copy="${esc(S.status.openvpn_ca || '')}">一键复制 CA</button></dd>
            </dl>
          </div>
          <div class="drawer-section">
            <h3>下载和密钥</h3>
            <div class="actions-inline">
              ${openAllowed ? `<a class="btn" href="/api/users/${encodeURIComponent(user.username)}/openvpn">OpenVPN 配置</a>` : '<span class="muted">OpenVPN 未开通</span>'}
              ${wgAllowed ? `<a class="btn" href="/api/users/${encodeURIComponent(user.username)}/wireguard">WireGuard 配置</a><button type="button" id="reset-wg-btn">重新生成 WG 密钥</button>` : '<span class="muted">WireGuard 未开通</span>'}
            </div>
            <div class="subtle">${wgAllowed ? '重新生成后，旧 WireGuard 配置会立即失效。' : '仅开通的服务可下载配置；未开通服务不写入认证或对端配置。'}</div>
          </div>
          <div class="drawer-section">
            <h3>路由器配置提示</h3>
            <div class="notice">OpenVPN 使用账号认证，不要配置 tls-crypt；爱快客户端至少添加路由 <code>10.8.0.0/24</code>。L2TP 使用 PSK + 账号密码。爱快免费版不支持 WireGuard 客户端。</div>
          </div>
          <div class="drawer-section drawer-danger-zone">
            <h3>危险操作</h3>
            <div class="subtle">删除后该用户的凭据、配置与在线会话将立即失效，且不可恢复。</div>
            <button type="button" class="danger" id="delete-user-btn">删除用户</button>
          </div>
        </div>
        <div class="drawer-save-bar" id="drawer-save-bar" hidden>
          <span class="subtle" id="drawer-save-hint">有未保存更改</span>
          <button type="button" id="drawer-discard">放弃</button>
          <button type="button" class="primary" id="drawer-save">保存更改</button>
        </div>
        <p class="form-error" id="drawer-save-error" role="alert"></p>`;
      const drawerBody = $('#drawer-body');
      drawerBody.addEventListener('input', markDrawerDirty);
      drawerBody.addEventListener('change', markDrawerDirty);
      $('#drawer-save').addEventListener('click', saveUserUnified);
      $('#drawer-discard').addEventListener('click', () => { S.drawerDirty = false; renderDrawer(); });
      document.querySelectorAll('[data-drawer-tab]').forEach((btn) => btn.addEventListener('click', () => setDrawerTab(btn.dataset.drawerTab)));
      $('#toggle-password').addEventListener('click', toggleUserPassword);
      $('#reset-password-submit').addEventListener('click', (ev) => { ev.preventDefault(); resetUserPassword(ev); });
      const resetRandomBtn = $('#reset-random-password');
      if (resetRandomBtn) resetRandomBtn.addEventListener('click', () => {
        $('#reset-password-input').value = generateRandomPassword();
        $('#reset-password-input').type = 'text';
      });
      $('#toggle-l2tp-psk').addEventListener('click', toggleUserL2TPPSK);
      $('#reset-l2tp-psk-submit').addEventListener('click', (ev) => { ev.preventDefault(); resetUserL2TPPSK(ev); });
      const resetRandomPSKBtn = $('#reset-random-l2tp-psk');
      if (resetRandomPSKBtn) resetRandomPSKBtn.addEventListener('click', () => {
        $('#reset-l2tp-psk-input').value = generateRandomPSK();
      });
      if ($('#reset-wg-btn')) $('#reset-wg-btn').addEventListener('click', resetUserWG);
      const billingMode = $('#bill-cycle-mode');
      if (billingMode) billingMode.addEventListener('change', syncBillingCycleFields);
      const billingRule = $('#bill-rule-id');
      if (billingRule) billingRule.addEventListener('change', syncBillingRuleForm);
      const rechargeForm = $('#recharge-form');
      if (rechargeForm) rechargeForm.addEventListener('submit', rechargeUser);
      $('#delete-user-btn').addEventListener('click', deleteUser);
      setDrawerTab(S.drawerTab || 'access');
    }

    function setDrawerTab(tab) {
      S.drawerTab = ['access', 'billing', 'credentials'].includes(tab) ? tab : 'access';
      document.querySelectorAll('[data-drawer-tab]').forEach((btn) => {
        const active = btn.dataset.drawerTab === S.drawerTab;
        btn.classList.toggle('active', active);
        btn.setAttribute('aria-selected', active ? 'true' : 'false');
      });
      document.querySelectorAll('[data-drawer-panel]').forEach((panel) => { panel.hidden = panel.dataset.drawerPanel !== S.drawerTab; });
      const bar = $('#drawer-save-bar');
      if (bar) bar.hidden = S.drawerTab === 'credentials' || !S.drawerDirty;
    }

    function markDrawerDirty(ev) {
      if (!ev.target || !ev.target.closest) return;
      if (ev.target.closest('#reset-password-form') || ev.target.closest('#reset-l2tp-psk-form') || ev.target.closest('#recharge-form')) return;
      S.drawerDirty = true;
      const bar = $('#drawer-save-bar');
      if (bar && S.drawerTab !== 'credentials') bar.hidden = false;
    }

    async function saveUserUnified() {
      const user = S.drawer && S.drawer.username ? S.users.find((u) => u.username === S.drawer.username) : null;
      if (!user) return;
      const services = Array.from(document.querySelectorAll('.user-service:checked')).map((el) => el.value);
      const err = $('#drawer-save-error') || $('#services-error');
      if (!services.length) { if (err) err.textContent = '至少开通一项服务'; return; }
      const maxSessions = Number($('#user-max-sessions').value || 0);
      if (!Number.isInteger(maxSessions) || maxSessions < 0 || maxSessions > 100) { if (err) err.textContent = '最大同时拨号数必须是 0-100 的整数'; return; }
      const payload = {
        enabled: $('#user-enabled').checked,
        allowed_services: services,
        max_sessions: maxSessions,
        note: $('#user-note').value.trim()
      };
      const ruleId = $('#bill-rule-id') ? $('#bill-rule-id').value : '';
      if (ruleId) payload.billing_rule_id = ruleId;
      else {
        payload.billing_rule_id = '';
        payload.cycle_mode = $('#bill-cycle-mode').value;
        payload.cycle_days = Number($('#bill-cycle-days').value || 30);
        payload.cycle_anchor = $('#bill-cycle-anchor').value || '';
        payload.quota_bytes = Math.round(Number($('#bill-quota').value || 0) * 1073741824);
        payload.upload_kbps = Number($('#bill-upload').value || 0);
        payload.download_kbps = Number($('#bill-download').value || 0);
        payload.price_per_gb_cents = Math.round(Number($('#bill-price').value || 0) * 100);
      }
      const btn = $('#drawer-save');
      if (btn) btn.disabled = true;
      if (err) err.textContent = '';
      try {
        await api('/api/users/' + encodeURIComponent(user.username), { method: 'PATCH', body: JSON.stringify(payload) });
        S.drawerDirty = false;
        showToast('用户设置已保存', 'success');
        await loadData();
        if (S.drawer && S.drawer.username === user.username) renderDrawer();
      } catch (e) {
        if (err) err.textContent = e.message;
      } finally {
        if (btn) btn.disabled = false;
      }
    }

    function syncBillingCycleFields() {
      const mode = $('#bill-cycle-mode') ? $('#bill-cycle-mode').value : 'month';
      const days = $('#bill-cycle-days-wrap');
      const anchor = $('#bill-cycle-anchor-wrap');
      if (days) days.hidden = mode !== 'custom';
      if (anchor) anchor.hidden = mode !== 'custom';
    }

    function syncBillingRuleForm() {
      const select = $('#bill-rule-id');
      const ruleId = select ? select.value : '';
      const rule = ruleId ? billingRuleById(ruleId) : null;
      const locked = !!ruleId;
      ['bill-cycle-mode', 'bill-cycle-days', 'bill-cycle-anchor', 'bill-quota', 'bill-upload', 'bill-download', 'bill-price'].forEach((id) => {
        const el = $('#' + id);
        if (el) el.disabled = locked;
      });
      const summary = $('#bill-rule-summary');
      if (rule) {
        const mode = normalizeBillingCycleMode(rule.cycle_mode);
        if ($('#bill-cycle-mode')) $('#bill-cycle-mode').value = mode;
        if ($('#bill-cycle-days')) $('#bill-cycle-days').value = rule.cycle_days || 30;
        if ($('#bill-quota')) $('#bill-quota').value = rule.quota_bytes > 0 ? (rule.quota_bytes / 1073741824).toFixed(2).replace(/\.?0+$/, '') : '0';
        if ($('#bill-upload')) $('#bill-upload').value = rule.upload_kbps || 0;
        if ($('#bill-download')) $('#bill-download').value = rule.download_kbps || 0;
        if ($('#bill-price')) $('#bill-price').value = ((Number(rule.price_per_gb_cents) || 0) / 100).toFixed(2);
        if (summary) summary.textContent = billingRuleSummary(rule) + '（保存后套用并同步规则设置）';
      } else if (summary) {
        summary.textContent = '自定义：可直接修改下方周期、配额、带宽和单价。';
      }
      syncBillingCycleFields();
    }

    async function saveUserBilling(ev) {
      ev.preventDefault();
      if (!S.drawer || !S.drawer.username) return;
      const username = S.drawer.username;
      const err = $('#billing-error');
      if (err) err.textContent = '';
      const fail = (msg) => { if (err) err.textContent = msg; };
      const ruleId = $('#bill-rule-id') ? $('#bill-rule-id').value : '';
      let payload;
      if (ruleId) {
        payload = { billing_rule_id: ruleId };
      } else {
        const cycleMode = $('#bill-cycle-mode').value;
        const cycleDays = Math.round(Number($('#bill-cycle-days').value || 0));
        const cycleAnchor = $('#bill-cycle-anchor').value.trim();
        const quotaGB = Number($('#bill-quota').value || 0);
        const upload = Number($('#bill-upload').value || 0);
        const download = Number($('#bill-download').value || 0);
        const priceYuan = Number($('#bill-price').value || 0);
        if (cycleMode === 'custom' && (!Number.isFinite(cycleDays) || cycleDays < 1 || cycleDays > 366)) return fail('自定义周期需要 1 到 366 天');
        if (!Number.isFinite(quotaGB) || quotaGB < 0) return fail('流量配额不能为负数');
        if (!Number.isFinite(upload) || upload < 0 || !Number.isFinite(download) || download < 0) return fail('带宽限制不能为负数');
        if (!Number.isFinite(priceYuan) || priceYuan < 0) return fail('流量单价不能为负数');
        payload = {
          billing_rule_id: '',
          quota_bytes: Math.round(quotaGB * 1073741824),
          cycle_mode: cycleMode,
          cycle_days: cycleMode === 'custom' ? cycleDays : 0,
          cycle_anchor: cycleMode === 'custom' ? cycleAnchor : '',
          upload_kbps: Math.round(upload),
          download_kbps: Math.round(download),
          price_per_gb_cents: Math.round(priceYuan * 100)
        };
      }
      try {
        await api('/api/users/' + encodeURIComponent(username), { method: 'PATCH', body: JSON.stringify(payload) });
        showToast(ruleId ? '计费规则已套用' : '计费设置已保存', 'success');
        await loadData();
      } catch (e) {
        fail(e.message);
      }
    }

    async function rechargeUser(ev) {
      ev.preventDefault();
      if (!S.drawer || !S.drawer.username) return;
      const username = S.drawer.username;
      const err = $('#recharge-error');
      if (err) err.textContent = '';
      const amount = Number($('#recharge-amount').value || 0);
      if (!Number.isFinite(amount) || amount <= 0) {
        if (err) err.textContent = '请输入大于 0 的充值金额';
        return;
      }
      try {
        await api('/api/users/' + encodeURIComponent(username) + '/recharge', {
          method: 'POST', body: JSON.stringify({ amount_cents: Math.round(amount * 100), note: '管理员面板充值' })
        });
        showToast('充值成功', 'success');
        await loadData();
      } catch (e) {
        if (err) err.textContent = e.message;
      }
    }

    function openDrawer(mode, username, tab) {
      S.drawerReturnFocus = document.activeElement;
      S.drawer = mode === 'add' ? { mode: 'add' } : { mode: 'edit', username };
      S.drawerTab = tab || 'access';
      S.drawerDirty = false;
      renderDrawer();
      $('#drawer').classList.add('open');
      $('#drawer-backdrop').classList.add('open');
      $('#drawer').setAttribute('aria-hidden', 'false');
      document.body.style.overflow = 'hidden';
      if (mode === 'edit') setTimeout(() => { const el = document.querySelector('[data-drawer-tab].active'); if (el) el.focus(); }, 20);
    }

    async function requestCloseDrawer() {
      if (S.drawerDirty) {
        const ok = await confirmDialog('放弃未保存修改？', '当前抽屉里有尚未保存的修改，关闭后将丢失。', '放弃修改');
        if (!ok) return;
      }
      closeDrawer();
    }

    function closeDrawer() {
      S.drawer = null;
      S.drawerDirty = false;
      const drawer = $('#drawer');
      if (!drawer) return;
      drawer.classList.remove('open');
      $('#drawer-backdrop').classList.remove('open');
      drawer.setAttribute('aria-hidden', 'true');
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

    async function addUserFromDrawer(ev) {
      ev.preventDefault();
      const username = $('#new-user-name').value.trim();
      const password = $('#new-user-password').value;
      const l2tp_psk = $('#new-user-l2tp-psk') ? $('#new-user-l2tp-psk').value.trim() : '';
      const note = $('#new-user-note') ? $('#new-user-note').value.trim() : '';
      const billing_rule_id = $('#new-user-rule') ? $('#new-user-rule').value : '';
      const allowed_services = Array.from(document.querySelectorAll('.new-user-service:checked')).map((el) => el.value);
      const maxSessionsRaw = $('#new-user-max-sessions') ? $('#new-user-max-sessions').value.trim() : '1';
      const max_sessions = Number(maxSessionsRaw === '' ? '1' : maxSessionsRaw);
      drawerError('');
      if (!allowed_services.length) {
        drawerError('请至少选择一项开通服务（OpenVPN / L2TP / WireGuard）');
        return;
      }
      if (!Number.isInteger(max_sessions) || max_sessions < 0 || max_sessions > 100) {
        drawerError('最大同时拨号数需要 0 到 100 之间的整数');
        return;
      }
      if (allowed_services.includes('l2tp') && l2tp_psk.length < 8) {
        drawerError('勾选 L2TP 时需要 8-64 位的预共享密钥');
        return;
      }
      try {
        await api('/api/users', { method: 'POST', body: JSON.stringify({ username, password, l2tp_psk, note, billing_rule_id, allowed_services, max_sessions }) });
        closeDrawer();
        showToast(billing_rule_id ? '用户已创建并套用计费规则' : '用户已创建', 'success');
        await loadData();
      } catch (err) {
        drawerError(err.message);
      }
    }

    async function saveUserNote(ev) {
      ev.preventDefault();
      if (!S.drawer || !S.drawer.username) return;
      const username = S.drawer.username;
      const input = $('#user-note');
      const err = $('#note-error');
      if (err) err.textContent = '';
      const note = input ? input.value.trim() : '';
      try {
        await api('/api/users/' + encodeURIComponent(username), { method: 'PATCH', body: JSON.stringify({ note }) });
        showToast('用户备注已保存', 'success');
        await loadData();
        if (S.drawer && S.drawer.username === username) renderDrawer();
      } catch (e) {
        if (err) err.textContent = e.message;
      }
    }

    async function saveUserServices(ev) {
      ev.preventDefault();
      if (!S.drawer || !S.drawer.username) return;
      const username = S.drawer.username;
      const allowedServices = Array.from(document.querySelectorAll('.user-service:checked')).map((el) => el.value);
      const maxSessionsRaw = $('#user-max-sessions') ? $('#user-max-sessions').value.trim() : '0';
      const maxSessions = Number(maxSessionsRaw === '' ? '0' : maxSessionsRaw);
      const err = $('#services-error');
      if (err) err.textContent = '';
      if (!allowedServices.length) {
        if (err) err.textContent = '请至少选择一项开通服务（OpenVPN / L2TP / WireGuard）';
        return;
      }
      if (!Number.isInteger(maxSessions) || maxSessions < 0 || maxSessions > 100) {
        if (err) err.textContent = '最大同时拨号数需要 0 到 100 之间的整数';
        return;
      }
      try {
        await api('/api/users/' + encodeURIComponent(username), { method: 'PATCH', body: JSON.stringify({ allowed_services: allowedServices, max_sessions: maxSessions }) });
        showToast('服务权限与拨号限制已保存', 'success');
        await loadData();
        if (S.drawer && S.drawer.username === username) renderDrawer();
      } catch (e) {
        if (err) err.textContent = e.message;
      }
    }

    function updateNewUserSummary() {
      const box = $('#new-user-summary');
      if (!box) return;
      const services = Array.from(document.querySelectorAll('.new-user-service:checked')).map((el) => VPN_SERVICE_LABELS[el.value] || el.value);
      const ruleSel = $('#new-user-rule');
      const rule = ruleSel && ruleSel.value ? billingRuleById(ruleSel.value) : null;
      const note = ($('#new-user-note') && $('#new-user-note').value.trim()) || '';
      const maxS = $('#new-user-max-sessions') ? Number($('#new-user-max-sessions').value || 0) : 1;
      box.innerHTML = `<strong>将创建</strong> · 开通服务：${services.length ? esc(services.join('、')) : '<span class="danger-text">尚未选择</span>'} · 最大同时拨号：${maxS > 0 ? maxS + ' 路' : '不限'} · 计费：${rule ? esc(rule.name) : '自定义/不限'}${note ? ' · 备注：' + esc(note) : ''}`;
    }

    function updateNewUserRuleSummary() {
      const select = $('#new-user-rule');
      const rule = select && select.value ? billingRuleById(select.value) : null;
      const el = $('#new-user-rule-summary');
      if (el) el.textContent = rule ? billingRuleSummary(rule) : '不套用规则：创建后默认不限量、不限速、不扣费，可在用户计费中单独设置。';
    }

    async function toggleUserEnabled() {
      const input = $('#user-enabled');
      if (!S.drawer || !S.drawer.username) return;
      const username = S.drawer.username;
      drawerError('');
      input.disabled = true;
      try {
        await api('/api/users/' + encodeURIComponent(username), { method: 'PATCH', body: JSON.stringify({ enabled: input.checked }) });
        input.nextElementSibling.nextElementSibling.textContent = input.checked ? '用户已启用' : '用户已停用';
        showToast(input.checked ? '用户已启用' : '用户已停用', 'success');
        await loadData();
      } catch (err) {
        input.checked = !input.checked;
        drawerError(err.message);
        showToast(err.message, 'error');
      } finally {
        input.disabled = false;
      }
    }

    function toggleUserPassword() {
      const el = $('#user-password');
      if (!el) return;
      const hidden = el.textContent === '••••••••' || el.textContent === '********';
      el.textContent = hidden ? el.dataset.password : '••••••••';
      $('#toggle-password').textContent = hidden ? '隐藏' : '显示';
    }

    function toggleUserL2TPPSK() {
      const el = $('#user-l2tp-psk');
      if (!el) return;
      const hidden = el.textContent === '••••••••' || el.textContent === '********';
      el.textContent = hidden ? (el.dataset.psk || '—') : '••••••••';
      $('#toggle-l2tp-psk').textContent = hidden ? '隐藏' : '显示';
    }

    async function resetUserL2TPPSK(ev) {
      ev.preventDefault();
      if (!S.drawer || !S.drawer.username) return;
      const username = S.drawer.username;
      const psk = $('#reset-l2tp-psk-input').value.trim();
      const err = $('#drawer-error');
      if (err) err.textContent = '';
      if (psk.length < 8 || psk.length > 64) {
        if (err) err.textContent = 'L2TP 预共享密钥需要 8-64 位';
        return;
      }
      const ok = await confirmDialog('重置 L2TP 预共享密钥？', `用户 ${username} 的旧 L2TP 预共享密钥会立即失效，使用旧 PSK 的路由器需要更新配置后才能重新拨号。`, '重置 PSK');
      if (!ok) return;
      try {
        await api('/api/users/' + encodeURIComponent(username), { method: 'PATCH', body: JSON.stringify({ l2tp_psk: psk }) });
        showToast('L2TP 预共享密钥已更新', 'success');
        await loadData();
        if (S.drawer && S.drawer.username === username) renderDrawer();
      } catch (e) {
        if (err) err.textContent = e.message;
      }
    }

    async function resetUserPassword(ev) {
      ev.preventDefault();
      if (!S.drawer || !S.drawer.username) return;
      const username = S.drawer.username;
      const password = $('#reset-password-input').value;
      drawerError('');
      if (!password) {
        drawerError('请输入新密码');
        return;
      }
      const ok = await confirmDialog('重置用户密码？', `用户 ${username} 的旧密码会立即失效，已保存旧密码的客户端需要使用新密码重新连接。`, '重置密码');
      if (!ok) return;
      try {
        await api('/api/users/' + encodeURIComponent(username), { method: 'PATCH', body: JSON.stringify({ password }) });
        $('#reset-password-input').value = '';
        showToast('密码已更新', 'success');
        await loadData();
      } catch (err) {
        drawerError(err.message);
      }
    }

    async function resetUserWG() {
      if (!S.drawer || !S.drawer.username) return;
      const username = S.drawer.username;
      const ok = await confirmDialog('重新生成 WireGuard 密钥？', '旧 WireGuard 配置会立即失效，客户端需要导入新配置。', '重新生成');
      if (!ok) return;
      drawerError('');
      try {
        await api('/api/users/' + encodeURIComponent(username) + '/reset-wireguard', { method: 'POST' });
        showToast('WireGuard 密钥已重新生成', 'success');
        await loadData();
      } catch (err) {
        drawerError(err.message);
      }
    }

    async function deleteUser() {
      if (!S.drawer || !S.drawer.username) return;
      const username = S.drawer.username;
      const ok = await confirmDialog('删除用户 ' + username + '？', '该用户的所有协议凭据、WireGuard 密钥和配置都会被移除，无法撤销。', '删除用户');
      if (!ok) return;
      drawerError('');
      try {
        await api('/api/users/' + encodeURIComponent(username), { method: 'DELETE' });
        closeDrawer();
        showToast('用户已删除', 'success');
        await loadData();
      } catch (err) {
        drawerError(err.message);
      }
    }

