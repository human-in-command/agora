// @ts-check
/*
 * Odea v2 — usage-series-pure.js: the chart series of the Consumption screen: streamchart
 * bars and layers, time axes, pie shares and arcs, totals, prices and cache-rewrite signals.
 * Pure: no DOM, no network.
 */

import { currentAppLanguage, tp, translate } from './i18n-pure.js';
import { formatDecimal, formatPercent, formatShare, formatUsage, formatUsd, parisParts } from './formats-pure.js';
import { API_PRICES } from './api-prices.js';

/**
 * The identifier of a model without its effort level: the connector sometimes returns
 * `claude-sonnet-5-5-medium` for the same session as `claude-sonnet-5-5`. Effort does not
 * make another model ("Sonnet 5.5" and "Sonnet 5.5 Medium" read as two models, and the ring
 * painted them in the same color). The other suffixes ("fast") stay: those are models.
 */
export function baseModel(model) {
  return String(model || '').replace(/-(low|medium|high|xhigh|max)$/i, '');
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


export function usageBars(usage, rows, keyOf, slots) {
  const start = Date.parse(usage.since);
  const step = (usage.step_s || 60) * 1000;
  const order = [...slots.keys(), null];
  const bars = Array.from({ length: usage.bar_count || 0 }, (_, i) => ({
    from: start + i * step, to: start + (i + 1) * step, total: 0, byKey: new Map() }));
  for (const row of rows || []) {
    const own = keyOf(row);
    const key = slots.has(own) ? own : null;
    for (const [i, ...counts] of row.bars || []) {
      const bar = bars[i];
      if (!bar) continue;
      const value = counts.reduce((a, b) => a + b, 0);
      bar.total += value;
      bar.byKey.set(key, (bar.byKey.get(key) || 0) + value);
    }
  }
  return bars.map(({ byKey, ...bar }) => ({ ...bar,
    parts: order.filter((k) => byKey.get(k)).map((k) => ({ key: k, value: byKey.get(k) })) }));
}

/** A soft line through points: flat at each of them, so it never leaves the two it joins. */
function softLine(points) {
  return points.map(([x, y], i) => {
    if (!i) return `${x} ${y}`;
    const [px, py] = points[i - 1];
    const mid = Math.round((px + x) * 50) / 100;
    return `C${mid} ${py} ${mid} ${y} ${x} ${y}`;
  }).join('');
}

/**
 * The bars as stacked layers, from the bottom up: `[{ key, area, edge }]`, SVG path data in a
 * frame of 100 by 100 whose top stands for `top`. The lines go through the real totals: never
 * below zero, never above a peak. `keys`: the stacking order; one that used nothing has no layer.
 */
export function streamLayers(bars, keys, top) {
  const round = (v) => Math.round(v * 100) / 100;
  const heights = bars.map(() => 0);
  const line = () => {
    const points = heights.map((v, i) => [round((i + 0.5) / bars.length * 100), round(100 - v / top * 100)]);
    return points.length ? [[0, points[0][1]], ...points, [100, points[points.length - 1][1]]] : [];
  };
  const out = [];
  for (const key of keys) {
    const below = line();
    let used = 0;
    bars.forEach((bar, i) => {
      const part = bar.parts.find((p) => p.key === key);
      if (part) { heights[i] += part.value; used += part.value; }
    });
    if (!used) continue;
    const edge = `M${softLine(line())}`;
    out.push({ key, edge, area: `${edge}L${softLine(below.reverse())}Z` });
  }
  return out;
}

/**
 * The legend of the bars: `[{ key, slot }]`, only what the chart really shows, the biggest first;
 * what has no color of its own (`key` null, slot 0) comes last, so that the grey is always named.
 */
export function legendEntries(bars, slots) {
  const sums = new Map();
  for (const bar of bars || []) for (const p of bar.parts) sums.set(p.key, (sums.get(p.key) || 0) + p.value);
  return [...sums].filter(([, total]) => total > 0)
    .sort(([a, x], [b, y]) => Number(a == null) - Number(b == null) || y - x)
    .map(([key]) => ({ key, slot: slots.get(key) || 0 }));
}

/** The round number just above `v`, for the top of an axis. */
export function axisTop(v) {
  if (!(v > 0)) return 1;
  const unit = 10 ** Math.floor(Math.log10(v));
  return [1, 1.2, 1.6, 2, 2.4, 3, 4, 5, 6, 8, 10].map((k) => k * unit).find((k) => k >= v * 0.999);
}

const TICK_MIN = { '15m': 5, '1h': 15, '5h': 60, '24h': 240, '7d': 1440 };

/** The times marked under the chart, on round local hours: `[ms, …]`. */
export function axisTimes(window, fromMs, toMs) {
  const step = (TICK_MIN[window] || 240) * 60e3;
  const p = parisParts(new Date(fromMs));
  const num = (v) => Number(v || 0);
  const local = Date.UTC(num(p.year), num(p.month) - 1, num(p.day), num(p.hour), num(p.minute), num(p.second));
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
 * null: an effort suffix does not change the underlying model; no suffix is ever parsed
 * away (free or local plans are handled structurally via `billing_tier`, not by name).
 * A prefixed identifier (`account:…/GLM-5.4`, `openrouter/google/…`) falls back to its
 * last path segment.
 */
export function priceOf(model, prices = API_PRICES) {
  const raw = String(model || '').trim().toLowerCase();
  if (!raw) return null;
  const has = (k) => Object.prototype.hasOwnProperty.call(prices, k);
  const lookup = (s) => {
    const id = baseModel(s);
    return has(id) ? prices[id] : null;
  };
  const direct = lookup(raw);
  if (direct) return direct;
  if (raw.includes('/')) return lookup(raw.split('/').pop());
  return null;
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
 * Active vs cache-read API price equivalent of a session, in $:
 * `{ totalUsd, activeUsd, cacheReadUsd, activeShare, cacheReadShare }`, or null when the
 * model has no rate (never forced to 0).
 */
export function apiPriceSplit(s, prices = API_PRICES) {
  const t = priceOf(s && s.model, prices);
  if (!t) return null;
  const activeUsd = (((s.input || 0) * t[0]) + ((s.output || 0) * t[1])
    + ((s.cache_write || 0) * t[2])) / 1e6;
  const cacheReadUsd = ((s.cache_read || 0) * t[3]) / 1e6;
  const totalUsd = activeUsd + cacheReadUsd;
  return {
    totalUsd,
    activeUsd,
    cacheReadUsd,
    activeShare: totalUsd > 0 ? activeUsd / totalUsd : null,
    cacheReadShare: totalUsd > 0 ? cacheReadUsd / totalUsd : null,
  };
}

/**
 * The API price equivalent of a session, in $; null if its model has no rate.
 */
export function apiPrice(s, prices = API_PRICES) {
  const split = apiPriceSplit(s, prices);
  return split ? split.totalUsd : null;
}

/**
 * The price summary of a set of sessions: `usd` (the sessions with a rate), `activeUsd`
 * (`input + output + cache_write`), `cacheReadUsd` (`cache_read`), `activeShare` and
 * `cacheReadShare` (fractions of `usd` in `[0, 1]`, or null when `usd === 0`),
 * `jetonsPrices` (their tokens), `moyenParM` ($ per million priced tokens, null when nothing
 * is priced), `pricedShare` (fraction of tokens with a rate, in `[0, 1]`, or null when empty),
 * `partial` (true when both priced and unpriced tokens are present) and `sansPrix`: the
 * tokens and the (base) models without a rate. A session with zero tokens does not count there.
 */
export function priceSummary(sessions, prices = API_PRICES) {
  let usd = 0, activeUsd = 0, cacheReadUsd = 0, pricedTokens = 0, tokensWithout = 0;
  const modelsWithout = new Map();
  for (const s of sessions || []) {
    const tokens = cachedShares(s).brut;
    const split = apiPriceSplit(s, prices);
    if (split != null) {
      usd += split.totalUsd;
      activeUsd += split.activeUsd;
      cacheReadUsd += split.cacheReadUsd;
      pricedTokens += tokens;
      continue;
    }
    // Free and local accounts are structurally outside API pricing: never flag them
    // as unpriced. Only genuinely unpriced paid models feed the "partial" badge.
    if (s && (s.billing_tier === 'free' || s.billing_tier === 'local')) continue;
    if (!tokens) continue;
    tokensWithout += tokens;
    const name = baseModel(s.model) || '?';
    modelsWithout.set(name, (modelsWithout.get(name) || 0) + tokens);
  }
  const totalTokens = pricedTokens + tokensWithout;
  return {
    usd,
    activeUsd,
    cacheReadUsd,
    activeShare: usd > 0 ? activeUsd / usd : null,
    cacheReadShare: usd > 0 ? cacheReadUsd / usd : null,
    jetonsPrices: pricedTokens,
    moyenParM: pricedTokens ? usd / pricedTokens * 1e6 : null,
    pricedShare: totalTokens ? pricedTokens / totalTokens : null,
    partial: pricedTokens > 0 && tokensWithout > 0,
    sansPrix: {
      jetons: tokensWithout,
      modeles: [...modelsWithout.entries()].sort((a, b) => b[1] - a[1]).map(([name]) => name),
    },
  };
}

/** Minimum cache-write tokens before a session can be flagged for heavy cache rewrites. */
export const CACHE_REWRITE_MIN_TOKENS = 100_000;
/** Minimum `cache_write / context_used` multiple to flag heavy cache rewrites. */
export const CACHE_REWRITE_MIN_RATIO = 2;
/** Fallback cache-write floor when `context_used` is absent (2x a typical 200k context). */
export const CACHE_REWRITE_FALLBACK_MIN_TOKENS = 400_000;
/** Fallback minimum `cache_write / total` share when `context_used` is absent. */
export const CACHE_REWRITE_FALLBACK_MIN_SHARE = 0.2;
/** Absolute cache-write floor: 1 M written is heavy whatever a diluted share says. */
export const CACHE_REWRITE_ABSOLUTE_MIN_TOKENS = 1_000_000;

/**
 * Detects sessions with heavy cache rewrites (e.g. repeated 1-hour cache expirations).
 * Ratio mode divides `cache_write / context_used` (floor `>= 100k`, multiple `>= 2x`) only
 * when the context counter measures a window: a cumulative `context_nature` is a lifetime
 * total, never a divisor. Otherwise the fallback guard flags `>= 400k` written and `>= 20%`
 * of tokens — or `>= 1 M` written outright, which catches cumulative sessions whose reads
 * dilute the share below the guard. Returns null when the session is not flagged.
 */
export function cacheRewriteSignal(row) {
  if (!row) return null;
  const cacheWrite = Number(row.cache_write) || 0;
  if (cacheWrite < CACHE_REWRITE_MIN_TOKENS) return null;
  const total = cachedShares(row).brut;
  const share = total > 0 ? cacheWrite / total : null;
  const contextUsed = Number(row.context_used);
  const isCumulative = String(row.context_nature || '').toLowerCase() === 'cumulative';
  const hasFillContext = !isCumulative && Number.isFinite(contextUsed) && contextUsed > 0;
  if (hasFillContext) {
    const ratio = cacheWrite / contextUsed;
    if (ratio < CACHE_REWRITE_MIN_RATIO) return null;
    return { flagged: true, mode: 'ratio', cacheWrite, contextUsed, ratio, share };
  }
  if (cacheWrite >= CACHE_REWRITE_ABSOLUTE_MIN_TOKENS
    || (cacheWrite >= CACHE_REWRITE_FALLBACK_MIN_TOKENS && share != null && share >= CACHE_REWRITE_FALLBACK_MIN_SHARE)) {
    return { flagged: true, mode: 'fallback', cacheWrite, contextUsed: null, ratio: null, share };
  }
  return null;
}

/** Localized discreet badge label and tooltip for a cache-rewrite signal, or null. */
export function cacheRewriteBadge(signal, languageCode) {
  if (!signal || !signal.flagged) return null;
  const lang = languageCode || currentAppLanguage();
  if (signal.mode === 'ratio') {
    const mult = formatDecimal(signal.ratio, signal.ratio >= 10 ? 0 : 1, lang);
    return {
      label: translate(lang, 'usage.cache_rewrite_badge_ratio', { mult }),
      tip: translate(lang, 'usage.cache_rewrite_tip_ratio', {
        write: formatUsage(signal.cacheWrite, lang),
        ctx: formatUsage(signal.contextUsed, lang),
        mult,
      }),
    };
  }
  const pct = formatShare(signal.share, lang);
  return {
    label: translate(lang, 'usage.cache_rewrite_badge_fallback', { pct }),
    tip: translate(lang, 'usage.cache_rewrite_tip_fallback', {
      write: formatUsage(signal.cacheWrite, lang),
      pct,
    }),
  };
}

/** Counts sessions flagged for heavy cache rewrites and sums their cache-write tokens. */
export function countCacheRewrites(rows) {
  let count = 0, cacheWrite = 0;
  for (const row of rows || []) {
    const sig = cacheRewriteSignal(row);
    if (!sig) continue;
    count += 1;
    cacheWrite += sig.cacheWrite;
  }
  return { count, cacheWrite };
}

/**
 * Discreet badge label when only a fraction of tokens in a price summary has a known rate:
 * "Partiel (62 %)" (FR) / "Partial (62%)" (EN), or null when everything or nothing is priced.
 */
export function partialPriceBadge(summary, languageCode) {
  if (!summary || !summary.partial) return null;
  const share = summary.pricedShare;
  if (!(share > 0 && share < 1)) return null;
  const pct = share >= 0.995
    ? formatPercent(99, 0, languageCode)
    : formatShare(share, languageCode);
  return translate(languageCode || currentAppLanguage(), 'usage.partial_badge', { pct });
}

/** Dollars, short: "6 012 $" / "$6,012", null → "sans prix" / "unpriced". */
export function fmtUsd(v) {
  return formatUsd(v);
}
