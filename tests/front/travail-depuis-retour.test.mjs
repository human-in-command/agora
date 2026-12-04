// a review deck reopened after the human's feedback only shows what is new — each
// block under its section title, sections without anything new disappear. Pure.
//
// COMMAND (from the repository root):
//   node --test tests/front/travail-depuis-retour.test.mjs

import test from 'node:test';
import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const T = await import(fileURLToPath(new URL(
  '../../sentinel_agora/v2/static/js/decks-pure.js', import.meta.url)));

const sec = (id) => ({ id, type: 'section', contenu: `## S${id}` });
const b = (id) => ({ id, type: 'texte', contenu: `bloc ${id}`, statut: 'a_voir' });
const ids = (l) => l.map((x) => x.id);

test('le neuf seul, sous sa section ; une section sans neuf disparaît', () => {
  const blocs = [b(1), sec(2), b(3), sec(4), b(5), b(6)];
  assert.deepEqual(ids(T.onlyNew(blocs, [5])), [4, 5]);
  assert.deepEqual(ids(T.onlyNew(blocs, [1, 6])), [1, 4, 6]);
});

test('une section neuve reste, même sans bloc ; rien de neuf : rien', () => {
  const blocs = [b(1), sec(2)];
  assert.deepEqual(ids(T.onlyNew(blocs, [2])), [2]);
  assert.deepEqual(T.onlyNew(blocs, []), []);
});
