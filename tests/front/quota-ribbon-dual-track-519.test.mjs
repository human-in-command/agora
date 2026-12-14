// Pure unit tests for #519: dual-track quota ribbon (longWindow 6 px bar + optional
// 5 h 3.5 px rail) and Primary vs Secondary pool partitioning in the detail popover.
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import {
  isShortWindowTension,
  levelTier,
  mainScope,
  partitionProviderQuotas,
  windowLengthRank,
} from '../../web/js/plan-metering.js';
import { DICT, translate } from '../../web/js/i18n-pure.js';

const NOW = '2026-12-13T20:00:00Z';
const q = (window, utilization, extra = {}) => ({
  window,
  utilization,
  measured_at: NOW,
  ...extra,
});

test('partitionProviderQuotas handles empty or malformed input cleanly', () => {
  for (const input of [null, undefined, [], [{ scope: '', quotas: [] }]]) {
    const res = partitionProviderQuotas(input);
    assert.equal(res.primaryScope, '');
    assert.equal(res.primaryGroup, null);
    assert.equal(res.longWindow, null);
    assert.equal(res.shortWindow, null);
    assert.deepEqual(res.secondaryPools, []);
  }
});

test('partitionProviderQuotas splits 5h shortWindow from longer primary window', () => {
  const w5 = q('5h', 42, { resets_at: '2026-12-13T22:41:00Z' });
  const wWeek = q('week', 25, { resets_at: '2026-12-19T20:00:00Z' });
  const res = partitionProviderQuotas([{ scope: '', quotas: [w5, wWeek] }]);
  assert.equal(res.primaryScope, '');
  assert.equal(res.longWindow, wWeek);
  assert.equal(res.shortWindow, w5);
  assert.deepEqual(res.secondaryPools, []);
});

test('partitionProviderQuotas keeps shortWindow null when 5h is the only window or absent', () => {
  const only5h = q('5h', 60);
  const res5h = partitionProviderQuotas([{ scope: '', quotas: [only5h] }]);
  assert.equal(res5h.longWindow, only5h);
  assert.equal(res5h.shortWindow, null);

  for (const win of ['day', 'jour', 'week', 'cycle', 'month']) {
    const solo = q(win, 75);
    const res = partitionProviderQuotas([{ scope: '', quotas: [solo] }]);
    assert.equal(res.longWindow, solo);
    assert.equal(res.shortWindow, null);
  }
});

test('partitionProviderQuotas isolates secondary pools even when saturated at 100%', () => {
  const gemWeek = q('week', 25, { scope: 'gemini' });
  const gem5h = q('5h', 42, { scope: 'gemini' });
  const cgWeek = q('week', 100, { scope: 'claude-gpt' });
  const cg5h = q('5h', 16, { scope: 'claude-gpt' });

  // Unsorted input still resolves canonical primary scope (gemini before claude-gpt).
  const res = partitionProviderQuotas([
    { scope: 'claude-gpt', quotas: [cg5h, cgWeek] },
    { scope: 'gemini', quotas: [gem5h, gemWeek] },
  ]);
  assert.equal(res.primaryScope, 'gemini');
  assert.equal(res.longWindow, gemWeek);
  assert.equal(res.shortWindow, gem5h);
  assert.equal(levelTier(res.longWindow), 'open');
  assert.equal(res.secondaryPools.length, 1);
  assert.equal(res.secondaryPools[0].scope, 'claude-gpt');
});

test('partitionProviderQuotas prefers account-wide "" by default and honors explicit primaryScope', () => {
  const mainWeek = q('week', 81, { scope: '' });
  const opusWeek = q('week', 100, { scope: 'opus' });
  const groups = [
    { scope: 'opus', quotas: [opusWeek] },
    { scope: '', quotas: [mainWeek] },
  ];

  const def = partitionProviderQuotas(groups);
  assert.equal(def.primaryScope, '');
  assert.equal(def.longWindow, mainWeek);
  assert.equal(def.secondaryPools.length, 1);
  assert.equal(def.secondaryPools[0].scope, 'opus');

  const explicit = partitionProviderQuotas(groups, 'opus');
  assert.equal(explicit.primaryScope, 'opus');
  assert.equal(explicit.longWindow, opusWeek);
  assert.equal(explicit.secondaryPools.length, 1);
  assert.equal(explicit.secondaryPools[0].scope, '');

  // Unknown explicit primaryScope falls back to canonical default.
  const fallback = partitionProviderQuotas(groups, 'nonexistent');
  assert.equal(fallback.primaryScope, '');
  assert.equal(fallback.longWindow, mainWeek);
});

test('mainScope honors explicit account primary_scope when present in shown windows', () => {
  const cs = [{
    id: 1,
    primary_scope: 'claude-gpt',
    quotas: [
      q('week', 25, { scope: 'gemini' }),
      q('week', 80, { scope: 'claude-gpt' }),
    ],
  }];
  assert.equal(mainScope(cs), 'claude-gpt');
  assert.equal(mainScope([{ ...cs[0], primary_scope: 'unknown' }]), 'gemini');
});

test('isShortWindowTension triggers only at >= 85% when not stale', () => {
  assert.equal(isShortWindowTension(null), false);
  assert.equal(isShortWindowTension(q('5h', 0)), false);
  assert.equal(isShortWindowTension(q('5h', 42)), false);
  assert.equal(isShortWindowTension(q('5h', 70)), false);
  assert.equal(isShortWindowTension(q('5h', 84.9)), false);
  assert.equal(isShortWindowTension(q('5h', 85)), true);
  assert.equal(isShortWindowTension(q('5h', 92)), true);
  assert.equal(isShortWindowTension(q('5h', 100)), true);
  assert.equal(isShortWindowTension(q('5h', 95), true), false);
  assert.equal(isShortWindowTension({ window: '5h', unit: 'amount', utilization: 100 }), false);
});

test('windowLengthRank orders 5h < day < week < cycle/month', () => {
  assert.ok(windowLengthRank('5h') < windowLengthRank('day'));
  assert.equal(windowLengthRank('day'), windowLengthRank('jour'));
  assert.ok(windowLengthRank('day') < windowLengthRank('week'));
  assert.ok(windowLengthRank('week') < windowLengthRank('cycle'));
  assert.equal(windowLengthRank('cycle'), windowLengthRank('month'));
});

test('plans.js and plans-ribbon.css wire dual-track ribbon, compact chip alert, and Primary/Secondary popover', () => {
  const plans = ['plans.js', 'plans-tiles.js', 'plans-popover.js']
    .map((f) => readFileSync(new URL(`../../web/js/${f}`, import.meta.url), 'utf8')).join('\n');
  const css = readFileSync(new URL('../../web/css/plans-ribbon.css', import.meta.url), 'utf8');

  assert.match(plans, /\bpartitionProviderQuotas\b/);
  assert.match(plans, /\bisShortWindowTension\b/);
  assert.match(plans, /pl-sec-pill/);
  assert.match(plans, /pl-gauge-long/);
  assert.match(plans, /pl-gauge-short/);
  assert.match(plans, /pl-short-alert/);
  assert.match(plans, /pl-chip-short/);
  assert.match(plans, /pl-pop-secondary/);
  assert.match(plans, /pl-role-badge is-primary/);
  assert.match(plans, /pl-role-badge is-secondary/);
  assert.match(plans, /pl-badge is-\$\{item\.longState\}/);

  assert.match(css, /\.pl-gauge-bar\.pl-gauge-short\s*\{[^}]*height:\s*3\.5px/);
  assert.match(css, /\.pl-sec-pill\s*\{/);
  assert.match(css, /\.pl-chip-short\s*\{/);
  assert.match(css, /\.pl-pop-secondary\s*\{[^}]*border-top:\s*1px dashed var\(--ligne-forte\)/);
  const cssNoComments = css.replace(/\/\*[\s\S]*?\*\//g, '');
  assert.doesNotMatch(cssNoComments, /#[0-9a-f]{3,8}\b/i);
});

test('FR and EN i18n keys for Primary/Secondary pools exist and differ by language', () => {
  const keys = [
    'forfaits.primary_pool_tag',
    'forfaits.secondary_pool_tag',
    'forfaits.secondary_pool_note',
    'forfaits.secondary_badge_tip_one',
    'forfaits.secondary_badge_tip_many',
  ];
  for (const k of keys) {
    assert.ok(DICT.fr[k], `missing FR key ${k}`);
    assert.ok(DICT.en[k], `missing EN key ${k}`);
    assert.notEqual(DICT.fr[k], DICT.en[k], `FR and EN identical for ${k}`);
  }
  assert.equal(translate('fr', 'forfaits.primary_pool_tag'), 'Quota principal');
  assert.equal(translate('en', 'forfaits.primary_pool_tag'), 'Primary quota');
  assert.equal(translate('fr', 'forfaits.secondary_pool_tag'), 'Secondaire');
  assert.equal(translate('en', 'forfaits.secondary_pool_tag'), 'Secondary');
});
