// the G5 layout of the Network view (network-g5-pure.js).
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { G5, withSomeoneElse, layoutG5, columnHeight, islandOrder, columnHead } from '../../sentinel_agora/v2/static/js/network-g5-pure.js';

// 9 repositories, 26 sessions, threads of one repository and of two
function donnees() {
  const sessions = [], fils = [];
  const repos = ['agora', 'nexus', 'lien', 'banque', 'assistant', 'trading', 'media', 'modeles', 'forge'];
  repos.forEach((r, i) => {
    for (let k = 0; k <= i % 4; k++) sessions.push({ id: `${r}-${k}`, repo: r, travaille: k === 0 && i % 2 === 0, pct: (i * 17 + k * 23) % 90 });
  });
  sessions.push({ id: 'seule', repo: null, pct: null });
  repos.forEach((r, i) => fils.push({ id: `t-${r}`, msgs: 3 + i, membres: [`${r}-0`], humain: i % 3 === 0 }));
  fils.push({ id: 't-pont', msgs: 40, membres: ['agora-0', 'forge-0'], humain: true });
  fils.push({ id: 't-humain', msgs: 2, membres: [], humain: true });
  return { sessions, fils, humains: [{ id: 'h' }] };
}

test('les îles ne se recouvrent jamais, à tout format', () => {
  for (const format of [null, 1.2, 2.2, 3.5]) {
    const { iles } = layoutG5(donnees(), { format });
    for (let i = 0; i < iles.length; i++) for (let j = i + 1; j < iles.length; j++) {
      const a = iles[i], b = iles[j];
      assert.ok(Math.hypot(a.x - b.x, a.z - b.z) >= a.R + b.R - 1e-6, `${a.repo} / ${b.repo} (format ${format})`);
    }
  }
});

test('chaque session est sur son île, sa hauteur dit son contexte', () => {
  const D = donnees(), d = layoutG5(D);
  const ile = new Map(d.iles.map((il) => [il.repo, il]));
  for (const s of D.sessions) {
    const p = d.sessions.get(s.id), il = ile.get(s.repo || '(sans dépôt)');
    assert.ok(Math.hypot(p.x - il.x, p.z - il.z) < il.R, s.id);
    assert.equal(p.h, columnHeight(s.pct));
  }
  assert.ok(d.sessions.get('agora-0').h < d.sessions.get('nexus-0').h);   // 0 % < 17 %
});

test('l’humain au centre de la couronne, au niveau des invités ; aucune île sur le cœur', () => {
  const d = layoutG5(donnees(), { format: 16 / 9 });
  for (const f of d.fils.values()) assert.ok(Object.values(d.etages).includes(f.y));
  const h = d.humains.get('h');
  assert.deepEqual([h.x, h.z], [0, 0]);
  assert.equal(h.y, d.etages.humain + G5.dessusInvite);   // a thread with guests: at the level of the guests, above the floor of its threads
  for (const il of d.iles) assert.ok(Math.hypot(il.x, il.z) - il.R >= G5.coeur - 1e-6, il.repo);
  // the crown goes all around: islands in front, behind, left and right of the human
  assert.ok(d.iles.some((il) => il.z > 0) && d.iles.some((il) => il.z < 0));
  assert.ok(d.iles.some((il) => il.x > 0) && d.iles.some((il) => il.x < 0));
  // the most populated at the back, in the middle
  const prem = d.iles[0];
  assert.ok(prem.z < 0 && Math.abs(prem.x) < 1e-6, `${prem.repo} ${prem.x} ${prem.z}`);
  for (const f of d.fils.values()) assert.ok(Number.isFinite(f.x) && Number.isFinite(f.z));
});

test('vue de la caméra, une île de devant ne cache pas le pied d’une île du fond', () => {
  for (const format of [1.4, 16 / 9, 2.4]) {
    const D = donnees(), d = layoutG5(D, { format });
    const el = G5.elevation * Math.PI / 180;
    const haut = new Map();
    for (const s of D.sessions) {
      const repo = s.repo || '(sans dépôt)', t = columnHead(s.pct);
      haut.set(repo, Math.max(haut.get(repo) || 0, t.y + t.ts * 0.6));
    }
    for (const a of d.iles) for (const b of d.iles) {
      if (a === b || a.z <= b.z || Math.abs(a.x - b.x) >= (a.R + b.R) * 0.85) continue;
      // a in front of b, side by side on screen: the top of a stays under the foot of b
      const hautA = (a.z - a.R) * Math.sin(el) - haut.get(a.repo) * G5.masque * Math.cos(el);
      assert.ok(hautA >= (b.z + b.R) * Math.sin(el) - 1e-6, `${a.repo} cache ${b.repo} (format ${format})`);
    }
  }
});

test('la couronne suit la proportion du panneau', () => {
  const large = layoutG5(donnees(), { format: 3 }), etroit = layoutG5(donnees(), { format: 1.2 });
  const prop = (d) => {
    const xs = d.iles.flatMap((il) => [il.x - il.R, il.x + il.R]), zs = d.iles.flatMap((il) => [il.z - il.R, il.z + il.R]);
    return (Math.max(...xs) - Math.min(...xs)) / (Math.max(...zs) - Math.min(...zs));
  };
  assert.ok(prop(large) > prop(etroit), `${prop(large)} > ${prop(etroit)}`);
});

test('deux dépôts qui partagent un fil se suivent ; même entrée, même disposition', () => {
  const iles = ['a', 'b', 'c', 'd'].map((repo, i) => ({ repo, m: new Array(4 - i).fill(0) }));
  const partage = new Map([['a|d', 1], ['d|a', 1]]);
  assert.deepEqual(islandOrder(iles, partage).map((il) => il.repo), ['a', 'd', 'b', 'c']);
  const un = layoutG5(donnees(), { format: 2 }), deux = layoutG5(donnees(), { format: 2 });
  assert.deepEqual([...un.sessions], [...deux.sessions]);
  assert.deepEqual([...un.fils], [...deux.fils]);
});

test('une étiquette posée sur l’île d’un autre dépôt est repérée, pas sur la sienne', () => {
  const ellipses = [{ repo: 'nexus', cx: 524, cy: 418, rx: 101, ry: 44 }];
  const boite = { g: 406, d: 656, h2: 433, b: 454 };
  assert.equal(withSomeoneElse(boite, ellipses, 'sentinel-control'), true);
  assert.equal(withSomeoneElse(boite, ellipses, 'nexus'), false);
  assert.equal(withSomeoneElse({ g: 0, d: 100, h2: 0, b: 20 }, ellipses, 'lien'), false);
});

test('des fils sans session posés au même point s’écartent de la distance minimale, la scène garde son rayon', () => {
  const rayon = (d) => Math.max(...d.iles.map((il) => Math.hypot(il.x, il.z) + il.R),
    ...[...d.fils.values()].map((f) => Math.hypot(f.x, f.z) + f.r));
  const r0 = rayon(layoutG5(donnees()));
  for (const n of [2, 3]) {
    const D = donnees(), ids = [];
    for (let i = 0; i < n; i++) { ids.push(`t-seul-${i}`); D.fils.push({ id: `t-seul-${i}`, msgs: 1, membres: [], humain: true }); }
    const d = layoutG5(D), fs = ids.map((id) => d.fils.get(id));
    for (let i = 0; i < n; i++) for (let j = i + 1; j < n; j++) {
      const a = fs[i], b = fs[j], min = a.r + b.r + G5.ecartFils;
      const e = Math.hypot(a.x - b.x, a.z - b.z);
      assert.ok(e >= min - 1e-6, `${n} fils : ${e} < ${min}`);
    }
    // each has a neighbor at the minimal distance, no more
    for (let i = 0; i < n; i++) {
      const plusProche = Math.min(...fs.filter((_, j) => j !== i).map((b) => Math.hypot(fs[i].x - b.x, fs[i].z - b.z) / (fs[i].r + b.r + G5.ecartFils)));
      assert.ok(plusProche < 1 + 1e-3, `${n} fils : le plus proche à ${plusProche} fois la distance minimale`);
    }
    assert.ok(Math.abs(rayon(d) - r0) < 1e-6, `${n} fils : rayon ${rayon(d)} contre ${r0}`);
  }
});

// the crossings, on screen (the default camera, from +z), of the given
// session → thread lines
function croisements(d, liens) {
  const el = G5.elevation * Math.PI / 180;
  const ecran = (p) => ({ x: p.x, y: p.z * Math.sin(el) - p.y * Math.cos(el) });
  const segs = liens.map(([s, f]) => [ecran(d.sessions.get(s)), ecran(d.fils.get(f)), s, f]);
  const o = (a, b, c) => Math.sign((b.x - a.x) * (c.y - a.y) - (b.y - a.y) * (c.x - a.x));
  let n = 0;
  for (let i = 0; i < segs.length; i++) for (let j = i + 1; j < segs.length; j++) {
    const [p, q, s1, f1] = segs[i], [u, v, s2, f2] = segs[j];
    if (s1 === s2 || f1 === f2) continue;
    if (o(p, q, u) !== o(p, q, v) && o(u, v, p) !== o(u, v, q)) n++;
  }
  return n;
}

test('dans un dépôt, deux fils entrelacés ne croisent plus leurs traits', () => {
  // four identical sessions: before the fix, sorted by id, a and b fell on either side
  // of c and d, and the lines crossed
  const D = { sessions: ['a', 'b', 'c', 'd'].map((id) => ({ id, repo: 'r', pct: 40 })),
    fils: [{ id: 'f1', msgs: 3, membres: ['a', 'b'] }, { id: 'f2', msgs: 3, membres: ['c', 'd'] }], humains: [] };
  const d = layoutG5(D);
  assert.equal(croisements(d, [['a', 'f1'], ['b', 'f1'], ['c', 'f2'], ['d', 'f2']]), 0);
  // each thread above the center of its sessions
  for (const [f, ps] of [['f1', ['a', 'b']], ['f2', ['c', 'd']]]) {
    const cx = ps.reduce((x, s) => x + d.sessions.get(s).x, 0) / 2;
    assert.ok(Math.abs(d.fils.get(f).x - cx) < 1e-6, f);
  }
  // two threads that have the same sessions do not merge
  D.fils.push({ id: 'f3', msgs: 3, membres: ['b', 'a'] });
  const e = layoutG5(D), f1 = e.fils.get('f1'), f3 = e.fils.get('f3');
  assert.ok(Math.hypot(f1.x - f3.x, f1.z - f3.z) >= f1.r + f3.r + G5.ecartFils - 1e-6);
});

test('entre dépôts rien ne bouge — îles, centres, rayons et ordre d’avant', () => {
  const D = donnees();
  D.fils.push({ id: 't-b1', msgs: 5, membres: ['banque-0', 'banque-2'] }, { id: 't-b2', msgs: 9, membres: ['banque-1', 'banque-3'] });
  D.fils.push({ id: 't-m1', msgs: 5, membres: ['media-0', 'media-2'] });
  // recorded on `main` before the change (055600f9), same input, 16/9 format;
  // positions realigned afterwards (the bottom floor goes from 135 to 70: the framing,
  // which counts the height of the threads, tightens the islands); radii unchanged
  const avant = [['banque', 0, -436.0143, 121.2735], ['modeles', -380.5047, -265.4287, 124.4114],
    ['lien', -464.3388, 109.1693, 104.0874], ['media', -243.4234, 375.6826, 94.9255], ['nexus', 54.294, 433.2115, 76.8524],
    ['trading', 330.1457, 316.2736, 89.7425], ['(sans dépôt)', 464.3388, 109.1693, 46.0483], ['agora', 476.9884, -45.5759, 32],
    ['forge', 429.2246, -194.5486, 47.9419], ['assistant', 298.5678, -341.2284, 54.426]];
  // the former spacing (before islands of more than three sessions grew)
  const { iles } = layoutG5(D, { format: 16 / 9, airParSession: 0 });
  assert.deepEqual(iles.map((il) => il.repo), avant.map((a) => a[0]));
  iles.forEach((il, i) => {
    const [, x, z, R] = avant[i];
    assert.ok(Math.abs(il.x - x) < 1e-3 && Math.abs(il.z - z) < 1e-3 && Math.abs(il.R - R) < 1e-3, `${il.repo} ${il.x} ${il.z} ${il.R}`);
  });
});

test('un fil qui gagne des messages ne réarrange pas les sessions', () => {
  const D = donnees();
  D.fils.push({ id: 't-b1', msgs: 5, membres: ['banque-0', 'banque-2'] }, { id: 't-b2', msgs: 9, membres: ['banque-1', 'banque-3'] });
  const un = layoutG5(D);
  D.fils.find((f) => f.id === 't-b1').msgs = 500;
  assert.deepEqual([...layoutG5(D).sessions], [...un.sessions]);
});

// the guest at the height of the human, near their thread.
test('un invité gravite près de son fil, un étage au-dessus', async () => {
  const { setGuests } = await import('../../sentinel_agora/v2/static/js/network-g5-pure.js');
  const posF = new Map([['t:1', { x: 100, y: 120, z: 0, r: 6 }]]);
  const posH = new Map();
  setGuests([{ id: 'h:a', invite: true, fils: ['t:1'] }, { id: 'h:b', invite: true, fils: [] }], posF, posH, 1);
  const a = posH.get('h:a');
  assert.equal(a.y, 120 + G5.dessusInvite);
  assert.ok(a.x > 100 && Math.hypot(a.x - 100, a.z) < 30, `près du fil, vers l'extérieur : ${JSON.stringify(a)}`);
  assert.equal(posH.get('h:b').z, 0);   // without a thread: next to the humans, as before
});
