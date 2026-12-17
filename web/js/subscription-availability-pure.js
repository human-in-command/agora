// @ts-check
/*
 * Odea v2 — subscription-availability-pure.js:
 * The one rule that decides whether a subscription can still work (#910): connected, not
 * suspended, no full main-scope window still running, no retry pause running. The header
 * quota ribbon and the Subscriptions screen both render; this decides, for the three groups
 * and every card alike. A window or a pause that has ended counts as available; a missing
 * reading never means full, and an old one at 100 % stays full until its reset: a used
 * share never goes down before the reset (#911 review, real data). A provider whose rows
 * all come from refusals
 * (`source = out_of_credit`) has no meter: never a guessed percentage, never a window.
 *
 * Native ES module, DOM-free pure logic, no build tool.
 */

import { isLocalAccount, isUnmeasuredConnected } from './account-quota-pure.js';
import { localAccountStatus } from './subscription-models-pure.js';
import {
  mainScope,
  measureLast,
  normalizeScope,
  parseIsoTime,
  quotaPercent,
} from './plan-metering-core-pure.js';

// The connection rule lives with the other account rules (`account-quota-pure.js`), so the
// ribbon's orphan filter can weigh it without an import cycle (#942).
export { isUnmeasuredConnected };

/**
 * The verdict of the availability rule.
 * @typedef {object} AvailabilityVerdict
 * @property {boolean} available can still work.
 * @property {boolean} excluded out of both numbers of the group sentence.
 * @property {string|null} reason 'suspended' | 'unconnected' | 'offline' | 'retry' | 'full' | 'absent' | null.
 * @property {number} [retryUntil] epoch ms of the running backoff, when the reason is 'retry'.
 * @property {boolean} [noMeter] the provider has no real meter, only refusal rows.
 */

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
 * Whether one window is full and still running: 100 % (the blocked threshold) and a reset
 * that has not elapsed. A used share never goes down before its reset, however old the
 * reading is: an old 100 % reading with a reset still ahead stays full; a reset that
 * elapsed, or no reset known at all, means the window ended or never said when: available.
 */
function isFullRunningWindow(q, nowMs) {
  const pct = quotaPercent(q);
  if (pct == null || pct < 100) return false;
  const r = parseIsoTime(q.resets_at);
  return r != null && r > nowMs;
}

/**
 * Whether any window of the account's main scope is full and still running: a full 5 h
 * window stops the subscription even while the week has room; a full secondary scope, a
 * missing or old reading, and a window that has ended all stay available.
 */
function mainScopeFull(c, nowMs) {
  return mainScopeWindows(c).some((q) => isFullRunningWindow(q, nowMs));
}

/**
 * The reset of the main-scope window that is full and still running and comes back first,
 * as its `resets_at` string, or null: the answer to "when does it come back" of a full
 * subscription (#911). A full window always names a reset still ahead — the rule requires
 * one — so the date is always there; the null stays a safety net.
 */
export function mainScopeFullReset(cs, nowMs = Date.now()) {
  let earliest = null;
  for (const c of Array.isArray(cs) ? cs : (cs ? [cs] : [])) {
    for (const q of mainScopeWindows(c)) {
      if (!isFullRunningWindow(q, nowMs)) continue;
      const r = parseIsoTime(q.resets_at);
      if (r != null && (earliest == null || r < earliest.ms)) earliest = { ms: r, iso: q.resets_at };
    }
  }
  return earliest ? earliest.iso : null;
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
