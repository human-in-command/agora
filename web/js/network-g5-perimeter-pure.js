// @ts-check
/*
 * Odea v2 — network-g5-perimeter-pure.js: the B2 perimeter: the compass layout of the outer sessions, the lent agents (which team, which places, the plan of a straddling island). It reads the measures and the angles: layer 2.
 *
 * Pure logic: neither DOM nor network.
 */

import { angularDiff, resolveCompassSlots } from './network-g5-angles-pure.js';
import { G5, cmp } from './network-g5-measures-pure.js';

export function normKey(raw) {
  return String(raw || '').trim().toLowerCase();
}

/**
 * Pure perimeter layout for multi-person sharing (Team Quarters & Per-Person Satellite
 * Circles):
 * - My own islands stay inside `myCircleR`;
 * - Each team I belong to gets a disjoint annular sector quarter `[aStart, aEnd]` between
 *   `rIn` and `rOut` with clean gaps between wedges, oriented toward the angular barycenter
 *   of its shared threads when target angles are provided;
 * - Each other person sits at the center of their own small satellite circle (`satR`),
 *   arranged along an arc (or staggered two-tier arc when > 6 people or tight arc)
 *   so circles never overlap;
 * - Standalone peers (not in any of my teams) sit on the perimeter outside any team quarter,
 *   oriented toward their own shared-thread barycenter when available;
 * - The organization outer dotted ring sits at `orgR` enclosing all quarters and peers.
 */
export function layoutB2Perimeter(myCircleR, sharing, extSessions = [], targets = null) {
  const teams = Array.isArray(sharing && sharing.teams) ? sharing.teams : [];
  const standalonePeers = Array.isArray(sharing && sharing.standalonePeers) ? sharing.standalonePeers : [];
  const teamAngles = targets && targets.teamAngles instanceof Map ? targets.teamAngles : null;
  const peerAngles = targets && targets.peerAngles instanceof Map ? targets.peerAngles : null;

  const peerTargetAngle = (p) => {
    if (!peerAngles || !p) return null;
    const byName = p.name ? peerAngles.get(normKey(p.name)) : undefined;
    if (Number.isFinite(byName)) return byName;
    const byHandle = p.handle ? peerAngles.get(normKey(p.handle)) : undefined;
    if (Number.isFinite(byHandle)) return byHandle;
    return null;
  };

  // Count external sessions per normalized owner name to size satellite circles cleanly.
  const extCountByOwner = new Map();
  for (const s of extSessions || []) {
    const k = normKey(s && s.ownerName);
    if (k) extCountByOwner.set(k, (extCountByOwner.get(k) || 0) + 1);
  }
  const maxAgents = Math.max(0, ...extCountByOwner.values());
  const r = { ...G5, ...((targets && targets.r) || {}) };
  const satR = r.rayonPersonne + Math.min(6, maxAgents) * r.rayonAgent;
  const rIn = myCircleR + r.margeQuartier;
  const baseOrbitR = rIn + satR + r.margePersonne;

  const sectorGap = 0.24;
  const topGap = 0.30;
  const teamSpecs = [];
  let standaloneArc = null;
  const standaloneSpecs = [];

  const hasAnyTarget = Boolean(
    (teamAngles && teams.some((t) => Number.isFinite(teamAngles.get(t.id))))
    || (peerAngles && standalonePeers.some((p) => Number.isFinite(peerTargetAngle(p)))),
  );

  if (hasAnyTarget) {
    // Orient team quarters and individual standalone peers around their circular barycenters
    // while strictly enforcing non-overlapping angular separation.
    const minOrbit = Math.min(baseOrbitR, rIn + satR + 26);
    const singleSatSpan = 2 * Math.asin(Math.min(0.85, (satR + 10) / minOrbit));
    /** @type {Array.<{id: string, kind: string, team?: *, peer?: *, span: number, target: *}>} */
    const slots = [];
    for (const t of teams) {
      const n = (t.peers || []).length;
      const rawSpan = teams.length === 1 && !standalonePeers.length
        ? Math.min(3.2, Math.max(1.05, n * 0.48 + 0.35))
        : Math.min(2.0, Math.max(0.95, n * 0.42 + 0.28));
      const target = teamAngles && Number.isFinite(teamAngles.get(t.id)) ? teamAngles.get(t.id) : null;
      slots.push({ id: `team:${t.id}`, kind: 'team', team: t, span: rawSpan, target });
    }
    standalonePeers.forEach((p, idx) => {
      slots.push({
        id: `standalone:${p.handle || p.name || idx}`,
        kind: 'standalone',
        peer: p,
        span: singleSatSpan,
        target: peerTargetAngle(p),
      });
    });

    const resolved = resolveCompassSlots(slots, sectorGap, Math.PI);
    for (let i = 0; i < slots.length; i++) {
      const slot = slots[i];
      const res = resolved[i];
      if (slot.kind === 'team') {
        teamSpecs.push({ team: slot.team, aStart: res.aStart, aEnd: res.aEnd });
      } else {
        standaloneSpecs.push({ peer: slot.peer, aStart: res.aStart, aEnd: res.aEnd });
      }
    }
  } else if (teams.length === 1) {
    const t = teams[0];
    const n = (t.peers || []).length;
    const span = Math.min(standalonePeers.length ? 2.1 : 3.2, Math.max(1.05, n * 0.48 + 0.35));
    teamSpecs.push({ team: t, aStart: Math.PI - span / 2, aEnd: Math.PI + span / 2 });
    if (standalonePeers.length) {
      const sSpan = Math.min(1.6, Math.max(0.6, standalonePeers.length * 0.45));
      standaloneArc = { aStart: -sSpan / 2, aEnd: sSpan / 2 };
    }
  } else if (teams.length === 2) {
    const n0 = (teams[0].peers || []).length;
    const n1 = (teams[1].peers || []).length;
    const span0 = Math.min(2.0, Math.max(0.95, n0 * 0.42 + 0.28));
    const span1 = Math.min(2.0, Math.max(0.95, n1 * 0.42 + 0.28));
    // Left sector centered on PI, right sector centered on 0 (open top for org badge,
    // open bottom for standalone peers).
    teamSpecs.push({ team: teams[0], aStart: Math.PI - span0 / 2, aEnd: Math.PI + span0 / 2 });
    teamSpecs.push({ team: teams[1], aStart: -span1 / 2, aEnd: span1 / 2 });
    if (standalonePeers.length) {
      const lo = span1 / 2 + sectorGap;
      const hi = Math.PI - span0 / 2 - sectorGap;
      standaloneArc = hi > lo ? { aStart: lo, aEnd: hi } : { aStart: Math.PI / 2 - 0.25, aEnd: Math.PI / 2 + 0.25 };
    }
  } else if (teams.length >= 3) {
    // Distribute all teams (plus a standalone slot if present) clockwise from top+topGap/2.
    const slots = teams.map((t) => ({ kind: 'team', team: t, w: Math.max(2, (t.peers || []).length) }));
    if (standalonePeers.length) {
      const midIdx = Math.floor(slots.length / 2);
      slots.splice(midIdx, 0, { kind: 'standalone', w: Math.max(1.5, standalonePeers.length) });
    }
    const totalW = slots.reduce((acc, s) => acc + s.w, 0);
    const totalSpan = Math.max(1, Math.PI * 2 - topGap - (slots.length - 1) * sectorGap);
    let cursor = -Math.PI / 2 + topGap / 2;
    for (const slot of slots) {
      const span = (slot.w / totalW) * totalSpan;
      if (slot.kind === 'team') {
        teamSpecs.push({ team: slot.team, aStart: cursor, aEnd: cursor + span });
      } else {
        standaloneArc = { aStart: cursor, aEnd: cursor + span };
      }
      cursor += span + sectorGap;
    }
  } else if (standalonePeers.length) {
    standaloneArc = { aStart: -Math.PI / 2 + topGap, aEnd: Math.PI * 1.5 - topGap };
  }

  // Determine whether any quarter needs a staggered two-tier arc (> 6 people or tight arc).
  const minAngStepBase = 2 * Math.asin(Math.min(0.95, (satR + 12) / baseOrbitR));
  let needsTwoTiers = false;
  for (const spec of teamSpecs) {
    const n = (spec.team.peers || []).length;
    if (n > 6) { needsTwoTiers = true; break; }
    if (n > 1) {
      const span = spec.aEnd - spec.aStart;
      const pad = Math.min(span * 0.22, Math.asin(Math.min(0.9, (satR + 12) / baseOrbitR)));
      if ((span - 2 * pad) / (n - 1) < minAngStepBase) { needsTwoTiers = true; break; }
    }
  }

  const rTier1 = baseOrbitR;
  const rTier2 = needsTwoTiers ? rTier1 + satR * 2 + 20 : baseOrbitR;
  // nobody around: the last circle is mine
  const alone = !teams.length && !standalonePeers.length && !(extSessions || []).length;
  const rOut = alone ? myCircleR : (needsTwoTiers ? rTier2 : baseOrbitR) + satR + r.margePersonne;
  const orgR = sharing && sharing.organization ? rOut + r.margeOrganisation : rOut;

  const placeArc = (peers, aStart, aEnd, teamId, standalone) => {
    const out = [];
    const n = peers.length;
    if (!n) return out;
    const span = aEnd - aStart;
    const angPad = Math.min(span * 0.24, Math.asin(Math.min(0.9, (satR + 12) / rTier1)));
    const lo = aStart + angPad;
    const hi = aEnd - angPad;
    const usable = Math.max(0, hi - lo);
    const stepSingle = n > 1 ? usable / (n - 1) : Infinity;
    const minStep = 2 * Math.asin(Math.min(0.95, (satR + 12) / rTier1));
    const useTwo = needsTwoTiers && (n > 6 || stepSingle < minStep);

    if (!useTwo) {
      for (let i = 0; i < n; i++) {
        const angle = n === 1 ? (aStart + aEnd) / 2 : lo + (i / (n - 1)) * usable;
        const orbitR = rTier1;
        const p = peers[i];
        out.push({
          id: p.id || `h:${p.handle}`,
          handle: p.handle,
          name: p.name,
          teamId,
          standalone,
          angle,
          orbitR,
          x: Math.cos(angle) * orbitR,
          z: Math.sin(angle) * orbitR,
          r: satR,
          agentCount: extCountByOwner.get(normKey(p.name)) || 0,
        });
      }
      return out;
    }

    // Staggered two-tier arc: outer tier gets ceil(n/2), inner tier gets floor(n/2).
    const nOuter = Math.ceil(n / 2);
    const nInner = n - nOuter;
    const angPad2 = Math.min(span * 0.20, Math.asin(Math.min(0.9, (satR + 10) / rTier2)));
    const lo2 = aStart + angPad2;
    const hi2 = aEnd - angPad2;
    const usable2 = Math.max(0, hi2 - lo2);
    for (let i = 0; i < nOuter; i++) {
      const angle = nOuter === 1 ? (aStart + aEnd) / 2 : lo2 + (i / (nOuter - 1)) * usable2;
      const p = peers[i * 2];
      out.push({
        id: p.id || `h:${p.handle}`,
        handle: p.handle,
        name: p.name,
        teamId,
        standalone,
        angle,
        orbitR: rTier2,
        x: Math.cos(angle) * rTier2,
        z: Math.sin(angle) * rTier2,
        r: satR,
        agentCount: extCountByOwner.get(normKey(p.name)) || 0,
      });
    }
    for (let i = 0; i < nInner; i++) {
      const frac = nInner === 1 ? 0.5 : (i + 0.5) / nInner;
      const angle = lo + frac * usable;
      const p = peers[i * 2 + 1];
      out.push({
        id: p.id || `h:${p.handle}`,
        handle: p.handle,
        name: p.name,
        teamId,
        standalone,
        angle,
        orbitR: rTier1,
        x: Math.cos(angle) * rTier1,
        z: Math.sin(angle) * rTier1,
        r: satR,
        agentCount: extCountByOwner.get(normKey(p.name)) || 0,
      });
    }
    return out;
  };

  const quarters = [];
  const satellites = [];
  for (const spec of teamSpecs) {
    const aMid = (spec.aStart + spec.aEnd) / 2;
    const q = {
      id: spec.team.id,
      name: spec.team.name,
      aStart: spec.aStart,
      aEnd: spec.aEnd,
      aMid,
      rIn,
      rOut,
    };
    quarters.push(q);
    const rawPeers = spec.team.peers || [];
    const orderedPeers = peerAngles && rawPeers.some((p) => Number.isFinite(peerTargetAngle(p)))
      ? rawPeers
        .map((p, idx) => {
          const ang = peerTargetAngle(p);
          return { p, idx, off: Number.isFinite(ang) ? angularDiff(ang, aMid) : 0 };
        })
        .sort((a, b) => (a.off - b.off) || (a.idx - b.idx))
        .map((x) => x.p)
      : rawPeers;
    satellites.push(...placeArc(orderedPeers, spec.aStart, spec.aEnd, spec.team.id, false));
  }
  if (standaloneSpecs.length) {
    for (const spec of standaloneSpecs) {
      satellites.push(...placeArc([spec.peer], spec.aStart, spec.aEnd, null, true));
    }
  } else if (standalonePeers.length && standaloneArc) {
    satellites.push(...placeArc(standalonePeers, standaloneArc.aStart, standaloneArc.aEnd, null, true));
  }

  return {
    myCircleR,
    rIn,
    rOut,
    orgR,
    satR,
    twoTiers: needsTwoTiers,
    quarters,
    satellites,
    organization: sharing && sharing.organization ? { name: sharing.organization.name } : null,
  };
}

/**
 * The team quarter of one of my agents lent to a team: its only active availability. An agent
 * lent to several teams (or to none shown) keeps its repository island: `null`.
 */
export function lentTeamOf(s, sharing, b2Active) {
  if (!b2Active || !s || s.isMine === false) return null;
  const ids = Array.isArray(s.liaisonTeams) ? s.liaisonTeams : [];
  if (ids.length !== 1) return null;
  const teams = (sharing && sharing.teams) || [];
  return teams.some((t) => t && t.id === ids[0]) ? ids[0] : null;
}

/** Groups lent sessions by team id, in a stable order (by session id). */
export function lentByTeam(list) {
  const by = new Map();
  for (const s of [...list].sort((a, b) => cmp(a.id, b.id))) {
    if (!by.has(s.lentTeam)) by.set(s.lentTeam, []);
    by.get(s.lentTeam).push(s);
  }
  return by;
}

/**
 * Places for `n` lent agents inside a team quarter: side by side on an arc, centered on the
 * middle of the wedge, just outside its inner edge (before the satellites of the team).
 */
export function lentPlaces(q, n) {
  const radius = q.rIn + 13;
  const span = Math.max(0.1, q.aEnd - q.aStart);
  const step = Math.min(0.16, 18 / radius, (span * 0.8) / Math.max(1, n));
  const out = [];
  for (let i = 0; i < n; i++) {
    const a = q.aMid + (i - (n - 1) / 2) * step;
    out.push({ i, x: Math.cos(a) * radius, z: Math.sin(a) * radius });
  }
  return out;
}

/**
 * The plan of a repository island lending agents to ONE team: the island keeps its radius, its
 * center moves along the quarter's middle ray until the part of the circle inside the quarter
 * (measured across the circle, from the quarter's inner edge) equals the share of lent agents,
 * between a quarter and a half. The agents at home gather in the part outside the quarter, the
 * lent ones in the part inside. `island`: {R}; `quarter`: {rIn, aMid}.
 * Returns the new center, the gathering point and scale of the home agents (their layout around
 * the old center, shrunk), the center of the lent group and the unit vectors (radial, tangent).
 */
export function lentPlan(island, quarter, homeCount, lentCount) {
  const R = island.R;
  const share = Math.min(0.5, Math.max(0.25, lentCount / Math.max(1, homeCount + lentCount)));
  const D = quarter.rIn + (2 * share - 1) * R;
  const ux = Math.cos(quarter.aMid), uz = Math.sin(quarter.aMid);
  const center = { x: ux * D, z: uz * D };
  return {
    share, center, R,
    home: { x: center.x - ux * share * R, z: center.z - uz * share * R, scale: (1 - share) * 0.8 },
    lent: { x: center.x + ux * (1 - share) * R, z: center.z + uz * (1 - share) * R },
    u: { x: ux, z: uz }, t: { x: -uz, z: ux },
  };
}
