(() => {
  S.user = 'admin';
  S.csrf = 'x';
  S.status = {
    public_host: '203.0.113.10', openvpn_port: 8443, l2tp_port: 28471,
    wireguard_port: 51820, panel_port: 8080, dns: ['223.5.5.5', '119.29.29.29'],
    openvpn_lzo: true, wg_server_public_key: 'Kq8v2mN4xP9cR7tL1wZ6yB3dF5hJ0sA2uE4gI6oM8nQ=',
    openvpn_ca: '-----BEGIN CERTIFICATE-----\nMIIB...demo...\n-----END CERTIFICATE-----',
    totp_enabled: false,
    services: {
      openvpn: { active: true, enabled: true, port: 8443, state: 'running', protocol: 'udp', unit: 'router-vpn-openvpn.service', pool_start: '10.8.0.2', pool_end: '10.8.0.253', pool_total: 252, pool_used: 1, pool_free: 251, pool_percent: 0.4, pool_scope: 'online' },
      l2tp: { active: true, enabled: true, port: 28471, state: 'running', protocol: 'udp', unit: 'strongswan-starter.service + xl2tpd.service', pool_start: '10.77.0.2', pool_end: '10.77.0.254', pool_total: 253, pool_used: 1, pool_free: 252, pool_percent: 0.4, pool_scope: 'online' },
      wireguard: { active: true, enabled: true, port: 51820, state: 'running', protocol: 'udp', unit: 'wg-quick@wg0.service', pool_start: '10.66.0.2', pool_end: '10.66.0.254', pool_total: 253, pool_used: 2, pool_free: 251, pool_percent: 0.8, pool_scope: 'allocated' }
    }
  };
  // 与 /api/users 的脱敏 DTO 同形：没有 password / l2tp_psk / 私钥，只有
  // has_l2tp_psk 这个布尔标记。凭据走 GET /api/users/{name}/credentials。
  S.users = [
    { username: 'zhangsan', enabled: true, note: '张先生 · 办公室备份线路', allowed_services: ['openvpn', 'l2tp', 'wireguard'], max_sessions: 2, l2tp_address: '10.77.0.2', wg_address: '10.66.0.2', has_l2tp_psk: true, quota_bytes: 107374182400, billing_rule_id: 'r1' },
    { username: 'lisi', enabled: true, note: '李四 · 家庭路由器', allowed_services: ['openvpn', 'l2tp'], max_sessions: 1, l2tp_address: '10.77.0.3', wg_address: '', has_l2tp_psk: true, quota_bytes: 53687091200, billing_rule_id: 'r2' },
    { username: 'wangwu', enabled: false, disabled_reason: 'quota', note: '王五 · 测试账号', allowed_services: ['openvpn'], max_sessions: 1, l2tp_address: '10.77.0.4', wg_address: '', has_l2tp_psk: false, quota_bytes: 10737418240, billing_rule_id: 'r3' },
    { username: 'devops', enabled: true, note: '运维专用 · 不限量', allowed_services: ['openvpn', 'l2tp', 'wireguard'], max_sessions: 5, l2tp_address: '10.77.0.5', wg_address: '10.66.0.3', has_l2tp_psk: true, quota_bytes: 0, billing_rule_id: '' }
  ];
  const now = Math.floor(Date.now() / 1000);
  S.sessions = [
    { online: true, protocol: 'openvpn', username: 'zhangsan', tunnel_ip: '10.8.0.2', remote_ip: '112.20.102.146', remote_port: 18239, since: new Date((now - 3720) * 1000).toISOString(), online_seconds: 3720, rx_rate: 184320, tx_rate: 65280, bytes_rx: 734003200, bytes_tx: 241172480, period_rx_bytes: 816043786, period_tx_bytes: 310378496, quota_bytes: 107374182400, client_id: 'c1', interface: 'openvpn' },
    { online: true, protocol: 'l2tp', username: 'lisi', tunnel_ip: '10.77.0.3', remote_ip: '222.142.101.108', remote_port: 0, since: new Date((now - 1260) * 1000).toISOString(), online_seconds: 1260, rx_rate: 20480, tx_rate: 8192, bytes_rx: 18874368, bytes_tx: 8388608, period_rx_bytes: 62914560, period_tx_bytes: 20971520, quota_bytes: 53687091200, interface: 'ppp0' },
    { online: true, protocol: 'wireguard', username: 'devops', tunnel_ip: '10.66.0.3', remote_ip: '58.33.76.201', remote_port: 51820, since: new Date((now - 540) * 1000).toISOString(), online_seconds: 540, rx_rate: 4096, tx_rate: 2048, bytes_rx: 2621440, bytes_tx: 1048576, period_rx_bytes: 15728640, period_tx_bytes: 6291456, quota_bytes: 0 }
  ];
  S.usage = {
    zhangsan: { total_bytes: 1126422262, quota_bytes: 107374182400, rx_bytes: 816043786, tx_bytes: 310378496, cycle_mode: 'month', period_start: new Date((now - 12 * 86400) * 1000).toISOString(), period_end: new Date((now + 18 * 86400) * 1000).toISOString(), upload_kbps: 0, download_kbps: 0, price_per_gb_cents: 100, balance_cents: 0, billing_rule_id: 'r1' },
    lisi: { total_bytes: 83886080, quota_bytes: 53687091200, rx_bytes: 62914560, tx_bytes: 20971520, cycle_mode: 'month', period_start: new Date((now - 5 * 86400) * 1000).toISOString(), period_end: new Date((now + 25 * 86400) * 1000).toISOString(), upload_kbps: 2560, download_kbps: 10240, price_per_gb_cents: 100, balance_cents: 0, billing_rule_id: 'r2' },
    wangwu: { total_bytes: 10737418240, quota_bytes: 10737418240, rx_bytes: 6442450944, tx_bytes: 4294967296, cycle_mode: 'none', upload_kbps: 1024, download_kbps: 2048, price_per_gb_cents: 120, balance_cents: 0, billing_rule_id: 'r3' },
    devops: { total_bytes: 18874368, quota_bytes: 0, rx_bytes: 15728640, tx_bytes: 3145728, cycle_mode: 'month', period_start: new Date((now - 2 * 86400) * 1000).toISOString(), period_end: new Date((now + 28 * 86400) * 1000).toISOString(), upload_kbps: 0, download_kbps: 0, price_per_gb_cents: 0, balance_cents: 0, billing_rule_id: '' }
  };
  S.billingRules = [
    { id: 'r1', name: '标准 100G / 月', description: '适合普通办公与备份线路', cycle_mode: 'month', cycle_days: 30, quota_bytes: 107374182400, upload_kbps: 0, download_kbps: 0, price_per_gb_cents: 100 },
    { id: 'r2', name: '家庭 50G / 月', description: '带上下行限速', cycle_mode: 'month', cycle_days: 30, quota_bytes: 53687091200, upload_kbps: 2560, download_kbps: 10240, price_per_gb_cents: 100 },
    { id: 'r3', name: '测试流量包 10G', description: '不限时间，用完为止', cycle_mode: 'none', quota_bytes: 10737418240, upload_kbps: 1024, download_kbps: 2048, price_per_gb_cents: 120 }
  ];
  S.events = [
    { time: new Date((now - 300) * 1000).toISOString(), level: 'info', category: 'client', message: 'OpenVPN 客户端上线：zhangsan', details: 'protocol=openvpn user=zhangsan tunnel=10.8.0.2 remote=112.20.102.146' },
    { time: new Date((now - 500) * 1000).toISOString(), level: 'warn', category: 'billing', message: '用户 wangwu 达到流量配额，已自动停用', details: 'quota_bytes=10737418240 total_bytes=10737418240' },
    { time: new Date((now - 900) * 1000).toISOString(), level: 'info', category: 'auth', message: '管理员登录 | user=admin', details: 'remote=172.16.254.250' },
    { time: new Date((now - 1260) * 1000).toISOString(), level: 'info', category: 'client', message: 'L2TP 客户端上线：lisi', details: 'interface=ppp0 tunnel=10.77.0.3' },
    { time: new Date((now - 1800) * 1000).toISOString(), level: 'info', category: 'settings', message: '更新全局设置：OpenVPN 端口=8443，L2TP 端口=28471', details: 'panel_port=8080' },
    { time: new Date((now - 3600) * 1000).toISOString(), level: 'info', category: 'service', message: '服务 L2TP 重启完成', details: 'service=l2tp' }
  ];
  S.problems = [];
  S.update = {
    current_version: '1.1.1',
    latest_version: '1.2.0',
    latest_tag: 'v1.2.0',
    release_notes: '## 新增功能\n- 面板支持自动检查并一键更新版本\n- 安装脚本自动识别公网 IP 与面板端口\n## 修复 Bug\n- 改进 L2TP 会话稳定性与日志记录',
    release_url: 'https://github.com/zz3656/router-vpn/releases/tag/v1.2.0',
    published_at: '2026-12-23T00:00:00Z',
    checked_at: new Date((now - 1800) * 1000).toISOString(),
    next_check_at: new Date((now + 6 * 3600) * 1000).toISOString(),
    update_available: true,
    update_ignored: false,
    ignored_version: ''
  };
  S.loading = false;
})()
