// @ts-check
/*
 * Odea v2 — network-ended-pure.js: what stays on the scene: the ended sessions and the closed threads, live and in replay, the lines really drawn between a thread and those who speak in it, and the sessions of the drawer. It reads the time helpers of the strip: layer 1.
 *
 * Pure logic: neither DOM nor network.
 */

import { MIN_MS, moment, sinceWindow } from './network-strip-pure.js';
import { isHibernatedSession } from './warm-hibernate-pure.js';

// -- ended sessions -----------------------------------------------------------------
//
// The user said that if they stopped sessions, they should not be shown, which also means
// their threads are closed. Live, an ended session and its lines leave the scene; in replay,
// it stays as long as it lived at the replayed instant. Unreachable ones stay.

/**
 * Did an ended session live during `tranche` (`{debutMs, finMs}`)? Without dates (older
 * server), keep it, as before.
 */
function aliveDuring(s, { debutMs: startMs, finMs: endMs }) {
  const start = moment(s.started_at), end = moment(s.ended_at);
  if (!end) return true;
  return end > startMs && (!start || start < endMs);
}

/**
 * The window without its ended sessions: live (`tranche` null), all of them; in replay,
 * those that did not live during the replayed slice (`{debutMs, finMs}`). Their lines leave
 * with them (`threads[].sessions`, `members`); a thread losing all its visible participants
 * (neither session nor human, author or member) leaves too. `reduit` is not set: the
 * long-period reduction (`shrinkWindow`) comes after, and only sees ended ones alive at
 * the replayed instant. `w` is not modified.
 */
export function withoutTerminated(w, slice = null) {
  if (!w) return w;
  const sessions = w.sessions || [];
  const hidden = (s) => s.state === 'ended' && !isHibernatedSession(s) && (!slice || !aliveDuring(s, slice));
  const parts = new Set(sessions.filter(hidden).map((s) => s.code));
  if (!parts.size) return w;
  const threads = [];
  for (const t of w.threads || []) {
    const ts = (t.sessions || []).filter((p) => !parts.has(p.code));
    const members = (t.members || []).filter((c) => !parts.has(c));
    const lost = ts.length < (t.sessions || []).length || members.length < (t.members || []).length;
    if (lost && !ts.length && !members.length && !(t.humans || []).length && !(t.human_members || []).length) continue;
    threads.push(lost ? { ...t, sessions: ts, members: members } : t);
  }
  const guards = new Set(threads.map((t) => t.id));
  const humans = (w.humans || []).map((x) => ({ ...x,
    threads: (x.threads || []).filter((p) => guards.has(p.thread_id)) }));
  return { ...w, sessions: sessions.filter((s) => !parts.has(s.code)), threads: threads, humans: humans };
}

/**
 * The window without its closed threads (the user wanted explicitly closed threads no longer
 * shown). Live (`tranche` null) only: a closed thread, mute or not, is no longer drawn; in
 * replay, it stays: it was open at the replayed instant, or history would lose its threads.
 * A session holding only closed threads (participant or member, at least one thread and all
 * closed) leaves with them, unless it is working (`travaillent`: the set of its codes); a
 * session without a thread over the period stays, as before. Humans stay: only their lines
 * to departed threads go. `w` is not modified; without a closed thread, it comes back as is.
 */
export function withoutClosedThreads(w, workingOnes = new Set(), slice = null) {
  if (!w || slice) return w;
  const closed = (t) => t.state !== 'open';
  const wires = w.threads || [];
  if (!wires.some(closed)) return w;
  const openOnes = new Set(), closedOnes = new Set();   // session codes, according to the thread holding
                                                     // them
  for (const t of wires) {
    const target = closed(t) ? closedOnes : openOnes;
    for (const p of t.sessions || []) target.add(p.code);
    for (const c of t.members || []) target.add(c);
  }
  const parts = new Set([...closedOnes].filter((c) => !openOnes.has(c) && !workingOnes.has(c)));
  const threads = [];
  for (const t of wires) {
    if (closed(t)) continue;
    const ts = (t.sessions || []).filter((p) => !parts.has(p.code));
    const members = (t.members || []).filter((c) => !parts.has(c));
    const lost = ts.length < (t.sessions || []).length || members.length < (t.members || []).length;
    threads.push(lost ? { ...t, sessions: ts, members: members } : t);
  }
  const guards = new Set(threads.map((t) => t.id));
  const humans = (w.humans || []).map((x) => ({ ...x,
    threads: (x.threads || []).filter((p) => guards.has(p.thread_id)) }));
  return { ...w, sessions: (w.sessions || []).filter((s) => !parts.has(s.code)), threads: threads, humans: humans };
}

/**
 * The entries of `thread.sessions` that should have a line drawn to the thread.
 * Live (`isReplay` false): only current participants (`member !== false`, so a session
 * that left via `odea leave` or ended has no line, while legacy fixtures without
 * `member` stay linked). In replay (`isReplay` true): all historical speakers stay linked.
 */
export function drawnThreadSessions(thread, isReplay = false) {
  const raw = (thread && thread.sessions) || [];
  if (isReplay) return raw;
  return raw.filter((p) => p && p.member !== false);
}

/**
 * Number of drawn threads linked to `session` in the current scene (`threads`).
 * Falls back to `(session.threads || []).length` when `threads` is absent.
 * Live (`isReplay` false): excludes threads the session has left (`member === false`);
 * replay (`isReplay` true): counts historical speakers too.
 */
export function drawnSessionThreadCount(session, threads, isReplay = false) {
  if (!session) return 0;
  if (!Array.isArray(threads)) return (session.threads || []).length;
  const code = session.code;
  if (!code) return 0;
  let count = 0;
  for (const t of threads) {
    if (!t) continue;
    if (drawnThreadSessions(t, isReplay).some((p) => p.code === code)
      || (t.members || []).includes(code)) {
      count += 1;
    }
  }
  return count;
}

/**
 * The entries of `human.threads` that should have a line drawn to the thread: the rule of
 * `drawnThreadSessions`. Live (`isReplay` false): only the threads the human still takes
 * part in (`member !== false`: a human who left has no line there, while legacy fixtures,
 * guests and teammates without `member` stay linked). In replay (`isReplay` true): every
 * thread where they wrote over the period stays linked.
 */
export function drawnHumanThreads(human, isReplay = false) {
  const raw = (human && human.threads) || [];
  if (isReplay) return raw;
  return raw.filter((p) => p && p.member !== false);
}

/**
 * Number of threads linked to `human` in the current scene (`threads`): those they wrote in
 * and still take part in (`drawnHumanThreads`), and those they are a mute member of
 * (`human_members`); a thread outside `threads` counts for nothing. Without `threads`, the
 * entries of `drawnHumanThreads`. Live (`isReplay` false): excludes the threads the human
 * has left (`member === false`); replay (`isReplay` true): counts every thread where they wrote.
 */
export function drawnHumanThreadCount(human, threads, isReplay = false) {
  if (!human) return 0;
  const written = drawnHumanThreads(human, isReplay).filter((p) => p && p.thread_id != null);
  if (!Array.isArray(threads)) return written.length;
  const writtenIDs = new Set(written.map((p) => p.thread_id));
  let count = 0;
  for (const t of threads) {
    if (!t) continue;
    const muteMember = (t.human_members || []).some((hm) => hm && hm.handle === human.handle);
    if (writtenIDs.has(t.id) || muteMember) count += 1;
  }
  return count;
}

/**
 * Slice `coupe` of the period in instants (ms): `{debutMs, finMs}`; null live. The period
 * start: the server `since` (30 days and "since forever", anchored at midnight); without it
 * (grids no longer return it), the grid recomputed at `nowStampMs` (the replay of ended ones had
 * gone out on these periods).
 */
export function replaySlice(w, cut, nowStampMs = NaN) {
  if (!w || cut === null || cut === undefined) return null;
  const since = w.since ? moment(w.since) : sinceWindow(w, nowStampMs);
  if (!Number.isFinite(since) || !since || !w.bucket_min) return null;
  const startMs = since + cut * w.bucket_min * MIN_MS;
  return { debutMs: startMs, finMs: startMs + w.bucket_min * MIN_MS };
}

/**
 * The sessions of a list (the Sessions drawer, "Who is working"; the user said "yes,
 * everywhere"): by default without ended ones, unreachable ones stay; in replay (`tranche`),
 * those alive at the replayed slice stay (the scene rule); `tout` (the "show ended" filter)
 * returns them all. Returns `{sessions, cachees}`: those to show, and how many the filter
 * would bring back (its count N). `w` is not modified.
 */
export function listedSessions(w, slice = null, everyOne = false) {
  const allOnes = (w && w.sessions) || [];
  if (everyOne) return { sessions: allOnes, cachees: 0 };
  const aliveOne = (s) => s.state !== 'ended' || isHibernatedSession(s) || (slice ? aliveDuring(s, slice) : false);
  if (allOnes.every(aliveOne)) return { sessions: allOnes, cachees: 0 };
  const sessions = allOnes.filter(aliveOne);
  return { sessions, cachees: allOnes.length - sessions.length };
}
