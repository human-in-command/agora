// @ts-check
/*
 * Odea v2 — network-g5-islands-pure.js: the islands of the G5 layout: their organic radius, the insertion of a new one, the collisions, the arrangement of the sessions and their threads and the absolute positions of the sessions, the refinement of the crossings, the crown around the human and its circle, and the guests. It reads the measures and the lent plan: layer 3.
 *
 * Pure logic: neither DOM nor network.
 */

import { G5, clearOf, cmp, columnHead, extentOf, floorHeights, footprint, hidesHuman, islandHeight, plateWidth, straddle, threadFloor, unitOf } from './network-g5-measures-pure.js';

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
export function arrange(island, r) {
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
export function organicIslandRadius(island, islandMemory, r, hasAdded = false) {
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
export function insertOrganicIsland(island, placed, sharing, r, lent = new Map()) {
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

export function separateIslandCollisions(O, r) {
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
export function arrangeSessionsOrganic(island, islandMemory, mem, threads, islandOf, r) {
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
export function ownThreads(threads) {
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
export function arrangeIsland(island, threads, anchors = () => []) {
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
export function seenRank(island, x) {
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
export function refineIslands(O, threads, humans, r, editable = null) {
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
export function setOwnThreads(fs, r) {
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
 * The absolute positions of the sessions: each one on its island, its column height read from
 * its context percentage.
 */
export function g5SessionPositions(O, r) {
  const posS = new Map();
  for (const island of O) for (const n of island.m) {
    n.x = island.x + n.lx; n.z = island.z + n.lz;
    const t = columnHead(n.pct, r);
    posS.set(n.id, { x: n.x, y: t.y, z: n.z, h: t.h });
  }
  return posS;
}

/**
 * The circle around my islands; one that straddles it, or that fades away, does not push it.
 */
export function g5CircleOf(islands, lentShares, r) {
  const there = islands.filter((island) => !island.ghost), home = there.filter((island) => !lentShares.has(island.repo));
  return Math.max(60, extentOf(home.length ? home : there)) + r.margeCercle;
}
