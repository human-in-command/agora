// Pure unit tests: leaving or closing a thread without a reason — the sentence stays
// "Emma a quitté / fermé le fil", nothing made up; with a reason, the former texts
// do not change.
//
// COMMAND (from the repository root):
//   node --test tests/front/

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const charger = (f) => import(fileURLToPath(new URL(
  `../../web/js/${f}`, import.meta.url)));
let E, D;
try {
  E = await charger('events-pure.js');
  D = await charger('departure-pure.js');
} catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}
const evt = (event, event_data, extra) => ({ id: 1, kind: 'system', event, event_data,
  content: 'texte du serveur', ...extra });
const phrase = (event, data, extra) => E.eventRendering(evt(event, data, extra)).texte;

// -- closing without a conclusion ---------------------------------------------

cas('fermeture : sans conclusion, « Emma a fermé le fil »', () => {
  assert.equal(phrase('closed', { par: 'operateur', qui: 'Emma', conclusion: null }),
    'Emma a fermé le fil');
  assert.equal(phrase('closed', { par: 'operateur', qui: 'Emma', conclusion: '' }),
    'Emma a fermé le fil');
  assert.equal(phrase('closed', { par: 'operateur', qui: 'Emma' }),
    'Emma a fermé le fil');
});

cas('fermeture : avec conclusion, le texte d’avant (régression)', () => {
  assert.equal(
    phrase('closed', { par: 'operateur', qui: 'Emma', conclusion: 'Travail terminé.' }),
    'Emma a fermé le fil — conclusion : « Travail terminé. »');
});

// -- leaving without a reason --------------------------------------------------

cas('départ : sans raison, « Emma a quitté le fil »', () => {
  const d = D.departureOf(evt('left',
    { qui: { nom: 'Emma', handle: 'emma@host' }, auto: false }));
  assert.equal(d.raison, null);
  assert.equal(D.departureText(d), 'Emma a quitté le fil');
});

cas('départ : avec raison, le texte d’avant (régression)', () => {
  const d = D.departureOf(evt('left',
    { qui: { nom: 'Emma', handle: 'emma@host' }, raison: 'ma part est faite',
      auto: false }));
  assert.equal(d.raison, 'ma part est faite');
  assert.equal(D.departureText(d), 'Emma a quitté le fil — raison : ma part est faite');
});

console.log(`${n - echecs}/${n} cas passent`);
process.exit(echecs ? 1 : 0);
