import { servicePort, esc, fmtTime, validEntryPathInput, planSummary, releaseNotesHTML } from './pure.js';
import { S, $, showToast, copyWithFeedback, unwrapData, responseError, showLogin, api, loadData, render } from './core.js';
import { setupRandomEntry } from './setup.js';
import { confirmDialog, openUsernameDialog, openPasswordDialog, openTOTPDialog, openLoginTokenDialog, openBackupImportDialog } from './dialogs.js';
import { generateRandomPort } from './random.js';

function renderSettings() {
  const status = S.status || {};
  const host = status.public_host || '';
  const ovpnPort = servicePort('openvpn', status);
  const l2tpPort = servicePort('l2tp', status);
  const wgPort = servicePort('wireguard', status);
  const panelPort = Number(status.panel_port || 8080);
  const dns = (status.dns || []).join(', ');
  const wgPublic = status.wg_server_public_key || '';
  const ca = status.openvpn_ca || '';
  const upd = S.update || {};
  const entryEnabled = !!status.entry_enabled;
  const totpEnabled = !!status.totp_enabled;
  const entryPath = status.entry_path || '';
  const entryUrl = entryEnabled && entryPath ? `http://${host}:${panelPort}/${entryPath}` : '';
  const currentVersion = upd.current_version || (S.status && S.status.version) || '';
  const latestVersion = upd.latest_version || '';
  const updateAvailable = !!upd.update_available;
  const updateIgnored = updateAvailable && !!upd.update_ignored;
  const updateBusy = !!upd.checking || !!upd.applying;
  const updateStatusText = upd.checking ? '正在检查…' : upd.applying ? '正在更新…'
    : updateAvailable ? (updateIgnored ? `发现新版本 v${latestVersion}（已忽略本次提示）` : `发现新版本 v${latestVersion}`)
      : (latestVersion ? '已是最新版本' : '尚未检查');
  const updateNotes = upd.release_notes || '';
  return `<div class="settings-layout">
    <nav class="settings-nav" aria-label="设置分区" id="settings-nav">
      <a href="#/settings" data-target="server-section">服务器</a>
      <a href="#/settings" data-target="entry-section">安全入口</a>
      <a href="#/settings" data-target="update-section">版本更新</a>
      <a href="#/settings" data-target="credentials-section">访问与凭据</a>
      <a href="#/settings" data-target="guide-section">接入指南</a>
    </nav>
    <div class="settings-body">
    <section class="section" id="server-section">
      <div class="section-head"><h2>服务器设置</h2><span class="subtle">修改后保存会重写配置</span></div>
      <form id="settings-form" class="panel settings-form">
        <div class="settings-grid">
          <div class="field field-md">
            <label for="settings-host">公网访问地址</label>
            <input id="settings-host" type="text" value="${esc(host)}" placeholder="172.16.0.2" autocomplete="off" required>
            <span class="field-hint">IP 或域名，不含端口；用于客户端配置和 L2TP 本地标识。</span>
          </div>
          <div class="field field-md">
            <label for="settings-dns">DNS 服务器</label>
            <input id="settings-dns" type="text" value="${esc(dns)}" placeholder="223.5.5.5, 119.29.29.29" autocomplete="off" required>
            <span class="field-hint">IPv4，逗号或空格分隔，最多 4 个。</span>
          </div>
          <div class="field field-sm">
            <label for="settings-panel-port">面板监听端口</label>
            <div class="password-input-line"><input id="settings-panel-port" type="number" min="1024" max="65535" step="1" value="${panelPort}" inputmode="numeric"><button type="button" id="settings-panel-port-random" title="随机生成非常用端口">随机</button></div>
            <span class="field-hint">范围 1024–65535。保存后自动放行防火墙并重启面板；当前页面会跳转到新端口。请勿与 VPN 服务端口或 500/4500 冲突。</span>
          </div>
        </div>
        <details class="fold-inline"><summary>保存后会发生什么</summary><p class="subtle">DNS 或公网地址变化会重启运行中的 OpenVPN，公网地址变化还会重启运行中的 L2TP/IPsec，面板端口变化会重启面板服务；现有客户端需要重连。公网地址变化时 OpenVPN 服务端证书会自动重签（沿用同一 CA），客户端重新下载配置即可使用新地址。各协议监听端口请在“服务”页面分别修改。</p></details>
        <p class="form-error" id="settings-error" role="alert"></p>
        <div class="form-actions">
          <span class="subtle form-meta">当前管理地址：<code>${esc(host)}:${panelPort}</code></span>
          <button class="primary" type="submit" id="settings-save">保存设置</button>
        </div>
      </form>
    </section>
    <section class="section" id="entry-section">
      <div class="section-head"><h2>安全入口</h2><span class="subtle">开启后只有地址带安全入口才能打开面板，未带入口返回 404</span></div>
      <form class="panel settings-form" id="entry-form" autocomplete="off">
        <div class="field"><label class="switch"><input type="checkbox" id="entry-enabled" ${entryEnabled ? 'checked' : ''}><span class="switch-track"></span><span>启用安全入口</span></label></div>
        <div class="field field-sm">
          <label for="entry-path">安全入口</label>
          <div class="password-input-line"><input id="entry-path" type="text" spellcheck="false" autocomplete="off" value="${esc(entryPath)}" placeholder="例如 k7m2p9qx"><button type="button" id="entry-gen">随机生成</button></div>
          <span class="field-hint">6-32 位小写字母或数字；默认随机生成 8 位</span>
        </div>
        <div class="subtle copy-row">
          <span>安全访问地址：<code id="entry-url">${esc(entryUrl || '（未启用）')}</code></span>
          <button type="button" class="btn-sm" id="entry-copy" data-copy="${esc(entryUrl)}" data-copy-label="安全访问地址" ${entryUrl ? '' : 'hidden'}>复制</button>
        </div>
        <div class="subtle">修改或重新生成后旧入口与旧访问 cookie 立即失效；当前浏览器会自动拿到新入口 cookie，其它设备需用新地址访问。</div>
        <p class="form-error" id="entry-error" role="alert"></p>
        <div class="form-actions"><button type="submit" class="primary" id="entry-save">保存安全入口</button></div>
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
          <button type="button" class="btn ghost" id="update-check" ${updateBusy ? 'disabled' : ''}>${upd.checking ? '检查中…' : '立即检查'}</button>
          ${updateAvailable ? `<button type="button" class="primary" id="update-apply" ${updateBusy ? 'disabled' : ''}>${upd.applying ? '更新中…' : '立即更新到 v' + esc(latestVersion)}</button>` : ''}
          ${updateAvailable ? `<button type="button" class="btn ghost" id="update-ignore" ${updateBusy ? 'disabled' : ''}>${updateIgnored ? '恢复更新提示' : '忽略本次更新'}</button>` : ''}
        </div>
        ${updateIgnored ? `<p class="subtle update-hint">已忽略 v${esc(latestVersion)} 的更新提示：左下角不再显示新版本提醒，新版本发布后会重新提示，仍可随时手动更新。</p>` : ''}
        ${latestVersion ? `<details class="update-notes" ${updateAvailable ? 'open' : ''}>
          <summary>版本说明 v${esc(latestVersion)}</summary>
          <div class="release-notes">${releaseNotesHTML(updateNotes)}</div>
          ${upd.release_url ? `<p class="subtle"><a href="${esc(upd.release_url)}" target="_blank" rel="noopener noreferrer">在 GitHub Releases 查看</a></p>` : ''}
        </details>` : ''}
        <p class="subtle update-hint">更新会从 GitHub 下载最新 Release 二进制并自动重启面板；VPN 服务与在线连接不会中断。</p>
        <p class="form-error" id="update-error" role="alert"></p>
      </div>
    </section>
    <section class="section" id="credentials-section">
      <div class="section-head"><h2>访问信息与凭据</h2><span class="subtle">凭据只显示在当前页面</span></div>
      <div class="panel info-list">
        <div class="info-row"><span class="info-label">旧账号兼容 PSK</span><span class="subtle">仅用于尚未设置个人 PSK 的旧账号；新用户请在用户详情复制个人 L2TP PSK。点“显示”或“复制”时才向服务端索取，并记入审计日志</span><div class="password-line"><code id="settings-compat-psk">••••••••</code><button type="button" class="btn-sm" id="toggle-settings-psk">显示</button><button type="button" class="btn-sm" id="copy-settings-psk">复制</button></div></div>
        <div class="info-row"><span class="info-label">WireGuard 服务端公钥</span><code>${esc(wgPublic || '—')}</code><button type="button" class="btn-sm" data-copy="${esc(wgPublic)}" data-copy-label="WireGuard 服务端公钥">复制</button></div>
        <div class="info-row"><span class="info-label">OpenVPN CA</span><span class="subtle">公用 CA（所有客户端共用，用来验证服务器证书）；客户端配置内已包含</span><span class="actions-inline"><button type="button" class="btn-sm" data-copy="${esc(ca)}" data-copy-label="OpenVPN CA">一键复制 CA</button><a class="btn btn-sm" href="/api/ca">下载 CA</a></span></div>
        <div class="info-row"><span class="info-label">管理员用户名</span><span class="subtle">登录面板使用的用户名：<code id="settings-admin-user">${esc(S.user || 'admin')}</code></span><button type="button" class="btn-sm" id="settings-username-btn">修改用户名</button></div>
        <div class="info-row"><span class="info-label">管理员密码</span><span class="subtle">修改后其他已登录会话会失效</span><button type="button" class="btn-sm" id="settings-password-btn">修改密码</button></div>
        <div class="info-row"><span class="info-label">管理员两步验证（2FA）</span><span class="subtle">${totpEnabled ? '已开启 · 登录需管理员密码 + 身份验证器 6 位验证码' : '未开启 · 仅使用管理员密码登录'}</span><button type="button" class="btn-sm" id="settings-totp-btn">${totpEnabled ? '管理' : '启用'}</button></div>
        <div class="info-row"><span class="info-label">单次登录令牌</span><span class="subtle">生成 5 分钟内有效、仅可使用一次的免密登录令牌，无需向其他设备透露管理员密码；使用一次、重新生成或修改管理员凭据后失效</span><button type="button" class="btn-sm" id="settings-login-token-btn">生成令牌</button></div>
        <div class="info-row"><span class="info-label">数据备份与恢复</span><span class="subtle">每次保存前保留上一版 <code>state.json.bak</code>，并按天保留快照（7 天）。可导出完整备份（含管理员凭据与 <code>state.key</code>，请妥善保管）；导入会替换数据并重启面板。</span><span class="actions-inline"><button type="button" class="btn-sm" id="backup-export-btn">导出备份</button><button type="button" class="btn-sm" id="backup-import-btn">导入备份</button><input type="file" id="backup-import-file" accept=".zip,application/zip" hidden></span></div>
      </div>
    </section>
    <section class="section" id="guide-section">
      <div class="section-head"><h2>路由器接入指南</h2><span class="subtle">按客户端类型查看步骤</span></div>
      <div class="guide-list">
        <details class="guide-item">
          <summary>爱快 OpenVPN</summary>
          <div class="guide-body"><ol>
            <li>在用户详情点“复制接入信息…”可直接拿到完整 OpenVPN 接入信息（含该用户专属客户端证书）；若要手动配置爱快，需填服务器/端口、用户名密码、CA（公用）、客户端证书、客户端私钥和 TLS Auth，不要配置 tls-crypt。也可直接下载该用户的 .ovpn（以上内容已内嵌）。</li>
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
            <li>OpenVPN：账号密码 + 客户端证书认证，导入 CA、该用户客户端证书与私钥（或直接用下载的 .ovpn），不要配置 tls-crypt；按需添加路由 <code>10.8.0.0/24</code>。</li>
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
    </section>
    </div>
  </div>`;
}

// 设置页左侧子导航：点击滚动到分区，滚动时高亮当前分区（SPA 重渲染时先解绑旧监听）
let settingsSpy = null;
function bindSettingsNav() {
  const nav = $('#settings-nav');
  if (!nav) return;
  if (settingsSpy) { window.removeEventListener('scroll', settingsSpy); settingsSpy = null; }
  const links = [...nav.querySelectorAll('a[data-target]')];
  const reduce = window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
  links.forEach((a) => a.addEventListener('click', (ev) => {
    ev.preventDefault();
    const target = document.getElementById(a.dataset.target);
    if (target) target.scrollIntoView({ behavior: reduce ? 'auto' : 'smooth', block: 'start' });
  }));
  const sections = links.map((a) => document.getElementById(a.dataset.target)).filter(Boolean);
  if (!sections.length) return;
  const spy = () => {
    const y = window.scrollY + 140;
    let current = sections[0];
    for (const sec of sections) if (sec.offsetTop <= y) current = sec;
    links.forEach((a) => a.classList.toggle('active', a.dataset.target === current.id));
  };
  settingsSpy = spy;
  window.addEventListener('scroll', spy, { passive: true });
  spy();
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
  const button = $('#settings-save');
  button.disabled = true;
  try {
    const body = { public_host: host, dns, panel_port: panelPort };
    // 先预览（dry_run）：影响面由后端计划给出，界面不再猜「改了 DNS 大概要重启」。
    const preview = await api('/api/settings', { method: 'PUT', body: JSON.stringify({ ...body, dry_run: true }) });
    const impact = planSummary(preview && preview.plan);
    if (impact.needsConfirm) {
      const ok = await confirmDialog(
        panelChanged ? '修改面板监听端口？' : '保存全局设置？',
        impact.text + (panelChanged ? '；请确保该端口未被防火墙或其它服务占用。' : ''),
        panelChanged ? '保存并重启面板' : '保存设置'
      );
      if (!ok) return;
    }
    await api('/api/settings', { method: 'PUT', body: JSON.stringify(body) });
    const settingsFormEl = $('#settings-form');
    if (settingsFormEl) delete settingsFormEl.dataset.dirty;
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

async function ignoreUpdate() {
  const err = $('#update-error');
  const upd = S.update || {};
  const ignored = !upd.update_ignored;
  const target = upd.latest_version || '';
  if (err) err.textContent = '';
  const btn = $('#update-ignore');
  if (btn) btn.disabled = true;
  try {
    const res = await api('/api/update/ignore', { method: 'POST', body: JSON.stringify({ ignored }) });
    S.update = res;
    render();
    showToast(ignored ? `已忽略 v${target} 的更新提示` : '已恢复更新提示', 'success');
  } catch (e) {
    if (err) err.textContent = e.message;
    showToast(e.message, 'error');
    const b = $('#update-ignore'); if (b) b.disabled = false;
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
        const data = unwrapData(await r.json()) || {};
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

async function exportBackup() {
  const btn = $('#backup-export-btn');
  if (btn) btn.disabled = true;
  try {
    let res;
    try {
      res = await fetch('/api/backup/export', { credentials: 'same-origin', cache: 'no-store' });
    } catch (_) {
      throw new Error('无法连接面板，请确认网络与访问地址后重试');
    }
    if (!res.ok) {
      let data = null;
      try { data = await res.json(); } catch (_) {}
      if (res.status === 401) { showLogin(); return; }
      throw responseError(data, '导出失败 (' + res.status + ')');
    }
    const blob = await res.blob();
    const disposition = res.headers.get('Content-Disposition') || '';
    const match = /filename="([^"]+)"/.exec(disposition);
    const fallbackName = 'router-vpn-backup-' + new Date().toISOString().slice(0, 19).replace(/[-:T]/g, '') + '.zip';
    const link = document.createElement('a');
    const objectUrl = URL.createObjectURL(blob);
    link.href = objectUrl;
    link.download = (match && match[1]) || fallbackName;
    document.body.appendChild(link);
    link.click();
    link.remove();
    setTimeout(() => URL.revokeObjectURL(objectUrl), 1000);
    showToast('备份已导出，请妥善保管（内含管理员凭据与 state.key）', 'success');
  } catch (e) {
    showToast((e && e.message) || '导出失败', 'error');
  } finally {
    if (btn) btn.disabled = false;
  }
}

function bindSettingsPage() {
  bindSettingsNav();
  const form = $('#settings-form');
  if (form) form.addEventListener('submit', saveSettings);
  const updateCheckBtn = $('#update-check');
  if (updateCheckBtn) updateCheckBtn.addEventListener('click', checkForUpdate);
  const updateApplyBtn = $('#update-apply');
  if (updateApplyBtn) updateApplyBtn.addEventListener('click', applyUpdate);
  const updateIgnoreBtn = $('#update-ignore');
  if (updateIgnoreBtn) updateIgnoreBtn.addEventListener('click', ignoreUpdate);
  const portRandom = $('#settings-panel-port-random');
  if (portRandom) portRandom.addEventListener('click', () => {
    const input = $('#settings-panel-port');
    if (input) input.value = generateRandomPort('panel', input.value);
  });
  // 全局兼容 PSK 不再随 /api/status、/api/settings 下发（那两个端点每 2 秒
  // 轮询一次）：点「显示」「复制」时才读 GET /api/settings/l2tp-psk，服务端
  // 每次读取都写审计事件。
  const compatPSK = $('#settings-compat-psk');
  const togglePSKBtn = $('#toggle-settings-psk');
  const copyPSKBtn = $('#copy-settings-psk');
  const fetchCompatPSK = async () => {
    const data = await api('/api/settings/l2tp-psk');
    return String((data && data.l2tp_psk) || '');
  };
  if (compatPSK && togglePSKBtn) togglePSKBtn.addEventListener('click', async () => {
    if (compatPSK.textContent !== '••••••••') {
      compatPSK.textContent = '••••••••';
      togglePSKBtn.textContent = '显示';
      return;
    }
    togglePSKBtn.disabled = true;
    try {
      compatPSK.textContent = (await fetchCompatPSK()) || '—';
      togglePSKBtn.textContent = '隐藏';
    } catch (err) {
      showToast(err.message, 'error');
    } finally {
      togglePSKBtn.disabled = false;
    }
  });
  if (copyPSKBtn) copyPSKBtn.addEventListener('click', async () => {
    copyPSKBtn.disabled = true;
    let value = '';
    try {
      value = await fetchCompatPSK();
    } catch (err) {
      showToast(err.message, 'error');
      return;
    } finally {
      copyPSKBtn.disabled = false;
    }
    if (!value) { showToast('当前没有全局兼容 PSK', 'error'); return; }
    await copyWithFeedback(copyPSKBtn, value, { label: '兼容 PSK' });
  });
  const usernameBtn = $('#settings-username-btn');
  if (usernameBtn) usernameBtn.addEventListener('click', openUsernameDialog);
  const passwordBtn = $('#settings-password-btn');
  if (passwordBtn) passwordBtn.addEventListener('click', openPasswordDialog);
  const totpBtn = $('#settings-totp-btn');
  if (totpBtn) totpBtn.addEventListener('click', openTOTPDialog);
  const loginTokenBtn = $('#settings-login-token-btn');
  if (loginTokenBtn) loginTokenBtn.addEventListener('click', openLoginTokenDialog);
  const entryForm = $('#entry-form');
  if (entryForm) {
    const en = $('#entry-enabled');
    const ep = $('#entry-path');
    const urlEl = $('#entry-url');
    const copyEl = $('#entry-copy');
    const host = (S.status && S.status.public_host) || location.hostname;
    const port = (S.status && S.status.panel_port) || Number(location.port) || 80;
    const syncEntryUrl = () => {
      const path = (ep && ep.value.trim().toLowerCase()) || '';
      const url = (en && en.checked && path) ? `http://${host}:${port}/${path}` : '';
      if (urlEl) urlEl.textContent = url || '（未启用）';
      if (copyEl) {
        copyEl.hidden = !url;
        copyEl.dataset.copy = url;
      }
    };
    if (en) en.addEventListener('change', syncEntryUrl);
    if (ep) ep.addEventListener('input', syncEntryUrl);
    const gen = $('#entry-gen');
    if (gen) gen.addEventListener('click', () => { if (ep) ep.value = setupRandomEntry(); syncEntryUrl(); });
    entryForm.addEventListener('submit', async (ev) => {
      ev.preventDefault();
      const err = $('#entry-error');
      if (err) err.textContent = '';
      const enabled = !!(en && en.checked);
      const path = (ep && ep.value.trim().toLowerCase()) || '';
      if (enabled && !validEntryPathInput(path)) { if (err) err.textContent = '安全入口需为 6-32 位小写字母或数字（可点“随机生成”）'; return; }
      if (enabled && !(S.status && S.status.entry_enabled)) {
        const ok = await confirmDialog('启用安全入口？', '启用后必须用带安全入口的地址访问面板（当前浏览器会自动记住新地址）；旧的无入口地址会返回 404。', '启用安全入口');
        if (!ok) return;
      }
      try {
        const res = await api('/api/security/entry', { method: 'PUT', body: JSON.stringify({ enabled, path }) });
        delete entryForm.dataset.dirty;
        showToast(res && res.enabled ? '安全入口已保存' : '安全入口已关闭', 'success');
        await loadData();
        if (S.status) { S.status.entry_enabled = res.enabled; S.status.entry_path = res.path; }
        render();
      } catch (e) { if (err) err.textContent = e.message; }
    });
  }
  const backupExportBtn = $('#backup-export-btn');
  if (backupExportBtn) backupExportBtn.addEventListener('click', exportBackup);
  const backupImportBtn = $('#backup-import-btn');
  const backupImportFile = $('#backup-import-file');
  if (backupImportBtn && backupImportFile) {
    backupImportBtn.addEventListener('click', () => {
      backupImportFile.value = '';
      backupImportFile.click();
    });
    backupImportFile.addEventListener('change', () => {
      const file = backupImportFile.files && backupImportFile.files[0];
      if (file) openBackupImportDialog(file);
      backupImportFile.value = '';
    });
  }
}

export {
  renderSettings,
  exportBackup,
  waitForPanelPort,
  saveSettings,
  checkForUpdate,
  ignoreUpdate,
  applyUpdate,
  bindSettingsPage,
};
