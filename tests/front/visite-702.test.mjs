// Pure unit tests: opening sets the visit of any document — it marks it "ouvert"
// without taking it out of the list. "lu" only comes from filing (`etat: range`), not
// from the visit. Neither DOM nor network.
//
// COMMAND (from the repository root):
//   node --test tests/front/visite-702.test.mjs

import test from 'node:test';
import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const js = (f) => fileURLToPath(new URL(`../../sentinel_agora/v2/static/js/${f}`, import.meta.url));
const P = await import(js('decks-pure.js'));
const D = await import(js('documents-pure.js'));

const VU = '2026-10-30T10:00:00Z';

test('l’ouverture pose la visite, à lire comme à trancher', () => {
  assert.equal(P.visitOnOpen({ nature: 'read' }), true);
  assert.equal(P.visitOnOpen({ nature: 'decide' }), true);
});
test('document inconnu (lecture échouée) : pas de visite', () => {
  assert.equal(P.visitOnOpen(null), false);
});
test('ouvert, pas rangé : il reste « à lire »', () => {
  assert.equal(D.documentSign('read', null, { seen_at: VU, state: 'open', news: {} }, 'document').libelle, 'à lire');
  assert.equal(D.documentSign('read', null, { seen_at: null, state: 'new', news: {} }, 'document').libelle, 'à lire');
});
test('rangé, rien de neuf : « lu »', () => {
  assert.equal(D.documentSign('read', null, { seen_at: VU, state: 'filed', news: {} }, 'document').libelle, 'lu');
});
test('l’état d’un document lu (`etat_humain`) vaut aussi', () => {
  assert.equal(D.documentSign('read', null, { seen_at: VU, human_state: { state: 'open' } }, 'document').libelle, 'à lire');
  assert.equal(D.documentSign('read', null, { seen_at: VU, human_state: { state: 'filed' } }, 'document').libelle, 'lu');
});
test('un serveur d’avant, sans état : la visite dit « lu », comme avant', () => {
  assert.equal(D.documentSign('read', null, { seen_at: VU, news: {} }, 'document').libelle, 'lu');
});
test('« J’ai fini » est le grand bouton d’un assemblage à lire', () => {
  assert.equal(P.doneForm({ nature: 'read' }, []).forme, 'grand');
});
