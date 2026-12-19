// Unit tests for the P1 expired-quota-window fix: a quota window whose reset has
// already elapsed carries no current signal — it must be dropped from the shown
// windows, tiered as 'stale', and never count towards a ribbon group's saturation.
import assert from 'node:assert/strict';
import { test } from 'node:test';

import {
  isQuotaWindowReset,
  levelTier,
  mainScope,
  ribbonGroupSummary,
  shownWindows,
} from '../../web/js/plan-metering.js';

const NOW = Date.parse('2026-12-15T20:00:00Z');

const activeWeek = { scope: '', window: 'week', utilization: 85, measured_at: '2026-12-15T19:30:00Z', resets_at: '2026-12-20T09:00:00Z' };
// Distinct scope: e.g. a secondary provider scope stuck at 100% next to an active scope.
// A same-scope pair would be deduplicated by measureLast before shownWindows filters it.
const expiredWeek = { scope: 'claude-gpt', window: 'week', utilization: 100, measured_at: '2026-12-15T15:00:00Z', resets_at: '2026-12-14T08:47:00Z' };
const noResetDay = { scope: '', window: 'day', utilization: 40, measured_at: '2026-12-15T19:30:00Z' };

const account = { provider: 'xai', quotas: [activeWeek, expiredWeek, noResetDay] };

test('isQuotaWindowReset detects elapsed resets only', () => {
  assert.equal(isQuotaWindowReset(expiredWeek, NOW), true);
  assert.equal(isQuotaWindowReset(activeWeek, NOW), false);
  assert.equal(isQuotaWindowReset(noResetDay, NOW), false);
  assert.equal(isQuotaWindowReset(expiredWeek, null), false);
  assert.equal(isQuotaWindowReset(null, NOW), false);
});

test('shownWindows drops elapsed-reset windows when now is given', () => {
  const { qs, montrees } = shownWindows([account], NOW);
  assert.equal(qs.includes(expiredWeek), false);
  assert.equal(montrees.includes(expiredWeek), false);
  assert.ok(qs.includes(activeWeek));
  assert.ok(qs.includes(noResetDay));
  // Backward compatibility: without now, every window is kept.
  const legacy = shownWindows([account]);
  assert.ok(legacy.qs.includes(expiredWeek));
});

test('levelTier returns stale for an elapsed-reset window', () => {
  assert.equal(levelTier(expiredWeek, false, NOW), 'stale');
  assert.equal(levelTier(activeWeek, false, NOW), 'warn');
  // Without now, the reading keeps its level-only tier.
  assert.equal(levelTier(expiredWeek, false), 'blocked');
});

test('ribbonGroupSummary never counts a stale item towards saturation', () => {
  const items = [{ longPct: 100, longState: 'stale' }];
  const s = ribbonGroupSummary(items);
  assert.equal(s.measuredCount, 0);
  assert.equal(s.saturatedCount, 0);
  assert.notEqual(s.tier, 'blocked');

  const mixed = ribbonGroupSummary([{ longPct: 100, longState: 'stale' }, { longPct: 40, longState: 'warm' }]);
  assert.equal(mixed.measuredCount, 1);
  assert.equal(mixed.saturatedCount, 0);
  assert.notEqual(mixed.tier, 'blocked');
});

test('mainScope drops elapsed-reset windows when now is given', () => {
  const accWithExpiredPrimary = {
    provider: 'google',
    primary_scope: 'claude-gpt',
    quotas: [expiredWeek, { scope: 'gemini', window: 'week', utilization: 25, measured_at: '2026-12-15T19:30:00Z', resets_at: '2026-12-20T09:00:00Z' }],
  };
  assert.equal(mainScope([accWithExpiredPrimary], NOW), 'gemini');
  assert.equal(mainScope([{ ...accWithExpiredPrimary, quotas: [expiredWeek] }], NOW), '');
});
