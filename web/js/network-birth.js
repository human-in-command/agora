/*
 * Odea v2 — the user's interface, network-birth.js:
 * the birth and fade of a node of the Network view: hidden until its first painting, then
 * fades in (`FADE_MS`); the quick filter fades it out and back. Stateless: the state lives
 * on the node's viz entry (`ne`, `faded`, `veiled`).
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { shownOf, veil } from './network-sieve.js';

// -- birth of a node ---------------------------------------------------
//
// A new object comes out of its factory with the default opacities of its materials (sprites
// at 1); painting (`breathe`) only passes at the next frame. So it is hidden until its first
// painting, then fades in (`FADE_MS`), and so do its lines (`linkMaterial`, `l.__fondu`).
export const FADE_MS = 600;
export function born(v, grp) {
  v.grp = grp; v.ne = null;
  grp.visible = false;
  return v;
}

/**
 * After painting the frame: the opacity of each material of the node × the elapsed share of
 * the fade. What painting did not set again this frame restarts from its pre-fade value
 * (otherwise the factor would accumulate).
 */
export function melt(v, t) {
  const shown = shownOf(v.n.id);   // the quick filter fades a node out, and back
  if (v.ne === undefined && shown === 1 && !v.faded) return;
  if (v.ne === null) { v.ne = t; v.grp.visible = true; }
  const birth = v.ne === undefined ? 1 : Math.min(1, (t - v.ne) / FADE_MS);
  if (birth >= 1) v.ne = undefined;
  if (!!v.veiled !== shown <= 0) { v.veiled = shown <= 0; veil(v.grp, v.veiled); }
  v.faded = shown < 1;
  if (v.veiled) return;
  const f = birth * shown;
  v.grp.traverse((o) => {
    const m = o.material;
    if (!m) return;
    const u = m.userData;
    if (u.fonduPose !== undefined && m.opacity === u.fonduPose) m.opacity = u.fonduBase;
    if (f >= 1) { delete u.fonduBase; delete u.fonduPose; return; }
    u.fonduBase = m.opacity;
    m.opacity *= f;
    u.fonduPose = m.opacity;
  });
}
