// Pure unit tests: the dots of a machine's sphere (machine-sphere-pure.js — neither DOM nor
// network).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const S = await import(fileURLToPath(new URL('../../web/js/machine-sphere-pure.js', import.meta.url)));

const sessions = (n, working = []) => Array.from({ length: n }, (_, i) => ({ session_id: i + 1, busy: working.includes(i + 1) }));
const busy = (s) => s.busy;
const count = (rings, f = () => true) => rings.reduce((n, r) => n + r.dots.filter(f).length, 0);

test('ringShares: every dot has a place, few of them share one ring', () => {
  for (const n of [0, 1, 4, 10, 11, 12, 13, 37, 67, 100, 160]) assert.equal(S.ringShares(n).reduce((a, x) => a + x, 0), n, String(n));
  assert.deepEqual(S.ringShares(4), [0, 0, 4, 0]);
  const many = S.ringShares(67);
  assert.ok(many.every((x, i) => i === 0 || x >= many[i - 1]), 'the outer ring carries the most');
});

test('sphereRings: one dot per session, lit when it works, on its ring', () => {
  const rings = S.sphereRings(sessions(67, [3, 9, 40]), busy);
  assert.equal(count(rings), 67);
  assert.equal(count(rings, (d) => d.busy), 3);
  for (const r of rings) for (const d of r.dots) assert.ok(Math.abs(Math.hypot(d.x, d.y) - r.radius) < 1e-9);
  assert.deepEqual(S.sphereRings([], busy), []);
  assert.deepEqual(S.sphereRings(null, busy), []);
  assert.equal(S.sphereRings(sessions(4), busy).length, 1);
});

test('sphereRings: a session keeps its place whatever the order it is read in', () => {
  const l = sessions(40, [7]);
  assert.deepEqual(S.sphereRings([...l].reverse(), busy), S.sphereRings(l, busy));
});

test('sphereRings: beyond the most dots, those at work stay', () => {
  const rings = S.sphereRings(sessions(S.MOST_DOTS + 40, [S.MOST_DOTS + 39]), busy);
  assert.equal(count(rings), S.MOST_DOTS);
  assert.equal(count(rings, (d) => d.busy), 1);
});

test('turnPhase: a ring drawn again stands where it was', () => {
  assert.equal(S.turnPhase(120, 0), -0);
  assert.equal(S.turnPhase(120, 130000), -10);
});
