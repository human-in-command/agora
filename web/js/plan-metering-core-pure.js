/*
 * Odea v2 — plan-metering-core-pure.js:
 * Pure quota primitives: scope/window normalization and ordering, structured quota-read
 * failure codes (zero prose regex), last-known measure selection, block staleness/degraded
 * state, request-counted percentage/display formatting, and quota visual level tiers.
 *
 * Native ES module, DOM-free pure logic, no build tool.
 */
// @ts-check

/**
 * Quota/account row shapes as served by /api/v3/ui/quotas.
 * @typedef {import('../../tests/front/types/api.js').QuotaWindow} QuotaWindow
 * @typedef {import('../../tests/front/types/api.js').QuotaAccount} QuotaAccount
 * @typedef {import('../../tests/front/types/api.js').QuotaReadCode} QuotaReadCode
 */

import { tp } from './i18n-pure.js';
import { formatDecimal, formatInteger, formatPercent } from './formats-pure.js';
import { QUOTA_LEVEL_THRESHOLDS } from './account-quota-pure.js';

// A measure older than 60 min is stale: same threshold as the server.
export const STALE_S = 60 * 60;
const FEN_ORDER = ['5h', 'week'];
export const SCOPE_ORDER = ['', 'gemini', 'claude-gpt', 'fable', 'opus', 'sonnet'];
export const DEFAULT_DAILY_REQUEST_LIMIT = 1000;

const WINDOW_LENGTH_RANK = { '5h': 1, jour: 2, day: 2, week: 3, semaine: 3, cycle: 4, month: 4 };

const SCOPE_KEY = {
  '': 'machines.scope_all',
  fable: 'machines.scope_fable',
  gemini: 'machines.scope_gemini',
  'claude-gpt': 'machines.scope_claude_gpt',
  opus: 'machines.scope_opus',
  sonnet: 'machines.scope_sonnet',
};
const SCOPE_SHORT_KEY = {
  gemini: 'forfaits.scope_gemini_short',
  'claude-gpt': 'forfaits.scope_claude_gpt_short',
};

/** Parses an ISO timestamp string (trimming sub-millisecond digits) to epoch ms, or null. */
/** @param {string|null|undefined} iso @returns {number|null} */
export function parseIsoTime(iso) {
  if (!iso) return null;
  const t = Date.parse(String(iso).replace(/(\.\d{3})\d+/, '$1'));
  return Number.isNaN(t) ? null : t;
}

/** Normalizes a quota scope (`""` for account-wide limits). */
/** @param {string|null|undefined} scope @returns {string} */
export function normalizeScope(scope) {
  return String(scope || '').trim().toLowerCase();
}

/** Display label of a quota scope (`short`: compact tag for the header). */
/** @param {string|null|undefined} scope @param {{short?: boolean}} [opts] @returns {string} */
export function scopeLabel(scope, { short = false } = {}) {
  const sc = normalizeScope(scope);
  if (!sc) return short ? '' : tp(SCOPE_KEY['']);
  if (short && SCOPE_SHORT_KEY[sc]) return tp(SCOPE_SHORT_KEY[sc]);
  if (SCOPE_KEY[sc]) return tp(SCOPE_KEY[sc]);
  return sc.charAt(0).toUpperCase() + sc.slice(1);
}

/** Canonical sort rank of a normalized quota scope. */
export function scopeRank(scope) {
  const i = SCOPE_ORDER.indexOf(scope);
  return i >= 0 ? i : SCOPE_ORDER.length;
}

function windowRank(win) {
  const i = FEN_ORDER.indexOf(win);
  return i >= 0 ? i : FEN_ORDER.length;
}

/** Comparator sorting quota rows by canonical scope order, then window order. */
/** @param {QuotaWindow|null} a @param {QuotaWindow|null} b @returns {number} */
export function compareQuotaOrder(a, b) {
  const sa = normalizeScope(a && a.scope), sb = normalizeScope(b && b.scope);
  if (sa !== sb) {
    const r = scopeRank(sa) - scopeRank(sb);
    return r !== 0 ? r : sa.localeCompare(sb);
  }
  const wa = String((a && a.window) || ''), wb = String((b && b.window) || '');
  const wr = windowRank(wa) - windowRank(wb);
  return wr !== 0 ? wr : wa.localeCompare(wb);
}

/** Numeric rank of a quota window's duration (`5h` < `day` < `week` < `cycle`/`month`). */
/** @param {string|null|undefined} win @returns {number} */
export function windowLengthRank(win) {
  return WINDOW_LENGTH_RANK[String(win || '').trim().toLowerCase()] || 0;
}

/** Canonical quota-reading failure codes shared with `shared/apiv3/quota_read.go` (zero prose regex). */
export const QUOTA_READ_CODES = Object.freeze({
  unmeasured: Object.freeze({ short: 'forfaits.cause_quota_unmeasured_short', detail: 'forfaits.cause_quota_unmeasured' }),
  no_endpoint: Object.freeze({ short: 'forfaits.cause_quota_endpoint_short', detail: 'forfaits.cause_quota_endpoint' }),
  no_recent_rate_limit: Object.freeze({ short: 'forfaits.cause_codex_no_recent_short', detail: 'forfaits.cause_codex_no_recent' }),
  no_machine: Object.freeze({ short: 'forfaits.cause_no_machine_short', detail: 'srv.no_machine_reads_account' }),
  rate_limited: Object.freeze({ short: 'forfaits.cause_rate_limited_short', detail: 'forfaits.cause_rate_limited' }),
  auth_failed: Object.freeze({ short: 'forfaits.cause_auth_failed_short', detail: 'forfaits.cause_auth_failed' }),
  read_failed: Object.freeze({ short: 'forfaits.cause_unknown_short', detail: 'forfaits.cause_unknown' }),
});

/** Normalizes a structured quota failure code to one of the 7 canonical codes, or null. */
/** @param {string|null|undefined} code @returns {QuotaReadCode|null} */
export function normalizeQuotaReadCode(code) {
  const k = String(code || '').trim().toLowerCase();
  return Object.hasOwn(QUOTA_READ_CODES, k) ? /** @type {QuotaReadCode} */ (k) : null;
}

/** Resolves a structured quota failure code into a localized short or detail label (generic fallback, zero prose parsing). */
/** @param {string|null|undefined} code @param {{short?: boolean}} [opts] @returns {string|null} */
export function localizeCause(code, { short = false } = {}) {
  const raw = String(code || '').trim();
  if (!raw) return null;
  const norm = normalizeQuotaReadCode(raw);
  const entry = norm ? QUOTA_READ_CODES[norm] : QUOTA_READ_CODES.read_failed;
  return tp(short ? entry.short : entry.detail);
}

/** Short localized label of a structured quota failure code for the header ribbon. */
/** @param {string|null|undefined} code @returns {string|null} */
export function shortCause(code) {
  return localizeCause(code, { short: true });
}

/** Structured failure code explaining why an account's measure fails, or null. */
/** @param {QuotaAccount|null} c @param {boolean} [stale] @returns {QuotaReadCode|null} */
export function accountCause(c, stale = false) {
  if (!c) return null;
  const ql = c.quota_readable;
  if (ql && ql.state === 'no') {
    const code = normalizeQuotaReadCode(ql.code);
    if (code) return code;
    if (ql.reason) return 'read_failed';
  }
  const hasError = (p) => !!(p && (normalizeQuotaReadCode(p.error_code) || p.error));
  const machines = (c.machines || []).filter((p) => (stale ? hasError(p) : true));
  if (!machines.length || !machines.every(hasError)) return null;
  const recent = machines.reduce((a, b) =>
    (String(b.seen_at || '') > String(a.seen_at || '') ? b : a));
  return normalizeQuotaReadCode(recent.error_code) || 'read_failed';
}

/**
 * Whether a quota window is counted in requests rather than opaque credit:
 * explicitly marked (`unit === 'requests'` or carrying a positive `limit`), or a
 * daily allowance window (`day` / `jour`, not an amount).
 */
/** @param {QuotaWindow|null} q @returns {boolean} */
export function isRequestQuota(q) {
  if (!q || q.unit === 'amount') return false;
  if (q.unit === 'requests') return true;
  if (q.limit != null && Number.isFinite(Number(q.limit)) && Number(q.limit) > 0) return true;
  const w = String(q.window || '').trim().toLowerCase();
  return w === 'day' || w === 'jour';
}

/**
 * Percentage utilization [0, 100] of a quota window, rounded to one decimal, or null
 * for an amount or unreadable reading. Prefers `q.utilization` when finite, otherwise
 * derives it from `used / limit`.
 */
/** @param {QuotaWindow|null} q @returns {number|null} */
export function quotaPercent(q) {
  if (!q || q.unit === 'amount') return null;
  if (q.utilization != null && Number.isFinite(Number(q.utilization))) {
    return Math.round(Number(q.utilization) * 10) / 10;
  }
  const used = Number(q.used);
  const limit = Number(q.limit);
  if (Number.isFinite(used) && Number.isFinite(limit) && limit > 0) {
    return Math.round(Math.max(0, Math.min(100, (used / limit) * 100)) * 10) / 10;
  }
  return null;
}

/**
 * Raw request count `{ used, limit }` of a request-counted quota, or null when the quota
 * is not counted in requests or has no known limit.
 */
/** @param {QuotaWindow|null} q @param {number} [defaultLimit] @returns {{used: number, limit: number}|null} */
export function quotaRequestCount(q, defaultLimit = DEFAULT_DAILY_REQUEST_LIMIT) {
  if (!isRequestQuota(q)) return null;
  const explicitLimit = q.limit != null && Number.isFinite(Number(q.limit)) && Number(q.limit) > 0
    ? Number(q.limit) : null;
  const w = String(q.window || '').trim().toLowerCase();
  const limit = explicitLimit ?? ((w === 'day' || w === 'jour') && defaultLimit > 0 ? defaultLimit : null);
  if (limit == null) return null;
  if (q.used != null && Number.isFinite(Number(q.used))) {
    return { used: Math.max(0, Math.round(Number(q.used))), limit };
  }
  const pct = Number(q.utilization);
  if (!Number.isFinite(pct)) return null;
  const used = Math.max(0, Math.min(limit, Math.round((pct * limit) / 100)));
  return { used, limit };
}

/**
 * Formats a quota's display figures for cards, chips, detail sheets and tooltips:
 * `main`, `count`, `detail`, and numeric `pct`.
 */
/** @param {QuotaWindow|null} q @param {{style?: string, defaultLimit?: number}} [opts] @returns {{main: string, count: string|null, detail: string|null, pct: number|null}} */
export function quotaDisplay(q, { style = 'compact', defaultLimit = DEFAULT_DAILY_REQUEST_LIMIT } = {}) {
  if (!q) return { main: '—', count: null, detail: null, pct: null };
  if (q.unit === 'amount') {
    const v = Number(q.utilization);
    return { main: Number.isFinite(v) ? formatDecimal(v, 1) : '—', count: null, detail: null, pct: null };
  }
  const pct = quotaPercent(q);
  const req = quotaRequestCount(q, defaultLimit);
  const count = req ? `${formatInteger(req.used)} / ${formatInteger(req.limit)}` : null;
  const detail = count ? tp('forfaits.requests_count_detail', { count }) : null;
  if (pct == null) return { main: '—', count, detail, pct: null };
  let main;
  if (style === 'full') {
    main = formatPercent(pct, 1);
  } else {
    const rounded = pct >= 10 || Math.abs(pct - Math.round(pct)) < 0.05
      ? Math.round(pct) : Math.round(pct * 10) / 10;
    main = style === 'tight' ? `${formatDecimal(rounded, 1)}%` : formatPercent(rounded, 1);
  }
  return { main, count, detail, pct };
}

/** Numeric utilization value used to compare quotas of the same window. */
/** @param {QuotaWindow|null} q @returns {number} */
export function quotaOrderValue(q) {
  if (!q) return -1;
  if (q.unit === 'amount') return Number(q.utilization ?? -1);
  const pct = quotaPercent(q);
  return pct != null ? pct : -1;
}

/**
 * Whether measure `q` prevails over `cur` for the same window: more recent reading wins;
 * read at the same time, the most used one wins.
 */
/** @param {QuotaWindow} q @param {QuotaWindow|null} cur @returns {boolean} */
export function prevails(q, cur) {
  if (!cur) return true;
  const a = String(q.measured_at || ''), b = String(cur.measured_at || '');
  if (a !== b) return a > b;
  return quotaOrderValue(q) > quotaOrderValue(cur);
}

/**
 * Per `(scope, window)`, the last known measure ordered by scope then window.
 * Removes nothing: a measure failing now keeps its last real value.
 */
/** @param {QuotaAccount[]} cs @returns {QuotaWindow[]} */
export function measureLast(cs) {
  const byKey = new Map();
  for (const c of cs) for (const q of c.quotas || []) {
    const key = `${normalizeScope(q.scope)}\0${q.window}`;
    const cur = byKey.get(key);
    if (prevails(q, cur)) byKey.set(key, q);
  }
  return [...byKey.values()].sort(compareQuotaOrder);
}

// A window the provider no longer returns: its last measure lags more than 6 h behind the
// freshest of the block.
const GONE_S = 6 * 3600;

/**
 * Groups quota rows by normalized scope in canonical order (`""` first, then known model
 * families), keeping windows ordered (`5h`, `week`, others) inside each group.
 */
/** @param {QuotaWindow[]|null} qs @returns {{scope: string, quotas: QuotaWindow[]}[]} */
export function groupByScope(qs) {
  const byScope = new Map();
  for (const q of [...(qs || [])].sort(compareQuotaOrder)) {
    const sc = normalizeScope(q.scope);
    if (!byScope.has(sc)) byScope.set(sc, []);
    byScope.get(sc).push(q);
  }
  return [...byScope.entries()].map(([scope, quotas]) => ({ scope, quotas }));
}

/**
 * Whether a quota window's reset has already elapsed at `nowMs` (ms): the window restarted
 * and no post-reset measure has replaced this row, so its reading carries no current signal.
 */
/** @param {QuotaWindow|null} q @param {number|null} [nowMs] @returns {boolean} */
export function isQuotaWindowReset(q, nowMs) {
  return nowMs != null && !!q && !!q.resets_at && (parseIsoTime(q.resets_at) ?? Infinity) <= nowMs;
}

/**
 * The windows shown in the header (grouped by scope), and the freshest of them.
 * A vanished window (GONE_S) is dropped; a measure failing entirely keeps its gauges.
 * With `nowMs`, a window whose reset already elapsed is dropped (stale 100% pin).
 */
/** @param {QuotaAccount[]} cs @param {number|null} [nowMs] @returns {{qs: QuotaWindow[], montrees: QuotaWindow[], groupes: {scope: string, quotas: QuotaWindow[]}[], fraiche: QuotaWindow|null}} */
export function shownWindows(cs, nowMs = null) {
  const allOnes = measureLast(cs);
  const tMax = Math.max(...allOnes.map((q) => parseIsoTime(q.measured_at) ?? -Infinity));
  const qs = allOnes.filter((q) => {
    if (nowMs != null && isQuotaWindowReset(q, nowMs)) return false;
    const t = parseIsoTime(q.measured_at);
    return t == null || (tMax - t) / 1000 <= GONE_S;
  });
  if (!qs.length) return { qs, montrees: [], groupes: [], fraiche: null };
  const groups = groupByScope(qs).map(({ scope, quotas }) => {
    const main = quotas.filter((q) => FEN_ORDER.includes(q.window));
    return { scope, quotas: main.length ? main : [quotas[0]] };
  });
  const shown = groups.flatMap((g) => g.quotas);
  const fresh = shown.reduce((a, b) =>
    String(b.measured_at || '') > String(a.measured_at || '') ? b : a);
  return { qs, montrees: shown, groupes: groups, fraiche: fresh };
}

/**
 * The primary scope of a provider: explicit `primary_scope` when present in `shownWindows`,
 * otherwise account-wide (`""`) when present, otherwise the first scope in `SCOPE_ORDER`.
 */
/** @param {QuotaAccount[]} cs @returns {string} */
export function mainScope(cs) {
  const { groupes } = shownWindows(cs);
  if (!groupes.length) return '';
  const explicit = (cs || []).map((c) => c && c.primary_scope).find((s) => s != null && String(s).trim() !== '');
  if (explicit != null) {
    const norm = normalizeScope(explicit);
    if (groupes.some((g) => normalizeScope(g.scope) === norm)) return norm;
  }
  return groupes[0].scope;
}

/** Codes that say there is no quota to read, not that reading it broke (#518). */
export const QUOTA_ABSENT_CODES = new Set(['no_endpoint', 'no_recent_rate_limit', 'unmeasured']);

/** Whether a structured code says "absent, not failed" (zero prose parsing). */
/** @param {string|null|undefined} code @returns {boolean} */
export function quotaAbsentCode(code) {
  return QUOTA_ABSENT_CODES.has(String(code || '').trim().toLowerCase());
}

/** Whether the code is the Codex "no recent session" state, rendered neutrally (#518). */
/** @param {string|null|undefined} code @returns {boolean} */
export function isNoRecentRateLimit(code) {
  return String(code || '').trim().toLowerCase() === 'no_recent_rate_limit';
}

/**
 * The state of a provider's block at instant `now` (ms): age of its measure, staleness,
 * short/detailed structured failure cause, `degrade`, and `lastObserved` — set for the
 * Codex "no recent session" code (#518): nothing failed, the figure is the last one
 * observed, rendered neutral, never as a fresh reading.
 */
/** @param {QuotaAccount[]} cs @param {number} now @returns {{ageS: number|null, perimee: boolean, causeCode: QuotaReadCode|null, cause: string|null, causeDetail: string|null, quotaUnreadable: boolean, degrade: boolean, lastObserved: boolean}} */
export function blockState(cs, now) {
  const { fraiche: fresh } = shownWindows(cs, now);
  if (!fresh) return { ageS: null, perimee: false, causeCode: null, cause: null, causeDetail: null, quotaUnreadable: false, degrade: false, lastObserved: false };
  const t = parseIsoTime(fresh.measured_at);
  const ageS = t == null ? null : (now - t) / 1000;
  const stale = ageS != null && ageS > STALE_S;
  const carrier = cs.find((c) => (c.quotas || []).includes(fresh));
  const causeCode = carrier ? accountCause(carrier, stale) : null;
  const qr = carrier && carrier.quota_readable;
  const quotaUnreadable = !!(qr && qr.state === 'no' && causeCode != null
    && (causeCode === normalizeQuotaReadCode(qr.code) || (!qr.code && qr.reason)));
  const noRecent = isNoRecentRateLimit(causeCode);
  // No recent Codex session is not a failure: no error label, no red, the last
  // observed figure alone (muted via `degrade` = stale); `lastObserved` lets the
  // popover and the Subscriptions badge say so neutrally (#518).
  const cause = noRecent ? null : shortCause(causeCode);
  const causeDetail = noRecent ? null : (causeCode ? localizeCause(causeCode) : null);
  return { ageS, perimee: stale, causeCode, cause, causeDetail, quotaUnreadable,
    degrade: stale || (!noRecent && (cause != null || causeDetail != null)),
    lastObserved: noRecent };
}

export const LEVEL_THRESHOLDS = QUOTA_LEVEL_THRESHOLDS;

/** Visual tier of a percentage reading: stale, blocked (100 %), warn (85 %), warm (70 %), open. */
/** @param {number|null} pct @param {boolean} [stale] @param {{darkOrange: number, orange: number}} [threshold] @returns {string} */
export function quotaTier(pct, stale = false, threshold = LEVEL_THRESHOLDS) {
  if (stale) return 'stale';
  if (pct == null || !Number.isFinite(pct)) return 'open';
  if (pct >= 100) return 'blocked';
  if (pct >= threshold.darkOrange) return 'warn';
  if (pct >= threshold.orange) return 'warm';
  return 'open';
}

/** Visual tier of a quota window from its consumed level only (an amount has no level). */
/** @param {QuotaWindow|null} q @param {boolean} [stale] @param {number|null} [nowMs] @returns {string} */
export function levelTier(q, stale = false, nowMs = null) {
  if (nowMs != null && isQuotaWindowReset(q, nowMs)) return 'stale';
  if (stale) return 'stale';
  if (!q || q.unit === 'amount') return 'open';
  return quotaTier(quotaPercent(q), false);
}

/**
 * Whether a primary short window (`5h`) is in tension (`>= 85%`, i.e. `warn` or `blocked`)
 * and should trigger its independent rail/footer/chip alert without tinting the long window.
 */
/** @param {QuotaWindow|null} shortWin @param {boolean} [stale] @returns {boolean} */
export function isShortWindowTension(shortWin, stale = false) {
  if (!shortWin || stale) return false;
  const tier = levelTier(shortWin, false);
  return tier === 'warn' || tier === 'blocked';
}
