/*
 * Odea v2 — the user's interface, network-column.js:
 * the painting of a session's column in the Network view, G5 rendering (split out of
 * network-scene.js, which creates it, places it at each frame and calls it from
 * `peindreSession`).
 */

import { paletteScene } from './network.js';
import { DA } from './network-style.js';
import { isHibernatedSession } from './warm-hibernate-pure.js';

/**
 * The shaft and glow according to the state: working, full and luminous; at rest, reduced to
 * its outline; unreachable, a grey outline; ended, a paler one; hibernated, a calm shaft
 * that keeps the repository hue (neither lit nor almost invisible); dimmed by hovering another.
 */
export function paintColumn(v, state) {
  const gleam = v.extras && v.extras[3] && v.extras[3].obj;
  if (!v.colonne) return;
  const off = state === 'injoignable';
  const sess = v.n && v.n.sess;
  const hib = !!sess && (isHibernatedSession(sess) || sess.state === 'hibernated');
  const ended = !!(sess && sess.state === 'ended');
  const col = off ? (ended ? paletteScene().sessionEteinte : paletteScene().repos) : v.sph.userData.col;
  if (v.colPeinte !== col) {
    v.colPeinte = col;
    v.colonne.material.color.set(col); v.aretes.material.color.set(col);
    if (gleam) gleam.material.color.set(col);
    if (v.socle) v.socle.material.color.set(col);
  }
  const t = !!v.travaille;
  // The style unit paints itself; without `gardeFut` (I, J), the invisible shaft serves for
  // hover
  if (v.unite && !/** @type {any} */ (DA).gardeFut) {
    v.colonne.material.opacity = 0;
    v.unite.peindre(col, t, !!v.dim, off);
    if (v.socle) v.socle.material.opacity = v.dim ? 0.06 : hib ? 0.15 : off ? 0.2 : t ? 0.95 : 0.5;
    if (gleam) { gleam.visible = t && !v.dim && !hib; gleam.material.opacity = paletteScene().additif ? 0.4 : 0.3; }
    return;
  }
  // `gardeFut` (G): the slot is added to the shaft, which paints as usual
  if (v.unite) v.unite.peindre(col, t, !!v.dim, off);
  v.colonne.material.opacity = v.dim ? 0.06 : hib ? 0.22 : ended ? 0.04 : t ? 0.95 : off ? 0.1 : /** @type {any} */ (DA).futRepos;
  v.aretes.material.opacity = v.dim ? 0.08 : hib ? 0.65 : ended ? 0.4 : off ? 0.8 : t ? 1 : 0.95;
  if (v.socle) v.socle.material.opacity = v.dim ? 0.06 : hib ? 0.15 : off ? 0.2 : t ? 0.95 : 0.5;
  if (gleam) { gleam.visible = t && !v.dim && !hib; gleam.material.opacity = paletteScene().additif ? 0.55 : 0.35; }
}
