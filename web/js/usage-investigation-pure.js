/*
 * Odea v2 — usage-investigation-pure.js: pure DOM-free investigation logic for the
 * Consumption (`/usage`) screen: extended periods, metric modes, structured anomaly
 * detection, filtered KPIs, metric-aware streamchart bars, tier insight, provider ribbon
 * and token-split bar shares. Native ES module, no build tool.
 */
// @ts-check
/** @typedef {import('../../tests/front/types/api.js').UIUsageSessionRow} UIUsageSessionRow @typedef {import('../../tests/front/types/api.js').QuotaAccount} QuotaAccount @typedef {import('../../tests/front/types/api.js').QuotaDelta} QuotaDelta @typedef {import('../../tests/front/types/api.js').UsagePayload} UsagePayload @typedef {import('../../tests/front/types/api.js').QuotaWindow} QuotaWindow */

import { currentAppLanguage, tp, translate } from './i18n-pure.js';
import { summarizeCalls, callsReported } from './usage-calls-pure.js';
import { formatDecimal, formatInteger, formatPercent, formatShare, parisParts } from './formats-pure.js';
import {
  CHART_SLOTS,
  LAUNCH_LEVEL_ORDER,
  cacheRewriteBadge,
  cacheRewriteSignal,
  cachedShares,
  countCacheRewrites,
  fmtUsage,
  launchLevelLabel,
  priceSummary,
  sessionLaunchLevel,
  sumRows,
} from './usage-pure.js';
import {
  STALE_S,
  groupByScope,
  levelTier,
  quotaPercent,
  mainScope, scopeLabel,
  shownWindows,
} from './plan-metering-core-pure.js';
import {
  BILLING_TIER_ORDER,
  accountLiveUsage,
  orderProvidersByImportance,
  partitionProviderQuotas,
  providerBillingTier,
  ribbonAccounts,
  ribbonDisplayName,
  ribbonKeepsAccount,
  ribbonTierLabel,
} from './plan-metering-ribbon-pure.js';

export const USAGE_PRESETS = Object.freeze(['15m', '1h', '5h', '24h', '7d', '30d', '90d', 'quota', 'all']);
export const USAGE_METRICS = Object.freeze(['quota', 'requests', 'active', 'sessions', 'raw']);
/** Share of the model's own context window above which `high_ctx` fires (#1039). */
export const HIGH_CONTEXT_RATIO = 0.75;

const WINDOW_SPAN_MS = {
  '5h': 5 * 3600e3,
  day: 24 * 3600e3,
  jour: 24 * 3600e3,
  week: 7 * 24 * 3600e3,
  semaine: 7 * 24 * 3600e3,
  month: 30 * 24 * 3600e3,
  cycle: 30 * 24 * 3600e3,
};

const TIER_DISPLAY_ORDER = [...LAUNCH_LEVEL_ORDER].reverse(); // max -> expert -> advanced -> standard -> basic
export const TIER_SLOTS = Object.freeze({ expert: 1, advanced: 2, standard: 3, basic: 4, max: 5 });

/** Active tokens (input + output, excluding cached reads and cache writes). */
/** @param {UIUsageSessionRow|null|undefined} s @returns {number} */
export function sessionActiveTokens(s) {
  if (!s) return 0;
  return (Number(s.input) || 0) + (Number(s.output) || 0);
}

/** Whether a session's peak context is high: `>= 75%` of the model's own window.
 * Without a known window there is nothing to measure against, so no flag (#1039);
 * never for cumulative natures. */
/** @param {UIUsageSessionRow|null|undefined} s @returns {boolean} */
export function isHighContextSession(s) {
  if (!s || s.context_nature === 'cumulative') return false;
  const ctx = Number(s.context_used) || 0;
  const max = Number(s.context_max) || 0;
  if (max <= 0) return false;
  return ctx / max >= HIGH_CONTEXT_RATIO;
}

/** Structured anomaly signals on one usage session row (zero prose regex): `zero_msg`, `high_ctx`, `cache_rewrite`. */
/** @param {UIUsageSessionRow|null|undefined} s @returns {{kind: string, code: string}[]} */
export function sessionAnomalies(s) {
  if (!s) return [];
  const out = [];
  const hasMsgTotal = s.messages_total != null && Number.isFinite(Number(s.messages_total));
  const reqs = Number(s.requests) || 0;
  const toks = Number(s.tokens) || 0;
  if (hasMsgTotal && Number(s.messages_total) === 0 && (reqs >= 2 || toks >= 20_000)) {
    out.push({ kind: 'zero_msg', code: 'zero_msg', requests: reqs, tokens: toks });
  }
  if (isHighContextSession(s)) {
    out.push({ kind: 'high_ctx', code: 'high_ctx', contextUsed: Number(s.context_used) || 0 });
  }
  const rew = cacheRewriteSignal(s);
  if (rew && rew.flagged) {
    out.push({ kind: 'cache_rewrite', code: 'cache_rewrite', signal: rew, badge: cacheRewriteBadge(rew) });
  }
  return out;
}

/** True when a session exhibits at least one anomaly signal. */
/** @param {UIUsageSessionRow|null|undefined} s @returns {boolean} */
export function isAnomalySession(s) {
  return sessionAnomalies(s).length > 0;
}

/** Status & anomaly facet tags shared by filters, quick-views, KPI clicks and state tabs. */
/** @param {UIUsageSessionRow|null|undefined} s @returns {string[]} */
export function sessionStatusTags(s) {
  if (!s) return [];
  const tags = [s.open ? 'open' : 'ended'];
  const anoms = sessionAnomalies(s);
  if (anoms.length) {
    tags.push('anomaly');
    for (const a of anoms) tags.push(a.kind);
  }
  return tags;
}

/** Numeric value of a session row under the selected metric mode. */
/** @param {UIUsageSessionRow|null|undefined} s @param {string} [metric] @returns {number} */
export function rowMetricValue(s, metric = 'quota') {
  if (!s) return 0;
  switch (metric) {
    case 'quota': return s.quota_share_pct != null && Number.isFinite(Number(s.quota_share_pct)) ? Number(s.quota_share_pct) : 0;
    case 'active': return sessionActiveTokens(s);
    case 'sessions': return 1;
    case 'requests': return callsReported(s) ? Number(s.requests) || 0 : 0;
    case 'raw':
    default: return Number(s.tokens) || 0;
  }
}

/** Localized short formatter for any value under the selected metric mode. */
/** @param {number|null|undefined} val @param {string} [metric] @param {string} [lang] @returns {string} */
export function formatMetricValue(val, metric = 'quota', lang) {
  const l = lang || currentAppLanguage();
  const n = Number(val) || 0;
  switch (metric) {
    case 'quota': {
      if (n <= 0) return '0 %';
      // Shares summed across several quota windows read as windows, not as a percent over 100.
      if (n > 100) { const w = Math.round((n / 100) * 10) / 10; return translate(l, w === 1 ? 'usage.quota_window_one' : 'usage.quota_window_many', { n: formatDecimal(w, 1, l) }); }
      const dec = n >= 10 ? 0 : (n >= 1 ? 1 : 2);
      return formatPercent(n, dec, l);
    }
    case 'active':
    case 'raw':
      return fmtUsage(Math.round(n));
    case 'sessions':
    case 'requests':
    default:
      return formatInteger(Math.round(n), l);
  }
}

/** "Quota window" preset range `[fromIso, toIso]` from the provider's primary window, else 7 d. */
/** @param {QuotaAccount[]|null} accounts @param {string|null} [chosenProvider] @param {number} [nowMs] @returns {{from: string, to: string, window: string, provider: string|null}} */
export function computeQuotaWindowRange(accounts, chosenProvider, nowMs = Date.now()) {
  const endMs = nowMs;
  const list = Array.isArray(accounts) ? accounts : [];
  const matched = chosenProvider
    ? list.filter((a) => a && a.provider === chosenProvider)
    : list;
  for (const acc of matched) {
    const qs = shownWindows([acc], nowMs).qs;
    if (!qs.length) continue;
    const part = partitionProviderQuotas(groupByScope(qs), acc.primary_scope ?? null);
    const w = part.longWindow || qs[0];
    if (!w) continue;
    const span = WINDOW_SPAN_MS[String(w.window || '').toLowerCase()] || (7 * 24 * 3600e3);
    const resetMs = w.resets_at ? Date.parse(w.resets_at) : NaN;
    let startMs = Number.isFinite(resetMs) && resetMs > endMs ? resetMs - span : endMs - span;
    if (startMs >= endMs - 15 * 60e3) startMs = endMs - span;
    return {
      from: new Date(startMs).toISOString(),
      to: new Date(endMs).toISOString(),
      window: w.window || 'week',
      provider: acc.provider || chosenProvider || null,
    };
  }
  return {
    from: new Date(endMs - 7 * 24 * 3600e3).toISOString(),
    to: new Date(endMs).toISOString(),
    window: 'week',
    provider: chosenProvider || null,
  };
}

/** Builds the `/api/v3/ui/usage` query string for any preset or explicit custom range. */
/** @param {{preset?: string, customFrom?: string|null, customTo?: string|null, accounts?: QuotaAccount[], chosenProvider?: string|null, nowMs?: number}} [opts] @returns {string} */
export function buildUsageApiQuery({ preset = '24h', customFrom = null, customTo = null, accounts = [], chosenProvider = null, nowMs = Date.now() } = {}) {
  if (preset === 'custom' && customFrom) {
    const params = new URLSearchParams({ from: customFrom });
    if (customTo) params.set('to', customTo);
    return `/api/v3/ui/usage?${params.toString()}`;
  }
  if (preset === 'quota') {
    const range = computeQuotaWindowRange(accounts, chosenProvider, nowMs);
    const params = new URLSearchParams({ from: range.from, to: range.to });
    return `/api/v3/ui/usage?${params.toString()}`;
  }
  const win = ['15m', '1h', '5h', '24h', '7d', '30d', '90d', 'all'].includes(preset) ? preset : '24h';
  return `/api/v3/ui/usage?window=${encodeURIComponent(win)}`;
}

/** Converts an ISO timestamp or ms to `YYYY-MM-DDTHH:mm` in local browser time for `<input type="datetime-local">`. */
/** @param {string|number} isoOrMs @returns {string} */
export function toDateTimeLocal(isoOrMs) {
  const ms = typeof isoOrMs === 'number' ? isoOrMs : Date.parse(isoOrMs);
  if (!Number.isFinite(ms)) return '';
  const d = new Date(ms);
  const pad = (n) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

/** Computes the 5 investigation KPI blocks strictly from the filtered `rows` slice. */
/** @param {UIUsageSessionRow[]|null} rows @param {Record<string, QuotaDelta>|null} [quotaDeltas] @param {string|null} [chosenProvider] @returns {object} */
export function computeInvestigationKpis(rows, quotaDeltas = {}, chosenProvider = null) {
  const list = Array.isArray(rows) ? rows : [];
  const sums = sumRows(list);
  const pc = cachedShares(sums);
  const active = (sums.input || 0) + (sums.output || 0);
  const calls = summarizeCalls(list);
  const price = priceSummary(list);
  const rewrites = countCacheRewrites(list);

  let quotaSum = 0;
  let measuredRows = 0;
  const provShareSums = new Map();
  let anomCount = 0;
  let zeroMsgCount = 0;
  let highCtxCount = 0;
  let rewriteCount = 0;
  let anomQuotaSum = 0;

  for (const s of list) {
    if (s.quota_share_pct != null && Number.isFinite(Number(s.quota_share_pct))) {
      const q = Number(s.quota_share_pct);
      quotaSum += q;
      measuredRows += 1;
      if (s.provider) provShareSums.set(s.provider, (provShareSums.get(s.provider) || 0) + q);
    }
    const anoms = sessionAnomalies(s);
    if (anoms.length) {
      anomCount += 1;
      if (anoms.some((a) => a.kind === 'zero_msg')) zeroMsgCount += 1;
      if (anoms.some((a) => a.kind === 'high_ctx')) highCtxCount += 1;
      if (anoms.some((a) => a.kind === 'cache_rewrite')) rewriteCount += 1;
      if (s.quota_share_pct != null && Number.isFinite(Number(s.quota_share_pct))) {
        anomQuotaSum += Number(s.quota_share_pct);
      }
    }
  }

  const deltas = quotaDeltas && typeof quotaDeltas === 'object' ? quotaDeltas : {};
  let deltaInfo = null;
  if (chosenProvider && deltas[chosenProvider]) {
    deltaInfo = deltas[chosenProvider];
  } else if (provShareSums.size === 1) {
    const onlyProv = [...provShareSums.keys()][0];
    deltaInfo = deltas[onlyProv] || null;
  } else if (provShareSums.size > 1) {
    const topProv = [...provShareSums.entries()].sort((a, b) => b[1] - a[1])[0][0];
    deltaInfo = deltas[topProv] || null;
  }

  const measuredProviders = [...provShareSums.entries()]
    .map(([provider, sumPct]) => ({ provider, sumPct }))
    .sort((a, b) => b.sumPct - a.sumPct);

  return {
    sessions: list.length,
    quota: {
      hasMeasured: measuredRows > 0,
      sumPct: quotaSum,
      measuredRows,
      measuredProviders,
      provider: chosenProvider || (provShareSums.size === 1 ? [...provShareSums.keys()][0] : null),
      window: deltaInfo ? deltaInfo.window : null,
      scope: deltaInfo ? deltaInfo.scope : null,
      uncertaintyPct: deltaInfo ? deltaInfo.uncertainty_pct : null,
      deltaPct: deltaInfo ? deltaInfo.delta_pct : null,
      multiProvider: !chosenProvider && provShareSums.size > 1,
    },
    active: {
      total: active,
      input: sums.input || 0,
      output: sums.output || 0,
      shareOfRaw: pc.brut > 0 ? active / pc.brut : 0,
    },
    cache: {
      cacheRead: pc.cacheLu,
      shareOfRaw: pc.brut > 0 ? pc.cacheLu / pc.brut : 0,
      rawTotal: pc.brut,
      rewrites,
    },
    requestsAndCost: {
      requests: calls.calls,
      sessions: list.length,
      callSessions: calls.reportedRows, // 0: not measured (not zero); the average skips unreported sessions
      avgReqPerSession: calls.reportedRows ? calls.calls / calls.reportedRows : 0,
      price,
    },
    anomalies: {
      count: anomCount,
      zeroMsgCount,
      highCtxCount,
      rewriteCount,
      quotaShareSum: anomQuotaSum,
    },
  };
}

/** Metric-aware chronological streamchart bars, working across every window and custom ranges. */
/** @param {UsagePayload|null} usage @param {UIUsageSessionRow[]|null} rows @param {(s: UIUsageSessionRow) => string|number|null} dimOf @param {Map<any, number>|null} slots @param {string} [metric] @returns {Array.<{from: number, to: number, total: number, parts: Array.<{key: any, value: number}>}>} */
export function usageMetricBars(usage, rows, dimOf, slots, metric = 'quota') {
  const count = (usage && Number(usage.bar_count)) || 0;
  if (!count) return [];
  const stepMs = ((usage && Number(usage.step_s)) || 60) * 1000;
  const start = Date.parse(usage.since);
  const bars = Array.from({ length: count }, (_, i) => ({
    from: start + i * stepMs,
    to: start + (i + 1) * stepMs,
    by: new Map(),
    seenSessions: metric === 'sessions' ? new Map() : null,
  }));

  for (const s of rows || []) {
    const k0 = dimOf(s);
    const key = slots && slots.has(k0) ? k0 : null;
    const sb = Array.isArray(s.bars) ? s.bars : [];
    if (!sb.length) continue;

    // Precompute weights across this session's bars when distributing quota or requests.
    let weightTotal = 0;
    let useRawFallback = false;
    if (metric === 'quota' || metric === 'requests') {
      for (const b of sb) weightTotal += (b[1] || 0) + (b[2] || 0);
      if (weightTotal <= 0) {
        useRawFallback = true;
        for (const b of sb) weightTotal += (b[1] || 0) + (b[2] || 0) + (b[3] || 0) + (b[4] || 0);
      }
    }

    const sessionTotal = metric === 'quota'
      ? (s.quota_share_pct != null ? Number(s.quota_share_pct) : 0)
      : (metric === 'requests' ? (Number(s.requests) || 0) : 0);

    for (const [i, inp = 0, out = 0, cr = 0, cw = 0] of sb) {
      if (i < 0 || i >= count) continue;
      let val = 0;
      if (metric === 'raw') val = inp + out + cr + cw;
      else if (metric === 'active') val = inp + out;
      else if (metric === 'sessions') {
        const set = bars[i].seenSessions.get(key) || new Set();
        const sid = s.id != null ? s.id : Symbol();
        if (!set.has(sid)) {
          set.add(sid);
          bars[i].seenSessions.set(key, set);
          val = 1;
        }
      } else if (sessionTotal > 0 && weightTotal > 0) {
        const bw = useRawFallback ? (inp + out + cr + cw) : (inp + out);
        val = sessionTotal * (bw / weightTotal);
      }
      if (val > 0) bars[i].by.set(key, (bars[i].by.get(key) || 0) + val);
    }
  }

  return bars.map(({ from, to, by }) => {
    const parts = [...by.entries()].map(([key, value]) => ({ key, value })).sort((a, b) => b.value - a.value);
    return { from, to, total: parts.reduce((a, p) => a + p.value, 0), parts };
  });
}

/** Clean round time-axis ticks for any window length (15 min up to 365 days): `{ ms, at, mode }`, `mode` `'time'` or `'day'`. */
/** @param {number} startMs @param {number} endMs @returns {Array.<{ms: number, at: number, mode: string}>} */
export function usageAxisTicks(startMs, endMs) {
  const span = Math.max(1, endMs - startMs);
  const hour = 3600e3;
  const day = 24 * hour;
  let step;
  let mode = 'time';
  if (span <= 25 * 60e3) step = 5 * 60e3;
  else if (span <= 2 * hour) step = 15 * 60e3;
  else if (span <= 8 * hour) step = hour;
  else if (span <= 36 * hour) step = 4 * hour;
  else if (span <= 10 * day) { step = day; mode = 'day'; }
  else if (span <= 45 * day) { step = 5 * day; mode = 'day'; }
  else if (span <= 120 * day) { step = 14 * day; mode = 'day'; }
  else { step = 30 * day; mode = 'day'; }

  const p0 = parisParts(new Date(startMs));
  const rawOff = Date.UTC(Number(p0.year), Number(p0.month) - 1, Number(p0.day), Number(p0.hour), Number(p0.minute))
    - Math.floor(startMs / 60e3) * 60e3;
  const offset = Number.isFinite(rawOff) ? rawOff : 0;
  const localStart = startMs + offset;
  let cur = Math.ceil(localStart / step) * step;
  const out = [];
  while (cur - offset <= endMs && out.length < 10) {
    const ms = cur - offset;
    if (ms >= startMs && ms <= endMs) out.push({ ms, at: (ms - startMs) / span, mode });
    cur += step;
  }
  return out;
}

/** Computes the side-by-side tier comparison table (`N sessions`, `Avg / session`, `Share %`) from the filtered `rows` slice. */
/** @param {UIUsageSessionRow[]|null} rows @param {string} [metric] @param {string} [lang] @returns {object[]} */
export function computeTierComparison(rows, metric = 'quota', lang) {
  const list = Array.isArray(rows) ? rows : [];
  const l = lang || currentAppLanguage();
  const byTier = new Map();
  for (const s of list) {
    const key = sessionLaunchLevel(s) || 'unknown';
    const cur = byTier.get(key) || { key, sessions: 0, totalMetric: 0, activeTokens: 0, quotaSum: 0, rawTokens: 0, requests: 0, callSessions: 0 };
    cur.sessions += 1;
    cur.totalMetric += rowMetricValue(s, metric);
    cur.activeTokens += sessionActiveTokens(s);
    cur.quotaSum += s.quota_share_pct != null ? Number(s.quota_share_pct) : 0;
    cur.rawTokens += Number(s.tokens) || 0;
    cur.requests += Number(s.requests) || 0; cur.callSessions += callsReported(s) ? 1 : 0;
    byTier.set(key, cur);
  }

  const orderedKeys = [
    ...TIER_DISPLAY_ORDER.filter((k) => byTier.has(k)),
    ...(byTier.has('unknown') ? ['unknown'] : []),
  ];
  const entries = orderedKeys.map((k) => byTier.get(k));
  const totalMetric = entries.reduce((a, e) => a + e.totalMetric, 0);
  const maxMetric = Math.max(0, ...entries.map((e) => e.totalMetric));

  return entries.map((e) => ({
    ...e,
    slot: TIER_SLOTS[e.key] || 0,
    label: e.key === 'unknown' ? translate(l, 'usage.tiers_unknown') : launchLevelLabel(e.key, l),
    callsUnmeasured: metric === 'requests' && e.callSessions === 0,
    avgPerSession: e.sessions ? e.totalMetric / (metric === 'requests' ? e.callSessions || 1 : e.sessions) : 0,
    activeAvgPerSession: e.sessions ? e.activeTokens / e.sessions : 0,
    quotaAvgPerSession: e.sessions ? e.quotaSum / e.sessions : 0,
    share: totalMetric > 0 ? e.totalMetric / totalMetric : 0,
    barPct: maxMetric > 0 ? Math.max(3, Math.round((e.totalMetric / maxMetric) * 100)) : 0,
  }));
}

/** Concise comparative insight sentence highlighting unit-cost disparity across tiers. */
/** @param {object[]|null} tiers @param {string} [metric] @param {string} [lang] @returns {string} */
export function tierInsight(tiers, metric = 'quota', lang) {
  const list = (tiers || []).filter((t) => t.key !== 'unknown' && t.sessions > 0 && t.totalMetric > 0);
  if (!list.length) return '';
  const l = lang || currentAppLanguage();
  if (list.length === 1) {
    return translate(l, 'usage.tiers_insight_single', {
      tier: list[0].label,
      pct: formatShare(list[0].share, l),
      n: formatInteger(list[0].sessions, l),
    });
  }
  const byTotal = [...list].sort((a, b) => b.totalMetric - a.totalMetric);
  const top = byTotal[0];
  const ref = list.find((t) => t.key === 'standard' && t.key !== top.key)
    || byTotal[byTotal.length - 1];
  if (!ref || ref.totalMetric <= 0 || ref.avgPerSession <= 0) return '';
  const mult = top.totalMetric / ref.totalMetric;
  const unit = top.avgPerSession / ref.avgPerSession;
  if (mult < 1.15 && unit < 1.5) {
    return translate(l, 'usage.tiers_insight_single', {
      tier: top.label,
      pct: formatShare(top.share, l),
      n: formatInteger(top.sessions, l),
    });
  }
  return translate(l, 'usage.tiers_insight', {
    nA: formatInteger(top.sessions, l),
    tierA: top.label,
    mult: formatDecimal(mult, mult >= 10 ? 0 : 1, l),
    nB: formatInteger(ref.sessions, l),
    tierB: ref.label,
    unit: formatDecimal(unit, unit >= 10 ? 0 : 1, l),
  });
}

/** Proportional 3-segment widths for a session breakdown bar: `in` = input + cache writes, `out` = output, `cache` = reads. */
/** @param {UIUsageSessionRow|null|undefined} s @returns {{inPct: number, outPct: number, cachePct: number, activeIn: number, out: number, cacheRead: number}} */
export function tokenSplitBars(s) {
  const inp = Number(s && s.input) || 0;
  const out = Number(s && s.output) || 0;
  const cr = Number(s && s.cache_read) || 0;
  const cw = Number(s && s.cache_write) || 0;
  const activeIn = inp + cw;
  const total = activeIn + out + cr;
  if (total <= 0) return { inPct: 0, outPct: 0, cachePct: 0, activeIn, out, cacheRead: cr };
  let inPct = activeIn > 0 ? Math.max(4, Math.round((activeIn / total) * 100)) : 0;
  let outPct = out > 0 ? Math.max(3, Math.round((out / total) * 100)) : 0;
  let cachePct = cr > 0 ? Math.max(0, 100 - inPct - outPct) : 0;
  if (inPct + outPct > 100) {
    const scale = 100 / (inPct + outPct);
    inPct = Math.round(inPct * scale);
    outPct = 100 - inPct;
    cachePct = 0;
  }
  return { inPct, outPct, cachePct, activeIn, out, cacheRead: cr };
}

/**
 * Builds the compact horizontal provider ribbon at the top of `/usage`: header ribbon tier
 * order (`Local` -> `Free` -> `Paid`), primary-pool isolation (Google never tinted red by a
 * saturated secondary Claude/GPT pool), live 24h usage and `retry_at` cooldown.
 */
function shortWindowLabel(w) {
  const k = String(w || '').toLowerCase();
  if (k === '5h') return '5 h';
  if (k === 'day' || k === 'jour') return tp('machines.window_day_cap').toLowerCase();
  if (k === 'week' || k === 'semaine') return tp('machines.week');
  if (k === 'month' || k === 'cycle') return tp('machines.month');
  return w || '';
}

/** @param {{accounts?: QuotaAccount[]}|null} quotas @param {UIUsageSessionRow[]|null} allRows @param {number} [nowMs] @param {((provider: string) => string)|null} [providerLabelFn] @returns {{ordered: object[], groups: object[]}} */
export function buildUsageProviderRibbon(quotas, allRows, nowMs = Date.now(), providerLabelFn = null) {
  const accounts = ribbonAccounts((quotas && quotas.accounts) || []).filter(ribbonKeepsAccount);
  const tokensByProv = new Map();
  const sessByProv = new Map();
  for (const s of allRows || []) {
    if (!s || !s.provider) continue;
    tokensByProv.set(s.provider, (tokensByProv.get(s.provider) || 0) + (Number(s.tokens) || 0));
    sessByProv.set(s.provider, (sessByProv.get(s.provider) || 0) + 1);
  }

  const byProv = new Map();
  for (const a of accounts) {
    if (!a || !a.provider) continue;
    if (!byProv.has(a.provider)) byProv.set(a.provider, []);
    byProv.get(a.provider).push(a);
  }
  for (const prov of tokensByProv.keys()) {
    if (!byProv.has(prov)) byProv.set(prov, []);
  }

  const entries = [];
  for (const [provider, cs] of byProv.entries()) {
    const suspended = cs.length > 0 && cs.every((c) => c.suspended);
    const manualOnly = cs.length > 0 && cs.every((c) => c.manual_only);
    if (suspended && !tokensByProv.has(provider)) continue;
    const tier = cs.length ? providerBillingTier(cs) : 'paid';
    const name = cs.length
      ? ribbonDisplayName(cs[0], accounts)
      : (providerLabelFn ? providerLabelFn(provider) : provider);
    const live = accountLiveUsage(cs, nowMs);
    // The explicit primary_scope lives on the accounts: shownWindows never returns it, so it is resolved here.
    const part = cs.length ? partitionProviderQuotas(groupByScope(shownWindows(cs, nowMs).qs), mainScope(cs)) : null;
    const primary = part && part.longWindow ? part.longWindow : null;
    const stale = primary ? (!primary.measured_at || nowMs - Date.parse(primary.measured_at) > STALE_S * 1000) : false;
    const pct = primary && primary.unit !== 'amount' ? quotaPercent(primary) : null;
    // Primary pool strictly dictates tile tone: secondary pools never turn Google red.
    const state = primary ? levelTier(primary, stale, nowMs) : 'open';
    let secondaryNote = null;
    if (part && part.secondaryPools.length) {
      const sp = part.secondaryPools[0];
      const sq = sp.quotas && sp.quotas[0];
      const spPct = sq && sq.unit !== 'amount' ? quotaPercent(sq) : null;
      const spName = sp.scope ? scopeLabel(sp.scope, { short: true }) : '';
      if (spName && spPct != null) secondaryNote = `${spName} ${Math.round(spPct)} %`;
    }
    entries.push({
      provider,
      name,
      billingTier: tier,
      suspended,
      manualOnly,
      unmeasured: !primary,
      pct,
      state,
      stale,
      primaryScope: part && part.primaryScope ? scopeLabel(part.primaryScope, { short: true }) : '',
      windowShort: primary ? shortWindowLabel(primary.window) : '',
      secondaryNote,
      tokens: tokensByProv.get(provider) || 0,
      sessions: sessByProv.get(provider) || 0,
      tokens7d: tokensByProv.get(provider) || (live.usage7d ? live.usage7d.tokens : 0),
      usage24h: live.usage24h,
      retry: live.retry,
    });
  }

  const ordered = orderProvidersByImportance(entries);
  const groups = [];
  for (const tier of BILLING_TIER_ORDER) {
    const items = ordered.filter((e) => !e.suspended && !e.manualOnly && e.billingTier === tier);
    if (items.length) groups.push({ tier, label: ribbonTierLabel(tier), items });
  }
  const other = ordered.filter((e) => e.suspended || e.manualOnly);
  if (other.length) groups.push({ tier: 'other', label: tp('abonnements.sec_inactive'), items: other });
  return { ordered, groups };
}
