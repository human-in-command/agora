// the threads of the Network view on three floors (network-g5-pure.js).
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { layoutG5, threadFloor, floorHeights } from '../../sentinel_agora/v2/static/js/network-g5-pure.js';

test('la règle : l’humain en haut, entre dépôts au milieu, un seul dépôt en bas (inversés)', () => {
  assert.equal(threadFloor(true, 2), 'humain');
  assert.equal(threadFloor(true, 1), 'humain');
  assert.equal(threadFloor(true, 0), 'humain');
  assert.equal(threadFloor(false, 1), 'depot');
  assert.equal(threadFloor(false, 0), 'depot');
  assert.equal(threadFloor(false, 3), 'entre');
  const e = floorHeights();
  assert.ok(e.humain > e.entre && e.entre > e.depot);
  assert.deepEqual([e.depot, e.entre, e.humain], [70, 100, 130]);   // inverted
});

test('chaque fil est posé à la hauteur de son étage', () => {
  const sessions = [
    { id: 'a0', repo: 'a', pct: 50 }, { id: 'a1', repo: 'a', pct: 10 }, { id: 'b0', repo: 'b', pct: 90 },
  ];
  const fils = [
    { id: 'clara', msgs: 3, membres: ['a0', 'b0'], humain: true },
    { id: 'interne', msgs: 3, membres: ['a0', 'a1'], humain: false },
    { id: 'pont', msgs: 3, membres: ['a1', 'b0'], humain: false },
  ];
  const d = layoutG5({ sessions, fils, humains: [{ id: 'h' }] });
  assert.equal(d.fils.get('clara').y, d.etages.humain);
  assert.equal(d.fils.get('interne').y, d.etages.depot);
  assert.equal(d.fils.get('pont').y, d.etages.entre);
  assert.equal(d.fils.get('pont').y > d.fils.get('interne').y, true);   // between repositories higher than a single repository
  assert.equal(d.etages.depot, d.etage);
});
