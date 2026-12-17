// @ts-check
/*
 * Odea v2 — the user's interface, usage-pure.js: the pure part of the Consumption
 * screen (a separate menu, no longer a toggle of the Sessions view). ES module without DOM
 * access, tested by tests/front/consommation-149.test.mjs.
 */

// -- consumption
// -----------------------------------------------------------------------------
//
// The route `GET /api/v3/ui/usage?window=15m|1h|5h|24h|7d` returns one row per session, with
// its tokens over the window and their split over the chart's bars (`bars`: `[bar, input,
// output, cache read, cache write]`, empty bars left out). What follows is the pure part of
// the screen: the dimensions filters and charts read, the bars, the pie slices (the
// geometry, not the drawing) and the formats. Pie charts are the user's choice.

import { currentAppLanguage, tp, translate } from './i18n-pure.js';
import { formatDecimal, formatPercent, formatShare, formatUsage, formatUsd, parisParts } from './formats-pure.js';
import { sessionLevelInfo } from './model-pure.js';
import { API_PRICES } from './api-prices.js';

/** The windows served. */
export const USAGE_WINDOWS = ['15m', '1h', '5h', '24h', '7d'];

/** The colors a chart can tell apart; what does not fit goes to "others" (0, a grey). */
export const CHART_SLOTS = 6;

// A provider keeps its color whatever is on the screen.
const PROVIDER_SLOTS = { google: 1, openai: 2, anthropic: 3, zai: 4, cursor: 5 };

/** The launch intelligence levels ordered from lightest to heaviest. */
export const LAUNCH_LEVEL_ORDER = ['basic', 'standard', 'advanced', 'expert', 'max'];

const LAUNCH_LEVEL_RANKS = { basic: 10, standard: 20, advanced: 30, expert: 40, max: 50 };

/** Normalizes a launch level reference (slug, numeric rank, or object) to its canonical slug, or ''. */
export function normalizeLaunchLevel(raw) {
  const info = sessionLevelInfo(raw);
  return info ? info.key : '';
}

/** Rank of a launch level (1..5), or 0 when unknown. */
export function launchLevelRank(level) {
  const idx = LAUNCH_LEVEL_ORDER.indexOf(normalizeLaunchLevel(level));
  return idx >= 0 ? idx + 1 : 0;
}

/** Effective launch level slug of a session row ('basic'..'max'), or '' when unknown. */
export function sessionLaunchLevel(row) {
  return normalizeLaunchLevel(row && row.level);
}

/** Localized label of a launch level ('Basique'..'Ultime' in FR, 'Basic'..'Max' in EN), or ''. */
export function launchLevelLabel(level, languageCode) {
  const key = normalizeLaunchLevel(level);
  if (!key) return '';
  const rank = LAUNCH_LEVEL_RANKS[key];
  return translate(languageCode || currentAppLanguage(), `tier.${rank}.label`);
}

/** The reasoning effort levels ordered from lightest to heaviest. */
export const REASONING_ORDER = ['low', 'medium', 'high', 'xhigh', 'max'];

/** Normalizes a reasoning effort string to lowercase, or '' when empty. */
export function normalizeReasoning(raw) {
  return String(raw || '').trim().toLowerCase();
}

/** Rank of a reasoning effort (1..5), or 0 when unknown. */
export function reasoningRank(level) {
  const idx = REASONING_ORDER.indexOf(normalizeReasoning(level));
  return idx >= 0 ? idx + 1 : 0;
}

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

/**
 * The effective reasoning level of a session row: its reported `reasoning` field first,
 * falling back to any effort suffix on `model`, or '' when unknown.
 */
export function effectiveReasoning(row) {
  const r = normalizeReasoning(row && row.reasoning);
  if (r) return r;
  const eff = modelEffort(row && row.model);
  return eff ? eff.level : '';
}

/**
 * Per-reasoning usage slices of a session row. Uses `row.by_reasoning` when the server
 * provides per-minute splits, otherwise falls back to a single slice carrying the row's
 * effective reasoning level.
 */
export function sessionReasoningSlices(row) {
  if (!row) return [];
  const fallback = effectiveReasoning(row);
  if (Array.isArray(row.by_reasoning) && row.by_reasoning.length) {
    return row.by_reasoning.map((sl) => ({
      reasoning: normalizeReasoning(sl && sl.reasoning) || fallback,
      tokens: (sl && sl.tokens) || 0,
      input: (sl && sl.input) || 0,
      output: (sl && sl.output) || 0,
      cache_read: (sl && sl.cache_read) || 0,
      cache_write: (sl && sl.cache_write) || 0,
      requests: (sl && sl.requests) || 0,
      bars: Array.isArray(sl && sl.bars) ? sl.bars : [],
    }));
  }
  return [{
    reasoning: fallback,
    tokens: row.tokens || 0,
    input: row.input || 0,
    output: row.output || 0,
    cache_read: row.cache_read || 0,
    cache_write: row.cache_write || 0,
    requests: row.requests || 0,
    bars: Array.isArray(row.bars) ? row.bars : [],
  }];
}

/** Distinct non-empty reasoning levels a session ran at in the window. */
export function sessionReasoningLevels(row) {
  const seen = new Set();
  const out = [];
  for (const sl of sessionReasoningSlices(row)) {
    if (!sl.reasoning || seen.has(sl.reasoning)) continue;
    seen.add(sl.reasoning);
    out.push(sl.reasoning);
  }
  return out;
}

/** Short display of a session's reasoning level(s) beside its model, or null if unknown. */
export function sessionReasoningSummary(row) {
  const levels = sessionReasoningLevels(row);
  return levels.length ? levels.join(', ') : null;
}

/** Composite key for the model x reasoning breakdown (`baseModel\0reasoning`). */
export function modelReasoningKey(model, reasoning) {
  const base = baseModel(model);
  if (!base) return '';
  const r = normalizeReasoning(reasoning);
  return r ? `${base}\0${r}` : base;
}

/** Splits a composite model x reasoning key back into `{ model, reasoning }`. */
export function parseModelReasoningKey(key) {
  const s = String(key || '');
  const idx = s.indexOf('\0');
  if (idx < 0) return { model: s, reasoning: '' };
  return { model: s.slice(0, idx), reasoning: s.slice(idx + 1) };
}

/** Human-readable label for a model x reasoning key ("Opus 4.6 · high" or "Opus 4.6"). */
export function modelReasoningLabel(key, labelFn) {
  const { model, reasoning } = parseModelReasoningKey(key);
  const name = labelFn ? labelFn(model) : model;
  return reasoning ? `${name} · ${reasoning}` : name;
}

/** All distinct composite model x reasoning keys present on a session row. */
export function sessionModelReasoningKeys(row) {
  const seen = new Set();
  const out = [];
  for (const sl of sessionReasoningSlices(row)) {
    const k = modelReasoningKey(row && row.model, sl.reasoning);
    if (!k || seen.has(k)) continue;
    seen.add(k);
    out.push(k);
  }
  return out;
}

/**
 * Expands each session row into one virtual row per reasoning slice so breakdowns by
 * model x reasoning or by reasoning count each minute's tokens on the right line.
 */
export function expandByReasoning(rows) {
  const out = [];
  for (const row of rows || []) {
    const hasSlices = Array.isArray(row && row.by_reasoning) && row.by_reasoning.length > 0;
    for (const sl of sessionReasoningSlices(row)) {
      if (hasSlices && !(sl.tokens > 0)) continue;
      out.push({
        ...row,
        reasoning: sl.reasoning || null,
        tokens: sl.tokens,
        input: sl.input,
        output: sl.output,
        cache_read: sl.cache_read,
        cache_write: sl.cache_write,
        requests: sl.requests,
        bars: sl.bars,
        by_reasoning: [sl],
      });
    }
  }
  return out;
}

/**
 * Reports whether `level` matches `filter`: exact match ('high'), strictly above ('>medium'),
 * at least ('>=high'), or any element of an array of filters.
 */
export function matchesReasoningFilter(level, filter) {
  if (Array.isArray(filter)) {
    return !filter.length || filter.some((f) => matchesReasoningFilter(level, f));
  }
  const f = normalizeReasoning(filter);
  if (!f) return true;
  if (f.startsWith('>=')) {
    const min = reasoningRank(f.slice(2));
    const rank = reasoningRank(level);
    return min > 0 && rank >= min;
  }
  if (f.startsWith('>')) {
    const min = reasoningRank(f.slice(1));
    const rank = reasoningRank(level);
    return min > 0 && rank > min;
  }
  return normalizeReasoning(level) === f;
}

/**
 * Returns every "above level" filter token (`>low`, `>medium`, …) satisfied by at least one
 * reasoning level on `row`.
 */
export function reasoningAboveValues(row) {
  const maxRank = Math.max(0, ...sessionReasoningLevels(row).map(reasoningRank));
  if (maxRank <= 1) return [];
  const out = [];
  for (let i = 0; i < REASONING_ORDER.length - 1; i++) {
    if (maxRank > i + 1) out.push(`>${REASONING_ORDER[i]}`);
  }
  return out;
}

/** Localized label for a reasoning filter value (exact level or threshold). */
export function reasoningFilterLabel(value, languageCode) {
  const s = normalizeReasoning(value);
  const lang = languageCode || currentAppLanguage();
  if (s.startsWith('>=')) return translate(lang, 'usage.reasoning_at_least', { level: s.slice(2) });
  if (s.startsWith('>')) return translate(lang, 'usage.reasoning_above_val', { level: s.slice(1) });
  return s;
}

function mergeSliceBars(slices) {
  const byBar = new Map();
  for (const sl of slices) {
    for (const bar of sl.bars || []) {
      const idx = bar[0];
      const cur = byBar.get(idx) || [idx, 0, 0, 0, 0];
      cur[1] += bar[1] || 0;
      cur[2] += bar[2] || 0;
      cur[3] += bar[3] || 0;
      cur[4] += bar[4] || 0;
      byBar.set(idx, cur);
    }
  }
  return [...byBar.values()].sort((a, b) => a[0] - b[0]);
}

/**
 * Projects a session row onto the reasoning slices matching active `reasoning`,
 * `reasoning_above`, and `model` (model x reasoning) filters. Returns null when nothing matches.
 */
export function projectSessionByFilters(row, state) {
  const reas = (state && state.reasoning) || [];
  const above = (state && state.reasoning_above) || [];
  const models = (state && state.model) || [];
  if (!reas.length && !above.length && !models.length) return row;

  const slices = sessionReasoningSlices(row);
  const kept = slices.filter((sl) => {
    if (reas.length && !matchesReasoningFilter(sl.reasoning, reas)) return false;
    if (above.length && !matchesReasoningFilter(sl.reasoning, above)) return false;
    if (models.length && !models.includes(modelReasoningKey(row.model, sl.reasoning))) return false;
    return true;
  });
  if (!kept.length) return null;
  if (!Array.isArray(row.by_reasoning) || !row.by_reasoning.length || kept.length === slices.length) {
    return row;
  }
  let tokens = 0, input = 0, output = 0, cache_read = 0, cache_write = 0, requests = 0;
  for (const sl of kept) {
    tokens += sl.tokens;
    input += sl.input;
    output += sl.output;
    cache_read += sl.cache_read;
    cache_write += sl.cache_write;
    requests += sl.requests;
  }
  return {
    ...row,
    reasoning: kept[0].reasoning || row.reasoning,
    tokens,
    input,
    output,
    cache_read,
    cache_write,
    requests,
    bars: mergeSliceBars(kept),
    by_reasoning: kept,
  };
}

/** Applies slice-level projection for active reasoning/model filters across usage rows. */
export function filterUsageRows(rows, state) {
  const out = [];
  for (const row of rows || []) {
    const projected = projectSessionByFilters(row, state);
    if (!projected) continue;
    if ((row.tokens || 0) > 0 && !(projected.tokens > 0)) continue;
    out.push(projected);
  }
  return out;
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
 * color it had (`held`, every color given so far) unless a bigger one now wears it, so that
 * a series does not change color at the next read nor under a filter.
 */
export function assignSlots(held, keys) {
  const top = keys.slice(0, CHART_SLOTS);
  const out = new Map();
  const taken = new Set();
  for (const key of top) {
    const slot = held && held.get(key);
    if (!slot || taken.has(slot)) continue;
    out.set(key, slot); taken.add(slot);
  }
  const free = [];
  for (let slot = 1; slot <= CHART_SLOTS; slot++) if (!taken.has(slot)) free.push(slot);
  for (const key of top) if (!out.has(key)) out.set(key, free.shift());
  return out;
}

/** The colors of the providers: the known ones keep theirs, the others share what is left. */
export function providerSlots(keys) {
  const out = new Map(keys.filter((k) => PROVIDER_SLOTS[k]).map((k) => [k, PROVIDER_SLOTS[k]]));
  const taken = new Set(out.values());
  const free = [];
  for (let slot = CHART_SLOTS; slot >= 1; slot--) if (!taken.has(slot)) free.push(slot);
  for (const key of keys) if (!out.has(key) && free.length) out.set(key, free.shift());
  return out;
}

/** The dimensions that tell the rows apart: one with a single value would split nothing. */
export function splittingDims(rows, dims) {
  return dims.filter((d) => groupRows(d.expanded ? expandByReasoning(rows) : rows, d.of).length > 1);
}

/**
 * Split dimensions offered on the Usage screen. Starts from `splittingDims`, and whenever
 * a provider or launch level filter is active, keeps `thread` and `session` selectable as
 * soon as at least one row carries a value so operators can immediately drill down.
 */
export function drilldownDims(rows, dims, opts = {}) {
  const drill = Boolean(opts && opts.provider) || (Array.isArray(opts && opts.level) && opts.level.length > 0);
  if (!drill) return splittingDims(rows, dims);
  const keep = new Set(['thread', 'session']);
  return (dims || []).filter((d) => {
    const groups = groupRows(d.expanded ? expandByReasoning(rows) : rows, d.of);
    return groups.length > 1 || (keep.has(d.key) && groups.length >= 1);
  });
}

/** The rows that consumed something in the bar `index`, with what they consumed in it. */
export function rowsInBar(rows, index) {
  return (rows || []).map((row) => {
    const bar = (row.bars || []).find(([i]) => i === index);
    return { ...row, tokens: bar ? bar.slice(1).reduce((a, b) => a + b, 0) : 0 };
  }).filter((row) => row.tokens > 0);
}

/**
 * The bars of the chart: `[{ from, to, total, parts: [{ key, value }] }]`, in ms and tokens. `slots`: the groups with a color of their own, in the
 * stacking order; the others add up under the key null.
 */

export {
  usageBars, streamLayers, axisTop, axisTimes, pieShares, sumRows, pieArcs, fmtPart, fmtUsage, priceOf, cachedShares, apiPriceSplit, apiPrice, priceSummary, CACHE_REWRITE_MIN_TOKENS, CACHE_REWRITE_MIN_RATIO, CACHE_REWRITE_FALLBACK_MIN_TOKENS, CACHE_REWRITE_FALLBACK_MIN_SHARE, CACHE_REWRITE_ABSOLUTE_MIN_TOKENS, cacheRewriteSignal, cacheRewriteBadge, countCacheRewrites, partialPriceBadge, fmtUsd,
} from './usage-series-pure.js';
