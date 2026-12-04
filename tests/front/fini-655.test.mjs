// Pure unit tests: "J'ai fini" is always available in a review deck to decide. As
// long as blocks remain without a decision, it shows discreetly (secondary button,
// "N sans décision" next to it); once everything is decided — a block commented by
// a human counts as handled, an archived block no longer holds — it takes the shape
// of the large button, as from the start for a review deck to read. It replaces the
// former rule (the button hidden as long as something remained to see), which the
// human reversed: they comment instead of deciding and had no action left to say
// they were done. The screen (decks-screen.js) sets the button from `finiForme`;
// the phone menu keeps its own, whatever the rule.
//
// COMMAND (from the repository root):
//   node tests/front/fini-655.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const js = (f) => fileURLToPath(new URL(`../../sentinel_agora/v2/static/js/${f}`, import.meta.url));
let T;
try { T = await import(js('decks-pure.js')); } catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

const trancher = { nature: 'decide' };
const texte = (id, status, plus = {}) => ({ id, type: 'text', status, ...plus });
const humain = { author: { agent_type: 'human' } };

cas('à trancher : toujours disponible, discret tant qu’il reste des blocs sans décision', () => {
  assert.deepEqual(T.doneForm(trancher, [texte(1, 'to_review')]), { forme: 'discret', reste: 1 });
  assert.deepEqual(T.doneForm(trancher, [texte(1, 'kept'), texte(2, 'to_review')]),
    { forme: 'discret', reste: 1 });
  assert.deepEqual(T.doneForm(trancher, [texte(1, 'to_review'), texte(2, 'to_review'), texte(3, 'discarded')]),
    { forme: 'discret', reste: 2 });
});

cas('à trancher : tout est tranché, le grand bouton de 649', () => {
  assert.deepEqual(T.doneForm(trancher,
    [texte(1, 'kept'), texte(2, 'to_redo'), { id: 3, type: 'attachment', status: 'discarded' }]),
    { forme: 'grand', reste: 0 });
});

cas('à trancher : un statut hors des choix compte comme tranché', () => {
  assert.deepEqual(T.doneForm(trancher, [texte(1, 'inconnu')]), { forme: 'grand', reste: 0 });
});

cas('à trancher : un bloc commenté par un humain est tranché, pas par la remarque d’un agent', () => {
  assert.deepEqual(T.doneForm(trancher, [texte(1, 'to_review', { remarks: [humain] })]),
    { forme: 'grand', reste: 0 });
  assert.deepEqual(T.doneForm(trancher,
    [texte(1, 'to_review', { remarks: [{ author: { agent_type: 'claude-code' } }] })]),
    { forme: 'discret', reste: 1 });
});

cas('à trancher : les blocs archivés ne retiennent plus le bouton', () => {
  assert.deepEqual(T.doneForm(trancher, [texte(1, 'kept'), texte(2, 'to_review', { archived: true })]),
    { forme: 'grand', reste: 0 });
});

cas('à trancher : les en-têtes de section n’ont rien à trancher', () => {
  assert.deepEqual(T.doneForm(trancher,
    [{ id: 1, type: 'text', content: '## Partie', status: 'to_review' }, texte(2, 'discarded')]),
    { forme: 'grand', reste: 0 });
});

cas('à trancher, encore vide : rien à trancher, le grand bouton', () => {
  assert.deepEqual(T.doneForm(trancher, []), { forme: 'grand', reste: 0 });
});

cas('à lire : le grand bouton d’emblée, même si un bloc traîne, sans « sans décision »', () => {
  assert.deepEqual(T.doneForm({ nature: 'read' }, [texte(1, 'to_review')]),
    { forme: 'grand', reste: 0 });
  assert.deepEqual(T.doneForm({ nature: 'read' }, []), { forme: 'grand', reste: 0 });
  // a text without nature (older server) is a document to read
  assert.deepEqual(T.doneForm({ genre: 'texte' }, [texte(1, 'to_review')]),
    { forme: 'grand', reste: 0 });
});

console.log(`${n - echecs}/${n} cas`);
process.exit(echecs ? 1 : 0);
