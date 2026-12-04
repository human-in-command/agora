// Pure unit tests: the scheduled wake-ups of a thread — the "Réveils" card of the
// sheet and the line of an occurrence ("livré à N sessions" / "personne à
// l'écoute"), wakeups-pure.js (no import, neither DOM nor network). Removal from the
// sheet re-reads the thread (agora:change).
//
// COMMAND (from the repository root):
//   node tests/front/reveils.test.mjs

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

const occ = (livre, recu) => ({ kind: 'system', event: 'wake', wakeup: { livre_a: livre, recu_par: recu } });

cas('une occurrence dit à combien de sessions elle a été livrée, et reçue', () => {
  assert.equal(P.delivery(occ(2, 1)), 'livré à 2 sessions · reçu par 1');
  assert.equal(P.delivery(occ(1, 1)), 'livré à 1 session · reçu par 1');
  assert.equal(P.delivery(occ(2, null)), 'livré à 2 sessions');
});

cas('une occurrence qui n’a réveillé personne le dit', () => {
  assert.equal(P.delivery(occ(0, 0)), "personne à l'écoute");
});

cas('pas une occurrence : rien', () => {
  assert.equal(P.delivery({ kind: 'system', event: 'wake' }), null);
  assert.equal(P.delivery({ kind: 'message' }), null);
  assert.equal(P.delivery(null), null);
});

cas('la ligne du fil ajoute « reçu par K » quand elle a été livrée', () => {
  assert.equal(P.receivedBy(occ(2, 1)), 'reçu par 1');
  assert.equal(P.receivedBy(occ(2, 0)), 'reçu par 0');
  assert.equal(P.receivedBy(occ(0, 0)), null);
  assert.equal(P.receivedBy(occ(2, null)), null);
  assert.equal(P.receivedBy({ kind: 'message' }), null);
});

const r = { number: 1, body: 'regarder le run', next_label: '20:40',
  cadence: 'toutes les 20 min, de 20:20 à 23:00 (9 occurrences au plus)', times: 2,
  set_by: 'forge@sentinel', set_by_session: 'k3' };

cas('la ligne d’un réveil actif : prochaine échéance, cadence, fois', () => {
  assert.equal(P.wakeupLine(r),
    'prochain 20:40 · toutes les 20 min, de 20:20 à 23:00 (9 occurrences au plus) · 2 fois');
  assert.equal(P.wakeupLine({ ...r, times: 0 }),
    'prochain 20:40 · toutes les 20 min, de 20:20 à 23:00 (9 occurrences au plus)');
});

cas('qui l’a posé', () => {
  assert.equal(P.setBy(r), 'posé par forge@sentinel #k3');
  assert.equal(P.setBy({ ...r, set_by_session: null }), 'posé par forge@sentinel');
  assert.equal(P.setBy({ ...r, set_by: null }), '');
});

cas('l’empreinte change avec ce qui s’affiche, pas sans', () => {
  assert.equal(P.wakeupsSig([r]), P.wakeupsSig([{ ...r, fin_a: 'autre' }]));
  assert.notEqual(P.wakeupsSig([r]), P.wakeupsSig([{ ...r, next_label: '21:00' }]));
  assert.notEqual(P.wakeupsSig([r]), P.wakeupsSig([]));
  assert.equal(P.wakeupsSig(undefined), P.wakeupsSig([]));
});

cas('retirer un réveil depuis la fiche : ce fil et la colonne des fils se relisent', () => {
  const x = C.actionScope('DELETE', '/api/v3/ui/threads/88/wakeups/3');
  assert.ok(x);
  assert.deepEqual([x.fils, x.fil, x.pourtoi, x.sessions], [true, 88, false, false]);
});

console.log(`${n - echecs}/${n} cas`);
process.exit(echecs ? 1 : 0);
