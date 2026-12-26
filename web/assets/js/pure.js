    // 纯函数（无 DOM / 全局状态依赖），浏览器和 node 单测（dev/ui-unit-tests.mjs）共用。

    const SERVICE_NAME_MAP = { openvpn: 'OpenVPN', l2tp: 'L2TP / IPsec', wireguard: 'WireGuard' };
    const SERVICE_ORDER = ['openvpn', 'l2tp', 'wireguard'];
    // 默认端口只在这里维护，界面各处回退都走 servicePort()。
    const DEFAULT_SERVICE_PORTS = { openvpn: 1194, l2tp: 1701, wireguard: 51820 };

    function servicePort(key, status) {
      const st = status && typeof status === 'object' ? status : {};
      const raw = Number(st[key + '_port']);
      if (Number.isFinite(raw) && raw > 0) return raw;
      return DEFAULT_SERVICE_PORTS[key] || 0;
    }

    // ---- 通用格式化（转义 / 字节 / 时间）----
    function esc(value) {
      return String(value ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
    }

    function fmtBytes(n) {
      n = Number(n) || 0;
      if (n < 1024) return n + ' B';
      if (n < 1024 * 1024) return (n / 1024).toFixed(1) + ' KB';
      if (n < 1024 * 1024 * 1024) return (n / (1024 * 1024)).toFixed(1) + ' MB';
      return (n / (1024 * 1024 * 1024)).toFixed(2) + ' GB';
    }

    function fmtTime(value) {
      if (!value) return '—';
      const d = new Date(value);
      if (Number.isNaN(d.getTime())) return '—';
      return d.toLocaleString('zh-CN', { month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', hour12: false });
    }

    // 站内跳转白名单：只允许 hash 路由（#/...）或单斜杠绝对路径（/...），
    // 拒绝 javascript:/data:、协议相对 //host、反斜杠与控制字符。
    function safeInternalHref(value) {
      const href = String(value ?? '').trim();
      if (!href || /[\u0000-\u001f\u007f\\]/.test(href)) return '';
      if (href.startsWith('#/')) return href;
      if (href.startsWith('/') && !href.startsWith('//')) return href;
      return '';
    }

    function rateToKbps(value, unit) {
      const n = Number(value || 0);
      if (!Number.isFinite(n) || n <= 0) return 0;
      return unit === 'kbps' ? Math.round(n) : Math.round(n * 1000);
    }

    function kbpsToMbpsText(kbps) {
      const v = Number(kbps || 0) / 1000;
      if (!Number.isFinite(v) || v <= 0) return '0';
      return String(Math.round(v * 100) / 100);
    }

    function rateUnitOptions(selected) {
      const sel = selected === 'kbps' ? 'kbps' : 'mbps';
      return `<option value="mbps"${sel === 'mbps' ? ' selected' : ''}>Mbps（兆）</option><option value="kbps"${sel === 'kbps' ? ' selected' : ''}>kbit/s</option>`;
    }

    function rateUnitLabel(unit) {
      return unit === 'kbps' ? ' kbit/s' : ' Mbps';
    }

    // 协议摘要按当前端口与高级配置实时拼装，避免写死默认端口/加密方式。
    function serviceDescText(key, status) {
      const st = status || {};
      if (key === 'openvpn') {
        const adv = st.openvpn_advanced || {};
        const proto = String(adv.proto || 'udp').toUpperCase();
        const port = servicePort('openvpn', st);
        const tls = adv.tls_mode === 'tls-crypt' ? 'tls-crypt' : adv.tls_mode === 'off' ? '无 TLS 静态密钥' : 'tls-auth';
        const verify = adv.auth_mode === 'cert-only' ? '仅客户端证书' : adv.verify_client_cert === 'none' ? '仅账号密码' : '账号+客户端证书';
        return `${proto} ${port} · ${verify} · ${tls}`;
      }
      if (key === 'l2tp') return `UDP ${servicePort('l2tp', st)} + 500/4500 · IKEv1 · PSK + 账号`;
      if (key === 'wireguard') return `UDP ${servicePort('wireguard', st)} · 每人独立密钥和 IP`;
      return '';
    }

    // 概览状态块：启用的协议，加上实际正在运行的服务。
    function overviewVerdict(status) {
      const st = status || {};
      const services = st.services || {};
      const es = st.enabled_services || {};
      const stateOf = (k) => {
        const svc = services[k];
        if (svc && (svc.state === 'running' || svc.active)) return 'running';
        if (svc && (svc.state === 'failed' || svc.failed)) return 'failed';
        return 'stopped';
      };
      const keys = SERVICE_ORDER.filter((k) => es[k] !== false || stateOf(k) === 'running');
      const names = (list) => list.map((k) => SERVICE_NAME_MAP[k]).join('、');
      const running = keys.filter((k) => stateOf(k) === 'running');
      const failed = keys.filter((k) => stateOf(k) === 'failed');
      const stopped = keys.filter((k) => stateOf(k) === 'stopped');
      const healthy = keys.length > 0 && running.length === keys.length;
      const verdict = keys.length === 0 ? '未启用任何服务'
        : healthy ? `运行中 · ${names(keys)}`
        : failed.length ? `部分服务异常：${names(failed)}`
        : `未运行：${names(stopped)}`;
      return { keys, healthy, verdict };
    }

    const ENTRY_PATH_RE = /^[a-z0-9]{6,32}$/;
    function validEntryPathInput(path) {
      return ENTRY_PATH_RE.test(String(path || '').trim().toLowerCase());
    }

    // ---- 爱快（iKuai）OpenVPN 客户端兼容判定 ----
    // 与后端 ikuaiCompatOf 是同一套矩阵：服务端模式 → 爱快怎么填、能不能连。
    // 改这里必须同步改 ikuai_guide.go（后端有 Go 单测、前端有 node 单测各覆盖一遍）。
    function ikuaiMethodLabel(tlsMode) {
      return tlsMode === 'off' ? '账号认证' : `静态密钥(${tlsMode || 'tls-auth'})`;
    }

    function ikuaiCompat(adv, lzo) {
      const a = adv && typeof adv === 'object' ? adv : {};
      const tlsMode = a.tls_mode === 'tls-crypt' || a.tls_mode === 'off' ? a.tls_mode : 'tls-auth';
      const certOnly = a.auth_mode === 'cert-only';
      // 仅客户端证书必须强制校验证书（与后端 effective() 一致）。
      const verify = certOnly ? 'require' : (a.verify_client_cert === 'none' ? 'none' : 'require');
      const staticKey = tlsMode !== 'off';
      const base = {
        tls_mode: tlsMode,
        auth_mode: certOnly ? 'cert-only' : 'user-pass',
        verify_client_cert: verify,
        static_key: staticKey,
        method: ikuaiMethodLabel(tlsMode),
        lzo: lzo !== false,
        needs_credentials: !staticKey,
        required_fields: staticKey
          ? ['CA 证书', '客户端证书', '客户端私钥', '静态密钥']
          : (verify === 'require'
            ? ['CA 证书', '用户名', '密码', '客户端证书', '客户端私钥']
            : ['CA 证书', '用户名', '密码']),
      };
      if (staticKey && certOnly && tlsMode === 'tls-crypt') {
        return Object.assign({}, base, {
          level: 'ok',
          badge: `爱快：${base.method} · 无账号密码`,
          title: '爱快可用：静态密钥(tls-crypt) ＋ 仅客户端证书',
          detail: '爱快静态密钥模式不发送账号密码，服务端按证书 CN 识别用户，无需填用户名/密码；tls-crypt 加密整个控制通道，可规避家宽 DPI 按协议指纹封端口。',
        });
      }
      if (staticKey && certOnly) {
        return Object.assign({}, base, {
          level: 'warn',
          badge: `爱快：可用（${tlsMode} 防封较弱）`,
          title: '爱快可用：静态密钥(tls-auth) ＋ 仅客户端证书（防封较弱）',
          detail: 'tls-auth 只给控制通道加 HMAC，报文仍可被协议指纹识别；家宽 DPI 环境下建议把 TLS 认证方式改为 tls-crypt。',
        });
      }
      if (staticKey) {
        return Object.assign({}, base, {
          level: 'error',
          badge: '爱快：连不上（需改仅客户端证书）',
          title: '当前配置爱快连不上',
          detail: `爱快「静态密钥(${tlsMode})」模式不发送账号密码，而服务端仍要求账号密码认证（auth-user-pass-verify），空凭据必然握手失败。请把「客户端认证方式」改为「仅客户端证书」；或把 TLS 认证方式改为关闭，让爱快改用「账号认证」。`,
        });
      }
      if (!certOnly && verify === 'none') {
        return Object.assign({}, base, {
          level: 'warn',
          badge: '爱快：账号认证（明文）',
          title: '爱快可用：账号认证（明文，无防封）',
          detail: 'TLS 静态密钥已关闭且不校验客户端证书，爱快用「账号认证」+ CA + 用户名/密码即可连接；控制通道明文，家宽 DPI 可能按协议指纹封端口。',
        });
      }
      if (!certOnly) {
        return Object.assign({}, base, {
          level: 'warn',
          badge: '爱快：待实测',
          title: '待实测：账号认证 ＋ 服务端强制证书校验',
          detail: '爱快「账号认证」模式下客户端证书/私钥按官方帮助为可选，但服务端 verify-client-cert=require 会强制要求证书；该组合尚未在爱快上验证，建议改用「仅客户端证书」或把证书校验改为 none。',
        });
      }
      return Object.assign({}, base, {
        level: 'warn',
        badge: '爱快：待实测',
        title: '待实测：TLS 关闭 ＋ 仅客户端证书',
        detail: '服务端不写 auth-user-pass-verify，爱快「账号认证」模式带客户端证书理论上可连，但未在爱快上验证；建议改用 tls-crypt ＋ 仅客户端证书。',
      });
    }

    // 爱快 V4 客户端「加密算法」下拉的实测选项（2026-12-26 逐屏截图）：
    // 含 AES-128/192/256 的 CBC/OFB/CFB/CFB1/CFB8、AES-256-GCM、CAST5、DESX、SEED、
    // BF/DES/RC2 与 none。官方帮助文档只列了十种老算法，与实际 UI 不符 —— 以 UI 为准。
    // 与后端 ikuai_guide.go 的 ikuaiCipherChoices 保持一致（两边都靠单测钉住）。
    const IKUAII_CIPHER_CHOICES = [
      'BF-CBC', 'BF-CFB', 'BF-OFB',
      'DES-CBC', 'DES-CFB', 'DES-OFB', 'DES-CFB1', 'DES-CFB8',
      'DES-EDE-CBC', 'DES-EDE3-CBC', 'DES-EDE-CFB', 'DES-EDE3-CFB',
      'DES-EDE-OFB', 'DES-EDE3-OFB', 'DES-EDE3-CFB1', 'DES-EDE3-CFB8',
      'DESX-CBC',
      'RC2-CBC', 'RC2-CFB', 'RC2-OFB', 'RC2-40-CBC', 'RC2-64-CBC',
      'CAST5-CBC', 'CAST5-CFB', 'CAST5-OFB',
      'AES-128-CBC', 'AES-128-OFB', 'AES-128-CFB', 'AES-128-CFB1', 'AES-128-CFB8',
      'AES-192-CBC', 'AES-192-OFB', 'AES-192-CFB', 'AES-192-CFB1', 'AES-192-CFB8',
      'AES-256-CBC', 'AES-256-OFB', 'AES-256-CFB', 'AES-256-CFB1', 'AES-256-CFB8',
      'AES-256-GCM',
      'SEED-CBC', 'SEED-OFB', 'SEED-CFB',
      'none',
    ];

    function ikuaiCipherInDropdown(cipher) {
      const want = String(cipher == null ? '' : cipher).trim().toUpperCase();
      return IKUAII_CIPHER_CHOICES.some((c) => c.toUpperCase() === want);
    }

    // 「加密算法」该选什么：下拉里有就直接选服务端 data_ciphers 首选；截图里没见过的算法
    // （如 AES-128-GCM、CHACHA20-POLY1305）按「没有」处理，交给「附加配置」兜底。
    function ikuaiCipherHint(adv) {
      const a = adv && typeof adv === 'object' ? adv : {};
      const list = Array.isArray(a.data_ciphers) ? a.data_ciphers.filter((c) => typeof c === 'string' && c) : [];
      const cipher = list.length ? list[0] : 'AES-256-GCM';
      const inDropdown = ikuaiCipherInDropdown(cipher);
      return {
        cipher,
        in_dropdown: inDropdown,
        dropdown: inDropdown ? `下拉直接选 ${cipher}` : `下拉里没看到 ${cipher}`,
        note: inDropdown
          ? '不要选 BF/DES/RC2/CAST5/SEED 等老算法或 none（服务端 data-ciphers 不含它们，握手会失败）'
          : `用「附加配置」写 cipher ${cipher} 兜底，或把服务端加密算法改成 AES-256-GCM`,
        extra_config: inDropdown ? '一般不用填' : `必填：cipher ${cipher}`,
      };
    }

    // 爱快「服务器路由推送」官方默认是关闭的：不勾拿不到隧道 IP，也不接受推送的 DNS / 路由。
    function ikuaiRouteHint() {
      return {
        push_route: '必须勾选「服务器路由推送」（爱快默认关闭）',
        route: '「添加路由」至少填隧道网段',
      };
    }

    // 变更计划（后端 dry_run 返回的 plan）→ 预览文案。纯函数，node 单测共用。
    // 「会不会断线」只信 steps[].drops_sessions：预览与真正执行共用同一份计划，
    // 界面不再自己猜「改了端口大概要重启吧」。
    function planSummary(plan) {
      const labels = {
        reload: '在线同步', restart: '重启', start: '启动',
        stop: '停止', enable: '设为开机自启', disable: '取消开机自启',
      };
      const p = plan && typeof plan === 'object' ? plan : {};
      const steps = Array.isArray(p.steps) ? p.steps : [];
      const notes = Array.isArray(p.notes) ? p.notes : [];
      const files = Array.isArray(p.files) ? p.files : [];
      const lines = [];
      let drops = false;
      for (const s of steps) {
        if (!s || typeof s !== 'object' || !s.unit) continue;
        const action = labels[s.action] || String(s.action || '操作');
        let line = action + ' ' + s.unit;
        line += s.drops_sessions ? '（在线客户端会断开并需要重连）' : '（不影响现有连接）';
        if (s.note) line += '：' + s.note;
        lines.push(line);
        if (s.drops_sessions) drops = true;
      }
      const noteLines = notes.filter((n) => typeof n === 'string' && n);
      for (const n of noteLines) lines.push(n);
      return {
        drops,
        // 需要二次确认：会断线，或有不对应任何单元的影响（面板换端口等）。
        needsConfirm: drops || noteLines.length > 0,
        fileCount: files.length,
        lines,
        text: lines.join('；'),
      };
    }

    // 更新说明（Markdown 子集）→ 安全 HTML：先转义再套行内标记，链接只允许 http(s)。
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


export {
  SERVICE_NAME_MAP,
  SERVICE_ORDER,
  DEFAULT_SERVICE_PORTS,
  servicePort,
  esc,
  fmtBytes,
  fmtTime,
  safeInternalHref,
  rateToKbps,
  kbpsToMbpsText,
  rateUnitOptions,
  rateUnitLabel,
  serviceDescText,
  overviewVerdict,
  ENTRY_PATH_RE,
  validEntryPathInput,
  ikuaiMethodLabel,
  ikuaiCompat,
  IKUAII_CIPHER_CHOICES,
  ikuaiCipherInDropdown,
  ikuaiCipherHint,
  ikuaiRouteHint,
  planSummary,
  releaseNotesHTML,
};
