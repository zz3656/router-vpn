    async function closeSession(btn) {
      const protocol = btn.dataset.closeProtocol || 'l2tp';
      const iface = btn.dataset.closeSession || '';
      const clientId = btn.dataset.closeClientId || '';
      const username = btn.dataset.closeUser || '';
      const isOpenVPN = protocol === 'openvpn';
      const ok = await confirmDialog(
        isOpenVPN ? '断开 OpenVPN 会话？' : `断开 L2TP 会话 ${iface}？`,
        username
          ? (isOpenVPN ? `用户 ${username} 的该 OpenVPN 会话会被立即终止，客户端需要重新连接。` : `用户 ${username} 的该会话会被立即终止，路由器需要重新拨号。`)
          : '该会话会被立即终止。',
        '断开会话'
      );
      if (!ok) return;
      btn.disabled = true;
      try {
        const body = isOpenVPN
          ? { protocol: 'openvpn', client_id: clientId, username }
          : { protocol: 'l2tp', interface: iface };
        await api('/api/sessions/close', { method: 'POST', body: JSON.stringify(body) });
        showToast(isOpenVPN ? 'OpenVPN 会话已断开' : 'L2TP 会话已断开', 'success');
        await loadData();
        setTimeout(() => { if (S.user) loadData(); }, 6000);
      } catch (err) {
        showToast(err.message, 'error');
      } finally {
        btn.disabled = false;
      }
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

    async function handleServiceAction(button) {
      const name = button.dataset.serviceName;
      const action = button.dataset.serviceAction;
      if (!name || !action) return;
      const label = (serviceDefs[name] && serviceDefs[name].name) || name;
      if (action === 'stop' || action === 'restart') {
        const ok = await confirmDialog(
          `${action === 'stop' ? '停止' : '重启'} ${label} 服务？`,
          action === 'stop'
            ? '停止后该协议上的在线客户端会被断开，直到重新启动服务。'
            : '重启会短暂中断该协议上的在线客户端，客户端需要重连。',
          action === 'stop' ? '停止服务' : '重启服务'
        );
        if (!ok) return;
      }
      button.disabled = true;
      try {
        await api('/api/services/' + encodeURIComponent(name), { method: 'POST', body: JSON.stringify({ action }) });
        showToast(label + ' 已' + ({ start: '启动', stop: '停止', restart: '重启' }[action] || '操作'), 'success');
        await loadData();
      } catch (err) {
        showToast(err.message, 'error');
      } finally {
        button.disabled = false;
      }
    }

    async function restartAllVPN(button) {
      const ok = await confirmDialog('重启全部 VPN 服务？', 'OpenVPN、L2TP/IPsec 和 WireGuard 将依次重启，现有客户端会断开并需要重连。', '重启全部');
      if (!ok) return;
      button.disabled = true;
      button.textContent = '重启中…';
      try {
        for (const name of ['openvpn', 'l2tp', 'wireguard']) {
          await api('/api/services/' + name, { method: 'POST', body: JSON.stringify({ action: 'restart' }) });
        }
        showToast('全部 VPN 服务已重启', 'success');
      } catch (err) {
        showToast('重启失败：' + err.message, 'error');
      } finally {
        await loadData(true);
        const current = $('#restart-all-vpn');
        if (current) {
          current.disabled = false;
          current.textContent = '重启全部 VPN';
        }
      }
    }

    async function handleLogout() {
      $('#account-menu').hidden = true;
      try {
        await api('/api/auth/logout', { method: 'POST' });
      } catch (_) {}
      S.user = ''; S.csrf = ''; S.status = null; S.users = []; S.sessions = []; S.events = [];
      S.system = null; S.trafficIface = '__all__'; S.autoBusy = false;
      location.hash = '';
      showLogin();
    }

    function openPasswordDialog() {
      $('#account-menu').hidden = true;
      $('#password-form').reset();
      $('#password-error').textContent = '';
      $('#password-dialog').showModal();
      setTimeout(() => $('#old-password').focus(), 20);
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
        $('#password-dialog').close();
        showToast('管理员密码已更新', 'success');
      } catch (e) {
        err.textContent = e.message;
      }
    }

    function renderCommandResults() {
      const q = ($('#command-input') && $('#command-input').value.trim().toLowerCase()) || '';
      const items = [];
      Object.entries(pageMeta).forEach(([key, meta]) => {
        if (!q || meta.title.toLowerCase().includes(q) || meta.sub.toLowerCase().includes(q) || key.includes(q)) {
          items.push({ type: 'page', key, label: meta.title, sub: meta.sub });
        }
      });
      if (q) {
        (S.users || []).filter((u) => u.username.toLowerCase().includes(q) || (u.note || '').toLowerCase().includes(q)).slice(0, 8)
          .forEach((u) => items.push({ type: 'user', key: u.username, label: u.username, sub: '用户' + (u.note ? ' · ' + u.note : '') }));
      }
      const actions = [
        { label: '新建用户', sub: '打开添加用户弹窗', run: () => openDrawer('add') },
        { label: '服务配置', sub: '打开服务页：端口、开机自启、LZO', run: () => goPage('services') },
        { label: '系统监控与接口状态', sub: '概览页定位到主机与面板', run: () => { goPage('overview'); setTimeout(() => { const d = document.querySelector('.host-sections'); if (d) d.scrollIntoView({ block: 'start' }); }, 50); } }
      ].filter((a) => !q || a.label.toLowerCase().includes(q) || a.sub.toLowerCase().includes(q));
      actions.forEach((a) => items.push({ type: 'action', ...a }));
      S.commandItems = items;
      const box = $('#command-results');
      if (!box) return;
      box.innerHTML = items.length ? items.map((it, i) => `<button type="button" class="command-item" role="option" data-command-index="${i}"><span><strong>${esc(it.label)}</strong><small>${esc(it.sub)}</small></span><span class="muted">${it.type === 'page' ? '页面' : it.type === 'user' ? '用户' : '操作'}</span></button>`).join('') : '<div class="empty">没有匹配的页面、用户或操作</div>';
    }

    function openCommand() {
      const dialog = $('#command-dialog');
      if (!dialog) return;
      $('#command-input').value = '';
      renderCommandResults();
      dialog.showModal();
      setTimeout(() => $('#command-input').focus(), 20);
    }

    function runCommandIndex(index) {
      const item = (S.commandItems || [])[index];
      if (!item) return;
      const dialog = $('#command-dialog');
      if (dialog && dialog.open) dialog.close();
      if (item.type === 'page') goPage(item.key);
      else if (item.type === 'user') { if (S.page !== 'users') goPage('users'); openDrawer('edit', item.key); }
      else if (typeof item.run === 'function') item.run();
    }

    async function bulkUserAction(action) {
      const names = Array.from(S.selectedUsers || []);
      if (!names.length) return;
      const labels = { enable: '启用', disable: '停用', delete: '删除' };
      const label = labels[action] || action;
      const ok = await confirmDialog(`${label}选中的 ${names.length} 个用户？`, action === 'delete' ? '批量删除会移除这些用户的全部凭据、配置和在线会话，无法恢复。' : `将${label}选中的 ${names.length} 个用户，状态变更立即生效。`, `批量${label}`);
      if (!ok) return;
      let failed = 0;
      for (const name of names) {
        try {
          if (action === 'delete') await api('/api/users/' + encodeURIComponent(name), { method: 'DELETE' });
          else await api('/api/users/' + encodeURIComponent(name), { method: 'PATCH', body: JSON.stringify({ enabled: action === 'enable' }) });
        } catch (_) { failed++; }
      }
      S.selectedUsers.clear();
      showToast(failed ? `批量${label}完成，${failed} 个失败` : `已${label} ${names.length} 个用户`, failed ? 'error' : 'success');
      await loadData();
    }

    document.addEventListener('DOMContentLoaded', () => {
      S.theme = readTheme();
      applyTheme(S.theme);
      initRefreshControls();
      loadVersion();
      const themeButton = $('#theme-btn');
      if (themeButton) themeButton.addEventListener('click', cycleTheme);
      const form = $('#login-form');
      form.addEventListener('submit', async (ev) => {
        ev.preventDefault();
        const err = $('#login-error');
        err.textContent = '';
        try {
          const data = await authRequest('/api/auth/login', { username: $('#login-username').value.trim(), password: $('#login-password').value });
          S.user = data.user; S.csrf = data.csrf;
          form.reset();
          showApp();
          await loadData();
        } catch (e) {
          err.textContent = e.message;
        }
      });

      $('#refresh-btn').addEventListener('click', () => loadData());
      $('#account-btn').addEventListener('click', (ev) => {
        ev.stopPropagation();
        const menu = $('#account-menu');
        menu.hidden = !menu.hidden;
        $('#account-btn').setAttribute('aria-expanded', String(!menu.hidden));
      });
      document.addEventListener('keydown', (ev) => {
        const drawer = $('#drawer');
        const drawerOpen = drawer && drawer.classList.contains('open');
        if (ev.key === 'Escape' && drawerOpen && !document.querySelector('dialog[open]')) {
          ev.preventDefault();
          requestCloseDrawer();
          return;
        }
        if (ev.key !== 'Tab') return;
        const container = document.querySelector('dialog[open]') || (drawerOpen ? drawer : null);
        if (!container) return;
        const focusables = Array.from(container.querySelectorAll('a[href], button:not([disabled]), input:not([disabled]):not([type="hidden"]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])')).filter((el) => el.getClientRects().length && getComputedStyle(el).visibility !== 'hidden');
        if (!focusables.length) return;
        const first = focusables[0], last = focusables[focusables.length - 1];
        if (ev.shiftKey && (document.activeElement === first || !container.contains(document.activeElement))) { ev.preventDefault(); last.focus(); }
        else if (!ev.shiftKey && (document.activeElement === last || !container.contains(document.activeElement))) { ev.preventDefault(); first.focus(); }
      });
      document.addEventListener('input', (ev) => {
        const form = ev.target && ev.target.closest ? ev.target.closest('form') : null;
        if (form && form.id !== 'login-form') form.dataset.dirty = '1';
        const svc = ev.target && ev.target.closest ? ev.target.closest('[data-service-settings]') : null;
        if (svc) {
          svc.dataset.dirty = '1';
          const bar = $('#service-dirty-hint'); const discard = $('#discard-service-settings'); const save = $('#save-service-settings');
          if (bar) bar.hidden = false; if (discard) discard.hidden = false; if (save) save.disabled = false;
        }
      });
      document.addEventListener('toggle', (ev) => {
        const details = ev.target;
        if (!details || !details.classList || !details.classList.contains('service-config-details')) return;
        const name = details.dataset.serviceConfig;
        if (!name) return;
        if (details.open) S.serviceConfigOpen.add(name); else S.serviceConfigOpen.delete(name);
      }, true);
      document.addEventListener('change', (ev) => {
        const form = ev.target && ev.target.closest ? ev.target.closest('form') : null;
        if (form && form.id !== 'login-form') form.dataset.dirty = '1';
        const svc = ev.target && ev.target.closest ? ev.target.closest('[data-service-settings]') : null;
        if (svc) {
          svc.dataset.dirty = '1';
          const bar = $('#service-dirty-hint'); const discard = $('#discard-service-settings'); const save = $('#save-service-settings');
          if (bar) bar.hidden = false; if (discard) discard.hidden = false; if (save) save.disabled = false;
        }
      });
      document.addEventListener('click', (ev) => {
        if (ev.target.closest('#command-btn')) { openCommand(); return; }
        if (ev.target.closest('#command-close')) { const d = $('#command-dialog'); if (d) d.close(); return; }
        const cmdItem = ev.target.closest('[data-command-index]');
        if (cmdItem) { runCommandIndex(Number(cmdItem.dataset.commandIndex)); return; }
        if (ev.target.closest('#bulk-action')) return;
        if (ev.target.closest('#discard-service-settings')) {
          S.status = S.status; render(); showToast('已放弃未保存的服务设置', 'success'); return;
        }
        if (!ev.target.closest('.account')) {
          $('#account-menu').hidden = true;
          $('#account-btn').setAttribute('aria-expanded', 'false');
        }
      });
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
      $('#password-dialog').addEventListener('cancel', () => { $('#password-error').textContent = ''; });

      $('#drawer-close').addEventListener('click', requestCloseDrawer);
      $('#drawer-backdrop').addEventListener('click', requestCloseDrawer);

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

      document.addEventListener('click', (ev) => {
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
        if (ev.target.closest('#save-service-settings')) { saveAllServiceSettings(ev.target.closest('#save-service-settings')); return; }
        const closeSessionBtn = ev.target.closest('[data-close-protocol]');
        if (closeSessionBtn) { closeSession(closeSessionBtn); return; }
        const copyBtn = ev.target.closest('[data-copy]');
        if (copyBtn) {
          copyText(copyBtn.dataset.copy || '').then((ok) => showToast(ok ? '已复制' : '复制失败，请手动选择文本', ok ? 'success' : 'error'));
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
      window.addEventListener('hashchange', () => {
        if (!S.user) return;
        const page = location.hash.replace(/^#\/?/, '') || 'overview';
        if (pageMeta[page]) { S.page = page; render(); if (page === 'overview') refreshSystem(); }
      });
      window.addEventListener('popstate', () => {
        if (!S.user) return;
        const page = location.hash.replace(/^#\/?/, '') || 'overview';
        if (pageMeta[page]) { S.page = page; render(); if (page === 'overview') refreshSystem(); }
      });
      window.addEventListener('resize', () => {
        if (S.user && S.page === 'overview') drawDashboardCharts();
        const historyDialog = $('#history-dialog');
        if (historyDialog && historyDialog.open) drawHistoryCharts();
      });
      boot();
    });
