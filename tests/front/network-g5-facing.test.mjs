// The islands facing the human: a fan opens in front of the human instead of a disc around
// them, so that the lines human -> thread -> session cross less on screen from the default
// camera. The crossings are counted on the real layout (`countCrossings`), before (the disc
// around the human, `facing: 'disc'`) and after (`layoutG5`), over a few typical windows.
//
// COMMAND (from the repository root):
//   node --test tests/front/network-g5-facing.test.mjs

import test from 'node:test';
import assert from 'node:assert/strict';
import { G5, countCrossings, layoutG5, layoutG5Once } from '../../web/js/network-g5-pure.js';
import { CONFIGS, scene } from './helpers-g5-scenes.mjs';

const SEEDS = [0, 100, 200];
const windows = [];
for (const [name, c] of Object.entries(CONFIGS)) for (const d of SEEDS) windows.push({ name, seed: c.seed + d, entry: scene({ ...c, seed: c.seed + d }) });

const before = windows.map((w) => countCrossings(w.entry, layoutG5(w.entry, { facing: 'disc' })));
const after = windows.map((w) => countCrossings(w.entry, layoutG5(w.entry)));

test('the lines cross less than around the disc: never more, and well fewer in all', () => {
  windows.forEach((w, i) => assert.ok(after[i] <= before[i], `${w.name} (${w.seed}): ${after[i]} > ${before[i]}`));
  const sum = (xs) => xs.reduce((a, b) => a + b, 0);
  console.log(`# crossings, disc -> facing: ${sum(before)} -> ${sum(after)}`);
  windows.forEach((w, i) => console.log(`#   ${w.name} (${w.seed}): ${before[i]} -> ${after[i]}`));
  assert.ok(sum(after) <= sum(before) * 0.75, `${sum(before)} -> ${sum(after)}`);
});

test('a fan keeps every island in front of the human, apart from its neighbors', () => {
  let fans = 0;
  for (const w of windows) {
    const d = layoutG5Once(w.entry, { facing: 'best' });
    if (d.iles.length < 2) continue;
    if (d.iles.every((il) => il.z >= -1e-6)) fans++;
    for (let i = 0; i < d.iles.length; i++) for (let j = i + 1; j < d.iles.length; j++) {
      const a = d.iles[i], b = d.iles[j];
      assert.ok(Math.hypot(a.x - b.x, a.z - b.z) >= a.R + b.R + G5.ecartIles - 1e-6, `${w.name}: ${a.repo} touches ${b.repo}`);
    }
  }
  assert.ok(fans >= windows.length - 2, `only ${fans} fans out of ${windows.length}`);
});

test('an island lent to a team straddles the circle, the others still face the human', () => {
  const e = scene({ seed: 7, repos: 6, shared: 4 });
  e.sharing = { teams: [{ id: 3, name: 'Team', peers: [] }], standalonePeers: [], organization: null };
  e.sessions[0].liaisonTeams = [3];
  const d = layoutG5Once(e, { facing: 'best' });
  const lent = d.iles.find((il) => il.repo === e.sessions[0].repo);
  const others = d.iles.filter((il) => il !== lent);
  assert.ok(others.length >= 2 && others.every((il) => il.z >= -1e-6));
  assert.ok(Math.hypot(lent.x, lent.z) > 0);
});

test('a thread proper to one island stays above that island after the separation', () => {
  for (const w of windows) {
    const d = layoutG5(w.entry);
    const island = new Map(d.iles.map((il) => [il.repo, il]));
    const repoOf = new Map(w.entry.sessions.map((s) => [s.id, s.repo]));
    for (const f of w.entry.fils) {
      const repos = new Set(f.membres.map((id) => repoOf.get(id)));
      if (repos.size !== 1) continue;
      const il = island.get([...repos][0]), p = d.fils.get(f.id);
      assert.ok(Math.hypot(p.x - il.x, p.z - il.z) <= il.R + 1e-6, `${w.name}: ${f.id} left ${il.repo}`);
    }
  }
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
