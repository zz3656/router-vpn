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

    function handleServiceAction(button) {
      const name = button.dataset.serviceName;
      const action = button.dataset.serviceAction;
      if (!name || !action) return;
      const label = (serviceDefs[name] && serviceDefs[name].name) || name;
      button.disabled = true;
      api('/api/services/' + encodeURIComponent(name), { method: 'POST', body: JSON.stringify({ action }) })
        .then(() => {
          showToast(label + ' 已' + ({ start: '启动', stop: '停止', restart: '重启' }[action] || '操作'), 'success');
          return loadData();
        })
        .catch((err) => showToast(err.message, 'error'))
        .finally(() => { button.disabled = false; });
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

    document.addEventListener('DOMContentLoaded', () => {
      S.theme = readTheme();
      applyTheme(S.theme);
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
      document.addEventListener('keydown', (ev) => {
        if (ev.key === 'Escape' && S.drawer) closeDrawer();
      });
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
      setInterval(refreshSystem, 2000);
      setInterval(refreshSessions, 2000);
      setInterval(refreshOverviewData, 10000);
      boot();
    });
