// Pure unit tests: the always visible "Réveils" card, creation from the interface and
// the list of recently finished ones — wakeups-pure.js (no import, neither DOM nor
// network). The creation action re-reads the thread (agora:change):
// change-pure.js.
//
// COMMAND (from the repository root):
//   node tests/front/reveils-carte.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const dossier = '../../sentinel_agora/v2/static/js/';
let P; let C;
try {
  P = await import(fileURLToPath(new URL(dossier + 'wakeups-pure.js', import.meta.url)));
  C = await import(fileURLToPath(new URL(dossier + 'change-pure.js', import.meta.url)));
} catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

cas('le titre de la carte : vide, actifs, terminés', () => {
  assert.equal(P.cardSummary([], []), 'Aucun réveil');
  assert.equal(P.cardSummary(undefined, undefined), 'Aucun réveil');
  assert.equal(P.cardSummary([{}], []), '1 actif');
  assert.equal(P.cardSummary([{}, {}], []), '2 actifs');
  assert.equal(P.cardSummary([], [{}, {}, {}]), 'aucun actif · 3 terminés (24 h)');
  assert.equal(P.cardSummary([{}], [{}]), '1 actif · 1 terminé (24 h)');
});

const fini = { number: 2, body: 'appeler', end_label: 'terminé', finished_label: '16:01', times: 1,
  set_by: 'clara@sentinel', set_by_session: null };

cas('la ligne d’un réveil terminé : comment et quand', () => {
  assert.equal(P.terminatedLine(fini), 'terminé 16:01 · 1 fois');
  assert.equal(P.terminatedLine({ ...fini, end_label: 'retiré', times: 0 }), 'retiré 16:01');
  assert.equal(P.terminatedLine({ ...fini, end_label: 'arrêté : fil fermé', times: 3 }),
    'arrêté : fil fermé 16:01 · 3 fois');
});

cas('l’empreinte compte aussi les terminés', () => {
  const r = { number: 1, body: 'a', next_label: '20:40', cadence: 'c', times: 0, set_by: 'x' };
  assert.equal(P.wakeupsSig([r], [fini]), P.wakeupsSig([r], [{ ...fini, fin_a: 'autre' }]));
  assert.notEqual(P.wakeupsSig([r], [fini]), P.wakeupsSig([r], []));
  assert.notEqual(P.wakeupsSig([r], [fini]), P.wakeupsSig([r], [{ ...fini, end_label: 'retiré' }]));
  assert.equal(P.wakeupsSig(undefined, undefined), P.wakeupsSig([], []));
});

cas('créer un réveil depuis la fiche : ce fil et la colonne des fils se relisent', () => {
  const x = C.actionScope('POST', '/api/v3/ui/threads/88/wakeups');
  assert.ok(x);
  assert.deepEqual([x.fils, x.fil, x.pourtoi, x.sessions], [true, 88, false, false]);
});

console.log(`${n - echecs}/${n} cas`);
process.exit(echecs ? 1 : 0);
