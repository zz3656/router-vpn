#!/usr/bin/env node
// Full-site visual audit: renders every page, drawer, wizard and dialog with the
// demo fixture, writes screenshots to dev/ui-actual/audit-*.png and a metrics
// report to dev/ui-actual/audit-report.json (button heights, field widths, ...).
// Requires Chrome + a running panel (same environment as dev/ui-regression.mjs).
// Usage: UI_BASE_URL=http://127.0.0.1:18091/ node dev/ui-audit.mjs
// Optional: UI_AUDIT_FILTER=<regex on case name>

import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import net from 'node:net';
import { spawn } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import { installModuleBridge } from './ui-modules.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));
const baseUrl = process.env.UI_BASE_URL || 'http://127.0.0.1:8080/';
const outDir = path.join(here, 'ui-actual');
const fixture = fs.readFileSync(path.join(here, 'ui-fixture.js'), 'utf8');
const wgQrFixture = 'data:image/svg+xml;base64,' + fs.readFileSync(path.join(here, 'ui-fixtures', 'wireguard-qr.svg')).toString('base64');
const fixedNow = 1766456400000;
const fixedNowSec = Math.floor(fixedNow / 1000);
const filter = process.env.UI_AUDIT_FILTER ? new RegExp(process.env.UI_AUDIT_FILTER) : null;

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

function freePort() {
  return new Promise((resolve, reject) => {
    const srv = net.createServer();
    srv.on('error', reject);
    srv.listen(0, '127.0.0.1', () => {
      const port = srv.address().port;
      srv.close(() => resolve(port));
    });
  });
}

async function jsonRequest(url, method = 'GET') {
  const res = await fetch(url, { method });
  if (!res.ok) throw new Error(`${method} ${url} -> ${res.status}`);
  return res.json();
}

class CDP {
  constructor(wsUrl, errors) {
    this.ws = new WebSocket(wsUrl);
    this.seq = 1;
    this.pending = new Map();
    this.errors = errors;
    this.ready = new Promise((resolve, reject) => {
      this.ws.onopen = () => resolve();
      this.ws.onerror = () => reject(new Error('CDP websocket error'));
    });
    this.ws.onmessage = (ev) => {
      const msg = JSON.parse(ev.data);
      if (msg.method === 'Runtime.exceptionThrown') {
        const d = msg.params.exceptionDetails;
        this.errors.push('exception: ' + ((d.exception && d.exception.description) || d.text || 'unknown'));
        return;
      }
      if (msg.method === 'Runtime.consoleAPICalled' && msg.params.type === 'error') {
        this.errors.push('console.error: ' + msg.params.args.map((a) => a.value ?? a.description ?? '').join(' ').slice(0, 200));
        return;
      }
      if (!msg.id) return;
      const pending = this.pending.get(msg.id);
      if (!pending) return;
      this.pending.delete(msg.id);
      if (msg.error) pending.reject(new Error(msg.error.message));
      else pending.resolve(msg.result);
    };
  }
  send(method, params = {}) {
    const id = this.seq++;
    return new Promise((resolve, reject) => {
      this.pending.set(id, { resolve, reject });
      this.ws.send(JSON.stringify({ id, method, params }));
    });
  }
  async eval(expression) {
    const result = await this.send('Runtime.evaluate', { expression, awaitPromise: true, returnByValue: true });
    if (result.exceptionDetails) {
      throw new Error((result.exceptionDetails.exception && result.exceptionDetails.exception.description) || result.exceptionDetails.text || 'evaluation failed');
    }
    return result.result ? result.result.value : undefined;
  }
}

function mockSystem() {
  const history = [];
  for (let i = 0; i < 60; i++) {
    history.push({
      time: fixedNowSec - (59 - i) * 2,
      cpu_percent: 18 + (i % 9), mem_percent: 42 + (i % 4) * 0.5, swap_percent: 2.5,
      disk_percent: 37.2, tcp_connections: 88 + (i % 5), udp_connections: 14 + (i % 3),
      interfaces: { eth0: { rx_bps: 120000 + i * 800, tx_bps: 45000 + i * 300 } }
    });
  }
  return {
    time: fixedNowSec, hostname: 'vps-test', uptime_seconds: 421000, load: [0.31, 0.24, 0.18],
    cpu_cores: 2, cpu_percent: 24.5, mem_total: 1017118720, mem_used: 431227904, mem_percent: 42.4,
    swap_total: 0, swap_used: 0, swap_percent: 0, disk_total: 12884901888, disk_used: 4792193024,
    disk_percent: 37.2, tcp_connections: 91, udp_connections: 16, panel_uptime_seconds: 38400,
    panel_memory_bytes: 48234496, goroutines: 41, ipv4: ['203.0.113.10'], ipv6: [],
    interfaces: [{
      name: 'eth0', role: 'WAN', state: 'up', up: true, ipv4: ['203.0.113.10/24'],
      mac: '52:54:00:12:34:56', speed_mbps: 1000, rx_bps: 168000, tx_bps: 63000,
      rx_bytes: 734003200, tx_bytes: 241172480
    }],
    history
  };
}
const system = mockSystem();

const cases = [];
const add = (o) => cases.push(o);
const M = { width: 390, height: 844, mobile: true, theme: 'light' };

// ---- desktop dark: every page + scrolled segments ----
for (const page of ['overview', 'users', 'billing', 'services', 'connections', 'logs']) {
  add({ name: `d-dark-${page}`, page, theme: 'dark' });
}
add({ name: 'd-dark-overview-tail', page: 'overview', theme: 'dark', scrollSel: '.host-sections' });
add({ name: 'd-dark-services-tail', page: 'services', theme: 'dark', scrollSel: '.service-card:nth-of-type(3)' });
add({ name: 'd-dark-users-tail', page: 'users', theme: 'dark', scrollSel: '.section-fold' });
add({ name: 'd-dark-connections-tail', page: 'connections', theme: 'dark', scrollSel: '.section-fold' });
for (let i = 0; i < 5; i++) {
  add({ name: `d-dark-settings-${i + 1}`, page: 'settings', theme: 'dark', sec: i, entry: true, totp: true });
}
// ---- desktop light / ultra ----
for (const page of ['overview', 'users', 'billing', 'services', 'connections', 'logs']) {
  add({ name: `d-light-${page}`, page, theme: 'light' });
}
add({ name: 'd-light-settings-1', page: 'settings', theme: 'light', sec: 0, entry: true, totp: true });
add({ name: 'd-light-settings-2', page: 'settings', theme: 'light', sec: 1, entry: true, totp: true });
add({ name: 'd-light-settings-5', page: 'settings', theme: 'light', sec: 4, entry: true, totp: true });
add({ name: 'd-light-settings-update-ignored', page: 'settings', theme: 'light', sec: 2, entry: true, totp: true, updateIgnored: true });
add({ name: 'd-ultra-settings-2', page: 'settings', theme: 'ultra', sec: 1, entry: true, totp: true });
// ---- mobile light: pages + settings segments ----
for (const page of ['overview', 'users', 'billing', 'services', 'connections', 'logs']) {
  add({ name: `m-light-${page}`, ...M, page });
}
for (const i of [0, 1, 2, 4]) {
  add({ name: `m-light-settings-${i + 1}`, ...M, page: 'settings', sec: i, entry: true, totp: true });
}
// ---- drawers (desktop dark) ----
add({ name: 'd-dark-user-detail-access', page: 'users', theme: 'dark', drawer: 'user-detail' });
add({ name: 'd-dark-user-detail-billing', page: 'users', theme: 'dark', drawer: 'user-detail', tab: 'billing' });
add({ name: 'd-dark-user-detail-billing-tail', page: 'users', theme: 'dark', drawer: 'user-detail', tab: 'billing', drawerBottom: true });
add({ name: 'd-dark-user-detail-credentials', page: 'users', theme: 'dark', drawer: 'user-detail', tab: 'credentials' });
add({ name: 'd-dark-user-detail-credentials-mid', page: 'users', theme: 'dark', drawer: 'user-detail', tab: 'credentials', drawerScroll: 620 });
add({ name: 'd-dark-user-detail-credentials-tail', page: 'users', theme: 'dark', drawer: 'user-detail', tab: 'credentials', drawerBottom: true });
for (const step of [1, 2, 3]) add({ name: `d-dark-user-add-step${step}`, page: 'users', theme: 'dark', drawer: 'user-add', wizardStep: step });
add({ name: 'd-dark-rule-edit', page: 'billing', theme: 'dark', drawer: 'rule-edit' });
for (const step of [1, 2, 3]) add({ name: `d-dark-rule-add-step${step}`, page: 'billing', theme: 'dark', drawer: 'rule-add', ruleStep: step });
for (const svc of ['openvpn', 'l2tp', 'wireguard']) {
  add({ name: `d-dark-advanced-${svc}`, page: 'services', theme: 'dark', drawer: 'advanced', service: svc });
  add({ name: `d-dark-advanced-${svc}-bottom`, page: 'services', theme: 'dark', drawer: 'advanced', service: svc, drawerBottom: true });
}
// ---- dialogs (desktop dark) ----
for (const d of ['auth-copy', 'password', 'username', 'wg-qr', 'wg-config', 'totp-setup', 'totp-disable', 'login-token-password', 'login-token-result', 'confirm', 'command', 'history', 'backup-import']) {
  add({ name: `d-dark-dialog-${d}`, page: 'overview', theme: 'dark', dialog: d });
}
add({ name: 'd-light-dialog-auth-copy', page: 'overview', theme: 'light', dialog: 'auth-copy' });
add({ name: 'd-light-dialog-wg-qr', page: 'overview', theme: 'light', dialog: 'wg-qr' });
add({ name: 'd-light-dialog-wg-config', page: 'overview', theme: 'light', dialog: 'wg-config' });
add({ name: 'd-light-dialog-login-token-result', page: 'overview', theme: 'light', dialog: 'login-token-result' });
// ---- login / setup ----
add({ name: 'd-dark-login', kind: 'login', theme: 'dark' });
add({ name: 'd-dark-login-totp', kind: 'login', theme: 'dark', loginTotp: true });
add({ name: 'd-dark-login-token', kind: 'login', theme: 'dark', loginToken: true });
add({ name: 'd-light-login', kind: 'login', theme: 'light' });
add({ name: 'd-light-login-token', kind: 'login', theme: 'light', loginToken: true });
add({ name: 'm-light-login-token', kind: 'login', ...M, loginToken: true });
for (const step of [1, 2, 3, 4]) add({ name: `d-dark-setup-${step}`, kind: 'setup', theme: 'dark', setupStep: step });
add({ name: 'd-light-setup-1', kind: 'setup', theme: 'light', setupStep: 1 });
add({ name: 'm-light-setup-1', kind: 'setup', ...M, setupStep: 1 });
add({ name: 'm-light-setup-2', kind: 'setup', ...M, setupStep: 2 });
// ---- mobile drawers / dialogs ----
add({ name: 'm-light-user-detail', ...M, page: 'users', drawer: 'user-detail' });
add({ name: 'm-light-user-detail-billing', ...M, page: 'users', drawer: 'user-detail', tab: 'billing' });
add({ name: 'm-light-user-detail-credentials-tail', ...M, page: 'users', drawer: 'user-detail', tab: 'credentials', drawerBottom: true });
for (const step of [1, 2, 3]) add({ name: `m-light-user-add-step${step}`, ...M, page: 'users', drawer: 'user-add', wizardStep: step });
add({ name: 'm-light-rule-edit', ...M, page: 'billing', drawer: 'rule-edit' });
add({ name: 'm-light-rule-add-step2', ...M, page: 'billing', drawer: 'rule-add', ruleStep: 2 });
add({ name: 'm-light-advanced-openvpn', ...M, page: 'services', drawer: 'advanced', service: 'openvpn' });
for (const d of ['auth-copy', 'confirm', 'command', 'history', 'password', 'username', 'wg-qr', 'wg-config', 'totp-setup', 'login-token-password', 'login-token-result', 'backup-import']) {
  add({ name: `m-light-dialog-${d}`, ...M, page: 'overview', dialog: d });
}
add({ name: 'm-light-more', ...M, page: 'overview', mobileMore: true });

const selected = cases.filter((c) => !filter || filter.test(c.name));

function renderExpression(item) {
  return `(async () => {
    const core = window.__rv.core;
    const S = core.S;
    ${fixture};
    const { applyTheme, syncDashboardUI, renderHistoryGrid } = window.__rv.dashboard;
    const { syncEventRows } = window.__rv.views;
    const { renderDrawer, showModalDialog } = window.__rv.drawer;
    const { openCommand, confirmDialog, openPasswordDialog, openUsernameDialog, openWireGuardQRDialog, openWireGuardConfigDialog, openTOTPDialog, openLoginTokenDialog, openBackupImportDialog, authCopyDialog } = window.__rv.main;
    const { openRuleDrawer } = window.__rv.viewsBilling;
    const setup = window.__rv.setup;
    const kind = ${JSON.stringify(item.kind || 'app')};
    const theme = ${JSON.stringify(item.theme || 'dark')};
    applyTheme(theme);
    S.theme = theme;
    S.system = ${JSON.stringify(system)};
    document.body.classList.remove('setup-active');
    document.querySelectorAll('dialog[open]').forEach((d) => { try { d.close(); } catch (_) {} });
    const app = document.querySelector('#app');
    const login = document.querySelector('#login-view');
    const setupView = document.querySelector('#setup-view');
    if (kind === 'login') {
      app.hidden = true; setupView.hidden = true; login.hidden = false;
      document.querySelector('#login-version').textContent = '1.14.0';
      document.querySelector('#login-error').textContent = '';
      const tokenField = document.querySelector('#login-token-field');
      const wantToken = ${JSON.stringify(!!item.loginToken)};
      if (tokenField && (!tokenField.hidden) !== wantToken) document.querySelector('#login-token-toggle').click();
      if (${JSON.stringify(!!item.loginTotp)}) {
        document.querySelector('#login-totp-field').hidden = false;
        document.querySelector('#login-username').value = 'admin';
        document.querySelector('#login-password').value = 'demo-password';
        document.querySelector('#login-totp').value = '123456';
      }
      if (wantToken) {
        document.querySelector('#login-token').value = '3f5a9c2e7b1d4a6f8c0e2b4d6f8a1c3e5b7d9f0a2c4e6b8d1f3a5c7e9b0d2f4a';
      }
    } else if (kind === 'setup') {
      app.hidden = true; login.hidden = true; setupView.hidden = false;
      document.body.classList.add('setup-active');
      setupView.querySelector('.brand-sub').textContent = '首次设置向导';
      const rules = S.billingRules || [];
      S.setup = {
        step: ${Number(item.setupStep || 1)},
        data: {
          setup_completed: false, initial_password: true, host: '203.0.113.10', panel_port: 8080,
          entry_enabled: true, entry_path: 'k7m2p9qa',
          entry_url: 'http://203.0.113.10:8080/k7m2p9qa',
          enabled_services: { openvpn: true, l2tp: true, wireguard: true },
          openvpn_port: 8443, l2tp_port: 28471, wireguard_port: 51820
        },
        rules, addedRule: '', addedUser: '', error: '', busy: false, reconfigure: false
      };
      setup.renderSetup();
    } else {
      app.hidden = false; login.hidden = true; setupView.hidden = true;
      document.querySelector('#account-name').textContent = S.user || 'admin';
      if (${JSON.stringify(!!item.entry)}) { S.status.entry_enabled = true; S.status.entry_path = 'k7m2p9qa'; }
      if (${JSON.stringify(!!item.totp)}) { S.status.totp_enabled = true; }
      if (${JSON.stringify(!!item.updateIgnored)}) {
        S.update.update_ignored = true;
        S.update.ignored_version = S.update.latest_version;
      }
      S.page = ${JSON.stringify(item.page || 'overview')};
      core.render();
      if (S.page === 'overview') syncDashboardUI();
      if (S.page === 'logs') syncEventRows();
      const drawerCase = ${JSON.stringify(item.drawer || '')};
      if (drawerCase === 'user-detail') {
        document.querySelector('[data-open-user]').click();
        const tab = ${JSON.stringify(item.tab || '')};
        if (tab) document.querySelector('[data-drawer-tab="' + tab + '"]').click();
      } else if (drawerCase === 'user-add') {
        window.__rv.drawer.openDrawer('add');
        S.wizard.services = ['openvpn', 'l2tp', 'wireguard'];
        if (${Number(item.wizardStep || 1)} > 1) S.wizard.step = ${Number(item.wizardStep || 1)};
        renderDrawer();
      } else if (drawerCase === 'rule-edit') {
        openRuleDrawer('edit', 'r1');
      } else if (drawerCase === 'rule-add') {
        openRuleDrawer('add');
        if (${Number(item.ruleStep || 1)} > 1) {
          S.ruleWizard.step = ${Number(item.ruleStep || 1)};
          S.ruleWizard.name = '大客户 500G / 月';
          S.ruleWizard.description = '长期客户套餐';
          S.ruleWizard.quotaGb = '500';
          S.ruleWizard.upload = '20';
          S.ruleWizard.download = '50';
          S.ruleWizard.price = '0.8';
          renderDrawer();
        }
      } else if (drawerCase === 'advanced') {
        const name = ${JSON.stringify(item.service || 'openvpn')};
        S.serviceAdvanced = { service: name, values: {}, defaults: {} };
        S.drawer = { mode: 'service-advanced', service: name };
        S.drawerDirty = false;
        renderDrawer();
        showModalDialog();
      }
      const dialogCase = ${JSON.stringify(item.dialog || '')};
      if (dialogCase === 'command') {
        openCommand();
      } else if (dialogCase === 'confirm') {
        confirmDialog('删除用户 zhangsan？', '该用户的所有协议凭据、WireGuard 密钥和配置都会被移除，无法撤销。', '删除用户');
      } else if (dialogCase === 'history') {
        const hd = document.querySelector('#history-dialog');
        if (hd && !hd.open) hd.showModal();
        S.history.range = '1h'; S.history.loading = false; S.history.error = ''; S.history.resolution = 60;
        S.history.points = Array.from({ length: 16 }, (_, i) => ({
          t: ${fixedNowSec} - (15 - i) * 60, cpu: 20 + (i % 6), mem: 42 + (i % 3), swap: 2.4, disk: 37.2,
          tcp: 78 + i % 4, udp: 12 + i % 3, rx: 120000 + i * 2500, tx: 45000 + i * 1200,
          load1: 0.28 + (i % 3) * 0.03, load5: 0.22, load15: 0.18, panel_memory: 48234496
        }));
        renderHistoryGrid();
      } else if (dialogCase === 'auth-copy') {
        authCopyDialog([
          { protocol: 'openvpn', label: 'OpenVPN 接入信息（爱快一键复制）', text: 'client\\ndev tun\\nproto udp', hint: '复制后可直接粘贴到爱快 OpenVPN 客户端配置', fields: [
            { label: 'CA 证书', value: '-----BEGIN CERTIFICATE-----' },
            { label: '客户端证书', value: '-----BEGIN CERTIFICATE-----' },
            { label: '客户端私钥', value: '-----BEGIN PRIVATE KEY-----' },
            { label: 'TLS Auth', value: '-----BEGIN OpenVPN Static key V1-----' }
          ] },
          { protocol: 'l2tp', label: 'L2TP 接入信息', text: '服务器：203.0.113.10', hint: '包含账号、密码和 PSK' },
          { protocol: 'wireguard', label: 'WireGuard 客户端配置', text: '[Interface]\\nPrivateKey = ...', hint: '可直接导入 WireGuard 客户端' }
        ], async () => true, { username: 'zhangsan' });
      } else if (dialogCase === 'password') {
        openPasswordDialog();
      } else if (dialogCase === 'username') {
        openUsernameDialog();
      } else if (dialogCase === 'wg-qr') {
        openWireGuardQRDialog('zhangsan');
        const qrImg = document.querySelector('#wg-qr-image');
        const qrLoading = document.querySelector('#wg-qr-loading');
        qrImg.onload = null;
        qrImg.onerror = null;
        await new Promise((resolve) => {
          qrImg.onload = resolve;
          qrImg.onerror = resolve;
          qrImg.src = ${JSON.stringify(wgQrFixture)};
        });
        qrImg.onload = null;
        qrImg.onerror = null;
        qrImg.hidden = false;
        if (qrLoading) qrLoading.hidden = true;
      } else if (dialogCase === 'wg-config') {
        openWireGuardConfigDialog('zhangsan');
      } else if (dialogCase === 'totp-setup') {
        openTOTPDialog();
      } else if (dialogCase === 'totp-disable') {
        S.status.totp_enabled = true;
        openTOTPDialog();
      } else if (dialogCase === 'login-token-password') {
        openLoginTokenDialog();
      } else if (dialogCase === 'login-token-result') {
        openLoginTokenDialog();
        document.querySelector('#login-token-password-step').hidden = true;
        document.querySelector('#login-token-result-step').hidden = false;
        document.querySelector('#login-token-dialog-title').textContent = '单次登录令牌';
        document.querySelector('#login-token-submit').textContent = '完成';
        document.querySelector('#login-token-cancel').hidden = true;
        document.querySelector('#login-token-value').value = '3f5a9c2e7b1d4a6f8c0e2b4d6f8a1c3e5b7d9f0a2cA';
        document.querySelector('#login-token-expiry').textContent = '仅可使用一次，5 分钟内有效，有效期至 12:05:00；关闭弹窗后无法再次查看。';
      } else if (dialogCase === 'backup-import') {
        openBackupImportDialog(new File(['zip'], 'router-vpn-backup-20261227-120000.zip', { type: 'application/zip' }));
      } else if (${JSON.stringify(!!item.mobileMore)}) {
        document.querySelector('#mobile-more-dialog').showModal();
      }
      if (dialogCase === 'totp-setup') {
        // second TOTP step (show secret + QR text) for layout review
        // kept as setup step; the enable step is reached through submitTOTPForm in real flow
      }
      if (${Boolean(item.scrollSel)}) {
        const el = document.querySelector(${JSON.stringify(item.scrollSel || '')});
        if (el) window.scrollTo(0, el.getBoundingClientRect().top + window.scrollY - 76);
      }
      if (${Number.isInteger(item.sec)}) {
        const secs = document.querySelectorAll('#view .section');
        const el = secs[${Number.isInteger(item.sec) ? item.sec : 0}];
        if (el) window.scrollTo(0, el.getBoundingClientRect().top + window.scrollY - 76);
      }
      const db = document.querySelector('#drawer-body');
      if (db && document.querySelector('#drawer').open) {
        if (${JSON.stringify(!!item.drawerBottom)}) db.scrollTop = db.scrollHeight;
        else if (${Number(item.drawerScroll || 0)} > 0) db.scrollTop = ${Number(item.drawerScroll || 0)};
      } else if (${JSON.stringify(!!item.drawerBottom)}) {
        const dl = document.querySelector('#drawer-body') || document.querySelector('.drawer-body');
        if (dl) dl.scrollTop = dl.scrollHeight;
      }
    }
    await new Promise((r) => setTimeout(r, 350));
    const style = document.createElement('style');
    style.textContent = '*,*::before,*::after{animation:none!important;transition:none!important;caret-color:transparent!important}';
    document.head.appendChild(style);
    return 'ok';
  })()`;
}

const metricsExpression = `(() => {
  const isVis = (el) => {
    const cs = getComputedStyle(el);
    if (cs.display === 'none' || cs.visibility === 'hidden' || Number(cs.opacity) === 0) return false;
    const r = el.getBoundingClientRect();
    return r.width > 1 && r.height > 1;
  };
  const txt = (el) => (el.innerText || el.textContent || '').replace(/\\s+/g, ' ').trim().slice(0, 28);
  const where = (el) => {
    const bar = el.closest('.drawer-save-bar,.dialog-actions,.wizard-actions,.settings-actions,.update-actions,.toolbar,.row-actions,.service-actions,.actions-inline,.section-head,.topbar-actions,.mobile-nav,.account-menu,.service-config-bar,.copy-row,.filter-chips,.mobile-more-head,.totp-step,.choose-actions');
    let s = bar ? (bar.id ? '#' + bar.id : '.' + String(bar.className).split(' ').filter(Boolean).join('.')) : '';
    const sec = el.closest('section[id],dialog[open],#drawer,#setup-view,#login-view');
    if (sec) {
      const t = sec.id ? '#' + sec.id : (sec.className ? '.' + String(sec.className).split(' ')[0] : sec.tagName.toLowerCase());
      s = t + (s ? ' > ' + s : '');
    }
    return s || el.tagName.toLowerCase();
  };
  const buttons = [...document.querySelectorAll('button, a.btn, .btn')].filter(isVis).map((el) => {
    const r = el.getBoundingClientRect(), cs = getComputedStyle(el);
    return {
      t: txt(el), id: el.id || '', c: String(el.className || '').trim().slice(0, 60), tag: el.tagName.toLowerCase(),
      href: el.getAttribute('href') || '', h: Math.round(r.height * 10) / 10, w: Math.round(r.width * 10) / 10,
      fs: cs.fontSize, fw: cs.fontWeight, pad: cs.paddingTop + ' ' + cs.paddingLeft, rad: cs.borderTopLeftRadius,
      bg: cs.backgroundColor, fg: cs.color, bw: cs.borderTopWidth, dis: !!el.disabled, loc: where(el)
    };
  });
  const fields = [...document.querySelectorAll('input, select, textarea')].filter((el) => !['checkbox', 'radio', 'hidden'].includes(el.type || '') && isVis(el)).map((el) => {
    const r = el.getBoundingClientRect(), cs = getComputedStyle(el);
    const f = el.closest('.field');
    const fc = f ? String(f.className || '').trim().slice(0, 80) : '';
    const c = el.closest('.password-input-line, .unit-input, .copy-row, .search, .field, form, .panel');
    const cr = c ? c.getBoundingClientRect() : null;
    const lbl = f && f.querySelector('label') ? f.querySelector('label').innerText.trim().slice(0, 22) : (el.getAttribute('aria-label') || '');
    return {
      id: el.id || '', type: el.type || el.tagName.toLowerCase(), ph: (el.getAttribute('placeholder') || '').slice(0, 26),
      lbl, w: Math.round(r.width * 10) / 10, h: Math.round(r.height * 10) / 10, fs: cs.fontSize,
      cw: cr ? Math.round(cr.width) : 0, c: c ? String(c.className || '').trim().slice(0, 40) : '',
      fc, ex: !!el.closest('.command-dialog'), loc: where(el)
    };
  });
  const toggles = [...document.querySelectorAll('input[type="checkbox"], input[type="radio"]')].filter(isVis).map((el) => {
    const r = el.getBoundingClientRect();
    const lab = el.closest('label');
    const lr = lab ? lab.getBoundingClientRect() : null;
    return {
      id: el.id || '', checked: !!el.checked, box: Math.round(r.width) + 'x' + Math.round(r.height),
      cbW: Math.round(r.width), cbH: Math.round(r.height),
      labelBox: lr ? Math.round(lr.width) + 'x' + Math.round(lr.height) : '',
      lab: txt(lab || el), loc: where(el)
    };
  });
  return { docH: document.documentElement.scrollHeight, winH: innerHeight, buttons, fields, toggles };
})()`;

async function main() {
  fs.mkdirSync(outDir, { recursive: true });
  const errors = [];
  const port = await freePort();
  const profile = fs.mkdtempSync(path.join(os.tmpdir(), 'rv-ui-audit-'));
  const chrome = spawn(process.env.CHROME_BIN || 'google-chrome', [
    '--headless=new', '--no-sandbox', '--disable-gpu', '--hide-scrollbars',
    '--disable-dev-shm-usage', '--force-device-scale-factor=1',
    `--remote-debugging-port=${port}`, `--user-data-dir=${profile}`, 'about:blank'
  ], { stdio: 'ignore' });

  try {
    let version = null;
    for (let i = 0; i < 80; i++) {
      try { version = await jsonRequest(`http://127.0.0.1:${port}/json/version`); break; } catch (_) { await sleep(100); }
    }
    if (!version) throw new Error('Chrome did not start');
    const target = await jsonRequest(`http://127.0.0.1:${port}/json/new?about:blank`, 'PUT');
    const cdp = new CDP(target.webSocketDebuggerUrl, errors);
    await cdp.ready;
    await cdp.send('Page.enable');
    await cdp.send('Runtime.enable');
    const preload = `Date.now = () => ${fixedNow}; window.setInterval = () => 0; (() => { const orig = window.setTimeout; window.setTimeout = (fn, ms, ...args) => (ms >= 2000 ? 0 : orig(fn, ms, ...args)); })();`;
    await cdp.send('Page.addScriptToEvaluateOnNewDocument', { source: preload });

    const report = { generatedAt: new Date().toISOString(), baseUrl, cases: [], errors };
    for (const item of selected) {
      errors.length = 0;
      try {
      await cdp.send('Emulation.setDeviceMetricsOverride', {
        width: item.width || 1440, height: item.height || 1000, deviceScaleFactor: 1, mobile: !!item.mobile
      });
      await cdp.send('Page.navigate', { url: baseUrl });
      for (let i = 0; i < 80; i++) {
        const ready = await cdp.eval(`document.readyState === 'complete' && location.origin === ${JSON.stringify(new URL(baseUrl).origin)}`);
        if (ready) break;
        await sleep(100);
      }
      await sleep(500);
      await installModuleBridge(cdp);
      await cdp.eval(`(() => {
        window.fetch = (input) => {
          const url = typeof input === 'string' ? input : (input && input.url) || '';
          const body = url.includes('/api/') ? { data: {} } : {};
          return Promise.resolve(new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } }));
        };
        return 'ok';
      })()`);
      await cdp.eval(renderExpression(item));
      await sleep(120);
      const metrics = await cdp.eval(metricsExpression);
      const shot = await cdp.send('Page.captureScreenshot', { format: 'png' });
      fs.writeFileSync(path.join(outDir, `audit-${item.name}.png`), Buffer.from(shot.data, 'base64'));
      report.cases.push({ name: item.name, kind: item.kind || 'app', page: item.page || '', metrics, errors: [...errors] });
      fs.writeFileSync(path.join(outDir, 'audit-report.json'), JSON.stringify(report, null, 1));
      console.log(`shot ${item.name}  buttons=${metrics.buttons.length} fields=${metrics.fields.length} docH=${metrics.docH}`);
      } catch (err) {
        console.log(`FAIL ${item.name}: ${err.message || err}`);
        report.cases.push({ name: item.name, kind: item.kind || 'app', page: item.page || '', error: String(err.message || err), metrics: { buttons: [], fields: [], toggles: [] }, errors: [...errors] });
        fs.writeFileSync(path.join(outDir, 'audit-report.json'), JSON.stringify(report, null, 1));
      }
    }
    fs.writeFileSync(path.join(outDir, 'audit-report.json'), JSON.stringify(report, null, 1));

    // ---- printed summary ----
    const btnH = new Map(), btnFs = new Map();
    const primaries = new Map();
    const allErrors = [];
    for (const c of report.cases) {
      for (const e of c.errors) allErrors.push(`${c.name}: ${e}`);
      for (const b of c.metrics.buttons) {
        const k = `${b.h}px/${b.fs}`;
        btnH.set(k, (btnH.get(k) || 0) + 1);
        if (/primary/.test(b.c) || b.tag === 'submit') {
          if (!primaries.has(b.c)) primaries.set(b.c, new Map());
          const m = primaries.get(b.c);
          const pk = `${b.h}px/${b.fs} pad ${b.pad} w ${Math.round(b.w)} "${b.t}"`;
          m.set(pk, (m.get(pk) || 0) + 1);
        }
      }
    }
    console.log('\n=== button height/font histogram (all cases) ===');
    [...btnH.entries()].sort((a, b) => parseFloat(a[0]) - parseFloat(b[0])).forEach(([k, n]) => console.log(`  ${k}: ${n}`));
    console.log('\n=== primary / submit button variants ===');
    for (const [cls, m] of primaries) {
      console.log(`  class="${cls}"`);
      [...m.entries()].sort((a, b) => b[1] - a[1]).slice(0, 12).forEach(([k, n]) => console.log(`    ${n}x ${k}`));
    }
    console.log('\n=== field width tiers (sm<=160 / md<=320 / lg<=480) ===');
    const tierLimits = { sm: 160, md: 320, lg: 480 };
    const tierCounts = { sm: 0, md: 0, lg: 0, none: 0, exempt: 0, inline: 0 };
    const fieldIssues = [];
    const seen = new Set();
    for (const c of report.cases) {
      for (const f of c.metrics.fields) {
        const fc = f.fc || '';
        // 宽度档位只约束 .field 容器内的输入控件；工具栏/刷新条等行内控件由各自组件决定宽度
        if (!/\bfield\b/.test(fc)) { tierCounts.inline++; continue; }
        const tier = /\bfield-sm\b/.test(fc) ? 'sm' : /\bfield-md\b/.test(fc) ? 'md' : /\bfield-lg\b/.test(fc) ? 'lg' : 'none';
        if (f.ex) { tierCounts.exempt++; continue; }
        tierCounts[tier]++;
        let issue = '';
        if (tier === 'none') issue = '未声明宽度档位（直接输入控件应使用 .field-sm/.field-md/.field-lg）';
        else if (f.w > tierLimits[tier] + 0.5) issue = `超出 .field-${tier} 上限 ${tierLimits[tier]}px`;
        if (!issue) continue;
        const key = `${f.id}|${f.ph}|${f.lbl}|${Math.round(f.w)}|${tier}|${issue}`;
        if (seen.has(key)) continue;
        seen.add(key);
        const row = { case: c.name, id: f.id, type: f.type, label: f.lbl || f.ph, width: f.w, containerWidth: f.cw, fieldClass: fc, tier, issue, loc: f.loc };
        fieldIssues.push(row);
        console.log(`  ${c.name}: ${f.id || f.type} "${f.lbl || f.ph}" w=${f.w} cw=${f.cw} class="${fc}" → ${issue} in ${f.loc}`);
      }
    }
    console.log(`field tier summary: ${fieldIssues.length} issue(s); sm=${tierCounts.sm} md=${tierCounts.md} lg=${tierCounts.lg} none=${tierCounts.none} exempt(search)=${tierCounts.exempt} inline(no .field)=${tierCounts.inline}`);
    if (!fieldIssues.length) console.log('  all declared fields within their width tier.');
    report.fieldViolations = fieldIssues;
    fs.writeFileSync(path.join(outDir, 'audit-report.json'), JSON.stringify(report, null, 1));
    console.log('\n=== checkbox / radio label boxes > 44px high ===');
    const seenT = new Set();
    for (const c of report.cases) {
      for (const t of c.metrics.toggles) {
        const h = parseInt((t.labelBox || '0x0').split('x')[1], 10) || 0;
        if (h <= 44) continue;
        const key = `${t.id}|${t.lab}|${t.labelBox}`;
        if (seenT.has(key)) continue;
        seenT.add(key);
        console.log(`  ${c.name}: ${t.id || t.lab} box=${t.box} label=${t.labelBox} ${t.loc}`);
      }
    }
    if (allErrors.length) {
      console.log('\n=== console / runtime errors ===');
      [...new Set(allErrors)].slice(0, 40).forEach((e) => console.log('  ' + e));
    } else {
      console.log('\nno console/runtime errors across audit cases.');
    }
    console.log(`\nAudit done: ${report.cases.length} cases, report at ${path.join(outDir, 'audit-report.json')}`);
  } finally {
    chrome.kill('SIGKILL');
    fs.rmSync(profile, { recursive: true, force: true });
  }
}

main().catch((err) => {
  console.error(err.message || err);
  process.exit(1);
});
