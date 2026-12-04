// Pure unit test: on the phone, Enter in the text field of a "Pour toi" card inserts
// a line break; on desktop it sends, except with Shift (unchanged).
//
// COMMAND (from the repository root):
//   node tests/front/pourtoi-entree-246.test.mjs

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

cas('au bureau, Entrée envoie ; Maj+Entrée non', () => {
  assert.equal(P.enterSends('Enter', false, false), true);
  assert.equal(P.enterSends('Enter', true, false), false);
});

cas('au téléphone, Entrée n’envoie jamais', () => {
  assert.equal(P.enterSends('Enter', false, true), false);
  assert.equal(P.enterSends('Enter', true, true), false);
});

cas('une autre touche n’envoie pas', () => {
  assert.equal(P.enterSends('a', false, false), false);
});

console.log(`${n - echecs}/${n} cas passent`);
if (echecs) process.exit(1);
