// Pure unit tests for the Work / Personal context filter on the Network scene
// (`contextFilterWindow` of network-pure.js): what leaves (sessions and threads of a
// project tagged for the other side only), what always stays (untagged, both sides, a
// thread awaiting the human or holding their wake-up, the sessions taking part in it, a
// blocked session), and the wiring of the scene and of the view. Neither DOM nor server.
//
// COMMAND (from the repository root):
//   node --test tests/front/reseau-context-filter.test.mjs

import assert from 'node:assert/strict';
import test from 'node:test';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

const STATIC = fileURLToPath(new URL('../../web/', import.meta.url));
const R = await import(STATIC + 'js/network-pure.js');
const C = await import(STATIC + 'js/context-filter-pure.js');
const SCENE = readFileSync(STATIC + 'js/network-scene.js', 'utf8');
const VIEW = readFileSync(STATIC + 'js/network.js', 'utf8');

const S = (code, tags, extra = {}) => ({ code, context_tags: tags, ...extra });
const T = (id, tags, extra = {}) => ({ id, context_tags: tags, sessions: [], ...extra });

const sessions = [
  S('w1', ['work']), S('p1', ['personal']), S('b1', ['personal', 'work']), S('u1', []),
  S('p2', ['personal'], { delivery_blocked: 'no deliverer' }), S('p3', ['personal']),
];
const threads = [
  T(1, ['work']), T(2, ['personal']), T(3, []),
  T(4, ['personal'], { awaits_me: true, sessions: [{ code: 'p3', messages: 2 }] }),
  T(5, ['personal'], { my_wakeup: true }),
];

test('Pro + Perso: everything stays, nothing counted hidden', () => {
  const r = R.contextFilterWindow(sessions, threads, C.filterForMode('both'));
  assert.equal(r.sessions, sessions);
  assert.equal(r.threads, threads);
  assert.deepEqual(r.hidden, { sessions: 0, threads: 0 });
});

test('Pro: personal-only projects leave with their sessions and threads', () => {
  const r = R.contextFilterWindow(sessions, threads, C.filterForMode('work'));
  assert.deepEqual(r.sessions.map((s) => s.code), ['w1', 'b1', 'u1', 'p2', 'p3'],
    'p1 leaves; untagged and both-sides stay; blocked p2 and p3 (awaited thread) stay');
  assert.deepEqual(r.threads.map((t) => t.id), [1, 3, 4, 5],
    'thread 2 leaves; untagged 3, awaited 4 and the human wake-up 5 stay');
  assert.deepEqual(r.hidden, { sessions: 1, threads: 1 });
});

test('Perso: work-only projects leave', () => {
  const r = R.contextFilterWindow(sessions, threads, C.filterForMode('personal'));
  assert.deepEqual(r.sessions.map((s) => s.code), ['p1', 'b1', 'u1', 'p2', 'p3']);
  assert.deepEqual(r.threads.map((t) => t.id), [2, 3, 4, 5]);
  assert.deepEqual(r.hidden, { sessions: 1, threads: 1 });
});

test('missing lists and fields never throw; a missing tag list counts as untagged', () => {
  assert.deepEqual(R.contextFilterWindow(undefined, null, C.filterForMode('work')),
    { sessions: [], threads: [], hidden: { sessions: 0, threads: 0 } });
  const r = R.contextFilterWindow([{ code: 'x' }], [{ id: 9 }], C.filterForMode('work'));
  assert.equal(r.sessions.length, 1);
  assert.equal(r.threads.length, 1);
});

test('the scene filters before the layers, from the stored header filter', () => {
  assert.match(SCENE, /const ctx = contextFilterWindow\(rawSessions, rawThreads, loadFilter\(globalThis\.localStorage\)\);/);
  assert.match(SCENE, /const sessions = ctx\.sessions\.filter\(/);
  assert.match(SCENE, /const threadList = ctx\.threads\.filter\(/);
});

test('a filter change replays the last read in place (no scene rebuild)', () => {
  assert.match(VIEW, /addEventListener\('agora:context-filter', \(\) => \{\s*\n\s*if \(dataClean && current === 'reseau' && !PHONE\.matches\) updateGraph\(dataClean\.ov\);/);
});
