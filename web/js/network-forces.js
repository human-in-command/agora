/*
 * Odea v2 — the user's interface, network-forces.js:
 * the constants and small rules of the Network layout forces: repulsion of the plain rendering
 * (`FORCES_PLAIN`), link lengths (`LINKS`, `AGENT_THREAD`, `HUMAN_THREAD`) and which line
 * is a human or an agent thread. Stateless.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { graph } from './network-graph.js';
import { h } from './core.js';
import { part } from './network-sizes.js';
import { threadLineKind, treeMass } from './network-pure.js';

/**
 * (the user felt some sessions were too close, repulsion was lacking, it had gone too far):
 * between all, 70% of the former repulsion (-300 for a thread, -150 for a session, × the
 * subtree mass), up to 300; stems at 0.7.
 * Later (weaker repulsion: shorter links, tighter sessions): 35% instead of 70%. Then (go
 * lower down): 15%, and sisters repel half as much (`network-pure.TREE`).
 */
export const FORCES_PLAIN = { part: 0.15, portee: 300, tige: 0.7 };
export function plainLoad(n) {
  return (n.fil ? -300 : -150) * FORCES_PLAIN.part * treeMass(graph.hier && graph.hier.get(n.id));
}

/**
 * (reduce by 1/5 the distance between thread and agents): a link between a thread and an
 * agent session is 4/5 of its length. Then: all links, the user's included, again × 4/5
 * (`LIENS`); a thread <-> session link is thus 0.64 of the original.
 * Then the user's link to their threads, also × 4/5 (`HUMAN_THREAD`). Then × 4/5 again
 * everywhere (`LIENS` 0.8 -> 0.64).
 */
export const LINKS = 0.64;
export const AGENT_THREAD = 0.8;
export const HUMAN_THREAD = 0.8;
/** A line from a human (not a guest) to a thread: thin, in their colour (`threadLineKind`). */
export function humanThread(l) {
  return threadLineKind(l.source, l.target) === 'human';
}
/** A line from a session or a guest to a thread (`threadLineKind`). */
export function agentThread(l) {
  return threadLineKind(l.source, l.target) === 'agent';
}
/**
 * short lines, shortening as they move away from the user.
 */
export function plainLink(l) {
  const p = (x) => { const h = graph.hier && graph.hier.get(typeof x === 'object' ? x.id : x); return h ? h.prof : 2; };
  const depth = Math.max(p(l.source), p(l.target));
  return depth <= 1 ? 60 : depth === 2 ? 40 : 28;
}
