// @ts-check
/*
 * Odea v2 — network-g5-angles-pure.js: the angles of the G5 layout: the normalization of an angle, the circular mean, the difference, and the opening of the compass slots with their relaxation, and the angles of a point and of a thread through its island. It reads the comparator of the measures: layer 1.
 *
 * Pure logic: neither DOM nor network.
 */

import { cmp } from './network-g5-measures-pure.js';

const TWO_PI = Math.PI * 2;

/** Wraps an angle in radians into `[-Math.PI, Math.PI)`. */
export function normalizeAngle(a) {
  if (!Number.isFinite(a)) return 0;
  let x = (a + Math.PI) % TWO_PI;
  if (x < 0) x += TWO_PI;
  return x - Math.PI;
}

/** Signed shortest angular difference `a - b` in `[-Math.PI, Math.PI]`. */
export function angularDiff(a, b) {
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
 * The angle of a point seen from the center, through its island when it sits on it.
 */
export function g5PointAngle(p, islandByRepo) {
  if (!p) return null;
  if (Math.hypot(p.x, p.z) > 1e-3) return Math.atan2(p.z, p.x);
  const il = islandByRepo.get(p.repo);
  if (il && Math.hypot(il.x, il.z) > 1e-3) return Math.atan2(il.z, il.x);
  return null;
}

/**
 * The circular mean of the angles of a thread's sessions, seen from the center.
 */
export function g5ThreadAngle(f, islandByRepo) {
  if (!f || !f.ps || !f.ps.length) return null;
  const angs = f.ps.map((p) => g5PointAngle(p, islandByRepo)).filter(Number.isFinite);
  return circularMeanAngle(angs);
}
