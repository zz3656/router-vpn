import { S, serviceDefs, $, showToast, copyText, api, loadData, showLogin } from './core.js';
import { authCopyDialog, confirmDialog, showTextDialog, openWireGuardConfigDialog } from './dialogs.js';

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
    } else if (items[0].protocol === 'wireguard') {
      // 单服务 WireGuard 用户：弹出统一配置弹窗，可复制文本或按需显示二维码。
      openWireGuardConfigDialog(username);
    } else {
      await copyOne({ label: items[0].label, text: items[0].text, hint: items[0].hint });
    }
  } catch (err) {
    showToast(err.message, 'error');
  }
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

export {
  closeSession,
  copyUserAuthInfo,
  handleServiceAction,
  restartAllVPN,
  handleLogout,
  bulkUserAction,
};
