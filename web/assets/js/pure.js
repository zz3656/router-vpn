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
        const verify = adv.verify_client_cert === 'none' ? '仅账号密码' : '账号+客户端证书';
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
