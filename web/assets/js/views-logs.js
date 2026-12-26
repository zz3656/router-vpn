import { uiSummaryStrip, uiFilterChips } from './components.js';
import { esc, fmtTime } from './pure.js';
import { S, $ } from './core.js';
import { EVENT_CATEGORY_LABELS, eventList } from './dashboard.js';

function filteredEvents() {
  const query = S.eventQuery.trim().toLowerCase();
  return S.events.filter((e) => {
    if (S.eventFilter !== 'all' && e.level !== S.eventFilter) return false;
    const category = e.category || 'system';
    if (S.eventCategory !== 'all' && category !== S.eventCategory) return false;
    const haystack = `${e.message || ''} ${e.details || ''} ${EVENT_CATEGORY_LABELS[category] || category}`.toLowerCase();
    if (query && !haystack.includes(query)) return false;
    return true;
  });
}

function renderLogs() {
  const counts = { all: (S.events || []).length, info: 0, warn: 0, error: 0 };
  (S.events || []).forEach((e) => { if (counts[e.level] !== undefined) counts[e.level]++; });
  const levels = [['all', '全部'], ['info', '信息'], ['warn', '警告'], ['error', '错误']];
  const levelChips = uiFilterChips(levels.map(([value, label]) => ({ value, label, count: counts[value] })), S.eventFilter, 'data-event-level', '按事件级别筛选');
  const categoryOptions = Object.entries(EVENT_CATEGORY_LABELS)
    .map(([value, label]) => `<option value="${value}" ${S.eventCategory === value ? 'selected' : ''}>${label}</option>`).join('');
  const latestEvent = (S.events || [])[0];
  const logSummary = uiSummaryStrip([
    { label: '事件总数', value: `${counts.all} 条` },
    { label: '警告', value: `${counts.warn} 条` },
    { label: '错误', value: `${counts.error} 条` },
    { label: '最近事件', value: latestEvent ? fmtTime(latestEvent.time) : '—' }
  ], 'log-summary', '日志概览');
  return `${logSummary}${levelChips}
    <div class="toolbar">
      <select id="event-category" aria-label="筛选事件分类">${categoryOptions}</select>
      <div class="search"><input id="event-search" type="search" placeholder="搜索事件内容或详情" value="${esc(S.eventQuery)}" aria-label="搜索事件"></div>
      <span class="count" id="event-count"></span>
    </div>
    <div id="event-log"></div>
    <details class="section-fold">
      <summary>说明：事件存储与保留策略<span class="subtle">展开查看</span></summary>
      <div class="subtle" style="padding-bottom:14px">事件持久化在服务端 events.json，保留最近 1000 条；包含级别、分类、时间和服务端结构化详情（客户端、隧道 IP、接口、来源地址、流量计数等）。</div>
    </details>`;
}

function syncEventRows() {
  const target = $('#event-log');
  if (!target) return;
  const events = filteredEvents();
  target.innerHTML = eventList(events, 1000, '没有匹配的事件', '调整级别、分类或搜索条件。');
  const count = $('#event-count');
  if (count) count.textContent = `${events.length} / ${S.events.length} 条事件`;
}

export {
  filteredEvents,
  renderLogs,
  syncEventRows,
};
