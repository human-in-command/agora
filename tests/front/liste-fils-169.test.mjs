// the poll of the thread list is not stopped by the composer of the open thread.
import test from 'node:test';
import assert from 'node:assert/strict';
import * as N from '../../sentinel_agora/v2/static/js/core-pure.js';

test('Fils : le poll ne protège que la colonne de la liste', () => {
  assert.equal(N.pollZone('threads'), '.thread-side');
});
test('les autres vues protègent la vue entière', () => {
  for (const v of ['reseau', 'sessions', 'machines', 'documents']) assert.equal(N.pollZone(v), null);
});
