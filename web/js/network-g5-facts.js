/*
 * Odea v2 — the user's interface, network-g5-facts.js:
 * the small constants and reads of the Network "Islands" (G5) layout: camera, plate height,
 * glide step, the context % of a session, the repository a node is filed under, the tints of
 * the repositories. Stateless.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { G5, NO_REPOSITORY } from './network-g5-pure.js';
import { graph } from './network-graph.js';
import { liveContextMetrics } from './warm-hibernate-pure.js';
import { paletteScene, repoColor } from './network.js';

// -- the G5 layout ------------------------------------------------
//
// The G5 mockup, chosen by the human, carried into the scene: `network-g5-pure.layoutG5`
// computes places (islands in a crown around the human, columns, thread floor); each node is
// pinned there (`fx`, `fy`, `fz`) and slides softly when it changes (force `g5`); the
// simulation decides nothing any more. Islands, their plates, floor and ruler are scene
// objects outside the graph (neither hover nor grab), redone when the layout changes
// (`updateIslands`), the plate repositioned at each frame on the edge of its island facing the
// camera (`followIslands`).

/**
 * The G5 camera: long focal length, `G5.elevation` degrees above the ground at start (the
 * crown assumes it so that front islands do not hide the foot of back ones); polar angles
 * allowed (from vertical), never under the ground. It turns around the human's axis
 * (`cadrer`).
 */
export const G5_CAMERA = { fov: 18, elevation: G5.elevation, polaireMin: 0.25, polaireMax: 1.53 };
/**
 * The minimal height of a repository plate on screen, in px: an island at the back of the
 * crown keeps a name readable from afar.
 */
export const PLATE_MIN_PX = 20;

/** The context used of a session, in %, or null (also for a hibernated session). */
export function pctOf(s) {
  const m = liveContextMetrics(s);
  return m && m.percent != null && Number.isFinite(Number(m.percent)) ? Number(m.percent) : null;
}

/** The repository of a session node, as G5 files it (`SANS_DEPOT` without repository). */
export function repoG5(n) {
  const r = n && n.sess && n.sess.repo;
  return r && r !== 'aucun' ? r : NO_REPOSITORY;   // "aucun": declared without repository
}

/** The color of each repository of the scene (that of its sessions). */
export function reposTints() {
  const out = new Map();
  for (const n of graph.nodes.values()) {
    if (!n.sess) continue;
    const r = repoG5(n);
    if (!out.has(r)) out.set(r, r !== NO_REPOSITORY ? repoColor(n.sess.color_slot, n.sess.color_hex) : paletteScene().gris);
  }
  return out;
}

export const GLIDE_STEP_MS = 60;
