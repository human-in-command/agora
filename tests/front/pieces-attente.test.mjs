// Pure unit tests: the attachments waiting in the composer of a thread survive the composer
// being rebuilt (the human goes to another thread and comes back, the sheet redraws): one
// list per thread, shared by identity, for the life of the page. The DOM zone itself
// (attachments.js) mutates that list; what is tested here is what it relies on.
//
// COMMAND (from the repository root):
//   node --test tests/front/pieces-attente.test.mjs

import test from 'node:test';
import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const P = await import(fileURLToPath(new URL('../../web/js/attachments-pure.js', import.meta.url)));

test('un composer rebâti retrouve la même liste, dans l’ordre', () => {
  const store = P.pendingAttachments();
  const premier = store.of(418);
  premier.push({ fichier: { name: 'capture.png' }, nom: 'capture.png' });
  premier.push({ fichier: { name: 'notes.pdf' }, nom: 'notes.pdf' });
  const rebâti = store.of(418);
  assert.equal(rebâti, premier); // the very array: no copy
  assert.deepEqual(rebâti.map((x) => x.nom), ['capture.png', 'notes.pdf']);
});

test('chaque fil attend de son côté', () => {
  const store = P.pendingAttachments();
  store.of(1).push({ nom: 'a.png' });
  store.of(2).push({ nom: 'b.png' });
  assert.deepEqual(store.of(1).map((x) => x.nom), ['a.png']);
  assert.deepEqual(store.of(2).map((x) => x.nom), ['b.png']);
});

test('ce qui est retiré ou envoyé n’attend plus', () => {
  const store = P.pendingAttachments();
  const enAttente = store.of(7);
  enAttente.push({ nom: 'a.png' }, { nom: 'b.png' }, { nom: 'c.png' });
  enAttente.splice(enAttente.indexOf(enAttente[0]), 1); // withdrawn before sending
  enAttente.shift(); // sent: the carrier message left
  assert.deepEqual(store.of(7).map((x) => x.nom), ['c.png']);
});

test('les entrées sont celles données, fichiers compris', () => {
  const store = P.pendingAttachments();
  const fichier = { name: 'capture.png', type: 'image/png', size: 2048 };
  const entry = { fichier, nom: 'capture.png' };
  store.of(9).push(entry);
  assert.equal(store.of(9)[0], entry);
  assert.equal(store.of(9)[0].fichier, fichier);
});
