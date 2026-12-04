// Pure unit tests: the thread card sorts its lines according to the human's list
// (For You, agent notes, filed), "Tout ranger" leaves a to-decide document to its
// own action, the page labels the document and finds the next one of "Pour moi"
// even once the document is filed. Neither DOM nor network.
//
// COMMAND (from the repository root):
//   node --test tests/front/carte-page-140.test.mjs

import test from 'node:test';
import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const js = (f) => fileURLToPath(new URL(`../../sentinel_agora/v2/static/js/${f}`, import.meta.url));
const P = await import(js('documents-pure.js'));

const l = (id, plus = {}) => ({ genre: 'travail', cle: `t${id}`, id, titre: `D${id}`, nature: 'read', audience: 'human', ...plus });

test('classerCarte : sa liste l’emporte sur l’état de l’humain du fil ; archivés et rangés ensemble', () => {
  const c = P.classifyCard([
    l(1, { state: 'new' }),
    l(2, { state: 'open', human_state: { state: 'filed', comment: 'read' } }),
    l(3, { human_state: { state: 'filed', comment: 'automatic' } }),
    l(4, { audience: 'agents', state: 'new' }),
    l(5, { archived_at: '2026-10-30T10:00:00Z', state: 'open' }),
    l(6, { nature: 'decide', audience: 'agents', to_review: 2, state: 'new' }),
    l(7, { state: 'modified' }),
  ]);
  assert.deepEqual(c.pourToi.map((x) => x.id), [1, 2, 6, 7]);
  assert.deepEqual(c.notes.map((x) => x.id), [4]);
  assert.deepEqual(c.ranges.map((x) => x.id), [3, 5]);
  assert.equal(c.nouveaux, 2);
});

test('classerCarte : sans état connu (serveur d’avant), jamais visité = nouveau', () => {
  const c = P.classifyCard([l(1), l(2, { seen_at: '2026-10-30T10:00:00Z' })]);
  assert.equal(c.pourToi.length, 2);
  assert.equal(c.nouveaux, 1);
});

test('les fichiers ne sont plus au pied de la carte : « Pièces jointes (N) », ligne à part sous la carte', () => {
  assert.equal(P.attachmentsLabel(56), 'Pièces jointes (56)');
  assert.equal(P.libellePiedFichiers, undefined);
  // the phone jump always says "Fichiers (N)" in a thread without document
  assert.equal(P.jumpLabel(0, 56), 'Fichiers (56)');
});

test('les mots d’une ligne : état, rangement', () => {
  assert.equal(P.stateWord(l(1, { state: 'modified' })), 'modifié');
  assert.equal(P.stateWord(l(1, { nature: 'decide', state: 'new' })), '');
  assert.equal(P.filedWord(l(1, { state: 'filed', comment: 'unopened' })), 'rangé sans ouvrir');
  assert.equal(P.filedWord(l(1, { human_state: { state: 'filed', comment: 'automatic' } })), 'rangé d’office');
  assert.equal(P.filedWord(l(1, { archived_at: 'x', state: 'filed', comment: 'read' })), 'archivé pour tous');
  assert.equal(P.newOnesLabel(1), '1 nouveau');
  assert.equal(P.newOnesLabel(3), '3 nouveaux');
  assert.equal(P.newOnesLabel(0), '');
  assert.equal(P.filingFeedback(['A']), '« A » rangé');
  assert.equal(P.filingFeedback(['A', 'B']), '2 documents rangés');
});

test('etiquettePage : ce qu’on attend de l’humain', () => {
  const lib = (d, e) => P.pageTag(d, e).libelle;
  assert.equal(lib({ nature: 'read', audience: 'human' }, { state: 'open' }), 'pour toi · ouvert');
  assert.equal(lib({ nature: 'read', audience: 'agents' }, { state: 'new' }), 'note des agents');
  assert.equal(lib({ nature: 'decide', audience: 'human', to_review: 1 }, null), 'à trancher · 1');
  assert.equal(lib({ nature: 'read' }, { state: 'filed', comment: 'read' }), 'rangé · lu');
  assert.equal(lib({ nature: 'decide' }, { state: 'filed', comment: 'decided' }), 'tranché');
  assert.equal(lib({ nature: 'read', archived_at: 'x' }, { state: 'filed', comment: 'read' }), 'archivé');
  assert.equal(P.pageCategory({ nature: 'decide', audience: 'agents' }), 'trancher');
});

test('suivantDeListe : l’ordre d’avant survit au rangement du document', () => {
  const x = (thread_id, id) => ({ thread_id, id });
  const avant = [x(1, 10), x(98, 486), x(2, 20), x(3, 30)];
  // filed: it is no longer in the fresh list, the next one remains the one after
  assert.deepEqual(P.nextInList(avant, [x(1, 10), x(2, 20), x(3, 30)], '98:486'), x(2, 20));
  // the next one was filed elsewhere in the meantime: the one after again
  assert.deepEqual(P.nextInList(avant, [x(1, 10), x(3, 30)], '98:486'), x(3, 30));
  // last of the list, or unknown: the first other one
  assert.deepEqual(P.nextInList([x(1, 10), x(98, 486)], [x(1, 10)], '98:486'), x(1, 10));
  assert.equal(P.nextInList(avant, [x(98, 486)], '98:486'), null);
});
