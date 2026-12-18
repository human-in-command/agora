/*
 * Odea v2 — the user's interface, network-islets.js:
 * the "Islands" rendering (`ilots`) of the Network scene: all nodes pinned on the layout of
 * `network-pure.layoutIslets`, the frames of the machines and the humans band, their titles.
 * Owner of the frame objects (`graph.cadres`) and of the pinned state of the nodes.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { $, h } from './core.js';
import { frameView } from './network-frame.js';
import { graph } from './network-graph.js';
import { humKey } from './network-facts.js';
import { layoutIslets, machineOf } from './network-pure.js';
import { mat } from './network-render-kit.js';
import { paletteScene } from './network.js';
import { radiusOf } from './network-sizes.js';
import { sessionWorks } from './network-session-state.js';

// -- the "Islands" rendering ------------------------------------------------
//
// All nodes are pinned (`fx`, `fy`, `fz` = 0) on the layout of `network-pure.layoutIslets`,
// the camera goes frontal and frames. The frames (machines, humans band) are rectangles of
// the scene, their titles labels of the .glabels layer, repositioned at each frame. Leaving
// the rendering gives control back to forces.
export function setIslets(framing) {
  const G = graph.G;
  if (!G || !graph.host) return;
  const { nodes } = G.graphData();
  const idOf = (code) => { const e = graph.byCode && graph.byCode.get(code); return e ? e.node.id : null; };
  const entry = { sessions: [], humains: [], fils: [] };
  for (const n of nodes) {
    if (n.fil) {
      const members = [...(n.fil.sessions || []).map((p) => idOf(p.code)), ...(n.fil.members || []).map(idOf)];
      for (const x of graph.humains || []) {
        if ((x.threads || []).some((p) => p.thread_id === n.fil.id)) members.push(humKey(x));
      }
      entry.fils.push({ id: n.id, r: radiusOf(n), membres: members.filter(Boolean) });
    } else if (n.humain) entry.humains.push({ id: n.id, r: radiusOf(n) });
    else if (n.sess) entry.sessions.push({ id: n.id, r: radiusOf(n), machine: machineOf(n.sess.agent_handle),
      depot: n.sess.repo || null });
  }
  const format = (graph.host.clientWidth || 800) / (graph.host.clientHeight || 500);
  const { positions, cadres: frames } = layoutIslets(entry, format);
  for (const n of nodes) {
    const p = positions.get(n.id);
    if (!p) continue;
    n.x = n.fx = p.x; n.y = n.fy = p.y; n.z = n.fz = 0;
    n.vx = n.vy = n.vz = 0;
  }
  graph.epingles.clear(); graph.mobiles.clear(); // the fixed layout takes precedence
  drawFrames(frames);
  G.d3ReheatSimulation();
  if (framing || !graph.ilots) {
    const cam = G.camera(), ctl = G.controls();
    const dist = cam.position.distanceTo(ctl.target) || 480;
    ctl.target.set(0, 0, 0);
    cam.up.set(0, 1, 0);
    cam.position.set(0, 0, dist);
    cam.lookAt(ctl.target);
    cam.updateMatrixWorld(true);
    frameView(true, 0);
    // Truly frontal: the library repositions the camera itself (a tween in progress and the
    // momentum of controls still tilted it).
    G.cameraPosition({ x: 0, y: 0, z: cam.position.z }, { x: 0, y: 0, z: 0 }, 0);
  }
  graph.ilots = { cadres: frames };
}

export function releaseIslets() {
  for (const n of graph.nodes.values()) { delete n.fx; delete n.fy; delete n.fz; }
  graph.epingles.clear(); graph.mobiles.clear();
  drawFrames([]);
  graph.ilots = null;
  if (graph.G) { graph.G.d3ReheatSimulation(); frameView(true); }
}

/**
 * The island frames: a barely tinted rectangle and its outline, in the scene; the title
 * ("MY-HOST · 2 working out of 18") as label.
 */
function drawFrames(frames) {
  const V = graph.V, scene = graph.G.scene(), P = paletteScene();
  for (const o of graph.cadres || []) {
    scene.remove(o.obj); o.obj.traverse((x) => { if (x.geometry) x.geometry.dispose(); if (x.material) x.material.dispose(); });
    if (o.el) o.el.remove();
  }
  graph.cadres = [];
  for (const c of frames) {
    const grp = new V.THREE.Group();
    const w = c.x1 - c.x0, hh = c.y1 - c.y0;
    const background = new V.THREE.Mesh(new V.THREE.PlaneGeometry(w, hh), mat(V, {
      color: c.type === 'humains' ? P.humain.de : P.gris, opacity: c.type === 'humains' ? 0.07 : 0.05, depthWrite: false }));
    background.position.set((c.x0 + c.x1) / 2, (c.y0 + c.y1) / 2, -2);
    const pts = [[c.x0, c.y0], [c.x1, c.y0], [c.x1, c.y1], [c.x0, c.y1]].map(([x, y]) => new V.THREE.Vector3(x, y, -1));
    const edge = new V.THREE.LineLoop(new V.THREE.BufferGeometry().setFromPoints(pts),
      new V.THREE.LineBasicMaterial({ color: c.type === 'humains' ? P.humain.de : P.gris, transparent: true, opacity: 0.55 }));
    background.raycast = () => {}; edge.raycast = () => {};
    grp.add(background, edge);
    scene.add(grp);
    const el = h('span', { class: 'glabel ilot-titre' });
    graph.labelLayer.appendChild(el);
    graph.cadres.push({ c, obj: grp, el });
  }
  updateTitlesIslets();
}

/** The title text: the machine, its sessions and how many are working. */
export function updateTitlesIslets() {
  for (const o of graph.cadres || []) {
    let text;
    if (o.c.type === 'humains') text = `HUMAINS · ${o.c.n}`;
    else {
      let w = 0;
      for (const v of graph.aviz.values()) {
        if (machineOf(v.n.sess && v.n.sess.agent_handle) === o.c.nom && sessionWorks(v.n.sess)) w += 1;
      }
      text = `${o.c.nom.toUpperCase()} · ${w} au travail sur ${o.c.n}`;
    }
    if (o.el.textContent !== text) o.el.textContent = text;
  }
}

/** At each frame: the title at the top-left corner of its frame. */
export function setTitlesIslets(cam, hPx, wL) {
  if (!graph.cadres || !graph.cadres.length) return;
  const p = new graph.V.THREE.Vector3();
  for (const o of graph.cadres) {
    p.set(o.c.x0, o.c.y1, 0).project(cam);
    const x = ((p.x + 1) / 2) * wL + 12, y = ((1 - p.y) / 2) * (hPx * 2) + 8;
    o.el.style.transform = `translate(${Math.round(x)}px, ${Math.round(y)}px)`;
  }
}
