// Shared helper for the browser UI checks: import the panel's ES modules from
// the page under test and expose them under window.__rv (test-only bridge).
export const panelModules = [
  ['components', 'components'],
  ['pure', 'pure'],
  ['core', 'core'],
  ['dashboard', 'dashboard'],
  ['views', 'views'],
  ['viewsBilling', 'views-billing'],
  ['viewsServices', 'views-services'],
  ['drawer', 'drawer'],
  ['setup', 'setup'],
  ['main', 'main'],
];

export async function installModuleBridge(cdp) {
  const entries = JSON.stringify(panelModules);
  const result = await cdp.eval(`(async () => {
    const entries = ${entries};
    const mods = await Promise.all(entries.map(([, name]) => import('/assets/js/' + name + '.js')));
    window.__rv = Object.fromEntries(entries.map(([alias], i) => [alias, mods[i]]));
    return 'ok';
  })()`);
  if (result !== 'ok') throw new Error('failed to install UI module bridge');
}
