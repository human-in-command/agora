// @ts-check
/*
 * Odea v2 — network-framing-pure.js: the framing of the scene: the on-screen box of the real content (nodes, labels, repository names), what the bars take from it, the correction towards the target, and the mist that follows the camera pull-back. Layer 0.
 *
 * Pure logic: neither DOM nor network.
 */

// -- The "Reframe" button -------------------------------------------------------
// The user said "Reframe shrinks the view". The old framing took the worst of the four
// edges, nodes alone plus a fixed margin: labels did not count, depth pushed the camera
// back. Redone: the on-screen box of the real content (each node at its drawn size, each
// label that would be read, each repository name) fills `CADRAGE.vise` of the useful zone
// (the panel minus the bars on it) in its limiting dimension, and is centered on this zone.

export const FRAMING = { vise: 0.88, passes: 10 };

/**
 * The on-screen box of the content: `elements` `[{x, y, r, w, h, etiquette, prioritaire,
 * d}]` in px (`x`, `y` the projected node center, `r` its drawn radius; `w`, `h` its label
 * size, anchored bottom-center 6 px above the node; `etiquette` true if it shows at this
 * framing; `prioritaire` a human's label; `d` the distance to camera). Like the scene
 * (`resolveEtiquettes`), labels are reframed within the panel `l` × `h`, then the human and
 * the closest pass first and mask those they overlap. A read label counts in the box at its
 * raw place (without the edge stop). `noms` `[{x, y, w, h}]`: repository names, anchored
 * bottom-center at the top of their envelope, never masked (the scene makes them move down),
 * they always count, brought as close as possible to the content (see below). Returns `{x0,
 * x1, y0, y1, lues}`; null with nothing to frame.
 */
export function framingBox(elementList, l, h, names = []) {
  const els = (elementList || []).filter((e) => e && Number.isFinite(e.x) && Number.isFinite(e.y));
  const nms = (names || []).filter((e) => e && Number.isFinite(e.x) && Number.isFinite(e.y) && e.w > 0 && e.h > 0);
  if (!els.length && !nms.length) return null;
  let x0 = Infinity, x1 = -Infinity, y0 = Infinity, y1 = -Infinity;
  for (const e of els) {
    const r = Math.max(0, e.r || 0);
    x0 = Math.min(x0, e.x - r); x1 = Math.max(x1, e.x + r);
    y0 = Math.min(y0, e.y - r); y1 = Math.max(y1, e.y + r);
  }
  const margin = 4;
  const order = els.filter((e) => e.etiquette && e.w > 0 && e.h > 0)
    .sort((a, b) => ((b.prioritaire ? 1 : 0) - (a.prioritaire ? 1 : 0)) || ((a.d || 0) - (b.d || 0)));
  const placed = [];
  let readOnes = 0;
  for (const e of order) {
    const yb = e.y - Math.max(0, e.r || 0) - 6;
    const cx = e.w + margin * 2 > l ? l / 2 : Math.min(Math.max(e.x, e.w / 2 + margin), l - e.w / 2 - margin);
    const cy = Math.min(Math.max(yb, e.h + margin), h - margin);
    const bx = { g: cx - e.w / 2, d: cx + e.w / 2, h: cy - e.h, b: cy };
    const keyStroke = placed.some((q) => !(bx.d < q.g || bx.g > q.d || bx.b < q.h || bx.h > q.b));
    if (keyStroke && !e.prioritaire) continue;
    placed.push(bx);
    readOnes += 1;
    x0 = Math.min(x0, e.x - e.w / 2); x1 = Math.max(x1, e.x + e.w / 2); y0 = Math.min(y0, yb - e.h);
  }
  // Repository names, after: the top of the envelope of a scattered repository (sessions in
  // the four corners, the ring around everything) is far above the content; counted there,
  // it would push the camera back for a name. So a name counts at most stuck above the
  // content (the scene keeps it in the useful zone, `majEnveloppes`).
  const content = Number.isFinite(y0);
  for (const e of nms) {
    const yb = content ? Math.min(Math.max(e.y, y0), y1) : e.y;
    const xc = content ? Math.min(Math.max(e.x, x0), x1) : e.x;
    x0 = Math.min(x0, xc - e.w / 2); x1 = Math.max(x1, xc + e.w / 2);
    y0 = Math.min(y0, yb - e.h); y1 = Math.max(y1, yb);
  }
  return { x0, x1, y0, y1, lues: readOnes };
}

/**
 * What the bars laid on the scene (tools, period, strip, counters) take from the panel `l` ×
 * `h`: `rects` `[{x0, y0, x1, y1}]` in panel px. A bar of the top half trims it from the
 * top, one of the bottom half from the bottom; those not touching it, or empty, do not
 * count. Returns `{haut, bas}` (px).
 */
export function zoneMargins(rectList, l, h) {
  let top = 0, bottom = 0;
  for (const q of rectList || []) {
    if (!q || !(q.x1 > q.x0 && q.y1 > q.y0)) continue;
    if (q.x1 <= 0 || q.x0 >= l || q.y1 <= 0 || q.y0 >= h) continue;
    if ((q.y0 + q.y1) / 2 < h / 2) top = Math.max(top, Math.min(h, q.y1));
    else bottom = Math.max(bottom, h - Math.max(0, q.y0));
  }
  return { haut: top, bas: bottom };
}

/**
 * What must change so that `boite` (px) fills `vise` of the useful zone in its limiting
 * dimension, centered on it: the zone is the panel `l` × `h` minus `marges` `{haut, bas}`
 * (the bars on it, `zoneMargins`; they never leave it less than a third of its height).
 * Returns `echelle` (> 1: the box is too big, step back by that much) and `dx`, `dy`, the
 * offset (px) of its center to that of the zone.
 */
export function framingCorrection(box, l, h, targeted = FRAMING.vise, margins = null) {
  if (!box || !(l > 0 && h > 0)) return { echelle: 1, dx: 0, dy: 0 };
  let top = Math.max(0, (margins && margins.haut) || 0), bottom = Math.max(0, (margins && margins.bas) || 0);
  if (h - top - bottom < h / 3) { const k = (h * 2 / 3) / (top + bottom); top *= k; bottom *= k; }
  const hz = h - top - bottom;
  const lb = Math.max(1, box.x1 - box.x0), hb = Math.max(1, box.y1 - box.y0);
  return { echelle: Math.max(lb / (l * targeted), hb / (hz * targeted)),
    dx: (box.x0 + box.x1) / 2 - l / 2, dy: (box.y0 + box.y1) / 2 - (top + hz / 2) };
}

// -- the mist follows the camera pull-back -------------------------------------
//
// With many agents, the user zooms out to see everything, and the scene veils. The mist
// (FogExp2) masks an object by 1 - exp(-(density × distance)²): at fixed density, moving the
// camera back drowns the whole graph: 24% veil at the usual distance (480), 93% at 1,500.
// Beyond the reference distance, density drops proportionally: the center keeps the veil of
// the usual distance, depth stays readable. Below it, nothing changes.

export const FOG_DISTANCE_REF = 480;

/** The mist density for a camera at `recul` from its target. */
export function fogDensity(base, distance) {
  if (!(base > 0)) return 0;
  return distance > FOG_DISTANCE_REF ? base * FOG_DISTANCE_REF / distance : base;
}
