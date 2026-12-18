// Pure unit tests for the lines of code gateway guests in the 3D Network view (agora#18):
// a guest writing in its thread gets the same line as an agent — width, full or dotted,
// halo, distance — by the activity of the thread; only a human's own line stays thin.
// `threadLineKind` and `g5LinkWidth` of network-pure.js, and the wiring of the scene.
//
// COMMAND (from the repository root):
//   node --test tests/front/reseau-guest-links.test.mjs

import assert from 'node:assert/strict';
import test from 'node:test';
import { readFileSync } from 'node:fs';
import { sceneSource } from './network-scene-source.mjs';
import { fileURLToPath } from 'node:url';

const STATIC = fileURLToPath(new URL('../../web/', import.meta.url));
const R = await import(STATIC + 'js/network-pure.js');
const SCENE = sceneSource();   // the scene and the modules cut out of it

const thread = { id: 't:1', fil: { id: 1 } };
const session = { id: 's:a', sess: { code: 'a' } };
const human = { id: 'h:me', humain: { handle: 'me@agora' } };
const guest = { id: 'h:g', humain: { handle: 'guest@box', invite: true }, invite: true };

test('threadLineKind: a guest line is an agent line; only a human keeps the human line', () => {
  assert.equal(R.threadLineKind(session, thread), 'agent');
  assert.equal(R.threadLineKind(thread, session), 'agent', 'either end');
  assert.equal(R.threadLineKind(guest, thread), 'agent', 'the guest writes like an agent');
  assert.equal(R.threadLineKind(human, thread), 'human');
  assert.equal(R.threadLineKind(thread, thread), null, 'thread to thread: not a participant line');
  assert.equal(R.threadLineKind(session, human), null, 'no thread end');
  assert.equal(R.threadLineKind('s:a', 't:1'), null, 'ids before the library resolves them');
});

test('g5LinkWidth: the agents rule, by the liveliness of the thread', () => {
  const W = (o) => R.g5LinkWidth({ kind: 'agent', active: false, working: false, hovered: false, ...o });
  assert.equal(W({ active: true }), 1.0);
  assert.equal(W({ active: true, working: true }), 1.5);
  assert.equal(W({}), 0.9, 'at rest');
  assert.equal(W({ active: true, hovered: true }), 1.5, 'hovered: +0.5');
  assert.equal(R.g5LinkWidth({ kind: 'human', active: true, hovered: true }), 0,
    'the human line stays the thin one');
});

test('g5LinkOpacity: at rest a line steps back, it never vanishes', () => {
  for (const kind of ['human', 'agent']) for (const dark of [true, false]) for (const member of [true, false]) {
    const [on, pause, off] = ['actif', 'pause', 'eteint'].map((state) => R.g5LinkOpacity({ kind, state, member, dark }));
    assert.ok(off >= 0.3, `${kind} ${dark} ${member}: ${off}`);
    assert.ok(on > pause && pause >= off, `${kind} ${dark} ${member}: ${on} ${pause} ${off}`);
  }
});

test('dashedIndex: only a member who never wrote is cut into dashes', () => {
  assert.deepEqual(R.dashedIndex([0, 1, 2, 3, 4, 5, 6, 7, 8, 9], 2, 2, 1), [0, 1, 2, 3, 6, 7, 8, 9]);
  assert.match(SCENE, /if \(l\.membre\) tube\.setIndex\(dashedIndex\(/);
  assert.match(SCENE, /renderTarget1\.samples = compose\.renderTarget2\.samples = 4/, 'a full line stays full');
});

test('the scene reads both helpers; no guest-specific weaker line is left', () => {
  assert.match(SCENE, /return threadLineKind\(l\.source, l\.target\) === 'human';/);
  assert.match(SCENE, /return threadLineKind\(l\.source, l\.target\) === 'agent';/);
  assert.match(SCENE, /return g5LinkWidth\(\{\s*\n\s*kind: threadLineKind\(l\.source, l\.target\),/);
  assert.ok(!/invite \? 0\.7 \* DA\.trait/.test(SCENE), 'the fixed 0.7 guest width is gone');
  assert.ok(!/H\.invite \? \(!openGuest\(H\)/.test(SCENE), 'the amber guest opacity is gone');
  assert.ok(!/guestArc/.test(SCENE), 'no dashed arc for guests in the vaulted rendering');
});
