#!/usr/bin/env node
// Dependency-free visual regression smoke test for the RouterVPN panel.
// Requires google-chrome/chromium and a running panel (default http://127.0.0.1:8080/).
// Usage:
//   node dev/ui-regression.mjs                 # compare against docs/ui-baseline
//   UPDATE_UI_BASELINE=1 node dev/ui-regression.mjs   # create/update baseline
//   UI_BASE_URL=http://host:8080/ node dev/ui-regression.mjs

import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import net from 'node:net';
import zlib from 'node:zlib';
import { spawn } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import { installModuleBridge } from './ui-modules.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));
const root = path.resolve(here, '..');
const baseUrl = process.env.UI_BASE_URL || 'http://127.0.0.1:8080/';
const update = process.env.UPDATE_UI_BASELINE === '1';
const pixelTolerance = Number(process.env.UI_PIXEL_TOLERANCE ?? 3);
const maxDiffRatio = Number(process.env.UI_MAX_DIFF_RATIO ?? 0.001);
const baselineDir = path.join(root, 'docs', 'ui-baseline');
const actualDir = path.join(here, 'ui-actual');
const fixture = fs.readFileSync(path.join(here, 'ui-fixture.js'), 'utf8');
const fixedNow = 1766456400000;
const fixedNowSec = Math.floor(fixedNow / 1000);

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
  constructor(wsUrl) {
    this.ws = new WebSocket(wsUrl);
    this.seq = 1;
    this.pending = new Map();
    this.ready = new Promise((resolve, reject) => {
      this.ws.onopen = () => resolve();
      this.ws.onerror = () => reject(new Error('CDP websocket error'));
    });
    this.ws.onmessage = (ev) => {
      const msg = JSON.parse(ev.data);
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
    if (result.exceptionDetails) throw new Error(result.exceptionDetails.text || 'evaluation failed');
    return result.result ? result.result.value : undefined;
  }
}

function mockSystem() {
  const history = [];
  for (let i = 0; i < 60; i++) {
    history.push({
      time: fixedNowSec - (59 - i) * 2,
      cpu_percent: 18 + (i % 9),
      mem_percent: 42 + (i % 4) * 0.5,
      swap_percent: 2.5,
      disk_percent: 37.2,
      tcp_connections: 88 + (i % 5),
      udp_connections: 14 + (i % 3),
      interfaces: { eth0: { rx_bps: 120000 + i * 800, tx_bps: 45000 + i * 300 } }
    });
  }
  return {
    time: fixedNowSec,
    hostname: 'vps-test',
    uptime_seconds: 421000,
    load: [0.31, 0.24, 0.18],
    cpu_cores: 2,
    cpu_percent: 24.5,
    mem_total: 1017118720,
    mem_used: 431227904,
    mem_percent: 42.4,
    swap_total: 0,
    swap_used: 0,
    swap_percent: 0,
    disk_total: 12884901888,
    disk_used: 4792193024,
    disk_percent: 37.2,
    tcp_connections: 91,
    udp_connections: 16,
    panel_uptime_seconds: 38400,
    panel_memory_bytes: 48234496,
    goroutines: 41,
    ipv4: ['203.0.113.10'],
    ipv6: [],
    interfaces: [{
      name: 'eth0', role: 'WAN', state: 'up', up: true, ipv4: ['203.0.113.10/24'],
      mac: '52:54:00:12:34:56', speed_mbps: 1000, rx_bps: 168000, tx_bps: 63000,
      rx_bytes: 734003200, tx_bytes: 241172480
    }],
    history
  };
}

const system = mockSystem();
function paeth(a, b, c) {
  const p = a + b - c;
  const pa = Math.abs(p - a), pb = Math.abs(p - b), pc = Math.abs(p - c);
  if (pa <= pb && pa <= pc) return a;
  if (pb <= pc) return b;
  return c;
}

function decodePng(buf) {
  if (buf.length < 24 || buf.toString('ascii', 1, 4) !== 'PNG') throw new Error('not a PNG');
  let off = 8, width = 0, height = 0, bitDepth = 0, colorType = 0;
  const idat = [];
  while (off + 8 <= buf.length) {
    const len = buf.readUInt32BE(off);
    const type = buf.toString('ascii', off + 4, off + 8);
    const data = buf.subarray(off + 8, off + 8 + len);
    off += 12 + len;
    if (type === 'IHDR') {
      width = data.readUInt32BE(0); height = data.readUInt32BE(4);
      bitDepth = data[8]; colorType = data[9];
      if (data[12] !== 0) throw new Error('interlaced PNG unsupported');
    } else if (type === 'IDAT') idat.push(data);
    else if (type === 'IEND') break;
  }
  if (bitDepth !== 8 || (colorType !== 2 && colorType !== 6)) throw new Error('unsupported PNG format');
  const bpp = colorType === 6 ? 4 : 3;
  const stride = width * bpp;
  const raw = zlib.inflateSync(Buffer.concat(idat));
  if (raw.length < (stride + 1) * height) throw new Error('truncated PNG data');
  const out = Buffer.alloc(stride * height);
  for (let y = 0; y < height; y++) {
    const filter = raw[y * (stride + 1)];
    const rowStart = y * (stride + 1) + 1;
    const curStart = y * stride;
    const prevStart = (y - 1) * stride;
    for (let x = 0; x < stride; x++) {
      const rawVal = raw[rowStart + x];
      const a = x >= bpp ? out[curStart + x - bpp] : 0;
      const b = y > 0 ? out[prevStart + x] : 0;
      const c = x >= bpp && y > 0 ? out[prevStart + x - bpp] : 0;
      let val = rawVal;
      if (filter === 1) val += a;
      else if (filter === 2) val += b;
      else if (filter === 3) val += Math.floor((a + b) / 2);
      else if (filter === 4) val += paeth(a, b, c);
      out[curStart + x] = val & 255;
    }
  }
  return { width, height, bpp, data: out };
}

function comparePng(expected, actual) {
  const A = decodePng(expected), B = decodePng(actual);
  if (A.width !== B.width || A.height !== B.height) {
    return { different: true, changed: Infinity, total: A.width * A.height, maxDiff: 255, reason: 'dimensions' };
  }
  const total = A.width * A.height;
  let changed = 0, maxDiff = 0;
  for (let i = 0; i < total; i++) {
    const ai = i * A.bpp, bi = i * B.bpp;
    const d = Math.max(
      Math.abs(A.data[ai] - B.data[bi]),
      Math.abs(A.data[ai + 1] - B.data[bi + 1]),
      Math.abs(A.data[ai + 2] - B.data[bi + 2])
    );
    if (d > maxDiff) maxDiff = d;
    if (d > pixelTolerance) changed++;
  }
  const different = changed > total * maxDiffRatio;
  return { different, changed, total, maxDiff };
}

const pages = ['overview', 'users', 'billing', 'services', 'connections', 'logs', 'settings'];
const themes = ['light', 'dark', 'ultra'];
const cases = [];
for (const theme of themes) {
  for (const page of pages) cases.push({ name: `desktop-${theme}-${page}`, width: 1440, height: 1000, theme, page });
}
for (const page of pages) cases.push({ name: `mobile-light-${page}`, width: 390, height: 844, mobile: true, theme: 'light', page });
for (const theme of themes) {
  for (const drawer of ['user-detail', 'user-add']) {
    cases.push({ name: `desktop-${theme}-${drawer}`, width: 1440, height: 1000, theme, page: 'users', drawer });
  }
  for (const tab of ['billing', 'credentials']) {
    cases.push({ name: `desktop-${theme}-user-detail-${tab}`, width: 1440, height: 1000, theme, page: 'users', drawer: 'user-detail', tab });
  }
  for (const dialog of ['command', 'command-filtered', 'confirm', 'history', 'rule-add']) {
    cases.push({ name: `desktop-${theme}-dialog-${dialog}`, width: 1440, height: 1000, theme, page: dialog === 'rule-add' ? 'billing' : 'overview', dialog });
  }
}
cases.push({ name: 'mobile-light-user-detail', width: 390, height: 844, mobile: true, theme: 'light', page: 'users', drawer: 'user-detail' });
cases.push({ name: 'mobile-light-user-add', width: 390, height: 844, mobile: true, theme: 'light', page: 'users', drawer: 'user-add' });
cases.push({ name: 'mobile-light-dialog-command', width: 390, height: 844, mobile: true, theme: 'light', page: 'overview', dialog: 'command' });
cases.push({ name: 'mobile-light-dialog-confirm', width: 390, height: 844, mobile: true, theme: 'light', page: 'overview', dialog: 'confirm' });

async function main() {
  fs.mkdirSync(baselineDir, { recursive: true });
  fs.mkdirSync(actualDir, { recursive: true });
  const port = await freePort();
  const profile = fs.mkdtempSync(path.join(os.tmpdir(), 'rv-ui-regression-'));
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
    const cdp = new CDP(target.webSocketDebuggerUrl);
    await cdp.ready;
    await cdp.send('Page.enable');
    await cdp.send('Runtime.enable');
    const preload = `Date.now = () => ${fixedNow}; window.setInterval = () => 0; (() => { const orig = window.setTimeout; window.setTimeout = (fn, ms, ...args) => (ms >= 2000 ? 0 : orig(fn, ms, ...args)); })();`;
    await cdp.send('Page.addScriptToEvaluateOnNewDocument', { source: preload });

    let changed = 0;
    for (const item of cases) {
      await cdp.send('Emulation.setDeviceMetricsOverride', {
        width: item.width, height: item.height, deviceScaleFactor: 1, mobile: !!item.mobile
      });
      await cdp.send('Page.navigate', { url: baseUrl });
      for (let i = 0; i < 80; i++) {
        const ready = await cdp.eval(`document.readyState === 'complete' && location.origin === ${JSON.stringify(new URL(baseUrl).origin)}`);
        if (ready) break;
        await sleep(100);
      }
      await sleep(650);
      await installModuleBridge(cdp);
      // 回归环境没有登录态；抽屉打开后会自动请求普通接口（例如爱快向导），
      // 401 会触发 showLogin() 把 fixture 渲染好的页面换回登录页。这里统一
      // 返回空数据，保证回归只验证前端渲染、不受后台接口影响。
      await cdp.eval(`(() => {
        window.fetch = (input) => {
          const url = typeof input === 'string' ? input : (input && input.url) || '';
          const body = url.includes('/api/') ? { data: {} } : {};
          return Promise.resolve(new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } }));
        };
        return 'ok';
      })()`);
      await cdp.eval(`(() => {
        const S = window.__rv.core.S;
        ${fixture}
        return 'ok';
      })()`);
      const renderExpr = `(() => {
        const { S, render } = window.__rv.core;
        const { renderHistoryGrid, applyTheme, syncDashboardUI } = window.__rv.dashboard;
        const { syncEventRows } = window.__rv.views;
        const { openDrawer } = window.__rv.drawer;
        const { openCommand, renderCommandResults, confirmDialog } = window.__rv.main;
        const { openRuleDrawer } = window.__rv.viewsBilling;
        applyTheme(${JSON.stringify(item.theme)});
        S.theme = ${JSON.stringify(item.theme)};
        S.system = ${JSON.stringify(system)};
        document.querySelector('#login-view').hidden = true;
        document.querySelector('#app').hidden = false;
        document.querySelector('#account-name').textContent = S.user || 'admin';
        S.page = ${JSON.stringify(item.page)};
        render();
        if (S.page === 'overview') syncDashboardUI();
        if (S.page === 'logs') syncEventRows();
        const drawerCase = ${JSON.stringify(item.drawer || '')};
        const dialogCase = ${JSON.stringify(item.dialog || '')};
        if (drawerCase === 'user-detail') {
          document.querySelector('[data-open-user]').click();
          const tab = ${JSON.stringify(item.tab || '')};
          if (tab) document.querySelector('[data-drawer-tab="' + tab + '"]').click();
        } else if (drawerCase === 'user-add') {
          openDrawer('add');
          const nameInput = document.querySelector('#new-user-name');
          const passInput = document.querySelector('#new-user-password');
          const pskInput = document.querySelector('#new-user-l2tp-psk');
          if (nameInput) nameInput.value = 'newuser01';
          if (passInput) passInput.value = 'DemoPass1234';
          if (pskInput) pskInput.value = 'DemoPSK-12345678';
        } else if (dialogCase === 'command') {
          openCommand();
        } else if (dialogCase === 'command-filtered') {
          openCommand();
          const commandInput = document.querySelector('#command-input');
          if (commandInput) commandInput.value = 'zhangsan';
          renderCommandResults();
        } else if (dialogCase === 'confirm') {
          confirmDialog('删除用户 zhangsan？', '该用户的所有协议凭据、WireGuard 密钥和配置都会被移除，无法撤销。', '删除用户');
        } else if (dialogCase === 'history') {
          const hd = document.querySelector('#history-dialog');
          if (hd && !hd.open) hd.showModal();
          S.history.range = '1h';
          S.history.loading = false;
          S.history.error = '';
          S.history.resolution = 60;
          S.history.points = Array.from({ length: 16 }, (_, i) => ({
            t: ${fixedNowSec} - (15 - i) * 60,
            cpu: 20 + (i % 6), mem: 42 + (i % 3), swap: 2.4, disk: 37.2,
            tcp: 78 + i % 4, udp: 12 + i % 3, rx: 120000 + i * 2500,
            tx: 45000 + i * 1200, load1: 0.28 + (i % 3) * 0.03,
            load5: 0.22, load15: 0.18, panel_memory: 48234496
          }));
          renderHistoryGrid();
        } else if (dialogCase === 'rule-add') {
          openRuleDrawer('add');
        }
        const style = document.createElement('style');
        style.textContent = '*,*::before,*::after{animation:none!important;transition:none!important;caret-color:transparent!important}';
        document.head.appendChild(style);
        return 'ok';
      })()`;
      await cdp.eval(renderExpr);
      await sleep(250);
      const shot = await cdp.send('Page.captureScreenshot', { format: 'png' });
      const png = Buffer.from(shot.data, 'base64');
      const baselinePath = path.join(baselineDir, `${item.name}.png`);
      const actualPath = path.join(actualDir, `${item.name}.png`);
      if (update || !fs.existsSync(baselinePath)) {
        fs.writeFileSync(baselinePath, png);
        console.log(`baseline ${item.name}`);
        continue;
      }
      const expected = fs.readFileSync(baselinePath);
      const result = comparePng(expected, png);
      if (!result.different) {
        if (fs.existsSync(actualPath)) fs.unlinkSync(actualPath);
        const note = result.changed ? ` (${result.changed} px within tolerance, max Δ${result.maxDiff})` : '';
        console.log(`ok       ${item.name}${note}`);
      } else {
        fs.writeFileSync(actualPath, png);
        changed++;
        console.log(`CHANGED  ${item.name}: ${result.changed}/${result.total} px, max Δ${result.maxDiff} -> ${actualPath}`);
      }
    }
    if (changed > 0) {
      console.error(`\n${changed} screenshot(s) changed. Inspect dev/ui-actual, then run UPDATE_UI_BASELINE=1 if intentional.`);
      process.exitCode = 1;
    } else {
      console.log('\nUI visual regression passed.');
    }
  } finally {
    chrome.kill('SIGKILL');
    fs.rmSync(profile, { recursive: true, force: true });
  }
}

main().catch((err) => {
  console.error(err.message || err);
  process.exit(1);
});
