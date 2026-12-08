// My agents lent to a team sit in that team's quarter of the Network view (network-g5-pure.js).
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { lentTeamOf, lentByTeam, lentPlaces } from '../../web/js/network-g5-pure.js';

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
