/*
 * Odea v2 — the user's interface, network-renders.js:
 * the table of renderings of the Network scene and the chosen one. Owner of the chosen
 * rendering name; closed list of values = `RENDERS` keys (`avance`, `simple`, `ilots`,
 * `epure`); the ones offered to the user = `OFFERED_RENDERS`.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { HOLO } from './network-render-holo.js';
import { PLAIN } from './network-render-plain.js';
import { backgroundTexture } from './network-textures.js';
import { tp } from './i18n-pure.js';

// the hologram is THE rendering; the selector serves performance, and tomorrow other A/B
// trials. Two modes, the same representation: "Advanced" (animations, glow, mist) and
// "Simple" (same shapes and colors, frozen, no glow nor decor, one image per logical pixel)
// for a modest machine.
export const RENDERS = {
  avance: HOLO,
  simple: {
    ...HOLO,
    get nom() { return tp('net.rend_simple'); },
    simple: true,
    anime: undefined,
    scene(G, V) {
      G.scene().background = backgroundTexture(V);   // same background, same aurora, frozen
      G.scene().fog = null;
      return { bloom: null };
    },
  },
  // the same objects as the hologram, on a fixed layout: one island per machine,
  // repositories as clusters, the humans band (`setIslets`). Nothing moves from one refresh
  // to the next.
  ilots: {
    ...HOLO,
    get nom() { return tp('net.rend_islands'); },
    ilots: true,
  },
  epure: PLAIN,
};

// Plain is the only rendering, and the default; others remain in RENDUS but nothing leads to
// them (neither menu nor a choice kept from a previous visit). The "Rendering" menu comes
// back with a 2nd offered rendering.
export const OFFERED_RENDERS = ['epure'];
let nameRendered = OFFERED_RENDERS[0];
export function rendered() { return RENDERS[nameRendered] || RENDERS.avance; }

/** The name of the chosen rendering. */
export function renderedName() { return nameRendered; }

/** Choose a rendering by name; false when the name is not in the table. */
export function selectRendered(name) {
  if (!RENDERS[name]) return false;
  nameRendered = name;
  return true;
}
