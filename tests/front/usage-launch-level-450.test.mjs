// Pure DOM-free tests for Consumption launch level breakdown and filtering (#450):
// launch level normalization and FR/EN labels, breakdown dimension, single/multi-level
// filtering, combination with reasoning filters (#437), and usage.js wiring.
// COMMAND: node --test tests/front/usage-launch-level-450.test.mjs

import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import * as P from '../../web/js/usage-pure.js';
import {
  applyFilters,
  canNarrow,
  facetOptions,
  pillText,
  pruneFilters,
  toggleValue,
} from '../../web/js/filter-bar-pure.js';
import { setAppLanguage, translate } from '../../web/js/i18n-pure.js';

const SESSIONS = [
  {
    id: 1,
    model: 'claude-opus-4-6',
    level: 'advanced',
    reasoning: 'high',
    tokens: 3700,
    input: 3000,
    output: 700,
    cache_read: 0,
    cache_write: 0,
    requests: 3,
    bars: [[0, 1000, 200, 0, 0], [2, 2000, 500, 0, 0]],
    by_reasoning: [
      {
        reasoning: 'high',
        tokens: 2500,
        input: 2000,
        output: 500,
        cache_read: 0,
        cache_write: 0,
        requests: 2,
        bars: [[2, 2000, 500, 0, 0]],
      },
      {
        reasoning: 'medium',
        tokens: 1200,
        input: 1000,
        output: 200,
        cache_read: 0,
        cache_write: 0,
        requests: 1,
        bars: [[0, 1000, 200, 0, 0]],
      },
    ],
  },
  {
    id: 2,
    model: 'claude-sonnet-5-5',
    level: 'standard',
    reasoning: 'medium',
    tokens: 1500,
    input: 1200,
    output: 300,
    cache_read: 0,
    cache_write: 0,
    requests: 2,
    bars: [[1, 1200, 300, 0, 0]],
  },
  {
    id: 3,
    model: 'gemini-4-neon-xhigh',
    level: 'expert',
    reasoning: 'xhigh',
    tokens: 900,
    input: 700,
    output: 200,
    cache_read: 0,
    cache_write: 0,
    requests: 1,
    bars: [[1, 700, 200, 0, 0]],
  },
  {
    id: 4,
    model: 'custom-local-model',
    level: null,
    reasoning: 'low',
    tokens: 400,
    input: 300,
    output: 100,
    cache_read: 0,
    cache_write: 0,
    requests: 1,
    bars: [[2, 300, 100, 0, 0]],
  },
];

test('normalizeLaunchLevel, launchLevelRank, and launchLevelLabel handle all tiers in FR and EN', () => {
  assert.deepEqual(P.LAUNCH_LEVEL_ORDER, ['basic', 'standard', 'advanced', 'expert', 'max']);

  assert.equal(P.normalizeLaunchLevel('basic'), 'basic');
  assert.equal(P.normalizeLaunchLevel('  EXPERT '), 'expert');
  assert.equal(P.normalizeLaunchLevel(30), 'advanced');
  assert.equal(P.normalizeLaunchLevel({ rank: 20 }), 'standard');
  assert.equal(P.normalizeLaunchLevel({ key: 'max' }), 'max');
  assert.equal(P.normalizeLaunchLevel('unknown'), '');
  assert.equal(P.normalizeLaunchLevel(null), '');

  assert.deepEqual(
    P.LAUNCH_LEVEL_ORDER.map((lvl) => P.launchLevelRank(lvl)),
    [1, 2, 3, 4, 5],
  );
  assert.equal(P.launchLevelRank('unknown'), 0);

  assert.equal(P.sessionLaunchLevel(SESSIONS[0]), 'advanced');
  assert.equal(P.sessionLaunchLevel(SESSIONS[3]), '');
  assert.equal(P.sessionLaunchLevel(null), '');

  assert.deepEqual(
    P.LAUNCH_LEVEL_ORDER.map((lvl) => P.launchLevelLabel(lvl, 'fr')),
    ['Basique', 'Standard', 'Avancé', 'Expert', 'Ultime'],
  );
  assert.deepEqual(
    P.LAUNCH_LEVEL_ORDER.map((lvl) => P.launchLevelLabel(lvl, 'en')),
    ['Basic', 'Standard', 'Advanced', 'Expert', 'Max'],
  );
  assert.equal(P.launchLevelLabel('unknown', 'en'), '');
  assert.equal(P.launchLevelLabel(null, 'fr'), '');
});

test('level breakdown groups usage by launch level and skips unknown levels', () => {
  const levelDim = {
    key: 'level',
    label: translate('en', 'usage.level'),
    of: P.sessionLaunchLevel,
    name: (k) => P.launchLevelLabel(k, 'en'),
  };

  const groups = P.groupRows(SESSIONS, levelDim.of);
  assert.deepEqual(
    groups.map((g) => [g.key, levelDim.name(g.key), g.tokens, g.sessions]),
    [
      ['advanced', 'Advanced', 3700, 1],
      ['standard', 'Standard', 1500, 1],
      ['expert', 'Expert', 900, 1],
    ],
  );

  assert.deepEqual(P.splittingDims(SESSIONS, [levelDim]).map((d) => d.key), ['level']);
  // A single launch level across all sessions offers no split.
  assert.deepEqual(P.splittingDims([SESSIONS[0], SESSIONS[3]], [levelDim]), []);

  const slots = P.assignSlots(null, groups.map((g) => g.key));
  const bars = P.usageBars(
    { since: '2026-12-13T10:00:00Z', step_s: 60, bar_count: 3 },
    SESSIONS,
    levelDim.of,
    slots,
  );
  assert.deepEqual(bars[0].parts, [{ key: 'advanced', value: 1200 }]);
  assert.deepEqual(bars[1].parts, [
    { key: 'standard', value: 1500 },
    { key: 'expert', value: 900 },
  ]);
  assert.deepEqual(bars[2].parts, [
    { key: 'advanced', value: 2500 },
    { key: null, value: 400 },
  ]);
});

test('level filter narrows to one level or a set of levels, and composes with reasoning filters', () => {
  const dimsEn = [
    {
      key: 'level',
      label: translate('en', 'usage.level'),
      of: P.sessionLaunchLevel,
      name: (k) => P.launchLevelLabel(k, 'en'),
    },
    {
      key: 'reasoning',
      label: translate('en', 'usage.reasoning'),
      of: P.sessionReasoningLevels,
      name: String,
    },
    {
      key: 'reasoning_above',
      label: translate('en', 'usage.reasoning_above'),
      of: P.reasoningAboveValues,
      name: (v) => P.reasoningFilterLabel(v, 'en'),
    },
  ];

  const opts = facetOptions(SESSIONS, dimsEn, {}, 'level', (s) => s.tokens);
  assert.equal(canNarrow(opts, SESSIONS.length), true);
  assert.deepEqual(
    opts.map((o) => [o.value, o.label, o.count, o.weight]),
    [
      ['advanced', 'Advanced', 1, 3700],
      ['standard', 'Standard', 1, 1500],
      ['expert', 'Expert', 1, 900],
    ],
  );

  // Filter on a single level.
  let state = toggleValue({}, 'level', 'standard');
  assert.deepEqual(pillText(dimsEn[0], state), { label: 'Level', choice: 'Standard' });
  let kept = P.filterUsageRows(applyFilters(SESSIONS, dimsEn, state), state);
  assert.deepEqual(kept.map((s) => [s.id, s.tokens]), [[2, 1500]]);

  // Filter on a set of levels (OR within level).
  state = toggleValue(state, 'level', 'expert');
  assert.deepEqual(pillText(dimsEn[0], state), { label: 'Level', choice: '2' });
  kept = P.filterUsageRows(applyFilters(SESSIONS, dimsEn, state), state);
  assert.deepEqual(kept.map((s) => [s.id, s.level, s.tokens]), [
    [2, 'standard', 1500],
    [3, 'expert', 900],
  ]);

  // Combine launch level filter with reasoning filter (AND across dimensions, slicing mid-life switch).
  const combined = { level: ['advanced', 'standard'], reasoning: ['medium'] };
  const narrowed = P.filterUsageRows(applyFilters(SESSIONS, dimsEn, combined), combined);
  assert.deepEqual(
    narrowed.map((s) => [s.id, s.level, s.reasoning, s.tokens]),
    [
      [1, 'advanced', 'medium', 1200],
      [2, 'standard', 'medium', 1500],
    ],
  );
  assert.deepEqual(narrowed[0].bars, [[0, 1000, 200, 0, 0]]);

  // Pruning drops a chosen level no longer present in the rows.
  assert.deepEqual(pruneFilters([SESSIONS[1]], dimsEn, { level: ['standard', 'expert'] }), {
    level: ['standard'],
  });
});

test('launch level i18n keys localize cleanly in French and English', () => {
  try {
    assert.equal(translate('fr', 'usage.level'), 'Niveau');
    assert.equal(translate('en', 'usage.level'), 'Level');
    assert.equal(
      translate('fr', 'usage.launch_level_tip', { level: 'Avancé' }),
      'niveau de lancement : Avancé',
    );
    assert.equal(
      translate('en', 'usage.launch_level_tip', { level: 'Advanced' }),
      'launch level: Advanced',
    );

    setAppLanguage('fr');
    assert.equal(P.launchLevelLabel('advanced'), 'Avancé');
    assert.equal(P.launchLevelLabel('max'), 'Ultime');

    setAppLanguage('en');
    assert.equal(P.launchLevelLabel('advanced'), 'Advanced');
    assert.equal(P.launchLevelLabel('max'), 'Max');
  } finally {
    setAppLanguage('fr');
  }
});

test('usage.js wires the level dimension and renders the launch level beside the model badge', () => {
  const src = readFileSync(new URL('../../web/js/usage.js', import.meta.url), 'utf8');
  assert.match(src, /key:\s*'level',\s*label:\s*tr\('usage\.level'\)/);
  assert.match(src, /of:\s*sessionLaunchLevel/);
  assert.match(src, /class:\s*'tag co-level'/);
  assert.match(src, /tp\('usage\.launch_level_tip',\s*\{\s*level:\s*levelLabel\s*\}\)/);
});
