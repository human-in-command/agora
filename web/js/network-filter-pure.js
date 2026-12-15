/*
 * The quick filters of the Network view, without DOM: which sessions match, and what stays
 * drawn around them. Tested in tests/front/network-filter.test.mjs.
 */
import { armedWakeup, drawnThreadSessions } from './network-pure.js';

/** A session that stops matching stays this long, so that nothing vanishes under the eye. */
export const HOLD_MS = 5000;

/**
 * Pressing a button: `null` ("All") empties the choice, a filter joins or leaves it (two
 * filters add up; none means everything). Returns a new set.
 */
export function pressFilter(chosen, key) {
  const out = new Set(key === null ? [] : chosen);
  if (key !== null && !out.delete(key)) out.add(key);
  return out;
}

/** How many sessions each button would show; `kinds`: the kinds of each session (a list). */
export function filterCounts(kinds) {
  const out = { all: kinds.length, working: 0, job: 0, scheduled: 0, hibernated: 0 };
  for (const list of kinds) for (const k of list) out[k] += 1;
  return out;
}

/** The open threads that have a wake-up set. */
export function scheduledThreads(threads) {
  return (threads || []).filter((t) => t.state === 'open' && armedWakeup(t));
}

/** The codes of the sessions that sit in `threads`, silent members included. */
export function seatedCodes(threads) {
  const out = new Set();
  for (const t of threads) {
    for (const p of drawnThreadSessions(t)) out.add(p.code);
    for (const c of t.members || []) out.add(c);
  }
  return out;
}

/** Among the `kinds` of a session, does a chosen filter keep it for what it does now? */
export function keptForState(kinds, chosen) {
  return kinds.some((k) => k !== 'scheduled' && chosen.has(k));
}

/** A link stays drawn only when both of its ends are kept (`kept` null: nothing filtered). */
export function isLinkVisible(link, kept) {
  return !kept || (kept.has(link.from) && kept.has(link.to));
}

/**
 * The sessions shown: those that match, and those that matched less than `HOLD_MS` ago; the
 * one under the pointer (`hovered`) does not leave. `memory` (id -> last match, ms) is
 * updated in place.
 */
export function heldSessions(memory, matching, nowMs, hovered = null) {
  for (const id of matching) memory.set(id, nowMs);
  if (hovered !== null && memory.has(hovered)) memory.set(hovered, nowMs);
  for (const [id, at] of memory) if (nowMs - at >= HOLD_MS) memory.delete(id);
  return new Set(memory.keys());
}

/**
 * What stays drawn: the sessions shown, their threads, the people of those threads, and the
 * `anchors` (the user, always there). `links`: `[{from, to, session}]`, from a session or a
 * person (`session` false) to a thread. The `seated` sessions, shown for a wake-up only, bring
 * nothing but their `armed` threads.
 */
export function keptNodes(sessions, links, anchors = [], seated = new Set(), armed = new Set()) {
  const threads = new Set();
  for (const l of links) {
    if (l.session && (sessions.has(l.from) || (seated.has(l.from) && armed.has(l.to)))) threads.add(l.to);
  }
  const out = new Set([...sessions, ...seated, ...threads, ...anchors]);
  for (const l of links) if (!l.session && threads.has(l.to)) out.add(l.from);
  return out;
}

/** The next step of a fade toward `target` (0 or 1), `fadeMs` long; instant at 0. */
export function fadeStep(value, target, dt, fadeMs) {
  const step = fadeMs > 0 ? dt / fadeMs : 1;
  return target > value ? Math.min(target, value + step) : Math.max(target, value - step);
}

/** Is the ground point `p` in the wedge `q` (`aStart`, `aEnd`, `rIn`, `rOut`)? */
export function inWedge(p, q) {
  const r = Math.hypot(p.x, p.z), turn = Math.PI * 2;
  const a = (((Math.atan2(p.z, p.x) - q.aStart) % turn) + turn) % turn;
  return r >= q.rIn && r <= q.rOut && a <= q.aEnd - q.aStart;
}

/** Is the ground point `p` in the disc `s` (`x`, `z`, `r`)? */
export function inDisc(p, s) {
  return Math.hypot(p.x - s.x, p.z - s.z) <= s.r;
}
