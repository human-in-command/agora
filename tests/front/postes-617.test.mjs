// Pure unit tests: the Machines screen as cards — session rings, bar per repository,
// inventory footer, line under the title (machines-pure.js — no import, neither DOM
// nor network).
//
// COMMAND (from the repository root):
//   node tests/front/postes-617.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const chemin = fileURLToPath(new URL(
  '../../web/js/machines-pure.js', import.meta.url));
let P;
try { P = await import(chemin); } catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

const SEUILS = { haut: 85, moyen: 50 };   // the single rule (sessions-pure.js)

cas('niveau de jauge : seuils pile compris, sans mesure inconnue', () => {
  assert.equal(P.gaugeLevel(49, SEUILS), 'bas');
  assert.equal(P.gaugeLevel(50, SEUILS), 'moyen');
  assert.equal(P.gaugeLevel(85, SEUILS), 'haut');
  assert.equal(P.gaugeLevel(null, SEUILS), 'inconnue');
  assert.equal(P.gaugeLevel(undefined, SEUILS), 'inconnue');
  assert.equal(P.gaugeLevel('x', SEUILS), 'inconnue');
});

cas('initiales : deux premiers mots, chiffres compris ; un mot seul, ses deux lettres', () => {
  assert.equal(P.sessionInitials('Expert UX UI Agora'), 'EU');
  assert.equal(P.sessionInitials('Lot 617'), 'L6');
  assert.equal(P.sessionInitials('Support INC23 — plateforme'), 'SI');
  assert.equal(P.sessionInitials('cupuk'), 'CU');
  assert.equal(P.sessionInitials('Média'), 'MÉ');
  assert.equal(P.sessionInitials(''), '?');
  assert.equal(P.sessionInitials(null), '?');
});

console.log(`${n - echecs}/${n} cas`);
process.exit(echecs ? 1 : 0);
