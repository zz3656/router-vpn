// Shared UI helpers used by the panel views. These return HTML strings so they
// work with the existing no-build, embedded static frontend.

import { esc } from './pure.js';

function uiSummaryStrip(items, className, ariaLabel) {
  const cls = ['summary-strip', className || ''].filter(Boolean).join(' ');
  const attrs = ariaLabel ? ` aria-label="${esc(ariaLabel)}"` : '';
  const cells = (items || []).map((item) => {
    return `<div class="summary-item"><div class="label">${esc(item.label)}</div><div class="value">${esc(String(item.value))}</div></div>`;
  }).join('');
  return `<section class="${cls}"${attrs}>${cells}</section>`;
}

function uiFilterChips(items, active, dataAttr, ariaLabel) {
  const attrs = ariaLabel ? ` aria-label="${esc(ariaLabel)}"` : '';
  const buttons = (items || []).map((item) => {
    const count = item.count !== undefined ? ` <span>${esc(String(item.count))}</span>` : '';
    const pressed = active === item.value ? 'true' : 'false';
    return `<button type="button" class="filter-chip" ${dataAttr}="${esc(item.value)}" aria-pressed="${pressed}">${esc(item.label)}${count}</button>`;
  }).join('');
  return `<div class="filter-chips" role="group"${attrs}>${buttons}</div>`;
}


export {
  uiSummaryStrip,
  uiFilterChips,
};
