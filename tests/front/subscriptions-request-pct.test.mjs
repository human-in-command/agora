// Pure unit tests (DOM-free): subscriptions counted in requests show the percentage
// as their main figure (same format and visual tiers as other subscriptions), keeping
// the raw count ("used / limit") as a discreet detail, generically for any provider.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { readFileSync } from 'node:fs';
import {
  isRequestQuota,
  quotaPercent,
  quotaRequestCount,
  quotaDisplay,
  dayCurveHeading,
  dailyRequestSeries,
  levelTier,
  bindingQuota,
  longestQuota,
  mostCriticalQuota,
} from '../../web/js/plan-metering.js';
import { setAppLanguage } from '../../web/js/i18n-pure.js';

const norm = (s) => String(s).replace(/[\u202f\u00a0]/g, ' ');

test('isRequestQuota and quotaRequestCount detect request-counted quotas generically', () => {
  // Daily allowance window (current server contract: percent utilization on day/jour)
  const daily = { window: 'day', utilization: 12.4, unit: 'percent' };
  assert.equal(isRequestQuota(daily), true);
  assert.equal(quotaPercent(daily), 12.4);
  assert.deepEqual(quotaRequestCount(daily), { used: 124, limit: 1000 });

  // Explicit request-counted quota for any arbitrary provider/window, without utilization
  const explicit = { window: 'month', unit: 'requests', used: 45, limit: 500 };
  assert.equal(isRequestQuota(explicit), true);
  assert.equal(quotaPercent(explicit), 9);
  assert.deepEqual(quotaRequestCount(explicit), { used: 45, limit: 500 });

  // Explicit limit with utilization provided
  const withUtil = { window: 'week', limit: 200, utilization: 37.5 };
  assert.equal(isRequestQuota(withUtil), true);
  assert.equal(quotaPercent(withUtil), 37.5);
  assert.deepEqual(quotaRequestCount(withUtil), { used: 75, limit: 200 });

  // Standard percentage subscriptions stay unaffected
  const standard = { window: 'week', utilization: 78, unit: 'percent' };
  assert.equal(isRequestQuota(standard), false);
  assert.equal(quotaPercent(standard), 78);
  assert.equal(quotaRequestCount(standard), null);

  // Amount quotas stay unaffected
  const amount = { window: 'balance USD', utilization: 12.5, unit: 'amount' };
  assert.equal(isRequestQuota(amount), false);
  assert.equal(quotaPercent(amount), null);
  assert.equal(quotaRequestCount(amount), null);
});

test('quotaDisplay shows percentage as main figure and raw count as discreet detail (FR & EN)', () => {
  const reqDaily = { window: 'day', utilization: 12.4, unit: 'percent' };
  const reqSmall = { window: 'month', unit: 'requests', used: 24, limit: 500 };
  const standard = { window: 'week', utilization: 78, unit: 'percent' };
  const amount = { window: 'solde USD', utilization: 12.5, unit: 'amount' };

  try {
    setAppLanguage('fr');

    const tightFr = quotaDisplay(reqDaily, { style: 'tight' });
    assert.equal(tightFr.main, '12%');
    assert.equal(norm(tightFr.count), '124 / 1 000');
    assert.equal(norm(tightFr.detail), '124 / 1 000 requêtes');

    const compactFr = quotaDisplay(reqDaily, { style: 'compact' });
    assert.equal(compactFr.main, '12 %');
    assert.equal(norm(compactFr.count), '124 / 1 000');

    const fullFr = quotaDisplay(reqDaily, { style: 'full' });
    assert.equal(fullFr.main, '12,4 %');
    assert.equal(norm(fullFr.detail), '124 / 1 000 requêtes');

    const smallFr = quotaDisplay(reqSmall, { style: 'tight' });
    assert.equal(smallFr.main, '4,8%');
    assert.equal(norm(smallFr.count), '24 / 500');
    assert.equal(norm(smallFr.detail), '24 / 500 requêtes');

    // Other subscriptions are unchanged: percentage main, no request detail
    const stdFr = quotaDisplay(standard, { style: 'tight' });
    assert.equal(stdFr.main, '78%');
    assert.equal(stdFr.count, null);
    assert.equal(stdFr.detail, null);

    const amtFr = quotaDisplay(amount, { style: 'full' });
    assert.equal(amtFr.main, '12,5');
    assert.equal(amtFr.count, null);
    assert.equal(amtFr.detail, null);

    setAppLanguage('en');

    const tightEn = quotaDisplay(reqDaily, { style: 'tight' });
    assert.equal(tightEn.main, '12%');
    assert.equal(tightEn.count, '124 / 1,000');
    assert.equal(tightEn.detail, '124 / 1,000 requests');

    const fullEn = quotaDisplay(reqDaily, { style: 'full' });
    assert.equal(fullEn.main, '12.4%');
    assert.equal(fullEn.detail, '124 / 1,000 requests');

    const stdEn = quotaDisplay(standard, { style: 'full' });
    assert.equal(stdEn.main, '78%');
    assert.equal(stdEn.count, null);
    assert.equal(stdEn.detail, null);
  } finally {
    setAppLanguage('fr');
  }
});

test('visual tiers and window selection treat request-counted quotas like other subscriptions', () => {
  const low = { window: 'day', unit: 'requests', used: 120, limit: 1000 };
  const warm = { window: 'day', unit: 'requests', used: 720, limit: 1000 };
  const warn = { window: 'day', unit: 'requests', used: 880, limit: 1000 };
  const blocked = { window: 'day', unit: 'requests', used: 1000, limit: 1000 };

  assert.equal(levelTier(low), 'open');
  assert.equal(levelTier(warm), 'warm');
  assert.equal(levelTier(warn), 'warn');
  assert.equal(levelTier(blocked), 'blocked');
  assert.equal(levelTier(warn, true), 'stale');

  assert.equal(bindingQuota([low, warn]), warn);
  assert.equal(longestQuota([{ window: '5h', utilization: 90 }, low]), low);
  assert.equal(mostCriticalQuota([low, warn], Date.parse('2026-10-07T18:00:00Z')), warn);
});

test('dayCurveHeading leads with percentage and keeps raw count as detail (FR & EN)', () => {
  const now = Date.parse('2026-10-07T18:40:00Z');
  const series = dailyRequestSeries([7], {
    measurements: [
      { tool_account_id: 7, window: 'day', utilization: 12.4, measured_at: '2026-10-07T13:00:00Z' },
    ],
  }, now);
  assert.ok(series);

  try {
    setAppLanguage('fr');
    const fr = dayCurveHeading(series);
    assert.equal(fr.title, 'Activité du jour');
    assert.equal(norm(fr.right), '12,4 % · 124 / 1 000');
    assert.equal(norm(fr.aria), 'Activité du jour : 12,4 % (124 / 1 000 requêtes)');

    setAppLanguage('en');
    const en = dayCurveHeading(series);
    assert.equal(en.title, 'Today’s activity');
    assert.equal(en.right, '12.4% · 124 / 1,000');
    assert.equal(en.aria, 'Today’s activity: 12.4% (124 / 1,000 requests)');
  } finally {
    setAppLanguage('fr');
  }
});

test('plans.js and subscriptions.js format request quotas generically via quotaDisplay', () => {
  const plansSrc = readFileSync(new URL('../../web/js/plans.js', import.meta.url), 'utf8');
  const subsSrc = readFileSync(new URL('../../web/js/subscriptions.js', import.meta.url), 'utf8');

  assert.doesNotMatch(plansSrc, /isFreeRequests/);
  assert.doesNotMatch(plansSrc, /fmtFreeRequests/);
  assert.match(plansSrc, /quotaDisplay\(item\.binding,\s*\{\s*style:\s*'tight'\s*\}\)\.main/);
  assert.match(plansSrc, /quotaDisplay\(item\.longest,\s*\{\s*style:\s*'tight'\s*\}\)\.main/);
  assert.match(plansSrc, /quotaDisplay\(q,\s*\{\s*style:\s*'compact'\s*\}\)/);
  assert.match(plansSrc, /dayCurveHeading\(item\.dayRequests\)/);

  assert.match(subsSrc, /quotaDisplay\(q,\s*\{\s*style:\s*'full'\s*\}\)/);
  assert.match(subsSrc, /cp-fen-count/);
});
