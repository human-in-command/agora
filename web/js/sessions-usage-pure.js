/*
 * Odea v2 — sessions-usage-pure.js: the cumulative usage of a session — total tokens,
 * estimated theoretical API cost, provider/account key and period buckets — read on the
 * `usage` and `billing_tier` fields of GET /api/v3/ui/sessions.
 *
 * The price table is static (api-prices.js): the cost is a "API price equivalent", never a
 * bill. No model-name parsing here: whether an account is free or local comes from the
 * structured `billing_tier` the server reports, never from the model name. Deliberately
 * independent of usage-pure.js (the Consumption screen).
 *
 * Pure logic, neither DOM nor network: unit tests in
 * tests/front/sessions-cost-filters.test.mjs.
 */
// @ts-check

/**
 * Session row shapes as served by /api/v3/ui/sessions.
 * @typedef {import('../../tests/front/types/api.js').UISessionRow} UISessionRow
 * @typedef {import('../../tests/front/types/api.js').BillingTier} BillingTier
 */

import { tp } from './i18n-pure.js';
import { API_PRICES } from './api-prices.js';

/** The provider/account a session runs on: its account label first, else its provider. */
/** @param {UISessionRow|null|undefined} s @returns {string} */
export function sessionAccountKey(s) { return (s && (s.account_label || s.provider)) || ''; }

/** Total cumulative tokens of a session (`usage.tokens`, else the sum of its counters); null when unmeasured. */
/** @param {UISessionRow|null|undefined} s @returns {number|null} */
export function sessionUsageTokens(s) {
  const u = s && s.usage;
  if (!u) return null;
  if (typeof u.tokens === 'number') return u.tokens;
  return (u.input || 0) + (u.output || 0) + (u.cache_read || 0) + (u.cache_write || 0) || null;
}

/**
 * The rate of a model (`[input, output, cache write, cache read]` in $ per million), or
 * null. No suffix parsing here: whether an account is free or local comes from the
 * structured `billing_tier` the server reports, never from the model name. An effort suffix
 * does not change the underlying model; a prefixed identifier (`account:…/glm-5.4`) falls
 * back to its last path segment.
 */
function sessionRateOf(model, prices) {
  const raw = String(model || '').trim().toLowerCase();
  if (!raw) return null;
  const has = (k) => Object.prototype.hasOwnProperty.call(prices, k);
  const lookup = (s) => {
    const id = s.replace(/-(low|medium|high|xhigh|max)$/i, '');
    return has(id) ? prices[id] : null;
  };
  const direct = lookup(raw);
  if (direct || !raw.includes('/')) return direct;
  return lookup(raw.split('/').pop());
}

/**
 * The theoretical API cost of a session, in USD, from its model and its `usage` counters.
 * `billing_tier` decides, not the model name: a free account costs 0, a local one has no
 * API behind it (null); otherwise the rate table applies — null when the model has no rate
 * or nothing is measured (an unpriced model is never forced to 0).
 */
/** @param {UISessionRow|null|undefined} s @param {Record<string, number[]>} [prices] @returns {number|null} */
export function sessionEstimatedCost(s, prices = API_PRICES) {
  const u = s && s.usage;
  if (!u) return null;
  const tier = s && s.billing_tier;
  if (tier === 'local') return null;
  if (tier === 'free') return 0;
  const t = sessionRateOf(s.model, prices);
  if (!t) return null;
  return (((u.input || 0) * t[0]) + ((u.output || 0) * t[1])
    + ((u.cache_write || 0) * t[2]) + ((u.cache_read || 0) * t[3])) / 1e6;
}

/** A token count as a short volume: "940 k", "12.4 M". */
/** @param {number|null|undefined} n @returns {string|null} */
export function usageTokensText(n) {
  if (n == null) return null;
  if (n >= 1e6) return `${(n / 1e6).toFixed(n >= 1e7 ? 0 : 1)} M`;
  if (n >= 1e3) return `${Math.round(n / 1e3)} k`;
  return String(n);
}

/** A cost as "$0" or "~$4.20". */
/** @param {number|null|undefined} c @returns {string|null} */
export function usageCostText(c) {
  if (c === 0) return '$0';
  return c == null ? null : `~$${c >= 100 ? Math.round(c) : c.toFixed(2)}`;
}

/** The "Volume / cost" cell of a session ("12.4 M · ~$4.20", the volume alone, or null). */
/** @param {UISessionRow|null|undefined} s @returns {string|null} */
export function sessionUsageText(s) {
  return [usageTokensText(sessionUsageTokens(s)), usageCostText(sessionEstimatedCost(s))]
    .filter(Boolean).join(' · ') || null;
}

/** The tooltip of that cell: every counter in plain words, with the "estimated API equivalent" mention. */
/** @param {UISessionRow|null|undefined} s @returns {string|null} */
export function sessionUsageTitle(s) {
  const u = s && s.usage;
  if (!u) return null;
  return tp('ss.usage_tip', {
    in: usageTokensText(u.input) || '0', out: usageTokensText(u.output) || '0',
    cr: usageTokensText(u.cache_read) || '0', cw: usageTokensText(u.cache_write) || '0',
    req: u.requests != null ? u.requests : '—',
  });
}

/** The periods one can filter on, with their i18n key: the age of the session's last sign of life. */
export const SESSION_PERIODS = [['24h', 'ss.period_24h'], ['7d', 'ss.period_7d'], ['30d', 'ss.period_30d']];

/**
 * The cumulative period buckets a session falls in, from `ended_at || last_seen_at ||
 * started_at` against `nowMs`: a 2-hour-old session holds "24h", "7d" and "30d", so
 * filtering on "7 d" keeps it; one older than 30 days holds none (the bar with nothing
 * checked already shows everything).
 */
/** @param {UISessionRow|null|undefined} s @param {number} nowMs @returns {string[]} */
export function sessionPeriods(s, nowMs) {
  const at = Date.parse((s && (s.ended_at || s.last_seen_at || s.started_at)) || '');
  if (!Number.isFinite(at)) return [];
  const h = (nowMs - at) / 3600e3;
  if (h <= 24) return ['24h', '7d', '30d'];
  if (h <= 24 * 7) return ['7d', '30d'];
  if (h <= 24 * 30) return ['30d'];
  return [];
}
