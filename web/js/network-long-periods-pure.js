// @ts-check
/*
 * Odea v2 — network-long-periods-pure.js: long periods (7 days and more): the bounded separation of repository envelopes, the aggregation of ended sessions into one ball, the thread limit and the size scale. It reads nothing of the other network modules: layer 0.
 *
 * Pure logic: neither DOM nor network.
 */

import { tp } from './i18n-pure.js';
import { isHibernatedSession } from './warm-hibernate-pure.js';

// -- long periods -------------------------------------------------------------------
//
// The study (docs/etude-reseau-periodes-longues.md): over 30 days and "since forever", the
// separation of repository envelopes made the simulation diverge (C1); over 7 days, 438
// unreadable nodes (C2), all lines cold (C4), 88% of balls at the floor (C3). The remedies
// are here, pure; the scene only applies them. 3 h and 24 h do not change: the reduction
// only applies to long periods.

/** 7 days, 30 days and "since forever" (`window.h`: 168, 720, 0). */
export function longPeriod(w) {
  return !!w && (w.h === 0 || w.h >= 168);
}

/**
 * The separation of repository envelopes, bounded (C1): `k` per unit of overlap and alpha as
 * before, overlap counted at most `plafond` (like the pull of `organiser`), the total push
 * of a repository capped likewise, and cut beyond `maxDepots` or from 7 days.
 */
export const REPOS_SEPARATION = { k: 2.5, ecart: 36, plafond: 30, maxDepots: 8 };

/** Is the force applied? `h`: the period (window_h). */
export function separationOn(repoCount, h) {
  return repoCount <= REPOS_SEPARATION.maxDepots && !longPeriod({ h });
}

/**
 * Pushes apart overlapping envelopes: `groupes`, `[{cx, cy, cz, r, noeuds: [{vx, vy, vz}]}]`
 * (center and radius already computed). Each pair steps back along the axis of centers; the
 * smaller repository steps back more (weight 2·nb/(na+nb): two equal repositories as
 * before). Adds to speeds; returns nothing. `vue`: the camera viewing direction, unit
 * vector. Circles are drawn facing it: two repositories separated in depth still overlap on
 * screen. With `vue`, the gap is measured and pushed in the screen plane (the component
 * along the view is removed).
 */
export function separateRepos(groups, alpha, view = null) {
  const S = REPOS_SEPARATION;
  const dv = groups.map(() => [0, 0, 0]);
  for (let i = 0; i < groups.length; i++) {
    for (let j = i + 1; j < groups.length; j++) {
      const a = groups[i], b = groups[j];
      let dx = a.cx - b.cx, dy = a.cy - b.cy, dz = a.cz - b.cz;
      if (view) {
        const p = dx * view.x + dy * view.y + dz * view.z;
        dx -= p * view.x; dy -= p * view.y; dz -= p * view.z;
        // exactly one behind the other: a fixed side of the screen
        if (Math.hypot(dx, dy, dz) < 1e-6) { dx = view.y || 1; dy = -view.x; dz = 0; }
      }
      const d = Math.hypot(dx, dy, dz) || 1;
      const rec = a.r + b.r + S.ecart - d;
      if (!(rec > 0)) continue;
      const f = Math.min(rec, S.plafond) * S.k * alpha / d;
      const notAvailable = a.noeuds.length || 1, count = b.noeuds.length || 1;
      const wa = (2 * count) / (notAvailable + count), wb = (2 * notAvailable) / (notAvailable + count);
      dv[i][0] += dx * f * wa; dv[i][1] += dy * f * wa; dv[i][2] += dz * f * wa;
      dv[j][0] -= dx * f * wb; dv[j][1] -= dy * f * wb; dv[j][2] -= dz * f * wb;
    }
  }
  const max = S.plafond * S.k * alpha;
  groups.forEach((g, i) => {
    let [x, y, z] = dv[i];
    const nrm = Math.hypot(x, y, z);
    if (!nrm) return;
    if (nrm > max) { x *= max / nrm; y *= max / nrm; z *= max / nrm; }
    for (const n of g.noeuds) { n.vx += x; n.vy += y; n.vz += z; }
  });
}

/**
 * Aggregation of long periods (C2): `maxFils`, the threads kept by volume; those where a
 * live session spoke and those that spoke in the last minutes are added.
 */
export const AGGREGATION = { maxFils: 40 };

/**
 * The window the scene draws. 3 h and 24 h: `w` itself. 7 days and more: ended sessions of
 * one repository (at least two) become one ball "N ended" (`agrege: {n, codes}`, their lines
 * added up), live ones stay one by one; threads are limited (`AGREGATION`); an ended one
 * with no line left leaves the scene; a human keeps their lines to drawn threads. `reduit`
 * says what is drawn. Counters (`counts`) and other fields stay the server's. `w` is not
 * modified.
 */
export function shrinkWindow(w, { maxFils: maxThreads = AGGREGATION.maxFils } = {}) {
  if (!longPeriod(w)) return w;
  const sessions = w.sessions || [];
  const threadList = w.threads || [];
  const liveCodes = new Set(sessions.filter((s) => s.state !== 'ended' || isHibernatedSession(s)).map((s) => s.code));
  const byRepo = new Map();
  for (const s of sessions) {
    if (s.state !== 'ended' || isHibernatedSession(s)) continue;
    const k = s.repo || '';
    if (!byRepo.has(k)) byRepo.set(k, []);
    byRepo.get(k).push(s);
  }
  const toward = new Map();     // code of an ended one -> code of its ball
  const balls = [];
  for (const [k, list] of byRepo) {
    if (list.length < 2) continue;
    const p = list[0];
    const brief = k ? (String(k).split('/').filter(Boolean).pop() || k) : '';
    const code = `terminees:${k || 'aucun'}`;
    const name = `${tp('net.agg_ended', { n: list.length })}${brief ? ` · ${brief}` : ''}`;
    const handoff = [];
    for (const s of list) { toward.set(s.code, code); handoff.push(s.code, ...(s.handoff_codes || [])); }
    balls.push({
      session_id: null, code, chain: code, role: name, name: name,
      agent_handle: `terminees@${k || 'aucun'}`, agent_name: tp('ss.filter_ended'), agent_type: p.agent_type,
      repo: p.repo, color_slot: p.color_slot, color_hex: p.color_hex ?? null, liaisons: [], state: 'ended',
      presence: null, presence_note: null, metrics: null, model: null, warning_code: null,
      wake_mode: null, last_pulse_at: null, waiting_until: null, last_seen_at: null,
      messages: list.reduce((a, s) => a + (s.messages || 0), 0),
      recent: list.reduce((a, s) => a + (s.recent || 0), 0),
      threads: [], handed_off: 0, handoff_codes: handoff,
      agrege: { n: list.length, codes: list.map((s) => s.code) },
    });
  }
  const guard = new Set(threadList.slice().sort((a, b) => (b.messages || 0) - (a.messages || 0))
    .slice(0, Math.max(0, maxThreads)).map((t) => t.id));
  for (const t of threadList) {
    if ((t.recent || 0) > 0 || (t.sessions || []).some((p) => liveCodes.has(p.code))) guard.add(t.id);
  }
  const threads = [];
  for (const t of threadList) {
    if (!guard.has(t.id)) continue;
    const par = new Map();
    for (const p of t.sessions || []) {
      const c = toward.get(p.code);
      if (!c) { par.set(p.code, p); continue; }
      let q = par.get(c);
      if (!q) { q = { code: c, messages: 0, recent: 0, series: null }; par.set(c, q); }
      q.messages += p.messages || 0;
      q.recent += p.recent || 0;
      if (typeof p.member === 'boolean') {
        q.member = q.member === true || p.member;
      }
      if (Array.isArray(p.series)) {
        if (!q.series) q.series = new Array(p.series.length).fill(0);
        p.series.forEach((v, i) => { q.series[i] = (q.series[i] || 0) + (v || 0); });
      }
    }
    const members = [...new Set((t.members || []).map((c) => toward.get(c) || c))].filter((c) => !par.has(c));
    threads.push({ ...t, sessions: [...par.values()], members: members });
  }
  const linked = new Set();
  for (const t of threads) {
    for (const p of t.sessions) linked.add(p.code);
    for (const c of t.members) linked.add(c);
  }
  for (const b of balls) {
    b.threads = threads.map((t) => {
      const p = t.sessions.find((x) => x.code === b.code);
      return p ? { thread_id: t.id, messages: p.messages } : null;
    }).filter(Boolean).sort((x, y) => (y.messages - x.messages) || (x.thread_id - y.thread_id));
  }
  const keptOnes = sessions.filter((s) => s.state !== 'ended' || (!toward.has(s.code) && linked.has(s.code)));
  const aggregated = balls.filter((b) => linked.has(b.code));
  const humans = (w.humans || []).map((x) => ({ ...x,
    threads: (x.threads || []).filter((p) => guard.has(p.thread_id)) }));
  return {
    ...w, sessions: [...keptOnes, ...aggregated], threads: threads, humans: humans,
    // guests, like humans
    guests: (w.guests || []).map((x) => ({ ...x,
      threads: (x.threads || []).filter((p) => guard.has(p.thread_id)) })),
    reduit: { fils: threads.length, filsTotal: (w.counts && w.counts.threads) ?? threadList.length,
      sessions: keptOnes.length + aggregated.length, sessionsTotal: sessions.length, agregees: aggregated.length },
  };
}

/**
 * The size scale (C3): the largest volume of sessions and threads. The human no longer
 * counts (they write in all threads: over 7 days they set the scale, and 88% of sessions
 * fell to the floor), nor does a "N ended" ball; their size is capped at this scale.
 */
export function sizeScale({ sessions = [], threads: threadList = [] } = {}) {
  let m = 1;
  for (const s of sessions) if (!s.agrege) m = Math.max(m, s.messages || 0);
  for (const t of threadList) m = Math.max(m, t.messages || 0);
  return m;
}

/**
 * The share of a volume on the scale, 0 to 1: square root (3 h, 24 h, as before), logarithm
 * on long periods.
 */
export function relativeSize(v, nmax, log) {
  const m = nmax > 0 ? nmax : 1;
  const x = Math.max(0, v || 0);
  return Math.min(1, log ? Math.log1p(x) / Math.log1p(m) : Math.sqrt(x / m));
}
