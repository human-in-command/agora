/*
 * Odea v2 — the user's interface, network-zone.js:
 * the useful zone of the Network view: the part of the panel not covered by the bars and
 * docks laid over the scene, where framing fits the content. Owner of the cached zone
 * (`graph.zone`, reread at most twice a second).
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { graph } from './network-graph.js';
import { zoneMargins } from './network-pure.js';

// the bars laid on the scene: tools, period and listening on top; heat legend, strip and
// counters at the bottom.
const SCENE_BARS = '.graph-tools, #view-reseau .ov-bar, #view-reseau .ov-rampe, #ov-stats, #ov-frise';

/**
 * what those bars take from the panel, read from the DOM at each framing (they move with
 * width and on mobile): `{haut, bas}` in px (`network-pure.zoneMargins`).
 */
export function usefulZone(wL, earlyH) {
  if (!graph.host) return { haut: 0, bas: 0 };
  const hr = graph.host.getBoundingClientRect();
  const rectList = [];
  for (const el of /** @type {NodeListOf<HTMLElement>} */ (document.querySelectorAll(SCENE_BARS))) {
    if (el.hidden) continue;
    const q = el.getBoundingClientRect();
    rectList.push({ x0: q.left - hr.left, y0: q.top - hr.top, x1: q.right - hr.left, y1: q.bottom - hr.top });
  }
  return zoneMargins(rectList, wL, earlyH);
}

/** `usefulZone` for the frame loop: reread at most twice a second. */
export function currentZone(wL, earlyH) {
  const t = performance.now();
  if (!graph.zone || t - graph.zone.t > 500) graph.zone = { t, ...usefulZone(wL, earlyH) };
  return graph.zone;
}
