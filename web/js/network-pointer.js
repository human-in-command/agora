/*
 * Odea v2 — the user's interface, network-pointer.js:
 * what the pointer does in the Network view: hover of a node or a line, the highlight of a
 * node and its neighbours, click and double click, and the finger target on a phone. Owner of
 * the hover state (`graph.hoverNode`, `graph.hoverLink`, `graph.nbrs`).
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { $, navigate } from './core.js';
import { doOpenDrawer, hlRow, openOvSessionSheet, openOvSheet } from './network.js';
import { graph } from './network-graph.js';
import { hideTip, placeTip, showTipLink, showTipNode } from './network-tips.js';
import { hoverNeighborhood } from './neighborhood-pure.js';
import { linkMaterial } from './network-links.js';
import { oneProposeForOne } from './network-one-to-one.js';
import { passes } from './network-sieve.js';
import { radiusOf } from './network-sizes.js';
import { rendered } from './network-renders.js';

export function onNodeHover(node) {
  if (graph.dragging) return; // mid-drag: neither hover nor refresh
  graph.hoverNode = node || null;
  highlight(node || null);
  hlRow(node); // shared hover: the matching panel line lights up
  if (node) showTipNode(node);
  else if (!graph.hoverLink) hideTip();
}

export function onLinkHover(link) {
  if (graph.dragging) return;
  graph.hoverLink = link || null;
  if (link) showTipLink(link);
  else if (!graph.hoverNode) hideTip();
}

/**
 * The neighborhood comes to the foreground, the rest fades (node materials, link colors
 * re-evaluated by refresh()). Thread edges read their state opacity in dressThread. Hovering
 * a thread: its participants stay lit: the hub reads with them. Hovering a session: its
 * threads and their other participants.
 */
export function highlight(n) {
  // no more G.refresh() at each hover: it rebuilt all lines (and particles) and made the
  // scene blink. Line materials are swapped in place; labels only keep the neighborhood.
  graph.hlNode = n || null;
  // a session or human also lights the other participants of their threads
  // (neighborhood-pure.js); a thread, as before.
  const see = n ? hoverNeighborhood(n.id, [...graph.links.values()]) : null;
  const counts = see ? see.noeuds : new Set();
  graph.hlLinks = see ? see.liens : null;
  const dim = (v) => { v.dim = (!!n && !counts.has(v.n.id)) || !!v.n.__absent; return v.dim; };
  // Sessions and humans: `breathe` repaints them each frame according to v.dim and the
  // chosen rendering.
  for (const v of graph.aviz.values()) dim(v);
  for (const v of graph.hviz.values()) dim(v);
  for (const v of graph.tviz.values()) {
    const d = dim(v);
    v.faces.material.opacity = d ? v.opF * 0.25 : v.opF;
    // like `dressThread`, Plain does not show the diamond faces: without this guard, a hover
    // lit them and the diamond kept this other look.
    v.faces.visible = v.faces.material.opacity > 0.01 && !rendered().epure;
    v.edges.material.opacity = d ? Math.min(v.opE, 0.18) : v.opE;
  }
  graph.nbrs = n ? counts : null;
  for (const l of graph.links.values()) {
    const o = l.__lineObj;
    if (o) o.material = linkMaterial(l);
  }
  for (const [key, el] of graph.labels || []) {
    const nd = graph.nodes.get(key);
    el.classList.toggle('voisin', !!n && counts.has(key));
    el.classList.toggle('far', !!n && !counts.has(key));
    el.classList.toggle('absent', !n && !!(nd && nd.__absent));
  }
}

/**
 * A click on a thread: its sheet replaces the right panel (the graph stays manipulable); a
 * double click (or the sheet button) opens the thread. A click on a ball highlights its
 * threads and lines (highlight) and opens its sheet on the right, with the actions menu; its
 * double click opens a thread with THAT session (before: the whole agent). With a finger,
 * the click also shows the tooltip: there is no hover. A click in empty space turns off the
 * highlight.
 */
export function activateNode(n, double, ev) {
  const finger = ev && ev.pointerType && ev.pointerType !== 'mouse';
  if (!n || !Number.isFinite(n.x)) {
    highlight(null);
    hlRow(null);
    if (finger) hideTip();
    return;
  }
  if (n.fil) {
    if (double) { navigate(`/threads/${n.fil.id}`); return; }
    openOvSheet(n.fil.id);
  } else if (n.sess && n.sess.agrege) {
    // a "N ended" ball has no sheet; the click opens the list of the period sessions, where
    // each has its own.
    doOpenDrawer('sessions');
  } else if (n.sess) {
    // the click opens the session sheet on the right (information and "⋯" actions menu); the
    // double click keeps the 1:1.
    if (double) oneProposeForOne(n.sess);
    else openOvSessionSheet(n.sess.session_id);
  }
  highlight(n);
  hlRow(n);
  if (finger) { showTipNode(n, true); placeTip(ev.clientX, ev.clientY); }
}

/**
 * The target of a gesture on screen, in this order: the ball or diamond under the pointer
 * (its visible radius; between two, the closest center); else the touched label (it is the
 * one being read); with a mouse, the node the library hovers (the one whose tooltip is
 * shown); else the closest node within a margin around its halo (8 px with a mouse, 22 with
 * a finger). The minimum scale of `breathe` counts; nodes behind the camera do not. Measured
 * on 390 px width: labels cover balls: the targeted ball goes before another's label.
 */
export function screenTarget(cx, cy, finger) {
  if (!graph.G || !graph.V || !graph.host) return null;
  const rect = graph.host.getBoundingClientRect();
  if (!rect.width || !rect.height) return null;
  const cam = graph.G.camera();
  const tanH = Math.tan((cam.fov * Math.PI / 180) / 2);
  const camDir = cam.getWorldDirection(new graph.V.THREE.Vector3());
  const p = new graph.V.THREE.Vector3();
  const margin = finger ? 22 : 8;
  let within = null, inside = Infinity, closest = null, close = Infinity;
  for (const n of graph.nodes.values()) {
    if (!Number.isFinite(n.x) || !passes(n.id)) continue;
    const v = graph.aviz.get(n.id) || graph.hviz.get(n.id) || graph.tviz.get(n.id);
    const seenR = v ? (v.sph || v.faces).scale.x : radiusOf(n);
    const rHalo = v && v.halo ? v.halo.scale.x : seenR;
    p.set(n.x, n.y, n.z);
    if (p.clone().sub(cam.position).dot(camDir) <= 0) continue;
    const k = (rect.height / 2) / (Math.max(1, p.distanceTo(cam.position)) * tanH);
    p.project(cam);
    const d = Math.hypot(cx - (rect.left + ((p.x + 1) / 2) * rect.width),
                         cy - (rect.top + ((1 - p.y) / 2) * rect.height));
    if (d <= seenR * k && d < inside) { inside = d; within = n; }
    if (d - rHalo * k <= margin && d - rHalo * k < close) { close = d - rHalo * k; closest = n; }
  }
  if (within) return within;
  let tagLabel = null, and = Infinity;
  for (const [key, el] of graph.labels || []) {
    if (el.classList.contains('off')) continue;
    const r = el.getBoundingClientRect();
    if (cx >= r.left - 2 && cx <= r.right + 2 && cy >= r.top - 2 && cy <= r.bottom + 2) {
      const n = graph.nodes.get(key);
      const d = Math.hypot(cx - (r.left + r.right) / 2, cy - (r.top + r.bottom) / 2);
      if (n && d < and) { and = d; tagLabel = n; }
    }
  }
  if (tagLabel) return tagLabel;
  if (!finger && graph.hoverNode && graph.nodes.get(graph.hoverNode.id) === graph.hoverNode) {
    return graph.hoverNode;
  }
  return closest;
}

export function onLinkClick(l) {
  if (l && l.__tid) openOvSheet(l.__tid); // the line gesture: the sheet, not opening
}
