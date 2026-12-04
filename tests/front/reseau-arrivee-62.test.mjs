// when an element arrives in the Network view, only it moves — what moves, where the
// new one is born, the bounded speed, and the rebuild that distinguishes a period
// change.
import assert from 'node:assert/strict';

const R = await import(new URL('../../sentinel_agora/v2/static/js/network-pure.js', import.meta.url));

let n = 0, echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.log(`# ÉCHEC : ${nom}\n#   ${e.message.split('\n')[0]}`); }
}

// A thread t1 (at the center) and its two sessions a, b of the agora repository; a
// thread t2 on the right with session c; the human clara in t1.
const pose = (id, x, y, o = {}) => ({ id, x, y, z: 0, epingle: false, fil: false, depot: null, ...o });
const SCENE = [
  pose('t1', 0, 0, { fil: true }), pose('a', -40, 0, { depot: 'agora' }), pose('b', 0, 40, { depot: 'agora' }),
  pose('t2', 200, 0, { fil: true }), pose('c', 240, 0, { depot: 'nexus' }), pose('clara', 0, -40),
];
const LIENS = [{ a: 'a', b: 't1', cle: 't1|a' }, { a: 'b', b: 't1', cle: 't1|b' }, { a: 'c', b: 't2', cle: 't2|c' },
  { a: 'clara', b: 't1', cle: 't1|clara' }];
const CONNUS = new Set(SCENE.map((x) => x.id));
const LIENS_CONNUS = new Set(LIENS.map((l) => l.cle));
const neuf = (id, o = {}) => ({ id, x: undefined, y: undefined, z: undefined, epingle: false, fil: false, depot: null, ...o });
const dist = (p, q) => Math.hypot(p.x - q.x, p.y - q.y);

cas('rien de neuf (un rafraîchissement, un départ) : personne ne bouge, rien à semer', () => {
  const { mobiles, positions } = R.arrivalPlan(SCENE, LIENS, { connus: CONNUS, liensConnus: LIENS_CONNUS });
  assert.equal(mobiles.size, 0);
  assert.equal(positions.size, 0);
  // a departure: c and t2 are gone, the others stay pinned
  const reste = SCENE.filter((x) => x.id !== 'c' && x.id !== 't2');
  const d = R.arrivalPlan(reste, LIENS.slice(0, 2), { connus: CONNUS, liensConnus: LIENS_CONNUS });
  assert.equal(d.mobiles.size, 0);
});

cas('une session neuve dans t1 : elle seule bouge, semée près de t1 et pas au centre de la scène', () => {
  const noeuds = [...SCENE, neuf('d', { depot: 'agora' })];
  const liens = [...LIENS, { a: 'd', b: 't1', cle: 't1|d' }];
  const { mobiles, positions } = R.arrivalPlan(noeuds, liens, { connus: CONNUS, liensConnus: LIENS_CONNUS });
  assert.deepEqual([...mobiles], ['d']);
  const q = positions.get('d');
  assert.ok(Math.abs(dist(q, { x: 0, y: 0 }) - R.ARRIVAL.rayon) < 1e-9, 'à `rayon` de son fil');
  assert.equal(q.z, 0);
  assert.ok(!positions.has('a') && !positions.has('t1'), 'les posés ne sont pas resemés');
});

cas('le semis s’écarte du centre du graphe, du côté de ses voisins', () => {
  const noeuds = [...SCENE, neuf('e', { depot: 'nexus' })];
  const liens = [...LIENS, { a: 'e', b: 't2', cle: 't2|e' }];
  const q = R.arrivalPlan(noeuds, liens, { connus: CONNUS, liensConnus: LIENS_CONNUS }).positions.get('e');
  assert.ok(q.x > 200, `semé vers l’extérieur (x = ${q.x})`);
});

cas('un fil neuf entre deux sessions posées : au barycentre de ses participants, lui seul bouge', () => {
  const noeuds = [...SCENE, neuf('t3', { fil: true })];
  const liens = [...LIENS, { a: 'a', b: 't3', cle: 't3|a' }, { a: 'c', b: 't3', cle: 't3|c' }];
  const { mobiles, positions } = R.arrivalPlan(noeuds, liens, { connus: CONNUS, liensConnus: LIENS_CONNUS });
  // the lines t3|a and t3|c are new, but to a new node: a and c stay pinned
  assert.deepEqual([...mobiles], ['t3']);
  const q = positions.get('t3');
  assert.ok(dist(q, { x: 100, y: 0 }) <= R.ARRIVAL.rayon + 1e-9);
});

cas('une participation neuve : seule la session (pas le fil) se déplace', () => {
  const liens = [...LIENS, { a: 'a', b: 't2', cle: 't2|a' }];
  const { mobiles, positions } = R.arrivalPlan(SCENE, liens, { connus: CONNUS, liensConnus: LIENS_CONNUS });
  assert.deepEqual([...mobiles], ['a']);
  assert.equal(positions.size, 0, 'rien à semer : tout est déjà posé');
});

cas('un humain qui écrit dans un nouveau fil bouge, un nœud épinglé à la main jamais', () => {
  const liens = [...LIENS, { a: 'clara', b: 't2', cle: 't2|clara' }];
  assert.deepEqual([...R.arrivalPlan(SCENE, liens, { connus: CONNUS, liensConnus: LIENS_CONNUS }).mobiles], ['clara']);
  const epingle = SCENE.map((x) => (x.id === 'clara' ? { ...x, epingle: true } : x));
  assert.equal(R.arrivalPlan(epingle, liens, { connus: CONNUS, liensConnus: LIENS_CONNUS }).mobiles.size, 0);
});

cas('un fil neuf et ses sessions neuves : les sessions près de leur dépôt, le fil entre elles', () => {
  const noeuds = [...SCENE, neuf('t4', { fil: true }), neuf('f', { depot: 'nexus' }), neuf('g', { depot: 'nexus' })];
  const liens = [...LIENS, { a: 'f', b: 't4', cle: 't4|f' }, { a: 'g', b: 't4', cle: 't4|g' }];
  const { mobiles, positions } = R.arrivalPlan(noeuds, liens, { connus: CONNUS, liensConnus: LIENS_CONNUS });
  assert.deepEqual([...mobiles].sort(), ['f', 'g', 't4']);
  for (const id of ['f', 'g', 't4']) {
    const q = positions.get(id);
    assert.ok(Number.isFinite(q.x) && Number.isFinite(q.y) && Number.isFinite(q.z), id);
    assert.ok(dist(q, { x: 240, y: 0 }) < 3 * R.ARRIVAL.rayon, `${id} près de c, la session nexus (${q.x}, ${q.y})`);
  }
});

cas('deux nouveaux au même endroit ne sont pas semés l’un sur l’autre', () => {
  const noeuds = [...SCENE, neuf('d'), neuf('e')];
  const liens = [...LIENS, { a: 'd', b: 't2', cle: 't2|d' }, { a: 'e', b: 't2', cle: 't2|e' }];
  const { positions } = R.arrivalPlan(noeuds, liens, { connus: CONNUS, liensConnus: LIENS_CONNUS });
  assert.ok(dist(positions.get('d'), positions.get('e')) > R.ARRIVAL.rayon / 2);
});

cas('un nouveau sans voisin ni dépôt connu : au centre du graphe, à `rayon`', () => {
  const noeuds = [...SCENE, neuf('seul')];
  const q = R.arrivalPlan(noeuds, LIENS, { connus: CONNUS, liensConnus: LIENS_CONNUS }).positions.get('seul');
  const cx = SCENE.reduce((s, x) => s + x.x, 0) / SCENE.length, cy = SCENE.reduce((s, x) => s + x.y, 0) / SCENE.length;
  assert.ok(Math.abs(dist(q, { x: cx, y: cy }) - R.ARRIVAL.rayon) < 1e-9);
});

cas('ceux qui se posaient encore le restent ; un nœud connu sans position est resemé', () => {
  const { mobiles } = R.arrivalPlan(SCENE, LIENS, { connus: CONNUS, liensConnus: LIENS_CONNUS, enCours: new Set(['b', 'parti']) });
  assert.deepEqual([...mobiles], ['b']);
  const sansPos = SCENE.map((x) => (x.id === 'c' ? { ...x, x: NaN } : x));
  const r = R.arrivalPlan(sansPos, LIENS, { connus: CONNUS, liensConnus: LIENS_CONNUS });
  assert.deepEqual([...r.mobiles], ['c']);
  assert.ok(dist(r.positions.get('c'), { x: 200, y: 0 }) <= R.ARRIVAL.rayon + 1e-9);
});

cas('rien de posé (ouverture) : rien à semer, l’étalement complet garde la main', () => {
  const vierge = SCENE.map((x) => neuf(x.id, { fil: x.fil }));
  const r = R.arrivalPlan(vierge, LIENS, { connus: new Set() });
  assert.equal(r.positions.size, 0);
});

cas('déterministe ; l’entrée n’est pas modifiée', () => {
  const noeuds = [...SCENE, neuf('d'), neuf('t3', { fil: true })];
  const liens = [...LIENS, { a: 'd', b: 't3', cle: 't3|d' }, { a: 'a', b: 't3', cle: 't3|a' }];
  const avant = JSON.stringify(noeuds);
  const x = R.arrivalPlan(noeuds, liens, { connus: CONNUS, liensConnus: LIENS_CONNUS });
  const y = R.arrivalPlan(noeuds, liens, { connus: CONNUS, liensConnus: LIENS_CONNUS });
  assert.deepEqual([...x.positions], [...y.positions]);
  assert.equal(JSON.stringify(noeuds), avant);
});

cas('freinArrivee : sous le plafond rien ne change, au-dessus la vitesse revient au plafond', () => {
  assert.equal(R.arrivalBrake(1, 1, 0, 2.5), 1);
  const k = R.arrivalBrake(30, 40, 0, 2.5);
  assert.ok(Math.abs(Math.hypot(30 * k, 40 * k) - 2.5) < 1e-9);
  assert.equal(R.arrivalBrake(0, 0, 0), 1);
});

cas('decider dit si la reconstruction vient d’un changement de période (étalement complet)', () => {
  const e = R.decide(R.rebuildState(), { signature: 'a', nodesSig: 'n', glissement: false, framed: false, periodChanged: false }).etat;
  const arrivee = R.decide(e, { signature: 'b', nodesSig: 'n2', glissement: false, framed: true, periodChanged: false });
  assert.equal(arrivee.reconstruire, true);
  assert.equal(arrivee.periode, false);
  const periode = R.decide(e, { signature: 'b', nodesSig: 'n2', glissement: false, framed: true, periodChanged: true });
  assert.equal(periode.periode, true);
  // period changed during a drag: the replayed rebuild finds it again
  const differe = R.decide(e, { signature: 'b', nodesSig: 'n2', glissement: true, framed: true, periodChanged: true });
  assert.equal(differe.reconstruire, false);
  const rejoue = R.decide(differe.etat, { signature: 'b', nodesSig: 'n2', glissement: false, framed: true, periodChanged: false });
  assert.equal(rejoue.periode, true);
});

console.log(`${n - echecs}/${n} cas verts`);
process.exit(echecs ? 1 : 0);
