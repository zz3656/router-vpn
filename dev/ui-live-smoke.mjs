#!/usr/bin/env node
// Live UI smoke test against a real RouterVPN panel.
// Logs in with UI_ADMIN_USER / UI_ADMIN_PASSWORD, walks every page on desktop
// and mobile, fails on JS errors, login failure, empty views or horizontal
// overflow. Requires google-chrome/chromium.
//
// Example:
//   UI_BASE_URL=http://127.0.0.1:8080/ UI_ADMIN_USER=admin UI_ADMIN_PASSWORD=... node dev/ui-live-smoke.mjs

import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import net from 'node:net';
import { spawn } from 'node:child_process';
import { installModuleBridge } from './ui-modules.mjs';

const baseUrl = process.env.UI_BASE_URL || 'http://127.0.0.1:8080/';
const user = process.env.UI_ADMIN_USER || 'admin';
const password = process.env.UI_ADMIN_PASSWORD || '';
if (!password) {
  console.error('UI_ADMIN_PASSWORD is required');
  process.exit(2);
}
const baseOrigin = new URL(baseUrl).origin;
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

function freePort() {
  return new Promise((resolve, reject) => {
    const srv = net.createServer();
    srv.on('error', reject);
    srv.listen(0, '127.0.0.1', () => { const p = srv.address().port; srv.close(() => resolve(p)); });
  });
}

async function jsonRequest(url, method = 'GET') {
  const res = await fetch(url, { method });
  if (!res.ok) throw new Error(`${method} ${url} -> ${res.status}`);
  return res.json();
}

class CDP {
  constructor(wsUrl) {
    this.ws = new WebSocket(wsUrl);
    this.seq = 1;
    this.pending = new Map();
    this.errors = [];
    this.ready = new Promise((resolve, reject) => {
      this.ws.onopen = () => resolve();
      this.ws.onerror = () => reject(new Error('CDP websocket error'));
    });
    this.ws.onmessage = (ev) => {
      const msg = JSON.parse(ev.data);
      if (msg.id) {
        const p = this.pending.get(msg.id);
        if (!p) return;
        this.pending.delete(msg.id);
        if (msg.error) p.reject(new Error(msg.error.message)); else p.resolve(msg.result);
        return;
      }
      if (msg.method === 'Runtime.exceptionThrown') {
        const d = msg.params.exceptionDetails || {};
        this.errors.push(`exception: ${d.text || ''} ${d.exception?.description || ''}`.trim());
      } else if (msg.method === 'Runtime.consoleAPICalled' && msg.params.type === 'error') {
        this.errors.push('console.error: ' + msg.params.args.map((a) => a.value ?? a.description ?? '').join(' '));
      } else if (msg.method === 'Log.entryAdded' && msg.params.entry?.level === 'error') {
        this.errors.push('log: ' + msg.params.entry.text);
      }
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
    const res = await this.send('Runtime.evaluate', { expression, awaitPromise: true, returnByValue: true });
    if (res.exceptionDetails) throw new Error(res.exceptionDetails.text || 'evaluation failed');
    return res.result ? res.result.value : undefined;
  }
}

const pages = ['overview', 'users', 'billing', 'services', 'connections', 'logs', 'settings'];
const checks = {
  overview: '.resource-grid:not(:empty)',
  users: '#users-body',
  billing: '.rules-table, .empty',
  services: '[data-service-settings]',
  connections: '.connections-summary',
  logs: '[data-event-level]',
  settings: '#settings-form'
};

async function main() {
  const port = await freePort();
  const profile = fs.mkdtempSync(path.join(os.tmpdir(), 'rv-ui-live-'));
  const chrome = spawn(process.env.CHROME_BIN || 'google-chrome', [
    '--headless=new', '--no-sandbox', '--disable-gpu', '--hide-scrollbars',
    '--disable-dev-shm-usage', '--force-device-scale-factor=1',
    `--remote-debugging-port=${port}`, `--user-data-dir=${profile}`, 'about:blank'
  ], { stdio: 'ignore' });
  let failed = 0;
  const fail = (msg) => { failed++; console.error('FAIL ' + msg); };
  try {
    let version = null;
    for (let i = 0; i < 80; i++) {
      try { version = await jsonRequest(`http://127.0.0.1:${port}/json/version`); break; } catch (_) { await sleep(100); }
    }
    if (!version) throw new Error('Chrome did not start');
    const target = await jsonRequest(`http://127.0.0.1:${port}/json/new?about:blank`, 'PUT');
    const cdp = new CDP(target.webSocketDebuggerUrl);
    await cdp.ready;
    await cdp.send('Page.enable');
    await cdp.send('Runtime.enable');
    await cdp.send('Log.enable');
    await cdp.send('Emulation.setDeviceMetricsOverride', { width: 1440, height: 1000, deviceScaleFactor: 1, mobile: false });
    await cdp.send('Page.navigate', { url: baseUrl });
    for (let i = 0; i < 100; i++) { if (await cdp.eval(`document.readyState === 'complete'`)) break; await sleep(100); }
    await sleep(400);
    const loginVersion = await cdp.eval(`document.querySelector('#login-version')?.textContent || ''`);
    if (!/^(?:dev-)?\d+\.\d+\.\d+$/.test(loginVersion)) fail(`login version missing or invalid: ${JSON.stringify(loginVersion)}`);
    console.log(`ok   login/version (${loginVersion})`);
    const login = await cdp.eval(`(async () => { const r = await fetch('/api/auth/login', { method: 'POST', headers: { 'Content-Type': 'application/json' }, credentials: 'same-origin', body: JSON.stringify({ username: ${JSON.stringify(user)}, password: ${JSON.stringify(password)} }) }); return r.status; })()`);
    if (login !== 200) throw new Error(`login returned ${login}`);
    await cdp.send('Page.navigate', { url: baseUrl });
    for (let i = 0; i < 100; i++) { if (await cdp.eval(`document.readyState === 'complete'`)) break; await sleep(100); }
    await installModuleBridge(cdp);
    let loggedIn = false;
    for (let i = 0; i < 50; i++) {
      loggedIn = await cdp.eval(`(() => {
        const { S } = window.__rv.core;
        return !!(S.user && document.querySelector('#app') && !document.querySelector('#app').hidden && document.querySelector('#login-view').hidden);
      })()`);
      if (loggedIn) break;
      await sleep(150);
    }
    if (!loggedIn) throw new Error('panel did not reach authenticated view');
    const appVersion = await cdp.eval(`document.querySelector('#app-version')?.textContent || ''`);
    if (appVersion !== loginVersion) fail(`app version ${JSON.stringify(appVersion)} does not match login version ${JSON.stringify(loginVersion)}`);
    console.log(`ok   app/version (${appVersion})`);
    let dataReady = false;
    for (let i = 0; i < 100; i++) {
      dataReady = await cdp.eval(`(() => {
        const { S } = window.__rv.core;
        return !!(S.status && S.system && !S.loading);
      })()`);
      if (dataReady) break;
      await sleep(150);
    }
    if (!dataReady) throw new Error('panel data did not finish loading');
    for (const mode of [
      { label: 'desktop', width: 1440, height: 1000, mobile: false },
      { label: 'mobile', width: 390, height: 844, mobile: true }
    ]) {
      await cdp.send('Emulation.setDeviceMetricsOverride', { width: mode.width, height: mode.height, deviceScaleFactor: 1, mobile: mode.mobile });
      for (const page of pages) {
        cdp.errors.length = 0;
        await cdp.eval(`window.__rv.core.goPage(${JSON.stringify(page)}); 'ok'`);
        await sleep(350);
        const state = await cdp.eval(`(() => {
          const v = document.querySelector('#view');
          const overflow = document.documentElement.scrollWidth - document.documentElement.clientWidth;
          return JSON.stringify({
            title: document.querySelector('#page-title')?.textContent || '',
            hasView: !!v && v.children.length > 0,
            check: !!document.querySelector(${JSON.stringify(checks[page])}),
            overflow
          });
        })()`);
        const parsed = JSON.parse(state);
        if (!parsed.hasView) fail(`${mode.label}/${page}: empty view`);
        if (!parsed.check) fail(`${mode.label}/${page}: expected element missing`);
        if (parsed.overflow > 1) fail(`${mode.label}/${page}: horizontal overflow ${parsed.overflow}px`);
        if (cdp.errors.length) fail(`${mode.label}/${page}: JS errors: ${cdp.errors.slice(0, 2).join(' | ')}`);
        if (parsed.hasView && parsed.check && parsed.overflow <= 1 && !cdp.errors.length) console.log(`ok   ${mode.label}/${page} (${parsed.title})`);
      }
    }
    // Desktop interactive checks: drawers, command palette, history dialog, rule drawer, confirm dialog.
    await cdp.send('Emulation.setDeviceMetricsOverride', { width: 1440, height: 1000, deviceScaleFactor: 1, mobile: false });
    const interactions = [
      ['user-detail-tabs', `(async () => {
        const { goPage } = window.__rv.core;
        const { closeDrawer } = window.__rv.drawer;
        goPage('users'); await new Promise(r => setTimeout(r, 350));
        const btn = document.querySelector('[data-open-user]');
        if (!btn) return JSON.stringify({ ok: true, skipped: 'no users on this panel' });
        btn.click(); await new Promise(r => setTimeout(r, 150));
        const open = document.querySelector('#drawer').open;
        document.querySelector('[data-drawer-tab="billing"]').click();
        const billing = !document.querySelector('[data-drawer-panel="billing"]').hidden;
        document.querySelector('[data-drawer-tab="credentials"]').click();
        const creds = !document.querySelector('[data-drawer-panel="credentials"]').hidden;
        closeDrawer();
        const closed = !document.querySelector('#drawer').open;
        return JSON.stringify({ ok: open && billing && creds && closed, open, billing, creds, closed });
      })()`],
      ['add-user-drawer', `(async () => {
        const { goPage } = window.__rv.core;
        const { closeDrawer } = window.__rv.drawer;
        goPage('users'); await new Promise(r => setTimeout(r, 250));
        document.querySelector('#add-user-btn').click(); await new Promise(r => setTimeout(r, 150));
        const drawer = document.querySelector('#drawer');
        const step1 = drawer.open && !!document.querySelector('#wizard-next') && document.querySelectorAll('.wizard-service').length >= 3;
        document.querySelector('.wizard-service[value="openvpn"]').click();
        document.querySelector('.wizard-service[value="l2tp"]').click();
        document.querySelector('#wizard-next').click(); await new Promise(r => setTimeout(r, 80));
        const username = document.querySelector('#wizard-username');
        const password = document.querySelector('#wizard-password');
        const psk = document.querySelector('#wizard-psk');
        const step2 = !!username && !!password && password.type === 'password' && !!psk && psk.type === 'password';
        closeDrawer();
        return JSON.stringify({ ok: step1 && step2 && !drawer.open, step1, step2, closed: !drawer.open });
      })()`],
      ['command-palette', `(async () => {
        document.querySelector('#command-btn').click(); await new Promise(r => setTimeout(r, 150));
        const open = document.querySelector('#command-dialog').open;
        const input = document.querySelector('#command-input');
        input.value = '用户'; input.dispatchEvent(new Event('input', { bubbles: true }));
        await new Promise(r => setTimeout(r, 100));
        const results = document.querySelectorAll('#command-results .command-item').length;
        document.querySelector('#command-close').click();
        return JSON.stringify({ ok: open && results > 0 && !document.querySelector('#command-dialog').open, open, results });
      })()`],
      ['history-dialog', `(async () => {
        const { S, goPage } = window.__rv.core;
        goPage('overview'); await new Promise(r => setTimeout(r, 350));
        document.querySelector('#open-history-btn').click();
        for (let i = 0; i < 50 && S.history.loading; i++) await new Promise(r => setTimeout(r, 100));
        const open = document.querySelector('#history-dialog').open;
        const loading = !!S.history.loading;
        document.querySelector('#history-close').click();
        return JSON.stringify({ ok: open && !loading && !document.querySelector('#history-dialog').open, open, loading });
      })()`],
      ['billing-rule-drawer', `(async () => {
        const { goPage } = window.__rv.core;
        const { closeDrawer } = window.__rv.drawer;
        goPage('billing'); await new Promise(r => setTimeout(r, 300));
        document.querySelector('#add-rule-btn').click(); await new Promise(r => setTimeout(r, 150));
        const drawer = document.querySelector('#drawer');
        const step1 = drawer.open && !!document.querySelector('#rule-wizard-name') && !!document.querySelector('#rule-wizard-next');
        const name = document.querySelector('#rule-wizard-name');
        if (name) { name.value = '冒烟规则'; name.dispatchEvent(new Event('input', { bubbles: true })); }
        const next = document.querySelector('#rule-wizard-next');
        if (next) next.click();
        await new Promise(r => setTimeout(r, 80));
        const step2 = !!document.querySelector('#rule-wizard-quota');
        closeDrawer();
        return JSON.stringify({ ok: step1 && step2 && !drawer.open, step1, step2, closed: !drawer.open });
      })()`],
      ['settings-update-section', `(async () => {
        const { S, goPage } = window.__rv.core;
        goPage('settings'); await new Promise(r => setTimeout(r, 250));
        const section = document.querySelector('#update-section');
        const checkBtn = document.querySelector('#update-check');
        const notes = document.querySelector('.release-notes');
        const hint = document.querySelector('#sidebar-update-hint');
        const upd = S.update || {};
        const expectHint = !!(S.user && upd.update_available && !upd.update_ignored);
        const hintOk = !!hint && hint.textContent.trim() === '有新版本更新' && hint.hidden === !expectHint;
        const ignoreBtn = document.querySelector('#update-ignore');
        const ignoreOk = upd.update_available
          ? (!!ignoreBtn && ignoreBtn.textContent.trim() === (upd.update_ignored ? '恢复更新提示' : '忽略本次更新'))
          : !ignoreBtn;
        const ok = !!section && !!checkBtn && !!document.querySelector('#settings-form') && hintOk && ignoreOk;
        return JSON.stringify({ ok, hasSection: !!section, hasButton: !!checkBtn, hasNotes: !!notes, hintOk, expectHint, hintHidden: hint ? hint.hidden : null, ignoreOk });
      })()`],
      ['username-dialog', `(async () => {
        const { S, goPage } = window.__rv.core;
        goPage('settings'); await new Promise(r => setTimeout(r, 250));
        const btn = document.querySelector('#settings-username-btn');
        if (!btn) return JSON.stringify({ ok: false, missing: true });
        btn.click(); await new Promise(r => setTimeout(r, 120));
        const dialog = document.querySelector('#username-dialog');
        const open = dialog.open;
        const nameInput = document.querySelector('#admin-new-username');
        const pwInput = document.querySelector('#username-password');
        const fields = !!nameInput && !!pwInput && pwInput.type === 'password' && nameInput.value === '';
        document.querySelector('#username-cancel').click();
        await new Promise(r => setTimeout(r, 80));
        const closed = !dialog.open;
        return JSON.stringify({ ok: open && fields && closed, open, fields, closed });
      })()`],
      ['totp-dialog', `(async () => {
        const { S, goPage } = window.__rv.core;
        goPage('settings'); await new Promise(r => setTimeout(r, 250));
        const btn = document.querySelector('#settings-totp-btn');
        if (!btn) return JSON.stringify({ ok: false, missing: true });
        btn.click(); await new Promise(r => setTimeout(r, 120));
        const dialog = document.querySelector('#totp-dialog');
        const enabled = !!(S.status && S.status.totp_enabled);
        const open = dialog.open;
        const firstStep = enabled
          ? !document.querySelector('#totp-disable-step').hidden
          : !document.querySelector('#totp-password-step').hidden && document.querySelector('#totp-enable-step').hidden;
        document.querySelector('#totp-cancel').click();
        await new Promise(r => setTimeout(r, 80));
        const closed = !dialog.open;
        const secretCleared = document.querySelector('#totp-secret').value === '';
        return JSON.stringify({ ok: open && firstStep && closed && secretCleared, open, firstStep, closed, secretCleared });
      })()`],
      ['backup-dialog', `(async () => {
        const { goPage } = window.__rv.core;
        const { openBackupImportDialog } = window.__rv.main;
        goPage('settings'); await new Promise(r => setTimeout(r, 250));
        const exportBtn = document.querySelector('#backup-export-btn');
        const importBtn = document.querySelector('#backup-import-btn');
        const fileInput = document.querySelector('#backup-import-file');
        const sectionOk = !!exportBtn && !!importBtn && !!fileInput && fileInput.type === 'file';
        openBackupImportDialog(new File(['zip'], 'router-vpn-backup.zip', { type: 'application/zip' }));
        await new Promise(r => setTimeout(r, 120));
        const dialog = document.querySelector('#backup-import-dialog');
        const open = dialog.open;
        const nameInput = document.querySelector('#backup-import-filename');
        const pwInput = document.querySelector('#backup-import-password');
        const fields = !!nameInput && nameInput.readOnly && nameInput.value === 'router-vpn-backup.zip'
          && !!pwInput && pwInput.type === 'password' && pwInput.value === ''
          && document.querySelector('#backup-import-submit').textContent === '导入并重启';
        document.querySelector('#backup-import-cancel').click();
        await new Promise(r => setTimeout(r, 80));
        const closed = !dialog.open;
        const cleared = nameInput.value === '' && pwInput.value === '' && document.querySelector('#backup-import-meta').textContent === '';
        return JSON.stringify({ ok: sectionOk && open && fields && closed && cleared, sectionOk, open, fields, closed, cleared });
      })()`],
      ['wireguard-qr-dialog', `(async () => {
        const { S, goPage } = window.__rv.core;
        const { openDrawer, closeDrawer } = window.__rv.drawer;
        goPage('users'); await new Promise(r => setTimeout(r, 350));
        const users = S.users || [];
        const target = users.find((u) => {
          const svc = Array.isArray(u.allowed_services) ? u.allowed_services : [];
          return !svc.length || svc.includes('wireguard');
        });
        if (!target) return JSON.stringify({ ok: true, skipped: 'no wireguard user' });
        openDrawer('edit', target.username, 'credentials');
        await new Promise(r => setTimeout(r, 150));
        const btn = document.querySelector('#wg-qr-btn');
        if (!btn) { closeDrawer(); return JSON.stringify({ ok: false, error: 'no qr button', username: target.username }); }
        btn.click();
        const dialog = document.querySelector('#wg-qr-dialog');
        const img = document.querySelector('#wg-qr-image');
        const loading = document.querySelector('#wg-qr-loading');
        let loaded = false;
        for (let i = 0; i < 60; i++) {
          if (img && img.complete && img.naturalWidth > 0 && !img.hidden) { loaded = true; break; }
          if (document.querySelector('#wg-qr-error')?.textContent) break;
          await new Promise(r => setTimeout(r, 100));
        }
        const open = dialog.open;
        const src = img.getAttribute('src') || '';
        const errText = document.querySelector('#wg-qr-error')?.textContent || '';
        const loadingHidden = loading ? loading.hidden : false;
        document.querySelector('#wg-qr-close').click();
        await new Promise(r => setTimeout(r, 100));
        const closed = !dialog.open;
        const cleared = !img.getAttribute('src') && img.hidden;
        closeDrawer();
        const ok = open && loaded && src.includes('/wireguard-qr.svg') && !errText && loadingHidden && closed && cleared;
        return JSON.stringify({ ok, open, loaded, src: src.slice(src.indexOf('/api/')), errText, loadingHidden, closed, cleared, username: target.username });
      })()`],
      ['wireguard-config-dialog', `(async () => {
        const { S, goPage } = window.__rv.core;
        const { openDrawer, closeDrawer } = window.__rv.drawer;
        goPage('users'); await new Promise(r => setTimeout(r, 350));
        const users = S.users || [];
        const target = users.find((u) => {
          const svc = Array.isArray(u.allowed_services) ? u.allowed_services : [];
          return !svc.length || svc.includes('wireguard');
        });
        if (!target) return JSON.stringify({ ok: true, skipped: 'no wireguard user' });
        openDrawer('edit', target.username, 'credentials');
        await new Promise(r => setTimeout(r, 150));
        const btn = document.querySelector('#copy-wg-config-btn');
        if (!btn) { closeDrawer(); return JSON.stringify({ ok: false, error: 'no copy wg button', username: target.username }); }
        btn.click(); await new Promise(r => setTimeout(r, 120));
        const dialog = document.querySelector('#wg-qr-dialog');
        const frame = document.querySelector('#wg-qr-frame');
        const toggle = document.querySelector('#wg-qr-toggle');
        const img = document.querySelector('#wg-qr-image');
        const userLabel = document.querySelector('#wg-qr-user');
        const open = dialog.open;
        const defaultHidden = !!frame && frame.hidden && !img.getAttribute('src') && toggle?.textContent.trim() === '显示二维码' && toggle?.getAttribute('aria-expanded') === 'false' && userLabel?.textContent === target.username;
        toggle.click();
        let loaded = false;
        for (let i = 0; i < 60; i++) {
          if (img && img.complete && img.naturalWidth > 0 && !img.hidden) { loaded = true; break; }
          if (document.querySelector('#wg-qr-error')?.textContent) break;
          await new Promise(r => setTimeout(r, 100));
        }
        const shown = !frame.hidden && loaded && toggle.getAttribute('aria-expanded') === 'true' && toggle.textContent.trim() === '收起二维码' && (img.getAttribute('src') || '').includes('/wireguard-qr.svg');
        toggle.click(); await new Promise(r => setTimeout(r, 60));
        const collapsed = frame.hidden && !img.getAttribute('src') && img.hidden && toggle.getAttribute('aria-expanded') === 'false' && toggle.textContent.trim() === '显示二维码';
        toggle.click(); await new Promise(r => setTimeout(r, 80));
        document.querySelector('#wg-qr-close').click();
        await new Promise(r => setTimeout(r, 100));
        const closed = !dialog.open;
        const cleared = !img.getAttribute('src') && img.hidden && frame.hidden && toggle.getAttribute('aria-expanded') === 'false' && toggle.textContent.trim() === '显示二维码' && userLabel.textContent === '';
        closeDrawer();
        const ok = open && defaultHidden && shown && collapsed && closed && cleared;
        return JSON.stringify({ ok, open, defaultHidden, shown, collapsed, closed, cleared, username: target.username });
      })()`],
      ['wireguard-single-copy-dialog', `(async () => {
        const { S, goPage, loadData } = window.__rv.core;
        goPage('users'); await new Promise(r => setTimeout(r, 350));
        const isSingleWG = (u) => {
          const svc = Array.isArray(u.allowed_services) ? u.allowed_services : [];
          return svc.length === 1 && svc[0] === 'wireguard';
        };
        let target = (S.users || []).find(isSingleWG);
        let created = false;
        try {
          if (!target) {
            const tempName = 'smoke-wg-only';
            const res = await fetch('/api/users', {
              method: 'POST', credentials: 'same-origin',
              headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': S.csrf },
              body: JSON.stringify({ username: tempName, password: 'smoke-pass-123', allowed_services: ['wireguard'], max_sessions: 1 })
            });
            if (!res.ok) return JSON.stringify({ ok: false, error: 'create temp user failed: ' + res.status });
            created = true;
            S.forceRender = true;
            await loadData(true);
            await new Promise(r => setTimeout(r, 350));
            target = (S.users || []).find((u) => u.username === tempName && isSingleWG(u));
            if (!target) return JSON.stringify({ ok: false, error: 'temp user missing after create' });
          }
          const copyBtn = document.querySelector('[data-copy-auth="' + (window.CSS && CSS.escape ? CSS.escape(target.username) : target.username) + '"]');
          if (!copyBtn) return JSON.stringify({ ok: false, error: 'no copy button', username: target.username });
          copyBtn.click();
          let copyDialog = null;
          for (let i = 0; i < 40; i++) {
            copyDialog = document.querySelector('.auth-copy-dialog');
            if (copyDialog && copyDialog.open) break;
            await new Promise(r => setTimeout(r, 50));
          }
          const copyOpen = !!(copyDialog && copyDialog.open);
          const wgGroup = copyDialog ? copyDialog.querySelector('.auth-copy-group[data-protocol="wireguard"]') : null;
          const wgMain = wgGroup ? wgGroup.querySelector('button.auth-copy-item') : null;
          const qrBtn = wgGroup ? wgGroup.querySelector('.auth-copy-qr-btn') : null;
          const hasCopyAndQR = !!(wgMain && qrBtn && qrBtn.textContent.trim() === '显示二维码');
          const dialog = document.querySelector('#wg-qr-dialog');
          const frame = document.querySelector('#wg-qr-frame');
          const toggle = document.querySelector('#wg-qr-toggle');
          const img = document.querySelector('#wg-qr-image');
          const userLabel = document.querySelector('#wg-qr-user');
          if (qrBtn) qrBtn.click();
          for (let i = 0; i < 40 && !(dialog && dialog.open); i++) await new Promise(r => setTimeout(r, 50));
          const wgOpen = !!(dialog && dialog.open);
          await new Promise(r => setTimeout(r, 100));
          const copyClosed = !document.querySelector('.auth-copy-dialog');
          let loaded = false;
          for (let i = 0; i < 60; i++) {
            if (img && img.complete && img.naturalWidth > 0 && !img.hidden) { loaded = true; break; }
            if (document.querySelector('#wg-qr-error')?.textContent) break;
            await new Promise(r => setTimeout(r, 100));
          }
          const autoShown = wgOpen && frame && !frame.hidden && loaded && toggle.getAttribute('aria-expanded') === 'true' && userLabel.textContent === target.username && (img.getAttribute('src') || '').includes('/wireguard-qr.svg');
          document.querySelector('#wg-qr-close').click();
          await new Promise(r => setTimeout(r, 100));
          const closed = !dialog.open;
          const cleared = !img.getAttribute('src') && img.hidden && frame.hidden && userLabel.textContent === '';
          const ok = copyOpen && hasCopyAndQR && wgOpen && copyClosed && autoShown && closed && cleared;
          return JSON.stringify({ ok, copyOpen, hasCopyAndQR, wgOpen, copyClosed, autoShown, closed, cleared, username: target.username, temp: created });
        } finally {
          if (created) {
            await fetch('/api/users/' + encodeURIComponent(target ? target.username : 'smoke-wg-only'), {
              method: 'DELETE', credentials: 'same-origin', headers: { 'X-CSRF-Token': S.csrf }
            });
            S.forceRender = true;
            await loadData(true);
          }
        }
      })()`],
      ['wireguard-multi-copy-dialog', `(async () => {
        const { S, goPage, loadData } = window.__rv.core;
        goPage('users'); await new Promise(r => setTimeout(r, 350));
        const isMultiWG = (u) => {
          const svc = Array.isArray(u.allowed_services) ? u.allowed_services : [];
          return svc.length > 1 && svc.includes('wireguard');
        };
        let target = (S.users || []).find(isMultiWG);
        let created = false;
        try {
          if (!target) {
            const tempName = 'smoke-wg-multi';
            const res = await fetch('/api/users', {
              method: 'POST', credentials: 'same-origin',
              headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': S.csrf },
              body: JSON.stringify({ username: tempName, password: 'smoke-pass-123', allowed_services: ['l2tp', 'wireguard'], l2tp_psk: 'smoke-psk-123456', max_sessions: 1 })
            });
            if (!res.ok) return JSON.stringify({ ok: false, error: 'create temp user failed: ' + res.status });
            created = true;
            S.forceRender = true;
            await loadData(true);
            await new Promise(r => setTimeout(r, 350));
            target = (S.users || []).find((u) => u.username === tempName && isMultiWG(u));
            if (!target) return JSON.stringify({ ok: false, error: 'temp user missing after create' });
          }
          const copyBtn = document.querySelector('[data-copy-auth="' + (window.CSS && CSS.escape ? CSS.escape(target.username) : target.username) + '"]');
          if (!copyBtn) return JSON.stringify({ ok: false, error: 'no copy button', username: target.username });
          copyBtn.click();
          let copyDialog = null;
          for (let i = 0; i < 40; i++) {
            copyDialog = document.querySelector('.auth-copy-dialog');
            if (copyDialog && copyDialog.open) break;
            await new Promise(r => setTimeout(r, 50));
          }
          const copyOpen = !!(copyDialog && copyDialog.open);
          const l2tpGroup = copyDialog ? copyDialog.querySelector('.auth-copy-group[data-protocol="l2tp"]') : null;
          const wgGroup = copyDialog ? copyDialog.querySelector('.auth-copy-group[data-protocol="wireguard"]') : null;
          const wgMain = wgGroup ? wgGroup.querySelector('button.auth-copy-item') : null;
          const qrBtn = wgGroup ? wgGroup.querySelector('.auth-copy-qr-btn') : null;
          const ok = copyOpen && !!l2tpGroup && !!wgMain && !!qrBtn && qrBtn.textContent.trim() === '显示二维码';
          if (copyDialog && copyDialog.open) copyDialog.close();
          await new Promise(r => setTimeout(r, 80));
          return JSON.stringify({ ok, copyOpen, hasL2tp: !!l2tpGroup, hasWgMain: !!wgMain, hasQR: !!qrBtn, username: target.username, temp: created });
        } finally {
          if (created) {
            await fetch('/api/users/' + encodeURIComponent(target ? target.username : 'smoke-wg-multi'), {
              method: 'DELETE', credentials: 'same-origin', headers: { 'X-CSRF-Token': S.csrf }
            });
            S.forceRender = true;
            await loadData(true);
          }
        }
      })()`],
      ['l2tp-single-copy-dialog', `(async () => {
        const { S, goPage, loadData } = window.__rv.core;
        goPage('users'); await new Promise(r => setTimeout(r, 350));
        const isSingleL2TP = (u) => {
          const svc = Array.isArray(u.allowed_services) ? u.allowed_services : [];
          return svc.length === 1 && svc[0] === 'l2tp';
        };
        let target = (S.users || []).find(isSingleL2TP);
        let created = false;
        try {
          if (!target) {
            const tempName = 'smoke-l2tp-only';
            const res = await fetch('/api/users', {
              method: 'POST', credentials: 'same-origin',
              headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': S.csrf },
              body: JSON.stringify({ username: tempName, password: 'smoke-pass-123', allowed_services: ['l2tp'], l2tp_psk: 'smoke-psk-123456', max_sessions: 1 })
            });
            if (!res.ok) return JSON.stringify({ ok: false, error: 'create temp user failed: ' + res.status });
            created = true;
            S.forceRender = true;
            await loadData(true);
            await new Promise(r => setTimeout(r, 350));
            target = (S.users || []).find((u) => u.username === tempName && isSingleL2TP(u));
            if (!target) return JSON.stringify({ ok: false, error: 'temp user missing after create' });
          }
          const copyBtn = document.querySelector('[data-copy-auth="' + (window.CSS && CSS.escape ? CSS.escape(target.username) : target.username) + '"]');
          if (!copyBtn) return JSON.stringify({ ok: false, error: 'no copy button', username: target.username });
          copyBtn.click();
          let copyDialog = null;
          for (let i = 0; i < 40; i++) {
            copyDialog = document.querySelector('.auth-copy-dialog');
            if (copyDialog && copyDialog.open) break;
            await new Promise(r => setTimeout(r, 50));
          }
          const copyOpen = !!(copyDialog && copyDialog.open);
          const l2tpGroup = copyDialog ? copyDialog.querySelector('.auth-copy-group[data-protocol="l2tp"]') : null;
          const main = l2tpGroup ? l2tpGroup.querySelector('button.auth-copy-item') : null;
          const qrCount = copyDialog ? copyDialog.querySelectorAll('.auth-copy-qr-btn').length : -1;
          const ok = copyOpen && !!main && qrCount === 0;
          if (copyDialog && copyDialog.open) copyDialog.close();
          await new Promise(r => setTimeout(r, 80));
          return JSON.stringify({ ok, copyOpen, hasL2tpMain: !!main, qrCount, username: target.username, temp: created });
        } finally {
          if (created) {
            await fetch('/api/users/' + encodeURIComponent(target ? target.username : 'smoke-l2tp-only'), {
              method: 'DELETE', credentials: 'same-origin', headers: { 'X-CSRF-Token': S.csrf }
            });
            S.forceRender = true;
            await loadData(true);
          }
        }
      })()`],
      ['login-token-dialog', `(async () => {
        const { goPage } = window.__rv.core;
        const adminPassword = ${JSON.stringify(password)};
        const adminUser = ${JSON.stringify(user)};
        goPage('settings'); await new Promise(r => setTimeout(r, 250));
        const btn = document.querySelector('#settings-login-token-btn');
        if (!btn) return JSON.stringify({ ok: false, missing: true });
        btn.click(); await new Promise(r => setTimeout(r, 120));
        const dialog = document.querySelector('#login-token-dialog');
        const pw = document.querySelector('#login-token-password');
        const passwordStep = document.querySelector('#login-token-password-step');
        const resultStep = document.querySelector('#login-token-result-step');
        const submit = document.querySelector('#login-token-submit');
        const cancel = document.querySelector('#login-token-cancel');
        const form = document.querySelector('#login-token-form');
        const open = dialog.open;
        const passwordStepOk = open && !passwordStep.hidden && resultStep.hidden
          && pw.type === 'password' && pw.value === ''
          && submit.textContent.trim() === '生成令牌' && !cancel.hidden;
        form.requestSubmit();
        await new Promise(r => setTimeout(r, 60));
        const emptyError = document.querySelector('#login-token-error').textContent;
        pw.value = adminPassword;
        form.requestSubmit();
        for (let i = 0; i < 60 && resultStep.hidden; i++) await new Promise(r => setTimeout(r, 100));
        const tokenInput = document.querySelector('#login-token-value');
        const token = tokenInput.value;
        const expiryText = document.querySelector('#login-token-expiry').textContent;
        const resultOk = !resultStep.hidden && passwordStep.hidden
          && /^[A-Za-z0-9_-]{43}$/.test(token)
          && pw.value === ''
          && document.querySelector('#login-token-dialog-title').textContent === '单次登录令牌'
          && submit.textContent.trim() === '完成'
          && cancel.hidden
          && tokenInput.readOnly
          && expiryText.includes('5 分钟内')
          && tokenInput.getAttribute('value') === null
          && !dialog.innerHTML.includes(token);
        const consumeOnce = async () => {
          const res = await fetch('/api/auth/login-token/consume', {
            method: 'POST', credentials: 'omit', cache: 'no-store',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ token })
          });
          let body = null;
          try { body = await res.json(); } catch (_) {}
          return { status: res.status, code: (body && body.code) || '', data: (body && body.data) || null };
        };
        const first = await consumeOnce();
        const second = await consumeOnce();
        const consumeOk = first.status === 200 && !!first.data && first.data.user === adminUser
          && typeof first.data.csrf === 'string' && first.data.csrf.length > 0
          && typeof first.data.setup_completed === 'boolean'
          && second.status === 401 && second.code === 'auth.invalid_token';
        submit.click();
        await new Promise(r => setTimeout(r, 100));
        const closed = !dialog.open;
        const resetOk = closed && tokenInput.value === '' && pw.value === ''
          && !passwordStep.hidden && resultStep.hidden
          && submit.textContent.trim() === '生成令牌' && !cancel.hidden
          && document.querySelector('#login-token-error').textContent === '';
        const ok = passwordStepOk && emptyError === '请输入当前管理员密码' && resultOk && consumeOk && closed && resetOk;
        return JSON.stringify({ ok, open, passwordStepOk, emptyError, resultOk, tokenLen: token.length, consumeOk, firstStatus: first.status, secondStatus: second.status, secondCode: second.code, closed, resetOk });
      })()`, [/status of 401 \(Unauthorized\)/]],
      ['login-token-mode', `(async () => {
        const app = document.querySelector('#app');
        const login = document.querySelector('#login-view');
        const loginForm = document.querySelector('#login-form');
        const tokenField = document.querySelector('#login-token-field');
        const tokenInput = document.querySelector('#login-token');
        const toggle = document.querySelector('#login-token-toggle');
        const submit = document.querySelector('#login-submit');
        const userField = document.querySelector('#login-username-field');
        const passField = document.querySelector('#login-password-field');
        const userInput = document.querySelector('#login-username');
        const passInput = document.querySelector('#login-password');
        const totpField = document.querySelector('#login-totp-field');
        const error = document.querySelector('#login-error');
        const prev = { appHidden: app.hidden, loginHidden: login.hidden };
        app.hidden = true; login.hidden = false;
        error.textContent = '';
        if (!tokenField.hidden) toggle.click();
        const before = tokenField.hidden && !userField.hidden && !passField.hidden
          && userInput.required && passInput.required && !tokenInput.required
          && toggle.textContent.trim() === '使用单次登录令牌' && submit.textContent.trim() === '登录';
        toggle.click(); await new Promise(r => setTimeout(r, 60));
        const tokenOn = !tokenField.hidden && userField.hidden && passField.hidden && totpField.hidden
          && !userInput.required && !passInput.required && tokenInput.required
          && toggle.textContent.trim() === '使用管理员账号密码登录' && submit.textContent.trim() === '使用令牌登录';
        tokenInput.value = 'not-a-real-token';
        loginForm.requestSubmit();
        await new Promise(r => setTimeout(r, 200));
        const invalidError = error.textContent;
        const invalidOk = invalidError.length > 0 && !tokenField.hidden && document.activeElement === tokenInput;
        toggle.click(); await new Promise(r => setTimeout(r, 60));
        const tokenOff = tokenField.hidden && !userField.hidden && !passField.hidden
          && userInput.required && passInput.required && !tokenInput.required
          && tokenInput.value === '' && error.textContent === ''
          && toggle.textContent.trim() === '使用单次登录令牌' && submit.textContent.trim() === '登录';
        app.hidden = prev.appHidden; login.hidden = prev.loginHidden;
        const ok = before && tokenOn && invalidOk && tokenOff;
        return JSON.stringify({ ok, before, tokenOn, invalidOk, invalidError, tokenOff });
      })()`, [/status of 401 \(Unauthorized\)/]],
      ['pool-watermarks', `(async () => {
        const { goPage } = window.__rv.core;
        const res = await fetch('/api/status', { credentials: 'same-origin' });
        const payload = (await res.json()).data || {};
        const services = payload.services || {};
        const keys = ['openvpn', 'l2tp', 'wireguard'];
        const apiOk = keys.every((k) => {
          const s = services[k] || {};
          return Number(s.pool_total) > 0 && Number(s.pool_used) >= 0 && Number(s.pool_used) <= Number(s.pool_total)
            && Number(s.pool_free) === Number(s.pool_total) - Number(s.pool_used)
            && typeof s.pool_percent === 'number'
            && s.pool_scope === (k === 'wireguard' ? 'allocated' : 'online');
        });
        goPage('overview'); await new Promise(r => setTimeout(r, 400));
        const cards = Array.from(document.querySelectorAll('#pool-grid .pool-card'));
        const cardOk = cards.length === 3 && cards.every((el) => {
          const k = el.getAttribute('data-pool-service');
          const s = services[k] || {};
          const bar = el.querySelector('.pool-track');
          const usage = (el.querySelector('.pool-usage')?.textContent || '').replace(/\s+/g, ' ').trim();
          const scope = s.pool_scope === 'allocated' ? '已分配' : '在线占用';
          const want = scope + ' ' + s.pool_used + ' / ' + s.pool_total + ' · 剩余 ' + s.pool_free;
          return !!bar && Number(bar.getAttribute('aria-valuenow')) === Math.round(Number(s.pool_percent) || 0) && usage === want;
        });
        goPage('services'); await new Promise(r => setTimeout(r, 400));
        const meters = Array.from(document.querySelectorAll('.service-card .pool-inline'));
        const meterOk = meters.length === 3 && meters.every((el) => !!el.querySelector('.pool-track'));
        const ok = apiOk && cardOk && meterOk;
        return JSON.stringify({ ok, apiOk, cardOk, meterOk, cards: cards.length, meters: meters.length });
      })()`],
      ['confirm-dialog', `(async () => {
        const { confirmDialog } = window.__rv.main;
        confirmDialog('冒烟测试确认', '仅用于检查确认弹窗能否正常显示和关闭。', '确认');
        await new Promise(r => setTimeout(r, 120));
        const open = document.querySelector('#confirm-dialog').open;
        document.querySelector('#confirm-cancel').click();
        await new Promise(r => setTimeout(r, 80));
        return JSON.stringify({ ok: open && !document.querySelector('#confirm-dialog').open, open });
      })()`]
    ];
    for (const [name, script, allowedErrors] of interactions) {
      cdp.errors.length = 0;
      const raw = await cdp.eval(script);
      const parsed = JSON.parse(raw);
      if (!parsed.ok) fail(`interaction/${name}: ${raw}`);
      else console.log(`ok   interaction/${name}${parsed.skipped ? ' (' + parsed.skipped + ')' : ''}`);
      const unexpected = cdp.errors.filter((e) => !(allowedErrors || []).some((re) => re.test(e)));
      if (unexpected.length) fail(`interaction/${name}: JS errors: ${unexpected.slice(0, 2).join(' | ')}`);
    }
  } finally {
    chrome.kill('SIGKILL');
    fs.rmSync(profile, { recursive: true, force: true });
  }
  if (failed) { console.error(`\n${failed} live UI check(s) failed.`); process.exitCode = 1; }
  else console.log('\nLive UI smoke passed.');
}

main().catch((err) => { console.error(err.message || err); process.exitCode = 1; });
