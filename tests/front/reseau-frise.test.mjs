// Pure unit tests: the time timeline of the Network view. The period only gives a
// per-slot series for threads: the timeline makes its histogram, and the replay the
// heat and state of a thread at a past slot (same computation for a link that would
// carry its series).
//
// COMMAND (from the repository root):
//   node tests/front/reseau-frise.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const dossier = '../../sentinel_agora/v2/static/js/';
let R;
try {
  R = await import(fileURLToPath(new URL(dossier + 'network-pure.js', import.meta.url)));
} catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

cas('histogramme : la somme des séries des fils, tranche par tranche', () => {
  const fils = [{ series: [1, 0, 2, 0] }, { series: [0, 3, 1, 0] }, { series: [] }, {}];
  assert.deepEqual(R.histogram(fils, 4), [1, 3, 3, 0]);
  assert.deepEqual(R.histogram([], 3), [0, 0, 0]);
  assert.deepEqual(R.histogram(null, 2), [0, 0]);
});

cas('histogramme : une série plus longue que la période ne déborde pas', () => {
  assert.deepEqual(R.histogram([{ series: [1, 1, 1] }], 2), [1, 1]);
});

cas('niveau des barres : vide, puis trois paliers (45 %, 75 %)', () => {
  assert.equal(R.barLevel(0, 10), 0);
  assert.equal(R.barLevel(3, 10), 1);
  assert.equal(R.barLevel(5, 10), 2);
  assert.equal(R.barLevel(8, 10), 3);
  assert.equal(R.barLevel(1, 0), 0);
});

cas('coupe : bornée, et la dernière tranche est le direct (null)', () => {
  assert.equal(R.cutBound(null, 36), null);
  assert.equal(R.cutBound(-4, 36), 0);
  assert.equal(R.cutBound(12.4, 36), 12);
  assert.equal(R.cutBound(35, 36), null);
  assert.equal(R.cutBound(99, 36), null);
  assert.equal(R.cutBound(0, 0), null);
});

cas('point de la frise -> tranche : de 0 à buckets - 1', () => {
  assert.equal(R.cutOfPoint(0, 36), 0);
  assert.equal(R.cutOfPoint(0.5, 36), 18);
  assert.equal(R.cutOfPoint(1, 36), 35);
  assert.equal(R.cutOfPoint(-1, 36), 0);
  assert.equal(R.cutOfPoint(2, 36), 35);
});

cas('début de tranche et pas de lecture (~6 s par période, bornés)', () => {
  assert.equal(R.sliceStart(1000, 5, 2), 1000 + 10 * 60000);
  assert.equal(R.readingStep(36), 167);
  assert.equal(R.readingStep(48), 125);
  assert.equal(R.readingStep(16), 350);
  assert.equal(R.readingStep(200), 120);
});

cas('chaleur rejouée : rien après la coupe, froid sans message', () => {
  assert.equal(R.heatAt([0, 0, 0], 2, 5, 20), 0);
  assert.equal(R.heatAt([0, 0, 9], 1, 5, 20), 0, 'le message de la tranche 2 est encore à venir');
  assert.ok(R.heatAt([0, 0, 9], 2, 5, 20) > 0.9);
  assert.equal(R.heatAt([3], null, 5, 20), 0);
});

cas('chaleur rejouée : décroît avec l’âge, même courbe que le direct', () => {
  const s = [4, 0, 0, 0, 0, 0];
  const a0 = R.heatAt(s, 0, 5, 20), a5 = R.heatAt(s, 5, 5, 20);
  assert.ok(a0 > a5 && a5 > 0);
  assert.ok(Math.abs(a0 - (1 - Math.exp(-4 / 2.5))) < 1e-9);
});

cas('chaleur rejouée : une tranche de 4 h ne refroidit pas tout (demi-vie ≥ une tranche)', () => {
  assert.equal(R.replayTau(5, 20), 20);
  assert.equal(R.replayTau(240, 20), 240);
  assert.ok(R.heatAt([6, 0], 1, 240, 20) > 0.5);
});

cas('volume jusqu’à une tranche : cumul, 0 avant le premier message', () => {
  assert.equal(R.volumeUpTo([0, 2, 0, 3], 0), 0);
  assert.equal(R.volumeUpTo([0, 2, 0, 3], 1), 2);
  assert.equal(R.volumeUpTo([0, 2, 0, 3], 3), 5);
  assert.equal(R.volumeUpTo([0, 2, 0, 3], 9), 5);
  assert.equal(R.volumeUpTo(null, 3), 0);
});

cas('rejeu par trait : seulement si les traits portent leur série', () => {
  assert.equal(R.replayByStroke([{ series: [1], sessions: [{ code: 'a', messages: 1 }] }]), false);
  assert.equal(R.replayByStroke([{ sessions: [{ code: 'a', series: [1] }] }]), true);
  assert.equal(R.replayByStroke([{ sessions: [], humans: [{ handle: 'l@x', series: [0, 1] }] }]), true);
  assert.equal(R.replayByStroke(null), false);
});

if (echecs) { console.error(`${echecs} échec(s) sur ${n}`); process.exit(1); }
console.log(`ok — ${n} cas`);
