// electrons ride the drawn arc of a vaulted link (network-g5-pure.js, pure)
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { vaultPoint } from '../../sentinel_agora/v2/static/js/network-g5-pure.js';

const A = { x: 0, y: 0, z: 0 }, B = { x: 10, y: 0, z: 0 };

test('without vault the path is the straight segment', () => {
  assert.deepEqual(vaultPoint(A, B, 0.25, 0), { x: 2.5, y: 0, z: 0 });
});
test('ends are the nodes, with or without vault', () => {
  assert.deepEqual(vaultPoint(A, B, 0, 0.3), { x: 0, y: 0, z: 0 });
  assert.deepEqual(vaultPoint(A, B, 1, 0.3), { x: 10, y: 0, z: 0 });
});
test('the middle is raised by half of dist * vault', () => {
  const m = vaultPoint(A, B, 0.5, 0.3);
  assert.equal(m.x, 5); assert.ok(Math.abs(m.y - 1.5) < 1e-9);
});
