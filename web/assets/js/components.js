// Shared UI helpers used by the panel views. These return HTML strings so they
// work with the existing no-build, embedded static frontend.
function uiSummaryStrip(items, className, ariaLabel) {
  const cls = ['summary-strip', className || ''].filter(Boolean).join(' ');
  const attrs = ariaLabel ? ` aria-label="${esc(ariaLabel)}"` : '';
  const cells = (items || []).map((item) => {
    const value = item.html !== undefined ? item.html : esc(String(item.value));
    return `<div class="summary-item"><div class="label">${esc(item.label)}</div><div class="value">${value}</div></div>`;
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

function uiStatusBadge(text, cls, title) {
  const titleAttr = title ? ` title="${esc(title)}"` : '';
  return `<span class="badge ${esc(cls || '')}"${titleAttr}>${esc(text)}</span>`;
}

function uiEmptyState(title, body) {
  return `<div class="empty"><strong>${esc(title)}</strong>${esc(body)}</div>`;
}
