// Pure unit tests: an agent session reacts too (`agora reagir`). The server names the
// session in `who` (its role, otherwise "repository · code",
// domain/reactions.nom_reacteur); the interface displays it in "who reacted" like a
// human, without ever counting it as oneself.
//
// COMMAND (from the repository root):
//   node --test tests/front/

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const charger = (f) => import(fileURLToPath(new URL(
  `../../sentinel_agora/v2/static/js/${f}`, import.meta.url)));
let R;
try {
  R = await charger('reactions-pure.js');
} catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

// The pill as the server renders it: Clara (me) and the Nexus session.
const pouce = { emoji: '👍', libelle: 'D’accord', count: 2, mine: true,
  who: [{ name: 'Clara', me: true }, { name: 'Nexus', me: false }] };
const yeux = { emoji: '👀', libelle: 'Je regarde', count: 1, mine: false,
  who: [{ name: 'nexus · ab1cd', me: false }] };

cas('qui a réagi : le nom de la session, comme un humain', () => {
  assert.equal(R.whoText(pouce), 'Toi et Nexus');
  assert.equal(R.whoText(yeux), 'nexus · ab1cd');
  assert.equal(R.bubble(yeux).qui, 'nexus · ab1cd');
  assert.equal(R.tagLabel(yeux), 'Je regarde, 1 : nexus · ab1cd. Clic : réagir aussi');
});

cas('la réaction d’une session n’est pas la mienne : un clic pose la mienne', () => {
  assert.equal(R.action([yeux], '👀'), 'poser');
  assert.deepEqual(R.setOnes([pouce, yeux]), ['👍']);
});

cas('une session qui réagit change la pastille : elle se redessine', () => {
  const avant = { emoji: '👍', libelle: 'D’accord', count: 1, mine: true, who: [{ name: 'Clara', me: true }] };
  const affiches = new Map([[7, R.fingerprint([avant])]]);
  assert.deepEqual(R.toRedraw(affiches, { 7: [pouce] }), [7]);
});

console.log(`${n - echecs}/${n} cas passent`);
process.exit(echecs ? 1 : 0);
