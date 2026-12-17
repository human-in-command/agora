// @ts-check
/*
 * Odea v2 — ribbon-card-pure.js:
 * The one content model of the header ribbon cards and their popover (#911): every account
 * kind — metered, unmetered, local, suspended — reads the same state word, the same volume
 * lines, and the same meter verdict (a bar and a percentage only with a real meter). Zero
 * reads "no activity"; a missing figure is never shown as zero; an out-of-service account
 * (suspended, unconnected, offline) carries no volume line at all.
 *
 * Native ES module, DOM-free pure logic, no build tool.
 */

import { tp } from './i18n-pure.js';
import { compactTokens } from './plan-metering-ribbon-pure.js';
import { formatInteger } from './formats-pure.js';
import { localAccountStatus } from './subscription-models-pure.js';
import {
  mainScopeFullReset,
  providerHasMeter,
  subscriptionAvailable,
} from './subscription-availability-pure.js';

/**
 * The accounts of a ribbon entry, or the entry itself as a single account.
 * @param {object|null|undefined} item
 * @returns {object[]}
 */
function entryAccounts(item) {
  return item && Array.isArray(item.cs) && item.cs.length ? item.cs : (item ? [item] : []);
}

/**
 * The volume line of one usage telemetry bucket (#911): null without telemetry, the
 * "no activity" word when every figure is zero, else the nonzero figures joined
 * (`667 M · 2,100 req`). A missing figure is never shown as zero. `sessions` adds the
 * sessions figure when present and nonzero.
 * @param {object|null|undefined} usage a `usage_24h` / `usage_7d` bucket
 * @param {{sessions?: boolean}} [opts]
 * @returns {string|null}
 */
export function volumeLine(usage, { sessions = false } = {}) {
  if (!usage || typeof usage !== 'object') return null;
  const tokens = Number(usage.tokens) || 0;
  const requests = Number(usage.requests) || 0;
  const sess = Number(usage.sessions) || 0;
  const parts = [];
  if (tokens > 0) parts.push(compactTokens(tokens));
  if (requests > 0) parts.push(`${formatInteger(requests)} ${tp('forfaits.unit_req')}`);
  if (sessions && sess > 0) parts.push(`${formatInteger(sess)} ${tp('forfaits.unit_sess')}`);
  return parts.length ? parts.join(' · ') : tp('forfaits.no_activity');
}

/**
 * The one card and popover content model of a ribbon entry (#911): the state word and tone
 * of every account kind, when it comes back (a window reset `whenIso`, or the running
 * backoff `whenText`), the 24 h `volume` line, and `metered` — whether the real meter draws
 * a bar and a percentage. A local entry answers with its readiness and occupied slots.
 * @param {object|null|undefined} item a ribbon entry (its accounts under `cs`)
 * @param {number} [nowMs]
 * @returns {{state: string, tone: string, stateText: string, whenIso: string|null, whenText: string|null, volume: string|null, metered: boolean}}
 */
export function ribbonCardModel(item, nowMs = Date.now()) {
  const cs = entryAccounts(item);
  const verdict = subscriptionAvailable(item, nowMs);
  let state = 'available';
  let tone = 'open';
  let stateText = tp('forfaits.state_available');
  let whenIso = null;
  let whenText = null;
  if (verdict.reason === 'suspended') {
    state = 'suspended'; tone = 'stale'; stateText = tp('forfaits.suspended_tag');
  } else if (verdict.reason === 'unconnected') {
    state = 'unconnected'; tone = 'stale'; stateText = tp('forfaits.unconnected_tag');
  } else if (verdict.reason === 'offline') {
    state = 'offline'; tone = 'stale'; stateText = tp('abonnements.local_offline');
  } else if (verdict.reason === 'retry') {
    state = 'refusing'; tone = 'warn'; stateText = tp('forfaits.state_refusing');
    const retry = item && item.retry && item.retry.active ? item.retry : null;
    whenText = retry ? retry.label : null;
  } else if (verdict.reason === 'full') {
    state = 'full'; tone = 'blocked'; stateText = tp('forfaits.state_full');
    whenIso = mainScopeFullReset(cs, nowMs);
  } else if (item && item.local) {
    tone = item.state || 'open';
    stateText = item.localLabel || tp('forfaits.state_available');
    if (item.slotsMax > 0 && item.slotsCompact) stateText += ` · ${item.slotsCompact}`;
  }
  const volume = verdict.excluded ? null : volumeLine(item && item.usage24h);
  const metered = !verdict.excluded && !(item && item.local) && providerHasMeter(cs);
  return { state, tone, stateText, whenIso, whenText, volume, metered };
}
