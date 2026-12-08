// Tests of the Usage screen under the Work / Personal context filter (pure logic, no DOM).
// COMMAND: node --test tests/front/usage-context-filter.test.mjs
import test from 'node:test';
import assert from 'node:assert/strict';
import { usageUnderContext, usageAggregates, priceSummary } from '../../web/js/usage-pure.js';
import { filterForMode } from '../../web/js/context-filter-pure.js';

const PRICES = { 'claude-opus-5-5': [5, 25, 6.25, 0.5], 'claude-sonnet-5-5': [3, 15, 3.75, 0.3] };
const row = (id, repo, tags, extra = {}) => ({ id, repository: repo, context_tags: tags, model: 'claude-opus-5-5',
  engine: 'claude', open: true, input: 1e6, output: 0, cache_read: 0, cache_write: 0, tokens: 1e6, requests: 2, ...extra });

const usage = () => {
  const sessions = [
    row(1, 'work-app', ['work'], { launcher: 'coord', thread_id: 10, thread_subject: 'Work thread' }),
    row(2, 'perso-game', ['personal'], { input: 3e6, tokens: 3e6, open: false, launcher: 'coord', thread_id: 11, thread_subject: 'Game' }),
    row(3, 'untagged', [], { model: 'claude-sonnet-5-5', engine: 'codex' }),
    row(4, 'both', ['personal', 'work']),
  ];
  return { window: '24h', sessions, totals: { sessions: 4, open: 3, tokens: 6e6, requests: 8 },
    repositories: [{ name: 'work-app', color: 3 }, { name: 'perso-game', color: 5 }], threads: [], models: [], launchers: [] };
};

test('no filter: the read as it is', () => {
  const u = usage();
  const r = usageUnderContext(u, filterForMode('both'), PRICES);
  assert.equal(r.filtered, false);
  assert.equal(r.sessions, u.sessions);
  assert.equal(r.totals, u.totals);
});

test('Work filter: personal rows hidden, untagged and dual-tagged kept, all recomputed', () => {
  const r = usageUnderContext(usage(), filterForMode('work'), PRICES);
  assert.equal(r.filtered, true);
  assert.deepEqual(r.sessions.map((s) => s.id), [1, 3, 4]);
  assert.equal(r.hidden, 1);
  assert.deepEqual(r.totals, { sessions: 3, open: 3, tokens: 3e6, requests: 6, engines: { claude: 2e6, codex: 1e6 },
    input: 3e6, output: 0, cache_read: 0, cache_write: 0 });
  assert.deepEqual(r.repositories.map((g) => [g.name, g.color, g.tokens]),
    [['both', null, 1e6], ['untagged', null, 1e6], ['work-app', 3, 1e6]]);
  assert.deepEqual(r.threads, [{ id: 10, subject: 'Work thread', color: null, sessions: 1, tokens: 1e6, requests: 2 }]);
  assert.deepEqual(r.launchers.map((g) => [g.name, g.sessions]), [['coord', 1]]);
  assert.deepEqual(r.models.map((g) => [g.name, g.tokens]), [['claude-opus-5-5', 2e6], ['claude-sonnet-5-5', 1e6]]);
  // The real total stays known: 6 M tokens, 4 sessions, and the whole window's API value.
  assert.equal(r.all.sessions, 4);
  assert.equal(r.all.tokens, 6e6);
  assert.equal(r.all.usd, priceSummary(usage().sessions, PRICES).usd);
  assert.equal(r.all.usd, 5 + 15 + 3 + 5);
  assert.equal(priceSummary(r.sessions, PRICES).usd, 5 + 3 + 5);
});

test('Personal filter: work rows hidden', () => {
  const r = usageUnderContext(usage(), filterForMode('personal'), PRICES);
  assert.deepEqual(r.sessions.map((s) => s.id), [2, 3, 4]);
  assert.equal(r.totals.open, 2);
  assert.equal(r.repositories.find((g) => g.name === 'perso-game').color, 5);
});

test('usageAggregates: rings capped to 12 groups, biggest first', () => {
  const rows = Array.from({ length: 15 }, (_, i) => row(i + 1, `r${i}`, [], { tokens: i + 1 }));
  const a = usageAggregates(rows);
  assert.equal(a.repositories.length, 12);
  assert.equal(a.repositories[0].name, 'r14');
  assert.equal(usageUnderContext(null, filterForMode('work')), null);
});
