// typecheck-ceiling: 1
/*
 * Odea v2 — the user's interface, network-update.js:
 * the rebuild of the Network scene at each view read: which filtered period and context apply,
 * the nodes (sessions, threads, humans, guests, teammates) and links of the read, what leaves,
 * what restarts the engine, and the deferred replay after a gesture. Owner of the node and link
 * maps (`graph.nodes`, `graph.links`) and of the rebuild signatures (`graph.decision`).
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { bundle3d, noWebglMessage, webglOk, whenBundle3d } from './network-bundle.js';
import { current } from './state.js';
import { dataClean, renderNetwork, replayCut } from './network.js';
import { redress } from './network-viz.js';
import { frameView } from './network-frame.js';
import { graph } from './network-graph.js';
import { highlight } from './network-pointer.js';
import { sessKey } from './network-facts.js';
import { initGraph } from './network-init.js';
import { pinHuman } from './network-render-switch.js';
import { rendered } from './network-renders.js';
import { resumeElectrons } from './network-electrons.js';
import { sessionTag } from './network-tags.js';
import { setG5 } from './network-g5.js';
import { setIslets } from './network-islets.js';
import { noteContext, readOverview, collectTeammates, scaleAndTags } from './network-update-read.js';
import { syncLabels } from './network-update-labels.js';
import { newBuild, buildSessions, buildThreads, buildHumans, buildMuteHumans } from './network-update-nodes.js';
import { applyReplayVolumes, forgetDeparted, countDegrees, restartEngine } from './network-update-engine.js';

/**
 * the reread activity (every 20 s, activity.js) updates the cards without waiting for the
 * next view read.
 */
addEventListener('odea:activite', () => {
  if (graph.updating) return;
  // who works comes to the front on its island, the plate counts
  if (graph.G && rendered().g5 && current === 'reseau') setG5();
  if (!graph.labels || !graph.sessionsEtiquetees) return;
  for (const s of graph.sessionsEtiquetees) {
    const el = graph.labels.get(sessKey(s));
    if (el) sessionTag(el, s);
  }
});

export { noteOverviewMode } from './network-update-read.js';

/**
 * Rebuild the scene from an overview read: phases in order, each in its own module
 * (read, teammates, labels, nodes and links, engine). Waits for the 3D bundle on first call.
 */
export function updateGraph(rawOv) {
  // The WebGL verdict is only set once; the bundle may still be on its way (loaded at the
  // first opening of the tab). During loading, the scene waits: the panels stay, complete.
  if (graph.ok === null) {
    if (!webglOk() || bundle3d === 'echec') graph.ok = false;
    else if (bundle3d !== 'pret') {
      whenBundle3d(() => {
        if (graph.ok === null) graph.ok = !!window.AgoraVendor3D;
        if (!graph.ok) { noWebglMessage(); return; }
        if (current === 'reseau' && dataClean) renderNetwork();
      });
      return;
    } else graph.ok = true;
  }
  if (!graph.ok) { noWebglMessage(); return; }
  if (!graph.G) { initGraph(replayDeferred); if (!graph.G) return; }

  const C = noteContext(rawOv);
  const { contextChanged, applyReset } = C;
  const R = readOverview(rawOv);
  const M = collectTeammates(R);
  const telling = [...R.humans, ...R.guests, ...M.teammates];
  scaleAndTags(R, telling);
  syncLabels(R, M);

  // Nodes keep their object (hence place); only fields move. One ball per session of the
  // period: color by agent (server slot), size by its messages.
  R.cut = replayCut();
  R.isReplay = R.cut !== null;
  R.b2Model = M.b2Model;
  const B = newBuild();
  buildSessions(R, B);
  buildThreads(R, B);
  buildHumans(R, B, M, telling);
  pinHuman();   // in the "Plain" rendering, the user at the center
  buildMuteHumans(R, B);
  const fadeAgain = applyReplayVolumes(R, B);
  forgetDeparted(B);
  countDegrees(B);
  const d = restartEngine(R, B, C);
  if (applyReset) {
    graph.g5Memory = null;
    graph.ilesSig = null;
    graph.ilesStyle = null;
    clearTimeout(graph.decayT);
  }
  // in "Islands" rendering, the fixed layout follows the period nodes.
  if (rendered().ilots && (d.reconstruire || applyReset || !graph.ilots)) setIslets(applyReset);
  if (rendered().g5) setG5();   // the layout follows data (context, work, threads)
  redress(); // re-evaluates threads, sessions and lines in place (no more G.refresh(): the
               // scene blinked)
  if (contextChanged && !graph.dragging && graph.nodes.size) frameView(true, 400);
  if (fadeAgain) highlight(graph.hlNode); // dims what has not spoken yet
  resumeElectrons(); // those waiting for a new line
}

/**
 * replays the last read once the drag is over, if a rebuild was waiting for it.
 */
function replayDeferred() {
  if (!graph.differe || graph.dragging || !(graph.rawOv || graph.dernierOv) || !graph.G) return;
  if (current !== 'reseau') return; // the next opening of the tab renders everything
  updateGraph(graph.rawOv || graph.dernierOv);
}
