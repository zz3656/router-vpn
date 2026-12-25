// Node 单测：验证 web/assets/js/pure.js 里的纯函数（限速换算、协议摘要、概览结论、入口校验）。
// 运行：node dev/ui-unit-tests.mjs
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import vm from 'node:vm';
import { fileURLToPath } from 'node:url';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const code = fs.readFileSync(path.join(root, 'web/assets/js/pure.js'), 'utf8');
const ctx = vm.createContext({});
vm.runInContext(code, ctx, { filename: 'pure.js' });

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
  assert.equal(vm.runInContext('JSON.stringify(Object.values(DEFAULT_SERVICE_PORTS).sort((a, b) => a - b))', ctx), '[1194,1701,51820]');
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

console.log(`✓ pure.js 纯函数单测通过（${passed} 组）`);
