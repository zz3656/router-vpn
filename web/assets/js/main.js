import { esc } from './pure.js';
import { S, pageMeta, serviceDefs, $, showToast, copyText, api, authRequest, showLogin, showApp, loadVersion, boot, loadData, refreshOverviewData, initRefreshControls, goPage, render, dismissProblems, toggleProblems } from './core.js';
import { renderHistoryGrid, drawHistoryCharts, loadHistoryRange, openHistoryDialog, readTheme, applyTheme, cycleTheme, refreshSystem, drawDashboardCharts, hideChartTips, updateChartTip, syncDashboardUI } from './dashboard.js';
import { syncUserRows, syncUserSelectionUI, syncEventRows, generateRandomPort } from './views.js';
import { openRuleDrawer, deleteBillingRule } from './views-billing.js';
import { openServiceAdvanced } from './views-services.js';
import { openDrawer, requestCloseDrawer } from './drawer.js';
import { showSetup } from './setup.js';

    async function closeSession(btn) {
      const protocol = btn.dataset.closeProtocol || 'l2tp';
      const iface = btn.dataset.closeSession || '';
      const clientId = btn.dataset.closeClientId || '';
      const username = btn.dataset.closeUser || '';
      const isOpenVPN = protocol === 'openvpn';
      const isWireGuard = protocol === 'wireguard';
      const wgKey = btn.dataset.closeWgKey || '';
      const ok = await confirmDialog(
        isOpenVPN ? '断开 OpenVPN 会话？' : isWireGuard ? '断开 WireGuard 会话？' : `断开 L2TP 会话 ${iface}？`,
        username
          ? (isOpenVPN ? `用户 ${username} 的该 OpenVPN 会话会被立即终止，客户端需要重新连接。` : isWireGuard ? `用户 ${username} 的 WireGuard 对端会立即被移除（断开），15 秒后自动恢复，客户端会自动重连。` : `用户 ${username} 的该会话会被立即终止，路由器需要重新拨号。`)
          : '该会话会被立即终止。',
        '断开会话'
      );
      if (!ok) return;
      btn.disabled = true;
      try {
        const body = isOpenVPN
          ? { protocol: 'openvpn', client_id: clientId, username }
          : isWireGuard
            ? { protocol: 'wireguard', wg_public_key: wgKey, username }
            : { protocol: 'l2tp', interface: iface };
        await api('/api/sessions/close', { method: 'POST', body: JSON.stringify(body) });
        showToast(isOpenVPN ? 'OpenVPN 会话已断开' : isWireGuard ? 'WireGuard 会话已断开' : 'L2TP 会话已断开', 'success');
        await loadData();
        setTimeout(() => { if (S.user) loadData(); }, 6000);
      } catch (err) {
        showToast(err.message, 'error');
      } finally {
        btn.disabled = false;
      }
    }

    // Multi-choice dialog: resolves to the picked option's value, or null when
    // cancelled (Esc included). Each button closes the dialog itself — <dialog>
    // stays modal until close() is called.
    function chooseDialog(title, options) {
      return new Promise((resolve) => {
        const dialog = document.createElement('dialog');
        dialog.className = 'dialog';
        const form = document.createElement('form');
        form.method = 'dialog';
        const h2 = document.createElement('h2');
        h2.textContent = title;
        form.appendChild(h2);
        const actions = document.createElement('div');
        actions.className = 'dialog-actions choose-actions';
        options.forEach((opt) => {
          const btn = document.createElement('button');
          btn.type = 'button';
          btn.textContent = opt.label;
          btn.addEventListener('click', () => { dialog.close(); resolve(opt.value); });
          actions.appendChild(btn);
        });
        const cancel = document.createElement('button');
        cancel.type = 'button';
        cancel.className = 'choose-cancel';
        cancel.textContent = '取消';
        cancel.addEventListener('click', () => { dialog.close(); resolve(null); });
        actions.appendChild(cancel);
        form.appendChild(actions);
        dialog.appendChild(form);
        dialog.addEventListener('close', () => { dialog.remove(); resolve(null); });
        document.body.appendChild(dialog);
        dialog.showModal();
      });
    }

    // Fallback when the clipboard is unavailable (non-secure http origin or
    // blocked): show the text in a pre-selected textarea for manual copy.
    function showTextDialog(title, text) {
      const dialog = document.createElement('dialog');
      dialog.className = 'dialog';
      dialog.style.width = 'min(720px, calc(100vw - 32px))';
      const form = document.createElement('form');
      form.method = 'dialog';
      const h2 = document.createElement('h2');
      h2.textContent = title;
      form.appendChild(h2);
      const area = document.createElement('textarea');
      area.value = text;
      area.readOnly = true;
      area.rows = 14;
      area.style.width = '100%';
      area.style.fontFamily = 'var(--font-mono, monospace)';
      area.style.fontSize = '12px';
      form.appendChild(area);
      const actions = document.createElement('div');
      actions.className = 'dialog-actions';
      const close = document.createElement('button');
      close.type = 'button';
      close.textContent = '关闭';
      close.addEventListener('click', () => dialog.close());
      actions.appendChild(close);
      form.appendChild(actions);
      dialog.appendChild(form);
      dialog.addEventListener('close', () => dialog.remove());
      document.body.appendChild(dialog);
      dialog.showModal();
      area.focus();
      area.select();
    }

    // 用户页「复制」弹窗：爱快填写项（整段）为主按钮，另起一行放逐项单值复制按钮
    // （静态密钥 / CA 证书 / 客户端证书 / 客户端私钥，点一下直接复制）。其它协议的
    // 复制项（L2TP 连接信息 / WireGuard 配置）如有也列在下面。
    // 点任意按钮只复制、不关弹窗（要连抄几个字段不用反复打开）；弹窗由「关闭」/Esc/点遮罩关闭，
    // 关闭时 Promise resolve。onPick(pick) 返回 Promise<boolean>（是否复制成功），成功时按钮短暂显示「已复制」。
    function authCopyDialog(items, onPick) {
      return new Promise((resolve) => {
        const dialog = document.createElement('dialog');
        dialog.className = 'dialog auth-copy-dialog';
        const form = document.createElement('form');
        form.method = 'dialog';
        const h2 = document.createElement('h2');
        h2.textContent = '复制哪种接入信息？';
        form.appendChild(h2);
        const list = document.createElement('div');
        list.className = 'auth-copy-list';
        const wireCopy = (btn, originalLabel, pick) => {
          let timer = null;
          btn.addEventListener('click', async () => {
            const ok = await onPick(pick);
            if (!ok) return;
            btn.classList.add('is-copied');
            btn.textContent = originalLabel + ' ✓';
            if (timer) clearTimeout(timer);
            timer = setTimeout(() => { btn.classList.remove('is-copied'); btn.textContent = originalLabel; }, 1200);
          });
        };
        const addButton = (label, cls, pick) => {
          const btn = document.createElement('button');
          btn.type = 'button';
          btn.className = cls || '';
          btn.textContent = label;
          wireCopy(btn, label, pick);
          list.appendChild(btn);
          return btn;
        };
        const openvpn = items.find((i) => i.protocol === 'openvpn') || null;
        if (openvpn) {
          addButton(openvpn.label, 'auth-copy-item', { label: openvpn.label, text: openvpn.text, hint: openvpn.hint });
          const fields = openvpn.fields || [];
          if (fields.length) {
            const caption = document.createElement('div');
            caption.className = 'subtle auth-copy-caption';
            caption.textContent = '也可以只复制单项（点一下直接复制，可连续复制）：';
            list.appendChild(caption);
            const row = document.createElement('div');
            row.className = 'auth-copy-fields';
            fields.forEach((f) => {
              const btn = document.createElement('button');
              btn.type = 'button';
              btn.textContent = f.label;
              btn.title = '复制' + f.label;
              wireCopy(btn, f.label, { label: f.label, text: f.value });
              row.appendChild(btn);
            });
            list.appendChild(row);
          }
        }
        items.filter((i) => i !== openvpn).forEach((it) => {
          addButton(it.label, 'auth-copy-item', { label: it.label, text: it.text, hint: it.hint });
        });
        form.appendChild(list);
        const actions = document.createElement('div');
        actions.className = 'dialog-actions';
        const cancel = document.createElement('button');
        cancel.type = 'button';
        cancel.className = 'choose-cancel';
        cancel.textContent = '关闭';
        cancel.addEventListener('click', () => dialog.close());
        actions.appendChild(cancel);
        form.appendChild(actions);
        dialog.appendChild(form);
        dialog.addEventListener('click', (ev) => { if (ev.target === dialog) dialog.close(); });
        dialog.addEventListener('close', () => { dialog.remove(); resolve(); });
        document.body.appendChild(dialog);
        dialog.showModal();
      });
    }

    async function copyUserAuthInfo(username) {
      if (!username) return;
      try {
        const data = await api('/api/users/' + encodeURIComponent(username) + '/authinfo');
        const items = (data && data.items) || [];
        if (!items.length) { showToast('该用户没有开通可复制的协议', 'error'); return; }
        const copyOne = async (pick) => {
          const ok = await copyText(pick.text);
          if (ok) {
            showToast(pick.label + ' 已复制' + (pick.hint ? ' · ' + pick.hint : ''), 'success');
          } else {
            showToast('自动复制失败，已弹出手动复制窗口', 'error');
            showTextDialog(pick.label + ' 认证信息（全选后 Ctrl+C / ⌘C 复制）', pick.text);
          }
          return ok;
        };
        if (items.length > 1 || (items[0].fields || []).length) {
          await authCopyDialog(items, copyOne);
        } else {
          await copyOne({ label: items[0].label, text: items[0].text, hint: items[0].hint });
        }
      } catch (err) {
        showToast(err.message, 'error');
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
      const form = $('#password-form');
      form.reset();
      delete form.dataset.dirty;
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
        delete $('#password-form').dataset.dirty;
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
          if (data.setup_completed === false) { showSetup(); return; }
          showApp();
          await loadData();
        } catch (e) {
          err.textContent = e.message;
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
      $('#password-dialog').addEventListener('close', () => {
        $('#password-error').textContent = '';
        const pf = $('#password-form');
        if (pf) delete pf.dataset.dirty;
      });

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

      document.addEventListener('click', (ev) => {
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
        S.page = page;
        render();
        // 切到概览页：自动刷新开着就立刻拉一次实时数据（含主机采样），否则只刷新
        // 主机采样。其它页面不做后台轮询，切到用户/计费/日志页时补一次全量刷新。
        if (page === 'overview') { if (S.autoRefresh) refreshOverviewData(); else refreshSystem(); }
        if (page === 'users' || page === 'billing' || page === 'logs') loadData(true);
      };
      window.addEventListener('hashchange', onRouteChange);
      window.addEventListener('popstate', onRouteChange);
      window.addEventListener('resize', () => {
        if (S.user && S.page === 'overview') drawDashboardCharts();
        const historyDialog = $('#history-dialog');
        if (historyDialog && historyDialog.open) drawHistoryCharts();
      });
      boot();
    });


export {
  closeSession,
  chooseDialog,
  showTextDialog,
  authCopyDialog,
  copyUserAuthInfo,
  confirmDialog,
  handleServiceAction,
  restartAllVPN,
  handleLogout,
  openPasswordDialog,
  submitPassword,
  renderCommandResults,
  openCommand,
  runCommandIndex,
  bulkUserAction,
};
