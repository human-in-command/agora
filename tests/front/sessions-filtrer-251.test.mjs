// on the phone, the "Filtrer" button says what filters the list.
import test from 'node:test';
import assert from 'node:assert/strict';
import { filterButton } from '../../sentinel_agora/v2/static/js/sessions-pure.js';

test('aucun filtre : « Filtrer »', () => {
  assert.deepEqual(filterButton({ recherche: '  ' }), { n: 0, noms: [], libelle: 'Filtrer' });
  assert.equal(filterButton().libelle, 'Filtrer');
});

test('un filtre : son nom', () => {
  assert.equal(filterButton({ machine: 'alien' }).libelle, 'Filtre : alien');
  assert.equal(filterButton({ seuil: 50 }).libelle, 'Filtre : ≥ 50 %');
  assert.equal(filterButton({ terminees: true }).libelle, 'Filtre : terminées');
  assert.equal(filterButton({ recherche: 'une recherche très longue' }).libelle, 'Filtre : « une recherche… »');
});

test('plusieurs : leur nombre, et leurs noms à part', () => {
  const b = filterButton({ machine: 'sentinel', seuil: 75, recherche: 'ci' });
  assert.equal(b.libelle, 'Filtrer · 3');
  assert.deepEqual(b.noms, ['sentinel', '≥ 75 %', '« ci »']);
});
