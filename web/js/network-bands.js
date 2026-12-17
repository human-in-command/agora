/*
 * Odea v2 — network-bands.js:
 * the two name bands set on a session icon of the Network view: the subscription as a
 * lintel above the head, the machine as a plinth below — the "base and lintel" shape
 * chosen from the mockups of #920. Decided by `network-bands-pure.js` (which band,
 * which text, which tint), painted by `network-style.js`, placed here: the anchor
 * point of each plate rides at its true height over the head, horizontally centered.
 * From afar (`dressBands`, each frame) the names go: the lintel keeps the color of the
 * subscription, the plinth a neutral line.
 *
 * One texture per distinct text and theme, kept (the scene cache `strip`), never one
 * per session or per frame.
 *
 * Native ES module, no build tool; leaf module imported by `network-scene.js`.
 */

import { BANDS, bandsFar, bandsOf, bandTint, farProfile, fitName, lintelProfile, plinthProfile } from './network-bands-pure.js';
import { drawBandBar, drawLintel, drawPlinth } from './network-style.js';

export { LABEL_K } from './network-bands-pure.js';   // the scene counts the bands in its labels

const FONT = '700 84px "Geist Mono", "IBM Plex Mono", monospace';
let measure = null;

/** The width of a name in head units (the band canvases draw PXU px per unit). */
function nameUnits(text) {
  if (!measure) {
    const c = document.createElement('canvas');
    measure = c.getContext('2d');
    measure.font = FONT;
  }
  return measure.measureText(text).width / BANDS.PXU;
}

/**
 * The two bands of a session, `[plinth, lintel]` — the lintel is null when the tool
 * says its subscription. Both are painted by `strip` (a cached canvas painter of the
 * scene) and turned into sprites by `sprite`; `dressBands` places and scales them each
 * frame. Both pass in front of the column (renderOrder 5): its lines stay behind the
 * machine name.
 * @param {object} s the session @param {string} toolKey its tool id (`agent_type`)
 * @param {object} P the scene palette @param {Function} strip @param {Function} sprite
 * @returns {[object, object|null]}
 */
export function sessionBands(s, toolKey, P, strip, sprite) {
  const { lintel, plinth } = bandsOf(s, toolKey);
  const below = bandSprite(plinth.text, 'plinth', P, strip, sprite);
  const above = lintel ? bandSprite(lintel.text, 'lintel', P, strip, sprite, lintel.tint) : null;
  return [below, above];
}

/** @param {string} text @param {'lintel'|'plinth'} kind @param {string|null} tint */
function bandSprite(text, kind, P, strip, sprite, tint = null) {
  const profileOf = kind === 'lintel' ? lintelProfile : plinthProfile;
  const B = kind === 'lintel' ? BANDS.LINTEL : BANDS.PLINTH;
  const name = fitName(text, 2 * (B.max - B.margin), nameUnits);
  const profile = profileOf(nameUnits(name));
  const far = farProfile(kind);
  const key = kind === 'lintel' ? `lintel:${name}:${tint}:${P.version}` : `plinth:${name}:${P.version}`;
  const paint = (g, W, H) => (kind === 'lintel'
    ? drawLintel(g, W, H, profile, name, bandTint(P, tint), P.fond, P.vif)
    : drawPlinth(g, W, H, profile, name, P.fond, P.vif));
  const plate = strip(key, Math.ceil(profile.wU * BANDS.PXU), Math.ceil(profile.hU * BANDS.PXU), paint);
  const bar = strip(`${kind}:bar:${P.version}`, Math.ceil(far.wU * BANDS.PXU),
    Math.ceil(far.hU * BANDS.PXU), (g, W, H) => drawBandBar(g, W, H));
  const o = sprite(plate, '#ffffff');
  o.userData.band = kind;
  // the near and far profiles of the band: `dressBands` swaps them with the distance
  o.userData.profiles = [
    { map: plate, color: '#ffffff', ...profile },
    { map: bar, color: kind === 'lintel' ? bandTint(P, tint || 'compte-autre') : P.vif, ...far },
  ];
  o.renderOrder = 5;   // above the head, its sign and the column: a band stays readable
  return o;
}

/**
 * Places the bands of a session at each frame: near (`s`, the world radius of the
 * head) they carry the names; when the head falls under `BANDS.FAR.headPx` on screen
 * (`headPx`) the names go — the lintel keeps the color of the subscription, the plinth
 * a neutral line. The switch carries a hysteresis (`bandsFar`), so nothing blinks.
 * @param {{extras?: Array.<{obj: object}>}} v a visible session of the scene
 * @param {number} s @param {number} headPx
 */
export function dressBands(v, s, headPx) {
  for (const e of v.extras || []) {
    const o = e.obj;
    if (!o.userData || !o.userData.band) continue;
    const far = bandsFar(o.userData.far || false, headPx);   // hysteresis: no blinking
    if (o.userData.far !== far) {
      o.userData.far = far;
      o.material.needsUpdate = true;
    }
    const p = o.userData.profiles[far ? 1 : 0];
    o.material.map = p.map;
    o.material.color.set(p.color);
    o.center.set(0.5, 1 - p.cyFrac);              // the anchor of the plate, horizontally centered
    o.position.set(0, p.anchorY * BANDS.HEAD_K * s, 0);
    o.scale.set(p.wU * BANDS.HEAD_K * s, p.hU * BANDS.HEAD_K * s, 1);
  }
}
