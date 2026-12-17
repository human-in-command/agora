// @ts-check
/*
 * Odea v2 — network-heat-pure.js: the live heat of a series: the same curve at any period, the recent messages and the last one counted at their time, the rest at the middle of what had elapsed of its slice. It reads the window start and the time helpers of the strip: layer 1.
 *
 * Pure logic: neither DOM nor network.
 */

import { parisParts } from './formats-pure.js';
import { MIN_MS, sinceWindow } from './network-strip-pure.js';

// Live heat (C4). Over 3 h (5 min slices), the usual formula: each slice counts at its
// middle. Beyond, the middle of a 4 h or one-day slice says nothing about "now" (7 days: all
// cold; 30 days: before noon, all burning). There, recent messages (`recents`, the last
// `recentsMin` minutes) count at the earliest at recentsMin/2, the last message
// (`derniereMs`) at its time, and the rest at the middle of what had elapsed of its slice
// before them: one thread has over 24 h, 7 days and 30 days the heat it has over 3 h.
export const FINE_HEAT_MIN = 5;

/** Midnight (Paris time) of the day of instant `ms`. */
export function parisDayStart(ms) {
  const p = parisParts(new Date(ms));
  const h = Number(p.hour), m = Number(p.minute), s = Number(p.second);
  return ms - (((h * 60) + m) * 60 + s) * 1000 - (ms % 1000);
}

/**
 * The bounds [start, end] of slice `i`, the end brought back to now; in Paris days, the last
 * slice is today (to within an hour at time changes).
 */
function sliceBounds(w, i, sinceMilliseconds, nowMs) {
  const b = w.bucket_min * MIN_MS;
  const start = w.bucket_min >= 1440
    ? parisDayStart(nowMs) - (w.buckets - 1 - i) * 1440 * MIN_MS
    : sinceMilliseconds + i * b;
  return [start, Math.min(start + b, nowMs)];
}

/**
 * The live heat of a series (0 cold, 1 burning) at `nowMs` (server clock), same curve as
 * always (`1 - exp(-sum / 2.5)`, constant `tauMin`). Beyond 3 h: `recente` (`{since,
 * bucket_min, series}`, the thread messages of the last 2 hours in 5 min slices, served by
 * the server) counts as over 3 h, the rest of the period at the middle of what had elapsed
 * of its slice before it. Without it (older server): `instants`, times (ms) of the last
 * known messages (its `last3`), else `derniereMs` (its `last_activity_at`), at their time;
 * `recents`, its messages of the last `recentsMin` minutes, at the middle of their window.
 */
/**
 * A timestamp in ms: already ms (recomputed client side), or the server's ISO string
 * (microseconds included).
 */
const enMs = (x) => (typeof x === 'number' ? x
  : Date.parse(String(x || '').replace(/(\.\d{3})\d+/, '$1')));

export function liveHeat(series, w, nowMs, tauMin,
  { recents: recentOnes = 0, recentsMin: recentMin = 10, derniereMs: lastMs = null, instants: moments = null, recente: recentOne = null } = {}) {
  if (!series || !w || !w.bucket_min) return 0;
  // `since` of sliced periods is recomputed from the grid (the server no longer returns it);
  // the last, partial slice contains now (the negative age of its middle is bounded to 0
  // below).
  const since = sinceWindow(w, nowMs);
  if (!Number.isFinite(since) || !Number.isFinite(nowMs)) return 0;
  const age = (t) => Math.max(0, (nowMs - t) / MIN_MS);
  const inMiddle = (s, start, stepMin) => {
    let x = 0;
    s.forEach((n, i) => { if (n) x += n * Math.exp(-age(start + (i + 0.5) * stepMin * MIN_MS) / tauMin); });
    return x;
  };
  if (w.bucket_min <= FINE_HEAT_MIN) return 1 - Math.exp(-inMiddle(series, since, w.bucket_min) / 2.5);
  const total = series.reduce((a, v) => a + (v || 0), 0);
  const rSince = recentOne && Array.isArray(recentOne.series) && recentOne.bucket_min > 0
    ? enMs(recentOne.since) : NaN;
  if (Number.isFinite(rSince)) {
    const n = recentOne.series.reduce((a, v) => a + (v || 0), 0);
    const sum = inMiddle(recentOne.series, rSince, recentOne.bucket_min)
      + periodLeft(series, w, since, nowMs, Math.min(n, total), rSince, age, tauMin);
    return 1 - Math.exp(-sum / 2.5);
  }
  let sum = 0;
  const knownList = (moments && moments.length ? moments : [lastMs])
    .filter((t) => Number.isFinite(t) && t <= nowMs && t >= since)
    .sort((a, b) => b - a).slice(0, total);
  const recentCount = Math.min(Math.max(0, Math.floor(recentOnes) || 0), total);
  for (const t of knownList) sum += Math.exp(-age(t) / tauMin);
  // recents beyond the dated messages: between the start of the recent window and the oldest
  // dated one
  const undated = Math.max(0, recentCount - knownList.length);
  const oldest = knownList.length ? knownList[knownList.length - 1] : nowMs;
  if (undated) sum += undated * Math.exp(-age((nowMs - recentMin * MIN_MS + oldest) / 2) / tauMin);
  const bound = undated ? nowMs - recentMin * MIN_MS : oldest;
  sum += periodLeft(series, w, since, nowMs, knownList.length + undated, bound, age, tauMin);
  return 1 - Math.exp(-sum / 2.5);
}

/**
 * The period messages not already counted (`alreadyCounted`, the most recent, removed from the
 * last slices): each at the middle of what had elapsed of its slice before `borne` (the
 * oldest already counted).
 */
function periodLeft(series, w, since, nowMs, alreadyCounted, bound, age, tauMin) {
  let sum = 0;
  let remaining = alreadyCounted;
  for (let i = series.length - 1; i >= 0; i--) {
    let n = series[i] || 0;
    if (!n) continue;
    const k = Math.min(n, remaining);
    n -= k; remaining -= k;
    if (!n) continue;
    const [start, end] = sliceBounds(w, i, since, nowMs);
    const top = Math.max(start, Math.min(end, bound));
    sum += n * Math.exp(-age((start + top) / 2) / tauMin);
  }
  return sum;
}
