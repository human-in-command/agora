// Unit tests of "the model of each level" (web/js/subscription-models-pure.js).
//
// COMMAND (from the repository root): node --test tests/front/subscription-models.test.mjs

import assert from 'node:assert/strict';
import { beforeEach, test } from 'node:test';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

import { levelRows, levelMatrix, chooseModel, restoreLevel, subscriptionShortName, subscriptionCardId } from '../../web/js/subscription-models-pure.js';
import { setAppLanguage, tp } from '../../web/js/i18n-pure.js';

const m = (model, rank, default_rank, current = false, effort = '') =>
  ({ provider: 'anthropic', tool: 'claude-code', model, effort, rank, default_rank, current });
const MODELS = [
  m('claude-haiku-5-5', 10, 10, true),
  m('claude-sonnet-5-5', 0, 20),
  m('claude-opus-5-5', 20, 30, true, 'medium'),
  m('claude-opus-5-5-high', 40, 40, true, 'high'),
  m('claude-extra-1', 0, 0),
  { provider: 'google', tool: 'gemini', model: 'gemini-4-hydrogen', rank: 10, default_rank: 10, current: true },
];

beforeEach(() => setAppLanguage('en'));

test('one line per level served, the others to add', () => {
  const r = levelRows(MODELS, 'anthropic');
  assert.deepEqual(r.rows.map((x) => [x.label, x.name, x.own]),
    [['Basic', 'Haiku 5.5', false], ['Standard', 'Opus 5.5 · medium', true], ['Expert', 'Opus 5.5 · high', false]]);
  assert.deepEqual(r.missing.map((x) => [x.label, x.own]), [['Advanced', true], ['Max', false]]);
  assert.deepEqual([r.options.length, r.more.length, r.others], [4, 1, 2]);
  assert.deepEqual(levelRows(null, 'anthropic').rows, []);
});

test('the model shown is the one given now, not the first of its level', () => {
  const two = [m('a', 10, 10), m('b', 10, 10, true)];
  assert.equal(levelRows(two, 'anthropic').rows[0].current, 'claude-code|b');
});

test('a choice: the model chosen takes the level, the others leave it', () => {
  assert.deepEqual(chooseModel(MODELS, 'anthropic', 10, 'claude-code|claude-extra-1'), [
    { tool: 'claude-code', model_id: 'claude-haiku-5-5', rank: 0 },
    { tool: 'claude-code', model_id: 'claude-extra-1', rank: 10 },
  ]);
  // Back to the shipped one: no setting is kept, the other goes back to its own level.
  assert.deepEqual(chooseModel(MODELS, 'anthropic', 20, 'claude-code|claude-sonnet-5-5'), [
    { tool: 'claude-code', model_id: 'claude-sonnet-5-5', rank: null },
    { tool: 'claude-code', model_id: 'claude-opus-5-5', rank: null },
  ]);
  // No model at all.
  assert.deepEqual(chooseModel(MODELS, 'anthropic', 40, ''), [{ tool: 'claude-code', model_id: 'claude-opus-5-5-high', rank: 0 }]);
});

test('restoring a level forgets every setting that touches it', () => {
  assert.deepEqual(restoreLevel(MODELS, 'anthropic', 20).map((o) => [o.model_id, o.rank]),
    [['claude-sonnet-5-5', null], ['claude-opus-5-5', null]]);
  assert.deepEqual(restoreLevel(MODELS, 'anthropic', 10), []);
});

test('the module is in the offline shell', () => {
  const sw = readFileSync(fileURLToPath(new URL('../../web/pwa/sw.js', import.meta.url)), 'utf8');
  assert.ok(sw.includes("'subscription-models-pure.js'"));
});

const ACCOUNTS = [
  { id: 1, provider: 'anthropic', provider_label: 'Anthropic', label: 'Max', suspended: false },
  { id: 2, provider: 'google', provider_label: 'Google', label: 'Pro', suspended: false },
  { id: 3, provider: 'openai', provider_label: 'OpenAI', label: 'Plus', suspended: true },
  { id: 4, provider: 'zai', provider_label: 'Z.ai', label: 'Coding', suspended: false },
];

test('levelMatrix builds the 5 tiers × active subscriptions in English, with model+effort and em dashes', () => {
  setAppLanguage('en');
  const mx = levelMatrix(ACCOUNTS, MODELS);
  assert.deepEqual(
    mx.columns.map((c) => [c.id, c.provider, c.label, c.cardId]),
    [
      [1, 'anthropic', 'Claude', 'sp-account-1'],
      [2, 'google', 'Google', 'sp-account-2'],
      [4, 'zai', 'GLM', 'sp-account-4'],
    ],
  );
  assert.deepEqual(
    mx.rows.map((r) => [r.key, r.label]),
    [
      ['basic', 'Basic'],
      ['standard', 'Standard'],
      ['advanced', 'Advanced'],
      ['expert', 'Expert'],
      ['max', 'Max'],
    ],
  );
  assert.deepEqual(
    mx.rows.map((r) => r.cells.map((c) => [c.text, c.empty, c.cardId])),
    [
      [['Haiku 5.5', false, 'sp-account-1'], ['Hydrogen 4', false, 'sp-account-2'], ['—', true, 'sp-account-4']],
      [['Opus 5.5 · medium', false, 'sp-account-1'], ['—', true, 'sp-account-2'], ['—', true, 'sp-account-4']],
      [['—', true, 'sp-account-1'], ['—', true, 'sp-account-2'], ['—', true, 'sp-account-4']],
      [['Opus 5.5 · high', false, 'sp-account-1'], ['—', true, 'sp-account-2'], ['—', true, 'sp-account-4']],
      [['—', true, 'sp-account-1'], ['—', true, 'sp-account-2'], ['—', true, 'sp-account-4']],
    ],
  );
  assert.equal(mx.rows[1].cells[0].own, true);
  assert.equal(mx.rows[0].cells[0].own, false);
  assert.equal(tp('abonnements.matrix_title'), 'Models by level and subscription');
  assert.equal(tp('abonnements.matrix_level'), 'Level');
  assert.equal(tp('abonnements.matrix_goto', { nom: 'Claude' }), 'Go to Claude card');
});

test('levelMatrix localizes tier labels and matrix strings in French', () => {
  setAppLanguage('fr');
  const mx = levelMatrix(ACCOUNTS, MODELS);
  assert.deepEqual(
    mx.rows.map((r) => [r.key, r.label]),
    [
      ['basic', 'Basique'],
      ['standard', 'Standard'],
      ['advanced', 'Avancé'],
      ['expert', 'Expert'],
      ['max', 'Ultime'],
    ],
  );
  assert.equal(mx.rows[1].cells[0].text, 'Opus 5.5 · medium');
  assert.equal(mx.rows[2].cells[0].text, '—');
  assert.equal(mx.rows[2].cells[0].empty, true);
  assert.equal(tp('abonnements.matrix_title'), 'Modèles par niveau et abonnement');
  assert.equal(tp('abonnements.matrix_level'), 'Niveau');
  assert.equal(tp('abonnements.matrix_goto', { nom: 'Claude' }), 'Aller à la carte Claude');
});

test('levelMatrix handles empty or all-suspended accounts and disambiguates multi-account providers', () => {
  setAppLanguage('en');
  assert.deepEqual(levelMatrix([], MODELS), { columns: [], rows: [] });
  assert.deepEqual(levelMatrix(null, MODELS), { columns: [], rows: [] });
  assert.deepEqual(levelMatrix([{ id: 9, provider: 'openai', provider_label: 'OpenAI', suspended: true }], MODELS),
    { columns: [], rows: [] });

  const multi = [
    { id: 10, provider: 'anthropic', provider_label: 'Anthropic', label: 'Team A', suspended: false },
    { id: 11, provider: 'anthropic', provider_label: 'Anthropic', label: 'Team B', suspended: false },
  ];
  const mx = levelMatrix(multi, MODELS);
  assert.deepEqual(mx.columns.map((c) => c.label), ['Claude · Team A', 'Claude · Team B']);
  assert.equal(subscriptionShortName(multi[0], multi), 'Claude · Team A');
  assert.equal(subscriptionCardId(10), 'sp-account-10');
});
