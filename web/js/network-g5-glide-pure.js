// @ts-check
/*
 * Odea v2 — network-g5-glide-pure.js: the glide of the G5 layout: its constants, the regrouping of an island's sessions, the tightened ring, the shrink, the glide plans and the room made for a bite. It reads the measures and the islands: layer 4.
 *
 * Pure logic: neither DOM nor network.
 */

import { arrange, islandAir, organicIslandRadius } from './network-g5-islands-pure.js';
import { cmp, coversName, extentOf, footprint, hidesHuman, namesTouch, straddle, unitOf } from './network-g5-measures-pure.js';

/**
 * The glide: an island that gains or loses sessions, a repository that arrives or leaves, and
 * the circles around them reach their new place together in `ms`. A lost session shrinks its
 * island at once if that gains `minGain`; an emptied island fades where it was.
 */
export const GLIDE = {
  ms: 2000,
  minGain: 6,
  step: 1.5,           // scene units per pass when pulling places inwards
  ringStep: 0.01,      // share of its distance to the center an island gives up per pass
};

export function membership(island) { return island.m.map((n) => n.id).sort().join(' '); }

/**
 * Pulls the places of an island towards its middle, each along its own direction (who is left,
 * right, front or back stays so), never closer to another than the air of a fresh island.
 * Returns `{ places: Map(id -> {lx, lz}), R }`.
 */
export function regroup(island, r) {
  const xs = island.m.map((n) => n.lx), zs = island.m.map((n) => n.lz);
  const cx = (Math.min(...xs) + Math.max(...xs)) / 2, cz = (Math.min(...zs) + Math.max(...zs)) / 2;
  const pts = island.m.map((n) => ({ id: n.id, lx: n.lx - cx, lz: n.lz - cz }));
  const spacing = footprint(50) * 2.2 + islandAir(pts.length, r);
  for (let pass = 0, moved = true; moved && pass < 600; pass++) {
    moved = false;
    for (const p of [...pts].sort((a, b) => Math.hypot(b.lx, b.lz) - Math.hypot(a.lx, a.lz) || cmp(a.id, b.id))) {
      const d = Math.hypot(p.lx, p.lz);
      if (d < GLIDE.step) continue;
      const x = p.lx * (1 - GLIDE.step / d), z = p.lz * (1 - GLIDE.step / d);
      const crowds = pts.some((q) => {
        if (q === p) return false;
        const next = Math.hypot(x - q.lx, z - q.lz);
        return next < spacing && next < Math.hypot(p.lx - q.lx, p.lz - q.lz);
      });
      if (crowds) continue;
      p.lx = x; p.lz = z; moved = true;
    }
  }
  const places = new Map(pts.map((p) => [p.id, { lx: p.lx, lz: p.lz }]));
  const R = organicIslandRadius({ repo: island.repo, m: pts }, null, r);
  return { places, R };
}

/**
 * Pulls the islands of a crown that stands towards the human, each along its own direction,
 * until it would come too close to another, hide the human or cover a name that reads. Those
 * of `lent` (repository -> share lent to a team) follow the circle they straddle.
 */
export function tightenRing(ring, r, lent = new Map()) {
  const home = ring.filter((a) => !lent.has(a.repo)), away = ring.filter((a) => lent.has(a.repo));
  const may = (a, next, unit) => (hidesHuman(a.x, a.z, a.R, a.H, r) || !hidesHuman(next.x, next.z, a.R, a.H, r))
    && ring.every((b) => {
      if (b === a) return true;
      const gap = Math.hypot(next.x - b.x, next.z - b.z);
      if (gap < a.R + b.R + r.ecartIles && gap < Math.hypot(a.x - b.x, a.z - b.z)) return false;
      return (coversName(a, b, r) || !coversName(next, b, r)) && (namesTouch(a, b, unit, r) || !namesTouch(next, b, unit, r));
    });
  const places = () => ring.map((a) => ({ x: a.x, z: a.z }));
  let best = places(), bestC = Infinity, since = 0;
  for (let pass = 0, moved = true; moved && pass < 800 && since < 30; pass++) {
    moved = false;
    const C = extentOf(home.length ? home : ring), unit = unitOf(C);
    if (C < bestC - 0.5) { bestC = C; best = places(); since = 0; } else since++;
    const pull = (a, to) => {
      const d = Math.hypot(a.x, a.z);
      if (d - to < 0.5) return;
      // straight to the human, or around the island in the way, while that comes closer
      const step = Math.min(d - to, Math.max(1, d * GLIDE.ringStep)), ux = -a.x / d, uz = -a.z / d;
      for (const turn of to ? [0] : [0, 0.8, -0.8, 1.3, -1.3]) {
        const c = Math.cos(turn), n = Math.sin(turn);
        const next = { ...a, x: a.x + (ux * c - uz * n) * step, z: a.z + (ux * n + uz * c) * step };
        if (Math.hypot(next.x, next.z) > d - step * 0.1 || !may(a, next, unit)) continue;
        a.x = next.x; a.z = next.z; moved = true;
        return;
      }
    };
    // those that make the crown first; the others only to let them in
    const reach = (a) => Math.hypot(a.x, a.z) + a.R;
    for (const a of home) if (reach(a) > C - 4) pull(a, 0);
    if (!moved) for (const a of home) pull(a, 0);
    for (const a of away) pull(a, Math.max(0, straddle(C, a.R, lent.get(a.repo), r)));
  }
  // no island travels for nothing
  ring.forEach((a, i) => Object.assign(a, best[i]));
}

/**
 * Shrinks an island that lost sessions to the disc of a fresh one, if that gains enough: its
 * sessions close up just as much as that takes.
 */
export function shrinkIsland(island, r) {
  const fresh = { repo: island.repo, m: island.m.map((n) => ({ ...n })) };
  arrange(fresh, r);
  if (island.R - fresh.R < GLIDE.minGain) return;
  const from = island.m.map((n) => ({ lx: n.lx, lz: n.lz })), { places } = regroup(island, r);
  for (let t = 0.1; t < 1.05; t += 0.1) {
    island.m.forEach((n, i) => {
      const q = places.get(n.id);
      n.lx = from[i].lx + (q.lx - from[i].lx) * t; n.lz = from[i].lz + (q.lz - from[i].lz) * t;
    });
    if (organicIslandRadius(island, null, r) <= fresh.R) break;
  }
  const R = Math.max(fresh.R, organicIslandRadius(island, null, r));
  if (island.R - R >= GLIDE.minGain) island.R = R;
  else island.m.forEach((n, i) => Object.assign(n, from[i]));
}

/** The places of a layout: what a glide leaves from, and where it goes. */
export function placesOf(O) {
  return {
    islands: new Map(O.map((i) => [i.repo, { x: i.x, z: i.z, R: i.R, fade: i.fade ?? 1 }])),
    sessions: new Map(O.flatMap((i) => i.m.map((n) => [n.id, { lx: n.lx, lz: n.lz }]))),
  };
}

/**
 * The glide from `from` to `to`, or null if nothing moves (unless `always`). What is new is
 * simply there.
 */
export function planGlide(from, to, now, always) {
  const moves = (a, b) => a && Object.keys(b).some((k) => Math.abs(a[k] - b[k]) > 0.01);
  const any = [...to.islands].some(([repo, b]) => moves(from.islands.get(repo), b))
    || [...to.sessions].some(([id, b]) => moves(from.sessions.get(id), b))
    || Math.abs((from.circle ?? to.circle) - to.circle) > 0.01;
  return any || always ? { start: now, from, to } : null;
}

/** Moves islands and sessions to their point of the glide; returns its progress, 0 to 1. */
export function applyGlide(O, glide, now, ms) {
  const t = ms > 0 ? Math.min(1, Math.max(0, (now - glide.start) / ms)) : 1;
  const k = t * t * (3 - 2 * t);
  const mix = (a, b) => a + (b - a) * k;
  for (const island of O) {
    const a = glide.from.islands.get(island.repo), b = glide.to.islands.get(island.repo);
    for (const n of island.m) {
      const q = glide.to.sessions.get(n.id), p = glide.from.sessions.get(n.id) || q;
      if (q) { n.lx = mix(p.lx, q.lx); n.lz = mix(p.lz, q.lz); }
    }
    if (!b) continue;
    const c = a || b;
    island.x = mix(c.x, b.x); island.z = mix(c.z, b.z); island.R = mix(c.R, b.R);
    if (island.ghost) island.fade = mix(c.fade, b.fade);
  }
  return k;
}

/**
 * Makes room for a bitten island: the other islands (the lightest elements) move apart, just
 * enough, so that the larger circle covers none of them; they keep clear of each other too.
 * Mutates `x` and `z` of `others`; returns the ones that moved.
 */
export function makeRoomForBite(bite, others, gap = 24, passes = 10) {
  const moved = new Set();
  const push = (o, fx, fz, d, need) => {
    const ux = d > 1e-6 ? fx / d : 1, uz = d > 1e-6 ? fz / d : 0;
    o.x += ux * (need - d); o.z += uz * (need - d);
    moved.add(o);
  };
  for (let pass = 0; pass < passes; pass++) {
    let any = false;
    for (const o of others) {
      const d = Math.hypot(o.x - bite.x, o.z - bite.z), need = o.R + bite.R + gap;
      if (d < need) { push(o, o.x - bite.x, o.z - bite.z, d, need); any = true; }
    }
    for (let i = 0; i < others.length; i++) {
      for (let j = i + 1; j < others.length; j++) {
        const a = others[i], b = others[j];
        const d = Math.hypot(b.x - a.x, b.z - a.z), need = a.R + b.R + gap;
        if (d < need) {
          const half = (need - d) / 2, ux = d > 1e-6 ? (b.x - a.x) / d : 1, uz = d > 1e-6 ? (b.z - a.z) / d : 0;
          a.x -= ux * half; a.z -= uz * half; b.x += ux * half; b.z += uz * half;
          moved.add(a); moved.add(b); any = true;
        }
      }
    }
    if (!any) break;
  }
  return [...moved];
}
