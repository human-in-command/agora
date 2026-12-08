// My agents lent to a team sit in that team's quarter of the Network view (network-g5-pure.js).
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { lentTeamOf, lentByTeam, lentPlaces, lentStretch, capsuleOutline, outlineBand } from '../../web/js/network-g5-pure.js';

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

test('lentStretch: a free corridor gives a circle around the lent agents', () => {
  const st = lentStretch({ x: 0, z: 0, R: 40 }, [{ x: 200, z: 0 }, { x: 200, z: 20 }], [{ x: 0, z: 300, R: 40 }]);
  assert.ok(st);
  assert.equal(st.x, 200);
  assert.equal(st.z, 10);
  assert.ok(st.R >= 16 && st.R <= 24);
});

test('lentStretch: an island in the corridor, no agents or a circle already holding the other: null', () => {
  const agents = [{ x: 200, z: 0 }];
  assert.equal(lentStretch({ x: 0, z: 0, R: 40 }, agents, [{ x: 100, z: 10, R: 30 }]), null);
  assert.equal(lentStretch({ x: 0, z: 0, R: 40 }, [], []), null);
  assert.equal(lentStretch({ x: 0, z: 0, R: 80 }, [{ x: 10, z: 0 }], []), null);
});

test('capsuleOutline: encloses both circles and is null when one holds the other', () => {
  const pts = capsuleOutline({ x: 0, z: 0, R: 40 }, { x: 200, z: 0, R: 20 });
  assert.ok(pts.length > 90);
  const xs = pts.map((p) => p.x);
  assert.ok(Math.min(...xs) <= -39.9 && Math.max(...xs) >= 219.9);
  assert.ok(pts.every((p) => Math.abs(p.z) <= 40.0001));
  assert.equal(capsuleOutline({ x: 0, z: 0, R: 80 }, { x: 10, z: 0, R: 20 }), null);
});

test('outlineBand: one quad per outline segment, band inside the outline', () => {
  const pts = capsuleOutline({ x: 0, z: 0, R: 40 }, { x: 200, z: 0, R: 20 }, 8);
  const band = outlineBand(pts, 2);
  assert.equal(band.pos.length, pts.length * 4);
  assert.equal(band.idx.length, pts.length * 6);
  const cx = pts.reduce((m, p) => m + p.x, 0) / pts.length, cz = pts.reduce((m, p) => m + p.z, 0) / pts.length;
  for (let i = 0; i < pts.length; i++) {
    const out = Math.hypot(band.pos[i * 4] - cx, band.pos[i * 4 + 1] - cz);
    const inn = Math.hypot(band.pos[i * 4 + 2] - cx, band.pos[i * 4 + 3] - cz);
    assert.ok(inn < out);
  }
});
