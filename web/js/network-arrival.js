/*
 * Odea v2 — the user's interface, network-arrival.js:
 * the arrival of new nodes in the Network view: pinning while they settle, bounded speed,
 * following them with the camera, verifying they are in the frame, and the line series kept
 * during a replay. Owner of the arrival sets (`graph.epingles`, `graph.mobiles`,
 * `graph.nouveaux`).
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { $ } from './core.js';
import { arrivalPlan, newIds, outOfFrame } from './network-pure.js';
import { frameView, signalOutsideFrame } from './network-frame.js';
import { graph } from './network-graph.js';
import { replayCut, temperatureSerie } from './network.js';

/**
 * a line carrying its series (expected from the server, per thread-session or thread-human
 * pair) keeps its own heat during replay; without series, or live, it takes that of its
 * thread.
 */
export function linkSerie(o, series, w) {
  o.series = series || null;
  o.__temp = o.series && replayCut() !== null ? temperatureSerie(o.series, w) : null;
}

/**
 * before a discreet rebuild, pins the already placed nodes (except those that must move) and
 * seeds new ones near their neighbors; the simulation places them at bounded speed,
 * `releaseArrival` gives control back to forces on stop. Pins by the user or a filing are
 * neither taken nor returned.
 */
export function setArrival(nodes, links) {
  const { mobiles: movable, positions } = arrivalPlan(
    nodes.map((n) => ({ id: n.id, x: n.x, y: n.y, z: n.z, fil: !!n.fil, depot: n.sess ? (n.sess.repo || null) : null,
      epingle: n.fx !== undefined && n.fx !== null && !graph.epingles.has(n.id) })),
    // a link key is that of `graph.links`: the thread, then the session or human (the
    // source)
    links.map((l) => ({ a: l.source.id, b: l.target.id, cle: `t${l.__tid}|${l.source.id}` })),
    { connus: graph.idsConnus, liensConnus: graph.lkeysConnus, enCours: graph.mobiles });
  for (const id of Array.from(graph.epingles)) if (!graph.nodes.has(id)) graph.epingles.delete(id);
  graph.mobiles = movable;
  for (const n of nodes) {
    const q = positions.get(n.id);
    if (q) { n.x = q.x; n.y = q.y; n.z = q.z; n.vx = n.vy = n.vz = 0; }
    if (movable.has(n.id)) {
      if (graph.epingles.delete(n.id)) { delete n.fx; delete n.fy; delete n.fz; }
    } else if (n.fx === undefined || n.fx === null) {
      if (!Number.isFinite(n.x)) continue;
      n.fx = n.x; n.fy = n.y; n.fz = n.z;
      n.vx = n.vy = n.vz = 0;
      graph.epingles.add(n.id);
    }
  }
}

/**
 * relaxation over, arrival pins fall: a gesture restarting the simulation (dragging a node)
 * finds all forces again.
 */
export function releaseArrival() {
  for (const id of graph.epingles) {
    const n = graph.nodes.get(id);
    if (n) { delete n.fx; delete n.fy; delete n.fz; }
  }
  graph.epingles.clear();
  graph.mobiles.clear();
}


/**
 * Keeps the nodes that appeared since the previous rebuild (not at the first: everything is
 * new at opening), and schedules their check once the simulation has settled.
 */
export function followNew(nodes) {
  const ids = nodes.map((n) => n.id);
  if (graph.idsConnus) {
    for (const id of newIds(graph.idsConnus, ids)) graph.nouveaux.add(id);
  }
  graph.idsConnus = new Set(ids);
  if (graph.nouveaux.size) {
    clearTimeout(graph.nouveauxT1); clearTimeout(graph.nouveauxT2);
    graph.nouveauxT1 = setTimeout(verifyNew, 1500);
    graph.nouveauxT2 = setTimeout(verifyNew, 4800); // after the cooldown (4 s)
  }
}

/**
 * a new node placed out of frame. Camera left by the user: never reframe by force, the
 * "Reframe" pill is highlighted. Automatic camera: reframe. The signal goes off when
 * newcomers are on screen or after a "Reframe".
 */
export function verifyNew() {
  if (!graph.G || !graph.nouveaux.size) { signalOutsideFrame(false); return; }
  const cam = graph.G.camera(), V = graph.V;
  const pts = [];
  for (const id of Array.from(graph.nouveaux)) {
    const n = graph.nodes.get(id);
    if (!n) { graph.nouveaux.delete(id); continue; } // gone since
    if (!Number.isFinite(n.x) || !Number.isFinite(n.y) || !Number.isFinite(n.z)) continue;
    const p = new V.THREE.Vector3(n.x, n.y, n.z).project(cam);
    pts.push({ x: p.x, y: p.y, z: p.z });
  }
  if (!pts.length) { if (!graph.nouveaux.size) signalOutsideFrame(false); return; }
  if (!outOfFrame(pts, 0.03)) { graph.nouveaux.clear(); signalOutsideFrame(false); return; }
  if (!graph.userMoved) { signalOutsideFrame(false); frameView(false, 800); return; } // gently
  signalOutsideFrame(true);
}
