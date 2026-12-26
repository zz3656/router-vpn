import { DEFAULT_SERVICE_PORTS } from './pure.js';
import { S } from './core.js';

function generateRandomPassword(length = 16) {
  const groups = ['ABCDEFGHJKLMNPQRSTUVWXYZ', 'abcdefghijkmnopqrstuvwxyz', '23456789'];
  const all = groups.join('');
  const out = [];
  const rnd = (n) => {
    const arr = new Uint32Array(1);
    crypto.getRandomValues(arr);
    return arr[0] % n;
  };
  for (const g of groups) out.push(g[rnd(g.length)]);
  while (out.length < length) out.push(all[rnd(all.length)]);
  for (let i = out.length - 1; i > 0; i--) {
    const j = rnd(i + 1);
    [out[i], out[j]] = [out[j], out[i]];
  }
  return out.join('');
}

function generateRandomUsername(length = 8) {
  const letters = 'abcdefghjkmnpqrstuvwxyz';
  const chars = letters + '23456789';
  const rnd = (n) => {
    const arr = new Uint32Array(1);
    crypto.getRandomValues(arr);
    return arr[0] % n;
  };
  const existing = new Set((S.users || []).map((u) => String(u.username || '').toLowerCase()));
  for (let attempt = 0; attempt < 100; attempt++) {
    let name = letters[rnd(letters.length)];
    while (name.length < length) name += chars[rnd(chars.length)];
    if (!existing.has(name)) return name;
  }
  return 'user' + String(Date.now()).slice(-6);
}

function generateRandomPSK(length = 32) {
  const chars = 'ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789';
  const rnd = (n) => {
    const arr = new Uint32Array(1);
    crypto.getRandomValues(arr);
    return arr[0] % n;
  };
  let out = '';
  while (out.length < length) out += chars[rnd(chars.length)];
  return out;
}

function generateRandomPort(service, currentPort) {
  const commonPorts = new Set([
    20, 21, 22, 23, 25, 53, 67, 68, 69, 80, 110, 123, 143, 389, 443, 465, 587, 636, 993, 995,
    1080, 1433, 1521, 1702, 1723, 1883, 2049, 2181, 2375, 2376, 3000, 3128, 3306,
    3389, 4443, 4500, 5000, 5432, 5672, 5900, 6379, 6443, 7000, 7890, 7897, 8000, 8008, 8080,
    8081, 8443, 8888, 9000, 9090, 9200, 9300, 9418, 10000, 10086, 10443, 11211, 12345, 20000,
    27017, 30000, 40000, 50000, 60000,
    ...Object.values(DEFAULT_SERVICE_PORTS)
  ]);
  const services = (S.status && S.status.services) || {};
  const used = new Set();
  for (const [key, svc] of Object.entries(services)) {
    if (key !== service && svc && Number(svc.port)) used.add(Number(svc.port));
  }
  if (Number(currentPort)) used.add(Number(currentPort));
  const rnd = (n) => {
    const arr = new Uint32Array(1);
    crypto.getRandomValues(arr);
    return arr[0] % n;
  };
  const isUncommon = (port) => {
    const s = String(port);
    if (commonPorts.has(port) || used.has(port)) return false;
    if (/(.)\1\1/.test(s)) return false;
    if (/(012|123|234|345|456|567|678|789|987|876|765|654|543|432|321|210)/.test(s)) return false;
    if (/(00|11|22|33|44|55|66|77|88|99)$/.test(s)) return false;
    if (port % 1000 === 0 || port % 100 === 0) return false;
    return true;
  };
  for (let i = 0; i < 500; i++) {
    const port = 10000 + rnd(50000); // 5 位端口：10000-59999
    if (isUncommon(port)) return port;
  }
  for (let port = 10001; port < 60000; port += 2) {
    if (isUncommon(port)) return port;
  }
  return 28471;
}

export {
  generateRandomPassword,
  generateRandomUsername,
  generateRandomPSK,
  generateRandomPort,
};
