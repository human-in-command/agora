// @ts-check
/*
 * Odea v2 — subscription-availability-pure.js:
 * The one rule that decides whether a subscription can still work (#910): connected, not
 * suspended, no full main-scope window still running, no retry pause running. The header
 * quota ribbon and the Subscriptions screen both render; this decides, for the three groups
 * and every card alike. A window or a pause that has ended counts as available; a missing or
 * old reading never means full. A provider whose rows all come from refusals
 * (`source = out_of_credit`) has no meter: never a guessed percentage, never a window.
 *
 * Native ES module, DOM-free pure logic, no build tool.
 */

import { isLocalAccount } from './account-quota-pure.js';
import { localAccountStatus } from './subscription-models-pure.js';
import {
  isQuotaWindowReset,
  mainScope,
  measureLast,
  normalizeScope,
  parseIsoTime,
  quotaPercent,
  STALE_S,
} from './plan-metering-core-pure.js';

/**
 * The verdict of the availability rule.
 * @typedef {object} AvailabilityVerdict
 * @property {boolean} available can still work.
 * @property {boolean} excluded out of both numbers of the group sentence.
 * @property {string|null} reason 'suspended' | 'unconnected' | 'offline' | 'retry' | 'full' | 'absent' | null.
 * @property {number} [retryUntil] epoch ms of the running backoff, when the reason is 'retry'.
 * @property {boolean} [noMeter] the provider has no real meter, only refusal rows.
 */

const BLOCKING_CONN_ERROR_CODES = new Set(['auth_failed', 'no_machine', 'unauthenticated', 'not_connected']);

/**
 * Whether an unmeasured provider has at least one active, non-excluded machine without a
 * blocking auth/connection error. Synthetic unauthenticated accounts (`machines: []`) or
 * accounts whose machines are all excluded / auth-failed return `false`. Legacy fixtures
 * that omit the `machines` array altogether stay backward-compatible (`true`).
 */
export function isUnmeasuredConnected(csOrAccount) {
  const list = Array.isArray(csOrAccount) ? csOrAccount : (csOrAccount ? [csOrAccount] : []);
  if (!list.length) return false;
  const hasMachinesField = list.some((c) => c && Array.isArray(c.machines));
  if (!hasMachinesField) return true;
  for (const c of list) {
    if (!c || !Array.isArray(c.machines)) continue;
    for (const m of c.machines) {
      if (!m || typeof m !== 'object') continue;
      const st = String(m.state || '').trim().toLowerCase();
      if (st === 'excluded' || st === 'absent') continue;
      const errCode = String(m.error_code || '').trim().toLowerCase();
      if (BLOCKING_CONN_ERROR_CODES.has(errCode)) continue;
      return true;
    }
  }
  return false;
}

/**
 * Whether a provider's quota rows include at least one real meter reading. Rows written
 * after a refusal carry `source = out_of_credit`, rows read from the meter carry
 * `source = connector` (the server sends both). A provider whose rows all come from
 * refusals has no meter; a row without a source is a legacy reading, counted as real.
 */
export function providerHasMeter(cs) {
  return (Array.isArray(cs) ? cs : []).some((c) =>
    (c && Array.isArray(c.quotas) ? c.quotas : []).some((q) => q && q.source !== 'out_of_credit'));
}

/** The epoch ms of an account's running backoff (`retry_at` still in the future), or null. */
function runningRetryAt(c, nowMs) {
  const t = parseIsoTime(c && c.retry_at);
  return t != null && t > nowMs ? t : null;
}

/**
 * The windows of an account's main scope, holding the last known measure of every
 * `(scope, window)` pair. Empty when nothing was ever read.
 */
function mainScopeWindows(c) {
  if (!c) return [];
  const rows = measureLast([c]);
  if (!rows.length) return [];
  const wanted = mainScope([c]);
  const primary = rows.filter((q) => normalizeScope(q.scope) === wanted);
  return primary.length ? primary : rows;
}

/**
 * Whether any window of the account's main scope is full and still running: 100 % (the
 * blocked threshold), a reading not older than STALE_S, and a reset that has not elapsed.
 * A full 5 h window stops the subscription even while the week has room; a full secondary
 * scope, a missing or old reading, and a window that has ended all stay available.
 */
function mainScopeFull(c, nowMs) {
  return mainScopeWindows(c).some((q) => {
    const pct = quotaPercent(q);
    if (pct == null || pct < 100) return false;
    const t = parseIsoTime(q.measured_at);
    if (t != null && (nowMs - t) / 1000 > STALE_S) return false;
    if (isQuotaWindowReset(q, nowMs)) return false;
    return true;
  });
}

/** The verdict of one account: available, or why not, and whether it is out of both numbers. */
function accountVerdict(c, nowMs) {
  if (!c) return { available: false, excluded: true, reason: 'absent' };
  if (c.suspended === true) return { available: false, excluded: true, reason: 'suspended' };
  if (isLocalAccount(c)) {
    const st = localAccountStatus(c);
    return st && st.state !== 'offline'
      ? { available: true, excluded: false, reason: null }
      : { available: false, excluded: true, reason: 'offline' };
  }
  const quotas = Array.isArray(c.quotas) ? c.quotas : [];
  const retryUntil = runningRetryAt(c, nowMs);
  if (!quotas.length || !providerHasMeter([c])) {
    if (!isUnmeasuredConnected([c])) return { available: false, excluded: true, reason: 'unconnected' };
    return retryUntil != null
      ? { available: false, excluded: false, reason: 'retry', retryUntil }
      : { available: true, excluded: false, reason: null, noMeter: true };
  }
  if (retryUntil != null) return { available: false, excluded: false, reason: 'retry', retryUntil };
  if (mainScopeFull(c, nowMs)) return { available: false, excluded: false, reason: 'full' };
  return { available: true, excluded: false, reason: null };
}

/**
 * The one "can I still work" verdict of a subscription (#910), shared by the header quota
 * ribbon and the Subscriptions screen: available = connected, not suspended, no full
 * main-scope window still running, no retry pause running. Suspended and unconnected
 * accounts are out of both numbers (`excluded`, with their reason); a full window or a
 * retry pause counts in the total but not in the available share. One available account is
 * enough for a provider carrying several, and a provider is out of both numbers only when
 * all of its accounts are out.
 *
 * @param {object|null|undefined} item a ribbon entry (its accounts under `cs`) or one account.
 * @param {number} [nowMs]
 * @returns {AvailabilityVerdict}
 */
export function subscriptionAvailable(item, nowMs = Date.now()) {
  const cs = item && Array.isArray(item.cs) && item.cs.length ? item.cs : (item ? [item] : []);
  if (!cs.length) return { available: false, excluded: true, reason: 'absent' };
  const verdicts = cs.map((c) => accountVerdict(c, nowMs));
  const availableOne = verdicts.find((v) => v.available);
  if (availableOne) {
    return { available: true, excluded: false, reason: null, noMeter: Boolean(availableOne.noMeter) };
  }
  // Out of both numbers only when every account is out; a suspended sibling never hides a
  // full or paused one: the verdict then comes from the accounts that still count.
  if (verdicts.every((v) => v.excluded)) return verdicts.find((v) => v.excluded);
  return verdicts.find((v) => !v.excluded);
}
