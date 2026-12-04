// Pure unit tests: scheduling a wake-up "for a human" — quick choices, "every [days]
// at HH:MM", end by date or by number of occurrences, long text (a preset), summary
// in plain words — wakeups-pure.js (no import, neither DOM nor network).
//
// COMMAND (from the repository root):
//   node tests/front/reveils-521.test.mjs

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

cas('les jours : ordre de la semaine, liste pour le serveur', () => {
  assert.deepEqual(P.DAYS.map((j) => j.id), ['lun', 'mar', 'mer', 'jeu', 'ven', 'sam', 'dim']);
  assert.equal(P.daysCsv(['jeu', 'lun']), 'lun,jeu');
  assert.equal(P.daysCsv(['dim']), 'dim');
  assert.equal(P.daysCsv([]), '');
  assert.equal(P.daysCsv(['foo', 'mer']), 'mer');
});

cas('le résumé en clair avant de valider', () => {
  const rep = { summary: 'chaque lundi à 09:00, de 12/10 09:00 à 30/11 23:59 (8 fois au plus)',
    first: '12/10 09:00', end_label: '30/11 23:59', count: 8, cadence: 'x' };
  assert.equal(P.previewSummary(rep),
    'chaque lundi à 09:00, de 12/10 09:00 à 30/11 23:59 (8 fois au plus) · première échéance 12/10 09:00');
  assert.equal(P.previewSummary({ summary: 'une fois, à 20:30', first: '20:30', count: 1 }),
    'une fois, à 20:30');
  assert.equal(P.previewSummary(null), '');
  assert.equal(P.previewSummary({}), '');
});

cas('le texte vient d’un preset de l’utilisateur', () => {
  const presets = [{ id: 3, title: 'Où ça en est ?', content: 'Fais le point.' },
    { id: 5, title: 'Revue', content: 'a\nb' }];
  assert.equal(P.presetText(presets, '5'), 'a\nb');
  assert.equal(P.presetText(presets, 3), 'Fais le point.');
  assert.equal(P.presetText(presets, 99), '');
  assert.equal(P.presetText(undefined, 1), '');
  assert.deepEqual(P.presetOptions(presets), [
    { value: '3', label: 'Où ça en est ?' }, { value: '5', label: 'Revue' }]);
  assert.deepEqual(P.presetOptions(null), []);
});

cas('l’aperçu ne change rien : aucun geste signalé, la pose si', () => {
  assert.equal(C.actionScope('POST', '/api/v3/ui/threads/88/wakeups/preview', {}), null);
  assert.ok(C.actionScope('POST', '/api/v3/ui/threads/88/wakeups', {}));
});

console.log(`${n - echecs}/${n} cas`);
if (echecs) process.exit(1);
