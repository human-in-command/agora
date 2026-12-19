/*
 * Odea v2 — the user's interface, network-force-fields.js:
 * the forces of the Network scene: the ones set on the force graph at start (organization by
 * thread, gap, tree, repository, team, arrival brake, slide toward the layout place) and the
 * strengths that depend on the chosen rendering. Stateless: each force keeps its own nodes.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { AGENT_THREAD, FORCES_PLAIN, HUMAN_THREAD, LINKS, agentThread, humanThread, plainLink, plainLoad } from './network-forces.js';
import { ARRIVAL, arrivalBrake, separateRepos, separationOn, treeLink, treeStrength } from './network-pure.js';
import { FORCE_REPO, FORCE_TEAM, OFF_CENTER_REPO, repoEnvelope, repoGroups, repoReminder } from './network-envelopes.js';
import { graph } from './network-graph.js';
import { radiusOf } from './network-sizes.js';
import { rendered } from './network-renders.js';
import { teamGroups } from './share-pure.js';
import { windowCleanH } from './network.js';

/**
 * The graph forces according to the rendering. Advanced, Simple, Islands: threads -150,
 * sessions -50, links of 40. Plain (starting from the mockup; a gravitational model, the
 * user as the sun): tree stems (parent <-> child, `network-pure.treeLink`) are strong springs
 * (`FORCES_PLAIN.tige`), with the lengths of `plainLink`; a link outside the tree keeps the
 * d3 spring (1 / the smallest degree). Strong repulsion acts between sisters, the
 * grandparent repels its grandchild (force `arbre`, `network-pure.treeStrength`); between all, a
 * share of repulsion by mass (`plainLoad`), at bounded range, with a gap of 20 between two
 * nodes (force `ecart`). Without pull to the repository center, the scene in volume; the
 * user at the center. Reapplied at each rendering change (d3 forces keep their computed
 * values: they are given again to recompute them).
 */
export function adjustForces(G) {
  G.d3Force('charge').strength((n) => (rendered().epure ? plainLoad(n) : (n.fil ? -150 : -50)))
    .distanceMax(rendered().epure ? FORCES_PLAIN.portee : Infinity);
  G.d3Force('link').distance((l) => (rendered().epure
    ? (plainLink(l) + radiusOf(l.source) + radiusOf(l.target)) * LINKS * (agentThread(l) ? AGENT_THREAD : humanThread(l) ? HUMAN_THREAD : 1) : 40))
    .strength((l) => (rendered().epure && treeLink(graph.hier, l) ? FORCES_PLAIN.tige
      : 1 / Math.max(1, Math.min(l.source.__deg || 1, l.target.__deg || 1))));
}

/**
 * @typedef {((alpha?: number) => void) & { initialize?: (nodes: any[]) => void, nodes?: any[] }} D3Force
 * @typedef {D3Force & { t?: number }} D3TimedForce
 */

/** Set the forces of the force graph `G` (called once, at scene start). */
export function installForces(G) {
  // Organization by thread: threads are the anchors: charge -150 against -50 for sessions,
  // short links (40) pulling each thread to the center of its participants; a radial force
  // attracts active threads to the center, leaves paused ones halfway and pushes off ones to
  // the edge. Sessions follow their links: a very connected session places itself between
  // its threads.
  // Repulsions are softened (threads -150, sessions -50; before -400/-60): the
  // thread/session gap goes from 6.7x to 3x, the scene tightens without piling up.
  adjustForces(G);
  G.cooldownTime(4000);
  // A d3 force is a function with `initialize`: no need for the d3 handle to set one.
  const organize = /** @type {D3Force} */ ((alpha) => {
    for (const n of organize.nodes || []) {
      if (!Number.isFinite(n.x)) continue; // not placed yet: the force waits
      if (rendered().epure) {   // the mockup: centering x 0.03, y 0.075 (an ellipse)
        n.vx -= n.x * 0.03 * alpha;
        n.vy -= n.y * 0.075 * alpha;
        // 3D right from arrival, as Advanced was: the same recipe, centered in z as in x: a
        // volume
        n.vz -= n.z * 0.03 * alpha;
        // An isolated session (without a thread over the period) has no link to hold it:
        // repulsion threw it far away, its repository circle covered the scene and framing
        // stepped back accordingly. The one that has a repository where other sessions have
        // threads is brought back near it by the `depot` force (`__ancree`).
        if (!n.fil && !n.humain && !n.__deg && !n.__ancree) {
          n.vx -= n.x * 0.15 * alpha; n.vy -= n.y * 0.15 * alpha; n.vz -= n.z * 0.15 * alpha;
        }
        continue;
      }
      if (n.fil) {
        if (n.fx === undefined) { // placed by hand: the force no longer touches it
          const target = n.__rCible || 0;
          const d = Math.hypot(n.x, n.y, n.z) || 1;
          // bounded acceleration: without a cap, a node gone far resonates with the charge
          // and ejects further (seen in acceptance: framing then included a lost node, the
          // scene held in a spot).
          const err = Math.min(Math.abs(d - target), 30) * Math.sign(d - target) * 0.06 * alpha;
          n.vx -= (n.x / d) * err;
          n.vy -= (n.y / d) * err;
          n.vz -= (n.z / d) * err;
        }
      } else if (!n.__deg) {
        // Isolated (alive but mute, without a thread of the period): toward the center, more
        // firmly (at 0.06 it stayed at a distance from the active group, a large empty space
        // without visible link formed between them before the first reframing): enough to
        // keep it near the group, not enough to merge it in.
        n.vx -= n.x * 0.22 * alpha;
        n.vy -= n.y * 0.22 * alpha;
      }
      // General pull to the origin, very gentle: it bounds the graph as a whole (no node
      // goes far), differentiation by state remains carried by the thread radial force.
      n.vx -= n.x * 0.012 * alpha;
      n.vy -= n.y * 0.012 * alpha;
      // Flatten depth, gently: the panel is wider than tall, a thick ellipse reads better
      // there than a ball; the slow rotation keeps the relief visible.
      n.vz -= n.z * 0.10 * alpha;
    }
  });
  organize.initialize = (nodes) => { organize.nodes = nodes; };
  G.d3Force('organiser', organize);
  // ("Plain" rendering): two nodes do not overlap: a gap of 20 more than their radii, on
  // both sides (34 before). No effect in other renderings.
  const gap = /** @type {D3Force} */ (() => {
    if (!rendered().epure) return;
    const ns = gap.nodes || [];
    for (let i = 0; i < ns.length; i++) {
      const a = ns[i]; if (!Number.isFinite(a.x)) continue;
      for (let j = i + 1; j < ns.length; j++) {
        const b = ns[j]; if (!Number.isFinite(b.x)) continue;
        let dx = b.x - a.x, dy = b.y - a.y, dz = b.z - a.z;
        const d = Math.hypot(dx, dy, dz) || 0.01;
        const mini = radiusOf(a) + radiusOf(b) + 40;
        if (d >= mini) continue;
        const k = ((mini - d) / d) * 0.25;
        dx *= k; dy *= k; dz *= k;
        a.vx -= dx; a.vy -= dy; a.vz -= dz; b.vx += dx; b.vy += dy; b.vz += dz;
      }
    }
  });
  gap.initialize = (nodes) => { gap.nodes = nodes; };
  G.d3Force('ecart', gap);
  // the tree: sisters spread as a fan, the grandparent pushes the branch outward
  // (`network-pure.treeStrength`). Plain only.
  const treePushed = treeStrength(() => graph.hier);
  const tree = (alpha) => { if (rendered().epure) treePushed(alpha); };
  tree.initialize = (nodes) => treePushed.initialize(nodes);
  G.d3Force('arbre', tree);
  // a light force brings the sessions of one repository toward their common center: enough
  // for the envelope to read, not enough to freeze the layout (thread links remain masters).
  const repo = /** @type {D3Force} */ ((alpha) => {
    const gs = [...repoGroups(repo.nodes || []).values()];
    for (const g of gs) {
      if (rendered().epure) repoReminder(g, alpha);
      else {
        const dist = g.noeuds.map(n => Math.hypot(n.x - g.cx, n.y - g.cy, n.z - g.cz)).sort((x, y) => x - y);
        const median = dist[Math.floor(dist.length / 2)] || 1;
        for (const n of g.noeuds) {
          const d = Math.hypot(n.x - g.cx, n.y - g.cy, n.z - g.cz);
          const k = FORCE_REPO * alpha * (d > median * OFF_CENTER_REPO ? 3 : 1);
          n.vx += (g.cx - n.x) * k;
          n.vy += (g.cy - n.y) * k;
          n.vz += (g.cz - n.z) * k;
        }
      }
      g.env = repoEnvelope(g);
    }
    // Envelopes read separately: two overlapping repositories move apart (each group steps
    // back along the axis of centers). Unbounded, this push made 30 days and "since forever"
    // diverge (18 repositories, nodes at 10^8); it is capped (`network-pure.separateRepos`)
    // and cut beyond 8 repositories or from 7 days, where cohesion alone keeps repositories
    // readable.
    if (!separationOn(gs.length, windowCleanH)) return;
    // The displayed circle, pushed apart in the screen plane (circles face the camera: a gap
    // in depth does not separate them to the eye).
    const view = graph.G ? graph.G.camera().getWorldDirection(new graph.V.THREE.Vector3()) : null;
    // The push goes to linked sessions: an isolated one (`__ancree`) follows through its
    // pull; pushed alone, it left and the circle swelled.
    separateRepos(gs.map((g) => ({ ...g.env, noeuds: g.noeuds.filter((n) => !n.__ancree) })), alpha, view);
  });
  repo.initialize = (nodes) => { repo.nodes = nodes; };
  G.d3Force('depot', repo);
  // the liaison and the shared threads of its team come closer, gently: the team ring reads
  // without freezing the scene.
  const team = /** @type {D3Force} */ ((alpha) => {
    for (const g of teamGroups(team.nodes || []).values()) {
      if (g.noeuds.length < 2) continue;
      for (const n of g.noeuds) {
        n.vx += (g.cx - n.x) * FORCE_TEAM * alpha;
        n.vy += (g.cy - n.y) * FORCE_TEAM * alpha;
        n.vz += (g.cz - n.z) * FORCE_TEAM * alpha;
      }
    }
  });
  team.initialize = (nodes) => { team.nodes = nodes; };
  G.d3Force('equipe', team);
  // what settles after an arrival goes at bounded speed: set last, this force applies after
  // the others, before friction.
  const arrival = /** @type {D3Force} */ (() => {
    if (!graph.mobiles.size) return;
    for (const n of arrival.nodes || []) {
      if (!graph.mobiles.has(n.id)) continue;
      const k = arrivalBrake(n.vx || 0, n.vy || 0, n.vz || 0, ARRIVAL.vitesseMax);
      if (k < 1) { n.vx *= k; n.vy *= k; n.vz *= k; }
    }
  });
  arrival.initialize = (nodes) => { arrival.nodes = nodes; };
  G.d3Force('arrivee', arrival);
  // each node slides toward its layout place, by the clock (about half a second, whatever
  // the frame rate); `finishG5` places it exactly on stop.
  const g5 = /** @type {D3TimedForce} */ (() => {
    if (!rendered().g5) return;
    const t = performance.now(), dt = Math.min(250, Math.max(0, t - (g5.t || t)));
    g5.t = t;
    const k = 1 - Math.exp(-dt / 180);
    for (const n of g5.nodes || []) {
      const c = n.__g5;
      if (!c || !Number.isFinite(n.fx)) continue;
      n.fx += (c.x - n.fx) * k; n.fy += (c.y - n.fy) * k; n.fz += (c.z - n.fz) * k;
    }
  });
  g5.initialize = (nodes) => { g5.nodes = nodes; g5.t = performance.now(); };
  G.d3Force('g5', g5);
}
