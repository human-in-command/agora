/*
 * Agora v2 — the user's interface, usage.js: the "Consumption" screen, one subscription at a
 * time. On the left, the subscriptions, "All" first: the choice leads the whole screen, and
 * the sheet of each shows whether it will last until its reset. On the
 * right, one line of controls (the period, what to split by, the filters), then the chart and
 * the list of who consumed, split alike, in the same colors: a click on a moment and the list
 * tells that moment, a click on a name keeps only it. The rest (figures, rings, sessions)
 * opens underneath.
 *
 * Data: `GET /api/v3/ui/usage?window=…` (one row per session, filtered here), `/ui/quotas`
 * and `/ui/quotas/forecast` (the subscriptions, read at most once a minute). The pure parts
 * live in usage-pure.js, quota-forecast-pure.js and filter-bar-pure.js, the drawing in
 * charts.js. The ⋯ menu of a row is that of the Sessions view (session-actions.js); its
 * confirmation strip sits at the bottom of the screen.
 *
 * The screen is laid out once (`frame`): a read only redraws the content of its zones.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { tn, tp } from './i18n-pure.js';
import { formatHourMinute, formatInteger, formatPercent, formatShortDay, formatShortDayTime } from './formats-pure.js';
import { $, ago, api, afterAction, appendAll, modelBadge, clear, errorBox, h, modelLabel, doSessionName } from './core.js';
import { threadAAddStrip, handoffNoteStrip, handoffStrip, renameStrip, terminateStrip, menuButton,
  sessionItems, readSessions, forgetSessions, openThreadWith } from './session-actions.js';
import { CHART_SLOTS, USAGE_WINDOWS, apiPriceSplit, assignSlots, axisTimes, axisTop, baseModel, cacheRewriteBadge,
  cacheRewriteSignal, cachedShares, countCacheRewrites, drilldownDims, effectiveReasoning, expandByReasoning,
  filterUsageRows, fmtPart, fmtUsage, fmtUsd, groupRows, launchLevelLabel, modelReasoningKey, modelReasoningLabel,
  partialPriceBadge, pieArcs, pieShares, priceSummary, providerSlots, reasoningAboveValues, reasoningFilterLabel,
  rowsInBar, sessionLaunchLevel, sessionModelReasoningKeys, sessionReasoningLevels, sessionReasoningSummary,
  streamLayers, sumRows, usageBars } from './usage-pure.js';
import { applyFilters, hasFilters, pruneFilters, toggleValue } from './filter-bar-pure.js';
import { choiceChips, createFilterBar } from './filter-bar.js';
import { forecastSentence, quotaCards, quotaCurve, recentPace, resetMoment } from './quota-forecast-pure.js';
import { levelTier, scopeLabel, shownWindows, STALE_S } from './plan-metering.js';
import { quotaChart, ringChart, streamChart } from './charts.js';
import { providerName } from './outils.js';
import { DATE_PRICES } from './api-prices.js';
import { t as tr } from './i18n.js';

const WINDOW_STORE = 'agora.conso.fenetre';   // the window, per browser
const SPLIT_STORE = 'agora.conso.decoupe';    // what the chart and the list split by
const QUOTAS_EVERY_MS = 60e3;
const FIRST = 10;                             // who consumed most: the rest on demand
const LIMIT = 50;                             // the rows of the table: filters bring back the rest

function readStore(key) { try { return localStorage.getItem(key); } catch (e) { return null; } }
function writeStore(key, v) {
  try { localStorage.setItem(key, v); } catch (e) { /* storage refused: in memory */ }
}

let usage = null;               // the last read {window, sessions, …}
let quotas = null;              // the last read of the subscriptions {accounts, forecasts, at}; forecasts: undefined
                                // while they are awaited, null when they could not be read
let quotasRead = null;          // the read of the subscriptions under way
const storedWindow = readStore(WINDOW_STORE);
let window = USAGE_WINDOWS.includes(storedWindow) ? storedWindow : '24h';
let filters = {};               // filter-bar-pure.js
let chosen = null;              // the subscription that leads the screen, by its provider; null: all
let split = readStore(SPLIT_STORE);   // what the chart and the list split by
let wholeList = false;          // the list, beyond the first ones
let detail = false;             // the figures, rings and sessions, open
let picked = null;              // the bar held open, by its start (ms)
let openOnly = false;           // the table, open sessions only
let held = {};                  // the colors given so far, per dimension
let stripEl = null;             // the strip of an open action (kept from one reread to the next)
let frame = null;               // the zones of the screen

function view() { return $('#view-consommation'); }

// -- reading
// ----------------------------------------------------------------------------------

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
    if (wanted !== window) return;     // another window was chosen meanwhile
    usage = u;
  } catch (e) {
    if (e && e.status === 401) return;
    if (!usage) { frame = null; clear(el).appendChild(errorBox(e)); return; }
  }
  render();
}

/** The mouse is reading the chart: a redraw would take its tooltip away. */
function pointing() {
  return !!(frame && matchMedia('(hover: hover)').matches && frame.body.querySelector('.ch-plot:hover'));
}

/**
 * The subscriptions, then their forecasts, which take longer: each is drawn as it comes and
 * nothing waits for it. A missed read keeps the last one, and is tried again at the next beat.
 */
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

/** Redraws the subscriptions alone, when the screen is there. */
function drawQuotas() {
  if (usage && frame && view() && view().contains(frame.body)) renderSide();
}

afterAction('consommation', () => { forgetSessions(); loadUsage(true); });
// A Work / Personal change rereads: the server filters the rows and the figures. A choice
// the new rows do not carry is dropped with them.
globalThis.addEventListener('agora:context-filter', async () => {
  if (!usage || !view()) return;
  await loadUsage(true);
  filters = pruneFilters(usage.sessions, filterDims(), filters);
  if (!subscriptions().some((s) => s.key === chosen)) chosen = null;
  render();
});
globalThis.addEventListener('agora:lang', () => { if (usage && frame) { frame = null; render(); } });

// -- what can be filtered
// ---------------------------------------------------------------------

const sessionTitle = (s) => s.role || s.agent || tp('ss.session_n', { id: s.id });

function rowOf(id) { return (usage.sessions || []).find((s) => s.id === id); }

function threadTitle(id) {
  const s = (usage.sessions || []).find((r) => r.thread_id === id && r.thread_subject);
  return s ? s.thread_subject : `#${id}`;
}

/** What splits the chart and the list, in the order offered. */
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

/** Dimensions adapted for the filter bar (multi-value `of` for sessions with level changes). */
function filterDims() {
  return dims().filter((d) => d.key !== 'provider').map((d) => (d.filterOf ? { ...d, of: d.filterOf } : d));
}

/** Dimensions offered to split the chart and ranking list. */
function splitDims() {
  return dims().filter((d) => !d.filterOnly);
}

/** The sessions that consumed something in the window; the others have no place here. */
function consuming() { return (usage.sessions || []).filter((s) => s.tokens > 0); }

/** Those of the chosen subscription: what the filters work on. */
function ofChosen() { return consuming().filter((s) => !chosen || s.provider === chosen); }

function setFilters(next) { filters = next; picked = null; render(); }

// -- the screen
// ------------------------------------------------------------------------------

function layOut(el) {
  const bar = createFilterBar({ onChange: setFilters, gathered: true });
  frame = { bar, side: h('aside', { class: 'co-side' }), body: h('div', { class: 'co-scope' }), dock: h('div') };
  clear(el).appendChild(h('div', { class: 'co-page' },
    h('div', { class: 'co-title' }, h('h1', { text: tr('usage.title') })),
    h('div', { class: 'co-cols' }, frame.side, h('div', { class: 'co-main' }, bar.el, frame.body)),
    frame.dock));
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
  render();            // the former window stays, dimmed, until the new one is read
  loadUsage(true);
}

// -- the subscriptions: will it last?
// -----------------------------------------------------------

const isStale = (at) => !at || Date.now() - Date.parse(at) > STALE_S * 1000;

/** The subscriptions, then what consumed without one: `[{ key (its provider), cards, tokens }]`. */
function subscriptions() {
  const cards = quotas ? quotaCards(quotas.accounts.map((a) => ({ ...a, quotas: shownWindows([a]).qs })), quotas.forecasts, isStale) : [];
  const used = new Map(groupRows(consuming(), (s) => s.provider).map((g) => [g.key, g.tokens]));
  return [...new Set([...cards.map((c) => c.account.provider), ...used.keys()])].map((key) => ({
    key, cards: cards.filter((c) => c.account.provider === key), tokens: used.get(key) || 0 }));
}

function choose(key) {
  chosen = key; picked = null; wholeList = false;
  filters = pruneFilters(ofChosen(), filterDims(), filters);
  const inSide = frame.side.contains(document.activeElement);
  render();
  if (inSide) frame.side.querySelector('.co-plan.on')?.focus({ preventScroll: true });
}

function renderSide() {
  const subs = subscriptions();
  frame.side.hidden = !subs.length;
  const alone = subs.length === 1;
  const scroll = frame.side.firstChild ? frame.side.firstChild.scrollLeft : 0;
  clear(frame.side).appendChild(h('nav', { class: 'co-plans', 'aria-label': tr('usage.quotas_aria') },
    alone ? null : h('button', { class: `co-plan co-plan-all${chosen == null ? ' on' : ''}`, type: 'button',
      'aria-pressed': chosen == null ? 'true' : 'false', onclick: () => choose(null) },
    h('span', { class: 'co-plan-head' }, h('b', { text: tr('usage.all') }))),
    subs.map((s) => subscription(s, alone))));
  frame.side.firstChild.scrollLeft = scroll;
}

const percent = (pct) => formatPercent(pct > 0 && pct < 10 ? pct : Math.round(pct), pct > 0 && pct < 10 ? 1 : 0);
const verdictOf = (card) => (card && !card.stale
  ? forecastSentence(card.forecast, card.resetsAt, Date.now(), card.startsAt, { reset: false }) : null);

/** A subscription: the sheet of its most pressing limit; once chosen, every figure, and its other limits. */
function subscription({ key, cards, tokens }, alone) {
  const on = chosen === key, open = on || alone;
  const [card, ...others] = cards;
  const content = card ? [...sheet(card, providerName(key), open),
    ...(open ? others : []).map((c) => h('span', { class: `co-plan-part ${toneOf(c)}` }, ...sheet(c, scopeLabel(c.scope), true)))]
    : [h('span', { class: 'co-plan-head' }, h('b', { text: providerName(key) })),
      h('span', { class: 'co-plan-say', text: fmtUsage(tokens) })];
  const cls = `co-plan${card ? ` ${toneOf(card)}` : ''}${card && card.stale ? ' stale' : ''}`;
  if (alone) return h('div', { class: cls }, content);
  return h('button', { class: `${cls}${on ? ' on' : ''}`, type: 'button', 'aria-pressed': on ? 'true' : 'false',
    onclick: () => choose(on ? null : key) }, content);
}

/** One color per limit: that of its verdict, or else that of its level. */
function toneOf(card) {
  const verdict = verdictOf(card);
  if (verdict) return `tone-${verdict.tone}`;
  return { crit: 'tone-bad', blocked: 'tone-bad', warn: 'tone-warn', warm: 'tone-warn' }[levelTier({ utilization: card.pct }, card.stale)] || '';
}

/** A limit: its level, what follows, its curve and its reset; `open`, its margin, its pace and what is left too. */
function sheet(card, name, open) {
  const nowMs = Date.now();
  const verdict = verdictOf(card);
  const curve = card.stale ? null : quotaCurve(card, nowMs);
  const reset = resetMoment(card.resetsAt, nowMs);
  const pace = card.stale ? null : recentPace(card.forecast);
  const scope = card.scope ? scopeLabel(card.scope) : null;
  const what = [scope === name ? null : scope, windowName(card.window)].filter(Boolean).join(' · ');
  const pair = (...texts) => h('span', { class: 'co-plan-pair' }, texts.map((text) => h('span', { text })));
  return [
    h('span', { class: 'co-plan-head' }, h('b', { text: name }), h('small', { text: what }), h('em', { text: percent(card.pct) })),
    h('span', { class: 'co-plan-say', text: verdict ? verdict.text : card.stale ? tr('usage.quota_stale') : '' }),
    open && verdict && verdict.sub ? h('span', { class: 'co-plan-sub', text: verdict.sub }) : null,
    // The room of the curve is kept until the forecast comes; without a curve, the level alone.
    curve ? quotaChart(curve)
      : !card.stale && quotas.forecasts === undefined ? h('span', { class: 'ch-quota' })
        : h('span', { class: 'co-plan-bar' }, h('i', { style: `width:${Math.min(100, card.pct)}%` })),
    reset ? h('span', { class: 'co-plan-sub', text: `${tp('quota.next_reset', { quand: reset.when })} · ${reset.left}` }) : null,
    open && pace ? pair(tr('quota.recent_pace'), pace) : null,
    open ? pair(`${tr('quota.left')} ${percent(Math.max(0, 100 - card.pct))}`,
      card.measuredAt ? tp('quota.read_ago', { ago: ago(card.measuredAt) }) : '') : null,
  ];
}

const WINDOW_KEY = { '5h': 'machines.window_5h', week: 'machines.week', semaine: 'machines.week',
  cycle: 'machines.month', month: 'machines.month', day: 'machines.window_day', jour: 'machines.window_day' };
const windowName = (w) => (WINDOW_KEY[w] ? tp(WINDOW_KEY[w]) : w);

// -- the figures
// ----------------------------------------------------------------------------------

function partialBadge(price) {
  const text = partialPriceBadge(price);
  if (!text) return null;
  const tip = price.sansPrix.jetons
    ? tp('usage.unpriced_tip', { v: fmtUsage(price.sansPrix.jetons), modeles: price.sansPrix.modeles.map(modelLabel).join(', ') })
    : null;
  return h('span', { class: 'co-partial', title: tip, text });
}

function figure(v, txt, title, badge) {
  return h('div', { class: 'co-ch', title: title || null },
    badge ? h('span', { class: 'co-ch-v' }, h('b', { text: String(v) }), badge) : h('b', { text: String(v) }),
    h('span', { text: txt }));
}

function figures(rows) {
  const pc = cachedShares(sumRows(rows));
  const price = priceSummary(rows);
  const without = price.sansPrix.jetons
    ? tp('usage.unpriced_tip', { v: fmtUsage(price.sansPrix.jetons), modeles: price.sansPrix.modeles.map(modelLabel).join(', ') }) : null;
  return h('div', { class: 'co-figures' },
    figure(fmtUsage(pc.brut), tr('usage.total_tokens')),
    figure(fmtPart(pc.brut ? pc.cacheLu / pc.brut : 0), tr('usage.cache_read'), fmtUsage(pc.cacheLu)),
    figure(fmtUsage(pc.horsCache), tr('usage.non_cache')),
    figure(price.jetonsPrices ? `≈ ${fmtUsd(price.usd)}` : '—', tr('usage.api_equiv'),
      [tp('usage.api_rate_tip', { date: DATE_PRICES }), without].filter(Boolean).join(' · '),
      partialBadge(price)),
    figure(price.jetonsPrices ? `≈ ${fmtUsd(price.activeUsd)}` : '—', tr('usage.cost_active'),
      tr('usage.cost_active_tip'),
      price.activeShare != null ? h('span', { class: 'co-share', text: fmtPart(price.activeShare) }) : null),
    figure(price.jetonsPrices ? `≈ ${fmtUsd(price.cacheReadUsd)}` : '—', tr('usage.cost_cache_read'),
      tr('usage.cost_cache_read_tip'),
      price.cacheReadShare != null ? h('span', { class: 'co-share', text: fmtPart(price.cacheReadShare) }) : null),
    figure(rows.length, rows.length > 1 ? tr('usage.sessions_many') : tr('usage.sessions_one')));
}

// -- who, and when
// ---------------------------------------------------------------------------------

/** The colors of a dimension's biggest values, the same in the chart, the list, the rings and the table. */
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

/** The chart and the list of who consumed, side by side, split alike. */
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

/** Holds a bar open, or lets go of it. */
function pick(from) {
  const inChart = !!document.activeElement?.closest('.ch-plot');
  picked = picked === from ? null : from;
  render();
  // The chart has been redrawn: the keyboard stays on the bar.
  if (inChart && picked != null) frame.body.querySelector('.ch-bar.on')?.focus({ preventScroll: true });
}

/** Who consumed, the most first: over the period, or in the bar held open. */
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

/** What the names left out of the list add up to: "367 M · 7 %". */
function restOf(groups, total) {
  const rest = groups.reduce((a, g) => a + g.tokens, 0);
  return `${fmtUsage(rest)} · ${fmtPart(rest / total)}`;
}

/** Keeps only a name of the list: a subscription is chosen on the left, anything else is a filter. */
function keep(dim, key) {
  if (dim.key === 'provider') choose(key);
  else setFilters(toggleValue(filters, dim.key, key));
}

// -- the rest, on demand
// ---------------------------------------------------------------------------

function more(rows, dim) {
  const price = priceSummary(rows);
  const rewrites = countCacheRewrites(rows);
  // Those that used nothing are in no list: their number says so.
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
    detail ? [figures(rows), rings(rows), table(rows, dim), h('p', { class: 'co-note', text: tr('usage.note') })] : null);
}

// -- the rings
// -------------------------------------------------------------------------------

function rings(rows) {
  const total = sumRows(rows).tokens;
  const byKey = new Map(dims().map((d) => [d.key, d]));
  const priceOf = (g) => {
    const p = priceSummary(g.rows);
    if (!p.jetonsPrices) return '—';
    const badge = partialBadge(p);
    return badge ? [fmtUsd(p.usd), badge] : fmtUsd(p.usd);
  };
  return h('div', { class: 'co-pies' },
    ring(tr('usage.by_repo'), rows, byKey.get('project'), total, { priceOf }),
    ring(tr('usage.by_model'), expandByReasoning(rows), byKey.get('model'), total),
    ring(tr('usage.by_thread'), rows, byKey.get('thread'), total),
    ring(tr('usage.by_launcher'), rows, { key: 'launcher', of: (s) => s.launcher, name: String }, total, { inert: true }));
}

function ring(title, rows, dim, windowTotal, { priceOf, hrefOf, inert } = {}) {
  const groups = groupRows(rows, dim.of);
  const shares = pieShares(groups, slotsFor(dim, rows), dim.name);
  const total = groups.reduce((a, g) => a + g.tokens, 0);
  const label = `${title} : ${shares.map((p) => `${p.nom} ${fmtPart(p.part)}`).join(', ') || tp('usage.nothing')}`;
  const caption = (p) => {
    const g = groups.find((x) => x.key === p.key);
    const on = p.key != null && (filters[dim.key] || []).includes(p.key);
    const attrs = { class: `co-caption${priceOf ? ' with-price' : ''}${on ? ' on' : ''}`, title: `${p.nom} : ${fmtUsage(p.valeur)} · ${fmtPart(p.part)}` };
    const content = [h('i', { class: `cs-${p.slot}` }), h('em', { text: p.nom }), h('b', { text: fmtUsage(p.valeur) }),
      priceOf ? h('span', { class: 'co-usd' }, g ? priceOf(g) : '') : h('span', { class: 'co-part', text: fmtPart(p.part) })];
    if (p.key == null || inert) return h('div', attrs, content);
    if (hrefOf) return h('a', { ...attrs, href: hrefOf(p.key) }, content);
    return h('button', { ...attrs, type: 'button', 'aria-pressed': on ? 'true' : 'false',
      onclick: () => setFilters(toggleValue(filters, dim.key, p.key)) }, content);
  };
  return h('section', { class: 'panel co-cam' },
    h('div', { class: 'panel-title' }, title,
      // a ring that does not cover the whole selection says so: "3,30 Md / 11,62 Md"
      fmtUsage(total) !== fmtUsage(windowTotal) ? h('span', { class: 'sub', text: `${fmtUsage(total)} / ${fmtUsage(windowTotal)}` }) : null),
    h('div', { class: 'panel-body co-cam-body' }, shares.length ? [
      h('span', { class: 'co-cam-ring' }, ringChart(pieArcs(shares), shares.map((p) => p.slot), label),
        h('span', { class: 'co-cam-total' }, h('b', { text: fmtUsage(total) }))),
      h('div', { class: 'co-captions' }, shares.map(caption))]
      : h('span', { class: 'co-empty', text: tr('usage.empty_ring') })));
}

// -- the sessions
// ---------------------------------------------------------------------------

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

/**
 * A table row: the session (its name leads to it), its project, model, spawner, thread,
 * tokens, and the ⋯ menu of the Sessions view.
 */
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
    // Some tools do not report their calls: unknown is not zero.
    h('span', { class: 'co-req', text: s.requests ? formatInteger(s.requests) : '—' }),
    h('span', { class: 'co-state' }, s.open
      ? h('span', { class: 'co-open', text: tr('usage.state_open') })
      : h('span', { class: 'co-end', title: s.ended_at || null, text: tr('usage.state_ended', { ago: ago(s.ended_at) }) })),
    h('span', { class: 'co-c-menu' },
      menuButton(doSessionName({ role: s.role, repo: s.repository, agent_type: 'claude-code' }),
        () => actionsList({ id: s.id, ended_at: s.open ? null : (s.ended_at || ''), role: s.role }))));
}

// -- actions (the ⋯ menu of the Sessions view)
// -----------------------------------------------

function openStrip(el) {
  stripEl = el;
  render();
  el.focusGeste();
}

function closeStrip() {
  stripEl = null;
  render();
}

/** After an action that touches a session, the screen rereads itself. */
function reread() { forgetSessions(); loadUsage(true); }

/**
 * The "⋯" menu of a row: the common verbs, reread at opening time (the row can be 20 s old).
 */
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
