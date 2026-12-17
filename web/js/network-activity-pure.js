// @ts-check
/*
 * Odea v2 — network-activity-pure.js: the activity monitor: the series of each actor, the main thread of a node, the order and classification of threads, the heat level, the initials, the age, the pulse and the axis. It reads the time helpers of the strip: layer 1.
 *
 * Pure logic: neither DOM nor network.
 */

import { tp } from './i18n-pure.js';
import { initials as baseInitials } from './formats-pure.js';
import { moment } from './network-strip-pure.js';

// -- the activity monitor ------------------------------------------------------------
//
// Mockup chosen by the user: below 900 px, an activity monitor replaces the 3D scene. It
// reads the same period: the series per line (`threads[].sessions[].series`,
// `threads[].humains[].series`), the `recents` counters, the `last3` of threads.

/**
 * The messages of a session (`{code}`) or a human (`{handle}`) per slice: the sum of its
 * line series. null if none of its lines carries a series (nothing to draw).
 */
export function actorSeries(threadList, buckets, who) {
  const out = new Array(Math.max(0, buckets | 0)).fill(0);
  let seen = false;
  for (const t of threadList || []) {
    for (const p of strokesOf(t, who)) {
      if (!Array.isArray(p.series)) continue;
      seen = true;
      p.series.forEach((n, i) => { if (i < out.length) out[i] += n || 0; });
    }
  }
  return seen ? out : null;
}

function strokesOf(t, who) {
  if (who.code) return (t.sessions || []).filter((p) => p.code === who.code);
  return (t.humans || []).filter((p) => p.handle === who.handle);
}

/**
 * The thread it writes in: the most recent messages, then over the period; null if it wrote
 * nowhere.
 */
export function mainThread(threadList, who) {
  let best = null;
  let key = null;
  for (const t of threadList || []) {
    for (const p of strokesOf(t, who)) {
      const c = [p.recent || 0, p.messages || 0];
      if (!key || c[0] > key[0] || (c[0] === key[0] && c[1] > key[1])) { best = t; key = c; }
    }
  }
  return best;
}

/** The index of the last slice that spoke, -1 otherwise. */
export function lastSlice(series) {
  for (let i = (series || []).length - 1; i >= 0; i--) if (series[i]) return i;
  return -1;
}

/**
 * The order of "Who is working": who wrote in the last minutes (most first), then who is
 * mid-turn, then the last slice they spoke, then the period volume.
 */
export function actorOrder(a, b) {
  return (b.recents || 0) - (a.recents || 0)
    || (b.occupe ? 1 : 0) - (a.occupe ? 1 : 0)
    || (b.derniere ?? -1) - (a.derniere ?? -1)
    || (b.messages || 0) - (a.messages || 0);
}

/**
 * "Where it heats up": threads from hottest to coldest (`heatOf`), then by recent
 * messages and volume. Returns a copy.
 */
export function classifyThreads(threadList, heatOf) {
  return (threadList || []).map((t) => ({ t, c: heatOf(t) || 0 }))
    .sort((x, y) => (y.c - x.c) || ((y.t.recent || 0) - (x.t.recent || 0))
      || ((y.t.messages || 0) - (x.t.messages || 0)))
    .map((x) => x.t);
}

/**
 * The notch of a heat (0 cold to 4 burning): the step of the `--scene-chaleur-0..4` ramp.
 */
export function heatLevel(T) {
  if (!Number.isFinite(T)) return 0;
  return Math.round(Math.max(0, Math.min(1, T)) * 4);
}

/**
 * "Live": the last messages of all threads (their `last3`), most recent first, at most `n`:
 * `[{m, fil}]`.
 */
export function live(threadList, n) {
  const seenOnes = new Set();
  const out = [];
  for (const thread of threadList || []) {
    for (const m of thread.last3 || []) {
      if (seenOnes.has(m.id)) continue;
      seenOnes.add(m.id);
      out.push({ m, fil: thread, le: moment(m.created_at) });
    }
  }
  return out.sort((a, b) => b.le - a.le).slice(0, Math.max(0, n)).map(({ m, fil: thread }) => ({ m, fil: thread }));
}

const STOP_WORDS = new Set(['de', 'du', 'des', 'la', 'le', 'les', 'l', 'd', 'et', 'à', 'au', 'aux']);

/**
 * The initials of a name (the ring of "Who is working"): the first letter of the first two
 * words that count; a single word gives its first two letters.
 */
export function initials(name) {
  return baseInitials(name, { stopWords: STOP_WORDS });
}

/** A short age, in seconds: "< 1 min", "4 min", "2 h", "3 j". */
export function shortAge(s) {
  if (s === null || s === undefined || !Number.isFinite(s)) return '';
  if (s < 60) return '< 1 min';
  if (s < 3600) return `${Math.round(s / 60)} min`;
  if (s < 86400) return `${Math.round(s / 3600)} h`;
  return tp('net.age_days', { n: Math.round(s / 86400) });
}

const rounded = (x) => Math.round(x * 10) / 10;

/**
 * The pulse path of a series (SVG `d`), at the scale `max` common to rows: from the base
 * (`hauteur - 1`) to the top (0); '' without slice.
 */
export function pulsePath(series, max, width, height) {
  const s = series || [];
  if (!s.length) return '';
  const pts = s.length === 1 ? [s[0], s[0]] : s;
  const base = height - 1;
  return pts.map((v, i) => {
    const x = rounded((i * width) / (pts.length - 1));
    const y = rounded(max > 0 ? base * (1 - Math.min(1, (v || 0) / max)) : base);
    return `${i ? 'L' : 'M'}${x} ${y}`;
  }).join(' ');
}

/**
 * The slices marked under the histogram: the start, a third and two thirds of the period
 * (the end says "now").
 */
export function axisMarkers(buckets) {
  if (buckets < 1) return [];
  if (buckets < 3) return [0];
  return [0, Math.round(buckets / 3), Math.round((2 * buckets) / 3)];
}
