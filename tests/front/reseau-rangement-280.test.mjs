// within an island, the arrangement of sessions also counts external threads (to the
// human, to another island) — network-g5-pure.js.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { layoutG5 } from '../../web/js/network-g5-pure.js';

// an island of four identical sessions ("d" the last of the received order), a
// neighbor with one session, a third with two
function donnees() {
  const sessions = ['a', 'b', 'c', 'd'].map((id) => ({ id, repo: 'gros', pct: 40 }));
  sessions.push({ id: 'x', repo: 'voisin', pct: 40 }, { id: 'y1', repo: 'autre', pct: 40 }, { id: 'y2', repo: 'autre', pct: 40 });
  return { sessions, fils: [], humains: [{ id: 'h' }] };
}

// is the session at the left edge, at the right edge of its island?
function cote(d, repo, id) {
  const il = d.iles.find((i) => i.repo === repo);
  const xs = il.membres.map((m) => d.sessions.get(m).x), x = d.sessions.get(id).x;
  return { il, gauche: x === Math.min(...xs), droite: x === Math.max(...xs) };
}

test('une session prend le côté de son île qui regarde l’autre île de son fil', () => {
  // whichever session is linked, it goes to the edge facing the neighbor
  for (const s of ['a', 'b', 'c', 'd']) {
    const D = donnees();
    D.sessions = D.sessions.filter((x) => x.repo !== 'autre');   // two islands: side by side
    D.fils.push({ id: 'pont', msgs: 4, membres: [s, 'x'] });
    const d = layoutG5(D);
    const { il, gauche, droite } = cote(d, 'gros', s), voisin = d.iles.find((i) => i.repo === 'voisin');
    assert.ok(Math.abs(voisin.x - il.x) > il.R, 'la voisine est franchement d’un côté');
    assert.ok(voisin.x > il.x ? droite : gauche, `${s} : voisin en ${voisin.x}, gros en ${il.x}`);
  }
});

test('une session d’un fil avec l’humain prend le côté qui regarde le centre', () => {
  const D = donnees();
  // the most populated is at the back, in the middle: the "autre" island is looked at,
  // on one side; "y2" is the last of its received order
  D.fils.push({ id: 'avec-clara', msgs: 4, membres: ['y2'], humain: true });
  const { il, gauche, droite } = cote(layoutG5(D), 'autre', 'y2');
  assert.ok(Math.abs(il.x) > il.R, `autre en ${il.x}`);
  assert.ok(il.x > 0 ? gauche : droite, `autre en ${il.x}`);
});

test('les places d’une île, les îles et leur ordre ne changent pas', () => {
  const D = donnees();
  const sans = layoutG5(D);
  // (a thread between two islands makes them neighbors, `ordreIles`: here, threads that
  // do not touch it, but that arrange the sessions)
  D.fils.push({ id: 'p1', msgs: 4, membres: ['a', 'd'] }, { id: 'h1', msgs: 2, membres: ['b'], humain: true });
  const avec = layoutG5(D);
  assert.notDeepEqual([...avec.sessions], [...sans.sessions]);
  assert.deepEqual(avec.iles.map((il) => [il.repo, il.x, il.z, il.R]), sans.iles.map((il) => [il.repo, il.x, il.z, il.R]));
  const places = (d) => [...d.sessions.values()].map((p) => [p.x, p.z]).sort((p, q) => p[0] - q[0] || p[1] - q[1]);
  assert.deepEqual(places(avec), places(sans));
});

test('un fil qui gagne des messages ne réarrange rien ; mêmes données, même rangement', () => {
  const D = donnees();
  D.fils.push({ id: 'pont', msgs: 4, membres: ['a', 'x'] }, { id: 'p2', msgs: 3, membres: ['b', 'c'] },
    { id: 'h1', msgs: 2, membres: ['c', 'd'], humain: true });
  const un = layoutG5(D);
  assert.deepEqual([...layoutG5(D).sessions], [...un.sessions]);
  D.fils.find((f) => f.id === 'pont').msgs = 900;
  assert.deepEqual([...layoutG5(D).sessions], [...un.sessions]);
});
