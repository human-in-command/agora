// @ts-check
/*
 * Odea v2 — network-strip-pure.js: the time strip: the replayable slices and their cuts, the start of the window and of the recent grid (both recomputed client side on the fixed grid), the tokens under the strip, and the two time helpers (`moment`, `MIN_MS`) the activity monitor, the ended sessions and the heat read. It reads nothing of the other network modules: layer 0.
 *
 * Pure logic: neither DOM nor network.
 */

import { tp } from './i18n-pure.js';
import { parisDayKey } from './formats-pure.js';

// -- the time strip ---------------------------------------------------------------
//
// Mockup chosen by the user: the graph alone, with a replayable strip at the bottom. The
// period gives a series per slice for each thread (`window.threads[].series`) and each line
// (`threads[].sessions[].series`, `threads[].humans[].series`): replay shows, at a past
// slice, the heat and state of threads, the heat of lines and the volume of each until then.
// Without a series per line (older server), only threads are replayed.

/** Do the lines carry their series? Otherwise replay is limited to threads. */
export function replayByStroke(threadList) {
  return (threadList || []).some((t) => (t.sessions || []).some((p) => Array.isArray(p.series))
    || (t.humans || []).some((p) => Array.isArray(p.series)));
}

/** The period messages per slice: the sum of thread series. */
export function histogram(threadList, buckets) {
  const out = new Array(Math.max(0, buckets | 0)).fill(0);
  for (const t of threadList || []) {
    (t.series || []).forEach((n, i) => { if (i < out.length) out[i] += n || 0; });
  }
  return out;
}

/**
 * The messages of a series up to slice `coupe` included (0: the series had not spoken yet at
 * that slice).
 */
export function volumeUpTo(series, cut) {
  let n = 0;
  for (let i = 0; i <= Math.min(cut, (series || []).length - 1); i++) n += series[i] || 0;
  return n;
}

/**
 * The level of a strip bar: 0 empty, then 1 to 3 by share of the maximum (above 45%, 75%),
 * as the mockup.
 */
export function barLevel(n, max) {
  if (!n || !max) return 0;
  const v = n / max;
  return v > 0.75 ? 3 : v > 0.45 ? 2 : 1;
}

/**
 * The replayed slice, bounded to the period; null (live) out of bounds or on the last slice,
 * which is now.
 */
export function cutBound(cut, buckets) {
  if (cut === null || cut === undefined || !Number.isFinite(cut) || buckets < 1) return null;
  const c = Math.max(0, Math.min(buckets - 1, Math.round(cut)));
  return c >= buckets - 1 ? null : c;
}

/** The slice under a point of the strip: `x` from 0 (start) to 1 (now). */
export function cutOfPoint(x, buckets) {
  if (buckets < 1 || !Number.isFinite(x)) return 0;
  return Math.max(0, Math.min(buckets - 1, Math.floor(Math.max(0, Math.min(1, x)) * buckets)));
}

/** The start of a slice, in ms (`sinceMilliseconds`: the start of the period). */
export function sliceStart(sinceMilliseconds, bucketMin, i) {
  return sinceMilliseconds + i * bucketMin * 60000;
}

// -- the start of the window --------------------------------------------------------
//
// The Network view slices are aligned on a fixed GRID: period start = now rounded down to
// the slice, minus the duration, to within one slice, that of the current one: the last,
// partial, contains now. The server does not return `since` for these periods (it would
// change at each slice change); the client recomputes it with the same rounding, on its
// corrected clock. Paris-day periods (30 days, since forever, anchored at midnight) keep
// their server `since`: it only moves on day change.

/**
 * The start of period `w`, in ms: the server's if there, else the grid: `nowStampMs` rounded to
 * `bucket_min`, minus the duration minus the current slice. Neither: NaN, the period is
 * unreadable.
 */
export function sinceWindow(w, nowStampMs) {
  // Some browsers only read 3 fraction digits (noyau.parse): the server's microseconds are
  // trimmed.
  const d = w && w.since ? Date.parse(String(w.since).replace(/(\.\d{3})\d+/, '$1')) : NaN;
  if (Number.isFinite(d)) return d;
  if (!w || !(w.bucket_min > 0) || !(w.buckets > 0)) return NaN;
  const pas = w.bucket_min * 60000;
  return Math.floor(nowStampMs / pas) * pas - (w.buckets - 1) * pas;
}

/**
 * The grid of live heat: the last 2 hours in 5 min slices, on the same fixed grid,
 * recomputed client side.
 */
export const RECENT_SLICES = 24;
export const RECENT_BUCKET_MIN = 5;

/** The start of the recent grid, in ms. */
export function sinceRecent(nowStampMs) {
  const pas = RECENT_BUCKET_MIN * 60000;
  return Math.floor(nowStampMs / pas) * pas - (RECENT_SLICES - 1) * pas;
}

export const HISTORY_MAX_MIN = 7 * 24 * 60;
export const HISTORY_STEP_MAX = 60;

/** The largest step (≤ 60 min) that divides the strip slice. */
export function historyStep(bucketMin) {
  const b = Math.max(1, bucketMin | 0);
  for (let p = Math.min(HISTORY_STEP_MAX, b); p > 1; p--) if (b % p === 0) return p;
  return 1;
}

export const moment = (iso) => Date.parse(String(iso || '').replace(/(\.\d{3})\d+/, '$1')) || 0;

export const MIN_MS = 60000;

// -- tokens under the strip --------------------------------------------------------
//
// Under the axis, mirroring messages: the tokens produced (output) by all sessions, per
// period slice. The measure comes from `/api/v3/activity/history`, which keeps only 7 days
// and does not cut beyond 60 min: a step dividing the slice is asked, then regrouped here.

/**
 * The history request for a period (`w`: `ov.window`, `nowMs`: the server instant):
 * `{since, step, tronquee}`, `tronquee` when the period exceeds what the measure keeps. Null
 * without readable period.
 */
export function queryTokens(w, nowMs) {
  if (!w || !(w.buckets > 0) || !(w.bucket_min > 0)) return null;
  const since = sinceWindow(w, nowMs);
  if (!Number.isFinite(since) || !Number.isFinite(nowMs)) return null;
  const periodMinutes = w.bucket_min >= 1440
    ? Math.ceil((nowMs - since) / 60000)
    : w.buckets * w.bucket_min;
  return {
    since: Math.max(1, Math.min(HISTORY_MAX_MIN, periodMinutes)),
    step: w.bucket_min >= 1440 ? HISTORY_STEP_MAX : historyStep(w.bucket_min),
    tronquee: periodMinutes > HISTORY_MAX_MIN,
  };
}

/** The Paris day number of an instant (days since 1970). */
export function parisDay(ms) {
  const [a, m, j] = parisDayKey(new Date(ms)).split('-').map(Number);
  return Math.round(Date.UTC(a, m - 1, j) / 86400000);
}

/**
 * Tokens produced per strip slice: the sum of the `output` of all sessions. A history slice
 * counts at its middle (the two reads do not have exactly the same "now"); 1440 min slices
 * are Paris days, like those of messages. `nowMs`: the server instant, for sliced periods
 * whose `since` is recomputed.
 */
export function tokensBySlice(hist, w, nowMs) {
  const n = Math.max(0, (w && w.buckets) | 0);
  const out = new Array(n).fill(0);
  const since = w ? sinceWindow(w, nowMs) : NaN;
  if (!n || !hist || !Number.isFinite(since)) return out;
  const halfStep = Math.max(1, hist.step_min | 0) * 30000;
  const parisTime = w.bucket_min >= 1440;
  const day0 = parisTime ? parisDay(since) : 0;
  for (const s of hist.sessions || []) {
    for (const t of s.slices || []) {
      const v = t.output || 0;
      const start = Date.parse(t.start);
      if (!v || !Number.isFinite(start)) continue;
      const middle = start + halfStep;
      const i = parisTime ? parisDay(middle) - day0
        : Math.floor((middle - since) / (w.bucket_min * 60000));
      if (i < 0) continue;
      out[Math.min(n - 1, i)] += v;
    }
  }
  return out;
}

/**
 * The token line of the strip title (`total`: already formatted, empty without tokens).
 */
export function tokensTitle(total, truncated) {
  if (!total) return '';
  return tp(truncated ? 'net.tokens_tip_trunc' : 'net.tokens_tip', { total });
}

/**
 * The reading step, in ms: the whole period in ~6 s, without going below 120 ms or above 350
 * ms per slice.
 */
export function readingStep(buckets) {
  return Math.max(120, Math.min(350, Math.round(6000 / Math.max(1, buckets))));
}

/**
 * The half-life of replayed heat: that of live (`tauMin`) at 3 h; over a longer period, at
 * least one slice, otherwise every thread would be cold between two 4 h slices.
 */
export function replayTau(bucketMin, tauMin) {
  return Math.max(tauMin, bucketMin);
}

/**
 * The heat of a series at slice `coupe` (0 cold, 1 burning): its messages up to this slice,
 * weighted by their age in slices. Same curve as live heat (`1 - exp(-sum / 2.5)`).
 */
export function heatAt(series, cut, bucketMin, tauMin) {
  if (!series || cut === null || cut === undefined) return 0;
  const tau = replayTau(bucketMin, tauMin);
  let sum = 0;
  for (let i = 0; i <= Math.min(cut, series.length - 1); i++) {
    if (series[i]) sum += series[i] * Math.exp(-((cut - i) * bucketMin) / tau);
  }
  return 1 - Math.exp(-sum / 2.5);
}
