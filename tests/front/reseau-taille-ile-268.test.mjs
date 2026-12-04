// the island of a repository loaded with sessions grows more, its sessions spread out.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { G5, islandAir, layoutG5 } from '../../sentinel_agora/v2/static/js/network-g5-pure.js';

test("l'air entre colonnes ne bouge pas jusqu'à trois sessions, puis croît avec leur nombre", () => {
  for (const n of [1, 2, 3]) assert.equal(islandAir(n), G5.airSession);
  assert.equal(islandAir(4), G5.airSession + G5.airParSession);
  assert.equal(islandAir(10), G5.airSession + 7 * G5.airParSession);
  assert.ok(islandAir(11) > islandAir(10));
});

// an island of n sessions, alone: its radius and the mean distance to the nearest neighbor
function ile(n, reglages = {}) {
  const sessions = Array.from({ length: n }, (_, i) => ({ id: `s${i}`, repo: 'd', pct: 20 }));
  const d = layoutG5({ sessions, fils: [], humains: [] }, reglages);
  const P = [...d.sessions.values()];
  const v = P.map((p, i) => Math.min(...P.filter((_, j) => j !== i).map((q) => Math.hypot(p.x - q.x, p.z - q.z))));
  return { R: d.iles[0].R, voisin: v.reduce((a, b) => a + b, 0) / n };
}

test("un petit dépôt garde sa taille, un dépôt chargé grossit et s'espace nettement", () => {
  const ancien = { airParSession: 0 };   // the former rule
  for (const n of [1, 2, 3]) assert.equal(ile(n).R, ile(n, ancien).R);
  const gros = ile(12), grosAvant = ile(12, ancien);
  assert.ok(gros.R > grosAvant.R * 1.3, `${gros.R} contre ${grosAvant.R}`);
  assert.ok(gros.voisin > grosAvant.voisin * 1.3, `${gros.voisin} contre ${grosAvant.voisin}`);
});
