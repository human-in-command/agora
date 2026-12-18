/*
 * Odea v2 — the user's interface, network-viz.js:
 * the three.js groups of the nodes of the Network view: a session ball, a human, a thread
 * diamond, their look signature, their waves, and dressing them again in place on each view
 * read. Owner of the viz maps (`graph.aviz`, `graph.hviz`, `graph.tviz`); closed list of node
 * kinds = session, human, thread.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { $ } from './core.js';
import { FADE_MS, born } from './network-birth.js';
import { REDUCED, STATE_THREAD, colorsHuman, colorsThread, paletteScene } from './network.js';
import { accountOf, machineOf, threadDressing, toolOf } from './network-pure.js';
import { editorialMetalConfig } from './network-metal.js';
import { graph } from './network-graph.js';
import { isB2SharedThread, nodeRadius, radiusHuman, threadRadius } from './network-sizes.js';
import { linkMaterial, linkWidth, livelinessOf } from './network-links.js';
import { rendered, renderedName } from './network-renders.js';
import { sessionSceneColor, sessionSceneState } from './network-session-state.js';
import { shownOf } from './network-sieve.js';
import { waveCount, wavePhase, waveStrength } from './network-waves-pure.js';

/** Scaling of the extra objects of a rendering (`extras`). */
export function extrasScale(v, s) {
  for (const e of v.extras || []) e.obj.scale.setScalar(s * e.k);
}

/**
 * The three group of a session ball: a full sphere, colored by the agent (server slot). The
 * name lives in HTML, above the canvas (.glabels layer), on hover only.
 */
export function agentViz(n) {
  const r = nodeRadius(n);
  const o = rendered().agent(n, r, sessionSceneColor(n.sess));
  graph.aviz.set(n.id, born({ n, sph: o.sph, halo: o.halo, extras: o.extras, base: r, dim: false,
    colonne: o.colonne || null, aretes: o.aretes || null, socle: o.socle || null, unite: o.unite || null,
    colArmature: o.colArmature || null, apparence: agentLook(n) }, o.grp));
  return o.grp;
}

/** The waves at the foot of a session, 0 to 4: its level. They undulate while it works. */
export function setWaves(v, t) {
  const shown = shownOf(v.n.id);
  if (shown <= 0) return;
  const working = !!v.travaille;
  graph.waves.add(v.n.x, v.n.z, waveCount(v.n.sess), waveStrength({
    working, dimmed: !!v.dim, unreachable: sessionSceneState(v.n) === 'injoignable',
    birth: shown * (v.ne === undefined ? 1 : (t - v.ne) / FADE_MS),   // `melt` has just run
  }), working && !REDUCED, wavePhase(v.n.id));
}

/**
 * What `rendu().agent` freezes when making a session: its color, tool, account, machine
 * (any change: `rhabiller` redoes it).
 */
function agentLook(n) {
  const s = n.sess || {};
  return [renderedName(), sessionSceneColor(s), toolOf(s.agent_type), accountOf(s.agent_type, s.model || (s.metrics && s.metrics.model)),
    machineOf(s.agent_handle)[0] || '?'].join('|');
}

/**
 * Updating the scene without `G.refresh()`: it threw away and remade all objects (nodes and
 * lines) at each view read (20 s); a frame passed with their default opacities and the whole
 * scene blinked. Threads are redressed in place, a session whose frozen appearance changed
 * is remade in its group (the same object for the library), lines are re-evaluated in place
 * (`linkMaterial` set again: the library updates material and width without recreating
 * anything).
 */
export function redress() {
  for (const v of graph.tviz.values()) dressThread(v);
  for (const [id, v] of Array.from(graph.aviz)) {
    if (v.apparence === agentLook(v.n)) continue;
    const grp = v.n.__threeObj;
    if (!grp || grp !== v.grp) continue;
    const fresh = agentViz(v.n);
    for (const c of [...grp.children]) {
      grp.remove(c);
      if (c.material) c.material.dispose();
    }
    for (const c of [...fresh.children]) grp.add(c);
    const w = graph.aviz.get(id);
    w.grp = grp; w.dim = v.dim; grp.visible = false;
  }
  graph.G.linkMaterial(linkMaterial);
  // width follows the thread tier (a thread becomes active without changing topology)
  if (rendered().g5) {
    const width = Array.from(graph.links.values(), linkWidth).join(',');
    if (width !== graph.largeurs) { graph.largeurs = width; graph.G.linkWidth(linkWidth); }
  }
}

/**
 * The three group of a human: a full sphere like a session, but circled by a tilted ring:
 * the ball alone says "a running tool", the ring says "a person". The light of the palette
 * (`colorsHuman`), never a repository slot: the human has no repository, and their node
 * goes through no "none" node. The label "name · human" lives in the .glabels layer,
 * permanently visible (they are few).
 */
export function vizHuman(n) {
  const r = radiusHuman(n);
  const o = rendered().humain(n, r);
  graph.hviz.set(n.id, born({ n, sph: o.sph, ring: o.ring, halo: o.halo, extras: o.extras,
    pbr: !!o.pbr, base: r, dim: false }, o.grp));
  return o.grp;
}

/**
 * The thread diamond: a hollow octahedron: barely faces, edges only. The full sphere = a
 * session that *is*; the empty polyhedron = a thread that *links*. Its liveliness gives
 * color (its threshold: active / paused / off), sparkle and fill; a closed thread dots its
 * edges.
 * `dressThread` reapplies this dress at each refresh.
 */
export function threadViz(n) {
  const o = rendered().fil(n);
  const v = born({ n, faces: o.faces, edges: o.edges, extras: o.extras, anneauH: o.anneauH || null,
    gleam: o.gleam || null, base: threadRadius(n), dim: false,
    etat: null, clos: null }, o.grp);
  graph.tviz.set(n.id, v);
  dressThread(v);
  return o.grp;
}

/**
 * Color, fill and dashes of a diamond according to its liveliness and closing (sparkle and
 * fill follow V, continuous; color and target radius, its threshold). Dashed edges need a
 * LineDashedMaterial: the distance geometry is set once and for all on the shared octahedron
 * (dash sizes follow the scale in `breathe`).
 */
export function dressThread(v) {
  const dressing = threadDressing(livelinessOf(v.n.fil)), closed = v.n.fil.state !== 'open';
  const state = dressing.etat;
  const conf = STATE_THREAD[state];
  const b2Shared = isB2SharedThread(v.n) && !closed;
  const P = paletteScene();
  const cols = b2Shared ? { aretes: P.fil.actif, coeur: P.fil.coeur } : colorsThread(state, closed);
  v.base = threadRadius(v.n);
  v.etat = state; v.clos = closed; v.coeurCol = cols.coeur;
  v.opE = b2Shared ? Math.max(dressing.opE, 0.96) : dressing.opE;
  v.opF = dressing.opF; v.rCible = conf.rCible;
  v.n.__rCible = conf.rCible;
  v.faces.material.color.set(cols.aretes);
  v.faces.material.opacity = v.dim ? v.opF * 0.25 : v.opF;
  v.faces.visible = v.faces.material.opacity > 0.01 && !rendered().epure;
  const V = graph.V;
  if (v.edges.isSprite) { /* the diamond of the Plain rendering: sprite material, neither dashes nor stroke */ }
  else if (closed && !(v.edges.material instanceof V.THREE.LineDashedMaterial)) {
    v.edges.material.dispose();
    v.edges.material = new V.THREE.LineDashedMaterial({ transparent: true, dashSize: .3, gapSize: .2 });
  } else if (!closed && v.edges.material instanceof V.THREE.LineDashedMaterial) {
    v.edges.material.dispose();
    v.edges.material = new V.THREE.LineBasicMaterial({ transparent: true });
  }
  v.edges.material.color.set(cols.aretes);
  v.edges.material.opacity = v.dim ? Math.min(v.opE, 0.18) : v.opE;
  if (v.gleam) {
    v.gleam.visible = b2Shared;
    if (b2Shared) {
      v.gleam.material.color.set(cols.aretes);
      v.gleam.material.opacity = v.dim ? 0.06 : P.additif ? 0.52 : 0.36;
    }
  }
  // The extra structures of a rendering (the heart of a crystal) take the thread color,
  // animated or not (Simple mode).
  for (const e of v.extras || []) {
    if (e.obj.isLineSegments) {
      e.obj.material.color.set(cols.coeur);
      e.obj.material.opacity = v.dim ? 0.08 : 0.4;
    }
  }
  // the ring of threads the human writes in; the label takes the tier.
  if (v.anneauH) {
    v.anneauH.visible = !!v.n.__humainEcrit;
    v.anneauH.material.color.set(paletteScene().editorial ? editorialMetalConfig().goldColor : colorsHuman().coeur);
    v.anneauH.material.opacity = v.dim ? 0.1 : state === 'eteint' ? 0.35 : 0.85;
  }
  const el = graph.labels && graph.labels.get(v.n.id);
  if (el) for (const e of ['actif', 'pause', 'eteint']) el.classList.toggle(`fil-${e}`, e === state);
  v.tirets = undefined; // recomputed at the next pass of breathe
}
