// Pure unit tests: whom the Network view highlights when hovering a node
// (neighborhood-pure.js — no import, neither DOM nor network).
//
// COMMAND (from the repository root):
//   node tests/front/voisinage.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const chemin = fileURLToPath(new URL(
  '../../sentinel_agora/v2/static/js/neighborhood-pure.js', import.meta.url));
let P;
try { P = await import(chemin); } catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

// A speaks in t:1 and t:2, B in t:1, C in t:2, D in t:3 (outside the neighborhood),
// the human h:clara in t:1.
const liens = [
  { source: 'A', target: 't:1' }, { source: 'A', target: 't:2' },
  { source: 'B', target: 't:1' }, { source: 'C', target: 't:2' },
  { source: 'D', target: 't:3' }, { source: 'h:clara', target: 't:1' },
];
const lien = (s, t) => liens.find((l) => l.source === s && l.target === t);
const tri = (s) => [...s].sort();

cas('survol d\'une session : elle, ses fils, les participants de ces fils', () => {
  const v = P.hoverNeighborhood('A', liens);
  assert.deepEqual(tri(v.noeuds), ['A', 'B', 'C', 'h:clara', 't:1', 't:2']);
});

cas('survol d\'une session : les liens des fils surlignés, pas les autres', () => {
  const v = P.hoverNeighborhood('A', liens);
  assert.ok(liens.filter((l) => l.target !== 't:3').every((l) => v.liens.has(l)));
  assert.ok(!v.liens.has(lien('D', 't:3')));
});

cas('survol de l\'humain : mêmes deux niveaux', () => {
  const v = P.hoverNeighborhood('h:clara', liens);
  assert.deepEqual(tri(v.noeuds), ['A', 'B', 'h:clara', 't:1']);
  assert.ok(v.liens.has(lien('B', 't:1')));
  assert.ok(!v.liens.has(lien('C', 't:2')) && !v.liens.has(lien('A', 't:2')));
});

cas('survol d\'un fil : inchangé (le fil et ses participants, ses liens seuls)', () => {
  const v = P.hoverNeighborhood('t:2', liens);
  assert.deepEqual(tri(v.noeuds), ['A', 'C', 't:2']);
  assert.equal(v.liens.size, 2);
  assert.ok(v.liens.has(lien('A', 't:2')) && v.liens.has(lien('C', 't:2')));
  assert.ok(!v.liens.has(lien('A', 't:1')));
});

cas('session sans fil : elle seule', () => {
  const v = P.hoverNeighborhood('Z', liens);
  assert.deepEqual(tri(v.noeuds), ['Z']);
  assert.equal(v.liens.size, 0);
});

cas('un fil voisin d\'un fil n\'est pas ajouté (jamais de 3e niveau)', () => {
  const v = P.hoverNeighborhood('C', liens);   // C -> t:2 -> A; not t:1
  assert.deepEqual(tri(v.noeuds), ['A', 'C', 't:2']);
  assert.ok(!v.noeuds.has('t:1'));
});

if (echecs) { console.error(`${echecs}/${n} échec(s)`); process.exit(1); }
console.log(`ok : ${n} cas`);
