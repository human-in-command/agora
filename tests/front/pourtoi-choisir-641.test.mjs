// Pure unit tests: "choose, then send" — the selection state of a decision card
// (`etatSelection`: a touch selects, Escape cancels, "several choices" ticks; the
// button is named "Envoyer B") and the title of a question, which no longer raises a
// finished sentence like "Le problème : …".
//
// COMMAND (from the repository root):
//   node tests/front/pourtoi-choisir-641.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const chemin = fileURLToPath(new URL(
  '../../sentinel_agora/v2/static/js/for-you-pure.js', import.meta.url));
let P;
try { P = await import(chemin); } catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

// -- the selection state ("choose, then send") ----------------------------------

cas('toucher une option la sélectionne seule et nomme le bouton', () => {
  assert.deepEqual(P.selectionState({ coches: [], touchee: 1 }),
    { o: [1], libelle: 'Envoyer B' });
  assert.deepEqual(P.selectionState({ coches: [1], touchee: 0 }),
    { o: [0], libelle: 'Envoyer A' });
});

cas('toucher une autre option change le choix, re-toucher la même le garde', () => {
  assert.deepEqual(P.selectionState({ coches: [1], touchee: 2 }),
    { o: [2], libelle: 'Envoyer C' });
  assert.deepEqual(P.selectionState({ coches: [1], touchee: 1 }),
    { o: [1], libelle: 'Envoyer B' });
});

cas('Échap décoche tout, le bouton redevient « Envoyer »', () => {
  assert.deepEqual(P.selectionState({ coches: [1], annuler: true }),
    { o: [], libelle: 'Envoyer' });
});

cas('sans geste, la sélection du brouillon est reprise telle quelle', () => {
  assert.deepEqual(P.selectionState({ coches: [1] }), { o: [1], libelle: 'Envoyer B' });
  assert.deepEqual(P.selectionState({}), { o: [], libelle: 'Envoyer' });
});

cas('« plusieurs choix » : toucher coche ou décoche, le bouton reste « Envoyer »', () => {
  assert.deepEqual(P.selectionState({ coches: [], touchee: 0, multi: true }),
    { o: [0], libelle: 'Envoyer' });
  assert.deepEqual(P.selectionState({ coches: [0], touchee: 2, multi: true }),
    { o: [0, 2], libelle: 'Envoyer' });
  assert.deepEqual(P.selectionState({ coches: [0, 2], touchee: 0, multi: true }),
    { o: [2], libelle: 'Envoyer' });
});

cas('les cases hors bornes ne comptent pas', () => {
  assert.deepEqual(P.selectionState({ coches: [1, -1, 9.5] }), { o: [1], libelle: 'Envoyer B' });
});

// -- the title of a question -----------------------------------------------------

const PROBLEME = 'Le problème : le lot du 08/10 a des écarts dans le mail 2 ; '
  + 'ce que ça change : on ne peut pas dire à Alexandre que le mail fait foi '
  + 'tant qu’on n’a pas tranché.';

cas('une phrase finie (« Le problème : … ») n’est plus un titre', () => {
  assert.deepEqual(P.questionTitle(`${PROBLEME}\n\nla suite du corps`),
    { titre: null, corps: `${PROBLEME}\n\nla suite du corps` });
  assert.deepEqual(P.questionTitle(PROBLEME), { titre: null, corps: PROBLEME });
});

cas('une vraie première ligne reste un titre', () => {
  const t = P.questionTitle('Terminer les sessions ?\n\n**Le problème** : quatre mécanismes.');
  assert.equal(t.titre, 'Terminer les sessions ?');
  assert.equal(t.corps, '**Le problème** : quatre mécanismes.');
  assert.equal(P.questionTitle('Choix du fournisseur\ndétails').titre, 'Choix du fournisseur');
});

cas('une phrase finie suivie d’un tableau : tout au corps, tableau rendu', () => {
  const t = P.questionTitle(`${PROBLEME}\n\n| a | b |\n|---|---|\n| 1 | 2 |`);
  assert.equal(t.titre, null);
  assert.match(t.corps, /\| a \| b \|/);
});

console.log(`${n - echecs}/${n} cas passent`);
if (echecs) process.exit(1);
