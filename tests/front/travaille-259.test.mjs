// Pure unit tests: the single rule of "working" — a turn in progress, or a message
// written less than 3 min ago. activity-pure.js: neither DOM nor network.
//
// COMMAND (from the repository root):
//   node --test tests/front/travaille-259.test.mjs

import assert from 'node:assert/strict';
import test from 'node:test';
import * as A from '../../sentinel_agora/v2/static/js/activity-pure.js';

const NOW = Date.parse('2026-11-14T10:00:00Z');
const ilYaS = (s) => new Date(NOW - s * 1000).toISOString();

test('tour en cours : travaille, même sans message', () => {
  assert.equal(A.working({ in_turn: true, last_message_at: null }, NOW), true);
});

test('message il y a 2 min 59 s : travaille', () => {
  assert.equal(A.working({ in_turn: false, last_message_at: ilYaS(179) }, NOW), true);
});

test('message il y a 3 min 01 s : ne travaille pas', () => {
  assert.equal(A.working({ in_turn: false, last_message_at: ilYaS(181) }, NOW), false);
});

test('rien (ni tour, ni message, ou pas de session) : ne travaille pas', () => {
  assert.equal(A.working({}, NOW), false);
  assert.equal(A.working({ in_turn: false, last_message_at: 'illisible' }, NOW), false);
  assert.equal(A.working(null, NOW), false);
});

test('l\'en-tête compte les mêmes sessions que `idsTravaillent`', () => {
  const data = { machines: [{ machine: 'm', sessions: [
    { id: 1, in_turn: true },
    { id: 2, last_message_at: ilYaS(60) },
    { id: 3, last_message_at: ilYaS(600), activity: { state: 'waiting' } },
    { id: 4, last_message_at: ilYaS(30), activity: { state: 'waiting' } },
  ] }] };
  const r = A.topSummary(data, NOW);
  assert.deepEqual(new Set(r.travail.map((s) => s.id)), A.workingIds(data, NOW));
  assert.deepEqual([...A.workingIds(data, NOW)].sort(), [1, 2, 4]);
  assert.deepEqual(r.attend.map((s) => s.id), [3]);
  assert.equal(A.topText(r), '3 travaillent · 1 attend');
});
