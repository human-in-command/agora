// @ts-check
/*
 * Odea v2 — network-curve-pure.js: the token curve of a card: the tokens a session produced per slice, the long window of a session at rest, its last activity, its facts line and the path of the curve. Layer 0.
 *
 * Pure logic: neither DOM nor network.
 */

import { tn, tp } from './i18n-pure.js';

// -- the token curve of a card -----------------------------------------------
//
// The card of a working session shows real data, the curve of the tokens it produces, not an
// animation (the user's feedback).

export const TOKENS_CURVE = { minutes: 60, pas: 5 };

/**
 * The series of tokens produced per session, `n` slices of `step_min` from `start`, from GET
 * /api/v3/activity/history: Map session id -> [output of each slice] (0 for an omitted, empty
 * slice).
 */
export function tokenSeries(hist, n = TOKENS_CURVE.minutes / TOKENS_CURVE.pas) {
  const out = new Map();
  if (!hist || !Array.isArray(hist.sessions)) return out;
  const t0 = Date.parse(hist.start), stepMs = (hist.step_min || TOKENS_CURVE.pas) * 60000;
  for (const s of hist.sessions) {
    const seriesEntry = new Array(n).fill(0);
    for (const t of s.slices || []) {
      const i = Math.floor((Date.parse(t.start) - t0) / stepMs);
      if (i >= 0 && i < n && Number.isFinite(t.output)) seriesEntry[i] += t.output;
    }
    out.set(s.id, seriesEntry);
  }
  return out;
}

/**
 * the long window of a card at rest: 24 h in 30 min slices (48 points, the same
 * `tokenSeries`), read only when a session produced nothing over the last hour.
 */
export const DAY_CURVE = { minutes: 1440, pas: 30 };

/**
 * The last known activity of a series: `{total, ageMin}` (tokens of the whole series and
 * minutes elapsed since the end of the last producing slice), or null if the series is
 * empty. `debutMs`: series start, `stepMin`: slice width.
 */
export function lastActivity(seriesEntry, startMs, stepMin, nowMs) {
  if (!Array.isArray(seriesEntry) || !Number.isFinite(startMs)) return null;
  let latest = -1, total = 0;
  seriesEntry.forEach((v, i) => { if (v > 0) { latest = i; total += v; } });
  if (latest < 0) return null;
  const end = startMs + (latest + 1) * stepMin * 60000;
  return { total, ageMin: Math.max(0, Math.round((nowMs - end) / 60000)) };
}

/**
 * the "facts" line of the open card of a session (what the tooltip said): "12 messages over
 * 3 h (4 in 10 min) · 2 threads", then the double-click action except for an ended session.
 * `periode` and `recentsMin` are already written by the caller.
 */
export function sessionFactsText(s, period, recentMin, drawnThreads = null) {
  const nf = drawnThreads != null ? drawnThreads : (s.threads || []).length;
  return tp('net.msgs_on_period', { msgs: tn('net.n_msgs', s.messages || 0), periode: period })
    + (s.recent ? ` (${tp('net.n_in_min', { n: s.recent, min: recentMin })})` : '')
    + ` · ${tn('net.n_threads', nf)}`
    + (s.state === 'ended' ? '' : tp('net.dblclick_thread'));
}

/**
 * The path of a curve in a box `l` × `h`: `{ligne, aire, fin}` (SVG paths and last point),
 * scale on the series maximum; null without series or all zero.
 */
export function curvePath(seriesEntry, l, h) {
  if (!seriesEntry || seriesEntry.length < 2) return null;
  const max = Math.max(...seriesEntry);
  if (!(max > 0)) return null;
  const pts = seriesEntry.map((v, i) => [+(i * l / (seriesEntry.length - 1)).toFixed(1), +(h - 1 - (h - 2) * v / max).toFixed(1)]);
  const line = 'M' + pts.map((p) => p.join(',')).join('L');
  return { ligne: line, aire: `${line}L${l},${h}L0,${h}Z`, fin: pts[pts.length - 1] };
}
