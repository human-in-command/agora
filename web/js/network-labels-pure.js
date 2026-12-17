// @ts-check
/*
 * Odea v2 — network-labels-pure.js: the labels of the scene: the armed wake-up of a thread, the placement priority of a G5 label, the permanent tags of a long period and when a repository name shows. It reads nothing: layer 0.
 *
 * Pure logic: neither DOM nor network.
 */

/**
 * The armed wake-up of a thread (`next_wakeup` with its time set): what the scene shows —
 * the clock and time in its label, its line in the hover tooltip, and the boosted
 * placement of that label when labels are de-overlapped. Null when the thread has none, or
 * its time is unset.
 */
export function armedWakeup(t) {
  const pr = t && t.next_wakeup;
  return pr && pr.at ? pr : null;
}

/**
 * The placement priority of a G5 label, lowest first: the guarded (a human, the hovered
 * node), working sessions, active threads, then armed wake-ups, other threads, and sessions
 * at rest. An armed wake-up must not lose its label to an idle thread: its clock and time
 * read before them.
 */
export function labelRankG5({ guard = false, working = false, active = false, armed = false,
  thread = false } = {}) {
  return guard ? 0 : working ? 1 : active ? 2 : armed ? 3 : thread ? 4 : 5;
}

/**
 * Labels always shown on a long period: humans, what lives (`vivant`), and the `max` largest
 * (`poids`); others on hover. `noeuds`: `[{id, humain, vivant, poids}]`. Returns a Set of
 * ids.
 */
export function permanentTags(nodeList, max = 25) {
  const out = new Set();
  const remainder = [];
  for (const n of nodeList) {
    if (n.humain || n.vivant) out.add(n.id);
    else remainder.push(n);
  }
  remainder.sort((a, b) => (b.poids || 0) - (a.poids || 0)).slice(0, Math.max(0, max)).forEach((n) => out.add(n.id));
  return out;
}

/**
 * The name of a repository above its envelope: on a long period, only from 3 nodes.
 */
export function visibleRepoName(nodeCount, long) {
  return !long || nodeCount >= 3;
}
