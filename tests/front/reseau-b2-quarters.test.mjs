// Pure unit tests for Maquette B2 (Team Quarters & Per-Person Satellite Circles)
// in share-pure.js and network-g5-pure.js.
//
// COMMAND (from the repository root):
//   node --test tests/front/reseau-b2-quarters.test.mjs

import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const sharePath = fileURLToPath(new URL('../../web/js/share-pure.js', import.meta.url));
const g5Path = fileURLToPath(new URL('../../web/js/network-g5-pure.js', import.meta.url));
const S = await import(sharePath);
const G = await import(g5Path);

function angularDistance(a, b) {
  return Math.abs(Math.atan2(Math.sin(a - b), Math.cos(a - b)));
}

test('solo mode: collectB2SharingModel returns null and layoutG5 omits b2', () => {
  const soloOv = {
    sharing: { active: false },
    liaisons: [],
    teams: [{ id: 1, name: 'General', is_default: true, members: [{ user_id: 1, display_name: 'Owner', is_me: true }], agents: [], shared_threads: [] }],
  };
  assert.equal(S.collectB2SharingModel(soloOv, [], []), null);

  const d = G.layoutG5({
    sessions: [
      { id: 's:a', repo: 'app', travaille: true, pct: 40 },
      { id: 's:b', repo: 'api', travaille: false, pct: 25 },
    ],
    fils: [{ id: 't:1', msgs: 5, membres: ['s:a', 's:b'], humain: false }],
    humains: [{ id: 'h:me', invite: false }],
  });
  assert.equal(d.b2, undefined);
  assert.equal(d.iles.length, 2);
});

test('collectB2SharingModel deduplicates multi-team members and detects standalone cross-team peers', () => {
  const ov = {
    sharing: { active: true },
    organizations: [{ id: 1, name: 'Acme Corp', member_count: 6, team_count: 2 }],
    teams: [
      {
        id: 1, name: 'General', organization_name: 'Acme Corp', is_default: true,
        members: [{ user_id: 1, display_name: 'Me', is_me: true }],
        agents: [], shared_threads: [],
      },
      {
        id: 2, name: 'Product', organization_name: 'Acme Corp', is_default: false,
        members: [
          { user_id: 1, display_name: 'Me', is_me: true, has_machine: true },
          { user_id: 2, display_name: 'Peer A', is_me: false, has_machine: true },
          { user_id: 3, display_name: 'Peer B', is_me: false, has_machine: false },
        ],
        agents: [{ agent_id: 10, name: 'helper-a', owner_display_name: 'Peer A', is_mine: false }],
        shared_threads: [{ id: 100, subject: 'Release', state: 'open' }],
      },
      {
        id: 3, name: 'Core', organization_name: 'Acme Corp', is_default: false,
        members: [
          { user_id: 1, display_name: 'Me', is_me: true, has_machine: true },
          { user_id: 2, display_name: 'Peer A', is_me: false, has_machine: true },
          { user_id: 4, display_name: 'Peer C', is_me: false, has_machine: true },
        ],
        agents: [{ agent_id: 11, name: 'helper-c', owner_display_name: 'Peer C', is_mine: false }],
        shared_threads: [
          { id: 101, subject: 'Failover', state: 'open' },
          { id: 102, subject: 'CI', state: 'open' },
        ],
      },
    ],
  };
  const sessions = [
    { code: 'my1', is_mine: true, repo: 'billing' },
    { code: 'extA1', is_mine: false, owner_display_name: 'Peer A', repo: '' },
    { code: 'extC1', is_mine: false, owner_display_name: 'Peer C', repo: '' },
    { code: 'extX1', is_mine: false, owner_display_name: 'Cross Peer', repo: '' },
  ];
  const threads = [
    { id: 100, team_id: 2, state: 'open', sessions: [{ code: 'my1' }, { code: 'extA1' }] },
    { id: 101, team_id: 3, state: 'open', sessions: [{ code: 'my1' }, { code: 'extA1' }, { code: 'extC1' }] },
    { id: 102, team_id: 3, state: 'open', sessions: [{ code: 'my1' }, { code: 'extA1' }] },
    { id: 103, team_id: null, state: 'open', sharing: { team: { id: 99, name: 'Other' } }, sessions: [{ code: 'my1' }, { code: 'extX1' }] },
  ];

  const model = S.collectB2SharingModel(ov, sessions, threads);
  assert.ok(model);
  // Default team excluded when named teams exist.
  assert.deepEqual(model.teams.map((t) => t.name), ['Product', 'Core']);
  // Peer A belongs to both Product (1 shared thread) and Core (2 shared threads) -> assigned once to Core.
  const peerA = model.peers.find((p) => p.name === 'Peer A');
  assert.equal(peerA.primaryTeamId, 3);
  assert.equal(model.teams[0].peers.some((p) => p.name === 'Peer A'), false);
  assert.equal(model.teams[1].peers.some((p) => p.name === 'Peer A'), true);
  // Cross Peer is not in any of my teams -> standalone peer.
  assert.equal(model.standalonePeers.length, 1);
  assert.equal(model.standalonePeers[0].name, 'Cross Peer');
  assert.equal(model.standalonePeers[0].standalone, true);
  assert.equal(model.organization.name, 'Acme Corp');
});

test('layoutG5 B2 mode: excludes external sessions from islands, places satellites, bridges, quarters, and external guests', () => {
  const sharing = {
    teams: [
      {
        id: 2, name: 'Product',
        peers: [
          { handle: 'teammate-2', name: 'Peer A', hasMachine: true },
          { handle: 'teammate-3', name: 'Peer B', hasMachine: false },
        ],
      },
      {
        id: 3, name: 'Core',
        peers: [
          { handle: 'teammate-4', name: 'Peer C', hasMachine: true },
        ],
      },
    ],
    standalonePeers: [
      { handle: 'peer-cross', name: 'Cross Peer', hasMachine: true },
    ],
    organization: { name: 'Acme Corp' },
  };

  const d = G.layoutG5({
    sessions: [
      { id: 's:my1', repo: 'billing', travaille: true, pct: 55, isMine: true },
      { id: 's:my2', repo: 'web', travaille: false, pct: 30, isMine: true },
      { id: 's:ext1', repo: G.NO_REPOSITORY, travaille: true, pct: 40, isMine: false, ownerName: 'Peer A' },
      { id: 's:ext2', repo: G.NO_REPOSITORY, travaille: false, pct: 20, isMine: false, ownerName: 'Peer A' },
      { id: 's:ext3', repo: G.NO_REPOSITORY, travaille: true, pct: 35, isMine: false, ownerName: 'Cross Peer' },
    ],
    fils: [
      { id: 't:1', msgs: 6, membres: ['s:my1', 's:my2'], humain: false, shared: false },
      { id: 't:2', msgs: 8, membres: ['s:my1', 's:ext1', 's:ext2'], humain: true, shared: true, teamId: 2 },
      { id: 't:3', msgs: 4, membres: ['s:my2', 's:ext3'], humain: false, shared: true, teamId: null },
      { id: 't:4', msgs: 3, membres: ['s:my1'], humain: true, shared: false },
    ],
    humains: [
      { id: 'h:me', invite: false, teammate: false },
      { id: 'h:teammate-2', invite: false, teammate: true, peerName: 'Peer A' },
      { id: 'h:teammate-3', invite: false, teammate: true, peerName: 'Peer B' },
      { id: 'h:teammate-4', invite: false, teammate: true, peerName: 'Peer C' },
      { id: 'h:peer-cross', invite: false, teammate: true, peerName: 'Cross Peer' },
      { id: 'h:guest-1', invite: true, teammate: false, fils: ['t:4'] },
    ],
    sharing,
  });

  assert.ok(d.b2);
  // Rule 3: ZERO NO_REPOSITORY island for external sessions.
  assert.deepEqual(d.iles.map((il) => il.repo).sort(), ['billing', 'web']);
  assert.equal(d.iles.some((il) => il.repo === G.NO_REPOSITORY), false);

  // Rule 1: Me at the center, my islands inside myCircleR.
  const me = d.humains.get('h:me');
  assert.equal(me.x, 0);
  assert.equal(me.z, 0);
  for (const il of d.iles) {
    assert.ok(Math.hypot(il.x, il.z) + il.R < d.b2.myCircleR);
  }

  // Rule 2 & 3: Each peer at their satellite circle, external sessions inside their owner's satellite circle.
  const satA = d.b2.satellites.find((s) => s.name === 'Peer A');
  const satB = d.b2.satellites.find((s) => s.name === 'Peer B');
  const satX = d.b2.satellites.find((s) => s.name === 'Cross Peer');
  assert.ok(satA && satB && satX);
  assert.equal(satB.agentCount, 0);
  assert.equal(satX.standalone, true);

  const pA = d.humains.get('h:teammate-2');
  assert.ok(Math.hypot(pA.x - satA.x, pA.z - satA.z) < 1e-6);
  for (const sid of ['s:ext1', 's:ext2']) {
    const sp = d.sessions.get(sid);
    assert.ok(Math.hypot(sp.x - satA.x, sp.z - satA.z) < satA.r);
  }
  const spX = d.sessions.get('s:ext3');
  assert.ok(Math.hypot(spX.x - satX.x, spX.z - satX.z) < satX.r);

  // Rule 4: Shared thread diamond perched near myCircleR along vector toward Peer A's satellite circle.
  const th2 = d.fils.get('t:2');
  const th2Dist = Math.hypot(th2.x, th2.z);
  assert.ok(th2Dist > d.b2.myCircleR - 25 && th2Dist < d.b2.myCircleR + 45);
  assert.ok(angularDistance(Math.atan2(th2.z, th2.x), satA.angle) < 0.35);

  // Rule 5: Two team quarters are strictly disjoint.
  assert.equal(d.b2.quarters.length, 2);
  const [q0, q1] = d.b2.quarters;
  assert.ok(q0.rIn > d.b2.myCircleR);
  assert.ok(q0.rOut < d.b2.orgR);
  const minCenterSep = (q0.aEnd - q0.aStart) / 2 + (q1.aEnd - q1.aStart) / 2;
  assert.ok(angularDistance(q0.aMid, q1.aMid) > minCenterSep + 0.15);

  // Rule 7: External guest sits strictly OUTSIDE orgR.
  const guest = d.humains.get('h:guest-1');
  assert.ok(Math.hypot(guest.x, guest.z) > d.b2.orgR + 30);
});

test('layoutB2Perimeter handles 3+ teams cleanly and uses two-tier staggered arc for > 6 people with zero overlap', () => {
  const manyPeers = Array.from({ length: 9 }, (_, i) => ({
    handle: `p-${i}`, name: `Person ${i}`, hasMachine: true,
  }));
  const b2 = G.layoutB2Perimeter(240, {
    teams: [
      { id: 1, name: 'Core', peers: manyPeers },
      { id: 2, name: 'Product', peers: [{ handle: 'a', name: 'Alpha' }, { handle: 'b', name: 'Beta' }] },
      { id: 3, name: 'Ops', peers: [{ handle: 'c', name: 'Gamma' }] },
    ],
    standalonePeers: [],
    organization: { name: 'Big Corp' },
  });

  assert.equal(b2.quarters.length, 3);
  assert.equal(b2.twoTiers, true);
  // All 3 quarters strictly disjoint in angular order.
  for (let i = 0; i < b2.quarters.length - 1; i++) {
    assert.ok(b2.quarters[i].aEnd < b2.quarters[i + 1].aStart);
  }
  // Zero overlapping satellite circles across all 12 people.
  for (let i = 0; i < b2.satellites.length; i++) {
    for (let j = i + 1; j < b2.satellites.length; j++) {
      const a = b2.satellites[i], b = b2.satellites[j];
      const dist = Math.hypot(a.x - b.x, a.z - b.z);
      assert.ok(dist >= a.r + b.r - 1, `satellites ${a.name} and ${b.name} overlap: dist=${dist.toFixed(1)}, min=${a.r + b.r}`);
    }
  }
});
