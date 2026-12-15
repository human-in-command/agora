import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { HOLD_MS, fadeStep, filterCounts, heldSessions, inDisc, inWedge, isLinkVisible, keptForState, keptNodes,
  pressFilter, scheduledThreads, seatedCodes } from '../../web/js/network-filter-pure.js';

test('two filters add up, pressing again removes one, All empties the choice', () => {
  let on = pressFilter(new Set(), 'working');
  on = pressFilter(on, 'job');
  assert.deepEqual([...on], ['working', 'job']);
  assert.deepEqual([...pressFilter(on, 'working')], ['job']);
  assert.equal(pressFilter(on, null).size, 0);
});

test('each button carries its number', () => {
  assert.deepEqual(filterCounts([['working', 'scheduled'], [], ['job'], ['working']]),
    { all: 4, working: 2, job: 1, scheduled: 1, hibernated: 0 });
  assert.deepEqual(filterCounts([['hibernated'], ['hibernated'], []]),
    { all: 3, working: 0, job: 0, scheduled: 0, hibernated: 2 });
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

test('a session is scheduled when it sits in an open thread with a wake-up set', () => {
  const next_wakeup = { at: '2030-01-01T09:00:00Z' };
  const threads = scheduledThreads([
    { id: 1, state: 'open', next_wakeup, sessions: [{ code: 'a' }, { code: 'left', member: false }], members: ['mute'] },
    { id: 2, state: 'open', next_wakeup: null, sessions: [{ code: 'b' }] },
    { id: 3, state: 'closed', next_wakeup, sessions: [{ code: 'c' }] },
  ]);
  assert.deepEqual(threads.map((t) => t.id), [1]);
  assert.deepEqual([...seatedCodes(threads)], ['a', 'mute']);
  assert.deepEqual(scheduledThreads(undefined), []);
});

test('a session shown for a wake-up only brings the threads that have one', () => {
  const links = [
    { from: 's1', to: 'armed', session: true }, { from: 's1', to: 'plain', session: true },
    { from: 's2', to: 'armed', session: true }, { from: 's2', to: 'work', session: true },
    { from: 'guest', to: 'plain', session: false },
  ];
  const armed = new Set(['armed']);
  assert.deepEqual([...keptNodes(new Set(), links, [], new Set(['s1']), armed)].sort(), ['armed', 's1']);
  // two filters: the union of what each shows
  assert.deepEqual([...keptNodes(new Set(['s2']), links, [], new Set(['s1']), armed)].sort(), ['armed', 's1', 's2', 'work']);
});

test('working and scheduled: kept for its work only when Working is chosen', () => {
  assert.ok(!keptForState(['working', 'scheduled'], new Set(['scheduled'])));
  assert.ok(keptForState(['working', 'scheduled'], new Set(['working', 'scheduled'])));
});

test('a hibernated session is kept when the Hibernated filter is chosen', () => {
  assert.ok(keptForState(['hibernated'], new Set(['hibernated'])));
  assert.ok(!keptForState(['hibernated'], new Set(['working'])));
  assert.ok(!keptForState(['scheduled'], new Set(['hibernated'])));
});

test('a link stays drawn only when both of its ends are kept', () => {
  const l = { from: 's1', to: 't1' };
  assert.equal(isLinkVisible(l, null), true, 'without a filter, everything is drawn');
  assert.equal(isLinkVisible(l, new Set(['s1', 't1'])), true);
  assert.equal(isLinkVisible(l, new Set(['s1'])), false, 'a link to a hidden node leaves');
  assert.equal(isLinkVisible(l, new Set()), false);
});

test('the scene and the monitor keep hibernated sessions out of the wrong buckets', () => {
  const scene = readFileSync(new URL('../../web/js/network-scene.js', import.meta.url), 'utf8');
  assert.match(scene, /linkShown\(l\) \* \(linked \? 1 : 0\.08\)/,
    'updateBeams must fade the beams of hidden links with linkShown');
  const monitor = readFileSync(new URL('../../web/js/network-monitor.js', import.meta.url), 'utf8');
  assert.match(monitor, /!isHibernatedSession\(s\) && sessionState\(s\) === 'injoignable'/,
    'the unreachable monitor must exclude hibernated sessions');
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
