/*
 * Odea v2 — the user's interface, network-facts.js:
 * small facts the Network view reads from its sessions and humans: the key of a node, the
 * threads drawn around it, the handoff trace, the "recent" window. Stateless: reads
 * `graph`, owns nothing.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { $, h } from './core.js';
import { drawnHumanThreadCount, drawnSessionThreadCount } from './network-pure.js';
import { graph } from './network-graph.js';
import { replayCut } from './network.js';
import { tn } from './i18n-pure.js';

/** Drawn threads currently linked to session `s` in the active scene. */
export function sessionDrawnThreads(s) {
  return drawnSessionThreadCount(s, graph.sceneThreads, replayCut() !== null);
}

/** Threads currently linked to human `x` in the active scene. */
export function humanDrawnThreads(x) {
  return drawnHumanThreadCount(x, graph.sceneThreads, replayCut() !== null);
}

/**
 * The key of a session node: the handle keeps the visual identity (agent color), the session
 * code distinguishes the ball; fallback without code: the number, always present. A handoff
 * chain keeps the code of its first session (`chain`): the successor takes over the node,
 * its place and lines, without a node "popping".
 */
export function sessKey(s) { return `s:${s.agent_handle}#${s.chain || s.code || s.session_id}`; }

/**
 * The key of a human node: the handle alone: a human has neither session nor code, and the
 * handle name@machine is unambiguous.
 */
/**
 * The key of a human or guest. That of a guest changes with the state of their access: the
 * three node is built once, in its colors; a revocation must redo it (pale) without
 * reloading the page.
 */
export function humKey(x) {
  const inv = x && x.invite ? (graph.invites || []).find((i) => i.handle === x.handle) : null;
  return `h:${x.handle}${inv && !inv.active ? '|clos' : ''}`;
}

/** "handed off 2 times": the trace of a handoff chain. */
export function relayedText(s) {
  const n = s.handed_off || 0;
  return n ? tn('net.relayed_times', n) : '';
}

/** The window of the `recents` counters (minutes), server threshold. */
export function recentMin() {
  const thr = graph.thr || {};
  return thr.recent_min != null ? thr.recent_min : 10;
}
