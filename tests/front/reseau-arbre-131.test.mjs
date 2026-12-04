// the Network view as a tree, by forces (the human: "a global gravitational model") —
// the stem to the parent is a full spring, siblings repel each other according to
// their mass, the grandparent repels its grandchild; the rest does not belong to the
// tree.
import assert from 'node:assert/strict';

const R = await import(new URL('../../sentinel_agora/v2/static/js/network-pure.js', import.meta.url));

let n = 0, echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.log(`# ÉCHEC : ${nom}\n#   ${e.message.split('\n')[0]}`); }
}

/** Clara — thread 1 — a, b; Clara — thread 2 — c, and c also in thread 3 (a link
 *  outside the tree). b carries a thread 3 with d. */
function scene() {
  const noeuds = [
    { id: 'L', humain: true }, { id: 'f1', fil: true }, { id: 'f2', fil: true }, { id: 'f3', fil: true },
    { id: 'a' }, { id: 'b' }, { id: 'c' }, { id: 'd' },
  ];
  const liens = [['L', 'f1'], ['L', 'f2'], ['f1', 'a'], ['f1', 'b'], ['f2', 'c'], ['b', 'f3'], ['c', 'f3'], ['f3', 'd']]
    .map(([source, target]) => ({ source, target }));
  return { noeuds, liens };
}
const placer = (noeuds, pos) => {
  for (const n of noeuds) Object.assign(n, { x: 0, y: 0, z: 0, ...pos[n.id], vx: 0, vy: 0, vz: 0 });
  return new Map(noeuds.map((n) => [n.id, n]));
};

cas('l’arbre expose le parent de chaque nœud (null pour Clara)', () => {
  const { noeuds, liens } = scene();
  const h = R.sceneHierarchy(noeuds, liens);
  assert.equal(h.get('L').parent, null);
  assert.equal(h.get('f1').parent, 'L');
  assert.equal(h.get('c').parent, 'f2');
  assert.equal(h.get('d').parent, 'f3');
  assert.equal(h.get('f1').poids, 5);   // f1, a, b, f3, d
});

cas('une tige relie un parent et son enfant ; un fil entre deux branches n’en est pas une', () => {
  const { noeuds, liens } = scene();
  const h = R.sceneHierarchy(noeuds, liens);
  assert.equal(R.treeLink(h, { source: 'f1', target: 'a' }), true);
  assert.equal(R.treeLink(h, { source: { id: 'a' }, target: { id: 'f1' } }), true);
  assert.equal(R.treeLink(h, { source: 'c', target: 'f3' }), false);
});

cas('la masse croît avec le sous-arbre : 1 pour une feuille', () => {
  assert.equal(R.treeMass({ poids: 1 }), 1);
  assert.equal(R.treeMass({ poids: 4 }), 1.7);
  assert.equal(R.treeMass(null), 1);
});

cas('deux sœurs s’écartent, la plus chargée pousse plus fort', () => {
  const { noeuds, liens } = scene();
  const h = R.sceneHierarchy(noeuds, liens);
  const p = placer(noeuds, { f1: { x: 50 }, a: { x: 60, y: 10 }, b: { x: 60, y: -10 } });
  const f = R.treeStrength(() => h); f.initialize(noeuds); f(1);
  assert.ok(p.get('a').vy > 0 && p.get('b').vy < 0, 'a et b s’écartent');
  // b carries thread 3 and d (larger mass): a is pushed harder than b
  assert.ok(Math.abs(p.get('a').vy) > Math.abs(p.get('b').vy));
});

cas('des nœuds de branches différentes ne se repoussent pas par l’arbre', () => {
  const { noeuds, liens } = scene();
  const h = R.sceneHierarchy(noeuds, liens);
  // c (thread 2) near a (thread 1), then far: its push does not change
  const vc = (posA) => {
    const p = placer(noeuds, { L: { y: -400 }, f1: { x: -500 }, f2: { x: 500 }, a: posA, c: { x: 0, y: -5 } });
    const f = R.treeStrength(() => h); f.initialize(noeuds); f(1);
    return [p.get('c').vx, p.get('c').vy];
  };
  assert.deepEqual(vc({ x: 0, y: 5 }), vc({ x: -2000, y: 2000 }));
});

cas('le grand-parent repousse son petit-enfant, sans bouger lui-même', () => {
  const { noeuds, liens } = scene();
  const h = R.sceneHierarchy(noeuds, liens);
  const p = placer(noeuds, { L: { x: 0 }, f1: { x: 40 }, a: { x: 30, y: 30 }, b: { x: 200, y: 200 }, f2: { x: -300 } });
  const f = R.treeStrength(() => h); f.initialize(noeuds); f(1);
  assert.ok(p.get('a').vx > 0 && p.get('a').vy > 0, 'a s’éloigne de Clara');
  assert.equal(p.get('L').vx, 0);
});

cas('un nœud à cheval sur deux branches est moins poussé par son grand-parent', () => {
  const { noeuds, liens } = scene();
  const h = R.sceneHierarchy(noeuds, liens);
  assert.equal(h.get('c').transverses, 1);   // c, of thread 2, is also in thread 3
  assert.equal(h.get('a').transverses, 0);
  // a and c at the same distance from Clara, each far from its sibling or alone
  const p = placer(noeuds, { L: { x: 0 }, f1: { x: -900 }, f2: { x: 900 }, a: { x: 30 }, c: { y: 30 }, b: { x: -2000 }, f3: { x: 5000 } });
  const f = R.treeStrength(() => h); f.initialize(noeuds); f(1);
  assert.ok(p.get('c').vy > 0, 'c s’éloigne quand même de Clara');
  assert.ok(Math.abs(p.get('a').vx / p.get('c').vy - 2) < 0.05, 'deux fois moins pour c');
});

cas('la scène en volume : la poussée joue aussi en z', () => {
  const { noeuds, liens } = scene();
  const h = R.sceneHierarchy(noeuds, liens);
  const p = placer(noeuds, { f1: { x: 50 }, a: { x: 60, z: 8 }, b: { x: 60, z: -8 } });
  const f = R.treeStrength(() => h); f.initialize(noeuds); f(1);
  assert.ok(p.get('a').vz > 0 && p.get('b').vz < 0);
});

cas('un nœud pas encore placé est laissé en paix', () => {
  const { noeuds, liens } = scene();
  const h = R.sceneHierarchy(noeuds, liens);
  const p = placer(noeuds, { f1: { x: 50 }, a: { x: 60, y: 10 } });
  p.get('b').x = undefined; p.get('L').x = undefined;   // its sibling and its grandparent
  const f = R.treeStrength(() => h); f.initialize(noeuds); f(1);
  assert.equal(p.get('a').vy, 0);
});

console.log(`${n - echecs}/${n} ok`);
process.exit(echecs ? 1 : 0);
