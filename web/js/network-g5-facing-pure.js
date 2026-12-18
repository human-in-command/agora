// @ts-check
/*
 * Odea v2 — network-g5-facing-pure.js: the islands facing the human. A fan of rays opens in front of the human (the camera looks from +z); each island takes one ray, its angle following the order in which islands share threads, the island holding the most threads of the human at the middle. The caller tries several fans and keeps what crosses least on screen (`countCrossings`). It reads the measures and the islands: layer 4.
 *
 * Pure logic: neither DOM nor network.
 */

import { packCrown } from './network-g5-islands-pure.js';
import { G5, clearOf, cmp, extentOf, hidesHuman, islandHeight, unitOf } from './network-g5-measures-pure.js';

/** Half the openings tried for the fan, in radians: the islands stay in front of the human. */
const HALF_FANS = [78, 50, 100].map((d) => d * Math.PI / 180);
/** The step of the search along a ray, in scene units. */
const RING = 8;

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

/**
 * Places `order` along the fan: the angle of an island follows the area already taken by
 * those before it; each, the biggest first, goes as near the human as it fits on its ray.
 * @returns {boolean} false when nothing fits
 */
function fan(O, order, r, unit, half) {
  const area = order.map((i) => (i.R + r.ecartIles / 2) ** 2);
  const total = area.reduce((a, b) => a + b, 0);
  const angle = new Map();
  let done = 0;
  order.forEach((island, i) => {
    angle.set(island, (((done + area[i] / 2) / total) * 2 - 1) * half);
    done += area[i];
  });
  const set = [];
  const fits = (a) => {
    for (const b of set) if (!clearOf(a, b, unit, r)) return false;
    return !hidesHuman(a.x, a.z, a.R, a.H, r);
  };
  const bySize = [...O].sort((a, b) => b.R - a.R || cmp(a.repo, b.repo));
  for (const island of bySize) {
    const t = angle.get(island), sx = Math.sin(t), sz = Math.cos(t);
    let done = false;
    for (let rho = Math.max(0, island.R * 0.5); rho < 8000 && !done; rho += RING) {
      island.x = sx * rho; island.z = sz * rho;
      done = fits(island);
    }
    if (!done) return false;
    set.push(island);
  }
  return true;
}

/** How many fans `packFacing` can build: one per seed island (the middle of the fan) and per opening. */
export const FACING_VARIANTS = 3 * HALF_FANS.length;

/**
 * The crown facing the human. `variant` picks the fan: its opening (`variant` div 3) and the n-th (`variant` mod 3) island holding the most
 * threads of the human sits at its middle, the others grow outwards towards the end they share
 * most threads with. `'disc'` (or a fan that does not fit, or a lent island, which straddles
 * the circle where `packCrown` puts it) keeps the disc around the human. The caller tries the
 * variants and keeps the one whose lines cross the least on screen. Sets `x`, `z`.
 * @param {Array<any>} O @param {Array<any>} threads
 * @param {number|'disc'} variant
 */
export function packFacing(O, threads, r = G5, lent = new Map(), sharing = new Map(), variant = 0) {
  packCrown(O, r, lent);
  if (O.length < 2 || lent.size > 0 || variant === 'disc') return;
  const disc = O.map((i) => ({ x: i.x, z: i.z }));
  const weight = (island) => threads.filter((f) => f.humain && f.ps.some((p) => p.repo === island.repo)).length;
  const shares = (a, b) => sharing.get(a + '|' + b) || 0;
  const seeds = [...O].sort((a, b) => weight(b) - weight(a) || b.m.length - a.m.length || cmp(a.repo, b.repo));
  const order = growSequence(O, seeds[Math.min(variant % 3, seeds.length - 1)], weight, shares);
  for (const island of O) island.H = islandHeight(island, r);
  let unit = unitOf(extentOf(O));
  for (let pass = 0; pass < 2; pass++) {
    if (!fan(O, order, r, unit, HALF_FANS[Math.floor(variant / 3)])) {
      O.forEach((island, i) => { island.x = disc[i].x; island.z = disc[i].z; });
      return;
    }
    unit = unitOf(extentOf(O));
  }
}
