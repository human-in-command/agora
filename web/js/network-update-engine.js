/*
 * Odea v2 — the user's interface, network-update-engine.js:
 * the end of a Network scene rebuild: replay volumes, what left, the degree of each node, and
 * the decision to restart the engine (graph data, arrival, opening framing).
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { decide, sceneHierarchy, volumeUpTo } from './network-pure.js';
import { followNew, setArrival } from './network-arrival.js';
import { frameView } from './network-frame.js';
import { graph } from './network-graph.js';
import { highlight } from './network-pointer.js';
import { radiusOf } from './network-sizes.js';
import { rendered } from './network-renders.js';

/** During a replay each line and thread take their volume up to the slice; returns `fadeAgain`. */
export function applyReplayVolumes(R, B) {
  const { cut } = R;
  const { nodes, links } = B;
  // during a replay, each line carrying its series, session or human, and each thread take
  // their volume up to the chosen slice; what has not spoken over the period dims. Session
  // states (listening, busy) stay those of now.
  const byNode = new Map();
  for (const l of links) {
    l.__vol = null; l.__absent = false;
    if (cut === null || l.membre || !l.series) continue;
    l.__vol = volumeUpTo(l.series, cut);
    l.__absent = l.__vol === 0;
    byNode.set(l.source.id, (byNode.get(l.source.id) || 0) + l.__vol);
  }
  let absents = 0;
  for (const n of nodes) {
    n.__vol = null; n.__absent = false;
    if (cut !== null && n.fil && n.fil.series) n.__vol = volumeUpTo(n.fil.series, cut);
    else if (cut !== null && byNode.has(n.id)) n.__vol = byNode.get(n.id);
    n.__absent = n.__vol === 0;
    if (n.__absent) absents += 1;
    const v = graph.aviz.get(n.id) || graph.hviz.get(n.id) || graph.tviz.get(n.id);
    if (v) v.base = radiusOf(n);
  }
  const fadeAgain = absents > 0 || graph.absents > 0;
  graph.absents = absents;
  return fadeAgain;
}

/** The departed: nodes, links, labels. */
export function forgetDeparted(B) {
  const { nodes, lkeys } = B;
  // The departed: nodes, links, labels. Cleanup stays symmetric.
  const seenOnes = new Set(nodes.map((n) => n.id));
  for (const key of Array.from(graph.nodes.keys())) if (!seenOnes.has(key)) graph.nodes.delete(key);
  if (graph.hlNode && !graph.nodes.has(graph.hlNode.id)) highlight(null);
  for (const lkey of Array.from(graph.links.keys())) if (!lkeys.has(lkey)) graph.links.delete(lkey);
  for (const key of Array.from(graph.tviz.keys())) if (!seenOnes.has(key)) graph.tviz.delete(key);
  for (const key of Array.from(graph.aviz.keys())) if (!seenOnes.has(key)) graph.aviz.delete(key);
  for (const key of Array.from(graph.hviz.keys())) if (!seenOnes.has(key)) graph.hviz.delete(key);
}

/** The degree of each node (its links). */
export function countDegrees(B) {
  const { links } = B;
  // The degree of each node (its links): a session of no thread of the period is isolated:
  // the pull force keeps it near the graph, otherwise it stretches framing and shrinks
  // everything (seen in production).
  for (const n of graph.nodes.values()) n.__deg = 0;
  for (const l of links) {
    l.source.__deg = (l.source.__deg || 0) + 1;
    l.target.__deg = (l.target.__deg || 0) + 1;
  }
}

/** Restart the engine if the topology changed; returns the decision `d`. */
export function restartEngine(R, B, C) {
  const { ov } = R;
  const { nodes, links, sig, lkeys } = B;
  const { contextChanged, resetLayout } = C;
  // The engine only restarts if topology changed (sessions, threads, participations):
  // volumes, colors and labels update without touching positions: a refresh without a new
  // node shakes nothing, the graph stays exactly there (production: it used to leave).
  const fingerprint = sig.sort().join('|');
  const nodesSig = nodes.map((n) => n.id).sort().join('|');
  // A drag gesture in progress: the rebuild is deferred (objects recreated mid-gesture would
  // break its completion in the library); the gesture end replays it, without having
  // consumed the node signature or period change.
  const d = decide(graph.decision, { signature: fingerprint, nodesSig, glissement: !!graph.dragging,
    framed: graph.framed, periodChanged: resetLayout });
  graph.decision = d.etat;
  graph.differe = !d.reconstruire && !!graph.dragging && (fingerprint !== graph.sig || contextChanged);
  graph.dernierOv = ov;
  if (d.reconstruire) {
    graph.sig = fingerprint;
    // outside opening, period change and Islands, an arrival or departure only moves what
    // must move (`setArrival`).
    const discreet = !d.periode && graph.framed && !!graph.idsConnus && !rendered().ilots && !rendered().g5;
    if (discreet) setArrival(nodes, links);
    graph.lkeysConnus = new Set(lkeys);
    followNew(nodes);
    graph.hier = sceneHierarchy(nodes, links);   // tree weights, before forces
    graph.G.graphData({ nodes, links });
    graph.donneesNeuves = true;   // the engine restarts by itself (`setG5`)
    // Opening framing, only once: when the simulation (4 s cooldown) has finished spreading
    // the graph. Then nothing automatic outside period change: a newcomer out of frame
    // reframes alone (`verifyNew`), not at each arrival.
    clearTimeout(graph.fitT);
    if (!graph.framed) {
      graph.fitT = setTimeout(() => {
        if (graph.framed) return;
        frameView();
        graph.cadrageProvisoire = true; // redone when the simulation stops
      }, 3200);
    }
    if (d.recadrer && !discreet && !contextChanged) frameView(false, 400);
  }
  return d;
}
