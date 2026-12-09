// Pure unit tests for 3D Network compass orientation (angular barycenter placement
// and non-overlapping circular relaxation for team quarters, teammates, standalone
// peers, and external guests outside the organization ring).
//
// COMMAND (from the repository root):
//   node --test tests/front/reseau-compass-orientation.test.mjs

import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const g5Path = fileURLToPath(new URL('../../web/js/network-g5-pure.js', import.meta.url));
const G = await import(g5Path);

function angularDistance(a, b) {
  return Math.abs(Math.atan2(Math.sin(a - b), Math.cos(a - b)));
}

test('circularMeanAngle handles wrap-around across +/-PI, weights, and cancellation', () => {
  assert.equal(G.circularMeanAngle([]), null);
  assert.equal(G.circularMeanAngle([0, Math.PI]), null);

  // Two angles straddling the +/-PI seam should average near +/-PI, never near 0.
  const seam = G.circularMeanAngle([Math.PI - 0.15, -Math.PI + 0.15]);
  assert.ok(angularDistance(seam, Math.PI) < 1e-6);

  // Weighted average pulls toward the heavier angle.
  const weighted = G.circularMeanAngle([0, Math.PI / 2], [3, 1]);
  assert.ok(weighted > 0 && weighted < Math.PI / 4);
});

test('resolveCompassSlots separates identical targets symmetrically without overlap (including across +/-PI)', () => {
  const gap = 0.24;
  const two = G.resolveCompassSlots([
    { id: 'a', span: 1.0, target: 0.7 },
    { id: 'b', span: 1.0, target: 0.7 },
  ], gap);
  assert.equal(two.length, 2);
  assert.ok(angularDistance(two[0].center, two[1].center) >= 1.0 + gap - 1e-6);
  const mid = G.circularMeanAngle([two[0].center, two[1].center]);
  assert.ok(angularDistance(mid, 0.7) < 1e-6);

  // Three point-like guest slots colliding at the +/-PI seam.
  const seamGuests = G.resolveCompassSlots([
    { id: 'g1', span: 0, target: Math.PI - 0.05 },
    { id: 'g2', span: 0, target: -Math.PI + 0.05 },
    { id: 'g3', span: 0, target: Math.PI },
  ], 0.30);
  for (let i = 0; i < seamGuests.length; i++) {
    assert.ok(angularDistance(seamGuests[i].center, Math.PI) < 0.65);
    for (let j = i + 1; j < seamGuests.length; j++) {
      assert.ok(angularDistance(seamGuests[i].center, seamGuests[j].center) >= 0.30 - 1e-6);
    }
  }
});

test('teammate and team quarter sharing threads with a repo at angle alpha are placed near alpha', () => {
  const sharing = {
    teams: [
      { id: 10, name: 'Alpha Team', peers: [{ handle: 'peer-1', name: 'Peer One', hasMachine: true }] },
      { id: 20, name: 'Beta Team', peers: [{ handle: 'peer-2', name: 'Peer Two', hasMachine: false }] },
    ],
    standalonePeers: [
      { handle: 'peer-solo', name: 'Solo Partner', hasMachine: true },
    ],
    organization: { name: 'Example Org' },
  };

  const d = G.layoutG5({
    sessions: [
      { id: 's:r1', repo: 'repo-east', travaille: true, pct: 50, isMine: true },
      { id: 's:r2', repo: 'repo-west', travaille: false, pct: 40, isMine: true },
      { id: 's:r3', repo: 'repo-south', travaille: true, pct: 35, isMine: true },
      { id: 's:ext1', repo: G.NO_REPOSITORY, travaille: true, pct: 45, isMine: false, ownerName: 'Peer One' },
      { id: 's:ext3', repo: G.NO_REPOSITORY, travaille: false, pct: 30, isMine: false, ownerName: 'Solo Partner' },
    ],
    fils: [
      { id: 't:1', msgs: 10, membres: ['s:r1', 's:ext1'], humain: false, shared: true, teamId: 10 },
      // Human-only teammate (no external session) linked via humains[].fils on repo-west.
      { id: 't:2', msgs: 8, membres: ['s:r2'], humain: true, shared: true, teamId: 20 },
      // Standalone partner sharing with repo-south.
      { id: 't:3', msgs: 6, membres: ['s:r3', 's:ext3'], humain: false, shared: true, teamId: null },
    ],
    humains: [
      { id: 'h:me', invite: false, teammate: false },
      { id: 'h:peer-1', invite: false, teammate: true, peerName: 'Peer One' },
      { id: 'h:peer-2', invite: false, teammate: true, peerName: 'Peer Two', fils: ['t:2'] },
      { id: 'h:peer-solo', invite: false, teammate: true, peerName: 'Solo Partner' },
    ],
    sharing,
  });

  const repoAngle = (name) => {
    const il = d.iles.find((i) => i.repo === name);
    return Math.atan2(il.z, il.x);
  };
  const ang1 = repoAngle('repo-east');
  const ang2 = repoAngle('repo-west');
  const ang3 = repoAngle('repo-south');

  const sat1 = d.b2.satellites.find((s) => s.name === 'Peer One');
  const sat2 = d.b2.satellites.find((s) => s.name === 'Peer Two');
  const sat3 = d.b2.satellites.find((s) => s.name === 'Solo Partner');
  const q10 = d.b2.quarters.find((q) => q.id === 10);
  const q20 = d.b2.quarters.find((q) => q.id === 20);

  // Each team quarter and teammate sits near its shared repo, never opposite.
  assert.ok(angularDistance(q10.aMid, ang1) < 0.45, `q10=${q10.aMid.toFixed(2)} vs repo=${ang1.toFixed(2)}`);
  assert.ok(angularDistance(sat1.angle, ang1) < 0.45);
  assert.ok(angularDistance(q20.aMid, ang2) < 0.45, `q20=${q20.aMid.toFixed(2)} vs repo=${ang2.toFixed(2)}`);
  assert.ok(angularDistance(sat2.angle, ang2) < 0.45);
  assert.ok(angularDistance(sat3.angle, ang3) < 0.45, `sat3=${sat3.angle.toFixed(2)} vs repo=${ang3.toFixed(2)}`);

  // Zero overlap between any two satellite circles.
  for (let i = 0; i < d.b2.satellites.length; i++) {
    for (let j = i + 1; j < d.b2.satellites.length; j++) {
      const a = d.b2.satellites[i];
      const b = d.b2.satellites[j];
      const dist = Math.hypot(a.x - b.x, a.z - b.z);
      assert.ok(dist >= a.r + b.r - 1, `satellites ${a.name} and ${b.name} overlap: dist=${dist.toFixed(1)}`);
    }
  }
});

test('multiple teams sharing the same repo separate cleanly without overlap while staying clustered near alpha', () => {
  const sharing = {
    teams: [
      { id: 1, name: 'Team A', peers: [{ handle: 'p-a', name: 'Member A', hasMachine: true }] },
      { id: 2, name: 'Team B', peers: [{ handle: 'p-b', name: 'Member B', hasMachine: true }] },
      { id: 3, name: 'Team C', peers: [{ handle: 'p-c', name: 'Member C', hasMachine: true }] },
    ],
    standalonePeers: [],
    organization: { name: 'Shared Org' },
  };

  const d = G.layoutG5({
    sessions: [
      { id: 's:hot', repo: 'hot-repo', travaille: true, pct: 60, isMine: true },
      { id: 's:cold', repo: 'cold-repo', travaille: false, pct: 20, isMine: true },
      { id: 's:ea', repo: G.NO_REPOSITORY, travaille: true, pct: 40, isMine: false, ownerName: 'Member A' },
      { id: 's:eb', repo: G.NO_REPOSITORY, travaille: true, pct: 40, isMine: false, ownerName: 'Member B' },
      { id: 's:ec', repo: G.NO_REPOSITORY, travaille: true, pct: 40, isMine: false, ownerName: 'Member C' },
    ],
    fils: [
      { id: 't:a', msgs: 5, membres: ['s:hot', 's:ea'], humain: false, shared: true, teamId: 1 },
      { id: 't:b', msgs: 5, membres: ['s:hot', 's:eb'], humain: false, shared: true, teamId: 2 },
      { id: 't:c', msgs: 5, membres: ['s:hot', 's:ec'], humain: false, shared: true, teamId: 3 },
    ],
    humains: [
      { id: 'h:me', invite: false, teammate: false },
      { id: 'h:p-a', invite: false, teammate: true, peerName: 'Member A' },
      { id: 'h:p-b', invite: false, teammate: true, peerName: 'Member B' },
      { id: 'h:p-c', invite: false, teammate: true, peerName: 'Member C' },
    ],
    sharing,
  });

  const hotIsland = d.iles.find((i) => i.repo === 'hot-repo');
  const alpha = Math.atan2(hotIsland.z, hotIsland.x);

  // Combined circular mean of the 3 quarters sits right on alpha.
  const clusterMean = G.circularMeanAngle(d.b2.quarters.map((q) => q.aMid));
  assert.ok(angularDistance(clusterMean, alpha) < 0.15, `clusterMean=${clusterMean.toFixed(2)} vs alpha=${alpha.toFixed(2)}`);

  // All 3 quarters are strictly disjoint.
  for (let i = 0; i < d.b2.quarters.length; i++) {
    for (let j = i + 1; j < d.b2.quarters.length; j++) {
      const a = d.b2.quarters[i];
      const b = d.b2.quarters[j];
      const minSep = (a.aEnd - a.aStart) / 2 + (b.aEnd - b.aStart) / 2;
      assert.ok(
        angularDistance(a.aMid, b.aMid) >= minSep + 0.1,
        `quarters ${a.name} and ${b.name} overlap`,
      );
    }
  }

  // Zero overlapping satellite circles.
  for (let i = 0; i < d.b2.satellites.length; i++) {
    for (let j = i + 1; j < d.b2.satellites.length; j++) {
      const a = d.b2.satellites[i];
      const b = d.b2.satellites[j];
      assert.ok(Math.hypot(a.x - b.x, a.z - b.z) >= a.r + b.r - 1);
    }
  }
});

test('external guests stay strictly outside orgR and orient at the barycenter of their repos without overlapping', () => {
  const sharing = {
    teams: [
      { id: 1, name: 'Core', peers: [{ handle: 'p-1', name: 'Core Member', hasMachine: true }] },
    ],
    standalonePeers: [],
    organization: { name: 'Example Org' },
  };

  const d = G.layoutG5({
    sessions: [
      { id: 's:a', repo: 'alpha-repo', travaille: true, pct: 50, isMine: true },
      { id: 's:b', repo: 'beta-repo', travaille: false, pct: 35, isMine: true },
      { id: 's:c', repo: 'gamma-repo', travaille: true, pct: 45, isMine: true },
      { id: 's:ext', repo: G.NO_REPOSITORY, travaille: true, pct: 30, isMine: false, ownerName: 'Core Member' },
    ],
    fils: [
      { id: 't:shared', msgs: 5, membres: ['s:a', 's:ext'], humain: false, shared: true, teamId: 1 },
      { id: 't:beta', msgs: 4, membres: ['s:b'], humain: true, shared: false },
      { id: 't:gamma', msgs: 4, membres: ['s:c'], humain: true, shared: false },
    ],
    humains: [
      { id: 'h:me', invite: false, teammate: false },
      { id: 'h:p-1', invite: false, teammate: true, peerName: 'Core Member' },
      // Three guests on beta-repo, plus one guest on gamma-repo.
      { id: 'h:guest-b1', invite: true, teammate: false, fils: ['t:beta'] },
      { id: 'h:guest-b2', invite: true, teammate: false, fils: ['t:beta'] },
      { id: 'h:guest-b3', invite: true, teammate: false, fils: ['t:beta'] },
      { id: 'h:guest-g1', invite: true, teammate: false, fils: ['t:gamma'] },
    ],
    sharing,
  });

  const betaIsland = d.iles.find((i) => i.repo === 'beta-repo');
  const gammaIsland = d.iles.find((i) => i.repo === 'gamma-repo');
  const beta = Math.atan2(betaIsland.z, betaIsland.x);
  const gamma = Math.atan2(gammaIsland.z, gammaIsland.x);

  const guestIds = ['h:guest-b1', 'h:guest-b2', 'h:guest-b3', 'h:guest-g1'];
  const guestPos = guestIds.map((id) => ({ id, ...d.humains.get(id) }));

  // Every guest sits strictly OUTSIDE orgR.
  for (const g of guestPos) {
    const r = Math.hypot(g.x, g.z);
    assert.ok(r > d.b2.orgR + 30, `guest ${g.id} radius ${r.toFixed(1)} not outside orgR=${d.b2.orgR.toFixed(1)}`);
  }

  // Single guest on gamma-repo is oriented right near gamma.
  const gGamma = d.humains.get('h:guest-g1');
  const gGammaAng = Math.atan2(gGamma.z, gGamma.x);
  assert.ok(angularDistance(gGammaAng, gamma) < 0.25, `guest-g1=${gGammaAng.toFixed(2)} vs gamma=${gamma.toFixed(2)}`);

  // Three guests on beta-repo cluster around beta and never overlap.
  const betaGuestAngs = ['h:guest-b1', 'h:guest-b2', 'h:guest-b3'].map((id) => {
    const p = d.humains.get(id);
    return Math.atan2(p.z, p.x);
  });
  const betaClusterMean = G.circularMeanAngle(betaGuestAngs);
  assert.ok(angularDistance(betaClusterMean, beta) < 0.2, `betaCluster=${betaClusterMean.toFixed(2)} vs beta=${beta.toFixed(2)}`);
  for (let i = 0; i < guestPos.length; i++) {
    for (let j = i + 1; j < guestPos.length; j++) {
      const ai = Math.atan2(guestPos[i].z, guestPos[i].x);
      const aj = Math.atan2(guestPos[j].z, guestPos[j].x);
      assert.ok(angularDistance(ai, aj) >= 0.24, `guests ${guestPos[i].id} and ${guestPos[j].id} too close`);
    }
  }
});

// A view with three islands and guests, with or without teams (`sharing`).
function guestScene(sharing) {
  return {
    sessions: [
      { id: 's:a', repo: 'alpha-repo', travaille: true, pct: 50 },
      { id: 's:b', repo: 'beta-repo', travaille: false, pct: 35 },
      { id: 's:c', repo: 'gamma-repo', travaille: true, pct: 45 },
    ],
    fils: [
      { id: 't:beta', msgs: 4, membres: ['s:b'], humain: true },
      { id: 't:wide', msgs: 2, membres: ['s:a', 's:c'], humain: true },
      { id: 't:talk', msgs: 3, membres: [], humain: true },
    ],
    humains: [
      { id: 'h:me', invite: false, teammate: false },
      { id: 'h:guest-1', invite: true, teammate: false, fils: ['t:beta'] },
      { id: 'h:guest-2', invite: true, teammate: false, fils: ['t:beta'] },
      { id: 'h:guest-3', invite: true, teammate: false, fils: ['t:talk'] },
      { id: 'h:guest-4', invite: true, teammate: false, fils: [] },
    ],
    ...(sharing ? { sharing } : {}),
  };
}
const GUEST_IDS = ['h:guest-1', 'h:guest-2', 'h:guest-3', 'h:guest-4'];
const guestPositions = (d) => GUEST_IDS.map((id) => d.humains.get(id));

test('without a team ring, guests sit at the edge of the islands, whether teams are absent or hidden', () => {
  const absent = G.layoutG5(guestScene(null));
  const hidden = G.layoutG5(guestScene({ teams: [], standalonePeers: [], organization: { name: 'Example Org' } }));
  const shown = G.layoutG5(guestScene({
    teams: [{ id: 1, name: 'Core', peers: [{ handle: 'p-1', name: 'Core Member' }] }],
    standalonePeers: [], organization: { name: 'Example Org' },
  }));
  assert.equal(absent.b2, undefined);
  assert.deepEqual(guestPositions(hidden), guestPositions(absent));

  // The ring: where the team quarters begin when a team is shown, outside every island.
  const ringR = shown.b2.rIn;
  for (const i of absent.iles) assert.ok(Math.hypot(i.x, i.z) + i.R < ringR);
  const angles = guestPositions(absent).map((p) => {
    assert.ok(Math.abs(Math.hypot(p.x, p.z) - ringR) < 1e-6, `guest at ${Math.hypot(p.x, p.z)}, ring ${ringR}`);
    return Math.atan2(p.z, p.x);
  });
  for (let i = 0; i < angles.length; i++) {
    for (let j = i + 1; j < angles.length; j++) assert.ok(angularDistance(angles[i], angles[j]) >= 0.24);
  }
  // Towards the island of their thread.
  const beta = absent.iles.find((i) => i.repo === 'beta-repo');
  const pair = G.circularMeanAngle(angles.slice(0, 2));
  assert.ok(angularDistance(pair, Math.atan2(beta.z, beta.x)) < 0.3);

  // Teams shown: the guests stay beyond them, as before.
  for (const p of guestPositions(shown)) assert.ok(Math.hypot(p.x, p.z) > shown.b2.orgR + 30);
});

test('without a team ring, guests do not drift from one refresh to the next', () => {
  const first = G.layoutG5(guestScene(null), { now: 1000 });
  let memoire = first.memoire;
  for (let k = 1; k <= 5; k++) {
    const input = guestScene(null);
    input.humains.reverse();
    for (const f of input.fils) f.msgs += k * 7;   // messages resize the threads
    const d = G.layoutG5(input, { memoire, now: 1000 + k * 20000 });
    memoire = d.memoire;
    guestPositions(d).forEach((p, i) => {
      const q = guestPositions(first)[i];
      assert.ok(Math.hypot(p.x - q.x, p.z - q.z) < 1e-6, `${GUEST_IDS[i]} drifts at refresh ${k}`);
      assert.equal(p.y, q.y);
    });
  }
});

test('solo view (no teams, no guests) remains 100% unchanged and omits b2', () => {
  const input = {
    sessions: [
      { id: 's:1', repo: 'app', travaille: true, pct: 50 },
      { id: 's:2', repo: 'api', travaille: false, pct: 30 },
    ],
    fils: [{ id: 't:1', msgs: 4, membres: ['s:1', 's:2'], humain: false }],
    humains: [{ id: 'h:me', invite: false }],
  };
  const d1 = G.layoutG5(input);
  const d2 = G.layoutG5(input);
  assert.equal(d1.b2, undefined);
  assert.deepEqual([...d1.sessions], [...d2.sessions]);
  assert.deepEqual(d1.iles, d2.iles);
});
