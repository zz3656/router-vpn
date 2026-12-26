import { esc, fmtBytes, fmtTime, rateToKbps, kbpsToMbpsText, rateUnitOptions } from './pure.js';
import { S, protocolName, $, showToast, copyText, api, loadData } from './core.js';
import { VPN_SERVICES, VPN_SERVICE_LABELS, userServices, serviceChecksHtml, fmtMoney, fmtDuration } from './dashboard.js';
import { generateRandomPassword, generateRandomUsername, generateRandomPSK } from './views.js';
import { billingRuleById, normalizeBillingCycleMode, billingCycleText, billingCycleOptions, convertRateInput, billingRuleSummary, billingRuleOptions, renderRuleDrawer } from './views-billing.js';
import { renderServiceAdvancedDrawer } from './views-services.js';
import { showTextDialog, copyUserAuthInfo, confirmDialog } from './main.js';

    function renderDrawer() {
      if (!S.drawer) return closeDrawer();
      if (S.drawer.mode === 'rule-add' || S.drawer.mode === 'rule-edit') { renderRuleDrawer(); return; }
      if (S.drawer.mode === 'service-advanced') { renderServiceAdvancedDrawer(); return; }
      const isAdd = S.drawer.mode === 'add';
      const user = isAdd ? null : S.users.find((u) => u.username === S.drawer.username);
      if (!isAdd && !user) return closeDrawer();
      if (isAdd) { renderAddWizard(); return; }
      $('#drawer-title').textContent = user.username;
      $('#drawer-sub').textContent = '用户详情与接入配置';
      const body = $('#drawer-body');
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
            <div class="field"><label>开通服务</label>
              <div class="service-checks">${serviceChecksHtml(allowed, 'user-service')}</div>
              <span class="field-hint">至少选择一项。当前开通：${allowed.map((svc) => VPN_SERVICE_LABELS[svc]).join('、')}。未勾选的服务会从认证/对端配置移除，正在使用的该协议会话会被断开。</span>
            </div>
            <div class="field"><label for="user-max-sessions">最大同时拨号数</label><input id="user-max-sessions" type="number" min="0" max="100" step="1" value="${Number(user.max_sessions || 0)}"><span class="field-hint">OpenVPN + L2TP，0 = 不限制。超过上限时系统自动断开较早建立的会话；旧账号未设置时保持原有默认。</span></div>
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
              <div class="field" id="bill-cycle-days-wrap" ${cycleMode === 'custom' ? '' : 'hidden'}><label for="bill-cycle-days">自定义天数</label><input id="bill-cycle-days" type="number" min="1" max="366" step="1" value="${esc(cycleDays)}"${ruleLocked}><span class="field-hint">1-366</span></div>
            </div>
            <div class="field" id="bill-cycle-anchor-wrap" ${cycleMode === 'custom' ? '' : 'hidden'}><label for="bill-cycle-anchor">自定义周期起始日</label><input id="bill-cycle-anchor" type="date" value="${esc(cycleAnchor)}"${ruleLocked}><span class="field-hint">留空自动设为今天</span></div>
            <div class="field-row">
              <div class="field"><label for="bill-quota">每周期流量配额</label><input id="bill-quota" type="number" min="0" step="0.01" value="${esc(quotaGB)}"${ruleLocked}><span class="field-hint">GiB，0 = 不限量</span></div>
              <div class="field"><label for="bill-price">流量单价</label><input id="bill-price" type="number" min="0" step="0.01" value="${esc(priceYuan)}"${ruleLocked}><span class="field-hint">元/GiB，0 = 不按金额扣费</span></div>
            </div>
            <div class="field-row">
              <div class="field"><label for="bill-upload">上行限制</label><div class="unit-input"><input id="bill-upload" type="number" min="0" step="1" value="${esc(kbpsToMbpsText(uploadKbps))}"${ruleLocked}><select id="bill-upload-unit" data-prev-unit="mbps" aria-label="上行限速单位"${ruleLocked}>${rateUnitOptions('mbps')}</select></div><span class="field-hint">0 = 不限速</span></div>
              <div class="field"><label for="bill-download">下行限制</label><div class="unit-input"><input id="bill-download" type="number" min="0" step="1" value="${esc(kbpsToMbpsText(downloadKbps))}"${ruleLocked}><select id="bill-download-unit" data-prev-unit="mbps" aria-label="下行限速单位"${ruleLocked}>${rateUnitOptions('mbps')}</select></div><span class="field-hint">0 = 不限速</span></div>
            </div>
            <div class="subtle">按双向流量累计；到达配额自动停用，新周期自动恢复（配额）或充值后恢复（余额）。周期/配额/限速的修改随底部“保存更改”提交。</div>
          </div>
          <div class="drawer-section">
            <h3>预付费余额与充值</h3>
            <div class="usage-summary">
              <div>预付费余额：<strong>${fmtMoney(balanceCents)}</strong></div>
              <form id="recharge-form" class="field-row" style="margin-top:8px">
                <div class="field"><label for="recharge-amount">管理员手工充值</label><input id="recharge-amount" type="number" min="0.01" step="0.01" placeholder="例如 50"><span class="field-hint">元</span></div>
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
              <code class="password-value" id="user-password">••••••••</code>
              <button type="button" id="toggle-password">显示</button>
              <button type="button" id="copy-password">复制</button>
            </div><div class="subtle">凭据按需读取：点“显示”或“复制”时才向服务端索取，并记入审计日志。</div></div>
            <div class="field-row">
              <div class="field"><label for="reset-password-input">设置新密码</label><div class="password-input-line"><input id="reset-password-input" type="password" autocomplete="new-password" placeholder="4-64 位，不含空白和引号" required><button type="button" id="reset-random-password" title="随机生成密码">随机</button></div></div>
              <button type="button" id="reset-password-submit" class="primary">重置密码</button>
            </div>
            <div class="field"><label>L2TP 预共享密钥</label><div class="password-line">
              <code class="password-value" id="user-l2tp-psk">••••••••</code>
              <button type="button" id="toggle-l2tp-psk">显示</button>
              <button type="button" id="copy-l2tp-psk">复制</button>
            </div><div class="subtle" id="user-l2tp-psk-note">${l2tpAllowed ? (user.has_l2tp_psk ? '该用户独立的 L2TP/IPsec 预共享密钥。' : '该账号没有个人 PSK，拨号时使用全局兼容 PSK。') : '未开通 L2TP，此密钥暂不生效。'}</div></div>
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
            <h3>复制接入信息</h3>
            <div class="actions-inline"><button type="button" id="copy-auth-info" class="primary">复制接入信息…</button></div>
            <div class="subtle">爱快 → 复制「爱快填写项」逐字段粘贴，或单独复制静态密钥 / CA 证书 / 客户端证书 / 客户端私钥；标准 OpenVPN/WireGuard 客户端 → 下方直接下载 .ovpn / .conf 导入。</div>
          </div>
          ${openAllowed ? `<div class="drawer-section" id="ikuai-guide-section">
            <h3>爱快 OpenVPN 填写向导</h3>
            <div id="ikuai-guide-body" class="subtle">正在加载爱快填写向导…</div>
          </div>` : ''}
          <div class="drawer-section">
            <h3>下载和密钥</h3>
            <div class="actions-inline">
              ${openAllowed ? `<a class="btn" href="/api/users/${encodeURIComponent(user.username)}/openvpn">OpenVPN 配置</a>` : '<span class="muted">OpenVPN 未开通</span>'}
              ${wgAllowed ? `<a class="btn" href="/api/users/${encodeURIComponent(user.username)}/wireguard">WireGuard 配置</a><button type="button" id="reset-wg-btn">重新生成 WG 密钥</button>` : '<span class="muted">WireGuard 未开通</span>'}
            </div>
            <div class="subtle">${wgAllowed ? '重新生成后，旧 WireGuard 配置会立即失效。' : '仅开通的服务可下载配置；未开通服务不写入认证或对端配置。'}</div>
          </div>
          <div class="drawer-section">
            <h3>订阅链接</h3>
            <div class="field"><label for="sub-url">公开订阅地址</label>
              <div class="password-input-line"><input id="sub-url" type="text" readonly value="${esc(S.drawerSub && S.drawerSub.username === user.username ? S.drawerSub.url : '')}" placeholder="${user.has_subscription ? '已生成订阅令牌（令牌只在生成时显示一次）' : '尚未生成订阅链接'}"><button type="button" id="sub-copy-btn">复制</button></div>
              <span class="field-hint">客户端凭它拉取配置，不需要登录面板。</span>
            </div>
            <div class="actions-inline">
              <button type="button" id="sub-rotate-btn" class="primary">${user.has_subscription ? '重新生成' : '生成订阅链接'}</button>
              ${user.has_subscription ? '<button type="button" id="sub-revoke-btn">吊销</button>' : ''}
            </div>
            <div class="subtle">订阅内容是该用户的 OpenVPN / WireGuard 配置与 L2TP 参数；令牌只在生成时显示一次，重新生成或吊销后旧链接立即失效。</div>
          </div>
          <div class="drawer-section">
            <h3>路由器配置提示</h3>
            <div class="notice">OpenVPN 默认账号密码 + 客户端证书认证（每个用户独立 CA 与客户端证书）：CA、客户端证书、私钥以及 TLS 静态密钥（默认 tls-auth，可在「高级配置」改为 tls-crypt 或关闭）都已内嵌在 .ovpn 里，直接导入即可；爱快客户端至少添加路由 <code>10.8.0.0/24</code>，手动配置时需填 CA（全局服务端 CA）、客户端证书、客户端私钥和 TLS 静态密钥。爱快用「静态密钥(tls-auth/tls-crypt)」模式时不发送账号密码，须在「高级配置」把客户端认证方式设为「仅客户端证书」；tls-crypt 加密整个控制通道，可规避家宽 DPI 按协议指纹封端口。L2TP 使用 PSK + 账号密码。爱快免费版不支持 WireGuard 客户端。</div>
          </div>
          <div class="drawer-section drawer-danger-zone">
            <h3>危险操作</h3>
            <div class="subtle">删除后该用户的凭据、配置与在线会话将立即失效，且不可恢复。</div>
            <button type="button" class="danger" id="delete-user-btn">删除用户</button>
          </div>
        </div>
        <div class="drawer-save-bar" id="drawer-save-bar">
          <span class="subtle" id="drawer-save-hint">没有未保存的更改</span>
          <button type="button" id="drawer-discard" disabled>放弃</button>
          <button type="button" class="primary" id="drawer-save" disabled>保存更改</button>
        </div>
        <p class="form-error" id="drawer-save-error" role="alert"></p>`;
      const drawerBody = $('#drawer-body');
      drawerBody.addEventListener('input', markDrawerDirty);
      drawerBody.addEventListener('change', markDrawerDirty);
      $('#drawer-save').addEventListener('click', saveUserUnified);
      $('#drawer-discard').addEventListener('click', () => { S.drawerDirty = false; renderDrawer(); });
      document.querySelectorAll('[data-drawer-tab]').forEach((btn) => btn.addEventListener('click', () => setDrawerTab(btn.dataset.drawerTab)));
      $('#toggle-password').addEventListener('click', toggleUserPassword);
      $('#copy-password').addEventListener('click', () => copyUserCredential('password', '密码'));
      $('#reset-password-submit').addEventListener('click', (ev) => { ev.preventDefault(); resetUserPassword(ev); });
      const resetRandomBtn = $('#reset-random-password');
      if (resetRandomBtn) resetRandomBtn.addEventListener('click', () => {
        $('#reset-password-input').value = generateRandomPassword();
        $('#reset-password-input').type = 'text';
      });
      $('#toggle-l2tp-psk').addEventListener('click', toggleUserL2TPPSK);
      $('#copy-l2tp-psk').addEventListener('click', () => copyUserCredential('l2tp_psk', 'L2TP 预共享密钥'));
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
      const billUpUnit = $('#bill-upload-unit');
      if (billUpUnit) billUpUnit.addEventListener('change', () => convertRateInput('bill-upload', 'bill-upload-unit'));
      const billDownUnit = $('#bill-download-unit');
      if (billDownUnit) billDownUnit.addEventListener('change', () => convertRateInput('bill-download', 'bill-download-unit'));
      const rechargeForm = $('#recharge-form');
      if (rechargeForm) rechargeForm.addEventListener('submit', rechargeUser);
      $('#delete-user-btn').addEventListener('click', deleteUser);
      const copyAuthBtn = $('#copy-auth-info');
      if (copyAuthBtn) copyAuthBtn.addEventListener('click', () => copyUserAuthInfo(user.username));
      const subRotate = $('#sub-rotate-btn');
      if (subRotate) subRotate.addEventListener('click', rotateSubscription);
      const subRevoke = $('#sub-revoke-btn');
      if (subRevoke) subRevoke.addEventListener('click', async () => {
        const ok = await confirmDialog('吊销订阅链接？', '旧链接会立即失效，客户端无法再用它拉取配置。', '吊销');
        if (ok) revokeSubscription();
      });
      const subCopy = $('#sub-copy-btn');
      if (subCopy) subCopy.addEventListener('click', copySubscriptionUrl);
      if (openAllowed) loadIKuaiGuide(user.username);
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
        payload.upload_kbps = rateToKbps($('#bill-upload').value || 0, ($('#bill-upload-unit') || {}).value || 'mbps');
        payload.download_kbps = rateToKbps($('#bill-download').value || 0, ($('#bill-download-unit') || {}).value || 'mbps');
        payload.price_per_gb_cents = Math.round(Number($('#bill-price').value || 0) * 100);
      }
      const btn = $('#drawer-save');
      if (btn) btn.disabled = true;
      if (err) err.textContent = '';
      try {
        await api('/api/users/' + encodeURIComponent(user.username), { method: 'PATCH', body: JSON.stringify(payload) });
        S.drawerDirty = false;
        closeDrawer();
        showToast('用户设置已保存', 'success');
        await loadData();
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
        if ($('#bill-upload')) $('#bill-upload').value = kbpsToMbpsText(rule.upload_kbps);
        if ($('#bill-download')) $('#bill-download').value = kbpsToMbpsText(rule.download_kbps);
        ['bill-upload-unit', 'bill-download-unit'].forEach((id) => { const sel = $('#' + id); if (sel) { sel.value = 'mbps'; sel.dataset.prevUnit = 'mbps'; } });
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
            <div class="field"><label for="wizard-username">用户名</label><input id="wizard-username" autocomplete="off" placeholder="2-32 位字母、数字、下划线、点或横线" value="${esc(w.username)}"></div>
            <div class="field"><label for="wizard-password">密码</label><div class="password-input-line"><input id="wizard-password" type="password" autocomplete="new-password" placeholder="4-64 位，不含空白和引号" value="${esc(w.password)}"></div></div>
            ${l2tp ? `<div class="field"><label for="wizard-psk">L2TP 预共享密钥</label><div class="password-input-line"><input id="wizard-psk" type="password" autocomplete="off" placeholder="8-64 位，不含空白、引号或反斜杠" value="${esc(w.psk)}"><button type="button" id="wizard-psk-toggle">显示</button></div><div class="subtle">已选择 L2TP/IPsec，该用户的 L2TP 拨号需使用这个预共享密钥。</div></div>` : '<div class="subtle">所选协议无需再填其他凭据：OpenVPN 会自动生成独立 CA 与客户端证书，WireGuard 会自动生成密钥。</div>'}
            <div class="actions-inline"><button type="button" id="wizard-random" class="primary">随机生成</button><span class="subtle">一次生成用户名、密码${l2tp ? '和 PSK' : ''}。</span></div>
          </div>`;
      } else {
        panel = `<div class="drawer-section">
            <h3>计费与限制</h3>
            <div class="field"><label for="wizard-rule">计费规则</label><select id="wizard-rule">${billingRuleOptions(w.ruleId, '不套用规则（不限量 / 自定义）')}</select>
              <div class="subtle" id="wizard-rule-summary"></div>
              ${(S.billingRules || []).length ? '' : '<div class="subtle">还没有计费规则，可先到“计费”页创建。</div>'}
            </div>
            <div class="field"><label for="wizard-max-sessions">最大同时拨号数</label><input id="wizard-max-sessions" type="number" min="0" max="100" step="1" value="${esc(w.maxSessions)}"><span class="field-hint">OpenVPN + L2TP，0 = 不限制；新账号默认 1。同时在线超过此数量时自动断开较早建立的会话。</span></div>
            <div class="field"><label for="wizard-note">备注</label><input id="wizard-note" maxlength="100" autocomplete="off" placeholder="可选，例如：客户姓名 / 用途 / 到期说明" value="${esc(w.note)}"></div>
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

    // 凭据按需读取：列表与详情响应都不再带口令/PSK，只有这里会向
    // GET /api/users/{name}/credentials 索取（服务端每次读取都写审计事件）。
    // 结果只放在内存里，抽屉关闭即丢弃，不会再进 DOM 属性。
    async function fetchUserCredentials(username, force) {
      if (!username) throw new Error('缺少用户名');
      if (!S.creds) S.creds = {};
      if (!force && S.creds[username]) return S.creds[username];
      const data = await api('/api/users/' + encodeURIComponent(username) + '/credentials');
      S.creds[username] = data || {};
      return S.creds[username];
    }

    function credentialValue(creds, field) {
      return field === 'password' ? String(creds.password || '') : String(creds.l2tp_psk || '');
    }

    function l2tpPSKSourceText(source) {
      if (source === 'user') return '当前生效：该用户的个人 L2TP/IPsec 预共享密钥。';
      if (source === 'global') return '当前生效：全局兼容 PSK（该账号没有个人 PSK）。建议在下方重置为个人 PSK。';
      return '未设置 L2TP 预共享密钥。';
    }

    function isMasked(el) {
      return el.textContent === '••••••••' || el.textContent === '********';
    }

    async function toggleUserPassword() {
      const el = $('#user-password');
      const btn = $('#toggle-password');
      if (!el || !btn) return;
      if (!isMasked(el)) {
        el.textContent = '••••••••';
        btn.textContent = '显示';
        return;
      }
      if (!S.drawer || !S.drawer.username) return;
      btn.disabled = true;
      try {
        const creds = await fetchUserCredentials(S.drawer.username, false);
        el.textContent = credentialValue(creds, 'password') || '—';
        btn.textContent = '隐藏';
      } catch (err) {
        showToast(err.message, 'error');
      } finally {
        btn.disabled = false;
      }
    }

    async function toggleUserL2TPPSK() {
      const el = $('#user-l2tp-psk');
      const btn = $('#toggle-l2tp-psk');
      if (!el || !btn) return;
      if (!isMasked(el)) {
        el.textContent = '••••••••';
        btn.textContent = '显示';
        return;
      }
      if (!S.drawer || !S.drawer.username) return;
      btn.disabled = true;
      try {
        const creds = await fetchUserCredentials(S.drawer.username, false);
        el.textContent = credentialValue(creds, 'l2tp_psk') || '—';
        btn.textContent = '隐藏';
        const note = $('#user-l2tp-psk-note');
        if (note) note.textContent = l2tpPSKSourceText(creds.l2tp_psk_source);
      } catch (err) {
        showToast(err.message, 'error');
      } finally {
        btn.disabled = false;
      }
    }

    async function copyUserCredential(field, label) {
      if (!S.drawer || !S.drawer.username) return;
      try {
        const creds = await fetchUserCredentials(S.drawer.username, false);
        const value = credentialValue(creds, field);
        if (!value) { showToast('该账号没有可复制的' + label, 'error'); return; }
        const ok = await copyText(value);
        showToast(ok ? label + ' 已复制' : '复制失败，请手动选择文本', ok ? 'success' : 'error');
      } catch (err) {
        showToast(err.message, 'error');
      }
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
        if (S.creds) delete S.creds[username]; // 旧值已失效，下次显示重新读取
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
        if (S.creds) delete S.creds[username]; // 旧值已失效，下次显示重新读取
        // 不整页重绘：其它分区可能有未保存的修改，这里只把已显示的旧密码遮回去。
        const shownPassword = $('#user-password');
        if (shownPassword) shownPassword.textContent = '••••••••';
        const togglePasswordBtn = $('#toggle-password');
        if (togglePasswordBtn) togglePasswordBtn.textContent = '显示';
      } catch (err) {
        drawerError(err.message);
      }
    }

    // 订阅链接（Phase 5a API / Phase 6 UI）：POST 生成或轮换、DELETE 吊销。令牌只在
    // 生成响应里出现一次，这里把它拼成完整地址放进 S.drawerSub（抽屉关闭即清空）。
    async function rotateSubscription() {
      if (!S.drawer || !S.drawer.username) return;
      const username = S.drawer.username;
      const ok = await confirmDialog(S.drawerSub || ($('#sub-url') && $('#sub-url').value) ? '重新生成订阅链接？' : '生成订阅链接？',
        '旧链接（如果有）会立即失效；新链接里的令牌只显示这一次，请生成后马上复制保存。', '生成');
      if (!ok) return;
      drawerError('');
      try {
        const data = await api('/api/users/' + encodeURIComponent(username) + '/subscription', { method: 'POST' });
        S.drawerSub = { username, url: location.origin + (data.sub_path || '') };
        showToast('订阅链接已生成，请立即复制（令牌不再显示）', 'success');
        await loadData();
      } catch (err) {
        drawerError(err.message);
      }
    }

    async function revokeSubscription() {
      if (!S.drawer || !S.drawer.username) return;
      const username = S.drawer.username;
      drawerError('');
      try {
        await api('/api/users/' + encodeURIComponent(username) + '/subscription', { method: 'DELETE' });
        S.drawerSub = null;
        showToast('订阅链接已吊销', 'success');
        await loadData();
      } catch (err) {
        drawerError(err.message);
      }
    }

    async function copySubscriptionUrl() {
      const input = $('#sub-url');
      const url = (S.drawerSub && S.drawerSub.url) || (input ? input.value : '');
      if (!url) { showToast('请先生成订阅链接（令牌只在生成时显示一次）', 'error'); return; }
      const ok = await copyText(url);
      showToast(ok ? '订阅链接已复制' : '复制失败，请手动选择地址复制', ok ? 'success' : 'error');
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


    // ---- 爱快 OpenVPN 填写向导（后端 GET /api/users/{name}/ikuai-openvpn）----
    // 数据只留在内存里（ikuaiGuideState），不写 localStorage、不打日志。
    let ikuaiGuideState = { username: '', guide: null };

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
        if (row.copy) actions += `<button type="button" class="btn-sm" data-copy="${esc(raw)}" data-copy-label="${esc(row.label)}">复制</button>`;
        if (!row.secret) actions += '<button type="button" class="btn-sm" data-ikuai-toggle>展开</button>';
      } else if (row.kind === 'blank') {
        value = '<span class="muted">留空</span>';
      } else {
        const v = String(row.value == null ? '' : row.value);
        value = v ? `<code>${esc(v)}</code>` : '<span class="muted">—</span>';
        if (row.copy && v) actions += `<button type="button" class="btn-sm" data-copy="${esc(v)}" data-copy-label="${esc(row.label)}">复制</button>`;
      }
      return `<tr${row.emphasis ? ' class="ikuai-emphasis"' : ''}>${label}<td>${value}${source}${note}</td><td class="ikuai-actions">${actions}</td></tr>`;
    }

    function ikuaiGuideHtml(guide) {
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
        if (done) showToast('爱快填写项已复制', 'success');
        else showTextDialog('爱快填写项（全选后复制）', guide.text || '');
      });
      const fixBtn = box.querySelector('#ikuai-guide-fix');
      if (fixBtn) fixBtn.addEventListener('click', () => applyIKuaiGuideFix(username));
    }

    async function loadIKuaiGuide(username) {
      const box = $('#ikuai-guide-body');
      if (!box || !username) return;
      ikuaiGuideState = { username, guide: null };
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
        await api(fix.path, { method: fix.method, body: JSON.stringify(fix.body) });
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
  renderDrawer,
  setDrawerTab,
  refreshSaveBar,
  markDrawerDirty,
  saveUserUnified,
  syncBillingCycleFields,
  syncBillingRuleForm,
  saveUserBilling,
  rechargeUser,
  showModalDialog,
  openDrawer,
  requestCloseDrawer,
  closeDrawer,
  drawerError,
  saveUserNote,
  saveUserServices,
  wizardDefaultState,
  updateWizardSummary,
  updateWizardRuleSummary,
  renderAddWizard,
  validateWizardStep,
  submitWizardUser,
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
  ikuaiGuideState,
  ikuaiCompatClass,
  ikuaiRowHtml,
  ikuaiGuideHtml,
  wireIKuaiGuide,
  loadIKuaiGuide,
  applyIKuaiGuideFix,
};
