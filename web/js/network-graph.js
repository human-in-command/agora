/*
 * Odea v2 — the user's interface, network-graph.js:
 * the shared state of the 3D Network scene (nodes, links, visuals, last rebuild signatures).
 * One object, owned by the scene: modules of the view read and write it through this import.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { rebuildState } from './network-pure.js';

export const graph = {
  ok: null,            // WebGL available? null: not tested yet
  G: null, V: null, geo: null, octaEdges: null, boucle: null,
  nodes: new Map(),    // node key -> node object (position kept);
                       // keys "s:<handle>#<code>" (a session; a handoff chain: the code of
                       // its first), "t:<id>", "h:<handle>" (a human)
  links: new Map(),    // key "t<id>|<node>" -> link
  aviz: new Map(),     // ball key -> {n, sph, base, dim}
  hviz: new Map(),     // human key -> {n, sph, ring, base, dim}
  tviz: new Map(),     // diamond key ("t:<id>") -> {n, faces, edges, base, dim, ...}
  byCode: new Map(),   // session code -> {s, node} (shared hover, links;
                       // the folded codes of a handoff chain lead there too)
  byHum: new Map(),    // human handle -> {x, node} (shared hover)
  hoverNode: null, hoverLink: null,
  rotT: null,
  thr: null,           // window.thresholds (thread states)
  nmax: 1,             // largest volume of the period, sessions and threads (neither human
                       // nor aggregated ball)
  longue: false,       // long period (7 days and more): log scale, reserved labels
  permanentes: null,   // ids of always shown labels (long period), else null: all
  decision: rebuildState(), // signatures of the last rebuild
  differe: false,      // a rebuild waits for the end of a drag
  dernierOv: null,     // last read rendered (replayed at the end of the drag)
  idsConnus: null,     // node ids of the last rebuild
  nouveaux: new Set(), // nodes appeared since the last framing by the user
  lkeysConnus: new Set(), // link keys of the last rebuild
  epingles: new Set(), // ids pinned while an arrival settles
  mobiles: new Set(),  // ids settling (bounded speed)
};
