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
    const login = await cdp.eval(`(async () => { const r = await fetch('/api/auth/login', { method: 'POST', headers: { 'Content-Type': 'application/json' }, credentials: 'same-origin', body: JSON.stringify({ username: ${JSON.stringify(user)}, password: ${JSON.stringify(password)} }) }); return r.status; })()`);
    if (login !== 200) throw new Error(`login returned ${login}`);
    await cdp.send('Page.navigate', { url: baseUrl });
    for (let i = 0; i < 100; i++) { if (await cdp.eval(`document.readyState === 'complete'`)) break; await sleep(100); }
    let loggedIn = false;
    for (let i = 0; i < 50; i++) {
      loggedIn = await cdp.eval(`!!(S.user && document.querySelector('#app') && !document.querySelector('#app').hidden && document.querySelector('#login-view').hidden)`);
      if (loggedIn) break;
      await sleep(150);
    }
    if (!loggedIn) throw new Error('panel did not reach authenticated view');
    await cdp.eval(`document.title = document.title`).catch(() => {});
    for (const mode of [
      { label: 'desktop', width: 1440, height: 1000, mobile: false },
      { label: 'mobile', width: 390, height: 844, mobile: true }
    ]) {
      await cdp.send('Emulation.setDeviceMetricsOverride', { width: mode.width, height: mode.height, deviceScaleFactor: 1, mobile: mode.mobile });
      for (const page of pages) {
        cdp.errors.length = 0;
        await cdp.eval(`goPage(${JSON.stringify(page)}); 'ok'`);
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
  } finally {
    chrome.kill('SIGKILL');
    fs.rmSync(profile, { recursive: true, force: true });
  }
  if (failed) { console.error(`\n${failed} live UI check(s) failed.`); process.exitCode = 1; }
  else console.log('\nLive UI smoke passed.');
}

main().catch((err) => { console.error(err.message || err); process.exitCode = 1; });
