/*
 * Odea v2 — the user's interface, network-render-switch.js:
 * what the rendering of the Network scene needs around the table of renderings: switching
 * from one rendering to another in place, pinning the human of the Plain rendering, the
 * background and glow of a rendering, and the three.js group of a node by kind.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { adjustForces } from './network-force-fields.js';
import { agentViz, threadViz, vizHuman } from './network-viz.js';
import { graph } from './network-graph.js';
import { linkColor, linkMaterial, linkWidth, updateGlows, usesVaultArc } from './network-links.js';
import { releaseIslets, setIslets } from './network-islets.js';
import { rendered, selectRendered } from './network-renders.js';
import { resumeScene } from './network-bundle.js';
import { sessionSceneState } from './network-session-state.js';
import { setColumn, setG5 } from './network-g5.js';
import { syncEditorialPbr } from './network-metal.js';

/**
 * Change rendering: background and glow, then the objects of all nodes are remade (the
 * library calls `threeOf` again); positions, forces and camera do not move.
 */
export function applyRendered(name) {
  if (!selectRendered(name)) return;
  pinHuman();
  if (!graph.G) return;
  adjustGleam(setScene(graph.G, graph.V));
  graph.aviz.clear(); graph.hviz.clear(); graph.tviz.clear();
  if (graph.linkMats) graph.linkMats.clear();
  // Kapsule ignores `nodeThreeObject(threeOf)` if the function reference is identical
  // (`state.nodeThreeObject === threeOf`), leaving old Three.js objects with destroyed
  // textures on screen during a hot switch on `/reseau`! New wrappers force immediate
  // reconstruction of nodes and links at the current frame.
  graph.G.nodeThreeObject((n) => threeOf(n))
    .linkVisibility((l) => !usesVaultArc(l))
    .linkMaterial((l) => linkMaterial(l))
    .linkCurvature(0)
    .linkColor((l) => linkColor(l))
    .linkWidth((l) => linkWidth(l));
  adjustForces(graph.G);
  graph.G.refresh();
  if (graph.G.d3ReheatSimulation) graph.G.d3ReheatSimulation();
  if (rendered().ilots) setIslets(true);
  if (rendered().g5) { graph.ilesSig = null; setG5(); }   // islands and plates in theme colors
  else if (graph.ilots) releaseIslets();
  const R = rendered(), now = performance.now();
  for (const v of graph.aviz.values()) {
    if (v.n && v.n.sess) R.peindreSession(v, sessionSceneState(v.n), now);
    setColumn(v);
  }
  updateGlows();
  resumeScene();
}

/**
 * The "Plain" rendering puts the user at the center: a single human is pinned to the origin
 * (the `__epure` mark only pins what it pinned); otherwise they are released.
 */
export function pinHuman() {
  const humans = graph.humains || [];
  // in G5, the human has their place in the layout (`setG5`)
  const center = rendered().epure && !rendered().g5 && humans.length === 1;
  for (const n of graph.nodes.values()) {
    if (!n.humain) continue;
    if (center && n.fx === undefined) { n.fx = 0; n.fy = 0; n.fz = 0; n.__epure = true; }
    else if (!center && n.__epure) { delete n.fx; delete n.fy; delete n.fz; n.__epure = false; }
  }
}

/** Background, mist and decor of the chosen rendering; the previous one's goes away. */
export function setScene(G, V) {
  const panel = document.getElementById('graph-wrap');
  if (panel) panel.classList.toggle('rendered-plain', !!rendered().epure);   // the mockup pills
  for (const o of graph.decor || []) { G.scene().remove(o); }
  const conf = rendered().scene(G, V) || {};
  syncEditorialPbr(G, V);
  graph.decor = conf.decor || [];
  for (const o of graph.decor) G.scene().add(o);
  return conf;
}

/**
 * The rendering glow, cut off in Simple mode (the pass no longer runs), and pixel density
 * (1 in Simple, that of the screen otherwise).
 */
export function adjustGleam(conf) {
  const b = conf.bloom;
  if (graph.bloom) {
    graph.bloom.enabled = !!b;
    if (b) { graph.bloom.strength = b[0]; graph.bloom.radius = b[1]; graph.bloom.threshold = b[2]; }
  }
  try {
    graph.G.renderer().setPixelRatio(rendered().simple ? 1 : (window.devicePixelRatio || 1));
  } catch (e) { /* renderer not there yet */ }
}

export function threeOf(n) {
  if (n.fil) return threadViz(n);
  if (n.humain) return vizHuman(n);
  return agentViz(n);
}
