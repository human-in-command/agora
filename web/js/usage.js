/*
 * Agora v2 — the user's interface, usage.js: the "Consumption" screen, one subscription at a
 * time. Subscription sidebar, KPI figures, and breakdown rings live in `usage-panels.js`;
 * pure math lives in `usage-pure.js`, `quota-forecast-pure.js`, and `filter-bar-pure.js`.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { tn, tp } from './i18n-pure.js';
import { formatHourMinute, formatInteger, formatShortDay, formatShortDayTime } from './formats-pure.js';
import { $, ago, api, afterAction, appendAll, modelBadge, clear, errorBox, h, modelLabel, doSessionName } from './core.js';
import { threadAAddStrip, handoffNoteStrip, handoffStrip, renameStrip, terminateStrip, menuButton,
  sessionItems, readSessions, forgetSessions, openThreadWith } from './session-actions.js';
import { CHART_SLOTS, USAGE_WINDOWS, apiPriceSplit, assignSlots, axisTimes, axisTop, baseModel, cacheRewriteBadge,
  cacheRewriteSignal, cachedShares, countCacheRewrites, drilldownDims, effectiveReasoning, expandByReasoning,
  filterUsageRows, fmtPart, fmtUsage, fmtUsd, groupRows, launchLevelLabel, modelReasoningKey, modelReasoningLabel,
  priceSummary, providerSlots, reasoningAboveValues, reasoningFilterLabel, rowsInBar, sessionLaunchLevel,
  sessionModelReasoningKeys, sessionReasoningLevels, sessionReasoningSummary, streamLayers, sumRows,
  usageBars } from './usage-pure.js';
import { applyFilters, hasFilters, pruneFilters, toggleValue } from './filter-bar-pure.js';
import { choiceChips, createFilterBar } from './filter-bar.js';
import { streamChart } from './charts.js';
import { providerName } from './outils.js';
import { DATE_PRICES } from './api-prices.js';
import { t as tr } from './i18n.js';
import { computeSubscriptions, partialBadge, renderUsageFigures, renderUsageRings,
  renderUsageSide } from './usage-panels.js';

const WINDOW_STORE = 'agora.conso.fenetre'; // the window, per browser
const SPLIT_STORE = 'agora.conso.decoupe'; // what the chart and the list split by
const QUOTAS_EVERY_MS = 60e3;
const FIRST = 10; // who consumed most: the rest on demand
const LIMIT = 50; // the rows of the table: filters bring back the rest

function readStore(key) { try { return localStorage.getItem(key); } catch (e) { return null; } }
function writeStore(key, v) {
  try { localStorage.setItem(key, v); } catch (e) { /* storage refused: in memory */ }
}

let usage = null;
let quotas = null;
let quotasRead = null;
const storedWindow = readStore(WINDOW_STORE);
let window = USAGE_WINDOWS.includes(storedWindow) ? storedWindow : '24h';
let filters = {};
let chosen = null;
let split = readStore(SPLIT_STORE);
let wholeList = false;
let detail = false;
let picked = null;
let openOnly = false;
let held = {};
let stripEl = null;
let frame = null;

function view() { return $('#view-consommation'); }

// -- reading ------------------------------------------------------------------------------

/**
 * Loads the current window; a missed read keeps the display as it is. The 20 s heartbeat
 * does not redraw under an open strip.
 */
export async function loadUsage(full, opts) {
  const el = view();
  if (!el) return;
  if (!full && (stripEl || pointing())) return;
  const wanted = window;
  try {
    if (!quotasRead) quotasRead = readQuotas(opts).finally(() => { quotasRead = null; });
    const u = await api('GET', `/api/v3/ui/usage?window=${wanted}`, undefined, opts);
    if (wanted !== window) return;
    usage = u;
  } catch (e) {
    if (e && e.status === 401) return;
    if (!usage) { frame = null; clear(el).appendChild(errorBox(e)); return; }
  }
  render();
}

function pointing() {
  return !!(frame && matchMedia('(hover: hover)').matches && frame.body.querySelector('.ch-plot:hover'));
}

async function readQuotas(opts) {
  if (quotas && Date.now() - quotas.at < QUOTAS_EVERY_MS) return;
  const awaited = api('GET', '/api/v3/ui/quotas/forecast', undefined, opts).catch(() => null);
  try {
    const q = await api('GET', '/api/v3/ui/quotas', undefined, opts);
    quotas = { accounts: q.tool_accounts || [], forecasts: quotas ? quotas.forecasts : undefined, at: 0 };
  } catch (e) { return; }
  drawQuotas();
  const forecasts = await awaited;
  if (forecasts) Object.assign(quotas, { forecasts, at: Date.now() });
  else quotas.forecasts = quotas.forecasts || null;
  drawQuotas();
}

function drawQuotas() {
  if (usage && frame && view() && view().contains(frame.body)) renderSide();
}

afterAction('consommation', () => { forgetSessions(); loadUsage(true); });
globalThis.addEventListener('agora:context-filter', async () => {
  if (!usage || !view()) return;
  await loadUsage(true);
  filters = pruneFilters(usage.sessions, filterDims(), filters);
  if (!subscriptions().some((s) => s.key === chosen)) chosen = null;
  render();
});
globalThis.addEventListener('agora:lang', () => { if (usage && frame) { frame = null; render(); } });

// -- what can be filtered -----------------------------------------------------------------

const sessionTitle = (s) => s.role || s.agent || tp('ss.session_n', { id: s.id });

function rowOf(id) { return (usage.sessions || []).find((s) => s.id === id); }

function threadTitle(id) {
  const s = (usage.sessions || []).find((r) => r.thread_id === id && r.thread_subject);
  return s ? s.thread_subject : `#${id}`;
}

function dims() {
  return [
    { key: 'session', label: tr('usage.session'), of: (s) => s.id,
      name: (id) => { const s = rowOf(id); return s ? sessionTitle(s) : tp('ss.session_n', { id }); } },
    { key: 'thread', label: tr('usage.thread'), of: (s) => s.thread_id, name: threadTitle },
    { key: 'agent', label: tr('usage.agent'), of: (s) => s.agent, name: String },
    { key: 'level', label: tr('usage.level'),
      of: sessionLaunchLevel,
      name: (k) => launchLevelLabel(k) || String(k) },
    { key: 'model', label: tr('usage.model'),
      of: (s) => modelReasoningKey(s.model, effectiveReasoning(s)),
      filterOf: sessionModelReasoningKeys,
      name: (k) => modelReasoningLabel(k, modelLabel),
      expanded: true },
    { key: 'reasoning', label: tr('usage.reasoning'),
      of: (s) => effectiveReasoning(s),
      filterOf: sessionReasoningLevels,
      name: String,
      expanded: true },
    { key: 'reasoning_above', label: tr('usage.reasoning_above'),
      of: reasoningAboveValues,
      filterOf: reasoningAboveValues,
      name: (v) => reasoningFilterLabel(v),
      filterOnly: true },
    { key: 'machine', label: tr('usage.machine'), of: (s) => s.machine, name: String },
    { key: 'project', label: tr('usage.repo'), of: (s) => s.repository, name: String },
    { key: 'provider', label: tr('usage.provider'), of: (s) => s.provider, name: providerName },
  ];
}

function filterDims() {
  return dims().filter((d) => d.key !== 'provider').map((d) => (d.filterOf ? { ...d, of: d.filterOf } : d));
}

function splitDims() {
  return dims().filter((d) => !d.filterOnly);
}

function consuming() { return (usage.sessions || []).filter((s) => s.tokens > 0); }

function ofChosen() { return consuming().filter((s) => !chosen || s.provider === chosen); }

function subscriptions() { return computeSubscriptions(quotas, consuming()); }

function setFilters(next) { filters = next; picked = null; render(); }

// -- the screen ---------------------------------------------------------------------------

function layOut(el) {
  const bar = createFilterBar({ onChange: setFilters, gathered: true });
  frame = { bar, side: h('aside', { class: 'co-side' }), body: h('div', { class: 'co-scope' }), dock: h('div') };
  clear(el).appendChild(h('div', { class: 'co-page' },
    h('div', { class: 'co-title' }, h('h1', { text: tr('usage.title') })),
    h('div', { class: 'co-cols' }, frame.side, h('div', { class: 'co-main' }, bar.el, frame.body)),
    frame.dock));
}

function renderSide() {
  renderUsageSide({ sideEl: frame.side, subs: subscriptions(), chosen, quotas, onChoose: choose });
}

function render() {
  const el = view();
  if (!el) return;
  if (!usage) { clear(el).appendChild(h('div', { class: 'empty' }, tr('usage.loading'))); return; }
  if (!frame || !el.contains(frame.body)) layOut(el);
  renderSide();
  const all = ofChosen();
  const fDims = filterDims();
  const sDims = splitDims();
  const offered = drilldownDims(all, sDims, { provider: chosen, level: filters.level });
  const dim = offered.find((d) => d.key === split) || offered.find((d) => d.key === 'agent') || offered[0] || sDims[0];
  frame.bar.update({
    lead: h('div', { class: 'co-lead' },
      choiceChips(USAGE_WINDOWS.map((w) => [w, tr(`usage.win_${w}`)]), window, chooseWindow, tr('usage.window')),
      offered.length > 1 ? choiceChips(offered.map((d) => [d.key, d.label]), dim.key, chooseSplit, tr('usage.split')) : null),
    dims: fDims, rows: all, state: filters,
    weight: (s) => s.tokens, figure: (o) => fmtUsage(o.weight),
  });
  const rows = filterUsageRows(applyFilters(all, fDims, filters), filters).sort((a, b) => b.tokens - a.tokens);
  frame.body.classList.toggle('is-waiting', usage.window !== window);
  appendAll(clear(frame.body), rows.length ? [drilldown(dim, offered), whoAndWhen(rows, dim), more(rows, dim)]
    : [h('div', { class: 'co-nothing' }, h('p', { text: hasFilters(filters) ? tr('usage.empty_filtered') : tr('usage.empty_ring') }))]);
  appendAll(clear(frame.dock), [stripEl ? h('div', { class: 'co-dock' }, stripEl) : null]);
}

function drilldown(dim, offered) {
  const active = Boolean(chosen) || (filters.level && filters.level.length > 0);
  if (!active) return null;
  const targets = ['thread', 'session'].map((k) => offered.find((d) => d.key === k)).filter(Boolean);
  if (!targets.length) return null;
  return h('div', { class: 'co-drill', role: 'group', 'aria-label': tr('usage.drilldown_label') },
    h('span', { class: 'co-drill-label', text: tr('usage.drilldown_label') }),
    targets.map((t) => h('button', {
      class: `co-drill-btn${dim.key === t.key ? ' on' : ''}`,
      type: 'button',
      'aria-pressed': dim.key === t.key ? 'true' : 'false',
      onclick: () => chooseSplit(t.key),
      text: t.label,
    })));
}

function chooseSplit(key) {
  split = key; wholeList = false;
  writeStore(SPLIT_STORE, key);
  render();
}

function chooseWindow(w) {
  if (w === window) return;
  window = w; picked = null;
  writeStore(WINDOW_STORE, w);
  render();
  loadUsage(true);
}

function choose(key) {
  chosen = key; picked = null; wholeList = false;
  filters = pruneFilters(ofChosen(), filterDims(), filters);
  const inSide = frame.side.contains(document.activeElement);
  render();
  if (inSide) frame.side.querySelector('.co-plan.on')?.focus({ preventScroll: true });
}

// -- who, and when ------------------------------------------------------------------------

function slotsFor(dim, rows) {
  if (dim.key === 'provider') return providerSlots(subscriptions().map((s) => s.key));
  const slots = assignSlots(held[dim.key], groupRows(rows, dim.of).map((g) => g.key));
  held[dim.key] = new Map([...(held[dim.key] || []), ...slots]);
  return slots;
}

function barTime(bar) {
  const from = new Date(bar.from), to = new Date(bar.to);
  if (window === '7d') return `${formatShortDayTime(from)} – ${formatHourMinute(to)}`;
  return bar.to - bar.from <= 60e3 ? formatHourMinute(from) : `${formatHourMinute(from)} – ${formatHourMinute(to)}`;
}

function whoAndWhen(rows, dim) {
  const counted = dim.expanded ? expandByReasoning(rows) : rows;
  const slots = slotsFor(dim, counted);
  const bars = usageBars(usage, counted, dim.of, slots);
  const index = picked == null ? -1 : bars.findIndex((b) => b.from === picked);
  return h('div', { class: 'co-two' }, rhythm(bars, dim, slots, index), ranking(counted, dim, slots, bars[index], index));
}

function rhythm(bars, dim, slots, index) {
  if (!bars.length) return null;
  const nameOf = (key) => (key == null ? tp('usage.others') : dim.name(key));
  const start = bars[0].from, end = bars[bars.length - 1].to;
  const since = usage.measured_since ? Date.parse(usage.measured_since) : null;
  const gap = since && since > bars[0].to ? Math.min(1, (since - start) / (end - start)) : 0;

  const tip = (i) => h('div', null,
    h('span', { class: 'ch-tip-t', text: barTime(bars[i]) }),
    h('b', { text: bars[i].total ? fmtUsage(bars[i].total) : tr('usage.nothing') }),
    bars[i].parts.slice(0, CHART_SLOTS + 1).map((p) => h('span', { class: 'ch-tip-l' },
      h('i', { class: `cs-${slots.get(p.key) || 0}` }), h('em', { text: nameOf(p.key) }), h('span', { text: fmtUsage(p.value) }))));

  const top = axisTop(Math.max(...bars.map((b) => b.total)));
  return h('section', { class: 'panel co-rhythm' }, streamChart({
    bars: bars.map((b) => ({ total: b.total, label: `${barTime(b)} : ${fmtUsage(b.total)}` })),
    layers: streamLayers(bars, [...slots.keys(), null], top).map((l) => ({ ...l, slot: slots.get(l.key) || 0 })),
    top, format: fmtUsage,
    ticks: axisTimes(window, start, end).map((ms) => ({ at: (ms - start) / (end - start),
      label: window === '7d' ? formatShortDay(new Date(ms)) : formatHourMinute(new Date(ms)) })),
    gap: gap ? { width: gap, label: tp('usage.no_measure_before', { quand: formatShortDayTime(new Date(since)) }) } : null,
    picked: index >= 0 ? index : null,
    label: tr('usage.rhythm'), tip, onPick: (i) => pick(bars[i].from),
  }));
}

function pick(from) {
  const inChart = !!document.activeElement?.closest('.ch-plot');
  picked = picked === from ? null : from;
  render();
  if (inChart && picked != null) frame.body.querySelector('.ch-bar.on')?.focus({ preventScroll: true });
}

function ranking(rows, dim, slots, bar, index) {
  const counted = bar ? rowsInBar(rows, index) : rows;
  const total = sumRows(counted).tokens;
  const groups = groupRows(counted, dim.of);
  const names = new Map();
  for (const g of groups) names.set(dim.name(g.key), (names.get(dim.name(g.key)) || 0) + 1);
  const shown = wholeList ? groups : groups.slice(0, FIRST);
  return h('section', { class: 'panel co-rank' },
    h('div', { class: 'co-rank-head' }, h('b', { text: fmtUsage(total) }),
      h('span', { text: bar ? barTime(bar) : tr('usage.total_tokens') }),
      bar ? h('button', { class: 'co-x', type: 'button', title: tr('usage.release'), 'aria-label': tr('usage.release'),
        onclick: () => pick(bar.from), text: '×' }) : null),
    groups.length ? null : h('p', { class: 'co-empty', text: tr('usage.nothing') }),
    h('ol', null, shown.map((g) => {
      const name = dim.name(g.key), on = (filters[dim.key] || []).includes(g.key), [s] = g.rows;
      const modelText = dim.key === 'session'
        ? [modelLabel(baseModel(s.model)), sessionReasoningSummary(s)].filter(Boolean).join(' · ')
        : null;
      const levelText = dim.key === 'session' ? launchLevelLabel(sessionLaunchLevel(s)) : null;
      const sub = dim.key === 'session'
        ? [names.get(name) > 1 ? tp('usage.num', { id: s.id }) : null, s.repository, modelText, levelText].filter(Boolean).join(' · ')
        : tn('ss.n_sessions', g.sessions);
      return h('li', { class: on ? 'on' : null },
        h('button', { class: 'co-r', type: 'button', 'aria-pressed': on ? 'true' : 'false',
          title: tp('usage.filter_on', { nom: name }), onclick: () => keep(dim, g.key) },
        h('span', { class: 'co-r-name' }, h('b', { text: name }), h('small', { text: sub })),
        h('span', { class: 'co-r-bar' }, h('i', { class: `cs-${slots.get(g.key) || 0}`, style: `width:${g.tokens / groups[0].tokens * 100}%` })),
        h('span', { class: 'co-r-val', text: fmtUsage(g.tokens) }),
        h('span', { class: 'co-r-part', text: fmtPart(g.tokens / total) })),
        dim.key === 'session' ? h('a', { class: 'co-go', href: `/sessions#s${g.key}`, title: tr('usage.open_session'),
          'aria-label': `${tr('usage.open_session')} : ${name}`, text: '→' }) : null,
        dim.key === 'thread' ? h('a', { class: 'co-go', href: `/threads/${g.key}`, title: tp('usage.open_thread', { sujet: name }),
          'aria-label': tp('usage.open_thread', { sujet: name }), text: '→' }) : null);
    })),
    groups.length > FIRST ? h('button', { class: 'fb-link', type: 'button', 'aria-expanded': wholeList ? 'true' : 'false',
      text: wholeList ? tr('usage.less') : `${tp('usage.more', { n: groups.length - FIRST })} · ${restOf(groups.slice(FIRST), total)}`,
      onclick: () => { wholeList = !wholeList; render(); } }) : null);
}

function restOf(groups, total) {
  const rest = groups.reduce((a, g) => a + g.tokens, 0);
  return `${fmtUsage(rest)} · ${fmtPart(rest / total)}`;
}

function keep(dim, key) {
  if (dim.key === 'provider') choose(key);
  else setFilters(toggleValue(filters, dim.key, key));
}

// -- the rest, on demand ------------------------------------------------------------------

function more(rows, dim) {
  const price = priceSummary(rows);
  const rewrites = countCacheRewrites(rows);
  const idle = applyFilters((usage.sessions || []).filter((s) => !s.tokens && (!chosen || s.provider === chosen)), filterDims(), filters).length;
  return h('section', { class: 'co-detail' },
    h('button', { class: 'co-detail-b', type: 'button', 'aria-expanded': detail ? 'true' : 'false',
      onclick: () => { detail = !detail; render(); } },
    h('b', { text: tn('ss.n_sessions', rows.length) }),
    price.jetonsPrices
      ? h('span', { class: 'co-detail-price' },
        `≈ ${fmtUsd(price.usd)} ${tr('usage.api_equiv')}`,
        price.activeShare != null
          ? h('span', { class: 'co-price-split', text: tp('usage.cost_split_inline', {
            active: fmtUsd(price.activeUsd),
            active_pct: fmtPart(price.activeShare),
            cache: fmtUsd(price.cacheReadUsd),
            cache_pct: fmtPart(price.cacheReadShare),
          }) }) : null,
        partialBadge(price))
      : null,
    rewrites.count
      ? h('span', {
        class: 'co-rewrite-count',
        title: tp('usage.cache_rewrite_count_tip', { write: fmtUsage(rewrites.cacheWrite) }),
        text: tn('usage.cache_rewrite_count', rewrites.count),
      }) : null,
    idle ? h('span', { class: 'co-idle', text: tn('usage.idle', idle) }) : null,
    h('i', { class: 'fb-caret', 'aria-hidden': 'true' })),
    detail ? [
      renderUsageFigures(rows),
      renderUsageRings({ rows, dimsList: dims(), filters, slotsFor, onToggleFilter: setFilters }),
      table(rows, dim),
      h('p', { class: 'co-note', text: tr('usage.note') }),
    ] : null);
}

// -- the sessions table -------------------------------------------------------------------

function table(rows, dim) {
  const lines = openOnly ? rows.filter((s) => s.open) : rows;
  const rewrites = countCacheRewrites(lines);
  const maxJ = Math.max(1, ...lines.map((s) => s.tokens));
  const slots = slotsFor(dim, dim.expanded ? expandByReasoning(rows) : rows);
  return h('section', { class: 'panel co-table' },
    h('div', { class: 'co-rh-head' },
      h('h2', null, tr('nav.sessions'), h('span', { class: 'sub', text: String(lines.length) }),
        rewrites.count
          ? h('span', {
            class: 'co-rewrite-count',
            title: tp('usage.cache_rewrite_count_tip', { write: fmtUsage(rewrites.cacheWrite) }),
            text: tn('usage.cache_rewrite_count', rewrites.count),
          }) : null),
      choiceChips([['all', tr('usage.show_all')], ['open', tr('usage.show_open')]], openOnly ? 'open' : 'all',
        (v) => { openOnly = v === 'open'; render(); }, tr('usage.show'))),
    h('div', { class: 'panel-body co-body' },
      h('div', { class: 'co-header', role: 'row' },
        h('span', { text: tr('usage.col_session') }), h('span', { text: tr('usage.col_repo') }), h('span', { text: tr('usage.col_model') }),
        h('span', { text: tr('usage.col_launcher') }), h('span', { text: tr('usage.col_thread') }), h('span', { class: 'ta-r', text: tr('usage.col_tokens') }),
        h('span', { class: 'ta-r', text: tr('usage.col_api') }), h('span', { class: 'ta-r', text: tr('usage.col_req') }), h('span', { class: 'ta-r', text: tr('usage.col_state') }), h('span')),
      lines.length ? null : h('div', { class: 'co-empty co-empty-table', text: tr('usage.empty_open') }),
      lines.slice(0, LIMIT).map((s) => line(s, maxJ, slots.get(dim.of(s)) || 0)),
      lines.length > LIMIT
        ? h('div', { class: 'co-more', text: tp('usage.more_rows', { n: lines.length - LIMIT }) }) : null));
}

function line(s, maxJ, slot) {
  const part = Math.max(2, Math.round(s.tokens / maxJ * 100));
  const name = sessionTitle(s);
  const pc = cachedShares(s);
  const split = apiPriceSplit(s);
  const price = split ? split.totalUsd : null;
  const priceTip = split == null
    ? tp('usage.no_rate_for', { modele: s.model || tp('usage.this_model') })
    : [
      split.activeShare != null ? tp('usage.cost_split_inline', {
        active: fmtUsd(split.activeUsd),
        active_pct: fmtPart(split.activeShare),
        cache: fmtUsd(split.cacheReadUsd),
        cache_pct: fmtPart(split.cacheReadShare),
      }) : null,
      tp('usage.api_rate_tip', { date: DATE_PRICES }),
    ].filter(Boolean).join(' · ');
  const rewrite = cacheRewriteBadge(cacheRewriteSignal(s));
  const modelTag = modelBadge(baseModel(s.model),
    sessionReasoningSummary(s) ? { level: sessionReasoningSummary(s), source: 'metric' } : null, null);
  const levelLabel = launchLevelLabel(sessionLaunchLevel(s));
  const levelTag = levelLabel
    ? h('span', { class: 'tag co-level', title: tp('usage.launch_level_tip', { level: levelLabel }), text: levelLabel })
    : null;
  return h('div', { class: 'co-l' + (s.open ? '' : ' fermee'), role: 'row' },
    h('div', { class: 'co-who' },
      h('a', { class: 'co-name', href: `/sessions#s${s.id}`, title: name, text: name }),
      h('span', { class: 'co-who-meta' },
        h('span', { class: 'co-sub', text: `${tp('usage.num', { id: s.id })}${s.agent ? ` · ${s.agent}` : ''}` }),
        rewrite ? h('span', { class: 'co-rewrite-badge', title: rewrite.tip, text: rewrite.label }) : null)),
    h('span', { class: 'co-repo', title: s.repository, text: s.repository }),
    h('span', { class: 'co-model' }, modelTag || levelTag ? [modelTag, levelTag] : h('span', { class: 'co-nc', text: '—' })),
    h('span', { class: 'co-lanceur', text: s.launcher || '—', title: s.launcher ? tp('usage.launched_by', { qui: s.launcher }) : tp('usage.external_launch') }),
    s.thread_subject
      ? h('a', { class: 'co-thread', href: `/threads/${s.thread_id}`, title: tp('usage.open_thread', { sujet: s.thread_subject }) }, s.thread_subject)
      : h('span', { class: 'co-thread nc', text: '—' }),
    h('span', { class: 'co-tokens', title: tp('usage.cache_tip', { lu: fmtUsage(pc.cacheLu), hors: fmtUsage(pc.horsCache) }) },
      h('span', { class: 'vbar co-vbar' }, h('i', { class: `cs-${slot}`, style: `width:${part}%` })),
      h('b', { text: fmtUsage(s.tokens) })),
    h('span', { class: 'co-price' + (price == null ? ' sp' : ''), title: priceTip,
      text: price == null ? tr('usage.unpriced') : `≈ ${fmtUsd(price)}` }),
    h('span', { class: 'co-req', text: s.requests ? formatInteger(s.requests) : '—' }),
    h('span', { class: 'co-state' }, s.open
      ? h('span', { class: 'co-open', text: tr('usage.state_open') })
      : h('span', { class: 'co-end', title: s.ended_at || null, text: tr('usage.state_ended', { ago: ago(s.ended_at) }) })),
    h('span', { class: 'co-c-menu' },
      menuButton(doSessionName({ role: s.role, repo: s.repository, agent_type: 'claude-code' }),
        () => actionsList({ id: s.id, ended_at: s.open ? null : (s.ended_at || ''), role: s.role }))));
}

// -- actions (the "..." menu of the Sessions view) ----------------------------------------

function openStrip(el) {
  stripEl = el;
  render();
  el.focusGeste();
}

function closeStrip() {
  stripEl = null;
  render();
}

function reread() { forgetSessions(); loadUsage(true); }

async function actionsList(s0) {
  let s = s0;
  try { s = (await readSessions()).parId.get(s0.id) || s0; } catch (e) { s = s0; }
  return {
    titre: s.ended_at ? tp('ss.menu_ended', { nom: doSessionName(s) }) : tp('ss.menu_open', { nom: doSessionName(s) }),
    items: sessionItems(s, {
      ouvrirFil: () => openThreadWith(s, openStrip, { fermer: closeStrip }),
      ajouterAFil: () => openStrip(threadAAddStrip(s, { fermer: closeStrip, apres: reread })),
      relayer: () => openStrip(handoffStrip(s, { fermer: closeStrip, apres: reread })),
      passation: s.handoff ? () => openStrip(handoffNoteStrip(s, { fermer: closeStrip })) : null,
      renommer: s.code ? () => openStrip(renameStrip(s, { fermer: closeStrip, apres: reread })) : null,
      terminer: () => openStrip(terminateStrip([s], { fermer: closeStrip, apres: () => reread() })),
    }),
  };
}
