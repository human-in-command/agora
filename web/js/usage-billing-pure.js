/* Shared, DOM-free billing tier rules for the Consumption (/usage) screen.
 * Everything derives from the structured `billing_tier` field only — model-name
 * suffix heuristics are forbidden (see tests/front/architecture.test.mjs). */
// @ts-check

/** @typedef {import('../../tests/front/types/api.js').UIUsageSessionRow} UIUsageSessionRow */

import { tp } from './i18n-pure.js';
import { callsReported } from './usage-calls-pure.js';

export const USAGE_BILLING_TIERS = Object.freeze(['free', 'paid', 'local']);

export const USAGE_BILLING_SLOTS = Object.freeze({ free: 2, paid: 1, local: 3, unclassified: 0 });

/** Normalizes a session's structured billing tier; never reads `s.model`. */
/** @param {UIUsageSessionRow|null|undefined} s @returns {'free'|'paid'|'local'|'unclassified'} */
export function sessionBillingTier(s) {
  const tier = String(s && s.billing_tier || '').trim().toLowerCase();
  return USAGE_BILLING_TIERS.includes(tier) ? /** @type {'free'|'paid'|'local'} */ (tier) : 'unclassified';
}

/** Localized label for a normalized billing tier (or the generic unknown). */
/** @param {string} tier @returns {string} */
export function billingTierLabel(tier) {
  if (tier === 'free') return tp('usage.billing_free');
  if (tier === 'paid') return tp('usage.billing_paid');
  if (tier === 'local') return tp('usage.billing_local');
  return tp('usage.tiers_unknown');
}

/**
 * Language-independent account key for the subscription/account facet:
 * `acc:<label>` when the session carries an account label, else `prov:<provider>`.
 * Keeps two accounts of one provider (e.g. two OpenAI keys) distinct.
 */
/** @param {UIUsageSessionRow|null|undefined} s @returns {string} */
export function sessionUsageAccountKey(s) {
  const label = String(s && s.account_label || '').trim();
  if (label) return `acc:${label}`;
  const provider = String(s && s.provider || '').trim();
  if (provider) return `prov:${provider}`;
  return '';
}

/** Turns an account key back into a display label (provider names localized when possible). */
/** @param {string} key @param {((provider: string) => string)|null} [providerNameFn] @returns {string} */
export function usageAccountLabel(key, providerNameFn) {
  const k = String(key || '');
  if (k.startsWith('acc:')) return k.slice(4);
  if (k.startsWith('prov:')) {
    const raw = k.slice(5);
    return providerNameFn ? providerNameFn(raw) : raw;
  }
  return k;
}

/**
 * Aggregates filtered rows per billing tier (order free, paid, local, unclassified;
 * only tiers with sessions survive) with session/model-call/active-token/token shares,
 * the frozen color slot, and global totals. Model calls (`requests`, the collected
 * `tokens_request_count`) lead the breakdown; token figures stay below it.
 */
/** @param {UIUsageSessionRow[]|null} rows @returns {{rows: Array.<{key: string, slot: number, sessions: number, calls: number, activeTokens: number, tokens: number, label: string, sessionShare: number, callShare: number, callsMeasured: boolean, callSessions: number, activeShare: number, tokenShare: number}>, totalSessions: number, totalCalls: number, callsLead: boolean, totalActiveTokens: number, totalTokens: number}} */
export function computeBillingTierBreakdown(rows) {
  const order = ['free', 'paid', 'local', 'unclassified'];
  const acc = new Map(order.map((t) => [t, { key: t, slot: USAGE_BILLING_SLOTS[t], sessions: 0, calls: 0, callSessions: 0, activeTokens: 0, tokens: 0 }]));
  let totalSessions = 0;
  let totalCalls = 0;
  let totalCallSessions = 0;
  let totalActiveTokens = 0;
  let totalTokens = 0;
  for (const s of rows || []) {
    const tier = sessionBillingTier(s);
    // A tool that reports no call counter adds neither calls nor a share of them.
    const reported = callsReported(s);
    const calls = reported ? Number(s.requests) || 0 : 0;
    const active = (Number(s.input) || 0) + (Number(s.output) || 0);
    const tokens = Number(s.tokens) || 0;
    const a = acc.get(tier);
    a.sessions += 1;
    a.calls += calls;
    if (reported) { a.callSessions += 1; totalCallSessions += 1; }
    a.activeTokens += active;
    a.tokens += tokens;
    totalSessions += 1;
    totalCalls += calls;
    totalActiveTokens += active;
    totalTokens += tokens;
  }
  const out = order
    .map((t) => acc.get(t))
    .filter((a) => a.sessions > 0)
    .map((a) => ({
      ...a,
      label: billingTierLabel(a.key),
      sessionShare: totalSessions ? a.sessions / totalSessions : 0,
      callsMeasured: a.callSessions > 0,
      callShare: totalCalls ? a.calls / totalCalls : 0,
      activeShare: totalActiveTokens ? a.activeTokens / totalActiveTokens : 0,
      tokenShare: totalTokens ? a.tokens / totalTokens : 0,
    }));
  // The band's bar follows the calls only when every tier measures them: a tier with
  // unreported calls would otherwise read as a tier without any.
  const callsLead = totalCalls > 0 && out.every((r) => r.callsMeasured);
  return { rows: out, totalSessions, totalCalls, callsLead, totalActiveTokens, totalTokens };
}
