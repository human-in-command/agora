// Unit tests for the pure logic of the "Levels" panel (web/js/levels-panel-pure.js): the name
// of a model with its effort, the line of each level, how full a subscription is, the trend
// line, the handoffs and launches.
//
// COMMAND (from the repository root): node --test tests/front/levels-panel.test.mjs

import assert from 'node:assert/strict';
import { beforeEach, test } from 'node:test';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

import { modelName, levelLines, accountFilling, trendText, trendPaths, handoffLines, launchLines,
         LIST_MAX } from '../../web/js/levels-panel-pure.js';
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
        { model: 'gemini-4-neon-xhigh', effort: '', provider: 'google', reason: 'suspended', filling: 12 },
        { model: 'claude-opus-5-5', effort: 'high', provider: 'anthropic', reason: 'out_of_catalog', filling: 3 },
      ] },
    { rank: 50, reason: 'best_quota', chosen: { model: 'claude-fable-5-2', effort: '', provider: 'anthropic', rank: 50 }, candidates: [] },
  ],
  accounts: [
    { provider: 'zai', label: 'GLM Coding Plan', order: 1, state: 'active', filling: 0, trend_24h: 0, used: 21.6, resets_at: '2026-01-04T00:00:00Z', history: [0, 1, 0] },
    { provider: 'anthropic', label: 'Claude Max', order: 2, state: 'active', filling: 22.4, trend_24h: 3.8, used: 88, resets_at: '2026-01-01T07:00:00Z', history: [23, null, 18, 22] },
    { provider: 'google', label: 'Google (x)', order: null, state: 'suspended', filling: 78, trend_24h: -32, used: 75, resets_at: null, history: [] },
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

test('each level says its model, its subscription, and why that one', () => {
  const l = levelLines(VIEW, NAMES);
  assert.deepEqual(l.map((x) => x.rank), [10, 20, 30, 40, 50]);
  assert.deepEqual(l.map((x) => x.model), ['GLM 5.3', '—', 'Opus 5.5 · medium', 'Opus 5.5 · medium', 'Fable 5.2']);
  // the canonical ribbon name, with the supplied ribbon map taking priority
  assert.deepEqual(l.map((x) => x.note), ['GLM', 'no model available', 'Claude',
    'Claude, because Google is suspended, Advanced model', 'Claude, on your approval']);
  assert.deepEqual(l.map((x) => x.warn), [false, true, false, true, false]);
  const full = { levels: [{ rank: 20, reason: 'best_quota', chosen: { model: 'claude-sonnet-5-5', provider: 'anthropic', rank: 20 },
    candidates: [{ provider: 'anthropic', reason: 'saturated' }, { provider: 'google', reason: 'saturated' }] }] };
  assert.equal(levelLines(full, NAMES)[1].note, 'Claude, because Google is almost full');
  assert.deepEqual(levelLines(null, null).map((x) => x.model), ['—', '—', '—', '—', '—']);
});

test('each level line carries the description the agents read, in FR and EN', () => {
  // the very texts of tier.<rank>.help: what the panel says must be what the agents read
  const help = (lang) => {
    setAppLanguage(lang);
    try { return levelLines(VIEW, NAMES).map((x) => x.help); }
    finally { setAppLanguage('en'); }
  };
  assert.deepEqual(help('en'), ['monitoring, triage, simple checks, fixing an identified bug, implementing a clear and bounded spec (1–3 files), docs, targeted tests, read-only audits',
    'well-scoped work, writing or execution from clear instructions',
    'steering, design, UX/UI, demanding creation, complex problems',
    'critical decisions, very hard problems', 'out-of-category']);
  assert.deepEqual(help('fr'), ['veille, triage, vérifications simples, correction d’un bug identifié, implémentation d’une spec claire et bornée (1–3 fichiers), docs, tests ciblés, audits lecture seule',
    'production cadrée, rédaction ou exécution sur consignes claires',
    'pilotage, conception, UX/UI, création exigeante, problèmes complexes',
    'décisions critiques, problèmes très durs', 'hors-catégorie']);
  // a level with no model still says what it is for
  assert.deepEqual(levelLines(null, null).map((x) => x.help), help('en'));
});

test('how full a subscription is', () => {
  assert.deepEqual(accountFilling(VIEW, 'anthropic'), { filling: 22, trend: '↗ +4', history: [23, null, 18, 22] });
  // no reading now: the curve stays, without a figure
  assert.equal(accountFilling({ accounts: [{ provider: 'zai', filling: null, history: [1, 2] }] }, 'zai').filling, null);
  // not measured, or not enough to draw
  assert.equal(accountFilling(VIEW, 'google'), null);
  assert.equal(accountFilling(VIEW, 'cursor'), null);
  assert.equal(accountFilling(null, 'zai'), null);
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

test('the panel modules are in the offline shell', () => {
  const sw = readFileSync(STATIC + 'pwa/sw.js', 'utf8');
  assert.ok(sw.includes("'levels-panel.js'"));
  assert.ok(sw.includes("'levels-panel-pure.js'"));
});

test('levelLines displays subscription · tool when chosen carries a tool', () => {
  const v = {
    levels: [
      { rank: 20, reason: 'best_quota', chosen: { tool: 'opencode', model: 'openrouter/free', effort: '', provider: 'openrouter', rank: 20 }, candidates: [] },
      { rank: 30, reason: 'best_quota', chosen: { tool: 'claude-code', model: 'claude-opus-5-5', effort: 'medium', provider: 'anthropic', rank: 30 },
        candidates: [{ provider: 'google', reason: 'suspended' }] },
      { rank: 40, reason: 'best_quota', chosen: { tool: 'cursor-agent', model: 'claude-opus-5-5-high', effort: 'high', provider: 'cursor', rank: 40 }, candidates: [] },
    ],
    accounts: [
      { provider: 'openrouter', label: 'OpenRouter' },
      { provider: 'anthropic', label: 'Claude Max' },
      { provider: 'cursor', label: 'Cursor' },
    ],
  };
  const lines = levelLines(v, NAMES);
  assert.equal(lines[1].note, 'OpenRouter · OpenCode');
  assert.equal(lines[2].note, 'Claude · Claude Code, because Google is suspended');
  assert.equal(lines[3].note, 'Cursor');
});

// A blocked provider that also has a healthy candidate on the level could have served it:
// its own saturation does not explain the choice, so the note blames no one.
test('levelNote does not blame a provider that has a healthy candidate on the level', () => {
  const v = {
    levels: [
      { rank: 30, reason: 'best_quota', chosen: { tool: 'claude-code', model: 'claude-opus-5-5', effort: 'medium', provider: 'anthropic', rank: 30 },
        candidates: [
          { provider: 'google', reason: 'saturated', filling: 100 },
          { provider: 'google', reason: 'runner_up', filling: 40 },
        ] },
    ],
    accounts: [
      { provider: 'anthropic', label: 'Claude Max', billing_tier: 'paid' },
      { provider: 'google', label: 'Google', billing_tier: 'paid' },
    ],
  };
  assert.equal(levelLines(v, NAMES)[2].note, 'Claude · Claude Code');
});

// A blocked provider is skipped, not the whole note: the first blocked candidate (a provider with a healthy
// sibling) is ignored, and the next truly blocked one is blamed.
test('levelNote skips a blocked provider with a healthy sibling and blames the next blocked one', () => {
  const v = {
    levels: [
      { rank: 30, reason: 'best_quota', chosen: { tool: 'claude-code', model: 'claude-opus-5-5', effort: 'medium', provider: 'openrouter', rank: 30 },
        candidates: [
          { provider: 'google', reason: 'saturated', filling: 100 },
          { provider: 'google', reason: 'runner_up', filling: 40 },
          { provider: 'anthropic', reason: 'suspended' },
        ] },
    ],
    accounts: [
      { provider: 'openrouter', label: 'OpenRouter', billing_tier: 'paid' },
      { provider: 'google', label: 'Google', billing_tier: 'paid' },
      { provider: 'anthropic', label: 'Claude Max', billing_tier: 'paid' },
    ],
  };
  assert.equal(levelLines(v, NAMES)[2].note, 'OpenRouter · Claude Code, because Claude is suspended');
});

// A free or local winner was picked regardless of a saturated or suspended paid provider:
// the paid provider's state did not decide the level, so there is no "because".
test('levelNote does not blame a lower-tier provider when the winner sits on a better tier', () => {
  const v = {
    levels: [
      { rank: 20, reason: 'best_quota', chosen: { tool: 'claude-code', model: 'claude-opus-5-5', effort: 'medium', provider: 'openrouter', rank: 20 },
        candidates: [{ provider: 'anthropic', reason: 'saturated' }] },
      { rank: 30, reason: 'best_quota', chosen: { tool: 'claude-code', model: 'claude-opus-5-5', effort: 'medium', provider: 'ollama', rank: 30 },
        candidates: [{ provider: 'anthropic', reason: 'suspended' }] },
    ],
    accounts: [
      { provider: 'openrouter', label: 'OpenRouter', billing_tier: 'free' },
      { provider: 'ollama', label: 'Ollama', billing_tier: 'local' },
      { provider: 'anthropic', label: 'Claude Max', billing_tier: 'paid' },
    ],
  };
  const lines = levelLines(v, NAMES);
  assert.equal(lines[1].note, 'OpenRouter · Claude Code');
  assert.equal(lines[2].note, 'Ollama · Claude Code');
});

// A genuinely blocked provider on the same or a more prioritary tier, with no healthy candidate,
// still explains the choice: the "because" clause stays.
test('levelNote keeps blaming a provider on the same or a more prioritary tier', () => {
  const v = {
    levels: [
      { rank: 20, reason: 'best_quota', chosen: { tool: 'claude-code', model: 'claude-opus-5-5', effort: 'medium', provider: 'anthropic', rank: 20 },
        candidates: [{ provider: 'google', reason: 'saturated' }] },
      { rank: 30, reason: 'best_quota', chosen: { tool: 'claude-code', model: 'claude-opus-5-5', effort: 'medium', provider: 'anthropic', rank: 30 },
        candidates: [{ provider: 'ollama', reason: 'suspended' }] },
    ],
    accounts: [
      { provider: 'anthropic', label: 'Claude Max', billing_tier: 'paid' },
      { provider: 'google', label: 'Google', billing_tier: 'paid' },
      { provider: 'ollama', label: 'Ollama', billing_tier: 'local' },
    ],
  };
  const lines = levelLines(v, NAMES);
  assert.equal(lines[1].note, 'Claude · Claude Code, because Google is almost full');
  assert.equal(lines[2].note, 'Claude · Claude Code, because Ollama is suspended');
});
