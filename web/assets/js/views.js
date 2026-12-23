    function renderOverview() {
      const services = S.status ? S.status.services : {};
      const defs = Object.keys(serviceDefs);
      const running = defs.filter((k) => stateClass(services[k]) === 'running').length;
      const failed = defs.some((k) => stateClass(services[k]) === 'failed');
      const activeSessions = S.sessions.filter((s) => s.online);
      const healthy = running === defs.length;
      const verdict = healthy ? '全部协议运行中' : failed ? '部分协议异常，请检查' : `还有 ${defs.length - running} 个协议未运行`;
      const pills = defs.map((k) => {
        const cls = stateClass(services[k]);
        return `<span class="protocol-pill ${cls}"><span class="dot ${cls}" aria-hidden="true"></span><strong>${esc(serviceDefs[k].name)}</strong> · ${stateLabel(services[k])}</span>`;
      }).join('');
      return `<section class="health-rail">
        <div class="health-main">
          <h2 class="health-verdict ${healthy ? '' : 'bad'}">${esc(verdict)}</h2>
          <div class="health-pills">${pills}</div>
        </div>
        <div class="health-meta">
          <span>服务器 <code>${esc(S.status ? S.status.public_host : '—')}</code></span>
          <span>${S.users.length} 个用户</span>
          <a class="link" href="#/connections">${activeSessions.length} 个在线会话</a>
          <button type="button" class="btn" id="open-history-btn">历史趋势</button>
        </div>
      </section>
      ${renderResourcesSection()}
      ${renderMonitorSection()}
      <section class="section">
        <div class="section-head"><h2>在线会话</h2><a class="link" href="#/connections">查看全部</a></div>
        <div id="sessions-live">${sessionTable(activeSessions)}</div>
      </section>
      <div class="host-sections">
        ${renderHostSection()}
        ${renderInterfaceSection()}
      </div>
      <section class="section">
        <div class="section-head"><h2>最近事件</h2><a class="link" href="#/logs">查看全部</a></div>
        ${eventList(S.events, 5)}
      </section>`;
    }

    function renderUsers() {
      const count = S.users.length;
      const online = onlineUsers();
      const stats = {
        all: S.users.length,
        online: S.users.filter((u) => u.enabled && online.has(u.username)).length,
        offline: S.users.filter((u) => u.enabled && !online.has(u.username)).length,
        disabled: S.users.filter((u) => !u.enabled && u.disabled_reason !== 'quota').length,
        quota: S.users.filter((u) => !u.enabled && u.disabled_reason === 'quota').length
      };
      const userChips = uiFilterChips([
        { value: 'all', label: '全部', count: stats.all },
        { value: 'online', label: '在线', count: stats.online },
        { value: 'offline', label: '离线', count: stats.offline },
        { value: 'disabled', label: '手动停用', count: stats.disabled },
        { value: 'quota', label: '配额耗尽', count: stats.quota }
      ], S.userFilter, 'data-user-filter-set', '按用户状态筛选');
      return `${userChips}
        <div class="toolbar">
          <div class="search"><input id="user-search" type="search" placeholder="搜索用户名、备注或隧道 IP" value="${esc(S.userQuery)}" aria-label="搜索用户"></div>
          <button class="primary" type="button" id="add-user-btn">添加用户</button>
          <select id="bulk-action" aria-label="批量操作用户" title="先勾选用户，再选择批量操作" disabled>
            <option value="" selected>批量操作</option>
            <option value="enable">启用</option>
            <option value="disable">停用</option>
            <option value="delete">删除</option>
          </select>
          <span class="count" id="users-count">${count} 个用户</span>
        </div>
        <div class="panel table-wrap"><table class="users-table">
          <thead><tr><th class="col-select"><input type="checkbox" id="users-select-all" aria-label="选择当前筛选下的全部用户"></th><th>用户名</th><th>状态</th><th>L2TP / IPsec IP</th><th>WireGuard IP</th><th>本期流量</th><th></th></tr></thead>
          <tbody id="users-body"></tbody>
        </table></div>
        <details class="section-fold">
          <summary>说明：字段与计费口径<span class="subtle">展开查看</span></summary>
          <div class="subtle" style="padding-bottom:14px">点击“详情”查看状态、开通服务、拨号限制与备注，并在计费标签中设置周期/配额/限速或充值。新账号必须至少开通一项服务；未勾选的服务不可连接。本期流量为账号计费周期累计（双向），重连不清零。</div>
        </details>`;
    }

    function userRows() {
      const online = onlineUsers();
      const q = S.userQuery.trim().toLowerCase();
      const rows = S.users.filter((u) => {
        if (q && !u.username.toLowerCase().includes(q) && !(u.note || '').toLowerCase().includes(q) && !(u.l2tp_address || '').toLowerCase().includes(q) && !(u.wg_address || '').toLowerCase().includes(q)) return false;
        if (S.userFilter === 'disabled' && (u.enabled || u.disabled_reason === 'quota')) return false;
        if (S.userFilter === 'quota' && !(!u.enabled && u.disabled_reason === 'quota')) return false;
        if (S.userFilter === 'online' && !(u.enabled && online.has(u.username))) return false;
        if (S.userFilter === 'offline' && !(u.enabled && !online.has(u.username))) return false;
        return true;
      });
      if (!rows.length) return `<tr><td colspan="7"><div class="empty"><strong>没有匹配的用户</strong>${S.users.length ? '调整搜索条件或筛选条件。' : '点击“添加用户”创建第一个账号。'}</div></td></tr>`;
      return rows.map((u) => {
        let state = '离线', cls = 'offline';
        const uu = S.usage[u.username] || {};
        const total = Number(uu.total_bytes || 0);
        const quota = Number((uu.quota_bytes != null ? uu.quota_bytes : u.quota_bytes) || 0);
        const usageText = quota > 0
          ? `${fmtBytes(total)} / ${fmtBytes(quota)} · ${Math.min(100, total * 100 / quota).toFixed(0)}%`
          : `${fmtBytes(total)} · 不限量`;
        if (!u.enabled) { state = '已停用'; cls = 'disabled'; }
        else if (online.has(u.username)) { state = '在线'; cls = 'online'; }
        const l2tpAllowed = userServices(u).includes('l2tp');
        const liveL2TPSession = (S.sessions || []).find((sess) => sess.online && sess.protocol === 'l2tp' && sess.username === u.username);
        const reason = !u.enabled && u.disabled_reason === 'quota' ? '流量配额已用尽' 
          : !u.enabled && u.disabled_reason === 'balance' ? '预付费余额不足' : '';
        return `<tr>
          <td class="col-select"><input type="checkbox" class="user-select" data-select-user="${esc(u.username)}" aria-label="选择用户 ${esc(u.username)}" ${S.selectedUsers.has(u.username) ? 'checked' : ''}></td>
          <td class="user-cell"><button type="button" class="link-btn" data-open-user="${esc(u.username)}">${esc(u.username)}</button>${u.note ? `<div class="subtle user-note-line" title="${esc(u.note)}">${esc(u.note)}</div>` : ''}<div class="user-meta-line"><span class="service-badges">${serviceBadgesHtml(u)}</span><span class="subtle">${u.max_sessions > 0 ? `最多 ${u.max_sessions} 路` : '拨号不限'}</span></div></td>
          <td data-label="状态"><span class="badge ${cls}"${reason ? ` title="${esc(reason)}"` : ''}>${state}</span>${reason ? `<div class="subtle">${esc(reason)}</div>` : ''}</td>
          <td data-label="L2TP IP">${l2tpAllowed ? (liveL2TPSession && liveL2TPSession.tunnel_ip ? `<code>${esc(liveL2TPSession.tunnel_ip)}</code>` : '<span class="muted">动态分配</span>') : '<span class="muted">未开通</span>'}</td>
          <td data-label="WireGuard IP"><code>${esc(u.wg_address || '—')}</code></td>
          <td class="subtle" data-label="本期流量">${esc(usageText)}</td>
          <td data-label="操作"><div class="row-actions"><button type="button" data-open-user="${esc(u.username)}">详情</button><button type="button" data-open-billing="${esc(u.username)}">计费</button></div></td>
        </tr>`;
      }).join('');
    }

    function syncUserRows() {
      const body = $('#users-body');
      if (body) body.innerHTML = userRows();
      const count = $('#users-count');
      if (count) count.textContent = S.users.length + ' 个用户';
      syncUserSelectionUI();
    }

    function syncUserSelectionUI() {
      const existing = new Set((S.users || []).map((u) => u.username));
      Array.from(S.selectedUsers).forEach((name) => { if (!existing.has(name)) S.selectedUsers.delete(name); });
      const n = S.selectedUsers.size;
      const select = $('#bulk-action');
      if (select) {
        select.disabled = n === 0;
        if (n === 0) select.value = '';
      }
      const count = $('#users-count');
      if (count) count.textContent = n ? `已选 ${n} 个 · 共 ${S.users.length} 个用户` : `${S.users.length} 个用户`;
      const all = $('#users-select-all');
      if (all) {
        const boxes = Array.from(document.querySelectorAll('.user-select'));
        all.checked = boxes.length > 0 && boxes.every((b) => b.checked);
      }
    }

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
      parts.push(up > 0 || down > 0 ? `带宽 ↑${up > 0 ? up + ' kbit/s' : '不限'} / ↓${down > 0 ? down + ' kbit/s' : '不限'}` : '不限速');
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
        const bw = up > 0 || down > 0 ? `↑ ${up > 0 ? up + ' kbit/s' : '不限'}<br>↓ ${down > 0 ? down + ' kbit/s' : '不限'}` : '<span class="muted">不限速</span>';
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
          <button class="primary" type="button" id="add-rule-btn">新建计费规则</button>
        </div>
        ${rules.length ? `<div class="panel table-wrap"><table class="rules-table">
          <thead><tr><th>规则名称</th><th>套餐类型 / 周期</th><th>流量配额</th><th>带宽限制</th><th>流量单价</th><th>套用用户</th><th>操作</th></tr></thead>
          <tbody>${rows}</tbody>
        </table></div>` : `<div class="panel"><div class="empty"><strong>还没有计费规则</strong>点击“新建计费规则”设置周期、流量配额、带宽限制和流量单价，然后在添加用户时选择套用。</div></div>`}
        <div class="subtle" style="margin-top:12px">规则只定义周期/配额/带宽/单价，不包含余额；余额仍在“用户 → 计费”里手工充值。删除规则前需要先把使用它的用户改派为其它规则或取消套用。</div>
      </section>
      <section class="section">
        <div class="section-head"><h2>用户计费概览</h2><span class="subtle">查看每个用户当前套用的规则、本期流量与余额</span></div>
        ${S.users.length ? `<div class="panel table-wrap"><table class="billing-users-table">
          <thead><tr><th>用户</th><th>套用规则</th><th>本期流量</th><th>预付费余额</th><th>操作</th></tr></thead>
          <tbody>${S.users.map((u) => {
            const uu = S.usage[u.username] || {};
            const quota = Number((uu.quota_bytes != null ? uu.quota_bytes : u.quota_bytes) || 0);
            const total = Number(uu.total_bytes || 0);
            const rule = u.billing_rule_id ? billingRuleById(u.billing_rule_id) : null;
            const balance = Number((uu.balance_cents != null ? uu.balance_cents : u.balance_cents) || 0);
            return `<tr>
              <td data-label="用户"><strong>${esc(u.username)}</strong>${u.note ? `<div class="subtle">${esc(u.note)}</div>` : ''}</td>
              <td data-label="套用规则">${rule ? esc(rule.name) : '<span class="muted">自定义 / 不套用规则</span>'}</td>
              <td data-label="本期流量">${quota > 0 ? `${fmtBytes(total)} / ${fmtBytes(quota)}` : `${fmtBytes(total)} · 不限量`}</td>
              <td data-label="预付费余额">${fmtMoney(balance)}</td>
              <td data-label="操作"><button type="button" data-open-billing="${esc(u.username)}">查看计费</button></td>
            </tr>`;
          }).join('')}</tbody>
        </table></div>` : '<div class="panel"><div class="empty"><strong>还没有用户</strong>创建用户后可在这里查看每个用户的计费概况。</div></div>'}
      </section>`;
    }

    function openRuleDrawer(mode, ruleId) {
      S.drawerReturnFocus = document.activeElement;
      S.drawer = mode === 'edit' ? { mode: 'rule-edit', ruleId } : { mode: 'rule-add' };
      S.drawerDirty = false;
      renderDrawer();
      $('#drawer').classList.add('open');
      $('#drawer-backdrop').classList.add('open');
      $('#drawer').setAttribute('aria-hidden', 'false');
      document.body.style.overflow = 'hidden';
    }

    function renderRuleDrawer() {
      const isEdit = S.drawer.mode === 'rule-edit';
      const rule = isEdit ? billingRuleById(S.drawer.ruleId) : null;
      if (isEdit && !rule) return closeDrawer();
      $('#drawer-title').textContent = isEdit ? '编辑计费规则' : '新建计费规则';
      $('#drawer-sub').textContent = '设置周期、流量配额、带宽限制和流量单价';
      const mode = rule ? normalizeBillingCycleMode(rule.cycle_mode) : 'month';
      const days = rule && rule.cycle_days ? rule.cycle_days : 30;
      const quotaGB = rule && rule.quota_bytes > 0 ? (rule.quota_bytes / 1073741824).toFixed(2).replace(/\.?0+$/, '') : '0';
      const priceYuan = rule ? (Number(rule.price_per_gb_cents || 0) / 100).toFixed(2) : '0.00';
      const body = $('#drawer-body');
      body.innerHTML = `<form id="rule-form" class="stack billing-form">
        <div class="field"><label for="rule-name">规则名称</label><input id="rule-name" type="text" maxlength="40" placeholder="例如：标准 100G / 月" value="${esc(rule ? rule.name : '')}" required></div>
        <div class="field"><label for="rule-description">说明（可选）</label><input id="rule-description" type="text" maxlength="200" placeholder="例如：适合普通办公用户" value="${esc(rule ? rule.description || '' : '')}"></div>
        <div class="field-row">
          <div class="field"><label for="rule-cycle-mode">套餐类型 / 周期</label><select id="rule-cycle-mode">
            ${billingCycleOptions(mode)}
          </select></div>
          <div class="field" id="rule-cycle-days-wrap" ${mode === 'custom' ? '' : 'hidden'}><label for="rule-cycle-days">自定义天数（1-366）</label><input id="rule-cycle-days" type="number" min="1" max="366" step="1" value="${esc(days)}"></div>
        </div>
        <div class="field"><label for="rule-quota">每周期流量配额（GiB，0 = 不限量）</label><input id="rule-quota" type="number" min="0" step="0.01" value="${esc(quotaGB)}"></div>
        <div class="field-row">
          <div class="field"><label for="rule-upload">上行限制（kbit/s，0 = 不限速）</label><input id="rule-upload" type="number" min="0" step="1" value="${esc(rule ? rule.upload_kbps || 0 : 0)}"></div>
          <div class="field"><label for="rule-download">下行限制（kbit/s，0 = 不限速）</label><input id="rule-download" type="number" min="0" step="1" value="${esc(rule ? rule.download_kbps || 0 : 0)}"></div>
        </div>
        <div class="field"><label for="rule-price">流量单价（元/GiB，0 = 不按金额扣费）</label><input id="rule-price" type="number" min="0" step="0.01" value="${esc(priceYuan)}"></div>
        <p class="form-error" id="rule-error" role="alert"></p>
        <div class="dialog-actions" style="justify-content:flex-start">
          <button type="submit" class="primary">${isEdit ? '保存规则' : '创建规则'}</button>
          ${isEdit ? '<button type="button" class="danger" id="delete-rule-btn">删除规则</button>' : ''}
        </div>
      </form>
      <div class="notice" style="margin-top:14px">添加用户时可在下拉框选择此规则；用户详情“计费”中也可以切换规则。取消套用后用户保留当前数值并变为自定义。</div>`;
      const modeSelect = $('#rule-cycle-mode');
      if (modeSelect) modeSelect.addEventListener('change', () => {
        const wrap = $('#rule-cycle-days-wrap');
        if (wrap) wrap.hidden = modeSelect.value !== 'custom';
      });
      const form = $('#rule-form');
      if (form) form.addEventListener('submit', saveBillingRule);
      const del = $('#delete-rule-btn');
      if (del) del.addEventListener('click', () => deleteBillingRule(S.drawer.ruleId));
      setTimeout(() => { const name = $('#rule-name'); if (name) name.focus(); }, 20);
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
        upload_kbps: Math.round(upload), download_kbps: Math.round(download),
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

    function renderServices() {
      const services = S.status ? S.status.services : {};
      const defs = Object.keys(serviceDefs);
      const defaultPorts = { openvpn: 1194, l2tp: 1701, wireguard: 51820 };
      const defaultPools = { openvpn: ['10.8.0.2', '10.8.0.253'], l2tp: ['10.77.0.2', '10.77.0.254'], wireguard: ['10.66.0.2', '10.66.0.254'] };
      const poolHints = {
        openvpn: '客户端连接时从该地址池按低→高动态分配。',
        l2tp: '客户端拨号时从该地址池按低→高动态分配，不再为用户保存固定 IP。',
        wireguard: 'WireGuard 没有 DHCP：新建用户时从该地址池按低→高分配固定 IP，已有用户地址不变。'
      };
      const portHints = {
        openvpn: '修改后保存会重写服务端配置并重启 OpenVPN，同时自动在防火墙放行新端口；客户端需同步改端口。',
        l2tp: '修改后保存会重启 strongSwan 与 xl2tpd 并在防火墙放行新端口；IPsec IKE 仍使用固定 UDP 500/4500。',
        wireguard: '修改后保存会重写 wg0.conf 并重启 WireGuard，同时自动在防火墙放行新端口；客户端 Endpoint 需同步修改。'
      };
      return `<section class="section">
        <div class="section-head"><h2>协议服务</h2><span class="subtle">启停/重启立即生效；端口、开机自启、LZO 点击“保存服务设置”后生效</span></div>
        <div class="stack" data-service-settings>${defs.map((k) => {
          const svc = services[k] || {};
          const def = serviceDefs[k];
          const port = svc.port || defaultPorts[k];
          const poolStart = svc.pool_start || defaultPools[k][0];
          const poolEnd = svc.pool_end || defaultPools[k][1];
          return `<div class="panel service-card">
            ${serviceRow({ key: k, ...svc }, false)}
            <details class="service-config-details" data-service-config="${k}"${S.serviceConfigOpen.has(k) ? ' open' : ''}>
              <summary>接入配置（保存后生效）</summary>
              <div class="service-config-block">
                <div class="service-port-form">
                  <div class="field service-port-field"><label for="service-port-${k}">监听端口（UDP）</label><div class="password-input-line"><input id="service-port-${k}" data-service-port-input="${k}" type="number" min="1" max="65535" step="1" value="${port}" inputmode="numeric"><button type="button" data-service-port-random="${k}" title="随机生成非常用端口">随机</button></div></div>
                  <div class="service-toggles">
                    <label class="service-check"><input type="checkbox" data-service-autostart="${k}" ${svc.enabled ? 'checked' : ''}><span>开机启动</span></label>
                    ${k === 'openvpn' ? `<label class="service-check"><input type="checkbox" data-service-lzo ${(S.status && S.status.openvpn_lzo !== false) ? 'checked' : ''}><span>LZO 压缩</span></label>` : ''}
                  </div>
                </div>
                <div class="service-pool-form">
                  <div class="field"><label for="service-pool-start-${k}">地址池起始 IP</label><input id="service-pool-start-${k}" data-service-pool-start="${k}" type="text" inputmode="decimal" autocomplete="off" value="${esc(poolStart)}" placeholder="${esc(defaultPools[k][0])}"></div>
                  <div class="field"><label for="service-pool-end-${k}">地址池结束 IP</label><input id="service-pool-end-${k}" data-service-pool-end="${k}" type="text" inputmode="decimal" autocomplete="off" value="${esc(poolEnd)}" placeholder="${esc(defaultPools[k][1])}"></div>
                </div>
                <div class="service-hint">${esc(poolHints[k])} 保存后${k === 'wireguard' ? '只影响后续新建用户' : '会重启对应服务，现有客户端需要重连'}。</div>
                <div class="service-hint">${esc(portHints[k])}</div>
                ${k === 'openvpn' ? '<div class="service-hint">LZO：开启兼容爱快默认勾选压缩；关闭后客户端也必须取消 LZO，否则可能无法连接。</div>' : ''}
              </div>
            </details>
            <div class="notice service-note"><strong>${esc(def.name)} 说明：</strong>${esc(def.note)}</div>
          </div>`;
        }).join('')}</div>
        <div class="service-save-bar">
          <span class="subtle" id="service-dirty-hint" hidden>有未保存更改</span>
          <button type="button" id="discard-service-settings" hidden>放弃</button>
          <button type="button" class="primary" id="save-service-settings" disabled>保存服务设置</button>
          <p class="form-error" id="service-settings-error" role="alert"></p>
        </div>
        <div class="drawer-section drawer-danger-zone">
          <h3>危险操作</h3>
          <div class="subtle">重启全部 VPN 会中断所有服务上的在线会话，仅在异常时使用。</div>
          <button type="button" class="danger" id="restart-all-vpn">重启全部 VPN</button>
        </div>
      </section>`;
    }

    async function saveAllServiceSettings(button) {
      const err = $('#service-settings-error');
      if (err) err.textContent = '';
      const names = ['openvpn', 'l2tp', 'wireguard'];
      const services = (S.status && S.status.services) || {};
      const changes = [];
      const seenPorts = new Set();
      const defaultPools = { openvpn: ['10.8.0.2', '10.8.0.253'], l2tp: ['10.77.0.2', '10.77.0.254'], wireguard: ['10.66.0.2', '10.66.0.254'] };
      for (const name of names) {
        const input = document.querySelector(`[data-service-port-input="${name}"]`);
        const auto = document.querySelector(`[data-service-autostart="${name}"]`);
        const poolStartInput = document.querySelector(`[data-service-pool-start="${name}"]`);
        const poolEndInput = document.querySelector(`[data-service-pool-end="${name}"]`);
        if (!input) continue;
        const poolStart = poolStartInput ? poolStartInput.value.trim() : '';
        const poolEnd = poolEndInput ? poolEndInput.value.trim() : '';
        if (!poolStart || !poolEnd) {
          if (err) err.textContent = `${name} 地址池需要填写起始和结束 IP`;
          return;
        }
        const port = Number(input.value.trim());
        if (!Number.isInteger(port) || port < 1 || port > 65535) {
          if (err) err.textContent = '端口需为 1-65535 之间的整数';
          return;
        }
        if (port === Number((S.status && S.status.panel_port) || 8080) || port === 500 || port === 4500) {
          if (err) err.textContent = `端口 ${port} 已被面板或 IPsec 固定端口占用`;
          return;
        }
        if (seenPorts.has(port)) {
          if (err) err.textContent = '不同服务不能使用相同端口';
          return;
        }
        seenPorts.add(port);
        const svc = services[name] || {};
        const curPort = Number(svc.port || ({ openvpn: 1194, l2tp: 1701, wireguard: 51820 })[name]);
        const curEnabled = !!svc.enabled;
        const nextEnabled = auto ? !!auto.checked : curEnabled;
        const lzo = document.querySelector('[data-service-lzo]');
        const curLZO = S.status ? S.status.openvpn_lzo !== false : true;
        const nextLZO = name === 'openvpn' && lzo ? !!lzo.checked : curLZO;
        const curPoolStart = svc.pool_start || defaultPools[name][0];
        const curPoolEnd = svc.pool_end || defaultPools[name][1];
        changes.push({ name, port, portChanged: port !== curPort, autoChanged: nextEnabled !== curEnabled, enabled: nextEnabled, lzoChanged: name === 'openvpn' && nextLZO !== curLZO, lzoEnabled: nextLZO, poolStart, poolEnd, poolChanged: poolStart !== curPoolStart || poolEnd !== curPoolEnd, active: !!svc.active });
      }
      const pending = changes.filter((c) => c.portChanged || c.autoChanged || c.lzoChanged || c.poolChanged);
      if (!pending.length) {
        showToast('没有需要保存的更改', 'success');
        return;
      }
      if (pending.some((c) => (c.portChanged || c.lzoChanged || (c.poolChanged && c.name !== 'wireguard')) && c.active)) {
        const ok = await confirmDialog('修改服务配置并保存？', '修改端口、地址池或 OpenVPN LZO 压缩会重写配置并重启对应服务，现有客户端可能需要重连。', '保存服务设置');
        if (!ok) return;
      }
      button.disabled = true;
      try {
        for (const c of pending) {
          if (c.poolChanged) {
            await api('/api/services/' + encodeURIComponent(c.name), { method: 'POST', body: JSON.stringify({ action: 'pool', pool_start: c.poolStart, pool_end: c.poolEnd }) });
          }
          if (c.portChanged) {
            await api('/api/services/' + encodeURIComponent(c.name), { method: 'POST', body: JSON.stringify({ action: 'port', port: c.port }) });
          }
          if (c.lzoChanged) {
            await api('/api/services/openvpn', { method: 'POST', body: JSON.stringify({ action: 'lzo', enabled: c.lzoEnabled }) });
          }
          if (c.autoChanged) {
            await api('/api/services/' + encodeURIComponent(c.name), { method: 'POST', body: JSON.stringify({ action: 'autostart', enabled: c.enabled }) });
          }
        }
        S.serviceConfigOpen.clear();
        showToast('服务设置已保存', 'success');
        await loadData();
      } catch (e) {
        if (err) err.textContent = e.message;
        else showToast(e.message, 'error');
      } finally {
        button.disabled = false;
      }
    }

    function filteredSessions() {
      return S.sessions.filter((s) => s.online && (S.sessionFilter === 'all' || s.protocol === S.sessionFilter));
    }

    function renderConnections() {
      const allSessions = (S.sessions || []).filter((sess) => sess.online);
      const sessions = filteredSessions();
      const counts = { all: allSessions.length, openvpn: 0, l2tp: 0, wireguard: 0 };
      allSessions.forEach((sess) => { if (counts[sess.protocol] !== undefined) counts[sess.protocol]++; });
      const labels = [['all', '全部'], ['openvpn', 'OpenVPN'], ['l2tp', 'L2TP / IPsec'], ['wireguard', 'WireGuard']];
      const totalRx = allSessions.reduce((sum, sess) => sum + Number(sess.rx_rate || 0), 0);
      const totalTx = allSessions.reduce((sum, sess) => sum + Number(sess.tx_rate || 0), 0);
      const connSummary = uiSummaryStrip([
        { label: '在线会话', value: `${allSessions.length} 个` },
        { label: 'OpenVPN', value: `${counts.openvpn} 个` },
        { label: 'L2TP / IPsec', value: `${counts.l2tp} 个` },
        { label: 'WireGuard', value: `${counts.wireguard} 个` },
        { label: '实时总吞吐', value: `↓ ${fmtRate(totalRx)} · ↑ ${fmtRate(totalTx)}` }
      ], 'connections-summary', '在线会话概览');
      const sessionChips = uiFilterChips(labels.map(([value, label]) => ({ value, label, count: counts[value] })), S.sessionFilter, 'data-session-filter', '按协议筛选在线会话');
      return `${connSummary}
        ${sessionChips}
        <div class="toolbar">
          <span class="count" id="session-count">${sessions.length} 个在线会话</span>
        </div>
        <div id="sessions-live">${sessionTable(sessions)}</div>
        <details class="section-fold">
          <summary>说明：会话来源与流量口径<span class="subtle">展开查看</span></summary>
          <div class="subtle" style="padding-bottom:14px">会话来自 OpenVPN 状态文件、WireGuard 对端握手和 PPP 接口。实时速率是每秒流量（B/s）；“本次连接累计”从本次连接建立起算（重连归零），“本期累计”是账号当前计费周期累计（含本次连接，重连不清零）。</div>
        </details>`;
    }

    function filteredEvents() {
      const query = S.eventQuery.trim().toLowerCase();
      return S.events.filter((e) => {
        if (S.eventFilter !== 'all' && e.level !== S.eventFilter) return false;
        const category = e.category || 'system';
        if (S.eventCategory !== 'all' && category !== S.eventCategory) return false;
        const haystack = `${e.message || ''} ${e.details || ''} ${EVENT_CATEGORY_LABELS[category] || category}`.toLowerCase();
        if (query && !haystack.includes(query)) return false;
        return true;
      });
    }

    function renderLogs() {
      const counts = { all: (S.events || []).length, info: 0, warn: 0, error: 0 };
      (S.events || []).forEach((e) => { if (counts[e.level] !== undefined) counts[e.level]++; });
      const levels = [['all', '全部'], ['info', '信息'], ['warn', '警告'], ['error', '错误']];
      const levelChips = uiFilterChips(levels.map(([value, label]) => ({ value, label, count: counts[value] })), S.eventFilter, 'data-event-level', '按事件级别筛选');
      const categoryOptions = Object.entries(EVENT_CATEGORY_LABELS)
        .map(([value, label]) => `<option value="${value}" ${S.eventCategory === value ? 'selected' : ''}>${label}</option>`).join('');
      const latestEvent = (S.events || [])[0];
      const logSummary = uiSummaryStrip([
        { label: '事件总数', value: `${counts.all} 条` },
        { label: '警告', value: `${counts.warn} 条` },
        { label: '错误', value: `${counts.error} 条` },
        { label: '最近事件', value: latestEvent ? fmtTime(latestEvent.time) : '—' }
      ], 'log-summary', '日志概览');
      return `${logSummary}${levelChips}
        <div class="toolbar">
          <select id="event-category" aria-label="筛选事件分类">${categoryOptions}</select>
          <div class="search"><input id="event-search" type="search" placeholder="搜索事件内容或详情" value="${esc(S.eventQuery)}" aria-label="搜索事件"></div>
          <span class="count" id="event-count"></span>
        </div>
        <div id="event-log"></div>
        <details class="section-fold">
          <summary>说明：事件存储与保留策略<span class="subtle">展开查看</span></summary>
          <div class="subtle" style="padding-bottom:14px">事件持久化在服务端 events.json，保留最近 1000 条；包含级别、分类、时间和服务端结构化详情（客户端、隧道 IP、接口、来源地址、流量计数等）。</div>
        </details>`;
    }

    function syncEventRows() {
      const target = $('#event-log');
      if (!target) return;
      const events = filteredEvents();
      target.innerHTML = eventList(events, 1000, '没有匹配的事件', '调整级别、分类或搜索条件。');
      const count = $('#event-count');
      if (count) count.textContent = `${events.length} / ${S.events.length} 条事件`;
    }

    function generateRandomPassword(length = 16) {
      const groups = ['ABCDEFGHJKLMNPQRSTUVWXYZ', 'abcdefghijkmnopqrstuvwxyz', '23456789'];
      const all = groups.join('');
      const out = [];
      const rnd = (n) => {
        const arr = new Uint32Array(1);
        crypto.getRandomValues(arr);
        return arr[0] % n;
      };
      for (const g of groups) out.push(g[rnd(g.length)]);
      while (out.length < length) out.push(all[rnd(all.length)]);
      for (let i = out.length - 1; i > 0; i--) {
        const j = rnd(i + 1);
        [out[i], out[j]] = [out[j], out[i]];
      }
      return out.join('');
    }

    function generateRandomUsername(length = 8) {
      const letters = 'abcdefghjkmnpqrstuvwxyz';
      const chars = letters + '23456789';
      const rnd = (n) => {
        const arr = new Uint32Array(1);
        crypto.getRandomValues(arr);
        return arr[0] % n;
      };
      const existing = new Set((S.users || []).map((u) => String(u.username || '').toLowerCase()));
      for (let attempt = 0; attempt < 100; attempt++) {
        let name = letters[rnd(letters.length)];
        while (name.length < length) name += chars[rnd(chars.length)];
        if (!existing.has(name)) return name;
      }
      return 'user' + String(Date.now()).slice(-6);
    }

    function generateRandomPSK(length = 32) {
      const chars = 'ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789';
      const rnd = (n) => {
        const arr = new Uint32Array(1);
        crypto.getRandomValues(arr);
        return arr[0] % n;
      };
      let out = '';
      while (out.length < length) out += chars[rnd(chars.length)];
      return out;
    }

    function generateRandomPort(service, currentPort) {
      const commonPorts = new Set([
        20, 21, 22, 23, 25, 53, 67, 68, 69, 80, 110, 123, 143, 389, 443, 465, 587, 636, 993, 995,
        1080, 1194, 1433, 1521, 1701, 1702, 1723, 1883, 2049, 2181, 2375, 2376, 3000, 3128, 3306,
        3389, 4443, 4500, 5000, 5432, 5672, 5900, 6379, 6443, 7000, 7890, 7897, 8000, 8008, 8080,
        8081, 8443, 8888, 9000, 9090, 9200, 9300, 9418, 10000, 10086, 10443, 11211, 12345, 20000,
        27017, 30000, 40000, 50000, 51820, 60000
      ]);
      const services = (S.status && S.status.services) || {};
      const used = new Set();
      for (const [key, svc] of Object.entries(services)) {
        if (key !== service && svc && Number(svc.port)) used.add(Number(svc.port));
      }
      if (Number(currentPort)) used.add(Number(currentPort));
      const rnd = (n) => {
        const arr = new Uint32Array(1);
        crypto.getRandomValues(arr);
        return arr[0] % n;
      };
      const isUncommon = (port) => {
        const s = String(port);
        if (commonPorts.has(port) || used.has(port)) return false;
        if (/(.)\1\1/.test(s)) return false;
        if (/(012|123|234|345|456|567|678|789|987|876|765|654|543|432|321|210)/.test(s)) return false;
        if (/(00|11|22|33|44|55|66|77|88|99)$/.test(s)) return false;
        if (port % 1000 === 0 || port % 100 === 0) return false;
        return true;
      };
      for (let i = 0; i < 500; i++) {
        const port = 10000 + rnd(50000); // 5 位端口：10000-59999
        if (isUncommon(port)) return port;
      }
      for (let port = 10001; port < 60000; port += 2) {
        if (isUncommon(port)) return port;
      }
      return 28471;
    }

    function releaseNotesHTML(md) {
      const text = String(md || '').replace(/\r/g, '').trim();
      if (!text) return '<p class="subtle">该版本没有填写更新说明。</p>';
      const inline = (s) => esc(s)
        .replace(/`([^`]+)`/g, '<code>$1</code>')
        .replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>')
        .replace(/\[([^\]]+)\]\((https?:\/\/[^\s)]+)\)/g, '<a href="$2" target="_blank" rel="noopener noreferrer">$1</a>');
      let html = '';
      let inList = false;
      const closeList = () => { if (inList) { html += '</ul>'; inList = false; } };
      text.split('\n').forEach((raw) => {
        const line = raw.trim();
        if (!line) { closeList(); return; }
        const heading = line.match(/^#{1,6}\s+(.*)$/);
        if (heading) { closeList(); html += `<h4>${inline(heading[1])}</h4>`; return; }
        const item = line.match(/^[-*]\s+(.*)$/);
        if (item) {
          if (!inList) { html += '<ul>'; inList = true; }
          html += `<li>${inline(item[1])}</li>`;
          return;
        }
        closeList();
        html += `<p>${inline(line)}</p>`;
      });
      closeList();
      return html;
    }

    function renderSettings() {
      const status = S.status || {};
      const host = status.public_host || '';
      const ovpnPort = Number(status.openvpn_port || 1194);
      const l2tpPort = Number(status.l2tp_port || 1701);
      const wgPort = Number(status.wireguard_port || 51820);
      const panelPort = Number(status.panel_port || 8080);
      const dns = (status.dns || []).join(', ');
      const psk = status.l2tp_psk || '';
      const wgPublic = status.wg_server_public_key || '';
      const ca = status.openvpn_ca || '';
      const upd = S.update || {};
      const currentVersion = upd.current_version || (S.status && S.status.version) || '';
      const latestVersion = upd.latest_version || '';
      const updateAvailable = !!upd.update_available;
      const updateBusy = !!upd.checking || !!upd.applying;
      const updateStatusText = upd.checking ? '正在检查…' : upd.applying ? '正在更新…'
        : updateAvailable ? `发现新版本 v${latestVersion}` : (latestVersion ? '已是最新版本' : '尚未检查');
      const updateNotes = upd.release_notes || '';
      return `<section class="section">
          <div class="section-head"><h2>服务器设置</h2><span class="subtle">修改后保存会重写配置</span></div>
          <form id="settings-form" class="panel settings-form">
            <div class="settings-grid">
              <div class="field">
                <label for="settings-host">公网访问地址</label>
                <input id="settings-host" type="text" value="${esc(host)}" placeholder="172.16.0.2" autocomplete="off" required>
                <span class="subtle">IP 或域名，不含端口；用于客户端配置和 L2TP 本地标识。</span>
              </div>
              <div class="field">
                <label for="settings-dns">DNS 服务器</label>
                <input id="settings-dns" type="text" value="${esc(dns)}" placeholder="223.5.5.5, 119.29.29.29" autocomplete="off" required>
                <span class="subtle">IPv4，逗号或空格分隔，最多 4 个。</span>
              </div>
              <div class="field">
                <label for="settings-panel-port">面板监听端口（1024-65535）</label>
                <div class="password-input-line"><input id="settings-panel-port" type="number" min="1024" max="65535" step="1" value="${panelPort}" inputmode="numeric"><button type="button" id="settings-panel-port-random" title="随机生成非常用端口">随机</button></div>
                <span class="subtle">保存后自动放行防火墙并重启面板；当前页面会跳转到新端口。请勿与 VPN 服务端口或 500/4500 冲突。</span>
              </div>
            </div>
            <p class="subtle">保存后，DNS 变化会重启运行中的 OpenVPN，公网地址变化会重启运行中的 L2TP/IPsec，面板端口变化会重启面板服务；现有客户端需要重连。公网地址变化不会自动重新签发 OpenVPN 服务端证书。各协议监听端口请在“服务”页面分别修改。</p>
            <p class="form-error" id="settings-error" role="alert"></p>
            <div class="settings-actions">
              <button class="primary" type="submit" id="settings-save">保存设置</button>
              <span class="subtle">当前管理地址：<code>${esc(host)}:${panelPort}</code></span>
            </div>
          </form>
        </section>
        <section class="section" id="update-section">
          <div class="section-head"><h2>版本更新</h2><span class="subtle">每天 00:00 自动检查 GitHub Releases</span></div>
          <div class="panel update-panel">
            <div class="info-list">
              <div class="info-row"><span class="info-label">当前版本</span><code>v${esc(currentVersion || '—')}</code><span class="subtle">${esc(updateStatusText)}</span></div>
              <div class="info-row"><span class="info-label">最新版本</span><code>${latestVersion ? 'v' + esc(latestVersion) : '—'}</code><span class="subtle">${upd.published_at ? '发布日期 ' + esc(String(upd.published_at).slice(0, 10)) : ''}</span></div>
              <div class="info-row"><span class="info-label">上次检查</span><span class="subtle">${upd.checked_at ? esc(fmtTime(upd.checked_at)) : '尚未检查'}</span><span class="subtle">下次自动检查：${upd.next_check_at ? esc(fmtTime(upd.next_check_at)) : '—'}</span></div>
              ${upd.error ? `<div class="info-row"><span class="info-label">检查结果</span><span class="form-error">${esc(upd.error)}</span></div>` : ''}
            </div>
            <div class="update-actions">
              <button type="button" id="update-check" ${updateBusy ? 'disabled' : ''}>${upd.checking ? '检查中…' : '立即检查'}</button>
              ${updateAvailable ? `<button type="button" class="primary" id="update-apply" ${updateBusy ? 'disabled' : ''}>${upd.applying ? '更新中…' : '立即更新到 v' + esc(latestVersion)}</button>` : ''}
            </div>
            ${latestVersion ? `<details class="update-notes" ${updateAvailable ? 'open' : ''}>
              <summary>版本说明 v${esc(latestVersion)}</summary>
              <div class="release-notes">${releaseNotesHTML(updateNotes)}</div>
              ${upd.release_url ? `<p class="subtle"><a href="${esc(upd.release_url)}" target="_blank" rel="noopener noreferrer">在 GitHub Releases 查看</a></p>` : ''}
            </details>` : ''}
            <p class="subtle update-hint">更新会从 GitHub 下载最新 Release 二进制并自动重启面板；VPN 服务与在线连接不会中断。</p>
            <p class="form-error" id="update-error" role="alert"></p>
          </div>
        </section>
        <section class="section">
          <div class="section-head"><h2>问题提示</h2><span class="subtle">页面顶部黄色提醒的显示设置</span></div>
          <div class="panel info-list">
            <div class="info-row"><span class="info-label">已忽略的问题提示</span><span class="subtle">点击“不再提示”后当前同类问题将不再显示</span><button type="button" id="reset-dismissed-problems">恢复显示</button></div>
          </div>
        </section>
        <section class="section">
          <div class="section-head"><h2>访问信息与凭据</h2><span class="subtle">凭据只显示在当前页面</span></div>
          <div class="panel info-list">
            <div class="info-row"><span class="info-label">旧账号兼容 PSK</span><span class="subtle">仅用于尚未设置个人 PSK 的旧账号；新用户请在用户详情复制个人 L2TP PSK</span><div class="password-line"><code id="settings-compat-psk" data-psk="${esc(psk)}">••••••••</code><button type="button" id="toggle-settings-psk">显示</button><button type="button" data-copy="${esc(psk)}">复制</button></div></div>
            <div class="info-row"><span class="info-label">WireGuard 服务端公钥</span><code>${esc(wgPublic || '—')}</code><button type="button" data-copy="${esc(wgPublic)}">复制</button></div>
            <div class="info-row"><span class="info-label">OpenVPN CA</span><span class="subtle">客户端配置内已包含；路由器手动配置时可直接粘贴</span><span class="actions-inline"><button type="button" data-copy="${esc(ca)}">一键复制 CA</button><a class="btn" href="/api/ca">下载 CA</a></span></div>
            <div class="info-row"><span class="info-label">管理员密码</span><span class="subtle">修改后其他已登录会话会失效</span><button type="button" id="settings-password-btn">修改密码</button></div>
          </div>
        </section>
        <section class="section">
          <div class="section-head"><h2>路由器接入指南</h2><span class="subtle">按客户端类型查看步骤</span></div>
          <div class="guide-list">
            <details class="guide-item">
              <summary>爱快 OpenVPN</summary>
              <div class="guide-body"><ol>
                <li>在用户详情下载该用户的 OpenVPN 配置；认证方式选账号认证，CA 已内嵌，不要填写 tls-crypt、tls-auth 或客户端证书。</li>
                <li>服务端使用 UDP ${ovpnPort}。爱快客户端必须在“线路”选择可用的 WAN，并在“添加路由”中至少加入 <code>10.8.0.0/24</code>，否则可能拨号成功但拿不到数据；如当前网络屏蔽了默认端口，可在“服务”页修改 OpenVPN 端口并重新保存客户端配置。</li>
                <li>把配置导入设备后测试访问 <code>10.8.0.1</code>；如需访问其他网段，再追加对应的目标路由。</li>
              </ol></div>
            </details>
            <details class="guide-item">
              <summary>爱快 L2TP/IPsec</summary>
              <div class="guide-body"><ol>
                <li>服务器填 <code>${esc(host)}</code>，端口 <code>${l2tpPort}</code>；预共享密钥使用用户详情里该用户的 L2TP PSK（每个用户独立），账号密码使用用户详情中的凭据。</li>
                <li>IKE 提议包含 MODP3072。服务端使用 IKEv1、PSK + CHAP/MSCHAPv2。</li>
                <li>当前爱快客户端可能因 keepalive 周期性重拨；这是已知兼容性问题，服务端已提高 xl2tpd 重试上限。</li>
              </ol></div>
            </details>
            <details class="guide-item">
              <summary>RouterOS</summary>
              <div class="guide-body"><ol>
                <li>OpenVPN：使用账号认证并导入 CA，不要配置 tls-crypt；按需添加路由 <code>10.8.0.0/24</code>。</li>
                <li>L2TP/IPsec：服务器填 <code>${esc(host)}</code>，端口 <code>${l2tpPort}</code>，在用户详情复制该用户的 L2TP PSK 和账号密码；IPsec IKE 仍使用 UDP 500/4500。</li>
                <li>WireGuard：导入用户详情下载的配置，确认 Endpoint 端口为 <code>${wgPort}</code>、AllowedIPs 符合你的分流策略。</li>
              </ol></div>
            </details>
            <details class="guide-item">
              <summary>WireGuard 客户端与通用说明</summary>
              <div class="guide-body"><ol>
                <li>在用户详情下载 WireGuard 配置并导入客户端；如果只访问特定网段，请调整 AllowedIPs。</li>
                <li>爱快免费版不提供 WireGuard 客户端；请使用支持 WireGuard 的 OpenWrt、RouterOS、电脑或手机客户端。</li>
                <li>对外使用前，请在防火墙放行 UDP ${ovpnPort}、${l2tpPort}、500、4500、${wgPort}，并为面板启用 HTTPS。</li>
              </ol></div>
            </details>
          </div>
        </section>`;
    }

    async function waitForPanelPort(port) {
      const url = `${location.protocol}//${location.hostname}:${port}/`;
      for (let i = 0; i < 30; i++) {
        await new Promise((resolve) => setTimeout(resolve, 700));
        try {
          await fetch(url, { mode: 'no-cors', cache: 'no-store' });
          location.href = url;
          return;
        } catch (_) {}
      }
      location.href = url;
    }

    async function saveSettings(ev) {
      ev.preventDefault();
      const err = $('#settings-error');
      const host = $('#settings-host').value.trim();
      const dns = $('#settings-dns').value.split(/[,\s]+/).map((s) => s.trim()).filter(Boolean);
      const panelPortInput = $('#settings-panel-port');
      const panelPort = Number(panelPortInput ? panelPortInput.value.trim() : ((S.status && S.status.panel_port) || 8080));
      err.textContent = '';
      if (!Number.isInteger(panelPort) || panelPort < 1024 || panelPort > 65535) {
        err.textContent = '面板端口需为 1024-65535 之间的整数';
        return;
      }
      const panelChanged = panelPort !== Number((S.status && S.status.panel_port) || 8080);
      const changed = host !== (S.status.public_host || '') || dns.join(',') !== ((S.status.dns || []).join(','));
      if (panelChanged) {
        const ok = await confirmDialog('修改面板监听端口？', `保存后面板将在新端口 ${panelPort} 上重启，当前页面会自动跳转；请确保该端口未被防火墙或其它服务占用。`, '保存并重启面板');
        if (!ok) return;
      } else if (changed && Object.values(S.status.services || {}).some((s) => s.active)) {
        const ok = await confirmDialog('保存全局设置？', '保存后运行中的 OpenVPN 或 L2TP/IPsec 服务可能重启，现有客户端需要重新连接。', '保存设置');
        if (!ok) return;
      }
      const button = $('#settings-save');
      button.disabled = true;
      try {
        await api('/api/settings', { method: 'PUT', body: JSON.stringify({ public_host: host, dns, panel_port: panelPort }) });
        if (panelChanged) {
          showToast(`面板端口已改为 ${panelPort}，正在重启并跳转…`, 'success');
          waitForPanelPort(panelPort);
          return;
        }
        showToast('设置已保存', 'success');
        await loadData();
      } catch (e) {
        err.textContent = e.message;
      } finally {
        const current = $('#settings-save');
        if (current) current.disabled = false;
      }
    }

    async function checkForUpdate() {
      const err = $('#update-error');
      const btn = $('#update-check');
      if (err) err.textContent = '';
      if (btn) { btn.disabled = true; btn.textContent = '检查中…'; }
      try {
        const res = await api('/api/update/check', { method: 'POST' });
        S.update = res;
        render();
        showToast(res && res.update_available ? `发现新版本 v${res.latest_version}` : '已检查更新', 'success');
      } catch (e) {
        if (err) err.textContent = e.message;
        showToast(e.message, 'error');
        const b = $('#update-check'); if (b) b.disabled = false;
      }
    }

    async function applyUpdate() {
      const err = $('#update-error');
      const upd = S.update || {};
      const target = upd.latest_version || '';
      if (!target) return;
      const ok = await confirmDialog(`更新到 v${target}？`, '将从 GitHub Releases 下载最新二进制并替换面板程序，随后自动重启面板；已运行的 VPN 服务不会中断。', '立即更新');
      if (!ok) return;
      if (err) err.textContent = '';
      const btn = $('#update-apply');
      if (btn) { btn.disabled = true; btn.textContent = '更新中…'; }
      let res;
      try {
        res = await api('/api/update/apply', { method: 'POST' });
      } catch (e) {
        if (err) err.textContent = e.message;
        showToast(e.message, 'error');
        const b = $('#update-apply'); if (b) b.disabled = false;
        return;
      }
      if (res && res.restarting === false) {
        showToast(res.message || '当前已是最新版本', 'success');
        await loadData();
        return;
      }
      showToast(`正在更新到 v${target}，面板重启后自动刷新…`, 'success');
      await new Promise((resolve) => setTimeout(resolve, 1500));
      for (let i = 0; i < 80; i++) {
        try {
          const r = await fetch('/api/version?_=' + Date.now(), { cache: 'no-store' });
          if (r.ok) {
            const data = await r.json();
            if (String(data.version || '').replace(/^v/i, '') === String(target).replace(/^v/i, '')) {
              location.reload();
              return;
            }
          }
        } catch (_) {}
        await new Promise((resolve) => setTimeout(resolve, 1000));
      }
      if (err) err.textContent = '面板重启超时，请刷新页面确认版本。';
      showToast('面板重启超时，请刷新页面确认版本', 'error');
    }

    function bindSettingsPage() {
      const form = $('#settings-form');
      if (form) form.addEventListener('submit', saveSettings);
      const updateCheckBtn = $('#update-check');
      if (updateCheckBtn) updateCheckBtn.addEventListener('click', checkForUpdate);
      const updateApplyBtn = $('#update-apply');
      if (updateApplyBtn) updateApplyBtn.addEventListener('click', applyUpdate);
      const portRandom = $('#settings-panel-port-random');
      if (portRandom) portRandom.addEventListener('click', () => {
        const input = $('#settings-panel-port');
        if (input) input.value = generateRandomPort('panel', input.value);
      });
      const compatPSK = $('#settings-compat-psk');
      const togglePSKBtn = $('#toggle-settings-psk');
      if (compatPSK && togglePSKBtn) togglePSKBtn.addEventListener('click', () => {
        const hidden = compatPSK.textContent === '••••••••';
        compatPSK.textContent = hidden ? (compatPSK.dataset.psk || '—') : '••••••••';
        togglePSKBtn.textContent = hidden ? '隐藏' : '显示';
      });
      const passwordBtn = $('#settings-password-btn');
      if (passwordBtn) passwordBtn.addEventListener('click', openPasswordDialog);
      const resetProblemsBtn = $('#reset-dismissed-problems');
      if (resetProblemsBtn) resetProblemsBtn.addEventListener('click', () => {
        resetDismissedProblems();
        showToast('已恢复显示问题提示', 'success');
      });
    }

