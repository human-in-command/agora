// Pure unit tests: the "Programmer un réveil" form without any formatted text field —
// the values of the native selectors (date, time, number + unit, days, stepper)
// become the fields the server reads (dans, a, le, toutes, chaque, jusqu_a, fois);
// Paris times, switch to winter time of 25/10/2026 included. wakeups-pure.js, without
// DOM or network.
//
// COMMAND (from the repository root):
//   node tests/front/reveils-527.test.mjs   (or: node --test tests/front)

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const dossier = '../../sentinel_agora/v2/static/js/';
let P;
try {
  P = await import(fileURLToPath(new URL(dossier + 'wakeups-pure.js', import.meta.url)));
} catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

// ---- the stepper of the number of times

cas('stepper : −/+ borné de 1 à FOIS_MAX, une saisie illisible compte pour 0', () => {
  assert.equal(P.stepCount(5, 1), 6);
  assert.equal(P.stepCount('5', -1), 4);
  assert.equal(P.stepCount(1, -1), 1);
  assert.equal(P.stepCount(P.TIMES_MAX, 1), P.TIMES_MAX);
  assert.equal(P.stepCount('', 1), 1);
  assert.equal(P.stepCount('abc', -1), 1);
  assert.equal(P.stepCount(0, 0), 1);
  assert.equal(P.stepCount(99999, 0), P.TIMES_MAX);
});

// ---- Paris dates

cas('le jour et l’heure de Paris, en heure d’été puis d’hiver', () => {
  assert.deepEqual(P.parisOf(new Date('2026-10-08T18:00:00Z')), { date: '2026-10-08', heure: '20:00', jour: 4 });
  assert.deepEqual(P.parisOf(new Date('2026-11-02T18:00:00Z')), { date: '2026-11-02', heure: '19:00', jour: 1 });
  // 22:30 UTC = 00:30 the next day in Paris
  assert.deepEqual(P.parisOf(new Date('2026-10-08T22:30:00Z')), { date: '2026-10-09', heure: '00:30', jour: 5 });
});

cas('changement d’heure du 25/10/2026 : les deux 02:30 sont du 25, minuit n’est jamais « 24 »', () => {
  assert.deepEqual(P.parisOf(new Date('2026-10-25T00:30:00Z')), { date: '2026-10-25', heure: '02:30', jour: 7 }); // CEST
  assert.deepEqual(P.parisOf(new Date('2026-10-25T01:30:00Z')), { date: '2026-10-25', heure: '02:30', jour: 7 }); // CET
  assert.deepEqual(P.parisOf(new Date('2026-10-24T22:00:00Z')), { date: '2026-10-25', heure: '00:00', jour: 7 });
  assert.equal(P.parisOf(new Date('2026-10-25T23:00:00Z')).heure, '00:00');
});

cas('ajouter des jours à une date : fins de mois et d’année, sans dérive d’heure', () => {
  assert.equal(P.addDays('2026-10-24', 1), '2026-10-25');
  assert.equal(P.addDays('2026-10-25', 1), '2026-10-26');
  assert.equal(P.addDays('2026-10-31', 1), '2026-11-01');
  assert.equal(P.addDays('2026-12-31', 1), '2027-01-01');
  assert.equal(P.addDays('2026-03-01', -1), '2026-02-28');
  assert.equal(P.addDays('2026-10-08', 7), '2026-10-15');
});

cas('aujourd’hui de Paris, borne basse des sélecteurs de date', () => {
  assert.equal(P.today(new Date('2026-10-08T22:30:00Z')), '2026-10-09');
  assert.equal(P.today(new Date('2026-10-25T01:30:00Z')), '2026-10-25');
});

console.log(`${n - echecs}/${n} cas`);
if (echecs) process.exit(1);
