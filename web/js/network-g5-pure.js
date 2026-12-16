// @ts-check
// Network view, G5 layout: pure logic, neither DOM nor three: tested alone
// (tests/front/reseau-g5-197.test.mjs).
//
// The G5 mockup (docs/maquettes/reseau-3d-v5*, mockups branch, the one the human chose)
// carried into the scene:
// - each repository is an island on the ground, with a radius large enough for its sessions;
//   islands form a crown around the human, without ever overlapping nor hiding another's
//   foot, and two repositories sharing a thread are neighbors (`islandOrder`);
// - a session is a column on its island: its height says its context used; within the
//   island, sessions are arranged left to right according to their threads, so that lines do
//   not cross (`arrangeIsland`), threads towards the human and other islands included, then
//   place swaps that remove on-screen crossings (`refineIslands`);
// - discussion threads float above the columns, on three floors (`threadFloor`): on top those
//   the human takes part in, in the middle those across repositories, at the bottom those of
//   a single repository (the more participants a thread has, the higher); a thread of a
//   single repository above its sessions, a thread of several repositories between their
//   sessions;
// - the human is in the center, at the guests' level, above the floor of their threads: the
//   view turns around them;
// - a graduated ruler on the left says what height measures.
// The layout is computed, not simulated: the same data give the same places, from one load
// to the next.
//
// Frame: ground in x, z; y upward; the camera looks from +z.

export const G5 = {
  hauteurMax: 120,     // height of a column at 100% context
  socle: 4,            // height of a column at 0%
  rayonColonne: 7.5,   // half-width of a column hexagon
  etage: 70,           // height of the threads of the bottom floor (single repository,
                       // without the human)
  ecartEtages: 30,     // from one thread floor to the next (floors 70 / 100 / 130)
  format: null,        // width / height of the panel; null: 16 / 9
  elevation: 34,       // camera elevation, in degrees (for proportion and what hides)
  ecartIles: 18,       // air between two neighboring islands
  rayonMin: 26,        // radius of a one-session island
  airSession: 30,      // air between two columns of an island (the columns do not touch)
  airParSession: 4,    // air added per session beyond `airPetiteIle`: a loaded island
                       // spreads out
  airPetiteIle: 3,     // up to there, the air does not move: a small repository keeps its
                       // size
  ecartFils: 12,       // air between two floor threads
  plaque: 8,           // font size of the name on the repository plate (scene units)
  margeCercle: 16,     // from the islands to the circle around them
  margeQuartier: 14,   // from that circle to the team quarters
  margePersonne: 14,   // around the circle of a person, in their quarter
  rayonPersonne: 44,   // circle of a person without agents
  rayonAgent: 9,       // and more for each of their agents
  margeOrganisation: 22, // from the quarters to the circle of the organization
  margeInvites: 46,    // from the last circle to the guests
  hautHumain: 164,     // height of the human, in the center, at the guests' level: the floor
                       // of their threads (130) + dessusInvite
  dessusInvite: 34,    // a guest floats this far above their thread
  rayonHumain: 22,     // the human and their halo, not to be hidden
  masque: 0.8,         // share of the tallest column of an island that must not hide the
                       // human
  budgetEchanges: 1e7, // at most this many line pairs compared by place swaps
                       // (`refineIslands`)
  // Optional layoutG5 settings: memory, clock (ms), closing and glide durations.
  memoire: null, now: null, tighten: false, glideMs: null,
};

export const NO_REPOSITORY = '(sans dépôt)';

/**
 * The floor of a thread. `humain`: the human takes part; `depots`: the number of
 * repositories of its sessions. Top (`'humain'`) as soon as the human is there; middle
 * (`'entre'`) across repositories, bottom (`'depot'`) otherwise; the more participants, the higher.
 */
export function threadFloor(human, repos) {
  if (human) return 'humain';
  return repos > 1 ? 'entre' : 'depot';
}

/**
 * The heights of the three thread floors: bottom one repository, middle across, top human.
 */
export function floorHeights(r = G5) {
  const e = r.ecartEtages ?? G5.ecartEtages;
  return { depot: r.etage, entre: r.etage + e, humain: r.etage + 2 * e };
}

/**
 * The height of a column (the shaft top) for a context in %. Without a measure: low, 3%.
 */
export function columnHeight(pct, r = G5) {
  const p = pct == null || !Number.isFinite(pct) ? 3 : Math.max(0, Math.min(100, pct));
  return r.socle + r.hauteurMax * p / 100;
}

/** The side of a column head (the session sprite) and its center. */
export function columnHead(pct, r = G5) {
  const ts = r.rayonColonne * 2.6;
  return { h: columnHeight(pct, r), ts, y: columnHeight(pct, r) + ts * 0.42 };
}

/**
 * The footprint radius of a session on its island (the larger the context, the more air).
 */
function footprint(pct) {
  const p = pct == null || !Number.isFinite(pct) ? 4 : Math.min(100, Math.max(0, pct));
  return 4 + 14 * Math.sqrt(p / 100);
}

/**
 * The approximate width of a plate name, in scene units (mono 0.6 em, margins included).
 */
export function plateWidth(name, r = G5) {
  return (String(name).length * 0.6 + 0.64) * r.plaque + (r.plaque * 0.9);
}

/**
 * The order of islands: step by step, the next one shares most threads with the previous
 * (tie: the most populated, then the name); start from the most populated.
 */
export function islandOrder(islands, sharing) {
  const p = (a, b) => sharing.get(a + '|' + b) || 0;
  const remainder = [...islands].sort((a, b) => b.m.length - a.m.length || cmp(a.repo, b.repo));
  if (!remainder.length) return [];
  const order = [remainder.shift()];
  while (remainder.length) {
    const der = order[order.length - 1];
    remainder.sort((a, b) => p(der.repo, b.repo) - p(der.repo, a.repo) || b.m.length - a.m.length || cmp(a.repo, b.repo));
    order.push(remainder.shift());
  }
  return order;
}

function cmp(a, b) { return a < b ? -1 : a > b ? 1 : 0; }

/**
 * The air between two columns of an island of `n` sessions: `airSession` up to
 * `airPetiteIle` sessions, then `airParSession` more per session. A loaded repository's island
 * grows more; the crown, following island radii, pushes neighbors apart.
 */
export function islandAir(n, r = G5) {
  return r.airSession + r.airParSession * Math.max(0, n - r.airPetiteIle);
}

/**
 * Session places on an island: sunflower candidates from the center, the radius grows until
 * all fit with the name; in order, front to back. Sets `lx`, `lz`
 * on each session and `R` on the island (`arrangeIsland` then reassigns these places, without
 * changing any).
 */
function arrange(island, r) {
  const m = island.m, rmax = Math.max(...m.map((n) => n.r)), edge = rmax * 1.7 + 4;
  const pas = rmax * 2.2 + islandAir(m.length, r);
  island.pas = pas;
  const cands = [];
  for (let i = 0; i < 600; i++) {
    const rr = pas * 0.62 * Math.sqrt(i + 0.5), a = i * 2.39996 + 0.6;
    cands.push({ x: Math.cos(a) * rr, z: Math.sin(a) * rr });
  }
  if (m.length === 1) cands.unshift({ x: 0, z: 0 });
  const rs = { hw: Math.min(30, plateWidth(island.repo, r) / 2), hd: 4 };
  for (let R = Math.max(r.rayonMin, Math.hypot(rs.hw, rs.hd * 2), edge + 6); R < 4000; R += 3) {
    let labelText = null;
    for (let d = R; d >= 0; d -= 1) {
      const ok = [[1, 1], [1, -1], [-1, 1], [-1, -1]].every(([sx, sz]) => Math.hypot(sx * rs.hw, d + sz * rs.hd) <= R - 5);
      if (ok) { labelText = d; break; }
    }
    if (labelText === null) continue;
    const freeOnes = cands.filter((c) => Math.hypot(c.x, c.z) + edge <= R - 4
      && (Math.abs(c.x) > rs.hw + edge || Math.abs(c.z - labelText) > rs.hd + edge));
    if (freeOnes.length < m.length) continue;
    const taken = freeOnes.slice(0, m.length);
    taken.sort((p, q) => (q.z - p.z) || (p.x - q.x));
    m.forEach((n, i) => { n.lx = taken[i].x; n.lz = taken[i].z; });
    island.R = R;
    return;
  }
}

/**
 * radius of an anchored island with soft hysteresis (independent of the current context %,
 * so the disc does not breathe at each turn).
 */
function organicIslandRadius(island, islandMemory, r, hasAdded = false) {
  const margin = r.rayonColonne * 2 + 10;
  const maxDist = Math.max(0, ...island.m.map((n) => Math.hypot(n.lx, n.lz)));
  if (islandMemory && islandMemory.R) {
    // As long as all columns fit comfortably in the current disc and it has not emptied of a
    // whole crown, the radius does not move by a hair.
    if (!hasAdded && maxDist + margin <= islandMemory.R && islandMemory.R - (maxDist + 32) <= 36) return islandMemory.R;
    if (hasAdded && maxDist + margin <= islandMemory.R - 4) return islandMemory.R;
  }
  const edge = footprint(50) * 1.7 + 4;
  const rsHw = Math.min(30, plateWidth(island.repo, r) / 2);
  let rReq = Math.max(r.rayonMin, Math.hypot(rsHw, 8), edge + 6, maxDist + edge + 4);
  rReq = Math.ceil(rReq / 3) * 3;
  if (islandMemory && islandMemory.R) {
    if (rReq > islandMemory.R) return hasAdded ? rReq : islandMemory.R;   // nobody came: nothing to make room for
    if (islandMemory.R - rReq <= 36) return islandMemory.R;
  }
  return rReq;
}

/**
 * places a new island in the existing crown without moving the anchored ones, as close as
 * possible to its partner repositories if any.
 */
function insertOrganicIsland(island, placed, sharing, r, lent = new Map()) {
  if (!placed.length) {
    island.x = 0; island.z = 0;
    return;
  }
  const fmt = r.format || 16 / 9;
  const kEll = Math.min(2.4, Math.max(1, fmt * 0.75));
  const unit = unitOf(extentOf(placed));
  island.H = islandHeight(island, r);
  const partners = placed
    .map((p) => ({ p, w: (sharing.get(`${island.repo}|${p.repo}`) || 0) + (sharing.get(`${p.repo}|${island.repo}`) || 0) }))
    .filter((x) => x.w > 0);

  const free = (x, z) => {
    const a = { repo: island.repo, m: island.m, x, z, R: island.R };
    return !hidesHuman(x, z, island.R, island.H, r) && placed.every((b) => clearOf(a, b, unit, r));
  };

  // one that straddles the circle stands across it, where `lentPlan` will put it
  const standing = placed.filter((p) => !p.ghost && !lent.has(p.repo));
  const from = lent.has(island.repo) ? straddle(extentOf(standing), island.R, lent.get(island.repo), r) : 0;
  let best = null, bestScore = Infinity;
  const N = 144;
  for (let i = 0; i < N; i++) {
    const a = -Math.PI / 2 - (i / N) * Math.PI * 2;
    let ux = kEll * Math.cos(a), uz = Math.sin(a);
    const ul = Math.hypot(ux, uz) || 1; ux /= ul; uz /= ul;
    let rho = from;
    while (rho < 6000 && !free(ux * rho, uz * rho)) rho += 8;
    const cx = ux * rho, cz = uz * rho;
    let score = rho;
    if (partners.length) {
      const distFrom = partners.reduce((s, { p, w }) => s + w * Math.hypot(cx - p.x, cz - p.z), 0)
        / partners.reduce((s, { w }) => s + w, 0);
      score = distFrom * 0.35 + rho * (from ? 10 : 1);   // near its partners, but never at the price of a wide crown
    }
    if (score < bestScore) { bestScore = score; best = { x: cx, z: cz }; }
  }
  island.x = best.x; island.z = best.z;
}
function separateIslandCollisions(O, r) {
  const collide = (a, b) => Math.hypot(a.x - b.x, a.z - b.z) < a.R + b.R + r.ecartIles - 1e-6;
  const any = () => O.some((a, i) => O.some((b, j) => j > i && collide(a, b)));
  for (let k = 0; k < 120 && any(); k++) {
    for (let i = 0; i < O.length; i++) for (let j = i + 1; j < O.length; j++) {
      const a = O[i], b = O[j];
      let dx = b.x - a.x, dz = b.z - a.z, d = Math.hypot(dx, dz);
      const min = a.R + b.R + r.ecartIles;
      if (d >= min) continue;
      if (d < 1e-6) { dx = 1; dz = 0; d = 1; }
      const q = (min - d) / 2 / d;
      a.x -= dx * q; a.z -= dz * q;
      b.x += dx * q; b.z += dz * q;
    }
  }
}

/**
 * organic placement of sessions on an already known island:
 * - every live session keeps its exact `(lx, lz)`;
 * - a session coming from a handoff (`relais`) inherits the freed place of its predecessor;
 * - a new session chooses the free point closest to its thread neighbors (sisters on the
 *   island, or the edge facing the other island / the human).
 */
function arrangeSessionsOrganic(island, islandMemory, mem, threads, islandOf, r) {
  const m = [...island.m].sort((a, b) => cmp(a.id, b.id));
  island.m = m;
  const anchored = [], toPlace = [];
  for (const n of m) {
    const previous = mem.sessions.get(n.id);
    if (previous && previous.repo === island.repo) {
      n.lx = previous.lx; n.lz = previous.lz;
      anchored.push(n);
    } else {
      toPlace.push(n);
    }
  }
  const freeHandoffDistance = r.rayonColonne * 2 + 4;
  const newEntries = [];
  for (const n of toPlace) {
    let inherited = null;
    for (const code of n.relais || []) {
      const previous = mem.parCode && mem.parCode.get(code);
      if (previous && previous.repo === island.repo
        && anchored.every((p) => Math.hypot(previous.lx - p.lx, previous.lz - p.lz) >= freeHandoffDistance)) {
        inherited = previous;
        break;
      }
    }
    if (inherited) {
      n.lx = inherited.lx; n.lz = inherited.lz;
      anchored.push(n);
    } else {
      newEntries.push(n);
    }
  }
  if (!anchored.length) {
    arrange(island, r);
    const fs = threads.filter((f) => f.ps.some((p) => p.repo === island.repo));
    arrangeIsland(island, fs, (f) => {
      const a = f.ps.filter((p) => p.repo !== island.repo && islandOf.has(p.repo)).map((p) => seenRank(island, islandOf.get(p.repo).x));
      if (f.humain) a.push(seenRank(island, 0));
      return a;
    });
    island.R = organicIslandRadius(island, islandMemory, r);
    return;
  }
  const pas = (islandMemory && islandMemory.pas) || (footprint(50) * 2.2 + islandAir(m.length, r));
  island.pas = pas;
  if (newEntries.length) {
    const dMin = Math.max(r.rayonColonne * 2 + r.airSession * 0.75, pas * 0.52);
    const cands = [{ x: 0, z: 0 }];
    for (let i = 0; i < 900; i++) {
      const rr = pas * 0.62 * Math.sqrt(i + 0.5), a = i * 2.39996 + 0.6;
      cands.push({ x: Math.cos(a) * rr, z: Math.sin(a) * rr });
    }
    const rEdge = Math.max(24, ((islandMemory && islandMemory.R) || r.rayonMin) * 0.58);
    const rThreshold = Math.max(((islandMemory && islandMemory.R) || r.rayonMin) - 28, 18);
    for (const n of newEntries) {
      let sx = 0, sz = 0, sw = 0;
      for (const f of threads) {
        if (!f.ps.includes(n)) continue;
        for (const p of f.ps) {
          if (p === n) continue;
          if (p.repo === island.repo && anchored.includes(p)) {
            sx += p.lx * 2; sz += p.lz * 2; sw += 2;
          } else if (p.repo !== island.repo && islandOf.has(p.repo)) {
            const authorRef = islandOf.get(p.repo);
            const dx = authorRef.x - island.x, dz = authorRef.z - island.z, dl = Math.hypot(dx, dz) || 1;
            sx += (dx / dl) * rEdge; sz += (dz / dl) * rEdge; sw += 1;
          }
        }
        if (f.humain) {
          const dx = -island.x, dz = -island.z, dl = Math.hypot(dx, dz) || 1;
          sx += (dx / dl) * rEdge; sz += (dz / dl) * rEdge; sw += 1;
        }
      }
      const tx = sw > 0 ? sx / sw : anchored.reduce((a, p) => a + p.lx, 0) / anchored.length * 0.5;
      const tz = sw > 0 ? sz / sw : anchored.reduce((a, p) => a + p.lz, 0) / anchored.length * 0.5;
      let best = null, bestScore = Infinity;
      for (const c of cands) {
        if (anchored.some((p) => Math.hypot(c.x - p.lx, c.z - p.lz) < dMin)) continue;
        const overflow = Math.max(0, Math.hypot(c.x, c.z) - rThreshold);
        const score = Math.hypot(c.x - tx, c.z - tz) + overflow * 0.6;
        if (score < bestScore) { bestScore = score; best = c; }
      }
      n.lx = best ? best.x : 0;
      n.lz = best ? best.z : 0;
      anchored.push(n);
    }
  }
  island.R = organicIslandRadius(island, islandMemory, r, newEntries.length > 0);
}

/**
 * The threads proper to each repository: those whose sessions are all of this repository.
 * Threads shared across repositories, and those without session, are not. Returns Map(repo
 * -> [thread]).
 */
function ownThreads(threads) {
  const ownOnes = new Map();
  for (const f of threads) {
    const idle = new Set(f.mine.map((p) => p.repo));
    if (idle.size !== 1) continue;
    const [repo] = idle;
    if (!ownOnes.has(repo)) ownOnes.set(repo, []);
    ownOnes.get(repo).push(f);
  }
  return ownOnes;
}

/**
 * Arranging an island (the human's decision): the places computed by `amenager` stay the
 * same, only which session takes each changes. It is layered drawing (barycenters) between
 * two ranks, sessions and their threads:
 * - proper threads start arranged by id, which only depends on what exists (a thread gaining
 *   messages rearranges nothing);
 * - a thread also counts its ends outside the island, each a fixed anchor (`ancres`, ranks):
 *   the human, if there, and each session of another island; such a thread starts from the
 *   average of its anchors;
 * - a session takes as key the average of the ranks of its threads, a session without thread
 *   goes in the middle;
 * - sessions sorted by key take ranks 0, 1, 2…; each thread takes as rank the average of the
 *   ranks of its sessions on the island and of its anchors;
 * - six rounds; on equal key, the order received (working, then largest context, then id)
 *   breaks ties.
 * Places are finally given in this order, left to right (x increasing, the camera looks from
 * +z; at equal x, the back first).
 * `fils`: those with at least one session on the island; `ancres(f)`: the ranks of its ends
 * outside the island (empty for a proper thread without the human).
 */
/** @param {object} island @param {Array.<object>} threads @param {(f: object) => number[]} [anchors] */
function arrangeIsland(island, threads, anchors = () => []) {
  const m = island.m, n = m.length;
  if (n < 2 || !threads.length) return;
  const here = new Set(m.map((s) => s.id));
  const threadsOf = new Map(m.map((s) => [s.id, []]));
  const internalOnes = new Map(), fixed = new Map();
  for (const f of threads) {
    const ps = f.ps.filter((p) => here.has(p.id));
    internalOnes.set(f, ps);
    fixed.set(f, anchors(f));
    for (const p of ps) threadsOf.get(p.id).push(f);
  }
  const sum = (xs) => xs.reduce((a, x) => a + x, 0);
  // the start: threads without anchor by id, spread over the width of session ranks; the
  // others, at the average of their anchors
  const byId = threads.filter((f) => !fixed.get(f).length).sort((a, b) => cmp(a.id, b.id));
  const threadRank = new Map(byId.map((f, i) => [f, i * (n - 1) / Math.max(1, byId.length - 1)]));
  for (const f of threads) if (fixed.get(f).length) threadRank.set(f, sum(fixed.get(f)) / fixed.get(f).length);
  const middle = (n - 1) / 2;
  const key = (s) => {
    const fs = threadsOf.get(s.id);
    return fs.length ? fs.reduce((a, f) => a + threadRank.get(f), 0) / fs.length : middle;
  };
  let order = m;
  for (let turn = 0; turn < 6; turn++) {
    const keys = new Map(order.map((s) => [s, key(s)]));
    // Array.prototype.sort is stable: on equal key, the received order stays
    order = [...m].sort((a, b) => keys.get(a) - keys.get(b));
    const rank = new Map(order.map((s, i) => [s, i]));
    for (const f of threads) {
      const ps = internalOnes.get(f), fx = fixed.get(f);
      threadRank.set(f, (ps.reduce((a, p) => a + rank.get(p), 0) + sum(fx)) / (ps.length + fx.length));
    }
  }
  const positioned = m.map((s) => ({ x: s.lx, z: s.lz })).sort((a, b) => a.x - b.x || a.z - b.z);
  order.forEach((s, i) => { s.lx = positioned[i].x; s.lz = positioned[i].z; });
}

/**
 * The rank, on the island, of a ground point outside it: its projection on the left-right
 * axis of the island seen from the camera (x, the camera looks from +z), read between the
 * island places (0 the leftmost, n - 1 the rightmost, bounded at both ends).
 */
function seenRank(island, x) {
  const xs = island.m.map((s) => island.x + s.lx).sort((a, b) => a - b), n = xs.length;
  if (x <= xs[0]) return 0;
  if (x >= xs[n - 1]) return n - 1;
  let i = 0;
  while (xs[i + 1] < x) i++;
  const l = xs[i + 1] - xs[i];
  return l > 1e-9 ? i + (x - xs[i]) / l : i;
}

/**
 * after barycenter arrangement, place swaps within each island as long as they remove
 * on-screen line crossings (the default camera, from +z, at `elevation`), all lines counted:
 * session → thread, within and between islands, and thread → human. The scene is that of
 * `layoutG5`, simplified to depend only on what exists and who is where: a thread above
 * the center of its sessions, at its floor; a session head at a fixed height; neither
 * message count nor context enter (a thread gaining messages rearranges nothing). A swap is
 * only kept if it does strictly better; islands in crown order, swaps in place order: same
 * data, same arrangement. At most four rounds, and a work budget counted in line pairs
 * compared (`budgetEchanges`), not time: a large scene stops earlier, always at the same
 * point.
 */
function refineIslands(O, threads, humans, r, editable = null) {
  const el = r.elevation * Math.PI / 180, sE = Math.sin(el), cEnd = Math.cos(el);
  const floors = floorHeights(r), yTete = columnHead(30, r).y;
  const hums = humans.map((_, i) => ({ x: (i - (humans.length - 1) / 2) * 40, y: -r.hautHumain * cEnd }));
  const islandOf = new Map(O.map((island) => [island.repo, island]));
  const seenOnes = threads.filter((f) => f.ps.length).map((f) => ({ ps: f.ps, humain: f.humain, debut: 0,
    y: floors[threadFloor(f.humain, new Set(f.ps.map((p) => p.repo)).size)] }));
  if (!seenOnes.length) return;
  // the lines: one per session of a thread, one per human of a thread they are in
  const threadsOf = new Map();
  let nt = 0;
  seenOnes.forEach((v, i) => {
    v.debut = nt;
    nt += v.ps.length + (v.humain ? hums.length : 0);
    for (const p of v.ps) { if (!threadsOf.has(p)) threadsOf.set(p, []); threadsOf.get(p).push(i); }
  });
  const X1 = new Float64Array(nt), Y1 = new Float64Array(nt), X2 = new Float64Array(nt), Y2 = new Float64Array(nt);
  const end = new Array(nt), ofThread = new Int32Array(nt);
  const putDown = (i) => {
    const v = seenOnes[i];
    let x = 0, z = 0;
    for (const p of v.ps) { const island = islandOf.get(p.repo); x += island.x + p.lx; z += island.z + p.lz; }
    x /= v.ps.length; z /= v.ps.length;
    const fy = z * sE - v.y * cEnd;
    let k = v.debut;
    for (const p of v.ps) {
      const island = islandOf.get(p.repo);
      X1[k] = island.x + p.lx; Y1[k] = (island.z + p.lz) * sE - yTete * cEnd; X2[k] = x; Y2[k] = fy; end[k] = p; ofThread[k] = i; k++;
    }
    if (v.humain) hums.forEach((h, j) => { X1[k] = h.x; Y1[k] = h.y; X2[k] = x; Y2[k] = fy; end[k] = j; ofThread[k] = i; k++; });
  };
  seenOnes.forEach((_, i) => putDown(i));
  const o = (ax, ay, bx, by, cx, cy) => Math.sign((bx - ax) * (cy - ay) - (by - ay) * (cx - ax));
  const crossing = (a, b) => {
    if (end[a] === end[b]) return false;   // a common end
    if (Math.max(X1[a], X2[a]) < Math.min(X1[b], X2[b]) || Math.max(X1[b], X2[b]) < Math.min(X1[a], X2[a])
      || Math.max(Y1[a], Y2[a]) < Math.min(Y1[b], Y2[b]) || Math.max(Y1[b], Y2[b]) < Math.min(Y1[a], Y2[a])) return false;
    return o(X1[a], Y1[a], X2[a], Y2[a], X1[b], Y1[b]) !== o(X1[a], Y1[a], X2[a], Y2[a], X2[b], Y2[b])
      && o(X1[b], Y1[b], X2[b], Y2[b], X1[a], Y1[a]) !== o(X1[b], Y1[b], X2[b], Y2[b], X2[a], Y2[a]);
  };
  let budget = r.budgetEchanges ?? G5.budgetEchanges;
  // the crossings of the lines of threads `S` with all lines (each pair once)
  const countUp = (S) => {
    let c = 0;
    for (const i of S) {
      const v = seenOnes[i], end = v.debut + v.ps.length + (v.humain ? hums.length : 0);
      for (let a = v.debut; a < end; a++) {
        budget -= nt;
        for (let b = 0; b < nt; b++) {
          const fb = ofThread[b];
          if (fb === i || (S.has(fb) && fb < i)) continue;
          if (crossing(a, b)) c++;
        }
      }
    }
    return c;
  };
  const swap = (a, b) => { [a.lx, b.lx] = [b.lx, a.lx]; [a.lz, b.lz] = [b.lz, a.lz]; };
  for (let turn = 0; turn < 4 && budget > 0; turn++) {
    let better = false;
    for (const island of O) {
      if (editable && !editable.has(island)) continue;
      if (island.m.length < 2) continue;
      // in place order, left to right (at equal x, the back first)
      const m = [...island.m].sort((a, b) => a.lx - b.lx || a.lz - b.lz);
      for (let i = 0; i < m.length && budget > 0; i++) for (let j = i + 1; j < m.length && budget > 0; j++) {
        const fa = threadsOf.get(m[i]) || [], fb = threadsOf.get(m[j]) || [];
        if (!fa.length && !fb.length) continue;   // two sessions without a thread: nothing changes
        const S = new Set([...fa, ...fb]);
        const before = countUp(S);
        swap(m[i], m[j]);
        for (const k of S) putDown(k);
        if (countUp(S) < before) better = true;
        else { swap(m[i], m[j]); for (const k of S) putDown(k); }
      }
    }
    if (!better) break;
  }
}

/**
 * A proper thread is placed above the center of its sessions. Threads with exactly the same
 * sessions would fall on the same point: they line up in x around that center, in id order,
 * `ecartFils` apart; floor spreading does the rest.
 */
function setOwnThreads(fs, r) {
  const byMembers = new Map();
  for (const f of fs) {
    const key = f.mine.map((p) => p.id).sort().join('\u0000');
    if (!byMembers.has(key)) byMembers.set(key, []);
    byMembers.get(key).push(f);
  }
  for (const group of byMembers.values()) {
    group.sort((a, b) => cmp(a.id, b.id));
    const ps = group[0].mine;
    const cx = ps.reduce((a, p) => a + p.x, 0) / ps.length, cz = ps.reduce((a, p) => a + p.z, 0) / ps.length;
    group.forEach((f, i) => { f.x = cx + (i - (group.length - 1) / 2) * r.ecartFils; f.z = cz; });
  }
}

/** The top of an island seen from the camera: its tallest column, head included. */
function islandHeight(island, r) {
  if (!island.m.length) return 0;
  return Math.max(...island.m.map((n) => { const t = columnHead(n.pct, r); return t.y + t.ts * 0.6; }));
}

/** Seen from the camera, does a front island at `(x, z)` hide the human at the center? */
function hidesHuman(x, z, R, height, r) {
  const el = r.elevation * Math.PI / 180;
  return z > 0 && Math.abs(x) < R + r.rayonHumain
    && (z - R) * Math.sin(el) - height * r.masque * Math.cos(el) < -r.hautHumain * Math.cos(el) + r.rayonHumain;
}

/** Half the width of the name of an island, as much as its columns keep clear of it. */
function nameHalf(island, r) { return Math.min(30, plateWidth(island.repo, r) / 2); }

/** Seen from the camera, does a column of the front island stand before the name of the other? */
function coversName(a, b, r) {
  const [front, back] = a.z > b.z ? [a, b] : [b, a];
  const el = r.elevation * Math.PI / 180, reach = Math.cos(el) / Math.sin(el);
  const z = back.z + back.R, half = nameHalf(back, r) + r.rayonColonne;   // the name is on the edge facing the camera
  return front.m.some((n) => {
    const zc = front.z + n.lz;
    return zc > z && Math.abs(front.x + n.lx - back.x) < half
      && zc - reach * columnHeight(Math.max(35, n.pct || 0), r) < z;
  });
}

/** Would the names of two islands touch on screen? `unit`: scene units per pixel. */
function namesTouch(a, b, unit, r) {
  const sE = Math.sin(r.elevation * Math.PI / 180), h = Math.max(r.plaque * 1.3, 26 * unit);   // far away, a name keeps a size in pixels
  const half = (i) => (String(i.repo).length * 0.6 + 2.2) * h / 1.3 / 2;
  return Math.abs(a.z + a.R - b.z - b.R) * sE < h && Math.abs(a.x - b.x) < half(a) + half(b);
}

/** Scene units per pixel once the view frames a crown of radius `C` and the circles around it. */
const unitOf = (C) => (C + 150) / 530;

/** The radius of the crown: from the human to the far edge of the islands. */
function extentOf(O) { return Math.max(0, ...O.map((i) => Math.hypot(i.x, i.z) + i.R)); }

/**
 * Do two islands keep their distance, and does each leave the name of the other readable?
 */
function clearOf(a, b, unit, r) {
  const dx = a.x - b.x, dz = a.z - b.z, min = a.R + b.R + r.ecartIles;
  return dx * dx + dz * dz >= min * min && !namesTouch(a, b, unit, r) && !coversName(a, b, r);
}

/** The distance from the human to an island that straddles a crown of radius `C` (`lentPlan`). */
function straddle(C, R, share, r) { return C + r.margeCercle + r.margeQuartier + (2 * share - 1) * R; }

/**
 * The crown: the smallest circle around the human that holds every island, also under them.
 * Alone, an island lies under the human. Two islands keep `ecartIles` between them, none
 * hides the human nor the name of another. `lent`: repository -> share of its agents lent to
 * a team; such an island straddles the circle, where `lentPlan` puts it. Sets `x`, `z`.
 *
 * The radius grows by coarse steps until everything fits, then is refined: each radius that
 * is too small costs a whole search.
 */
export function packCrown(O, r = G5, lent = new Map()) {
  if (!O.length) return;
  for (const island of O) island.H = islandHeight(island, r);
  const home = O.filter((i) => !lent.has(i.repo)), away = O.filter((i) => lent.has(i.repo));
  const TURN = 64, RING = 8;
  const cos = [], sin = [];
  for (let i = 0; i < TURN; i++) { cos.push(Math.cos(i / TURN * Math.PI * 2)); sin.push(Math.sin(i / TURN * Math.PI * 2)); }
  let unit = 1;
  // the distances first, all of them: cheap, they refuse most places
  const fits = (a, set) => {
    for (let i = set.length - 1; i >= 0; i--) {
      const b = set[i], dx = a.x - b.x, dz = a.z - b.z, min = a.R + b.R + r.ecartIles;
      if (dx * dx + dz * dz < min * min) return false;
    }
    if (hidesHuman(a.x, a.z, a.R, a.H, r)) return false;
    for (const b of set) if (!clearOf(a, b, unit, r)) return false;
    return true;
  };
  const attempt = (C, order, wall, turn) => {
    const set = [];
    for (const [k, island] of away.entries()) {
      const D = straddle(C, island.R, lent.get(island.repo), r);
      let done = false;
      for (let i = 0; i < TURN && !done; i++) {
        const t = (turn + (k + i) * 7) % TURN;
        island.x = cos[t] * D; island.z = sin[t] * D;
        done = fits(island, set);
      }
      if (!done) return false;
      set.push(island);
    }
    for (const island of order) {
      const max = C - island.R;
      if (max < 0) return false;
      const n = Math.max(1, Math.ceil(max / RING));
      let done = false;
      for (let k = 0; k <= n && !done; k++) {
        const ring = wall ? n - k : k, rho = ring / n * max;
        // near the center, 64 places would be a few units apart
        const step = ring === 0 ? TURN : ring < 3 ? 4 : ring < 6 ? 2 : 1;
        for (let i = 0; i < TURN && !done; i += step) {
          island.x = cos[i] * rho; island.z = sin[i] * rho;
          done = fits(island, set);
        }
      }
      if (!done) return false;
      set.push(island);
    }
    return true;
  };
  const bySize = [...home].sort((a, b) => b.R - a.R || cmp(a.repo, b.repo));
  const orders = home.length > 1 ? [bySize, home] : [bySize];
  const turns = away.length ? [0, 32, 16, 48] : [0];
  const holds = (C) => {
    unit = unitOf(C);
    for (const turn of turns) for (const order of orders) for (const wall of [false, true]) {
      if (attempt(C, order, wall, turn)) return O.map((i) => ({ x: i.x, z: i.z }));
    }
    return null;
  };
  const all = home.length ? home : O;
  // no packing of discs fills more than nine tenths of a circle
  let low = Math.max(...all.map((i) => i.R), home.length > 1 ? Math.sqrt(home.reduce((x, i) => x + i.R * i.R, 0) / 0.9) : 0);
  let high = low, places = holds(high);
  while (!places && high < 6000) { low = high; high *= 1.08; places = holds(high); }
  if (!places) return;
  for (let k = 0; k < 3 && high > low; k++) {
    const mid = (low + high) / 2, better = holds(mid);
    if (better) { high = mid; places = better; } else low = mid;
  }
  O.forEach((island, i) => { island.x = places[i].x; island.z = places[i].z; });
}

/**
 * The gateway guests. Height: one floor above their thread (the highest if several), placed
 * on the plane at the barycenter of the threads they have access to (one today), pushed one
 * step outward so as not to fall under the thread; several guests of one spot spread around.
 * Without a known thread: either side of the humans, as before. Pure.
 */
export function setGuests(guests, posFrom, posH, nHumans, r = G5) {
  const groups = new Map();
  let freeOnes = 0;
  for (const x of guests) {
    const ps = (x.fils || []).map((id) => posFrom.get(id)).filter(Boolean);
    if (!ps.length) {
      const edge = ((nHumans - 1) / 2) * 40 + 40;
      posH.set(x.id, { x: (freeOnes % 2 ? -1 : 1) * (edge + Math.floor(freeOnes / 2) * 40), y: r.hautHumain, z: 0 });
      freeOnes++;
      continue;
    }
    const cx = ps.reduce((a, p) => a + p.x, 0) / ps.length, cz = ps.reduce((a, p) => a + p.z, 0) / ps.length;
    const key = `${Math.round(cx)}|${Math.round(cz)}`;
    if (!groups.has(key)) groups.set(key, { cx, cz, cy: Math.max(...ps.map((p) => p.y)), rf: Math.max(...ps.map((p) => p.r || 0)), xs: [] });
    groups.get(key).xs.push(x);
  }
  for (const g of groups.values()) {
    // outward (away from the center, where the human is); at the center: forward
    const d = Math.hypot(g.cx, g.cz);
    const ux = d > 1e-6 ? g.cx / d : 0, uz = d > 1e-6 ? g.cz / d : 1;
    const pas = g.rf + 14;
    g.xs.forEach((x, i) => {
      const a = (i - (g.xs.length - 1) / 2) * 0.6;   // a fan around the axis
      const ca = Math.cos(a), sa = Math.sin(a);
      const vx = ux * ca - uz * sa, vz = ux * sa + uz * ca;
      posH.set(x.id, { x: g.cx + vx * pas, y: r.hautHumain, z: g.cz + vz * pas });
    });
  }
}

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

function membership(island) { return island.m.map((n) => n.id).sort().join(' '); }

/**
 * Pulls the places of an island towards its middle, each along its own direction (who is left,
 * right, front or back stays so), never closer to another than the air of a fresh island.
 * Returns `{ places: Map(id -> {lx, lz}), R }`.
 */
function regroup(island, r) {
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
function tightenRing(ring, r, lent = new Map()) {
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
function shrinkIsland(island, r) {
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
function placesOf(O) {
  return {
    islands: new Map(O.map((i) => [i.repo, { x: i.x, z: i.z, R: i.R, fade: i.fade ?? 1 }])),
    sessions: new Map(O.flatMap((i) => i.m.map((n) => [n.id, { lx: n.lx, lz: n.lz }]))),
  };
}

/**
 * The glide from `from` to `to`, or null if nothing moves (unless `always`). What is new is
 * simply there.
 */
function planGlide(from, to, now, always) {
  const moves = (a, b) => a && Object.keys(b).some((k) => Math.abs(a[k] - b[k]) > 0.01);
  const any = [...to.islands].some(([repo, b]) => moves(from.islands.get(repo), b))
    || [...to.sessions].some(([id, b]) => moves(from.sessions.get(id), b))
    || Math.abs((from.circle ?? to.circle) - to.circle) > 0.01;
  return any || always ? { start: now, from, to } : null;
}

/** Moves islands and sessions to their point of the glide; returns its progress, 0 to 1. */
function applyGlide(O, glide, now, ms) {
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

function normKey(raw) {
  return String(raw || '').trim().toLowerCase();
}

const TWO_PI = Math.PI * 2;

/** Wraps an angle in radians into `[-Math.PI, Math.PI)`. */
export function normalizeAngle(a) {
  if (!Number.isFinite(a)) return 0;
  let x = (a + Math.PI) % TWO_PI;
  if (x < 0) x += TWO_PI;
  return x - Math.PI;
}

/** Signed shortest angular difference `a - b` in `[-Math.PI, Math.PI]`. */
function angularDiff(a, b) {
  return Math.atan2(Math.sin(a - b), Math.cos(a - b));
}

/**
 * Circular mean of angles in radians via vector sum `(sum w*cos, sum w*sin) -> atan2`.
 * Returns `null` when no finite angles are given or when opposing vectors cancel out.
 */
export function circularMeanAngle(angles, weights = null) {
  if (!Array.isArray(angles) || !angles.length) return null;
  let sx = 0;
  let sy = 0;
  let count = 0;
  for (let i = 0; i < angles.length; i++) {
    const a = angles[i];
    if (!Number.isFinite(a)) continue;
    const w = weights && Number.isFinite(weights[i]) ? weights[i] : 1;
    if (w <= 0) continue;
    sx += w * Math.cos(a);
    sy += w * Math.sin(a);
    count++;
  }
  if (!count || Math.hypot(sx, sy) < 1e-6) return null;
  return Math.atan2(sy, sx);
}

/**
 * Runs circular block-merging (Pool-Adjacent-Violators on S^1) on slots that all have
 * finite `target` angles and pre-scaled `effSpan` values. Guarantees zero overlap around
 * the entire circle while minimizing squared angular displacement from target angles.
 */
function relaxAnchoredSlots(items, effGap) {
  const ordered = [...items].sort((a, b) => (a.target - b.target) || cmp(a.id, b.id));
  const buildBlock = (members, targets, spans) => {
    const offs = new Array(members.length);
    offs[0] = spans[0] / 2;
    for (let i = 1; i < members.length; i++) {
      offs[i] = offs[i - 1] + (spans[i - 1] + spans[i]) / 2 + effGap;
    }
    const blockSpan = offs[members.length - 1] + spans[members.length - 1] / 2;
    let sum = 0;
    for (let i = 0; i < members.length; i++) {
      const rel = offs[i] - blockSpan / 2;
      sum += targets[i] - rel;
    }
    return {
      members,
      targets,
      spans,
      offs,
      blockSpan,
      center: sum / members.length,
    };
  };

  const blocks = ordered.map((item) => buildBlock([item], [item.target], [item.effSpan]));
  while (blocks.length > 1) {
    const m = blocks.length;
    let bestIdx = -1;
    let bestOverlap = 1e-9;
    for (let i = 0; i < m; i++) {
      const a = blocks[i];
      const b = blocks[(i + 1) % m];
      const dist = i + 1 < m ? (b.center - a.center) : ((b.center + TWO_PI) - a.center);
      const req = (a.blockSpan + b.blockSpan) / 2 + effGap;
      const overlap = req - dist;
      if (overlap > bestOverlap) {
        bestOverlap = overlap;
        bestIdx = i;
      }
    }
    if (bestIdx < 0) break;
    const a = blocks[bestIdx];
    const b = blocks[(bestIdx + 1) % m];
    if (bestIdx < m - 1) {
      const merged = buildBlock(
        [...a.members, ...b.members],
        [...a.targets, ...b.targets],
        [...a.spans, ...b.spans],
      );
      blocks.splice(bestIdx, 2, merged);
    } else {
      const merged = buildBlock(
        [...a.members, ...b.members],
        [...a.targets, ...b.targets.map((t) => t + TWO_PI)],
        [...a.spans, ...b.spans],
      );
      blocks.splice(m - 1, 1);
      blocks.splice(0, 1);
      blocks.push(merged);
    }
  }

  const placed = new Map();
  for (const blk of blocks) {
    for (let i = 0; i < blk.members.length; i++) {
      const item = blk.members[i];
      const rawCenter = blk.center + (blk.offs[i] - blk.blockSpan / 2);
      const center = normalizeAngle(rawCenter);
      placed.set(item.id, {
        id: item.id,
        center,
        aStart: center - item.effSpan / 2,
        aEnd: center + item.effSpan / 2,
        span: item.effSpan,
      });
    }
  }
  return placed;
}

/**
 * Places angular slots `{ id, span, target }` on the compass circle with minimum angular
 * gap `gap`, minimizing displacement from each slot's finite `target` angle.
 * - Slots without a target (`null` / `undefined`) are inserted into the largest open gap.
 * - When no slot has a target, slots are distributed evenly starting from `defaultStart`.
 * Returns an array of `{ id, center, aStart, aEnd, span }` matching input order.
 */
export function resolveCompassSlots(slots, gap = 0, defaultStart = 0) {
  if (!Array.isArray(slots) || !slots.length) return [];
  const cleanGap = Math.max(0, Number.isFinite(gap) ? gap : 0);
  const rawSpans = slots.map((s) => Math.max(0, Number.isFinite(s && s.span) ? s.span : 0));
  const totalSpans = rawSpans.reduce((acc, v) => acc + v, 0);
  const totalReq = totalSpans + slots.length * cleanGap;
  const maxBudget = TWO_PI - 1e-4;
  const scale = totalReq > maxBudget ? maxBudget / totalReq : 1;
  const effGap = cleanGap * scale;

  const items = slots.map((s, idx) => ({
    id: s && s.id != null ? String(s.id) : `slot:${idx}`,
    effSpan: rawSpans[idx] * scale,
    target: s && Number.isFinite(s.target) ? normalizeAngle(s.target) : null,
  }));

  const anchored = items.filter((it) => it.target !== null);
  const unanchored = items.filter((it) => it.target === null);

  if (!anchored.length) {
    const extra = Math.max(0, (TWO_PI - totalSpans * scale - slots.length * effGap) / slots.length);
    const stepGap = effGap + extra;
    let cursor = defaultStart;
    return items.map((it) => {
      const center = normalizeAngle(cursor);
      cursor += it.effSpan / 2 + stepGap;
      // Advance to next center after adding half of the next slot's span on next iteration.
      return {
        id: it.id,
        center,
        aStart: center - it.effSpan / 2,
        aEnd: center + it.effSpan / 2,
        span: it.effSpan,
      };
    }).map((res, idx, arr) => {
      // Recompute cleanly with exact center-to-center spacing when spans differ.
      if (idx === 0) return res;
      let acc = defaultStart;
      for (let j = 0; j < idx; j++) {
        acc += (items[j].effSpan + items[j + 1].effSpan) / 2 + stepGap;
      }
      const center = normalizeAngle(acc);
      return {
        id: items[idx].id,
        center,
        aStart: center - items[idx].effSpan / 2,
        aEnd: center + items[idx].effSpan / 2,
        span: items[idx].effSpan,
      };
    });
  }

  // Iteratively insert unanchored slots into the largest open gap between placed slots.
  const active = [...anchored];
  for (const ua of unanchored) {
    const current = relaxAnchoredSlots(active, effGap);
    const intervals = [...current.values()].map((p) => {
      let s = p.aStart % TWO_PI;
      if (s < 0) s += TWO_PI;
      return { s, e: s + p.span };
    }).sort((a, b) => a.s - b.s);

    let bestMid = normalizeAngle(defaultStart);
    let bestWidth = -Infinity;
    for (let i = 0; i < intervals.length; i++) {
      const cur = intervals[i];
      const next = intervals[(i + 1) % intervals.length];
      const gapEnd = i + 1 < intervals.length ? next.s : (next.s + TWO_PI);
      const width = gapEnd - cur.e;
      if (width > bestWidth + 1e-9) {
        bestWidth = width;
        bestMid = normalizeAngle(cur.e + width / 2);
      }
    }
    active.push({ ...ua, target: bestMid });
  }

  const finalMap = relaxAnchoredSlots(active, effGap);
  return items.map((it) => finalMap.get(it.id));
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

/**
 * The G5 layout.
 *  input: { sessions: [{ id, repo, travaille, pct, isMine?, ownerName? }], fils: [{ id, msgs,
 *  membres: [session id], humain: bool, shared?: bool, teamId?: number }], humains: [{ id,
 *  invite?, teammate?, peerName? }], sharing?: { teams, standalonePeers, organization } }
 *  returns: { sessions: Map(id -> {x, y, z, h}), fils: Map(id -> {x, y, z, r}), humains:
 *  Map(id -> {x, y, z}), iles: [{repo, x, z, R, n, travail}], regle: {x, z, hmax, socle},
 *  etage, etages: {humain, depot, entre}, b2?: { myCircleR, rIn, rOut, orgR, satR, quarters,
 *  satellites, organization } }
 *  (`etage`: the bottom floor)
 *  With a `memoire` and a clock (`settings.now`, in ms) what changes glides (see `GLIDE`): the
 *  result then says `gliding` (lay out again soon) and `tightens` (sessions just left, the
 *  scene closes up), and an emptied island is listed with `n: 0` and its `fade`.
 */
export function layoutG5(entry, settings = G5) {
  const r = { ...G5, ...settings };
  const b2Active = Boolean(entry && entry.sharing);
  const mem = r.memoire && r.memoire.iles && r.memoire.sessions ? r.memoire : null;
  const allSessions = (entry.sessions || []).map((s) => ({
    id: s.id, code: s.code || null, relais: s.relais || null,
    repo: s.repo || NO_REPOSITORY, travaille: !!s.travaille, pct: s.pct, r: footprint(s.pct),
    isMine: s.isMine !== false, ownerName: s.ownerName || null,
    lentTeam: lentTeamOf(s, entry.sharing, b2Active),
  }));
  // my agents lent to one team sit in that team's quarter, not on a repository island
  const sessions = b2Active ? allSessions.filter((s) => s.isMine && s.lentTeam == null) : allSessions;
  const extSessions = b2Active ? allSessions.filter((s) => !s.isMine) : [];
  const lentSessions = b2Active ? allSessions.filter((s) => s.isMine && s.lentTeam != null) : [];
  const byId = new Map(allSessions.map((n) => [n.id, n]));
  const ownById = new Map(sessions.map((n) => [n.id, n]));
  const threads = (entry.fils || []).map((f) => {
    const allPs = [...new Set(f.membres || [])].map((id) => byId.get(id)).filter(Boolean);
    const ownPs = b2Active ? allPs.filter((p) => ownById.has(p.id)) : allPs;
    // only someone else's sessions share a thread: mine lent to a team are on no island, yet
    // they remain mine
    const extPs = b2Active ? allPs.filter((p) => !p.isMine) : [];
    return {
      id: f.id, msgs: f.msgs || 0, humain: !!f.humain,
      shared: Boolean(f.shared || extPs.length > 0),
      teamId: f.teamId ?? null,
      ps: ownPs,   // on my islands: they arrange them
      mine: b2Active ? allPs.filter((p) => p.isMine) : allPs,   // the lent ones too: they place the thread
      extPs,
    };
  });

  // the affinity between repositories
  const sharing = new Map();
  for (const f of threads) {
    const rs = [...new Set(f.ps.map((p) => p.repo))];
    for (const a of rs) for (const b of rs) if (a !== b) sharing.set(a + '|' + b, (sharing.get(a + '|' + b) || 0) + 1);
  }

  // the islands
  const byRepository = new Map();
  for (const n of sessions) {
    if (!byRepository.has(n.repo)) byRepository.set(n.repo, []);
    byRepository.get(n.repo).push(n);
  }
  // repositories whose agents are lent to ONE team: their island straddles the circle
  const lentShares = new Map(), lentTeams = new Map();
  for (const ls of lentSessions) {
    if (!lentTeams.has(ls.repo)) lentTeams.set(ls.repo, []);
    lentTeams.get(ls.repo).push(ls.lentTeam);
  }
  for (const [repo, list] of lentTeams) {
    const n = (byRepository.get(repo) || []).length;
    if (n && new Set(list).size === 1) lentShares.set(repo, Math.min(0.5, Math.max(0.25, list.length / (n + list.length))));
  }
  // the circle around my islands; one that straddles it, or that fades away, does not push it
  const circleOf = (islands) => {
    const there = islands.filter((island) => !island.ghost), home = there.filter((island) => !lentShares.has(island.repo));
    return Math.max(60, extentOf(home.length ? home : there)) + r.margeCercle;
  };
  const ownOnes = ownThreads(b2Active ? threads.filter((f) => !f.shared) : threads);
  const now = Number.isFinite(r.now) ? r.now : null;
  let O, glide = null, glided = 1, tightens = false;   // tightens: sessions just left
  if (mem && mem.iles.size > 0) {
    // organic mode: existing islands and sessions stay anchored
    const knownIslands = [], newIslands = [];
    for (const [repo, m] of byRepository) {
      const islandMemory = mem.iles.get(repo);
      const island = { repo, m, x: islandMemory ? islandMemory.x : 0, z: islandMemory ? islandMemory.z : 0,
        R: islandMemory ? islandMemory.R : r.rayonMin, pas: islandMemory ? islandMemory.pas : 0,
        travail: m.filter((n) => n.travaille).length };
      if (islandMemory) knownIslands.push(island);
      else {
        m.sort((a, b) => (b.r - a.r) || cmp(a.id, b.id));
        arrange(island, r);
        newIslands.push(island);
      }
    }
    if (now !== null) {
      // an emptied island fades where it was
      for (const [repo, islandMemory] of mem.iles) {
        if (byRepository.has(repo)) continue;
        knownIslands.push({ repo, m: [], x: islandMemory.x, z: islandMemory.z, R: islandMemory.R,
          pas: islandMemory.pas, travail: 0, ghost: true, fade: islandMemory.fade ?? 1 });
      }
    }
    // who lost a session: a handoff, whose heir takes the place, loses none
    const lost = new Set();
    let changed = newIslands.length > 0;
    for (const island of knownIslands) {
      const was = mem.iles.get(island.repo).ids;
      if (was === membership(island)) continue;
      changed = true;
      const here = new Set(island.m.map((n) => n.id));
      const heirs = island.m.filter((n) => !mem.sessions.has(n.id)
        && (n.relais || []).some((code) => (mem.parCode && mem.parCode.get(code) || {}).repo === island.repo)).length;
      if (was.split(' ').filter((id) => id && !here.has(id)).length > heirs) lost.add(island.repo);
    }
    glide = now !== null ? mem.glide || null : null;
    if (r.tighten && now !== null) changed = true;   // a layer changed: the crown may close up
    if (glide && changed) {
      // someone arrives or leaves meanwhile: a new glide, from where things are
      for (const repo of glide.lost || []) lost.add(repo);
      glide = null;
    }
    const closing = now !== null && (lost.size > 0 || !!r.tighten);
    const placed = [...knownIslands];
    newIslands.sort((a, b) => b.m.length - a.m.length || cmp(a.repo, b.repo));
    for (const island of newIslands) {
      insertOrganicIsland(island, placed, sharing, r, lentShares);
      placed.push(island);
    }
    O = placed;
    const standing = O.filter((island) => !island.ghost);
    const islandOf = new Map(O.map((island) => [island.repo, island]));
    for (const island of knownIslands) {
      if (glide || island.ghost) continue;
      const islandMemory = mem.iles.get(island.repo);
      arrangeSessionsOrganic(island, islandMemory, mem, threads, islandOf, r);
      // with a clock, a disc only shrinks by losing a session
      if (now !== null) island.R = Math.max(island.R, islandMemory.R);
    }
    if (glide) {
      for (const island of knownIslands) {
        for (const n of island.m) { const p = mem.sessions.get(n.id); n.lx = p.lx; n.lz = p.lz; }
      }
    }
    for (const island of newIslands) {
      const fs = threads.filter((f) => f.ps.some((p) => p.repo === island.repo));
      arrangeIsland(island, fs, (f) => {
        const a = f.ps.filter((p) => p.repo !== island.repo && islandOf.has(p.repo)).map((p) => seenRank(island, islandOf.get(p.repo).x));
        if (f.humain) a.push(seenRank(island, 0));
        return a;
      });
    }
    if (newIslands.some((island) => island.m.length >= 2)) {
      refineIslands(standing, threads, (entry.humains || []).filter((x) => !x.invite && !x.teammate), r, new Set(newIslands));
    }
    if (!glide) {
      if (now !== null) for (const island of standing) if (lost.has(island.repo)) shrinkIsland(island, r);
      separateIslandCollisions(standing, r);
      if (closing) {
        for (const island of standing) island.H = islandHeight(island, r);
        tightenRing(standing, r, lentShares);
      }
      tightens = closing;
      if (now !== null && changed) {
        for (const island of O) if (island.ghost) island.fade = 0;
        const to = { ...placesOf(O), circle: circleOf(O) };
        glide = planGlide({ islands: mem.iles, sessions: mem.sessions, circle: mem.circle, shown: mem.shown }, to, now,
          lentShares.size > 0);   // what a straddling island pushes aside is only known once shown
        if (glide) glide.lost = lost;
      }
    }
    if (glide) {
      glided = applyGlide(O, glide, now, r.glideMs ?? GLIDE.ms);
      if (glided >= 1) { O = standing; glide = null; }
    } else if (now !== null) O = standing;
  } else {
    const islands = [];
    for (const [repo, m] of byRepository) {
      // the order that breaks arrangement ties: working, then largest context, then id
      m.sort((a, b) => (b.travaille - a.travaille) || (b.r - a.r) || cmp(a.id, b.id));
      const island = { repo, m, x: 0, z: 0, R: r.rayonMin, travail: m.filter((n) => n.travaille).length };
      arrange(island, r);
      islands.push(island);
    }
    O = islandOrder(islands, sharing);
    // the crown around the human; it does not depend on which session takes which place:
    // once islands are placed, each arranges itself, its threads towards the human and other
    // islands drawn on their side
    packCrown(O, r, lentShares);
    const islandOf = new Map(O.map((island) => [island.repo, island]));
    const xHumain = 0;   // the humans, side by side around x = 0
    for (const island of O) {
      const fs = threads.filter((f) => f.ps.some((p) => p.repo === island.repo));
      arrangeIsland(island, fs, (f) => {
        const a = f.ps.filter((p) => p.repo !== island.repo).map((p) => seenRank(island, islandOf.get(p.repo).x));
        if (f.humain) a.push(seenRank(island, xHumain));
        return a;
      });
    }
    refineIslands(O, threads, (entry.humains || []).filter((x) => !x.invite && !x.teammate), r);   // without the guests
  }
  const posS = new Map();
  for (const island of O) for (const n of island.m) {
    n.x = island.x + n.lx; n.z = island.z + n.lz;
    const t = columnHead(n.pct, r);
    posS.set(n.id, { x: n.x, y: t.y, z: n.z, h: t.h });
  }

  const islandByRepo = new Map(O.map((island) => [island.repo, island]));
  const localPointAngle = (p) => {
    if (!p) return null;
    if (Math.hypot(p.x, p.z) > 1e-3) return Math.atan2(p.z, p.x);
    const il = islandByRepo.get(p.repo);
    if (il && Math.hypot(il.x, il.z) > 1e-3) return Math.atan2(il.z, il.x);
    return null;
  };
  const threadLocalAngle = (f) => {
    if (!f || !f.ps || !f.ps.length) return null;
    const angs = f.ps.map(localPointAngle).filter(Number.isFinite);
    return circularMeanAngle(angs);
  };

  // Display positions derived from the stored base positions of O: lent-agent bites and neighbor
  // displacements mutate only these display copies so `memory.iles` stays anchored across refreshes.
  const displayIslands = O.map((island) => ({ island, x: island.x, z: island.z, R: island.R, ghost: !!island.ghost }));
  const displayByRepo = new Map(displayIslands.map((d) => [d.island.repo, d]));

  // Compute B2 perimeter (team quarters, satellite circles, outer org ring) when sharing is active.
  let b2 = null;
  const circleEnd = glide ? glide.to.circle : circleOf(O);
  const myCircleR = glide && Number.isFinite(glide.from.circle)
    ? glide.from.circle + (circleEnd - glide.from.circle) * glided : circleEnd;
  const satByName = new Map();
  const satById = new Map();
  const quarterById = new Map();
  if (b2Active) {
    // Compute circular barycenter target angles for each peer and team from shared threads.
    const teammatePeersByThread = new Map();
    for (const h of entry.humains || []) {
      if (!h || !h.teammate || !Array.isArray(h.fils)) continue;
      const pk = normKey(h.peerName || (h.id ? String(h.id).replace(/^h:/, '') : ''));
      if (!pk) continue;
      for (const tid of h.fils) {
        if (!teammatePeersByThread.has(tid)) teammatePeersByThread.set(tid, []);
        teammatePeersByThread.get(tid).push(pk);
      }
    }
    const peerToTeamId = new Map();
    for (const team of (entry.sharing && entry.sharing.teams) || []) {
      if (!team) continue;
      for (const p of team.peers || []) {
        if (p && p.name) peerToTeamId.set(normKey(p.name), team.id);
        if (p && p.handle) peerToTeamId.set(normKey(p.handle), team.id);
      }
    }
    const peerRawAngles = new Map();
    const teamRawAngles = new Map();
    const pushMapAngle = (map, key, ang) => {
      if (!map.has(key)) map.set(key, []);
      map.get(key).push(ang);
    };
    for (const f of threads) {
      const ang = threadLocalAngle(f);
      if (!Number.isFinite(ang)) continue;
      const threadPeers = new Set();
      for (const p of f.extPs || []) {
        const pk = normKey(p && p.ownerName);
        if (pk) threadPeers.add(pk);
      }
      for (const pk of teammatePeersByThread.get(f.id) || []) {
        threadPeers.add(pk);
      }
      for (const pk of threadPeers) pushMapAngle(peerRawAngles, pk, ang);

      const threadTeams = new Set();
      if (f.teamId != null) threadTeams.add(f.teamId);
      for (const pk of threadPeers) {
        if (peerToTeamId.has(pk)) threadTeams.add(peerToTeamId.get(pk));
      }
      for (const tid of threadTeams) pushMapAngle(teamRawAngles, tid, ang);
    }
    // a repository with an agent lent to a team pulls that team's quarter towards its island,
    // with as many votes as the team's shared threads together (the two sources weigh the same)
    const lentVotes = new Map();
    for (const ls of lentSessions) {
      const il = islandByRepo.get(ls.repo);
      const ang = il ? localPointAngle({ x: il.x, z: il.z, repo: ls.repo }) : null;
      if (!Number.isFinite(ang)) continue;
      if (!lentVotes.has(ls.lentTeam)) lentVotes.set(ls.lentTeam, new Map());
      lentVotes.get(ls.lentTeam).set(ls.repo, ang);
    }
    for (const [tid, byRepo] of lentVotes) {
      const base = (teamRawAngles.get(tid) || []).length || byRepo.size;
      for (const ang of byRepo.values()) {
        for (let i = 0; i < Math.max(1, Math.round(base / byRepo.size)); i++) pushMapAngle(teamRawAngles, tid, ang);
      }
    }
    const peerAngles = new Map();
    for (const [pk, list] of peerRawAngles) {
      const mean = circularMeanAngle(list);
      if (Number.isFinite(mean)) peerAngles.set(pk, mean);
    }
    const teamAngles = new Map();
    // the quarter of a team faces the island that straddles it
    for (const [repo] of lentShares) {
      const il = islandByRepo.get(repo), ang = il && localPointAngle({ x: il.x, z: il.z, repo });
      if (Number.isFinite(ang)) teamRawAngles.set(lentTeams.get(repo)[0], [ang]);
    }
    for (const [tid, list] of teamRawAngles) {
      const mean = circularMeanAngle(list);
      if (Number.isFinite(mean)) teamAngles.set(tid, mean);
    }

    b2 = layoutB2Perimeter(myCircleR, entry.sharing, extSessions, { teamAngles, peerAngles, r });
    for (const q of b2.quarters) quarterById.set(q.id, q);
    for (const sat of b2.satellites) {
      satByName.set(normKey(sat.name), sat);
      satById.set(sat.id, sat);
      if (sat.handle) satByName.set(normKey(sat.handle), sat);
    }

    // Place external sessions (is_mine === false) on their owner's satellite circle.
    const extBySat = new Map();
    const unmatchedExt = [];
    for (const s of extSessions) {
      const sat = satByName.get(normKey(s.ownerName));
      if (sat) {
        if (!extBySat.has(sat)) extBySat.set(sat, []);
        extBySat.get(sat).push(s);
      } else {
        unmatchedExt.push(s);
      }
    }
    for (const [sat, list] of extBySat) {
      list.sort((a, b) => cmp(a.id, b.id));
      const k = list.length;
      const agentR = sat.r * 0.52;
      list.forEach((s, j) => {
        let a;
        if (k === 1) a = sat.angle + Math.PI * 0.72;
        else if (k === 2) a = sat.angle + (j === 0 ? -Math.PI * 0.5 : Math.PI * 0.5);
        else a = sat.angle + Math.PI + (j / k) * Math.PI * 2;
        s.x = sat.x + Math.cos(a) * agentR;
        s.z = sat.z + Math.sin(a) * agentR;
        const effPct = s.pct != null && Number.isFinite(s.pct) ? s.pct : 38 + (j % 3) * 4;
        const t = columnHead(effPct, r);
        posS.set(s.id, { x: s.x, y: t.y, z: s.z, h: t.h });
      });
    }
    for (const [teamId, list] of lentByTeam(lentSessions)) {
      const q = quarterById.get(teamId);
      if (!q) { unmatchedExt.push(...list); continue; }
      for (const pos of lentPlaces(q, list.length)) {
        const s = list[pos.i];
        s.x = pos.x; s.z = pos.z;
        const effPct = s.pct != null && Number.isFinite(s.pct) ? s.pct : 40 + (pos.i % 3) * 4;
        const t = columnHead(effPct, r);
        posS.set(s.id, { x: s.x, y: t.y, z: s.z, h: t.h });
      }
    }
    // the island of a repository whose agents are lent to ONE team moves its center towards that
    // quarter (same radius), by the share of lent agents; its home agents gather on the side at
    // home, the lent ones in the quarter; the neighbors it would cover move apart
    const lentByRepo = new Map();
    for (const s of lentSessions) {
      if (s.x === undefined) continue;
      if (!lentByRepo.has(s.repo)) lentByRepo.set(s.repo, []);
      lentByRepo.get(s.repo).push(s);
    }
    const place = (n, x, z) => {
      n.x = x; n.z = z;
      const t = columnHead(n.pct, r);
      posS.set(n.id, { x, y: t.y, z, h: t.h });
    };
    for (const [repo, list] of lentByRepo) {
      const target = displayByRepo.get(repo);
      const island = target && target.island;
      const teamIds = new Set(list.map((s) => s.lentTeam));
      const q = teamIds.size === 1 ? quarterById.get([...teamIds][0]) : null;
      if (!island || island.ghost || !q || !island.m.length) continue;
      const plan = lentPlan(island, q, island.m.length, list.length);
      target.x = plan.center.x; target.z = plan.center.z;
      for (const n of island.m) place(n, plan.home.x + n.lx * plan.home.scale, plan.home.z + n.lz * plan.home.scale);
      const step = Math.min(18, (plan.R * 1.2) / Math.max(1, list.length));
      list.forEach((n, i) => {
        const off = (i - (list.length - 1) / 2) * step;
        place(n, plan.lent.x + plan.t.x * off, plan.lent.z + plan.t.z * off);
      });
      const others = displayIslands.filter((d) => d !== target && !d.ghost);
      for (const d of makeRoomForBite({ x: target.x, z: target.z, R: target.R }, others, r.ecartIles)) {
        for (const n of d.island.m) place(n, d.x + n.lx, d.z + n.lz);
      }
    }
    // what a straddling island pushes aside glides too
    if (glide && glide.from.shown) {
      for (const d of displayIslands) {
        const was = glide.from.shown.get(d.island.repo);
        if (!was) continue;
        const dx = (was.x - d.x) * (1 - glided), dz = (was.z - d.z) * (1 - glided);
        d.x += dx; d.z += dz;
        for (const n of [...d.island.m, ...(lentByRepo.get(d.island.repo) || [])]) place(n, n.x + dx, n.z + dz);
      }
    }
    unmatchedExt.forEach((s, i) => {
      const a = Math.PI / 2 + (i - (unmatchedExt.length - 1) / 2) * 0.25;
      const orbit = b2.rIn + b2.satR;
      s.x = Math.cos(a) * orbit;
      s.z = Math.sin(a) * orbit;
      const effPct = s.pct != null && Number.isFinite(s.pct) ? s.pct : 40 + (i % 3) * 4;
      const t = columnHead(effPct, r);
      posS.set(s.id, { x: s.x, y: t.y, z: s.z, h: t.h });
    });
  }

  // the human, at the center of the crown, under the thread floor (several: side by side)
  const hums = entry.humains || [];
  const posH = new Map();
  // gateway guests, at the same level (placed lower, once threads are placed: on a ring, in
  // the direction of their threads).
  const truthy = hums.filter((x) => !x.invite && !x.teammate);
  const guests = hums.filter((x) => x.invite && !x.teammate);
  const peers = hums.filter((x) => x.teammate);
  truthy.forEach((x, i) => posH.set(x.id, { x: (i - (truthy.length - 1) / 2) * 40, y: r.hautHumain, z: 0 }));
  if (b2) {
    // Each teammate / cross-team peer sits at the center of their own satellite circle,
    // at the same elevation as the main human node (even without agents or machines).
    for (const p of peers) {
      const sat = satById.get(p.id) || satByName.get(normKey(p.peerName)) || satByName.get(normKey(p.id.replace(/^h:/, '')));
      if (sat) posH.set(p.id, { x: sat.x, y: r.hautHumain, z: sat.z });
    }
  }

  // the thread floor
  const nmax = Math.max(1, ...threads.map((f) => f.msgs));
  for (const f of threads) f.r = 3.2 + 7 * Math.sqrt(f.msgs / nmax);
  for (const fs of ownOnes.values()) setOwnThreads(fs, r);
  const floors = floorHeights(r);
  for (const f of threads) {
    if (b2 && f.shared) {
      // Shared thread diamond perched between my circle and the teammate's satellite circle.
      const sats = [];
      const seenSat = new Set();
      for (const p of f.extPs) {
        const sat = satByName.get(normKey(p.ownerName));
        if (sat && !seenSat.has(sat)) { seenSat.add(sat); sats.push(sat); }
      }
      if (!sats.length && f.teamId != null) {
        for (const sat of b2.satellites) {
          if (sat.teamId === f.teamId) sats.push(sat);
        }
      }
      let ang = 0;
      if (sats.length) {
        const sx = sats.reduce((acc, s) => acc + s.x, 0) / sats.length;
        const sz = sats.reduce((acc, s) => acc + s.z, 0) / sats.length;
        ang = Math.atan2(sz, sx);
      } else if (f.teamId != null && quarterById.has(f.teamId)) {
        ang = quarterById.get(f.teamId).aMid;
      }
      const bridgeR = b2.myCircleR + 12;
      f.x = Math.cos(ang) * bridgeR;
      f.z = Math.sin(ang) * bridgeR;
      continue;
    }
    if (new Set(f.mine.map((p) => p.repo)).size === 1) continue;   // proper: already placed
    if (f.mine.length) {
      f.x = f.mine.reduce((a, p) => a + p.x, 0) / f.mine.length;
      f.z = f.mine.reduce((a, p) => a + p.z, 0) / f.mine.length;
    } else {
      // a thread without session (the human alone): near them
      f.x = 0; f.z = 24;
    }
  }
  for (let k = 0; k < 300; k++) {
    for (let i = 0; i < threads.length; i++) for (let j = i + 1; j < threads.length; j++) {
      const a = threads[i], b = threads[j];
      let dx = b.x - a.x, dz = b.z - a.z, d = Math.hypot(dx, dz);
      if (d < 1e-6) {
        // Spread coincident threads tangentially if perched on the B2 bridge ring, else in x.
        if (b2 && a.shared && b.shared) {
          const ang = Math.atan2(a.z, a.x);
          dx = -Math.sin(ang) * 0.01; dz = Math.cos(ang) * 0.01; d = 0.01;
        } else {
          dx = 0.01; dz = 0; d = 0.01;
        }
      }
      const min = a.r + b.r + r.ecartFils;
      if (d < min) { const q = (min - d) / 2 / d; a.x -= dx * q; a.z -= dz * q; b.x += dx * q; b.z += dz * q; }
    }
  }
  const posFrom = new Map(threads.map((f) => [f.id, {
    x: f.x,
    y: b2 && f.shared ? floors.entre : floors[threadFloor(f.humain, new Set(f.mine.map((p) => p.repo)).size)],
    z: f.z,
    r: f.r,
  }]));
  if (b2 && (b2.quarters.length || b2.satellites.length)) {
    // External guests sit strictly OUTSIDE the outer organization dotted ring, oriented at
    // the circular barycenter of the repos/threads they participate in, with clean minimum
    // angular separation so multiple guests on the same repo never overlap.
    const guestR = b2.orgR + r.margeInvites;
    const guestMinSep = Math.max(0.26, 2 * Math.asin(Math.min(0.5, 64 / guestR)));
    const threadById = new Map(threads.map((f) => [f.id, f]));
    const guestSlots = guests.map((g) => {
      const angs = [];
      for (const tid of g.fils || []) {
        const f = threadById.get(tid);
        const la = threadLocalAngle(f);
        if (Number.isFinite(la)) {
          angs.push(la);
          continue;
        }
        const p = posFrom.get(tid);
        if (p && Math.hypot(p.x, p.z) > 1e-3) {
          angs.push(Math.atan2(p.z, p.x));
        }
      }
      return {
        id: g.id,
        span: 0,
        target: circularMeanAngle(angs),
      };
    });
    const resolvedGuests = resolveCompassSlots(guestSlots, guestMinSep, 0.58);
    for (const rg of resolvedGuests) {
      posH.set(rg.id, { x: Math.cos(rg.center) * guestR, y: r.hautHumain, z: Math.sin(rg.center) * guestR });
    }
  } else {
    // No team ring shown: guests sit at the edge of the islands, where the team quarters would
    // begin, in the direction of their threads. No further: the camera frames them, and the
    // view must stay readable from afar.
    // The direction comes from the sessions, not from the threads: those shift with their
    // size, so with each message. Sorted: the order of the read does not move anyone.
    const guestR = myCircleR + r.margeInvites;
    const guestMinSep = Math.max(0.26, 2 * Math.asin(Math.min(0.5, 64 / guestR)));
    const threadById = new Map(threads.map((f) => [f.id, f]));
    const guestSlots = [...guests].sort((a, b) => cmp(a.id, b.id)).map((g) => {
      const angs = [];
      for (const tid of g.fils || []) {
        const f = threadById.get(tid);
        if (!f) continue;
        // a thread without session is in front of the human
        const a = f.ps.length ? threadLocalAngle(f) : Math.PI / 2;
        if (Number.isFinite(a)) angs.push(a);
      }
      return { id: g.id, span: 0, target: circularMeanAngle(angs) };
    });
    for (const rg of resolveCompassSlots(guestSlots, guestMinSep, 0.58)) {
      posH.set(rg.id, { x: Math.cos(rg.center) * guestR, y: r.hautHumain, z: Math.sin(rg.center) * guestR });
    }
    // Without sharing, teammates gravitate near their threads.
    if (!b2) setGuests(peers, posFrom, posH, truthy.length, r);
  }

  // the ruler, left of the first rank
  const xs = O.map((island) => island.x - island.R), zs = sessions.map((n) => n.z);
  const rule = {
    x: (b2 ? -b2.orgR - 24 : (xs.length ? Math.min(...xs) : 0) - 14),
    z: zs.length ? (Math.min(...zs) + Math.max(...zs)) / 2 : 0,
    hmax: r.hauteurMax, socle: r.socle,
  };
  const byCode = new Map(mem && mem.parCode ? mem.parCode : []);
  for (const n of sessions) {
    if (n.code) byCode.set(n.code, { repo: n.repo, lx: n.lx, lz: n.lz });
  }
  while (byCode.size > 500) byCode.delete(byCode.keys().next().value);
  const memory = {
    format: r.format || 16 / 9,
    iles: new Map(O.map((island) => [island.repo, { x: island.x, z: island.z, R: island.R, pas: island.pas,
      ids: membership(island), fade: island.fade ?? 1 }])),
    glide, circle: myCircleR, shown: new Map(displayIslands.map((d) => [d.island.repo, { x: d.x, z: d.z }])),
    sessions: new Map(sessions.map((n) => [n.id, { repo: n.repo, lx: n.lx, lz: n.lz }])),
    parCode: byCode,
  };
  return {
    sessions: posS, fils: posFrom, humains: posH, regle: rule, etage: r.etage, etages: floors, memoire: memory,
    iles: displayIslands.map(({ island, x, z }) => ({ repo: island.repo, x, z, R: island.R, n: island.m.length, travail: island.travail,
      membres: island.m.map((n) => n.id), ...(island.ghost ? { fade: island.fade } : {}) })),
    gliding: !!glide, tightens,
    ...(b2 ? { b2 } : {}),
  };
}

/**
 * The screen ellipse of an island (circular ground seen at a slant): center `cx, cy`,
 * half-axes `rx, ry`. Is a point inside?
 */
export function insideEllipse(e, x, y) {
  if (!e || !(e.rx > 0) || !(e.ry > 0)) return false;
  const u = (x - e.cx) / e.rx, v = (y - e.cy) / e.ry;
  return u * u + v * v < 1;
}

/**
 * Does a label box (g, d: left, right; h2, b: top, bottom, in px) overflow onto another
 * repository's island? Four corners (inset 3 px) and the center.
 */
export function withSomeoneElse(box, ellipses, repo) {
  const pts = [[box.g + 3, box.h2 + 3], [box.d - 3, box.h2 + 3], [box.g + 3, box.b - 3],
    [box.d - 3, box.b - 3], [(box.g + box.d) / 2, (box.h2 + box.b) / 2]];
  return ellipses.some((e) => e.repo !== repo && pts.some(([x, y]) => insideEllipse(e, x, y)));
}

/**
 * A point at fraction `p` of a vaulted link: the quadratic arc the scene draws between its two
 * ends, whose control point is the middle raised by `dist * vault`. Without vault, the straight
 * segment. The electrons ride this arc so they stay on the drawn line.
 */
export function vaultPoint(a, b, p, vault) {
  const ax = a.x || 0, ay = a.y || 0, az = a.z || 0;
  const bx = b.x || 0, by = b.y || 0, bz = b.z || 0;
  if (!(vault > 0)) return { x: ax + (bx - ax) * p, y: ay + (by - ay) * p, z: az + (bz - az) * p };
  const dist = Math.hypot(bx - ax, by - ay, bz - az);
  const cx = (ax + bx) / 2, cy = (ay + by) / 2 + dist * vault, cz = (az + bz) / 2;
  const u = 1 - p;
  return {
    x: u * u * ax + 2 * u * p * cx + p * p * bx,
    y: u * u * ay + 2 * u * p * cy + p * p * by,
    z: u * u * az + 2 * u * p * cz + p * p * bz,
  };
}
