// My agents lent to a team sit in that team's quarter of the Network view (network-g5-pure.js).
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { lentTeamOf, lentByTeam, lentPlaces, lentPlan, makeRoomForBite } from '../../web/js/network-g5-pure.js';

const sharing = { teams: [{ id: 2, name: 'Studio' }, { id: 5, name: 'Ops' }] };

test('lentTeamOf: one shown team gives its quarter', () => {
  assert.equal(lentTeamOf({ isMine: true, liaisonTeams: [2] }, sharing, true), 2);
});

test('lentTeamOf: several teams, none shown, someone else\'s agent or no sharing keep the island', () => {
  assert.equal(lentTeamOf({ isMine: true, liaisonTeams: [2, 5] }, sharing, true), null);
  assert.equal(lentTeamOf({ isMine: true, liaisonTeams: [9] }, sharing, true), null);
  assert.equal(lentTeamOf({ isMine: true, liaisonTeams: [] }, sharing, true), null);
  assert.equal(lentTeamOf({ isMine: false, liaisonTeams: [2] }, sharing, true), null);
  assert.equal(lentTeamOf({ isMine: true, liaisonTeams: [2] }, sharing, false), null);
});

test('lentByTeam groups by team, ordered by session id', () => {
  const by = lentByTeam([{ id: 'b', lentTeam: 2 }, { id: 'a', lentTeam: 2 }, { id: 'c', lentTeam: 5 }]);
  assert.deepEqual(by.get(2).map((s) => s.id), ['a', 'b']);
  assert.deepEqual(by.get(5).map((s) => s.id), ['c']);
});

test('lentPlaces: inside the wedge, on its inner edge, one place per agent', () => {
  const q = { rIn: 100, aStart: 0, aEnd: 1, aMid: 0.5 };
  const one = lentPlaces(q, 1);
  assert.equal(one.length, 1);
  assert.ok(Math.abs(Math.atan2(one[0].z, one[0].x) - 0.5) < 1e-9);
  assert.ok(Math.abs(Math.hypot(one[0].x, one[0].z) - 113) < 1e-9);
  const three = lentPlaces(q, 3);
  const angles = three.map((p) => Math.atan2(p.z, p.x));
  assert.ok(angles.every((a) => a >= q.aStart && a <= q.aEnd));
  assert.ok(angles[0] < angles[1] && angles[1] < angles[2]);
});

test('lentPlan: the share inside the quarter follows the share of lent agents, between 1/4 and 1/2', () => {
  const q = { rIn: 800, aMid: 0 };
  const radial = (p) => p.center.x;
  // one lent out of four: a quarter of the diameter is past the inner edge
  const quarter = lentPlan({ R: 100 }, q, 3, 1);
  assert.equal(quarter.share, 0.25);
  assert.ok(Math.abs(quarter.center.x + quarter.R - q.rIn - 2 * 0.25 * quarter.R) < 1e-9);
  // one lent out of ten: bounded below at 1/4 ; all lent: bounded above at 1/2 (center on the edge)
  assert.equal(lentPlan({ R: 100 }, q, 9, 1).share, 0.25);
  const half = lentPlan({ R: 100 }, q, 0, 4);
  assert.equal(half.share, 0.5);
  assert.ok(Math.abs(radial(half) - q.rIn) < 1e-9);
  assert.equal(lentPlan({ R: 100 }, q, 1, 1).share, 0.5);
  assert.ok(Math.abs(lentPlan({ R: 100 }, q, 2, 1).share - 1 / 3) < 1e-9);
});

test('lentPlan: home agents sit outside the quarter, lent agents inside, all within the circle', () => {
  const q = { rIn: 800, aMid: 0 };
  const p = lentPlan({ R: 100 }, q, 3, 1);
  assert.ok(p.lent.x > q.rIn);
  // the home layout (radius R around its point, shrunk) stays inside the circle and outside the quarter
  const far = p.home.x + 100 * p.home.scale;
  assert.ok(far <= p.center.x + p.R);
  assert.ok(p.home.x < q.rIn);
  assert.ok(Math.abs(p.home.x - p.center.x) + 100 * p.home.scale <= p.R);
});

test('makeRoomForBite: covered neighbors move apart, others stay', () => {
  const bite = { x: 100, z: 0, R: 80 };
  const near = { x: 150, z: 20, R: 30 };
  const far = { x: 0, z: 500, R: 30 };
  const moved = makeRoomForBite(bite, [near, far]);
  assert.deepEqual(moved, [near]);
  assert.ok(Math.hypot(near.x - bite.x, near.z - bite.z) >= near.R + bite.R);
  assert.deepEqual([far.x, far.z], [0, 500]);
});

test('makeRoomForBite: neighbors pushed into each other keep clear of each other', () => {
  const bite = { x: 0, z: 0, R: 80 };
  const a = { x: 100, z: 5, R: 40 };
  const b = { x: 100, z: -5, R: 40 };
  makeRoomForBite(bite, [a, b]);
  assert.ok(Math.hypot(a.x - b.x, a.z - b.z) >= a.R + b.R - 1);
  for (const o of [a, b]) assert.ok(Math.hypot(o.x - bite.x, o.z - bite.z) >= o.R + bite.R - 1);
});
