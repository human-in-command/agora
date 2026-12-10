/*
 * Agora v2 — the user's interface, usage.js: the "Consumption" screen, from the question
 * to the culprit. On top, unfiltered: each subscription and whether it will last until its
 * reset. Then the filter bar, and below it everything it changes: the figures, the rhythm
 * (bars over time, with the spikes and who caused them), the rings, the sessions. A click on
 * a subscription, a legend or a ring filters; the name of a session leads to it.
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
import { USAGE_WINDOWS, apiPrice, assignSlots, axisTimes, axisTop, baseModel, cachedShares, defaultSplit,
  fmtPart, fmtUsage, fmtUsd, groupRows, lastHourPace, modelEffort, pieArcs, pieShares, priceSummary, providerSlots, smooth,
  spikes, sumRows, usageBars } from './usage-pure.js';
import { applyFilters, hasFilters, pruneFilters, toggleValue, withValues } from './filter-bar-pure.js';
import { choiceChips, createFilterBar } from './filter-bar.js';
import { forecastSentence, moment, quotaCards, quotaCurve } from './quota-forecast-pure.js';
import { levelTier, scopeLabel, shownWindows, STALE_S } from './plan-metering.js';
import { barsChart, quotaChart, ringChart } from './charts.js';
import { providerName } from './outils.js';
import { DATE_PRICES } from './api-prices.js';
import { t as tr } from './i18n.js';

const WINDOW_STORE = 'agora.conso.fenetre';   // the window, per browser
const QUOTAS_EVERY_MS = 60e3;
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
let split = null;               // what the chart splits by; null: the screen chooses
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
  if (usage && frame && view() && view().contains(frame.body)) renderQuotas();
}

afterAction('consommation', () => { forgetSessions(); loadUsage(true); });
// A Work / Personal change rereads: the server filters the rows and the figures. A choice
// the new rows do not carry is dropped with them.
globalThis.addEventListener('agora:context-filter', async () => {
  if (!usage || !view()) return;
  await loadUsage(true);
  filters = pruneFilters(usage.sessions, dims(), filters);
  render();
});
globalThis.addEventListener('agora:lang', () => { if (usage && frame) { frame = null; render(); } });

// -- what can be filtered
// ---------------------------------------------------------------------

const sessionTitle = (s) => s.role || s.agent || tp('ss.session_n', { id: s.id });

function rowOf(id) { return (usage.sessions || []).find((s) => s.id === id); }

function dims() {
  return [
    { key: 'provider', label: tr('usage.provider'), inline: true, of: (s) => s.provider, name: providerName },
    { key: 'model', label: tr('usage.model'), of: (s) => baseModel(s.model), name: modelLabel },
    { key: 'project', label: tr('usage.repo'), of: (s) => s.repository, name: String },
    { key: 'machine', label: tr('usage.machine'), of: (s) => s.machine, name: String },
    { key: 'agent', label: tr('usage.agent'), of: (s) => s.agent, name: String },
    { key: 'session', label: tr('usage.session'), of: (s) => s.id,
      name: (id) => { const s = rowOf(id); return s ? sessionTitle(s) : tp('ss.session_n', { id }); } },
  ];
}

const SPLITS = ['provider', 'model', 'session', 'project'];

/** The sessions that consumed something in the window; the others have no place here. */
function consuming() { return (usage.sessions || []).filter((s) => s.tokens > 0); }

function setFilters(next) { filters = next; picked = null; render(); }

// -- the screen
// ------------------------------------------------------------------------------

function layOut(el) {
  const bar = createFilterBar({ onChange: setFilters });
  frame = {
    bar,
    quotas: h('section', { class: 'co-quotas', 'aria-label': tr('usage.quotas_aria') }),
    body: h('div', { class: 'co-scope' }),
    dock: h('div'),
  };
  clear(el).appendChild(h('div', { class: 'co-page' },
    h('div', { class: 'co-title' }, h('h1', { text: tr('usage.title') })),
    frame.quotas, frame.bar.el, frame.body, frame.dock));
}

function render() {
  const el = view();
  if (!el) return;
  if (!usage) { clear(el).appendChild(h('div', { class: 'empty' }, tr('usage.loading'))); return; }
  if (!frame || !el.contains(frame.body)) layOut(el);
  renderQuotas();
  const all = consuming();
  frame.bar.update({
    lead: choiceChips(USAGE_WINDOWS.map((w) => [w, tr(`usage.win_${w}`)]), window, chooseWindow, tr('usage.window')),
    dims: dims(), rows: all, state: filters, weight: (s) => s.tokens, figure: (o) => fmtUsage(o.weight),
  });
  const rows = applyFilters(all, dims(), filters).sort((a, b) => b.tokens - a.tokens);
  frame.body.classList.toggle('is-waiting', usage.window !== window);
  appendAll(clear(frame.body), rows.length
    ? [figures(rows), rhythm(rows), rings(rows), table(rows), h('p', { class: 'co-note', text: tr('usage.note') })]
    : [h('div', { class: 'co-nothing' }, h('p', { text: hasFilters(filters) ? tr('usage.empty_filtered') : tr('usage.empty_ring') }))]);
  appendAll(clear(frame.dock), [stripEl ? h('div', { class: 'co-dock' }, stripEl) : null]);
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

function renderQuotas() {
  const cards = quotas ? quotaCards(quotas.accounts.map((a) => ({ ...a, quotas: shownWindows([a]).qs })), quotas.forecasts, isStale) : [];
  frame.quotas.hidden = !cards.length;
  const consumed = new Set(consuming().map((s) => s.provider));
  appendAll(clear(frame.quotas), cards.map((card) => quotaCard(card, consumed)));
}

function quotaCard(card, consumed) {
  const nowMs = Date.now();
  const provider = card.account.provider;
  const { stale } = card;
  // The room of the curve is kept until the forecast comes.
  const awaited = !stale && quotas.forecasts === undefined;
  const verdict = stale ? null : forecastSentence(card.forecast, card.resetsAt, nowMs);
  const curve = stale ? null : quotaCurve(card, nowMs);
  const scope = card.scope ? ` · ${scopeLabel(card.scope)}` : '';
  const on = (filters.provider || []).length === 1 && filters.provider[0] === provider;
  const tone = verdict ? verdict.tone : 'none';
  const pct = `${card.pct > 0 && card.pct < 10 ? formatPercent(card.pct, 1) : formatPercent(Math.round(card.pct), 0)}`;
  const content = [
    h('span', { class: 'co-q-head' },
      h('b', { text: providerName(provider) + scope }),
      h('span', { class: 'co-q-win', text: windowName(card.window) })),
    h('strong', { class: 'co-q-say', text: verdict ? verdict.text : stale ? tr('usage.quota_stale') : nextReset(card, nowMs) }),
    h('span', { class: 'co-q-sub', text: verdict ? verdict.sub : '' }),
    awaited ? h('span', { class: 'ch-quota' }) : curve ? quotaChart(curve) : h('span', { class: 'co-q-bar' }, h('i', { style: `width:${Math.min(100, card.pct)}%` })),
    h('span', { class: 'co-q-foot' },
      h('b', { class: `is-${levelTier({ utilization: card.pct }, stale)}`, text: pct }),
      h('span', { text: card.measuredAt ? tp('quota.read_ago', { ago: ago(card.measuredAt) }) : '' })),
  ];
  const cls = `co-q tone-${tone}${on ? ' on' : ''}${stale ? ' stale' : ''}`;
  if (!consumed.has(provider) && !on) return h('div', { class: cls }, content);
  return h('button', { class: cls, type: 'button', 'aria-pressed': on ? 'true' : 'false',
    title: tp('usage.filter_on', { nom: providerName(provider) }),
    onclick: () => setFilters(withValues(filters, 'provider', on ? [] : [provider])) }, content);
}

/** With nothing to foresee: when the quota comes back, a fact. */
function nextReset(card, nowMs) {
  const reset = card.resetsAt ? Date.parse(card.resetsAt) : null;
  return reset > nowMs ? tp('quota.next_reset', { quand: moment(reset, nowMs, false) }) : '';
}

const WINDOW_KEY = { '5h': 'machines.window_5h', week: 'machines.week', semaine: 'machines.week',
  cycle: 'machines.window_cycle', day: 'machines.window_day', jour: 'machines.window_day' };
const windowName = (w) => (WINDOW_KEY[w] ? tp(WINDOW_KEY[w]) : w);

// -- the figures
// ----------------------------------------------------------------------------------

function figure(v, txt, title) {
  return h('div', { class: 'co-ch', title: title || null }, h('b', { text: String(v) }), h('span', { text: txt }));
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
      [tp('usage.api_rate_tip', { date: DATE_PRICES }), without].filter(Boolean).join(' · ')),
    figure(rows.length, rows.length > 1 ? tr('usage.sessions_many') : tr('usage.sessions_one')));
}

// -- the rhythm
// -----------------------------------------------------------------------------------

/** The colors of a dimension's biggest values, the same in the chart, the rings and the table. */
function slotsFor(dim, rows) {
  const keys = groupRows(rows, dim.of).map((g) => g.key);
  held[dim.key] = dim.key === 'provider' ? providerSlots(keys) : assignSlots(held[dim.key], keys);
  return held[dim.key];
}

function splitDim(rows) {
  const key = split || defaultSplit(rows);
  return dims().find((d) => d.key === key);
}

function barTime(bar) {
  const from = new Date(bar.from), to = new Date(bar.to);
  if (window === '7d') return `${formatShortDayTime(from)} – ${formatHourMinute(to)}`;
  return bar.to - bar.from <= 60e3 ? formatHourMinute(from) : `${formatHourMinute(from)} – ${formatHourMinute(to)}`;
}

/** Who a spike is put down to: one session when it weighs, otherwise how many they were. */
function culprit(s) {
  return s.part >= 0.25 ? sessionTitle(rowOf(s.id) || { id: s.id }) : tn('ss.n_sessions', s.sessions);
}

function rhythm(rows) {
  const dim = splitDim(rows);
  const slots = slotsFor(dim, rows);
  const bars = usageBars(usage, rows, dim.of, slots);
  if (!bars.length) return null;
  const nameOf = (key) => (key == null ? tp('usage.others') : dim.name(key));
  const start = bars[0].from, end = bars[bars.length - 1].to;
  const top = axisTop(Math.max(...bars.map((b) => b.total)) * 1.08);   // room for a spike's name
  const tops = spikes(bars);
  const since = usage.measured_since ? Date.parse(usage.measured_since) : null;
  const gap = since && since > bars[0].to ? Math.min(1, (since - start) / (end - start)) : 0;
  const pickedIndex = picked == null ? -1 : bars.findIndex((b) => b.from === picked);

  const tip = (i) => h('div', null,
    h('span', { class: 'ch-tip-t', text: barTime(bars[i]) }),
    h('b', { text: bars[i].total ? fmtUsage(bars[i].total) : tr('usage.nothing') }),
    bars[i].parts.slice(0, 6).map((p) => h('span', { class: 'ch-tip-l' },
      h('i', { class: `cs-${slots.get(p.key) || 0}` }), h('em', { text: nameOf(p.key) }), h('span', { text: fmtUsage(p.value) }))));

  const chart = barsChart({
    bars: bars.map((b) => ({ total: b.total, label: `${barTime(b)} : ${fmtUsage(b.total)}`,
      parts: b.parts.map((p) => ({ slot: slots.get(p.key) || 0, value: p.value })) })),
    top, format: fmtUsage, line: smooth(bars.map((b) => b.total)),
    ticks: axisTimes(window, start, end).map((ms) => ({ at: (ms - start) / (end - start),
      label: window === '7d' ? formatShortDay(new Date(ms)) : formatHourMinute(new Date(ms)) })),
    gap: gap ? { width: gap, label: tp('usage.no_measure_before', { quand: formatShortDayTime(new Date(since)) }) } : null,
    marks: dim.key === 'session' ? [] : tops.map((s) => ({ index: s.index, label: culprit(s) })),
    picked: pickedIndex >= 0 ? pickedIndex : null,
    label: tr('usage.rhythm'), tip,
    onPick: (i) => { picked = picked === bars[i].from ? null : bars[i].from; render(); },
  });

  const groups = groupRows(rows, dim.of);
  const known = groups.filter((g) => slots.has(g.key)).sort((a, b) => b.tokens - a.tokens);
  const others = groups.filter((g) => !slots.has(g.key)).reduce((a, g) => a + g.tokens, 0);
  const legend = h('div', { class: 'co-legend' },
    known.map((g) => legendItem(dim, g, slots.get(g.key))),
    others ? h('span', { class: 'co-leg' }, h('i', { class: 'cs-0' }), h('em', { text: tp('usage.others') }), h('b', { text: fmtUsage(others) })) : null);

  return h('section', { class: 'panel co-rhythm' },
    h('div', { class: 'co-rh-head' },
      h('h2', null, tr('usage.rhythm'), pace()),
      choiceChips(SPLITS.map((k) => [k, dims().find((d) => d.key === k).label]), dim.key,
        (k) => { split = k; render(); }, tr('usage.split'))),
    chart, legend, who(bars, tops, pickedIndex));
}

/** Is the last hour a usual one? Said under the filters, whatever the period shown. */
function pace() {
  const { days, rows } = usage.last_hour || {};
  const found = lastHourPace(applyFilters(rows || [], dims(), filters), days);
  if (!found) return null;
  return h('span', { class: 'co-pace', title: fmtUsage(found.tokens), text: tp(`usage.pace_${found.kind}`, { n: found.days }) });
}

/** A legend entry: a click keeps only it, a second one lets go. */
function legendItem(dim, g, slot) {
  const on = (filters[dim.key] || []).includes(g.key);
  return h('button', { class: `co-leg${on ? ' on' : ''}`, type: 'button', 'aria-pressed': on ? 'true' : 'false',
    title: tp('usage.filter_on', { nom: dim.name(g.key) }),
    onclick: () => setFilters(toggleValue(filters, dim.key, g.key)) },
  h('i', { class: `cs-${slot}` }), h('em', { text: dim.name(g.key) }), h('b', { text: fmtUsage(g.tokens) }));
}

/** Who is behind it: the bar held open, otherwise the spikes. Each name leads to its session. */
function who(bars, tops, pickedIndex) {
  const link = (id) => { const s = rowOf(id); return h('a', { href: `/sessions#s${id}`, text: s ? sessionTitle(s) : tp('ss.session_n', { id }) }); };
  if (pickedIndex >= 0) {
    const bar = bars[pickedIndex];
    return h('div', { class: 'co-who-list' },
      h('h3', { text: `${barTime(bar)} · ${fmtUsage(bar.total)}` }),
      bar.sessions.length ? h('ol', null, bar.sessions.slice(0, 6).map((s) => h('li', null, link(s.id),
        h('b', { text: fmtUsage(s.value) }), h('span', { text: fmtPart(s.value / bar.total) }))))
        : h('p', { text: tr('usage.nothing') }));
  }
  if (!tops.length) return null;
  return h('div', { class: 'co-who-list' },
    h('h3', { text: tr('usage.spikes') }),
    h('ol', null, tops.map((s) => h('li', null,
      h('button', { class: 'co-when', type: 'button', text: barTime(bars[s.index]),
        onclick: () => { picked = bars[s.index].from; render(); } }),
      link(s.id), h('b', { text: fmtUsage(s.total) }),
      h('span', { text: [tp('usage.spike_part', { part: fmtPart(s.part) }),
        s.sessions > 1 ? tn('ss.n_sessions', s.sessions) : null].filter(Boolean).join(' · ') })))));
}

// -- the rings
// -------------------------------------------------------------------------------

function rings(rows) {
  const total = sumRows(rows).tokens;
  const byKey = new Map(dims().map((d) => [d.key, d]));
  const subjects = new Map(rows.filter((s) => s.thread_id).map((s) => [s.thread_id, s.thread_subject]));
  const priceOf = (g) => { const p = priceSummary(g.rows); return p.jetonsPrices ? fmtUsd(p.usd) : '—'; };
  return h('div', { class: 'co-pies' },
    ring(tr('usage.by_repo'), rows, byKey.get('project'), total, { priceOf }),
    ring(tr('usage.by_model'), rows, byKey.get('model'), total),
    ring(tr('usage.by_thread'), rows, { key: 'thread', of: (s) => s.thread_id, name: (id) => subjects.get(id) || `#${id}` }, total,
      { hrefOf: (id) => `/threads/${id}` }),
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
      priceOf ? h('span', { class: 'co-usd', text: g ? priceOf(g) : '' }) : h('span', { class: 'co-part', text: fmtPart(p.part) })];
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

function table(rows) {
  const lines = openOnly ? rows.filter((s) => s.open) : rows;
  const maxJ = Math.max(1, ...lines.map((s) => s.tokens));
  const dim = splitDim(rows);
  const slots = slotsFor(dim, rows);
  return h('section', { class: 'panel co-table' },
    h('div', { class: 'co-rh-head' },
      h('h2', null, tr('nav.sessions'), h('span', { class: 'sub', text: String(lines.length) })),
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
  const price = apiPrice(s);
  return h('div', { class: 'co-l' + (s.open ? '' : ' fermee'), role: 'row' },
    h('div', { class: 'co-who' },
      h('a', { class: 'co-name', href: `/sessions#s${s.id}`, title: name, text: name }),
      h('span', { class: 'co-sub', text: `${tp('usage.num', { id: s.id })}${s.agent ? ` · ${s.agent}` : ''}` })),
    h('span', { class: 'co-repo', title: s.repository, text: s.repository }),
    h('span', { class: 'co-model' }, modelBadge(baseModel(s.model), modelEffort(s.model), s.level) || h('span', { class: 'co-nc', text: '—' })),
    h('span', { class: 'co-lanceur', text: s.launcher || '—', title: s.launcher ? tp('usage.launched_by', { qui: s.launcher }) : tp('usage.external_launch') }),
    s.thread_subject
      ? h('a', { class: 'co-thread', href: `/threads/${s.thread_id}`, title: tp('usage.open_thread', { sujet: s.thread_subject }) }, s.thread_subject)
      : h('span', { class: 'co-thread nc', text: '—' }),
    h('span', { class: 'co-tokens', title: tp('usage.cache_tip', { lu: fmtUsage(pc.cacheLu), hors: fmtUsage(pc.horsCache) }) },
      h('span', { class: 'vbar co-vbar' }, h('i', { class: `cs-${slot}`, style: `width:${part}%` })),
      h('b', { text: fmtUsage(s.tokens) })),
    h('span', { class: 'co-price' + (price == null ? ' sp' : ''), title: price == null
      ? tp('usage.no_rate_for', { modele: s.model || tp('usage.this_model') }) : tp('usage.api_rate_tip', { date: DATE_PRICES }),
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
