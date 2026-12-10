/*
 * Agora v2 — the user's interface, network-column.js:
 * the painting of a session's column in the Network view, G5 rendering (split out of
 * network-scene.js, which creates it, places it at each frame and calls it from
 * `peindreSession`).
 */

import { paletteScene } from './network.js';
import { DA } from './network-style.js';

/**
 * The shaft and glow according to the state: working, full and luminous; at rest, reduced to
 * its outline; unreachable, a grey outline; ended, a paler one; dimmed by hovering another.
 */
export function paintColumn(v, state) {
  const gleam = v.extras && v.extras[3] && v.extras[3].obj;
  if (!v.colonne) return;
  const off = state === 'injoignable';
  const ended = !!(v.n && v.n.sess && v.n.sess.state === 'ended');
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
  if (v.unite && !DA.gardeFut) {
    v.colonne.material.opacity = 0;
    v.unite.peindre(col, t, !!v.dim, off);
    if (v.socle) v.socle.material.opacity = v.dim ? 0.06 : off ? 0.2 : t ? 0.95 : 0.5;
    if (gleam) { gleam.visible = t && !v.dim; gleam.material.opacity = paletteScene().additif ? 0.4 : 0.3; }
    return;
  }
  // `gardeFut` (G): the slot is added to the shaft, which paints as usual
  if (v.unite) v.unite.peindre(col, t, !!v.dim, off);
  v.colonne.material.opacity = v.dim ? 0.06 : ended ? 0.04 : t ? 0.95 : off ? 0.1 : DA.futRepos;
  v.aretes.material.opacity = v.dim ? 0.08 : ended ? 0.4 : off ? 0.8 : t ? 1 : 0.95;
  if (v.socle) v.socle.material.opacity = v.dim ? 0.06 : off ? 0.2 : t ? 0.95 : 0.5;
  if (gleam) { gleam.visible = t && !v.dim; gleam.material.opacity = paletteScene().additif ? 0.55 : 0.35; }
}
