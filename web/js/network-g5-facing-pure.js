// @ts-check
/*
 * Odea v2 — network-g5-facing-pure.js: the islands facing the human. A fan of rays opens in front of the human (the camera looks from +z); each island takes one ray, its angle following the order in which islands share threads, the island holding the most threads of the human at the middle. The caller tries several fans and keeps what crosses least on screen (`countCrossings`). It reads the measures and the islands: layer 4.
 *
 * Pure logic: neither DOM nor network.
 */

import { countCrossings } from './network-g5-crossings-pure.js';
import { packCrown } from './network-g5-islands-pure.js';
import { G5, clearOf, cmp, columnHead, extentOf, floorHeights, hidesHuman, islandHeight, straddle, threadFloor, unitOf } from './network-g5-measures-pure.js';

/** Half the openings tried for the fan, in radians: the islands stay in front of the human. */
const HALF_FANS = [78, 50, 90].map((d) => d * Math.PI / 180);
/** How far an island may leave its ray, in radians, when the ray is taken. */
const SLACK = [0, 0.12, -0.12, 0.24, -0.24, 0.4, -0.4];
/** A fan may spread the crown this much wider than the disc, no more: the view frames the crown. */
const WIDEST = 1.8;
/** The step of the search along a ray, in scene units. */
const RING = 8;

/**
 * The lines of the window as the camera sees them with the islands where they are now: the
 * sessions at their places, each thread above the center of its sessions at its floor, the
 * humans at the center. A cheap measure to compare two arrangements of the islands, before the
 * sessions are arranged and the threads separated.
 */
export function crossingsOf(O, threads, humans, r = G5) {
  const floors = floorHeights(r), sessions = new Map(), fils = new Map(), posH = new Map();
  for (const island of O) for (const n of island.m) {
    sessions.set(n.id, { x: island.x + n.lx, y: columnHead(n.pct, r).y, z: island.z + n.lz });
  }
  const entry = { fils: [], humains: humans.map((h) => ({ id: h.id })) };
  humans.forEach((h, i) => posH.set(h.id, { x: (i - (humans.length - 1) / 2) * 40, y: r.hautHumain, z: 0 }));
  for (const f of threads) {
    const ps = f.ps.filter((p) => sessions.has(p.id));
    if (!ps.length) continue;
    const at = ps.map((p) => sessions.get(p.id));
    fils.set(f.id, {
      x: at.reduce((a, p) => a + p.x, 0) / at.length, z: at.reduce((a, p) => a + p.z, 0) / at.length,
      y: floors[threadFloor(f.humain, new Set(f.ps.map((p) => p.repo)).size)],
    });
    entry.fils.push({ id: f.id, humain: f.humain, membres: ps.map((p) => p.id) });
  }
  return countCrossings(entry, { sessions, fils, humains: posH }, r.elevation);
}

/**
 * The order of the islands along the fan, left to right. `weight`: the threads of the human
 * on each island; `shares(a, b)`: the threads two repositories share. The sequence grows from
 * `seed` (the middle), each new island going to the end it shares most with.
 */
export function growSequence(islands, seed, weight, shares) {
  const left = [], right = [seed], rest = islands.filter((i) => i !== seed);
  while (rest.length) {
    rest.sort((a, b) => weight(b) - weight(a) || b.m.length - a.m.length || cmp(a.repo, b.repo));
    let best = null, bestScore = -1, bestSide = 'right';
    for (const island of rest) {
      const l = left.length ? shares(island.repo, left[0].repo) : shares(island.repo, right[0].repo);
      const rr = shares(island.repo, right[right.length - 1].repo);
      const side = rr > l || (rr === l && right.length <= left.length) ? 'right' : 'left';
      const score = Math.max(l, rr) * 4 + weight(island);
      if (score > bestScore) { best = island; bestScore = score; bestSide = side; }
    }
    rest.splice(rest.indexOf(best), 1);
    if (bestSide === 'left') left.unshift(best); else right.push(best);
  }
  return [...left, ...right];
}

/** Does `a` keep its distance from every island of `set`, and not hide the human? */
function fitsAmong(set, a, unit, r) {
  for (const b of set) if (!clearOf(a, b, unit, r)) return false;
  return !hidesHuman(a.x, a.z, a.R, a.H, r);
}

/**
 * Places `order` along the fan: the angle of an island follows the area already taken by
 * those before it; each, the biggest first, goes as near the human as it fits on its ray.
 * @returns {Array<any>|null} the islands set, or null when nothing fits
 */
function fan(order, r, unit, half) {
  const area = order.map((i) => (i.R + r.ecartIles / 2) ** 2);
  const total = area.reduce((a, b) => a + b, 0);
  const angle = new Map();
  let done = 0;
  order.forEach((island, i) => {
    angle.set(island, (((done + area[i] / 2) / total) * 2 - 1) * half);
    done += area[i];
  });
  const set = [];
  for (const island of [...order].sort((a, b) => b.R - a.R || cmp(a.repo, b.repo))) {
    const t0 = angle.get(island);
    let fit = false;
    // nearest the human first; at each distance the ray, then a little to either side
    for (let rho = Math.max(0, island.R * 0.5); rho < 8000 && !fit; rho += RING) {
      for (const slack of SLACK) {
        const t = Math.max(-half, Math.min(half, t0 + slack));
        island.x = Math.sin(t) * rho; island.z = Math.cos(t) * rho;
        fit = fitsAmong(set, island, unit, r);
        if (fit) break;
      }
    }
    if (!fit) return null;
    set.push(island);
  }
  return set;
}

/**
 * An island whose agents are lent to a team straddles the circle around the crown, where
 * `lentPlan` will draw it towards the quarter of the team: here on that circle, as near the
 * front as it fits.
 */
function straddling(away, set, crown, lent, r, unit) {
  const TURN = 64;
  for (const island of away) {
    const D = straddle(crown, island.R, lent.get(island.repo), r);
    let fit = false;
    for (let i = 0; i < TURN && !fit; i++) {
      const t = (i % 2 ? -1 : 1) * Math.ceil(i / 2) / TURN * Math.PI * 2;
      island.x = Math.sin(t) * D; island.z = Math.cos(t) * D;
      fit = fitsAmong(set, island, unit, r);
    }
    if (!fit) return false;
    set.push(island);
  }
  return true;
}

/** How many fans `packFacing` can build: an opening, and the island at the middle (one of the three holding most threads of the human). */
export const FACING_VARIANTS = 3 * HALF_FANS.length;

/**
 * The crown facing the human. A fan is picked by `variant`: its opening (`variant` div 3) and
 * the n-th (`variant` mod 3) island holding the most threads of the human at its middle, the
 * others growing outwards towards the end they share most threads with. `'best'` builds every
 * fan and keeps the one whose lines cross the least on screen (at equal count, the more
 * compact), `'second'` the runner-up (the cheap measure is not the final one); `'disc'` keeps the disc around the human (`packCrown`), as does a window without a
 * fan that fits. A lent island straddles the circle (`straddling`). Sets `x`, `z`.
 * @param {Array<any>} O @param {Array<any>} threads @param {Array<{id: string}>} humans
 * @param {number|'best'|'second'|'disc'} variant
 */
export function packFacing(O, threads, humans, r = G5, lent = new Map(), sharing = new Map(), variant = 'best') {
  packCrown(O, r, lent);
  const home = O.filter((i) => !lent.has(i.repo)), away = O.filter((i) => lent.has(i.repo));
  if (home.length < 2 || variant === 'disc') return;
  const disc = O.map((i) => ({ x: i.x, z: i.z }));
  const reach = extentOf(home) * WIDEST;
  const weight = (island) => threads.filter((f) => f.humain && f.ps.some((p) => p.repo === island.repo)).length;
  const shares = (a, b) => sharing.get(a + '|' + b) || 0;
  const seeds = [...home].sort((a, b) => weight(b) - weight(a) || b.m.length - a.m.length || cmp(a.repo, b.repo));
  for (const island of O) island.H = islandHeight(island, r);
  const build = (v) => {
    const order = growSequence(home, seeds[Math.min(v % 3, seeds.length - 1)], weight, shares);
    let unit = unitOf(extentOf(O)), set = null;
    for (let pass = 0; pass < 2; pass++) {
      set = fan(order, r, unit, HALF_FANS[Math.floor(v / 3)]);
      if (!set) return false;
      unit = unitOf(extentOf(home));
    }
    return straddling(away, set, extentOf(home), lent, r, unit);
  };
  const ranked = [];
  for (const v of ['best', 'second'].includes(variant) ? [...Array(FACING_VARIANTS).keys()] : [variant]) {
    if (build(v) && extentOf(home) <= reach) ranked.push({ count: crossingsOf(O, threads, humans, r), extent: extentOf(O), places: O.map((i) => ({ x: i.x, z: i.z })) });
  }
  ranked.sort((a, b) => a.count - b.count || a.extent - b.extent);
  const pick = ranked[variant === 'second' ? 1 : 0];
  const places = pick ? pick.places : disc;
  O.forEach((island, i) => { island.x = places[i].x; island.z = places[i].z; });
}
