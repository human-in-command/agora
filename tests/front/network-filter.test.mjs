import { test } from 'node:test';
import assert from 'node:assert/strict';
import { HOLD_MS, fadeStep, filterCounts, heldSessions, inDisc, inWedge, keptNodes, pressFilter } from '../../web/js/network-filter-pure.js';

test('two filters add up, pressing again removes one, All empties the choice', () => {
  let on = pressFilter(new Set(), 'working');
  on = pressFilter(on, 'job');
  assert.deepEqual([...on], ['working', 'job']);
  assert.deepEqual([...pressFilter(on, 'working')], ['job']);
  assert.equal(pressFilter(on, null).size, 0);
});

test('each button carries its number', () => {
  assert.deepEqual(filterCounts(['working', null, 'job', 'working']), { all: 4, working: 2, job: 1 });
});

test('a session that stops matching stays a while, and as long as it is hovered', () => {
  const memory = new Map();
  heldSessions(memory, new Set(['a', 'b']), 0);
  assert.deepEqual([...heldSessions(memory, new Set(['a']), HOLD_MS - 1)], ['a', 'b']);
  assert.deepEqual([...heldSessions(memory, new Set(['a']), HOLD_MS, 'b')], ['a', 'b']);
  assert.deepEqual([...heldSessions(memory, new Set(['a']), HOLD_MS * 2)], ['a']);
  assert.deepEqual([...heldSessions(memory, new Set(['a']), HOLD_MS * 2, 'never shown')], ['a']);
});

test('threads without a shown session leave, with the people seen only there', () => {
  const links = [
    { from: 's1', to: 't1', session: true }, { from: 's2', to: 't1', session: true },
    { from: 's2', to: 't2', session: true },
    { from: 'guest', to: 't1', session: false }, { from: 'other', to: 't2', session: false },
  ];
  assert.deepEqual([...keptNodes(new Set(['s1']), links, ['me'])].sort(), ['guest', 'me', 's1', 't1']);
  assert.deepEqual([...keptNodes(new Set(), links, ['me'])], ['me']);
});

test('a fade never overshoots, and is instant without duration', () => {
  assert.equal(fadeStep(1, 0, 300, 600), 0.5);
  assert.equal(fadeStep(0.9, 1, 300, 600), 1);
  assert.equal(fadeStep(1, 0, 16, 0), 0);
});

test('a place is found in its team quarter, whatever the turn of its angles', () => {
  const q = { aStart: -0.5, aEnd: 0.5, rIn: 10, rOut: 20 };
  assert.ok(inWedge({ x: 15, z: 0 }, q));
  assert.ok(inWedge({ x: 15, z: 0 }, { ...q, aStart: Math.PI * 2 - 0.5, aEnd: Math.PI * 2 + 0.5 }));
  assert.ok(!inWedge({ x: -15, z: 0 }, q));
  assert.ok(!inWedge({ x: 25, z: 0 }, q));
  assert.ok(inDisc({ x: 1, z: 1 }, { x: 0, z: 0, r: 2 }));
  assert.ok(!inDisc({ x: 3, z: 0 }, { x: 0, z: 0, r: 2 }));
});
