// Pure DOM-free tests for Consumption reasoning level breakdown and filtering (#437):
// model x reasoning split, mid-life reasoning switch via by_reasoning slices,
// exact and above-level filters, and FR/EN localization.
// COMMAND: node --test tests/front/usage-reasoning-437.test.mjs

import assert from 'node:assert/strict';
import test from 'node:test';
import * as P from '../../web/js/usage-pure.js';
import { applyFilters, canNarrow, facetOptions } from '../../web/js/filter-bar-pure.js';
import { briefLabel } from '../../web/js/model-pure.js';
import { translate } from '../../web/js/i18n-pure.js';

const SESSIONS = [
  {
    id: 1,
    model: 'claude-opus-4-6',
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
    model: 'claude-opus-4-6',
    reasoning: 'low',
    tokens: 500,
    input: 400,
    output: 100,
    cache_read: 0,
    cache_write: 0,
    requests: 1,
    bars: [[1, 400, 100, 0, 0]],
    // Legacy row without by_reasoning falls back to session reasoning.
  },
  {
    id: 3,
    model: 'gemini-4-neon-xhigh',
    reasoning: null,
    tokens: 800,
    input: 600,
    output: 200,
    cache_read: 0,
    cache_write: 0,
    requests: 1,
    bars: [[1, 600, 200, 0, 0]],
  },
];

test('effectiveReasoning and sessionReasoningSummary resolve explicit, sliced, and suffix levels', () => {
  assert.equal(P.effectiveReasoning(SESSIONS[0]), 'high');
  assert.equal(P.sessionReasoningSummary(SESSIONS[0]), 'high, medium');
  assert.deepEqual(P.sessionReasoningLevels(SESSIONS[0]), ['high', 'medium']);

  assert.equal(P.effectiveReasoning(SESSIONS[1]), 'low');
  assert.equal(P.sessionReasoningSummary(SESSIONS[1]), 'low');

  assert.equal(P.effectiveReasoning(SESSIONS[2]), 'xhigh');
  assert.equal(P.sessionReasoningSummary(SESSIONS[2]), 'xhigh');

  assert.equal(P.effectiveReasoning({ id: 4, model: 'claude-opus-4-6', reasoning: null }), '');
  assert.equal(P.sessionReasoningSummary({ id: 4, model: 'claude-opus-4-6', reasoning: null }), null);
});

test('model x reasoning breakdown splits one model used at multiple levels into separate lines', () => {
  const expanded = P.expandByReasoning(SESSIONS);
  const groups = P.groupRows(
    expanded,
    (s) => P.modelReasoningKey(s.model, P.effectiveReasoning(s)),
  );
  assert.deepEqual(
    groups.map((g) => [P.modelReasoningLabel(g.key, briefLabel), g.tokens, g.sessions]),
    [
      ['Opus 4.6 · high', 2500, 1],
      ['Opus 4.6 · medium', 1200, 1],
      ['Neon 4 · xhigh', 800, 1],
      ['Opus 4.6 · low', 500, 1],
    ],
  );

  // Even when every session uses the same base model, splittingDims detects the reasoning split.
  const sameModel = [SESSIONS[0], SESSIONS[1]];
  const offered = P.splittingDims(sameModel, [
    {
      key: 'model',
      of: (s) => P.modelReasoningKey(s.model, P.effectiveReasoning(s)),
      expanded: true,
    },
    {
      key: 'reasoning',
      of: (s) => P.effectiveReasoning(s),
      expanded: true,
    },
  ]);
  assert.deepEqual(offered.map((d) => d.key), ['model', 'reasoning']);
});

test('exact reasoning filter projects mid-life switched sessions to matching slices and bars', () => {
  const dims = [
    { key: 'reasoning', label: 'Reasoning', of: P.sessionReasoningLevels, name: String },
    { key: 'reasoning_above', label: 'Above level', of: P.reasoningAboveValues, name: (v) => P.reasoningFilterLabel(v, 'en') },
  ];
  const state = { reasoning: ['medium'] };
  const kept = P.filterUsageRows(applyFilters(SESSIONS, dims, state), state);

  assert.equal(kept.length, 1);
  assert.equal(kept[0].id, 1);
  assert.equal(kept[0].reasoning, 'medium');
  assert.equal(kept[0].tokens, 1200);
  assert.equal(kept[0].input, 1000);
  assert.equal(kept[0].output, 200);
  assert.equal(kept[0].requests, 1);
  assert.deepEqual(kept[0].bars, [[0, 1000, 200, 0, 0]]);
});

test('above-level filter keeps only usage strictly above the given reasoning level', () => {
  assert.deepEqual(P.reasoningAboveValues(SESSIONS[0]), ['>low', '>medium']);
  assert.deepEqual(P.reasoningAboveValues(SESSIONS[1]), []);
  assert.deepEqual(P.reasoningAboveValues(SESSIONS[2]), ['>low', '>medium', '>high']);

  const dims = [
    { key: 'reasoning', label: 'Reasoning', of: P.sessionReasoningLevels, name: String },
    { key: 'reasoning_above', label: 'Above level', of: P.reasoningAboveValues, name: (v) => P.reasoningFilterLabel(v, 'en') },
  ];
  const opts = facetOptions(SESSIONS, dims, {}, 'reasoning_above', (s) => s.tokens);
  assert.equal(canNarrow(opts, SESSIONS.length), true);

  const state = { reasoning_above: ['>medium'] };
  const kept = P.filterUsageRows(applyFilters(SESSIONS, dims, state), state);
  assert.deepEqual(kept.map((s) => [s.id, s.tokens, P.effectiveReasoning(s)]), [
    [1, 2500, 'high'],
    [3, 800, 'xhigh'],
  ]);
  assert.deepEqual(kept[0].bars, [[2, 2000, 500, 0, 0]]);
});

test('model x reasoning filter narrows to one (model, level) pair without leaking other levels', () => {
  const dims = [
    {
      key: 'model',
      label: 'Model',
      of: P.sessionModelReasoningKeys,
      name: (k) => P.modelReasoningLabel(k, briefLabel),
    },
  ];
  const key = P.modelReasoningKey('claude-opus-4-6', 'high');
  const state = { model: [key] };
  const kept = P.filterUsageRows(applyFilters(SESSIONS, dims, state), state);
  assert.equal(kept.length, 1);
  assert.equal(kept[0].id, 1);
  assert.equal(kept[0].tokens, 2500);
});

test('reasoning filter labels and i18n keys localize cleanly in French and English', () => {
  assert.equal(translate('fr', 'usage.reasoning'), 'Raisonnement');
  assert.equal(translate('en', 'usage.reasoning'), 'Reasoning');
  assert.equal(translate('fr', 'usage.reasoning_above'), 'Au-dessus de');
  assert.equal(translate('en', 'usage.reasoning_above'), 'Above level');

  assert.equal(P.reasoningFilterLabel('>medium', 'fr'), 'au-dessus de medium');
  assert.equal(P.reasoningFilterLabel('>medium', 'en'), 'above medium');
  assert.equal(P.reasoningFilterLabel('>=high', 'fr'), 'au moins high');
  assert.equal(P.reasoningFilterLabel('>=high', 'en'), 'at least high');
  assert.equal(P.reasoningFilterLabel('high', 'fr'), 'high');
  assert.equal(P.reasoningFilterLabel('high', 'en'), 'high');
});
