// The islands around the human: the disc stays, its islands in an order (neighbors share
// threads), so that the lines human -> thread -> session cross less on screen from the default
// camera. The crossings are counted on the real layout (`countCrossings`), before (the disc
// around the human, `around: 'disc'`) and after (`layoutG5`), over a few typical windows.
//
// COMMAND (from the repository root):
//   node --test tests/front/network-g5-around.test.mjs

import test from 'node:test';
import assert from 'node:assert/strict';
import { G5, countCrossings, layoutG5, layoutG5Once } from '../../web/js/network-g5-pure.js';
import { CONFIGS, scene } from './helpers-g5-scenes.mjs';

const SEEDS = [0, 100, 200];
const windows = [];
for (const [name, c] of Object.entries(CONFIGS)) for (const d of SEEDS) windows.push({ name, seed: c.seed + d, entry: scene({ ...c, seed: c.seed + d }) });

const before = windows.map((w) => countCrossings(w.entry, layoutG5(w.entry, { around: 'disc' })));
const after = windows.map((w) => countCrossings(w.entry, layoutG5(w.entry)));

test('the lines cross less than around the disc: never more, and well fewer in all', () => {
  windows.forEach((w, i) => assert.ok(after[i] <= before[i], `${w.name} (${w.seed}): ${after[i]} > ${before[i]}`));
  const sum = (xs) => xs.reduce((a, b) => a + b, 0);
  console.log(`# crossings, disc -> around: ${sum(before)} -> ${sum(after)}`);
  windows.forEach((w, i) => console.log(`#   ${w.name} (${w.seed}): ${before[i]} -> ${after[i]}`));
  assert.ok(sum(after) <= sum(before) * 0.8, `${sum(before)} -> ${sum(after)}`);
});

test('the islands stay a disc around the human, apart from one another', () => {
  for (const w of windows) {
    const d = layoutG5Once(w.entry, { around: 'best' });
    if (d.iles.length < 3) continue;
    for (let i = 0; i < d.iles.length; i++) for (let j = i + 1; j < d.iles.length; j++) {
      const a = d.iles[i], b = d.iles[j];
      assert.ok(Math.hypot(a.x - b.x, a.z - b.z) >= a.R + b.R + G5.ecartIles - 1e-6, `${w.name}: ${a.repo} touches ${b.repo}`);
    }
    const disc = layoutG5Once(w.entry, { around: 'disc' });
    const reach = (x) => Math.max(...x.iles.map((il) => Math.hypot(il.x, il.z) + il.R));
    assert.ok(reach(d) <= reach(disc) * 1.4 * 1.06 + 1e-6, `${w.name}: the crown spread`);
  }
});

test('islands that share threads are neighbors around the human', () => {
  // a chain a-b-c-d-e-f of repositories sharing a thread with the next one: in a ring, each
  // is next to the next one (the angular gap of a shared pair stays under a half turn)
  const sessions = [], fils = [];
  const names = ['a', 'b', 'c', 'd', 'e', 'f'];
  names.forEach((n) => { for (let k = 0; k < 2; k++) sessions.push({ id: `s:${n}${k}`, code: `${n}${k}`, repo: n, travaille: false, pct: 40 }); });
  names.forEach((n, i) => {
    if (i + 1 < names.length) fils.push({ id: `t:${i}`, msgs: 5, membres: [`s:${n}0`, `s:${names[i + 1]}1`], humain: false });
  });
  const e = { sessions, fils, humains: [{ id: 'h:p' }] };
  const d = layoutG5(e);
  const at = new Map(d.iles.map((il) => [il.repo, Math.atan2(il.x, il.z)]));
  const gap = (a, b) => { const g = Math.abs(at.get(a) - at.get(b)) % (2 * Math.PI); return Math.min(g, 2 * Math.PI - g); };
  const shared = names.slice(1).map((n, i) => gap(names[i], n));
  const others = [gap('a', 'd'), gap('b', 'e'), gap('c', 'f')];
  assert.ok(Math.max(...shared) < Math.PI, 'shared pairs are not opposite');
  assert.ok(shared.reduce((x, y) => x + y, 0) / shared.length < others.reduce((x, y) => x + y, 0) / others.length);
});

test('an island lent to a team still straddles the circle', () => {
  const e = scene({ seed: 7, repos: 6, shared: 4 });
  e.sharing = { teams: [{ id: 3, name: 'Team', peers: [] }], standalonePeers: [], organization: null };
  e.sessions[0].liaisonTeams = [3];
  const d = layoutG5Once(e, { around: 'best' });
  assert.equal(d.iles.length, 6);
  assert.ok(d.iles.every((il) => Number.isFinite(il.x) && Number.isFinite(il.z)));
});

test('a window with a memory is laid out once, as before: the islands stay where they were', () => {
  const w = windows[1], first = layoutG5(w.entry, { now: 1000 });
  const again = layoutG5(w.entry, { memoire: first.memoire, now: 2000 });
  const once = layoutG5Once(w.entry, { memoire: first.memoire, now: 2000 });
  assert.deepEqual(again.iles, once.iles);
  for (const il of first.iles) {
    const b = again.iles.find((x) => x.repo === il.repo);
    assert.equal(b.x, il.x); assert.equal(b.z, il.z);
  }
});

test('one repository: nothing to arrange, one run', () => {
  const e = scene({ seed: 4, repos: 1 });
  assert.deepEqual(layoutG5(e).iles, layoutG5Once(e, {}).iles);
});
