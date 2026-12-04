// Pure unit tests: the Machines screen as cards — session rings, bar per repository,
// inventory footer, line under the title (machines-pure.js — no import, neither DOM
// nor network).
//
// COMMAND (from the repository root):
//   node tests/front/postes-617.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const chemin = fileURLToPath(new URL(
  '../../sentinel_agora/v2/static/js/machines-pure.js', import.meta.url));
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

cas('barre par dépôt : rang du plus fourni, plafonné ; sans dépôt sans rang ; teinte seulement si donnée', () => {
  const par = [{ depot: 'a', n: 9 }, { depot: 'b', n: 5 }, { depot: 'c', n: 2 }, { depot: 'd', n: 1 },
    { depot: 'e', n: 1 }, { depot: 'f', n: 1 }, { depot: null, n: 3 }];
  const r = P.repoBar(par, null);
  assert.deepEqual(r.map((x) => x.ton), [0, 1, 2, 3, 4, 4, null]);
  assert.ok(r.every((x) => x.teinte === null));
  const t = P.repoBar(par, { a: 3, b: 'x' });
  assert.equal(t[0].teinte, 3);
  assert.equal(t[1].teinte, null);
  assert.equal(P.repoBar(par, new Map([['c', 0]]))[2].teinte, 0);
  assert.deepEqual(P.repoBar(null), []);
});

cas('ligne sous le titre : actives, sessions, puis ce qui attend ou « tout confirmé »', () => {
  assert.equal(P.machinesSubtitle({ machines: 3, sessions: 40 }),
    '3 actives · 40 sessions · tout l’inventaire est confirmé');
  assert.equal(P.machinesSubtitle({ machines: 1, sessions: 1, aConfirmer: 2, depots: 1 }),
    '1 active · 1 session · 2 à confirmer · 1 projet à approuver');
  assert.equal(P.machinesSubtitle({ machines: 2, sessions: 0, depots: 3 }),
    '2 actives · aucune session · 3 projets à approuver');
  assert.equal(P.machinesSubtitle({}), 'aucune machine active');
});

cas('sessions par état : dans l’ordre des états, accordées', () => {
  assert.deepEqual(P.machineSessionStates(['injoignable', 'ecoute', 'injoignable']),
    [{ etat: 'ecoute', n: 1, texte: '1 à l’écoute' }, { etat: 'injoignable', n: 2, texte: '2 ne reçoivent pas' }]);
  assert.deepEqual(P.machineSessionStates([]), []);
});

console.log(`${n - echecs}/${n} cas`);
process.exit(echecs ? 1 : 0);
