/*
 * Agora v2 — the user's interface, usage-pure.js: the pure part of the Consumption
 * screen (a separate menu, no longer a toggle of the Sessions view). ES module without DOM
 * access, tested by tests/front/consommation-149.test.mjs.
 */

// -- consumption
// -----------------------------------------------------------------------------
//
// The route `GET /api/v3/ui/usage?window=15m|1h|6h|24h|7d` returns one row per session, with
// its tokens over the window and their split over the chart's bars (`bars`: `[bar, input,
// output, cache read, cache write]`, empty bars left out). What follows is the pure part of
// the screen: the dimensions filters and charts read, the bars, the pie slices (the
// geometry, not the drawing) and the formats. Pie charts are the user's choice.

import { tp } from './i18n-pure.js';
import { formatUsage, formatShare, formatUsd, parisParts } from './formats-pure.js';
import { API_PRICES } from './api-prices.js';

/** The windows served. */
export const USAGE_WINDOWS = ['15m', '1h', '6h', '24h', '7d'];

/** The colors a chart can tell apart; what does not fit goes to "others" (0, a grey). */
export const CHART_SLOTS = 5;

// A provider keeps its color whatever is on the screen.
const PROVIDER_SLOTS = { google: 1, openai: 2, anthropic: 3, zai: 4, cursor: 5 };

/**
 * The identifier of a model without its effort level: the connector sometimes returns
 * `claude-sonnet-5-5-medium` for the same session as `claude-sonnet-5-5`. Effort does not
 * make another model ("Sonnet 5.5" and "Sonnet 5.5 Medium" read as two models, and the ring
 * painted them in the same color). The other suffixes ("fast") stay: those are models.
 */
export function baseModel(model) {
  return String(model || '').replace(/-(low|medium|high|xhigh|max)$/i, '');
}

/**
 * The effort told by the suffix of a model identifier (`{level, source}` like the session
 * views), or null: "claude-sonnet-5-5-medium" → medium. The pill keeps it as the suffix "·
 * medium" instead of a fake model.
 */
export function modelEffort(model) {
  const m = /-(low|medium|high|xhigh|max)$/i.exec(String(model || ''));
  return m ? { level: m[1].toLowerCase(), source: 'metric' } : null;
}

/** The rows added up by `keyOf(row)`: `{ key, tokens, sessions, rows }`, the biggest first. */
export function groupRows(rows, keyOf) {
  const by = new Map();
  for (const row of rows || []) {
    const key = keyOf(row);
    if (key == null || key === '') continue;
    const g = by.get(key) || { key, tokens: 0, sessions: 0, rows: [] };
    g.tokens += row.tokens || 0;
    g.sessions += 1;
    g.rows.push(row);
    by.set(key, g);
  }
  return [...by.values()].sort((a, b) => b.tokens - a.tokens);
}

/**
 * The colors of the biggest groups: `Map key → slot` (1 to CHART_SLOTS). A key keeps the
 * slot it had (`held`, the previous map) as long as it stays among the biggest, so that a
 * curve does not change color at the next read.
 */
export function assignSlots(held, keys) {
  const top = keys.slice(0, CHART_SLOTS);
  const out = new Map();
  for (const key of top) if (held && held.has(key)) out.set(key, held.get(key));
  const free = [];
  for (let slot = 1; slot <= CHART_SLOTS; slot++) if (![...out.values()].includes(slot)) free.push(slot);
  for (const key of top) if (!out.has(key)) out.set(key, free.shift());
  return out;
}

/** The fixed colors of the providers. */
export function providerSlots(keys) {
  return new Map(keys.filter((k) => PROVIDER_SLOTS[k]).map((k) => [k, PROVIDER_SLOTS[k]]));
}

/** The dimension a chart splits by when the reader has not chosen: the one that still tells
   something once the filters are set. */
export function defaultSplit(rows) {
  if (groupRows(rows, (r) => r.provider).length > 1) return 'provider';
  return 'session';
}

/**
 * The bars of the chart: `[{ from, to, total, parts: [{ key, value }], sessions: [{ id,
 * value }] }]`, in ms and tokens. `slots`: the groups with a color of their own, in the
 * stacking order; the others add up under the key null.
 */
export function usageBars(usage, rows, keyOf, slots) {
  const start = Date.parse(usage.since);
  const step = (usage.step_s || 60) * 1000;
  const order = [...slots.keys(), null];
  const bars = Array.from({ length: usage.bar_count || 0 }, (_, i) => ({
    from: start + i * step, to: start + (i + 1) * step, total: 0, byKey: new Map(), sessions: [] }));
  for (const row of rows || []) {
    const own = keyOf(row);
    const key = slots.has(own) ? own : null;
    for (const [i, ...counts] of row.bars || []) {
      const bar = bars[i];
      if (!bar) continue;
      const value = counts.reduce((a, b) => a + b, 0);
      bar.total += value;
      bar.byKey.set(key, (bar.byKey.get(key) || 0) + value);
      bar.sessions.push({ id: row.id, value });
    }
  }
  return bars.map(({ byKey, ...bar }) => ({ ...bar,
    parts: order.filter((k) => byKey.get(k)).map((k) => ({ key: k, value: byKey.get(k) })),
    sessions: bar.sessions.sort((a, b) => b.value - a.value) }));
}

/**
 * The rhythm under the noise: each total averaged with its neighbours, the nearest most.
 * `[]` when most bars are empty: a line would draw use where there was none.
 */
export function smooth(values, radius = 3) {
  if (values.filter((v) => v > 0).length < values.length * 0.4) return [];
  return values.map((_, i) => {
    let sum = 0, weight = 0;
    for (let k = -radius; k <= radius; k++) {
      const v = values[i + k];
      if (v == null) continue;
      const w = radius + 1 - Math.abs(k);
      sum += v * w; weight += w;
    }
    return weight ? sum / weight : 0;
  });
}

// With fewer earlier days than that, nothing can be called usual.
const HABIT_DAYS = 3;

/**
 * The last hour against the same hour of the days before, over the `rows` of `last_hour` that
 * pass the filters: `{ tokens, days, kind }`, or null when there is nothing to compare. It is
 * out of the ordinary (`more`, `less`) only beyond what all those days showed, `same` in
 * between: one hour varies too much from day to day for a ratio to mean anything.
 */
export function lastHourPace(rows, days) {
  if (!(days >= HABIT_DAYS)) return null;
  const sum = (day) => (rows || []).reduce((a, r) => a + (r.tokens[day] || 0), 0);
  const tokens = sum(0);
  const before = Array.from({ length: days }, (_, i) => sum(i + 1));
  const most = Math.max(...before), least = Math.min(...before);
  if (!tokens && !most) return null;
  return { tokens, days, kind: tokens > most ? 'more' : tokens < least ? 'less' : 'same' };
}

/**
 * The spikes: the bars that stand out (over twice the typical bar that consumed anything,
 * and above their neighbours), the `n` highest, in time order. Each says who caused it:
 * `{ index, total, id, part, sessions }`, the session that took the largest share, and how
 * many took one.
 */
export function spikes(bars, n = 3) {
  const totals = bars.map((b) => b.total);
  const busy = totals.filter((v) => v > 0).sort((a, b) => a - b);
  if (busy.length < 6) return [];
  const typical = busy[Math.floor((busy.length - 1) / 2)];
  return bars
    .map((bar, index) => ({ bar, index }))
    .filter(({ bar, index }) => bar.total > 2 * typical
      && bar.total >= (totals[index - 1] ?? 0) && bar.total > (totals[index + 1] ?? 0))
    .sort((a, b) => b.bar.total - a.bar.total).slice(0, n)
    .sort((a, b) => a.index - b.index)
    .map(({ bar, index }) => ({ index, total: bar.total, id: bar.sessions[0].id,
      part: bar.sessions[0].value / bar.total, sessions: bar.sessions.length }));
}

/** The round number just above `v`, for the top of an axis. */
export function axisTop(v) {
  if (!(v > 0)) return 1;
  const unit = 10 ** Math.floor(Math.log10(v));
  return [1, 1.2, 1.6, 2, 2.4, 3, 4, 5, 6, 8, 10].map((k) => k * unit).find((k) => k >= v * 0.999);
}

const TICK_MIN = { '15m': 5, '1h': 15, '6h': 60, '24h': 240, '7d': 1440 };

/** The times marked under the chart, on round local hours: `[ms, …]`. */
export function axisTimes(window, fromMs, toMs) {
  const step = (TICK_MIN[window] || 240) * 60e3;
  const p = parisParts(new Date(fromMs));
  const local = Date.UTC(p.year, p.month - 1, p.day, p.hour, p.minute, p.second);
  const shift = local - Math.floor(fromMs / 1000) * 1000;
  const out = [];
  for (let t = Math.ceil((fromMs + shift) / step) * step - shift; t <= toMs; t += step) out.push(t);
  return out;
}

/**
 * The slices of a pie: the groups that have a color (`slots`, `Map key → slot`), the rest as
 * "others". `groups` come from groupRows, `nameOf(key)` names a slice. Returns `[]` without
 * a total.
 */
export function pieShares(groups, slots, nameOf) {
  const g = (groups || []).filter((x) => x.tokens > 0);
  const total = g.reduce((a, x) => a + x.tokens, 0);
  if (!total) return [];
  const shares = g.filter((x) => slots.has(x.key)).map((x) => ({ key: x.key, nom: nameOf(x.key),
    valeur: x.tokens, n: x.sessions, part: x.tokens / total, slot: slots.get(x.key) }));
  const remainder = total - shares.reduce((a, x) => a + x.valeur, 0);
  if (remainder > 0) shares.push({ key: null, nom: tp('usage.others'), valeur: remainder, n: null,
    part: remainder / total, slot: 0 });
  return shares;
}

/** The tokens of a set of rows, counter by counter, as the server's totals. */
export function sumRows(rows) {
  const t = { tokens: 0, input: 0, output: 0, cache_read: 0, cache_write: 0 };
  for (const row of rows || []) for (const k of Object.keys(t)) t[k] += row[k] || 0;
  return t;
}

/**
 * The geometry of a donut pie (the drawing lives in the view): each slice becomes a circle
 * arc `path`, `d` follows, the slice opens at noon and turns clockwise. Also returns `total`
 * for the center.
 */
export function pieArcs(shares) {
  const R = 15.9155;                    // circumference 2πR = 100: slices in %
  let opening = 0;                     // noon, top of the circle, in viewBox 0 0 42 42
                                         // coordinates
  return (shares || []).map((p) => {
    const part = Math.min(Math.max(p.part, 0), 1);
    const end = opening + part * 100;
    let d;
    if (part >= 0.999) {
      // The full turn: an arc that comes back to its starting point is not drawn, so two
      // half circles in the same path.
      const de = xy(opening, R), mi = xy(opening + 50, R);
      d = `M ${de.join(' ')} A ${R} ${R} 0 0 1 ${mi.join(' ')} A ${R} ${R} 0 0 1 ${de.join(' ')}`;
    } else {
      const large = part > 0.5 ? 1 : 0;
      d = `M ${xy(opening, R).join(' ')} A ${R} ${R} 0 ${large} 1 ${xy(end, R).join(' ')}`;
    }
    opening = end;
    return { d, part };
  });
}

function xy(pct, r) {
  // `pct`: the position on the turn, in % (0 to 100), not in degrees: the first draft
  // treated % as degrees, and each ring only drew 28% of its turn.
  const a = (pct * 3.6 - 90) * Math.PI / 180; // noon at the top, clockwise
  const circle = (v) => Math.round(v * 1000) / 1000;   // 21.000000000000004 has no business in a path
  return [circle(21 + r * Math.cos(a)), circle(21 + r * Math.sin(a))];
}

/** A slice, spelled out: "47 %", "< 1 %" (FR) / "47%", "< 1%" (EN). */
export function fmtPart(part) {
  return formatShare(part);
}

/**
 * Consumption tokens, short: "2,48 Md" (FR) / "2.48 B" (EN), "244 M", "352 k", "12".
 */
export function fmtUsage(n) {
  return formatUsage(n);
}

// -- cache reads apart, API price equivalent
// -------------------------------------------------
//
// The server serves, per session and in total, the four counters (input, output,
// cache_read, cache_write); the price table is static (api-prices.js). The price is computed here,
// session by session: a model without a rate stays "unpriced" (null), never 0.

/**
 * The rate of a model (`[input, output, cache write, cache read]` in $ per million), or
 * null: an effort suffix does not change the model.
 */
export function priceOf(model, prices = API_PRICES) {
  const id = baseModel(String(model || '').toLowerCase());
  return Object.prototype.hasOwnProperty.call(prices, id) ? prices[id] : null;
}

/**
 * Cache reads and the rest: `{brut, cacheLu, horsCache, ecart}` (gap = cache reads − outside
 * cache). Applies to a session as well as to totals.
 */
export function cachedShares(x) {
  const cacheRead = (x && x.cache_read) || 0;
  const uncached = ((x && x.input) || 0) + ((x && x.output) || 0) + ((x && x.cache_write) || 0);
  return { brut: cacheRead + uncached, cacheLu: cacheRead, horsCache: uncached, ecart: cacheRead - uncached };
}

/**
 * The API price equivalent of a session, in $; null if its model has no rate.
 */
export function apiPrice(s, prices = API_PRICES) {
  const t = priceOf(s && s.model, prices);
  if (!t) return null;
  return (((s.input || 0) * t[0]) + ((s.output || 0) * t[1])
    + ((s.cache_write || 0) * t[2]) + ((s.cache_read || 0) * t[3])) / 1e6;
}

/**
 * The price summary of a set of sessions: `usd` (the sessions with a rate), `jetonsPrices`
 * (their tokens), `moyenParM` ($ per million priced tokens, null when nothing is priced) and
 * `sansPrix`: the tokens and the (base) models without a rate. A session with zero tokens
 * does not count there.
 */
export function priceSummary(sessions, prices = API_PRICES) {
  let usd = 0, pricedTokens = 0, tokensWithout = 0;
  const modelsWithout = new Map();
  for (const s of sessions || []) {
    const tokens = cachedShares(s).brut;
    const p = apiPrice(s, prices);
    if (p != null) { usd += p; pricedTokens += tokens; continue; }
    if (!tokens) continue;
    tokensWithout += tokens;
    const name = baseModel(s.model) || '?';
    modelsWithout.set(name, (modelsWithout.get(name) || 0) + tokens);
  }
  return { usd, jetonsPrices: pricedTokens, moyenParM: pricedTokens ? usd / pricedTokens * 1e6 : null,
    sansPrix: { jetons: tokensWithout,
      modeles: [...modelsWithout.entries()].sort((a, b) => b[1] - a[1]).map(([name]) => name) } };
}

/** Dollars, short: "6 012 $" / "$6,012", null → "sans prix" / "unpriced". */
export function fmtUsd(v) {
  return formatUsd(v);
}
