// organic decay of islands (network-g5-pure.js): calm delay, threshold, glide, emptied
// islands and the tightening of the crown. Pure: the clock is a parameter.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { G5, DECAY, layoutG5 } from '../../sentinel_agora/v2/static/js/network-g5-pure.js';

const T0 = 1_000_000;
const repoSessions = (repo, n) => Array.from({ length: n }, (_, i) => ({
  id: `s:${repo}#${String(i).padStart(2, '0')}`, code: `${repo}${i}`, repo, travaille: false, pct: 10 + (i * 7) % 45,
}));
const AGORA = repoSessions('agora', 20);
const OTHERS = [...repoSessions('nexus', 5), ...repoSessions('cards', 1), ...repoSessions('control', 2),
  ...repoSessions('matrix', 4)];
const scene = (sessions) => ({ sessions, fils: [], humains: [{ id: 'h:ada' }] });

const lay = (sessions, memoire, now) => layoutG5(scene(sessions), { format: 16 / 9, memoire, now });
const island = (d, repo) => d.iles.find((x) => x.repo === repo);
const discs = (d) => d.iles.map((x) => [x.repo, x.x, x.z, x.R]).sort((a, b) => a[0].localeCompare(b[0]));
const places = (d, sessions) => sessions.map((s) => { const p = d.sessions.get(s.id); return [p.x, p.z]; });

/** The full scene, then `left` only, then whatever follows the calm delay and the glide. */
function leave(left) {
  const full = lay([...AGORA, ...OTHERS], null, T0);
  const gone = lay(left, full.memoire, T0 + 1000);
  const calm = T0 + 1000 + DECAY.calmMs;
  const start = lay(left, gone.memoire, calm);
  const half = lay(left, start.memoire, calm + DECAY.glideMs / 2);
  const end = lay(left, half.memoire, calm + DECAY.glideMs);
  return { full, gone, calm, start, half, end };
}

const SURVIVORS = [AGORA[3], AGORA[11], AGORA[18]];

test('nothing moves nor shrinks before the calm delay', () => {
  const left = [...SURVIVORS, ...OTHERS];
  const { full, gone, calm } = leave(left);
  assert.deepEqual(places(gone, left), places(full, left));
  assert.equal(island(gone, 'agora').R, island(full, 'agora').R);
  assert.deepEqual(gone.decay, { gliding: false, next: calm });
  const late = lay(left, gone.memoire, calm - 1);
  assert.deepEqual(places(late, left), places(full, left));
});

test('after the calm delay the survivors close up over the glide and the disc follows', () => {
  const left = [...SURVIVORS, ...OTHERS];
  const { gone, start, half, end } = leave(left);
  assert.equal(start.decay.gliding, true);
  assert.deepEqual(places(start, left), places(gone, left), 'the glide starts where things are');
  const radius = (d) => island(d, 'agora').R;
  assert.ok(radius(half) < radius(start) && radius(half) > radius(end));
  assert.ok(radius(end) <= radius(start) / DECAY.slack, `${radius(start)} -> ${radius(end)}`);
  assert.deepEqual(end.decay, { gliding: false, next: null }, 'then the scene is at rest');
  const again = lay(left, end.memoire, T0 + 10 * DECAY.calmMs);
  assert.deepEqual(places(again, left), places(end, left));
});

test('the survivors keep their arrangement and never crowd each other', () => {
  const left = [...SURVIVORS, ...OTHERS];
  const { full, end } = leave(left);
  const local = (d, s) => { const m = d.memoire.sessions.get(s.id); return [m.lx, m.lz]; };
  for (let i = 0; i < SURVIVORS.length; i++) {
    for (let j = i + 1; j < SURVIVORS.length; j++) {
      const a0 = local(full, SURVIVORS[i]), b0 = local(full, SURVIVORS[j]);
      const a1 = local(end, SURVIVORS[i]), b1 = local(end, SURVIVORS[j]);
      // the direction from one survivor to another turns by less than a quarter
      assert.ok((b0[0] - a0[0]) * (b1[0] - a1[0]) + (b0[1] - a0[1]) * (b1[1] - a1[1]) > 0);
      assert.ok(Math.hypot(b1[0] - a1[0], b1[1] - a1[1]) >= G5.rayonColonne * 2 + 10);
    }
  }
});

test('a handoff moves nothing, even once calm', () => {
  const full = lay([...AGORA, ...OTHERS], null, T0);
  const heir = { ...AGORA[5], id: 's:agora#heir', code: 'heir', relais: [AGORA[5].code] };
  const after = [...AGORA.filter((s) => s !== AGORA[5]), heir, ...OTHERS];
  let d = lay(after, full.memoire, T0 + 1000);
  d = lay(after, d.memoire, T0 + 10 * DECAY.calmMs);
  assert.deepEqual(d.decay, { gliding: false, next: null });
  assert.deepEqual(d.sessions.get(heir.id), full.sessions.get(AGORA[5].id));
  assert.deepEqual(discs(d), discs(full));
});

test('a lone departure moves nothing, even once calm', () => {
  const left = [...AGORA.slice(1), ...OTHERS];
  const { full, end } = leave(left);
  assert.deepEqual(places(end, left), places(full, left));
  assert.deepEqual(discs(end), discs(full));
});

test('an arrival during the glide stops it where it is; it resumes once calm', () => {
  const left = [...SURVIVORS, ...OTHERS];
  const { calm, half } = leave(left);
  const arrived = [...left, { id: 's:agora#new', code: 'new', repo: 'agora', pct: 3 }];
  const t = calm + DECAY.glideMs / 2 + 500;
  const stopped = lay(arrived, half.memoire, t);
  assert.equal(stopped.decay.gliding, false);
  assert.deepEqual(places(stopped, SURVIVORS), places(half, SURVIVORS));
  assert.equal(stopped.decay.next, t + DECAY.calmMs);
  assert.equal(lay(arrived, stopped.memoire, t + DECAY.calmMs).decay.gliding, true);
});

test('an emptied island stays pale, then fades out and leaves the crown', () => {
  const left = [...AGORA, ...OTHERS.filter((s) => s.repo !== 'control')];
  const { full, gone, half, end } = leave(left);
  const ghost = island(gone, 'control');
  assert.equal(ghost.n, 0);
  assert.equal(ghost.fade, DECAY.ghostFade);
  assert.deepEqual([ghost.x, ghost.z, ghost.R], [island(full, 'control').x, island(full, 'control').z, island(full, 'control').R]);
  const fading = island(half, 'control').fade;
  assert.ok(fading > 0 && fading < DECAY.ghostFade);
  assert.equal(island(end, 'control'), undefined);
  assert.equal(end.memoire.iles.has('control'), false);
});

test('a repository coming back finds its pale island where it was', () => {
  const left = [...AGORA, ...OTHERS.filter((s) => s.repo !== 'control')];
  const { full, gone } = leave(left);
  const back = lay([...AGORA, ...OTHERS], gone.memoire, T0 + 2000);
  assert.deepEqual([island(back, 'control').x, island(back, 'control').z], [island(full, 'control').x, island(full, 'control').z]);
  assert.equal(island(back, 'control').fade, undefined);
});

test('the crown tightens towards the center without any two islands touching', () => {
  const left = [...SURVIVORS, ...OTHERS.filter((s) => s.repo !== 'control')];
  const { gone, end } = leave(left);
  const reach = (d) => d.iles.filter((x) => x.n).reduce((a, x) => a + Math.hypot(x.x, x.z), 0);
  assert.ok(reach(end) < reach(gone), `${reach(gone)} -> ${reach(end)}`);
  for (const a of end.iles) {
    assert.ok(Math.hypot(a.x, a.z) - a.R >= G5.coeur - 1e-6, `${a.repo} off the center`);
    for (const b of end.iles) {
      if (a !== b) assert.ok(Math.hypot(a.x - b.x, a.z - b.z) >= a.R + b.R + G5.ecartIles - 1e-6, `${a.repo} / ${b.repo}`);
    }
  }
});

test('without a clock nothing decays: no pale island, no wake-up', () => {
  const full = lay([...AGORA, ...OTHERS]);
  const d = lay([...AGORA], full.memoire);
  assert.deepEqual(d.iles.map((x) => x.repo), ['agora']);
  assert.deepEqual(d.decay, { gliding: false, next: null });
});

test('without a glide duration (reduced motion) the decay is applied at once', () => {
  const left = [...SURVIVORS, ...OTHERS];
  const { gone, calm, end } = leave(left);
  const d = layoutG5(scene(left), { format: 16 / 9, memoire: gone.memoire, now: calm, glideMs: 0 });
  assert.equal(d.decay.gliding, false);
  assert.equal(island(d, 'agora').R, island(end, 'agora').R);
});
