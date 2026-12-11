// My agents lent to a team sit in that team's quarter of the Network view (network-g5-pure.js).
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { lentTeamOf, lentByTeam, lentPlaces, lentPlan, makeRoomForBite, layoutG5 } from '../../web/js/network-g5-pure.js';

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

test('layoutG5: repeated refreshes with a lending island and displaced neighbors do not drift', () => {
  const b2Sharing = {
    teams: [
      { id: 2, name: 'Studio', peers: [{ handle: 'peer-a', name: 'Peer A', hasMachine: true }] },
      { id: 5, name: 'Ops', peers: [{ handle: 'peer-b', name: 'Peer B', hasMachine: true }] },
    ],
    standalonePeers: [],
    organization: { name: 'Acme' },
  };
  const entry = {
    sessions: [
      { id: 's:a1', repo: 'alpha', travaille: true, pct: 45, isMine: true },
      { id: 's:a2', repo: 'alpha', travaille: false, pct: 30, isMine: true },
      { id: 's:a3', repo: 'alpha', travaille: true, pct: 50, isMine: true, liaisonTeams: [2] },
      { id: 's:b1', repo: 'beta', travaille: true, pct: 40, isMine: true },
      { id: 's:c1', repo: 'gamma', travaille: false, pct: 35, isMine: true },
      { id: 's:d1', repo: 'delta', travaille: false, pct: 25, isMine: true },
      { id: 's:ext1', repo: 'ext', travaille: false, pct: 30, isMine: false, ownerName: 'Peer A' },
    ],
    fils: [
      { id: 't:1', msgs: 5, membres: ['s:a1', 's:b1'], humain: true, shared: false },
      { id: 't:2', msgs: 4, membres: ['s:a3', 's:ext1'], humain: true, shared: true, teamId: 2 },
    ],
    humains: [
      { id: 'h:me', invite: false, teammate: false },
      { id: 'h:peer-a', invite: false, teammate: true, peerName: 'Peer A' },
      { id: 'h:peer-b', invite: false, teammate: true, peerName: 'Peer B' },
    ],
    sharing: b2Sharing,
  };

  const t0 = 1_700_000_000_000;
  const first = layoutG5(entry, { format: 16 / 9, now: t0 });
  assert.ok(first.b2, 'B2 layout must be active');
  // Run N refreshes feeding each pass's memory into the next; positions must be idempotent.
  let cur = first;
  for (let i = 1; i <= 6; i++) {
    cur = layoutG5(entry, { format: 16 / 9, memoire: cur.memoire, now: t0 + i * 20_000 });
    assert.ok(Math.abs(cur.b2.myCircleR - first.b2.myCircleR) < 1e-9, `myCircleR drifted on pass ${i}`);
    assert.ok(Math.abs(cur.b2.rIn - first.b2.rIn) < 1e-9, `rIn drifted on pass ${i}`);
    assert.ok(Math.abs(cur.b2.orgR - first.b2.orgR) < 1e-9, `orgR drifted on pass ${i}`);
    for (const il0 of first.iles) {
      const ilN = cur.iles.find((x) => x.repo === il0.repo);
      assert.ok(Math.hypot(ilN.x - il0.x, ilN.z - il0.z) < 1e-9, `island ${il0.repo} drifted on pass ${i}`);
    }
    for (const [id, p0] of first.sessions) {
      const pN = cur.sessions.get(id);
      assert.ok(Math.hypot(pN.x - p0.x, pN.z - p0.z) < 1e-9, `session ${id} drifted on pass ${i}`);
    }
  }
});

// One thread at a time: nothing else spreads it away from its sessions.
const withThread = (thread) => layoutG5({
  sessions: [
    { id: 's:a1', repo: 'alpha', travaille: true, pct: 45, isMine: true },
    { id: 's:a2', repo: 'alpha', travaille: false, pct: 30, isMine: true },
    { id: 's:a3', repo: 'alpha', travaille: true, pct: 50, isMine: true, liaisonTeams: [2] },
    { id: 's:b1', repo: 'beta', travaille: true, pct: 40, isMine: true },
    { id: 's:ext1', repo: 'ext', travaille: false, pct: 30, isMine: false, ownerName: 'Peer A' },
  ],
  fils: [{ id: 't:1', msgs: 5, humain: false, shared: false, teamId: null, ...thread }],
  humains: [{ id: 'h:me', invite: false, teammate: false }],
  sharing: {
    teams: [{ id: 2, name: 'Studio', peers: [{ handle: 'peer-a', name: 'Peer A', hasMachine: true }] }],
    standalonePeers: [],
    organization: null,
  },
}, { format: 16 / 9 });

const atCenterOf = (d, ids) => {
  const f = d.fils.get('t:1'), ps = ids.map((id) => d.sessions.get(id));
  const mean = (k) => ps.reduce((a, p) => a + p[k], 0) / ps.length;
  assert.ok(Math.hypot(f.x - mean('x'), f.z - mean('z')) < 1e-6, `${ids}: (${f.x}, ${f.z})`);
  return f;
};

test('layoutG5: a private thread one of whose agents is lent to a team stays above its sessions', () => {
  // all of one repository, lent agent included: on its island, at the lowest floor
  for (const membres of [['s:a1', 's:a2', 's:a3'], ['s:a3']]) {
    const d = withThread({ membres });
    const f = atCenterOf(d, membres), island = d.iles.find((i) => i.repo === 'alpha');
    assert.equal(f.y, d.etages.depot);
    assert.ok(Math.hypot(f.x - island.x, f.z - island.z) < island.R);
  }
  // the lent agent and another repository: between the two
  const d = withThread({ membres: ['s:a3', 's:b1'] });
  assert.equal(atCenterOf(d, ['s:a3', 's:b1']).y, d.etages.entre);
});

test('layoutG5: a shared thread, or one with someone else\'s agent, keeps its place on the circle', () => {
  for (const thread of [{ membres: ['s:a1', 's:a3'], shared: true, teamId: 2 }, { membres: ['s:a3', 's:ext1'] }]) {
    const d = withThread(thread), f = d.fils.get('t:1');
    assert.ok(Math.abs(Math.hypot(f.x, f.z) - (d.b2.myCircleR + 12)) < 1e-6);
    assert.equal(f.y, d.etages.entre);
  }
});
