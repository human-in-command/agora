// Unit tests for the pure logic of the "Levels" panel (web/js/levels-panel-pure.js): the name
// of a model with its effort, the five tiles, the subscriptions in order, the trend line, the
// handoffs and launches, and the candidates of one level.
//
// COMMAND (from the repository root): node --test tests/front/levels-panel.test.mjs

import assert from 'node:assert/strict';
import { beforeEach, test } from 'node:test';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

import { modelName, levelTiles, accountLines, trendText, trendPaths, handoffLines, launchLines,
         levelDetail, LIST_MAX, WORKING_MAX } from '../../web/js/levels-panel-pure.js';
import { setAppLanguage } from '../../web/js/i18n-pure.js';

const STATIC = fileURLToPath(new URL('../../web/', import.meta.url));
const NAMES = new Map([['anthropic', 'Claude'], ['google', 'Google']]);

// A view as served by GET /api/v3/ui/model-selection/panel.
const VIEW = {
  levels: [
    { rank: 10, reason: 'best_quota', chosen: { model: 'glm-5.3', effort: '', provider: 'zai', rank: 10 }, candidates: [] },
    { rank: 30, reason: 'best_quota', chosen: { model: 'claude-opus-5-5', effort: 'medium', provider: 'anthropic', rank: 30 }, candidates: [] },
    { rank: 40, reason: 'fallback', chosen: { model: 'claude-opus-5-5', effort: 'medium', provider: 'anthropic', rank: 30 },
      candidates: [
        { model: 'gemini-4-neon-xhigh', effort: '', provider: 'google', reason: 'suspended', pressure: 12 },
        { model: 'claude-opus-5-5', effort: 'high', provider: 'anthropic', reason: 'out_of_catalog', pressure: 3 },
      ] },
    { rank: 50, reason: 'best_quota', chosen: { model: 'claude-fable-5-2', effort: '', provider: 'anthropic', rank: 50 }, candidates: [] },
  ],
  accounts: [
    { provider: 'zai', label: 'GLM Coding Plan', order: 1, state: 'active', pressure: 0, trend_24h: 0, used: 21.6, resets_at: '2026-01-04T00:00:00Z', history: [0, 1, 0] },
    { provider: 'anthropic', label: 'Claude Max', order: 2, state: 'active', pressure: 22.4, trend_24h: 3.8, used: 88, resets_at: '2026-01-01T07:00:00Z', history: [23, null, 18, 22] },
    { provider: 'google', label: 'Google (x)', order: null, state: 'suspended', pressure: 78, trend_24h: -32, used: 75, resets_at: null, history: [] },
  ],
  sessions: [
    { id: 1, code: 'aaaaa', name: 'Builder', model: 'claude-opus-5-5', effort: 'medium', level: 'advanced' },
    { id: 2, code: 'bbbbb', name: '', model: 'claude-opus-5-5', effort: 'high', level: 'expert' },
    { id: 3, code: 'ccccc', name: 'Idle one', model: 'claude-opus-5-5', effort: 'medium', level: 'advanced' },
  ],
  handoffs: [
    { id: 9, at: '2026-01-01T00:00:00Z', name: 'Lead', trigger: 'auto', thread_id: 7, session_id: 4,
      from: { model: 'gemini-4-neon-high', effort: 'high' }, to: { model: 'claude-opus-5-5', effort: 'medium' } },
    { id: 8, at: '2026-01-01T00:00:00Z', name: 'Other', trigger: 'manual', thread_id: null, session_id: 4,
      from: { model: '', effort: '' }, to: { model: 'glm-5.3', effort: '' } },
  ],
  launches: [
    { id: 5, at: '2026-01-01T00:00:00Z', name: 'Audit', level: 'expert', fallback: true, model: 'claude-opus-5-5', effort: 'medium', thread_id: 12 },
    { id: 4, at: '2026-01-01T00:00:00Z', name: 'Build', level: 'advanced', fallback: false, model: 'claude-opus-5-5', effort: 'medium', thread_id: 13 },
    { id: 3, at: '2026-01-01T00:00:00Z', name: 'Fixed', level: '', fallback: false, model: 'claude-opus-5-5', effort: 'high', thread_id: null, session_id: null },
  ],
};

beforeEach(() => setAppLanguage('en'));

test('a model is named with its effort, given apart or in its identifier', () => {
  assert.equal(modelName('claude-opus-5-5', 'high'), 'Opus 5.5 · high');
  assert.equal(modelName('claude-opus-5-5-high', ''), 'Opus 5.5 · high');
  assert.equal(modelName('claude-opus-5-5-high', 'high'), 'Opus 5.5 · high');
  assert.equal(modelName('gemini-4-neon-xhigh', null), 'Neon 4 · xhigh');
  assert.equal(modelName('account:plan/GLM-5.3', ''), 'GLM 5.3');
  assert.equal(modelName('glm-5.3', ''), 'GLM 5.3');
  assert.equal(modelName('claude-sonnet-5-5', undefined), 'Sonnet 5.5');
  assert.equal(modelName('', 'high'), '');
});

test('the five tiles say the model, the fallback and the working sessions', () => {
  const t = levelTiles(VIEW, new Set([1, 2, 99]), NAMES);
  assert.deepEqual(t.map((x) => x.rank), [10, 20, 30, 40, 50]);
  assert.deepEqual(t.map((x) => x.model), ['GLM 5.3', '—', 'Opus 5.5 · medium', 'Opus 5.5 · medium', 'Fable 5.2']);
  // the account name of the ribbon, else the first word of its label
  assert.equal(t[0].note, 'GLM');
  assert.equal(t[2].note, 'Claude');
  assert.deepEqual([t[1].note, t[1].warn], ['no model available', true]);
  assert.deepEqual([t[3].note, t[3].warn], ['fallback: Google suspended', true]);
  assert.deepEqual([t[4].note, t[4].warn], ['on your approval', false]);
  // a session that is not working does not count
  assert.deepEqual(t.map((x) => x.working), [0, 0, 1, 1, 0]);
  // activity unknown: no figure is invented
  assert.deepEqual(levelTiles(VIEW, null, NAMES).map((x) => x.working), [null, null, null, null, null]);
  // no view at all
  assert.deepEqual(levelTiles(null, null, null).map((x) => x.model), ['—', '—', '—', '—', '—']);
});

test('the subscriptions, in the order they are picked', () => {
  const l = accountLines(VIEW, NAMES, Date.parse('2026-01-01T00:00:00Z'));
  assert.deepEqual(l.map((x) => x.order), ['1', '2', '–']);
  assert.deepEqual(l.map((x) => x.pressure), ['0', '22', '78']);
  assert.deepEqual(l.map((x) => x.trend), ['=', '↗ +4', '↘ −32']);
  assert.equal(l[1].used, '88\u00a0%');
  assert.match(l[1].reset, /^7/);
  assert.deepEqual([l[2].off, l[2].state, l[2].reset], [true, 'suspended', '—']);
  assert.deepEqual(accountLines(null, null, 0), []);
});

test('the trend says nothing without a reference point', () => {
  assert.equal(trendText(null), '');
  assert.equal(trendText(undefined), '');
  assert.equal(trendText(0.3), '=');
  assert.equal(trendText(-11.6), '↘ −12');
});

test('the trend line breaks at a gap, and its top is 100 or more', () => {
  const p = trendPaths([0, 100, null, 50, 50], 40, 23);
  assert.equal((p.line.match(/M/g) || []).length, 2);
  assert.ok(p.line.startsWith('M0.0 21.5L10.0 1.5'));
  // a single point draws nothing
  assert.deepEqual(trendPaths([null, 5, null], 40, 23), { line: '', area: '' });
  assert.deepEqual(trendPaths([], 40, 23), { line: '', area: '' });
  // above 100, the highest value is the top
  assert.ok(trendPaths([0, 200], 40, 23).line.endsWith('40.0 1.5'));
});

test('a handoff and a launch open their thread, else their session', () => {
  const hs = handoffLines(VIEW);
  assert.deepEqual(hs.map((x) => x.href), ['/threads/7', '/sessions#s4']);
  assert.deepEqual([hs[0].how, hs[0].from, hs[0].model], ['auto', 'Neon 4 · high', 'Opus 5.5 · medium']);
  assert.equal(hs[1].how, 'requested');
  assert.equal(hs[1].from, '');
  // the same model on both sides is said once
  const same = { model: 'claude-opus-5-5', effort: 'high' };
  assert.equal(handoffLines({ handoffs: [{ from: same, to: same }] })[0].from, '');

  const ls = launchLines(VIEW);
  assert.deepEqual(ls.map((x) => x.how), ['Expert, fallback', 'Advanced', 'imposed']);
  assert.deepEqual(ls.map((x) => x.warn), [true, false, false]);
  assert.deepEqual(ls.map((x) => x.href), ['/threads/12', '/threads/13', null]);
  assert.equal(ls[2].model, 'Opus 5.5 · high');
  // never more than fits without scrolling
  assert.equal(launchLines({ launches: Array(20).fill(VIEW.launches[0]) }).length, LIST_MAX);
  assert.deepEqual(handoffLines(null), []);
});

test('the detail of a level: the model really picked first, then why not the others', () => {
  const d = levelDetail(VIEW, 40, new Set([1, 2]), NAMES);
  assert.equal(d.label, 'Expert');
  assert.deepEqual(d.candidates.map((c) => c.model), ['Opus 5.5 · medium', 'Neon 4 · xhigh', 'Opus 5.5 · high']);
  assert.deepEqual(d.candidates.map((c) => c.won), [true, false, false]);
  assert.deepEqual(d.candidates.map((c) => c.why), ['picked as fallback, Advanced level', 'suspended', 'not installed']);
  // a session without a name shows its code
  assert.deepEqual(d.working.map((s) => [s.name, s.href]), [['bbbbb', '/sessions#s2']]);
  assert.equal(d.more, 0);

  const many = { levels: [], sessions: Array.from({ length: 9 }, (_, i) => ({ id: i + 1, name: `S${i}`, level: 'expert' })) };
  const full = levelDetail(many, 40, new Set(many.sessions.map((s) => s.id)), NAMES);
  assert.equal(full.working.length, WORKING_MAX);
  assert.equal(full.more, 9 - WORKING_MAX);
});

test('the panel modules are in the offline shell', () => {
  const sw = readFileSync(STATIC + 'pwa/sw.js', 'utf8');
  assert.ok(sw.includes("'levels-panel.js'"));
  assert.ok(sw.includes("'levels-panel-pure.js'"));
});
