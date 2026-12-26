// Node 单测：验证 web/assets/js/pure.js 里的纯函数（限速换算、协议摘要、概览结论、入口校验）。
// 运行：node dev/ui-unit-tests.mjs
import assert from 'node:assert/strict';
import * as ctx from '../web/assets/js/pure.js';

let passed = 0;
function check(name, fn) {
  try {
    fn();
    passed++;
  } catch (err) {
    console.error(`✗ ${name}`);
    throw err;
  }
}

// ---- 站内链接白名单 ----
check('safeInternalHref: 只放行站内 hash 路由与单斜杠路径', () => {
  assert.equal(ctx.safeInternalHref('#/users'), '#/users');
  assert.equal(ctx.safeInternalHref('/api/ca'), '/api/ca');
  assert.equal(ctx.safeInternalHref('  #/services  '), '#/services');
  for (const bad of [
    'javascript:alert(1)', 'JavaScript:alert(1)', 'data:text/html,x',
    'https://evil.example', '//evil.example', '/\\evil.example',
    '#/x\u0000y', '#/x\ny', '', null, undefined,
  ]) {
    assert.equal(ctx.safeInternalHref(bad), '', String(bad));
  }
});

// ---- 限速换算 ----
check('rateToKbps: Mbps / kbps / 0 / 非法输入', () => {
  assert.equal(ctx.rateToKbps(10, 'mbps'), 10000);
  assert.equal(ctx.rateToKbps('10', 'Mbps'), 10000);
  assert.equal(ctx.rateToKbps(10, 'kbps'), 10);
  assert.equal(ctx.rateToKbps('10.4', 'kbps'), 10);
  assert.equal(ctx.rateToKbps(1.234, 'mbps'), 1234);
  assert.equal(ctx.rateToKbps(0, 'mbps'), 0);
  assert.equal(ctx.rateToKbps(-5, 'mbps'), 0);
  assert.equal(ctx.rateToKbps('abc', 'mbps'), 0);
  assert.equal(ctx.rateToKbps(undefined, 'mbps'), 0);
});

check('kbpsToMbpsText: 显示换算与四舍五入', () => {
  assert.equal(ctx.kbpsToMbpsText(10000), '10');
  assert.equal(ctx.kbpsToMbpsText(5000), '5');
  assert.equal(ctx.kbpsToMbpsText(1500), '1.5');
  assert.equal(ctx.kbpsToMbpsText(1234), '1.23');
  assert.equal(ctx.kbpsToMbpsText(0), '0');
  assert.equal(ctx.kbpsToMbpsText(null), '0');
  assert.equal(ctx.kbpsToMbpsText(-100), '0');
  assert.equal(ctx.rateToKbps(ctx.kbpsToMbpsText(10000), 'mbps'), 10000);
});

check('rateUnitOptions / rateUnitLabel', () => {
  const mbps = ctx.rateUnitOptions('mbps');
  assert.match(mbps, /value="mbps" selected/);
  assert.match(mbps, /value="kbps"/);
  assert.doesNotMatch(mbps, /value="kbps" selected/);
  const kbps = ctx.rateUnitOptions('kbps');
  assert.match(kbps, /value="kbps" selected/);
  assert.equal(ctx.rateUnitLabel('kbps'), ' kbit/s');
  assert.equal(ctx.rateUnitLabel('mbps'), ' Mbps');
  assert.equal(ctx.rateUnitLabel(undefined), ' Mbps');
});

// ---- 默认端口 ----
check('servicePort: 读 status 字段，缺省回退 DEFAULT_SERVICE_PORTS', () => {
  assert.equal(ctx.servicePort('openvpn', { openvpn_port: 46209 }), 46209);
  assert.equal(ctx.servicePort('l2tp', { l2tp_port: 11701 }), 11701);
  assert.equal(ctx.servicePort('wireguard', { wireguard_port: 40830 }), 40830);
  assert.equal(ctx.servicePort('openvpn', {}), 1194);
  assert.equal(ctx.servicePort('l2tp', null), 1701);
  assert.equal(ctx.servicePort('wireguard', undefined), 51820);
  assert.equal(ctx.servicePort('openvpn', { openvpn_port: 0 }), 1194);
  assert.equal(ctx.servicePort('openvpn', { openvpn_port: 'abc' }), 1194);
  assert.equal(ctx.servicePort('unknown', {}), 0);
  assert.equal(JSON.stringify(Object.values(ctx.DEFAULT_SERVICE_PORTS).sort((a, b) => a - b)), '[1194,1701,51820]');
});

// ---- 协议摘要 ----
check('serviceDescText: OpenVPN 按端口与高级配置拼装', () => {
  const status = { openvpn_port: 46209, openvpn_advanced: { proto: 'udp', tls_mode: 'tls-auth', verify_client_cert: 'require' } };
  assert.equal(ctx.serviceDescText('openvpn', status), 'UDP 46209 · 账号+客户端证书 · tls-auth');
  assert.equal(ctx.serviceDescText('openvpn', { openvpn_port: 9443, openvpn_advanced: { proto: 'tcp', tls_mode: 'tls-crypt', verify_client_cert: 'none' } }),
    'TCP 9443 · 仅账号密码 · tls-crypt');
  assert.equal(ctx.serviceDescText('openvpn', { openvpn_advanced: { tls_mode: 'off' } }), 'UDP 1194 · 账号+客户端证书 · 无 TLS 静态密钥');
  assert.equal(ctx.serviceDescText('openvpn', null), 'UDP 1194 · 账号+客户端证书 · tls-auth');
  assert.equal(ctx.serviceDescText('openvpn', {}), 'UDP 1194 · 账号+客户端证书 · tls-auth');
});

check('serviceDescText: L2TP / WireGuard / 未知协议', () => {
  assert.equal(ctx.serviceDescText('l2tp', { l2tp_port: 11701 }), 'UDP 11701 + 500/4500 · IKEv1 · PSK + 账号');
  assert.equal(ctx.serviceDescText('l2tp', {}), 'UDP 1701 + 500/4500 · IKEv1 · PSK + 账号');
  assert.equal(ctx.serviceDescText('wireguard', { wireguard_port: 40830 }), 'UDP 40830 · 每人独立密钥和 IP');
  assert.equal(ctx.serviceDescText('wireguard', {}), 'UDP 51820 · 每人独立密钥和 IP');
  assert.equal(ctx.serviceDescText('pptp', {}), '');
});

// ---- 概览结论 ----
const running = (port = 1) => ({ state: 'running', active: true, port });
check('overviewVerdict: 启用协议全部运行', () => {
  const status = {
    enabled_services: { openvpn: true, l2tp: true, wireguard: true },
    services: { openvpn: running(), l2tp: running(), wireguard: running() },
  };
  const v = ctx.overviewVerdict(status);
  assert.equal(v.healthy, true);
  assert.deepEqual([...v.keys], ['openvpn', 'l2tp', 'wireguard']);
  assert.equal(v.verdict, '运行中 · OpenVPN、L2TP / IPsec、WireGuard');
});

check('overviewVerdict: 只列启用协议，未启用不算异常', () => {
  const status = {
    enabled_services: { openvpn: true, l2tp: false, wireguard: true },
    services: { openvpn: running(), l2tp: { state: 'stopped', active: false }, wireguard: running() },
  };
  const v = ctx.overviewVerdict(status);
  assert.equal(v.healthy, true);
  assert.deepEqual([...v.keys], ['openvpn', 'wireguard']);
  assert.equal(v.verdict, '运行中 · OpenVPN、WireGuard');
});

check('overviewVerdict: 未启用但实际运行的服务也纳入', () => {
  const status = {
    enabled_services: { openvpn: true, l2tp: false, wireguard: true },
    services: { openvpn: running(), l2tp: running(), wireguard: running() },
  };
  const v = ctx.overviewVerdict(status);
  assert.equal(v.healthy, true);
  assert.deepEqual([...v.keys], ['openvpn', 'l2tp', 'wireguard']);
});

check('overviewVerdict: 有启用协议失败/停止', () => {
  const failed = ctx.overviewVerdict({
    enabled_services: { openvpn: true, l2tp: true, wireguard: true },
    services: { openvpn: running(), l2tp: { state: 'failed', failed: true }, wireguard: running() },
  });
  assert.equal(failed.healthy, false);
  assert.equal(failed.verdict, '部分服务异常：L2TP / IPsec');

  const stopped = ctx.overviewVerdict({
    enabled_services: { openvpn: true, l2tp: true, wireguard: true },
    services: { openvpn: running(), l2tp: { state: 'stopped' }, wireguard: running() },
  });
  assert.equal(stopped.healthy, false);
  assert.equal(stopped.verdict, '未运行：L2TP / IPsec');
});

check('overviewVerdict: 兼容旧 state（无 enabled_services）与全部停用', () => {
  const legacy = ctx.overviewVerdict({
    services: { openvpn: { active: true }, l2tp: { active: true }, wireguard: { active: true } },
  });
  assert.equal(legacy.healthy, true);
  assert.equal(legacy.verdict, '运行中 · OpenVPN、L2TP / IPsec、WireGuard');
  assert.equal(ctx.overviewVerdict(null).verdict, '未运行：OpenVPN、L2TP / IPsec、WireGuard');

  const none = ctx.overviewVerdict({ enabled_services: { openvpn: false, l2tp: false, wireguard: false } });
  assert.equal(none.healthy, false);
  assert.deepEqual([...none.keys], []);
  assert.equal(none.verdict, '未启用任何服务');
});

// ---- 安全入口校验 ----
check('validEntryPathInput', () => {
  assert.equal(ctx.validEntryPathInput('abc123'), true);
  assert.equal(ctx.validEntryPathInput('  ABC123 '), true);
  assert.equal(ctx.validEntryPathInput('a1b2c3d4e5f6'), true);
  assert.equal(ctx.validEntryPathInput('abc'), false);
  assert.equal(ctx.validEntryPathInput('abcdefghijklmnopqrstuvwxyz0123456'), false);
  assert.equal(ctx.validEntryPathInput('has space'), false);
  assert.equal(ctx.validEntryPathInput('api/v1'), false);
  assert.equal(ctx.validEntryPathInput(''), false);
  assert.equal(ctx.validEntryPathInput(null), false);
});

// ---- 爱快 OpenVPN 兼容判定 ----
check('ikuaiMethodLabel', () => {
  assert.equal(ctx.ikuaiMethodLabel('tls-crypt'), '静态密钥(tls-crypt)');
  assert.equal(ctx.ikuaiMethodLabel('tls-auth'), '静态密钥(tls-auth)');
  assert.equal(ctx.ikuaiMethodLabel('off'), '账号认证');
  assert.equal(ctx.ikuaiMethodLabel(undefined), '静态密钥(tls-auth)');
});

check('ikuaiCompat: 兼容矩阵与后端 ikuaiCompatOf 一致', () => {
  const ok = ctx.ikuaiCompat({ tls_mode: 'tls-crypt', auth_mode: 'cert-only' }, true);
  assert.equal(ok.level, 'ok');
  assert.equal(ok.method, '静态密钥(tls-crypt)');
  assert.equal(ok.static_key, true);
  assert.equal(ok.needs_credentials, false);
  assert.deepEqual([...ok.required_fields], ['CA 证书', '客户端证书', '客户端私钥', '静态密钥']);
  assert.match(ok.badge, /无账号密码/);

  const weak = ctx.ikuaiCompat({ tls_mode: 'tls-auth', auth_mode: 'cert-only' }, true);
  assert.equal(weak.level, 'warn');
  assert.match(weak.badge, /防封较弱/);

  const bad = ctx.ikuaiCompat({ tls_mode: 'tls-crypt', auth_mode: 'user-pass' }, true);
  assert.equal(bad.level, 'error');
  assert.match(bad.badge, /连不上/);
  assert.match(bad.detail, /仅客户端证书/);

  const plain = ctx.ikuaiCompat({ tls_mode: 'off', auth_mode: 'user-pass', verify_client_cert: 'none' }, true);
  assert.equal(plain.level, 'warn');
  assert.equal(plain.method, '账号认证');
  assert.equal(plain.needs_credentials, true);
  assert.deepEqual([...plain.required_fields], ['CA 证书', '用户名', '密码']);

  const pending = ctx.ikuaiCompat({ tls_mode: 'off', auth_mode: 'user-pass', verify_client_cert: 'require' }, true);
  assert.equal(pending.level, 'warn');
  assert.match(pending.title, /待实测/);
  assert.deepEqual([...pending.required_fields], ['CA 证书', '用户名', '密码', '客户端证书', '客户端私钥']);

  const offCertOnly = ctx.ikuaiCompat({ tls_mode: 'off', auth_mode: 'cert-only' }, true);
  assert.equal(offCertOnly.level, 'warn');
  assert.match(offCertOnly.title, /待实测/);
});

check('ikuaiCompat: 缺省 / 非法输入回退到默认（tls-auth + 账号密码 = 连不上）', () => {
  for (const adv of [undefined, null, {}, { tls_mode: 'bogus', auth_mode: 'bogus' }]) {
    const c = ctx.ikuaiCompat(adv, true);
    assert.equal(c.tls_mode, 'tls-auth');
    assert.equal(c.auth_mode, 'user-pass');
    assert.equal(c.verify_client_cert, 'require');
    assert.equal(c.level, 'error');
  }
});

check('ikuaiCompat: cert-only 强制证书校验；LZO 透传', () => {
  const c = ctx.ikuaiCompat({ tls_mode: 'tls-crypt', auth_mode: 'cert-only', verify_client_cert: 'none' }, false);
  assert.equal(c.verify_client_cert, 'require');
  assert.equal(c.lzo, false);
  assert.equal(ctx.ikuaiCompat({ tls_mode: 'tls-crypt', auth_mode: 'cert-only' }, true).lzo, true);
});

check('ikuaiCipherHint / ikuaiRouteHint：下拉实测含 AES-256-GCM → 直接选；没见过的算法 → 附加配置兜底', () => {
  const ok = ctx.ikuaiCipherHint({ data_ciphers: ['AES-256-GCM', 'AES-128-GCM'] });
  assert.equal(ok.cipher, 'AES-256-GCM');
  assert.equal(ok.in_dropdown, true);
  assert.match(ok.dropdown, /下拉直接选 AES-256-GCM/);
  assert.match(ok.note, /老算法/);
  assert.match(ok.note, /none/);
  assert.match(ok.extra_config, /一般不用填/);

  // 截图里出现过的算法都算「下拉里有」（大小写 / 空格不敏感）。
  for (const c of ['aes-256-cbc', ' AES-128-CBC ', 'AES-192-CFB8', 'SEED-OFB', 'none', 'CAST5-CBC']) {
    assert.equal(ctx.ikuaiCipherInDropdown(c), true, c);
  }
  // 截图里没见过的算法不能假设下拉里有。
  for (const c of ['AES-128-GCM', 'CHACHA20-POLY1305', '', 'BOGUS']) {
    assert.equal(ctx.ikuaiCipherInDropdown(c), false, c);
  }
  const miss = ctx.ikuaiCipherHint({ data_ciphers: ['AES-128-GCM'] });
  assert.equal(miss.in_dropdown, false);
  assert.match(miss.dropdown, /没看到/);
  assert.match(miss.note, /附加配置/);
  assert.match(miss.extra_config, /cipher AES-128-GCM/);
  // 缺省 / 非法输入回退到 AES-256-GCM，不产生空算法名。
  for (const adv of [undefined, null, {}, { data_ciphers: [] }, { data_ciphers: 'x' }]) {
    assert.equal(ctx.ikuaiCipherHint(adv).cipher, 'AES-256-GCM');
  }
  const r = ctx.ikuaiRouteHint();
  assert.match(r.push_route, /必须勾选/);
  assert.match(r.push_route, /默认关闭/);
  assert.match(r.route, /隧道网段/);
});

check('planSummary: 断线判断只信 drops_sessions，notes 也触发确认', () => {
  const p = ctx.planSummary({
    files: ['/opt/router-vpn/nat.sh', '/etc/router-vpn/openvpn/server.conf'],
    steps: [
      { unit: 'router-vpn-nat.service', action: 'restart', best_effort: true, note: '重载 NAT 与防火墙规则' },
      { unit: 'router-vpn-openvpn.service', action: 'restart', drops_sessions: true, note: 'OpenVPN 客户端会断开并自动重连' },
    ],
  });
  assert.equal(p.drops, true);
  assert.equal(p.needsConfirm, true);
  assert.equal(p.fileCount, 2);
  assert.equal(p.lines.length, 2);
  assert.match(p.text, /重启 router-vpn-openvpn\.service（在线客户端会断开并需要重连）：OpenVPN 客户端会断开并自动重连/);
  assert.match(p.text, /重启 router-vpn-nat\.service（不影响现有连接）/);

  const quiet = ctx.planSummary({ files: [], steps: [{ unit: 'router-vpn-nat.service', action: 'restart', best_effort: true }] });
  assert.equal(quiet.drops, false);
  assert.equal(quiet.needsConfirm, false);

  const panelNote = ctx.planSummary({ steps: [], notes: ['面板将在新端口 28472 上重启，当前页面会断开'] });
  assert.equal(panelNote.drops, false);
  assert.equal(panelNote.needsConfirm, true);
  assert.match(panelNote.text, /28472/);

  const wgPool = ctx.planSummary({ files: ['/etc/wireguard/wg0.conf'], steps: [{ unit: 'router-vpn-nat.service', action: 'restart', best_effort: true }], notes: [] });
  assert.equal(wgPool.drops, false, '只改 WireGuard 地址池不应报断线');

  for (const bad of [undefined, null, {}, { steps: 'x', notes: 3, files: {} }]) {
    const s = ctx.planSummary(bad);
    assert.equal(s.drops, false);
    assert.equal(s.needsConfirm, false);
    assert.equal(s.fileCount, 0);
    assert.equal(s.text, '');
  }
});

// ---- 通用格式化（esc / fmtBytes / fmtTime / releaseNotesHTML）----
check('esc: 特殊字符转义与空值', () => {
  assert.equal(ctx.esc(null), '');
  assert.equal(ctx.esc(undefined), '');
  assert.equal(ctx.esc(0), '0');
  assert.equal(ctx.esc(false), 'false');
  assert.equal(ctx.esc('router-vpn 面板'), 'router-vpn 面板');
  assert.equal(ctx.esc(`& < > " '`), '&amp; &lt; &gt; &quot; &#39;');
  assert.equal(ctx.esc('<script>alert("x")</script>'), '&lt;script&gt;alert(&quot;x&quot;)&lt;/script&gt;');
  // 已转义文本再次转义必须保留 & 实体，不能原样输出。
  assert.equal(ctx.esc('&amp;'), '&amp;amp;');
});

check('fmtBytes: 各量级与非法输入', () => {
  assert.equal(ctx.fmtBytes(0), '0 B');
  assert.equal(ctx.fmtBytes(512), '512 B');
  assert.equal(ctx.fmtBytes(1023), '1023 B');
  assert.equal(ctx.fmtBytes(1024), '1.0 KB');
  assert.equal(ctx.fmtBytes(1536), '1.5 KB');
  assert.equal(ctx.fmtBytes(1024 * 1024), '1.0 MB');
  assert.equal(ctx.fmtBytes(1.5 * 1024 * 1024), '1.5 MB');
  assert.equal(ctx.fmtBytes(1024 * 1024 * 1024), '1.00 GB');
  assert.equal(ctx.fmtBytes(2.5 * 1024 * 1024 * 1024), '2.50 GB');
  for (const bad of [null, undefined, '', 'abc', NaN]) {
    assert.equal(ctx.fmtBytes(bad), '0 B', String(bad));
  }
});

check('fmtTime: 空值/无效日期/正常格式', () => {
  for (const empty of ['', null, undefined, 0]) {
    assert.equal(ctx.fmtTime(empty), '—', String(empty));
  }
  assert.equal(ctx.fmtTime('not-a-date'), '—');
  assert.equal(ctx.fmtTime({}), '—');
  const text = ctx.fmtTime('2026-01-02T03:04:05Z');
  assert.match(text, /^\d{2}\/\d{2} \d{2}:\d{2}$/);
  assert.equal(ctx.fmtTime(new Date('2026-01-02T03:04:05Z')), text);
  assert.equal(ctx.fmtTime(Date.parse('2026-01-02T03:04:05Z')), text);
});

check('releaseNotesHTML: 空说明与标题/列表/行内标记', () => {
  const empty = '<p class="subtle">该版本没有填写更新说明。</p>';
  for (const v of ['', null, undefined, '   \n\t  ']) {
    assert.equal(ctx.releaseNotesHTML(v), empty);
  }
  assert.equal(
    ctx.releaseNotesHTML('# v1.2.0\r\n\r\n修复 `超时` 与 **断线**\r\n- 优化 [文档](https://example.com/a?b=1)\r\n- 第二项\r\n* 第三项\r\n尾段'),
    '<h4>v1.2.0</h4>'
    + '<p>修复 <code>超时</code> 与 <strong>断线</strong></p>'
    + '<ul><li>优化 <a href="https://example.com/a?b=1" target="_blank" rel="noopener noreferrer">文档</a></li><li>第二项</li><li>第三项</li></ul>'
    + '<p>尾段</p>'
  );
  // 空行关闭列表，新列表重新开 <ul>。
  assert.equal(ctx.releaseNotesHTML('- a\n\n- b'), '<ul><li>a</li></ul><ul><li>b</li></ul>');
});

check('releaseNotesHTML: HTML 注入与非 http(s) 链接不外泄', () => {
  assert.equal(
    ctx.releaseNotesHTML('<script>alert(1)</script>'),
    '<p>&lt;script&gt;alert(1)&lt;/script&gt;</p>'
  );
  assert.equal(
    ctx.releaseNotesHTML('- <img src=x onerror=alert(1)>'),
    '<ul><li>&lt;img src=x onerror=alert(1)&gt;</li></ul>'
  );
  assert.equal(
    ctx.releaseNotesHTML('**<b>x</b>**'),
    '<p><strong>&lt;b&gt;x&lt;/b&gt;</strong></p>'
  );
  // 只有 http/https 链接才会生成 <a>，javascript: 等保持转义后的纯文本。
  const jsLink = ctx.releaseNotesHTML('[点我](javascript:alert(1))');
  assert.doesNotMatch(jsLink, /<a /);
  assert.match(jsLink, /\[点我\]\(javascript:alert\(1\)\)/);
  const evil = ctx.releaseNotesHTML('[x](https://example.com/"><img src=x>)');
  assert.doesNotMatch(evil, /<img/);
  assert.match(evil, /&lt;img src=x&gt;/);
});

console.log(`✓ pure.js 纯函数单测通过（${passed} 组）`);
