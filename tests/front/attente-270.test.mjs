// Pure unit tests: the ⏳ line of a message held by a turn in progress — the server
// text, and "remis ✅" when the session reacted ✅ to it.
//
// COMMAND (from the repository root):
//   node --test tests/front/attente-270.test.mjs

import assert from 'node:assert/strict';
import test from 'node:test';
import { fileURLToPath } from 'node:url';

const E = await import(fileURLToPath(new URL(
  '../../sentinel_agora/v2/static/js/events-pure.js', import.meta.url)));

const ligne = (reactions) => ({
  id: 9, kind: 'system', event: 'waiting_turn', thread_id: 1,
  content: '⏳ x est occupée par un tour en cours (depuis 21:30) : msg 5 lui sera remis à la fin du tour',
  event_data: { session: 'x', depuis: '21:30', messages: [5] }, reactions,
});

test('en attente : le texte du serveur, sans étiquette', () => {
  const r = E.eventRendering(ligne([]));
  assert.equal(r.texte, ligne([]).content);
  assert.equal(r.libelle, null);
});

test('remis : « remis ✅ » sur la ligne', () => {
  const r = E.eventRendering(ligne([{ emoji: '✅', count: 1 }]));
  assert.equal(r.libelle, E.DELIVERED_LABEL);
  assert.equal(E.awaitingDelivery(ligne([{ emoji: '👍', count: 1 }])), false);
});
