import { esc, safeInternalHref } from './pure.js';
import { renderSkeleton, sessionTable, syncDashboardUI } from './dashboard.js';
import { renderOverview, syncOverviewLive, renderUsers, syncUserRows, filteredSessions, syncConnectionsLive, renderConnections, renderLogs, syncEventRows, renderSettings, bindSettingsPage } from './views.js';
import { renderBilling } from './views-billing.js';
import { renderServices, syncServicesLive } from './views-services.js';
import { renderDrawer, closeDrawer } from './drawer.js';
import { showSetup } from './setup.js';

    const S = {
      user: '', csrf: '', page: 'overview', theme: 'light',
      status: null, users: [], sessions: [], events: [], problems: [], problemsAt: 0, usage: {}, billingRules: [], update: null,
      system: null, trafficIface: '__all__', systemBusy: false, autoBusy: false,
      autoRefresh: true, refreshInterval: 2, forceRender: false,
      history: { range: '1h', loading: false, error: '', points: [], resolution: 0 },
      loading: true, userQuery: '', userFilter: 'all',
      sessionFilter: 'all', eventFilter: 'all', eventCategory: 'all', eventQuery: '',
      drawer: null, drawerTab: 'access', drawerDirty: false, drawerReturnFocus: null, wizard: null, selectedUsers: new Set(), confirmResolve: null,
      creds: null, // 按需读取的用户凭据缓存（按用户名），抽屉关闭即清空
      drawerSub: null, // 刚生成的订阅链接 { username, url }：只活在抽屉打开期间（Phase 5a/6）
      problemsOpen: false
    };
    const pageMeta = {
      overview: { title: '概览', sub: 'RouterVPN 运行状态' },
      users: { title: '用户', sub: '创建和管理 VPN 接入账号' },
      billing: { title: '计费', sub: '设置计费规则，添加用户时选择套用' },
      services: { title: '服务', sub: '协议守护进程的启停与健康状态' },
      connections: { title: '在线会话', short: '会话', sub: '当前在线的 VPN 隧道' },
      logs: { title: '日志', sub: '事件与审计：上下线、操作与认证记录' },
      settings: { title: '设置', sub: '面板、全局设置与接入指南' }
    };
    const THEME_MODES = ['light', 'dark', 'ultra'];
    const mobileTitleMQ = window.matchMedia('(max-width: 900px)');
    function pageTitleFor(meta) { return mobileTitleMQ.matches ? (meta.short || meta.title) : meta.title; }
    mobileTitleMQ.addEventListener('change', () => {
      const meta = pageMeta[S.page] || pageMeta.overview;
      const el = $('#page-title');
      if (el) el.textContent = pageTitleFor(meta);
    });
    const THEME_LABELS = { light: '浅色', dark: '深色', ultra: '纯黑' };
    const serviceDefs = {
      openvpn: {
        name: 'OpenVPN',
        note: '爱快客户端需在“添加路由”中填写 10.8.0.0/24。'
      },
      l2tp: {
        name: 'L2TP / IPsec',
        note: '爱快客户端可能因 keepalive 周期性重拨，服务端已提高重试上限。'
      },
      wireguard: {
        name: 'WireGuard',
        note: '爱快免费版不支持 WireGuard 客户端；请使用支持 WG 的路由器或电脑。'
      }
    };
    const protocolName = { openvpn: 'OpenVPN', l2tp: 'L2TP / IPsec', wireguard: 'WireGuard' };
    const $ = (sel) => document.querySelector(sel);
    const stateLabel = (svc) => {
      if (!svc) return '已停止';
      if (svc.state === 'running' || svc.active) return '运行中';
      if (svc.state === 'failed' || svc.failed) return '异常';
      if (svc.user_enabled === false) return '未启用';
      return '已停止';
    };
    const stateClass = (svc) => {
      if (svc && (svc.state === 'running' || svc.active)) return 'running';
      if (svc && (svc.state === 'failed' || svc.failed)) return 'failed';
      return 'stopped';
    };
    const onlineUsers = () => new Set(S.sessions.filter((x) => x.online && x.username).map((x) => x.username));

    function showToast(message, kind = 'info') {
      const node = document.createElement('div');
      node.className = 'toast ' + kind;
      node.textContent = message;
      $('#toasts').appendChild(node);
      const ttl = kind === 'error' ? 7000 : 4000;
      setTimeout(() => node.remove(), ttl);
    }

    async function copyText(text) {
      if (window.isSecureContext && navigator.clipboard) {
        try { await navigator.clipboard.writeText(text); return true; } catch (_) {}
      }
      const area = document.createElement('textarea');
      area.value = text;
      area.setAttribute('readonly', '');
      area.style.position = 'fixed';
      area.style.opacity = '0';
      // A modal <dialog> makes everything outside of it inert, so a textarea
      // appended to <body> cannot be focused/selected from inside the drawer.
      // Mount the helper inside the top-most open dialog instead.
      const openDialogs = document.querySelectorAll('dialog[open]');
      const host = openDialogs.length ? openDialogs[openDialogs.length - 1] : document.body;
      host.appendChild(area);
      area.focus();
      area.select();
      area.setSelectionRange(0, area.value.length);
      let ok = false;
      try { ok = document.execCommand('copy'); } catch (_) {}
      area.remove();
      return ok;
    }

    // 全站统一的复制反馈：复制成功时按钮短暂变浅绿并在右侧浮出 ✓（用绝对定位的
    // ::after，不改变按钮宽度、不重排文本），同时 toast 统一为「已复制：<对象>」；
    // 失败统一为「复制失败：<对象>，<原因>」（回退弹窗的入口传 onFail 自行处理）。
    const COPY_FEEDBACK_MS = 1200;
    const copyFeedbackTimers = new WeakMap();

    function flashCopied(btn) {
      if (!btn) return;
      const prev = copyFeedbackTimers.get(btn);
      if (prev) clearTimeout(prev.timer);
      const baseMinWidth = prev ? prev.baseMinWidth : btn.style.minWidth;
      if (!prev && !btn.classList.contains('is-copied')) {
        const rect = btn.getBoundingClientRect();
        if (rect.width > 0) btn.style.minWidth = rect.width + 'px';
      }
      btn.classList.add('is-copied');
      const timer = setTimeout(() => {
        btn.classList.remove('is-copied');
        btn.style.minWidth = baseMinWidth;
        copyFeedbackTimers.delete(btn);
      }, COPY_FEEDBACK_MS);
      copyFeedbackTimers.set(btn, { timer, baseMinWidth });
    }

    function copySuccessMessage(label) {
      return '已复制：' + (label || '内容');
    }

    function copyFailureMessage(label, reason) {
      return '复制失败：' + (label || '内容') + '，' + (reason || '请手动选择文本');
    }

    async function copyWithFeedback(btn, text, opts = {}) {
      let ok = false;
      try { ok = await copyText(text); } catch (_) { ok = false; }
      if (ok) {
        flashCopied(btn);
        showToast(copySuccessMessage(opts.label), 'success');
      } else if (typeof opts.onFail === 'function') {
        opts.onFail();
      } else {
        showToast(copyFailureMessage(opts.label, opts.failReason), 'error');
      }
      return ok;
    }

    // 后端成功响应统一包一层 {"data": …}，错误信封仍是 error + code。这里是唯一的
    // 解包点：各读取点继续按原来的形状取值（users / sessions / status …）。没有
    // data 字段的响应（204 空体、dev/ui-fixture.js 造的假数据、旧后端）原样返回。
    const unwrapData = (body) => (body && typeof body === 'object' && !Array.isArray(body) && Object.prototype.hasOwnProperty.call(body, 'data') ? body.data : body);

    // 统一的错误信封解包：message 用于提示文案，多带一个 code 供调用方按机器码分支
    // （例如登录时的 auth.totp_required / auth.invalid_totp）。
    function responseError(data, fallback) {
      const err = new Error((data && data.error) || fallback);
      if (data && typeof data.code === 'string' && data.code) err.code = data.code;
      return err;
    }

    async function api(path, opts = {}) {
      const method = opts.method || 'GET';
      const headers = { ...(opts.headers || {}) };
      if (opts.body && !headers['Content-Type']) headers['Content-Type'] = 'application/json';
      if (method !== 'GET' && method !== 'HEAD' && S.csrf) headers['X-CSRF-Token'] = S.csrf;
      let res;
      try {
        res = await fetch(path, { credentials: 'same-origin', ...opts, headers });
      } catch (_) {
        throw new Error('无法连接面板，请确认网络与访问地址后重试');
      }
      let data = null;
      const text = await res.text();
      if (text) {
        try { data = JSON.parse(text); } catch (_) { data = { error: text }; }
      }
      if (res.status === 401) {
        if (path !== '/api/auth/login') showLogin();
        throw responseError(data, '登录已过期');
      }
      if (!res.ok) throw responseError(data, '请求失败 (' + res.status + ')');
      // 写操作成功 → 下一次 loadData 强制应用新数据并重绘（不被“未保存草稿”挡掉），
      // 保证加/改/删用户、计费、服务、设置之后列表与计数立即反映结果。
      if (method !== 'GET' && method !== 'HEAD') S.forceRender = true;
      return unwrapData(data);
    }

    // 读取纯文本端点（例如客户端配置下载）：不走 JSON 解包，错误响应仍按统一信封提示。
    async function apiText(path, opts = {}) {
      const method = opts.method || 'GET';
      const headers = { ...(opts.headers || {}) };
      if (method !== 'GET' && method !== 'HEAD' && S.csrf) headers['X-CSRF-Token'] = S.csrf;
      let res;
      try {
        res = await fetch(path, { credentials: 'same-origin', ...opts, headers });
      } catch (_) {
        throw new Error('无法连接面板，请确认网络与访问地址后重试');
      }
      const text = await res.text();
      if (res.status === 401) {
        showLogin();
        throw responseError(null, '登录已过期');
      }
      if (!res.ok) {
        let data = null;
        if (text) { try { data = JSON.parse(text); } catch (_) { data = { error: text }; } }
        throw responseError(data, '请求失败 (' + res.status + ')');
      }
      return text;
    }

    async function authRequest(path, body) {
      let res;
      try {
        res = await fetch(path, {
          method: 'POST',
          credentials: 'same-origin',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(body)
        });
      } catch (_) {
        throw new Error('无法连接面板，请确认网络与访问地址后重试');
      }
      let data = null;
      const text = await res.text();
      if (text) { try { data = JSON.parse(text); } catch (_) { data = {}; } }
      if (!res.ok) throw responseError(data, '请求失败 (' + res.status + ')');
      return unwrapData(data);
    }

    function showLogin() {
      S.user = ''; S.csrf = ''; S.loading = false; S.drawer = null;
      S.system = null; S.trafficIface = '__all__'; S.systemBusy = false; S.autoBusy = false;
      S.update = null; syncSidebarUpdateHint();
      S.problems = []; S.problemsAt = 0; S.history.points = []; S.history.error = ''; S.history.loading = false;
      const openHistory = $('#history-dialog'); if (openHistory && openHistory.open) openHistory.close();
      const openTOTP = $('#totp-dialog'); if (openTOTP && openTOTP.open) openTOTP.close();
      const openUsername = $('#username-dialog'); if (openUsername && openUsername.open) openUsername.close();
      const openPassword = $('#password-dialog'); if (openPassword && openPassword.open) openPassword.close();
      const openWGQR = $('#wg-qr-dialog'); if (openWGQR && openWGQR.open) openWGQR.close();
      const openBackupImport = $('#backup-import-dialog'); if (openBackupImport && openBackupImport.open) openBackupImport.close();
      const openLoginToken = $('#login-token-dialog'); if (openLoginToken && openLoginToken.open) openLoginToken.close();
      const openDrawerDialog = $('#drawer'); if (openDrawerDialog && openDrawerDialog.open) openDrawerDialog.close();
      renderProblems();
      $('#app').hidden = true;
      const setupView = $('#setup-view'); if (setupView) setupView.hidden = true;
      document.body.classList.remove('setup-active');
      $('#login-view').hidden = false;
      closeDrawer();
      $('#login-error').textContent = '';
      // 两步验证字段默认收起，仅在服务端要求时展开；退出/过期后清掉上次输入。
      const loginTOTPField = $('#login-totp-field');
      if (loginTOTPField) loginTOTPField.hidden = true;
      const loginTOTP = $('#login-totp');
      if (loginTOTP) loginTOTP.value = '';
      // 单次登录令牌模式默认收起，并恢复账号密码登录的必填与文案。
      const loginTokenField = $('#login-token-field');
      if (loginTokenField) loginTokenField.hidden = true;
      const loginToken = $('#login-token');
      if (loginToken) { loginToken.value = ''; loginToken.required = false; }
      const loginUsernameField = $('#login-username-field');
      if (loginUsernameField) loginUsernameField.hidden = false;
      const loginPasswordField = $('#login-password-field');
      if (loginPasswordField) loginPasswordField.hidden = false;
      const loginUsername = $('#login-username');
      if (loginUsername) loginUsername.required = true;
      const loginPassword = $('#login-password');
      if (loginPassword) loginPassword.required = true;
      const loginTokenToggle = $('#login-token-toggle');
      if (loginTokenToggle) loginTokenToggle.textContent = '使用单次登录令牌';
      const loginSubmit = $('#login-submit');
      if (loginSubmit) loginSubmit.textContent = '登录';
      $('#sidebar-host').textContent = '—';
      setTimeout(() => $('#login-username').focus(), 0);
    }

    function showApp() {
      $('#login-view').hidden = true;
      $('#app').hidden = false;
      $('#account-name').textContent = S.user;
      $('#avatar').textContent = (S.user || 'A').slice(0, 1).toUpperCase();
      const initial = location.hash.replace(/^#\/?/, '');
      if (!initial || !pageMeta[initial]) { S.page = 'overview'; location.hash = '#/overview'; }
      else S.page = initial;
      S.loading = !S.status;
      if (S.loading) render();
    }

    async function loadVersion() {
      try {
        const res = await fetch('/api/version', { credentials: 'same-origin' });
        if (!res.ok) return;
        const data = unwrapData(await res.json());
        const v = data && data.version ? String(data.version) : '';
        if (!v) return;
        document.querySelectorAll('#login-version, #app-version').forEach((el) => { el.textContent = v; });
      } catch (_) { /* keep the server-rendered default */ }
    }

    async function boot() {
      try {
        const res = await fetch('/api/me', { credentials: 'same-origin' });
        if (res.status === 401) { showLogin(); return; }
        if (!res.ok) throw new Error('无法读取登录状态');
        const data = unwrapData(await res.json()) || {};
        S.user = data.user; S.csrf = data.csrf;
        if (data.setup_completed === false) { showSetup(); return; }
        showApp();
        await loadData();
      } catch (err) {
        showLogin();
        showToast(err.message, 'error');
      }
    }

    async function loadData(quiet = false) {
      try {
        const [status, users, sessions, events, system, problems, usage, rules, update] = await Promise.all([
          api('/api/status'), api('/api/users'), api('/api/sessions'), api('/api/events?limit=500'),
          api('/api/system').catch(() => null), api('/api/problems').catch(() => null),
          api('/api/usage').catch(() => null), api('/api/billing/rules').catch(() => null),
          api('/api/update').catch(() => null)
        ]);
        S.status = status;
        if (update) S.update = update;
        S.users = users.users || [];
        S.sessions = sessions.sessions || [];
        S.events = events.events || [];
        S.usage = {};
        if (usage && Array.isArray(usage.items)) {
          usage.items.forEach((item) => { if (item && item.username) S.usage[item.username] = item; });
        }
        S.billingRules = rules && Array.isArray(rules.rules) ? rules.rules : [];
        if (system) S.system = system;
        if (problems) { S.problems = problems.items || []; S.problemsAt = Date.now(); }
        S.loading = false;
        // 刚成功的写操作触发的 loadData 走 force：列表/计数必须立刻重绘。此时若抽屉里还有
        // 未保存编辑，只重绘页面列表，不重建抽屉（避免冲掉草稿）；页面表单有草稿时仍跳过，
        // 防止把正在填的表单重置掉。
        const force = S.forceRender;
        S.forceRender = false;
        const drawerDirty = !!(S.drawer && S.drawerDirty);
        if (force || (!drawerDirty && !hasPageDrafts())) {
          const scrollY = quiet ? window.scrollY : 0;
          render();
          if (S.drawer && (!drawerDirty || !force)) renderDrawer();
          if (quiet && scrollY) window.scrollTo(0, scrollY);
        }
      } catch (err) {
        S.loading = false;
        render();
        if (!quiet) showToast(err.message, 'error');
      }
    }

    async function refreshUpdateStatus() {
      if (!S.user || document.visibilityState === 'hidden') return;
      try {
        const upd = await api('/api/update');
        if (!upd || !S.user) return;
        const prev = S.update || {};
        const changed = ['update_available', 'update_ignored', 'latest_version', 'checked_at', 'error', 'checking', 'applying']
          .some((k) => (upd[k] || '') !== (prev[k] || ''));
        S.update = upd;
        syncSidebarUpdateHint();
        if (changed && S.page === 'settings' && !hasPageDrafts() && !document.querySelector('dialog[open]')) {
          const scrollY = window.scrollY;
          render();
          if (scrollY) window.scrollTo(0, scrollY);
        }
      } catch (_) {}
    }

    // 页面里的未保存编辑（可见表单 data-dirty、正在编辑的输入框）。抽屉自己的
    // 未保存状态是 S.drawerDirty，单独判断：重绘页面列表不会动抽屉。
    function hasPageDrafts() {
      // 只统计可见表单里的未保存修改：隐藏视图、已关闭弹窗里的旧表单不能阻塞刷新。
      const dirtyForm = Array.from(document.querySelectorAll('form[data-dirty="1"], [data-service-settings][data-dirty="1"]'))
        .some((el) => el.getClientRects().length > 0 && !el.closest('dialog:not([open])'));
      if (dirtyForm) return true;
      const active = document.activeElement;
      if (active && ['INPUT', 'TEXTAREA', 'SELECT'].includes(active.tagName) && active.closest('#drawer[open], .page')) return true;
      return false;
    }

    function hasUnsavedDrafts() {
      if (S.drawer && S.drawerDirty) return true;
      return hasPageDrafts();
    }

    // 自动刷新只拉实时数据（状态/会话/系统/问题），重列表（用户、事件、
    // 用量、规则、更新）在首屏、切页和操作后由 loadData 全量获取。
    const LIVE_REFRESH_PAGES = ['overview', 'connections', 'services', 'settings'];
    async function refreshOverviewData() {
      // 自动轮询只针对概览页的实时监控数据；其它页面只在操作/切页时由 loadData 刷新，
      // 避免在用户/计费/日志等编辑页面后台重复拉取、重建界面（Phase 6d）。
      if (!S.user || !S.autoRefresh || S.autoBusy || S.page !== 'overview' || document.visibilityState === 'hidden') return;
      if (document.querySelector('dialog[open]')) return;
      if (S.drawer && S.drawerDirty) return;
      const active = document.activeElement;
      if (active && ['INPUT', 'TEXTAREA', 'SELECT'].includes(active.tagName) && !active.closest('#login-view') && active.getClientRects().length) return;
      S.autoBusy = true;
      try {
        // 问题扫描较重（iptables / 会话采集），每 5 秒拉一次；状态与会话仍每 2 秒刷新。
        const needProblems = !S.problemsAt || (Date.now() - S.problemsAt) > 5000;
        const [status, sessions, system, problems] = await Promise.all([
          api('/api/status'), api('/api/sessions'),
          api('/api/system').catch(() => null),
          needProblems ? api('/api/problems').catch(() => null) : Promise.resolve(null)
        ]);
        S.status = status;
        S.sessions = sessions.sessions || [];
        if (system) S.system = system;
        if (problems) { S.problems = problems.items || []; S.problemsAt = Date.now(); }
        if (hasUnsavedDrafts()) { renderProblems(); return; }
        if (S.page === 'overview') {
          // 概览页：分区局部渲染（Phase 6a），不再整页重建。
          syncOverviewLive();
        } else if (S.page === 'settings') {
          // 设置页全是表单与折叠说明：实时刷新只更新问题横幅，不重建表单，
          // 避免冲掉正在编辑的内容、滚动位置与折叠状态。
          renderProblems();
        } else if (S.page === 'connections') {
          // 在线会话页：统计条、筛选计数与会话表就地更新（Phase 6b）。
          syncConnectionsLive();
        } else if (S.page === 'services') {
          // 服务页：只重绘协议卡片区（Phase 6c）。
          syncServicesLive();
        } else if (LIVE_REFRESH_PAGES.includes(S.page)) {
          const scrollY = window.scrollY;
          render();
          if (scrollY) window.scrollTo(0, scrollY);
        } else {
          renderProblems();
        }
      } catch (_) {
        // 登录过期由 api() 统一处理；其它瞬时失败等待下一轮刷新。
      } finally {
        S.autoBusy = false;
      }
    }

    const REFRESH_INTERVALS = [2, 5, 10, 30, 60];
    let autoRefreshTimer = null;

    function readAutoRefresh() {
      try {
        const value = localStorage.getItem('rv_auto_refresh_v2');
        return value === null ? true : value === '1';
      } catch (_) {
        return true;
      }
    }

    function readRefreshInterval() {
      try {
        const value = Number(localStorage.getItem('rv_refresh_interval_v2'));
        if (REFRESH_INTERVALS.includes(value)) return value;
      } catch (_) {}
      return 2;
    }

    // 自动刷新节奏只在概览首卡的刷新控件里表达（开关 + 间隔），各卡片右上角
    // 不再重复「每 N 秒自动刷新」文案；这里只负责把时间戳/主机名刷成最新采样。
    function updateRefreshLabels() {
      if (S.page === 'overview' && S.system) syncDashboardUI();
    }

    function syncRefreshControls() {
      const toggle = $('#auto-refresh-toggle');
      const select = $('#refresh-interval');
      if (toggle) toggle.checked = S.autoRefresh;
      if (select) {
        select.value = String(S.refreshInterval);
        select.disabled = !S.autoRefresh;
      }
      const label = $('.refresh-switch');
      if (label) label.title = S.autoRefresh ? `自动刷新已开启（每 ${S.refreshInterval} 秒）` : '自动刷新已关闭';
      updateRefreshLabels();
    }

    function saveRefreshPrefs() {
      try {
        localStorage.setItem('rv_auto_refresh_v2', S.autoRefresh ? '1' : '0');
        localStorage.setItem('rv_refresh_interval_v2', String(S.refreshInterval));
      } catch (_) {}
    }

    function scheduleAutoRefresh() {
      if (autoRefreshTimer) {
        clearInterval(autoRefreshTimer);
        autoRefreshTimer = null;
      }
      // 自动刷新只在概览页运行：其它页面没有实时监控数据，后台轮询只会让列表操作
      // （加/删用户、改计费）看起来卡顿。
      if (!S.autoRefresh || !S.user || S.page !== 'overview') return;
      autoRefreshTimer = setInterval(() => {
        if (S.user && S.page === 'overview') refreshOverviewData();
      }, S.refreshInterval * 1000);
    }

    // 概览页首卡（健康状态条）里的刷新控制区：自动刷新开关 / 间隔 / 立即刷新。
    // 随整页渲染重建，绑定由 bindRefreshControls() 负责（Phase 6d/6e）。
    function refreshControlsHtml() {
      return `<div class="refresh-controls health-refresh" role="group" aria-label="概览实时刷新控制">
        <label class="switch refresh-switch" title="自动刷新（仅概览页实时数据）"><input type="checkbox" id="auto-refresh-toggle"${S.autoRefresh ? ' checked' : ''}><span class="switch-track"></span><span class="refresh-switch-label">自动刷新</span></label>
        <select id="refresh-interval" aria-label="自动刷新间隔" title="自动刷新间隔">${REFRESH_INTERVALS.map((n) => `<option value="${n}"${n === S.refreshInterval ? ' selected' : ''}>${n} 秒</option>`).join('')}</select>
        <button type="button" id="refresh-btn" title="立即刷新" aria-label="立即刷新"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true"><path d="M21 12a9 9 0 1 1-2.64-6.36"/><path d="M21 3v6h-6"/></svg><span>刷新</span></button>
      </div>`;
    }

    // 控件在概览页首卡里随整页渲染重建，所以每次渲染后重新绑定（老节点随 innerHTML
    // 一起丢弃，不会叠加监听）。
    function bindRefreshControls() {
      const toggle = $('#auto-refresh-toggle');
      if (toggle) {
        toggle.addEventListener('change', () => {
          S.autoRefresh = toggle.checked;
          saveRefreshPrefs();
          syncRefreshControls();
          scheduleAutoRefresh();
          if (S.autoRefresh && S.user) refreshOverviewData();
        });
      }
      const select = $('#refresh-interval');
      if (select) {
        select.addEventListener('change', () => {
          const value = Number(select.value);
          if (!REFRESH_INTERVALS.includes(value)) return;
          S.refreshInterval = value;
          saveRefreshPrefs();
          syncRefreshControls();
          scheduleAutoRefresh();
          if (S.user) refreshOverviewData();
        });
      }
      const refreshBtn = $('#refresh-btn');
      if (refreshBtn) refreshBtn.addEventListener('click', () => loadData(true));
    }

    function initRefreshControls() {
      S.autoRefresh = readAutoRefresh();
      S.refreshInterval = readRefreshInterval();
      bindRefreshControls();
      syncRefreshControls();
      scheduleAutoRefresh();
    }

    function liveSessions() {
      return S.page === 'connections' ? filteredSessions() : S.sessions.filter((s) => s.online);
    }

    function syncSessionsUI() {
      const box = $('#sessions-live');
      if (box) box.innerHTML = sessionTable(liveSessions());
      const online = S.sessions.filter((s) => s.online);
      const badge = $('#online-count-badge');
      if (badge) badge.textContent = `${online.length} 个会话`;
      const summary = $('#summary-online-count');
      if (summary) summary.textContent = `${online.length} 个`;
      const count = $('#session-count');
      if (count) count.textContent = `${filteredSessions().length} 个在线会话`;
    }

    function goPage(page) {
      if (!pageMeta[page]) page = 'overview';
      S.page = page;
      if (location.hash !== '#/' + page) location.hash = '#/' + page;
      render();
    }

    // 重建 #view 时保留页面内已展开 <details> 的状态（按 summary 文案匹配）：
    // 自动刷新重建整页（服务页等）后，用户展开的说明/配置不会每 2 秒合上。
    function renderView(html) {
      const view = $('#view');
      if (!view) return;
      const openKeys = new Set();
      view.querySelectorAll('details[open] > summary').forEach((s) => openKeys.add(s.textContent.trim()));
      view.innerHTML = html;
      if (openKeys.size) {
        view.querySelectorAll('details').forEach((d) => {
          const s = d.querySelector(':scope > summary');
          if (s && openKeys.has(s.textContent.trim())) d.open = true;
        });
      }
    }

    function syncSidebarUpdateHint() {
      const hint = $('#sidebar-update-hint');
      if (!hint) return;
      const upd = S.update || {};
      const show = !!S.user && !!(upd.update_available && !upd.update_ignored);
      hint.hidden = !show;
      if (show) {
        const v = upd.latest_version ? 'v' + upd.latest_version : '';
        hint.title = v ? `发现新版本 ${v}，点击查看更新` : '发现新版本，点击查看更新';
      }
    }

    function render() {
      if (!S.user) return;
      if (document.body.classList.contains('setup-active')) return;
      const page = pageMeta[S.page] || pageMeta.overview;
      $('#page-title').textContent = pageTitleFor(page);
      $('#page-sub').textContent = page.sub;
      document.querySelectorAll('[data-nav]').forEach((el) => {
        if (el.dataset.nav === S.page) el.setAttribute('aria-current', 'page');
        else el.removeAttribute('aria-current');
      });
      const moreBtn = $('#mobile-more-btn');
      if (moreBtn) {
        if (['billing', 'connections', 'logs', 'settings'].includes(S.page)) moreBtn.setAttribute('aria-current', 'page');
        else moreBtn.removeAttribute('aria-current');
      }
      $('#sidebar-host').textContent = (S.status && S.status.public_host) || '—';
      syncSidebarUpdateHint();
      renderProblems();
      if (S.loading) {
        renderView(renderSkeleton());
        return;
      }
      if (S.page === 'users') { renderView(renderUsers()); syncUserRows(); }
      else if (S.page === 'billing') renderView(renderBilling());
      else if (S.page === 'services') renderView(renderServices());
      else if (S.page === 'connections') renderView(renderConnections());
      else if (S.page === 'logs') { renderView(renderLogs()); syncEventRows(); }
      else if (S.page === 'settings') { renderView(renderSettings()); bindSettingsPage(); }
      else { renderView(renderOverview()); syncDashboardUI(); }
      bindRefreshControls();
      syncRefreshControls();
      scheduleAutoRefresh();
    }

    const DISMISSED_PROBLEMS_KEY = 'rv_dismissed_problems_v1';
    function problemKey(p) {
      return `${(p && p.code) || ''}:${(p && p.protocol) || ''}`;
    }
    function dismissedProblemKeys() {
      try {
        const raw = JSON.parse(localStorage.getItem(DISMISSED_PROBLEMS_KEY) || '[]');
        return new Set(Array.isArray(raw) ? raw : []);
      } catch (_) { return new Set(); }
    }
    function saveDismissedProblemKeys(keys) {
      try { localStorage.setItem(DISMISSED_PROBLEMS_KEY, JSON.stringify(Array.from(keys))); } catch (_) {}
    }
    function dismissProblems(items) {
      const keys = dismissedProblemKeys();
      (items || S.problems || []).forEach((p) => keys.add(problemKey(p)));
      saveDismissedProblemKeys(keys);
      renderProblems();
    }
    function toggleProblems() {
      S.problemsOpen = !S.problemsOpen;
      renderProblems();
    }

    function problemActionHtml(p) {
      const href = safeInternalHref(p.action);
      if (!href) return '';
      return `<a class="link problem-action" href="${esc(href)}">${esc(p.action_label || '查看')}</a>`;
    }

    function renderProblems() {
      const el = $('#problem-banner');
      if (!el) return;
      const dismissed = dismissedProblemKeys();
      const items = (S.problems || []).filter((p) => !dismissed.has(problemKey(p)));
      if (!S.user || !items.length) { el.hidden = true; el.innerHTML = ''; return; }
      el.hidden = false;
      el.classList.toggle('open', !!S.problemsOpen);
      el.innerHTML = `<svg class="problem-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true"><path d="M12 3 2.5 20h19L12 3z"/><path d="M12 10v4M12 17h.01"/></svg>
        <div class="problem-body">
          <div class="problem-summary">发现 ${items.length} 项需要关注<button type="button" class="problem-toggle" data-toggle-problems aria-expanded="${S.problemsOpen ? 'true' : 'false'}">${S.problemsOpen ? '收起' : '展开'}</button></div>
          <ul class="problem-list">${items.map((p) => `<li class="problem-item ${esc(p.level)}">
            <span class="problem-dot" aria-hidden="true"></span>
            <div><strong>${esc(p.title)}</strong>${p.detail ? `<span class="problem-detail">${esc(p.detail)}</span>` : ''}</div>
            ${problemActionHtml(p)}
          </li>`).join('')}</ul>
        </div>
        <button type="button" class="problem-dismiss" data-dismiss-problems title="不再提示同类问题">不再提示</button>`;
    }

    const historyCharts = [
      { key: 'cpu', title: 'CPU', unit: 'percent', max: 100, lines: [{ metric: 'cpu', color: 'var(--accent)', label: 'CPU' }] },
      { key: 'mem', title: '内存 / Swap', unit: 'percent', max: 100, lines: [{ metric: 'mem', color: 'var(--accent)', label: 'RAM' }, { metric: 'swap', color: 'var(--amber)', label: 'Swap' }] },
      { key: 'net', title: '网络吞吐', unit: 'rate', lines: [{ metric: 'tx', color: 'var(--green)', label: '上行 TX' }, { metric: 'rx', color: 'var(--accent)', label: '下行 RX' }] },
      { key: 'conn', title: '主机连接', unit: 'count', lines: [{ metric: 'tcp', color: 'var(--accent)', label: 'TCP' }, { metric: 'udp', color: 'var(--amber)', label: 'UDP' }] },
      { key: 'disk', title: '存储', unit: 'percent', max: 100, lines: [{ metric: 'disk', color: 'var(--amber)', label: '存储' }] },
      { key: 'load', title: '系统负载', unit: 'decimal', lines: [{ metric: 'load1', color: 'var(--accent)', label: '1 分钟' }, { metric: 'load5', color: 'var(--amber)', label: '5 分钟' }, { metric: 'load15', color: 'var(--green)', label: '15 分钟' }] },
      { key: 'panel', title: '面板内存', unit: 'bytes', lines: [{ metric: 'panel_memory', color: 'var(--accent)', label: 'RAM' }] }
    ];



export {
  S,
  pageMeta,
  THEME_MODES,
  mobileTitleMQ,
  pageTitleFor,
  THEME_LABELS,
  serviceDefs,
  protocolName,
  $,
  stateLabel,
  stateClass,
  onlineUsers,
  showToast,
  copyText,
  flashCopied,
  copySuccessMessage,
  copyFailureMessage,
  copyWithFeedback,
  unwrapData,
  responseError,
  api,
  apiText,
  authRequest,
  showLogin,
  showApp,
  loadVersion,
  boot,
  loadData,
  refreshUpdateStatus,
  hasPageDrafts,
  hasUnsavedDrafts,
  LIVE_REFRESH_PAGES,
  refreshOverviewData,
  REFRESH_INTERVALS,
  autoRefreshTimer,
  readAutoRefresh,
  readRefreshInterval,
  updateRefreshLabels,
  syncRefreshControls,
  saveRefreshPrefs,
  scheduleAutoRefresh,
  refreshControlsHtml,
  bindRefreshControls,
  initRefreshControls,
  liveSessions,
  syncSessionsUI,
  goPage,
  syncSidebarUpdateHint,
  renderView,
  render,
  DISMISSED_PROBLEMS_KEY,
  problemKey,
  dismissedProblemKeys,
  saveDismissedProblemKeys,
  dismissProblems,
  toggleProblems,
  renderProblems,
  historyCharts,
};
