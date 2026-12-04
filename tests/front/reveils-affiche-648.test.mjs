// Pure unit tests: what the thread list, "Pour toi" and the thread banner show of a
// wake-up — the nearest active wake-up, "+ N autres", and the date in Paris time (the
// time alone on the same day for the list, date and time for the banner and the
// pill).
//
// The wake-ups are those of two threads of a real database: the first has one active
// wake-up (09/11 09:00), the second has three (every 30 min, in ~3 h, 15/10 09:00).
//
// COMMAND (from the repository root):
//   node tests/front/reveils-affiche-648.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const chemin = fileURLToPath(new URL(
  '../../sentinel_agora/v2/static/js/wakeups-display-pure.js', import.meta.url));
let R;
try { R = await import(chemin); } catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

// The real data of the two threads (reveils table).
const FIL_98 = [{ number: 1, body: 'Effacer la sauvegarde locale de la prod',
  next_at: '2026-11-09T08:00:00.000000Z', etat: 'actif' }];
const FIL_253 = [
  { number: 1, body: 'Vérifier le lot livré', next_at: '2026-10-12T13:17:39.050900Z', etat: 'actif' },
  { number: 2, body: 'Où ça en est ?', next_at: '2026-10-12T10:47:39.081722Z', etat: 'actif' },
  { number: 3, body: 'Reprendre le cycle', next_at: '2026-10-15T07:00:00.000000Z', etat: 'actif' },
];
// A fixed instant on the morning of 12/10: 12:30 in Paris (CEST, UTC+2).
const LE_12_10 = new Date('2026-10-12T10:30:00Z');

// -- the nearest wake-up --------------------------------------------------

cas('aucun réveil : rien à montrer', () => {
  assert.equal(R.theNearest([]), null);
  assert.equal(R.theNearest(null), null);
  assert.equal(R.shareBanner([]), null);
  assert.equal(R.shareBanner(null), null);
});

cas('les terminés ne comptent pas (next_at absent)', () => {
  assert.equal(R.theNearest([{ number: 4, etat: 'fini', next_at: null }]), null);
  assert.equal(R.theNearest([{ number: 4, etat: 'retire' }, { number: 5, etat: 'arrete' }]), null);
  assert.equal(R.shareBanner([{ number: 4, etat: 'fini', next_at: null }]), null);
});

cas('un seul réveil actif : lui, sans autres', () => {
  const p = R.shareBanner(FIL_98);
  assert.equal(p.proche.number, 1);
  assert.equal(p.autres, 0);
});

cas('plusieurs actifs : le plus proche échéance gagne, même en désordre', () => {
  const p = R.shareBanner(FIL_253);
  assert.equal(p.proche.number, 2); // 12:47 Paris, before 15:17 and 15/10
  assert.equal(p.autres, 2);        // "+ 2 autres"
  const desordre = R.theNearest([FIL_253[2], FIL_253[0], FIL_253[1]]);
  assert.equal(desordre.number, 2);
});

cas('un actif et des terminés : les terminés ne gonflent pas « + N autres »', () => {
  const p = R.shareBanner([...FIL_98,
    { number: 2, body: 'ancien', etat: 'fini', next_at: null }]);
  assert.equal(p.proche.number, 1);
  assert.equal(p.autres, 0);
});

// -- the date, in Paris time ------------------------------------------------

cas('la liste : l\'heure seule le jour même, en heure de Paris', () => {
  assert.equal(R.dateOrTime('2026-10-12T21:05:00.000000Z', LE_12_10), '23:05');
  assert.equal(R.dateOrTime('2026-10-12T10:47:39.081722Z', LE_12_10), '12:47');
});

cas('la liste : la date JJ/MM un autre jour de l\'année (09/11)', () => {
  assert.equal(R.dateOrTime('2026-11-09T08:00:00.000000Z', LE_12_10), '09/11');
  assert.equal(R.dateOrTime('2026-10-15T07:00:00.000000Z', LE_12_10), '15/10');
});

cas('la liste : l\'année pour au-delà', () => {
  assert.equal(R.dateOrTime('2028-10-07T18:00:00.000000Z', LE_12_10), '07/10/2028');
});

cas('la liste : le jour de Paris fait foi, pas celui du navigateur', () => {
  // 02:10 UTC on 13/10 = 04:10 in Paris on 13/10: another day for the list, even if
  // the UTC instant is still "yesterday" on a machine in another time zone.
  assert.equal(R.dateOrTime('2026-10-13T02:10:00.000000Z', LE_12_10), '13/10');
});

cas('le bandeau et la pastille : date et heure, aujourd\'hui compris', () => {
  assert.equal(R.dateTime('2026-10-12T21:05:00.000000Z', LE_12_10), '12/10 23:05');
  assert.equal(R.dateTime('2026-11-09T08:00:00.000000Z', LE_12_10), '09/11 09:00');
  assert.equal(R.dateTime('2026-10-15T07:00:00.000000Z', LE_12_10), '15/10 09:00');
  assert.equal(R.dateTime('2028-10-07T18:00:00.000000Z', LE_12_10), '07/10/2028 20:00');
});

cas('une date illisible ou absente : rien à afficher', () => {
  assert.equal(R.dateOrTime(null, LE_12_10), '');
  assert.equal(R.dateOrTime('pas une date', LE_12_10), '');
  assert.equal(R.dateTime(undefined, LE_12_10), '');
  assert.equal(R.dateTime('', LE_12_10), '');
});

// Summary
if (echecs) {
  console.error(`${echecs} échec(s) sur ${n} cas.`);
  process.exit(1);
}
console.log(`OK — ${n} cas.`);

// the tooltip of the Network pictogram.
{
  const { wakeupTitle } = await import('../../sentinel_agora/v2/static/js/wakeups-display-pure.js');
  const nu = new Date('2026-11-09T10:00:00Z'); // 11:00 in Paris
  assert.equal(wakeupTitle({ a: '2026-11-09T13:00:00Z' }, nu), 'Réveil à 14:00 (heure de Paris)');
  assert.equal(wakeupTitle({ a: '2026-11-10T13:00:00Z', texte: 'point' }, nu),
    'Réveil le 10/11 à 14:00 (heure de Paris) : point');
  assert.equal(wakeupTitle({ at: '2026-11-09T13:00:00Z' }, nu), 'Réveil à 14:00 (heure de Paris)');
  assert.equal(wakeupTitle({ at: '2026-11-10T13:00:00Z', body: 'point' }, nu),
    wakeupTitle({ a: '2026-11-10T13:00:00Z', texte: 'point' }, nu));
  assert.equal(wakeupTitle(null, nu), '');
  assert.equal(wakeupTitle({ a: 'nimporte' }, nu), '');
}
