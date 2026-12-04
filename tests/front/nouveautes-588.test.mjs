// Pure unit tests: the label of what is new in a document since the last visit.
// Zeros omitted, correct plurals, fixed order. An empty string: nothing to report.
//
// COMMAND (from the repository root):
//   node tests/front/nouveautes-588.test.mjs

import test from 'node:test';
import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const chemin = fileURLToPath(new URL(
  '../../sentinel_agora/v2/static/js/documents-pure.js', import.meta.url));
const D = await import(chemin);

const n = (added, modified, remarks, replies) => ({ added, modified, remarks, replies });

test('rien, ou des zéros : aucune ligne', () => {
  assert.equal(D.whatsNewLabel(null), '');
  assert.equal(D.whatsNewLabel(undefined), '');
  assert.equal(D.whatsNewLabel({}), '');
  assert.equal(D.whatsNewLabel(n(0, 0, 0, 0)), '');
});

test('un seul compteur, au singulier, les autres omis', () => {
  assert.equal(D.whatsNewLabel(n(1, 0, 0, 0)), '1 bloc ajouté');
  assert.equal(D.whatsNewLabel(n(0, 1, 0, 0)), '1 bloc modifié');
  assert.equal(D.whatsNewLabel(n(0, 0, 1, 0)), '1 remarque');
  assert.equal(D.whatsNewLabel(n(0, 0, 0, 1)), '1 réponse');
});

test('pluriels et ordre : ajoutés, modifiés, remarques, réponses', () => {
  assert.equal(D.whatsNewLabel(n(3, 1, 2, 1)),
    '3 blocs ajoutés, 1 bloc modifié, 2 remarques, 1 réponse');
  assert.equal(D.whatsNewLabel(n(3, 0, 0, 2)), '3 blocs ajoutés, 2 réponses');
  assert.equal(D.whatsNewLabel({ modified: 2, replies: 2 }), '2 blocs modifiés, 2 réponses');
});

test('une valeur absente ou illisible compte pour zéro', () => {
  assert.equal(D.whatsNewLabel({ added: 2 }), '2 blocs ajoutés');
  assert.equal(D.whatsNewLabel(n('x', -1, 0, 1)), '1 réponse');
});

test('les compteurs ne lisent que le fil, rangés compris (view=all)', () => {
  assert.equal(D.countersPath(140),
    '/api/v3/ui/documents?limit=200&thread_id=140&view=all');
  assert.equal(D.countersPath(140, 'c1'),
    '/api/v3/ui/documents?limit=200&thread_id=140&view=all&after=c1');
  assert.equal(D.countersPath(140, ''),
    '/api/v3/ui/documents?limit=200&thread_id=140&view=all');
});
