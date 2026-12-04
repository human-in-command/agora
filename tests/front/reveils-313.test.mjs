// Pure unit tests: the new "Nouveau réveil" panel (Option A chosen on a review deck)
// — notched sliders (duration 5m → 7d, time by 15 min + offset ±15m), 3 modes by
// intention (Dans… / À-Le / Récurrent), unbounded end by default (`1an`) or bounded
// on request, and a concise summary. Without DOM or network.
//
// COMMAND (from the repository root):
//   node tests/front/reveils-313.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const dossier = '../../sentinel_agora/v2/static/js/';
const P = await import(fileURLToPath(new URL(dossier + 'wakeups-pure.js', import.meta.url)));

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

// Monday 23/11/2026 14:42 in Paris (13:42 UTC, winter time)
const LUNDI = new Date('2026-11-23T13:42:00Z');

cas('les 18 crans de durée couvrent 5 min à 1 sem. dans un ordre strictement croissant', () => {
  assert.equal(P.DURATION_NOTCHES.length, 18);
  assert.equal(P.DURATION_NOTCHES[0].code, '5m');
  assert.equal(P.DURATION_NOTCHES[P.DURATION_NOTCHES.length - 1].code, '7j');
  for (let i = 1; i < P.DURATION_NOTCHES.length; i += 1) {
    assert.ok(P.DURATION_NOTCHES[i].minutes > P.DURATION_NOTCHES[i - 1].minutes);
  }
  assert.equal(P.notchOfDurationCode('1h30'), 7);
  assert.equal(P.notchOfDurationCode('inconnu'), 4);
});

cas('le pourcentage de remplissage de la glissière est borné entre 0 et 100', () => {
  assert.equal(P.cursorPercent(0, 0, 17), 0);
  assert.equal(P.cursorPercent(17, 0, 17), 100);
  assert.equal(P.cursorPercent(24, 0, 96), 25);
  assert.equal(P.cursorPercent(-5, 0, 10), 0);
  assert.equal(P.cursorPercent(20, 0, 10), 100);
});

cas('la glissière d’heure aux 15 min et le décalage ±15m bouclent proprement sur 24 h', () => {
  assert.equal(P.timeOfNotch(0), '00:00');
  assert.equal(P.timeOfNotch(36), '09:00');
  assert.equal(P.timeOfNotch(95), '23:45');
  assert.equal(P.notchOfTime('09:00'), 36);
  assert.equal(P.shiftTime('09:00', 15), '09:15');
  assert.equal(P.shiftTime('00:00', -15), '23:45');
  assert.equal(P.shiftTime('23:50', 15), '00:05');
});

cas('l’aperçu instantané de « Dans… » donne l’heure de Paris du jour, de demain ou du jour suivant', () => {
  assert.equal(P.dueIn(LUNDI, 90), '→ Auj. 16:12');
  assert.equal(P.dueIn(LUNDI, 1200), '→ Demain 10:42');
  assert.equal(P.dueIn(LUNDI, 2880), '→ Mer 25/11 · 14:42');
});

cas('les 5 puces rapides de jour donnent Aujourd’hui, Demain et les 3 jours suivants', () => {
  const j = P.upcomingDays(LUNDI);
  assert.deepEqual(j.map((x) => x.libelle), ['Auj.', 'Demain', 'Mer 25', 'Jeu 26', 'Ven 27']);
  assert.equal(P.chosenDateLabel('2026-11-23', LUNDI), 'Aujourd\'hui');
  assert.equal(P.chosenDateLabel('2026-11-24', LUNDI), 'Demain');
  assert.equal(P.chosenDateLabel('2026-11-26', LUNDI), 'Jeu 26/11');
});

cas('mode Dans : ponctuel en 1 clic, ou récurrent sans fin imposée (1an)', () => {
  const e = P.initialStateOptionA(LUNDI);
  assert.deepEqual(P.creationBodyOptionA('Relancer build', e, LUNDI), {
    corps: { body: 'Relancer build', in: '30m' },
  });
  const rep = { ...e, cranDuree: P.notchOfDurationCode('1h30'), repeterDans: true };
  assert.deepEqual(P.creationBodyOptionA('Suivi', rep, LUNDI), {
    corps: { body: 'Suivi', in: '1h30', every_interval: '1h30', until: '1an' },
  });
});

cas('mode À / Le : date future → { le }, aujourd’hui → { a } (sans refus 422 si heure passée)', () => {
  const e = P.initialStateOptionA(LUNDI);
  assert.deepEqual(P.scheduleBodyOptionA({ ...e, onglet: 'date', dateJour: '2026-11-24', heureDate: '09:00' }, LUNDI), {
    corps: { at: '2026-11-24 09:00' },
  });
  assert.deepEqual(P.scheduleBodyOptionA({ ...e, onglet: 'date', dateJour: '2026-11-23', heureDate: '09:00' }, LUNDI), {
    corps: { to: '09:00' },
  });
});

cas('mode Récurrent : Lun–Ven 09:00 prêt d’emblée sans borne imposée, ou borné sur demande', () => {
  const e = { ...P.initialStateOptionA(LUNDI), onglet: 'recurrent' };
  assert.deepEqual(P.creationBodyOptionA('Point matin', e, LUNDI), {
    corps: { body: 'Point matin', to: '09:00', every: 'lun,mar,mer,jeu,ven', until: '1an' },
  });
  assert.deepEqual(P.scheduleBodyOptionA({ ...e, borneMode: 'fois', fois: 8 }, LUNDI), {
    corps: { to: '09:00', every: 'lun,mar,mer,jeu,ven', times: 8 },
  });
  assert.deepEqual(P.scheduleBodyOptionA({ ...e, borneMode: 'date', finDate: '2026-12-31' }, LUNDI), {
    corps: { to: '09:00', every: 'lun,mar,mer,jeu,ven', until: '2026-12-31' },
  });
  assert.equal(P.scheduleBodyOptionA({ ...e, joursRecurrent: [] }, LUNDI).champ, 'jours');
});

cas('le résumé Option A masque le décompte annuel quand le réveil est sans borne', () => {
  const rep = {
    summary: 'chaque jour ouvré à 09:00, de 24/11 09:00 à 23/11/2027 14:42 (261 fois au plus)',
    first: '24/11 09:00',
    count: 261,
  };
  assert.equal(P.summaryOptionA(rep, { borneMode: 'ouverte' }), 'chaque jour ouvré à 09:00 · dès 24/11 09:00');
  assert.match(P.summaryOptionA(rep, { borneMode: 'fois' }), /261 fois au plus/);
  assert.equal(P.summaryOptionA({ summary: 'une fois, à 16:12', first: '16:12', count: 1 }, { borneMode: 'ouverte' }),
    'une fois, à 16:12');
});

console.log(`${n - echecs}/${n} cas`);
if (echecs) process.exit(1);
