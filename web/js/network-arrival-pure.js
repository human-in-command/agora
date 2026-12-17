// @ts-check
/*
 * Odea v2 — network-arrival-pure.js: the discreet arrival: which nodes move on a rebuild, where a new one is born (the barycenter of its placed neighbors), at bounded speed. Layer 0.
 *
 * Pure logic: neither DOM nor network.
 */

// -- the discreet arrival ------------------------------------------------------------
//
// The user's request: when an element arrives, move only it. Measured before: a new session
// moved the 169 nodes of the scene, 124 px on average, and was born in the center, crossing
// to its place. Now already placed nodes stay pinned during relaxation; only new ones move,
// and the session or human end of a new line, seeded near their neighbors at bounded speed.
// A departure moves nobody.

/**
 * `rayon`: the seed distance from its neighbors (a link is 40); `vitesseMax`: the speed of a
 * node settling, in scene units per step (before friction): no jump, no crossing of the
 * scene.
 */
export const ARRIVAL = { rayon: 18, vitesseMax: 2.5 };
const GOLDEN_ANGLE = 2.399963229728653;

const done3 = (n) => !!n && Number.isFinite(n.x) && Number.isFinite(n.y) && Number.isFinite(n.z);

/**
 * What moves on a rebuild that is neither opening nor period change, and where new ones are
 * born. `noeuds`: `[{id, x, y, z, epingle, fil, depot}]` (`epingle`: hand placed or filed,
 * never moves; `fil`: a diamond; `depot`: that of a session, or null); `liens`: `[{a, b,
 * cle}]` (ids of both ends); `connus`: ids of the previous rebuild; `liensConnus`: its link
 * keys; `enCours`: ids still settling (they stay mobile). Mobile: new nodes (or without
 * position), the non-thread end of a new line between two placed nodes, those `enCours`;
 * never a pinned one. Seed of a new one: the barycenter of its already placed neighbors;
 * without placed neighbor, that of the placed sessions of its repository; else that of its
 * seeded neighbors, step by step; as a last resort the graph center. Each pushed `rayon` out
 * from the graph. Returns `{mobiles: Set, positions: Map(id -> {x, y, z})}`; nothing is
 * modified.
 */
/**
 * @param {Array.<object>} nodeList
 * @param {Array.<object>} links
 * @param {{connus?: Set.<number>, liensConnus?: Set.<number>, enCours?: Set.<number>,
 *          rayon?: number}} [options]
 * @returns {{mobiles: Set.<number>, positions: Map.<number, {x: number, y: number, z: number}>}}
 */
export function arrivalPlan(nodeList, links, { connus: knownList, liensConnus: knownLinks = new Set(), enCours: inProgress = new Set(),
  rayon: radius = ARRIVAL.rayon } = {}) {
  const byId = new Map(nodeList.map((n) => [n.id, n]));
  const place = new Map(); // id -> {x, y, z}: placed, then seeded
  for (const n of nodeList) if (knownList && knownList.has(n.id) && done3(n)) place.set(n.id, { x: n.x, y: n.y, z: n.z });
  const movable = new Set();
  const newOnes = nodeList.filter((n) => !place.has(n.id)).map((n) => n.id);
  for (const id of newOnes) movable.add(id);
  for (const id of inProgress) if (byId.has(id) && !byId.get(id).epingle) movable.add(id);
  const neighbors = new Map(nodeList.map((n) => [n.id, []]));
  for (const l of links) {
    if (!neighbors.has(l.a) || !neighbors.has(l.b)) continue;
    neighbors.get(l.a).push(l.b);
    neighbors.get(l.b).push(l.a);
    if (knownLinks.has(l.cle) || !place.has(l.a) || !place.has(l.b)) continue;
    // a new line between two placed ones: move the end that is not a thread
    for (const id of [l.a, l.b]) {
      const n = byId.get(id);
      if (!n.fil && !n.epingle) movable.add(id);
    }
  }
  const positions = new Map();
  if (!place.size) return { mobiles: movable, positions }; // nothing placed: the full spread
  let cx = 0, cy = 0, cz = 0;
  for (const q of place.values()) { cx += q.x; cy += q.y; cz += q.z; }
  cx /= place.size; cy /= place.size; cz /= place.size;
  const seenOnes = new Map(); // rounded barycenter -> number of seeds already there
  const seed = (id, pts) => {
    let bx = 0, by = 0, bz = 0;
    for (const q of pts) { bx += q.x; by += q.y; bz += q.z; }
    bx /= pts.length; by /= pts.length; bz /= pts.length;
    const key = `${Math.round(bx)}|${Math.round(by)}`;
    const k = seenOnes.get(key) || 0;
    seenOnes.set(key, k + 1);
    let a = Math.atan2(by - cy, bx - cx);
    if (Math.hypot(bx - cx, by - cy) < 1e-6) a = 0;
    a += k * GOLDEN_ANGLE; // several seeded at the same spot: each its own direction
    const q = { x: bx + Math.cos(a) * radius, y: by + Math.sin(a) * radius, z: bz };
    positions.set(id, q);
    place.set(id, q);
  };
  // 1. near its already placed neighbors; 2. else near the placed sessions of its
  //    repository; 3. then, step by step, near seeded neighbors; as a last resort a single
  //    one at the center, and step by step resumes.
  const setOnes = new Set(place.keys());
  const neighborsIn = (id, ens) => neighbors.get(id).filter((v) => ens.has(v)).map((v) => place.get(v));
  const brothers = (id) => {
    const d = byId.get(id).depot;
    return d ? nodeList.filter((m) => m.depot === d && setOnes.has(m.id)).map((m) => place.get(m.id)) : [];
  };
  let remainder = [];
  for (const id of newOnes) {
    const pts = neighborsIn(id, setOnes);
    if (pts.length) seed(id, pts); else remainder.push(id);
  }
  remainder = remainder.filter((id) => {
    const pts = brothers(id);
    if (pts.length) { seed(id, pts); return false; }
    return true;
  });
  while (remainder.length) {
    const next = [];
    for (const id of remainder) {
      const pts = neighborsIn(id, place);
      if (pts.length) seed(id, pts); else next.push(id);
    }
    if (next.length === remainder.length) seed(next.shift(), [{ x: cx, y: cy, z: cz }]);
    remainder = next;
  }
  return { mobiles: movable, positions };
}

/**
 * Bounds the speed of a settling node: returns the factor to apply to `(vx, vy, vz)`, 1
 * under `max`.
 */
export function arrivalBrake(vx, vy, vz, max = ARRIVAL.vitesseMax) {
  const v = Math.hypot(vx, vy, vz);
  return v > max ? max / v : 1;
}

/** The ids present in `actuels` and unknown to `anciens` (a Set). */
export function newIds(oldOnes, currentOnes) {
  const out = new Set();
  for (const id of currentOnes) if (!oldOnes.has(id)) out.add(id);
  return out;
}

/**
 * Is at least one point out of frame? `points`: normalized screen coordinates ([-1, 1]
 * within frame; z > 1 = behind the camera). `marge` tightens the frame. Non-finite points
 * are ignored.
 */
export function outOfFrame(points, margin = 0) {
  const lim = 1 - margin;
  for (const p of points) {
    if (!Number.isFinite(p.x) || !Number.isFinite(p.y)) continue;
    if (Math.abs(p.x) > lim || Math.abs(p.y) > lim || p.z > 1) return true;
  }
  return false;
}
