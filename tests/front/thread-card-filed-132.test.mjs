// Pure unit tests (#132): filing takes a document out of "For you", never out of the
// thread's documents card; the card's "Filed (N)" fold lists the filed ones.
//
// COMMAND (from the repository root):
//   node --test tests/front/thread-card-filed-132.test.mjs

import test from 'node:test';
import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const D = await import(fileURLToPath(new URL('../../web/js/documents-pure.js', import.meta.url)));
const I = await import(fileURLToPath(new URL('../../web/js/i18n-pure.js', import.meta.url)));

test('a filed deck goes to the filed group of the card, not out of it', () => {
  const lines = [
    { cle: 't1', id: 1, genre: 'travail', nature: 'decide', audience: 'human', human_state: { state: 'filed', comment: 'decided' } },
    { cle: 't2', id: 2, genre: 'travail', nature: 'read', audience: 'human', human_state: { state: 'open' } },
    { cle: 't3', id: 3, genre: 'travail', nature: 'read', audience: 'human', archived_at: '2026-12-09T10:00:00Z' },
  ];
  const cl = D.classifyCard(lines);
  assert.deepEqual(cl.pourToi.map((l) => l.id), [2]);
  assert.deepEqual(cl.ranges.map((l) => l.id), [1, 3]);
});

test('the fold is labelled in both languages', () => {
  assert.equal(I.translate('fr', 'docs.card_filed', { n: 2 }), 'Rangés (2)');
  assert.equal(I.translate('en', 'docs.card_filed', { n: 2 }), 'Filed (2)');
});
