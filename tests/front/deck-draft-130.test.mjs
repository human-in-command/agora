// Pure unit tests (#130): only a first draft is left out of the human's lists; a deck back
// in draft for a later round (its author revising it) stays listed.
//
// COMMAND (from the repository root):
//   node --test tests/front/deck-draft-130.test.mjs

import test from 'node:test';
import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const T = await import(fileURLToPath(new URL('../../web/js/all-documents-pure.js', import.meta.url)));

test('a first draft is a draft', () => {
  assert.equal(T.isDraftDocument({ deck_state: 'draft', round: 1 }), true);
  assert.equal(T.isDraftDocument({ deck_state: 'draft' }), true);
  assert.equal(T.isDraftDocument({ state: 'draft' }), true);
});

test('a deck revised in a later round is not hidden as a draft', () => {
  assert.equal(T.isDraftDocument({ deck_state: 'draft', round: 2 }), false);
  assert.equal(T.isDraftDocument({ state: 'draft', round: 7 }), false);
});

test('delivered decks are not drafts', () => {
  assert.equal(T.isDraftDocument({ deck_state: 'ready', round: 1 }), false);
  assert.equal(T.isDraftDocument({ deck_state: 'reviewed', round: 3 }), false);
  assert.equal(T.isDraftDocument(null), false);
});

test('the default list keeps a deck in revision, drops a first draft', () => {
  const items = [
    { id: 1, deck_state: 'draft', round: 1, audience: 'human' },
    { id: 2, deck_state: 'draft', round: 3, audience: 'human' },
    { id: 3, deck_state: 'ready', round: 1, audience: 'human' },
  ];
  assert.deepEqual(T.filterByDocPill(items, '').map((i) => i.id), [2, 3]);
  assert.deepEqual(T.filterByDocPill(items, 'drafts').map((i) => i.id), [1]);
});
