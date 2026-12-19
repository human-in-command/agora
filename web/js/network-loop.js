/*
 * Odea v2 — the user's interface, network-loop.js:
 * the frame loop of the Network scene: at each frame, node minimum sizes on screen, the quick
 * filter, waves, labels projected then placed, islands following the camera, envelopes, beams
 * and electrons. Self-suspended outside the Network view or on a hidden tab (0 Hz at rest),
 * restarted by `resumeScene()`. Owner of `graph.boucle`.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { FADE_MS, melt } from './network-birth.js';
import { HALO_K, REDUCED, colorsHuman } from './network.js';
import { LABEL_K, dressBands } from './network-bands.js';
import { applySieve } from './network-filter-apply.js';
import { backgroundJob, sessionSceneState, sessionSceneWorks } from './network-session-state.js';
import { clearBeams, updateBeams } from './network-beams.js';
import { createSceneLoop, fogDensity } from './network-pure.js';
import { createWaves } from './network-waves.js';
import { current } from './state.js';
import { drawElectrons } from './network-electrons.js';
import { extrasScale, setWaves } from './network-viz.js';
import { followIslands } from './network-follow.js';
import { graph } from './network-graph.js';
import { labelSet, resolveTags, resolveTagsG5, viewTag } from './network-tags.js';
import { linkMaterial, updateGlows } from './network-links.js';
import { presenceHaloOpacity } from './human-presence-pure.js';
import { rendered } from './network-renders.js';
import { setColumn } from './network-g5.js';
import { setTitlesIslets, updateTitlesIslets } from './network-islets.js';
import { updateEnvelopes } from './network-envelopes.js';

  /** Create the loop and start it (called once, at scene start). */
export function startSceneLoop() {
  // Minimum sizes on screen. Bounds apply whatever the zoom: on little data the camera moves
  // closer, on a lot it steps back: a node stays visible (>= 5 px), even at the end of the
  // graph (seen in production: balls of a few pixels). The same loop follows the discreet
  // rotation of threads, the dash scale of closed threads and the distances of dashed lines
  // (Line rendering does not recompute them). Self-suspended loop outside the `/reseau` view
  // or hidden tab (0 Hz at rest), restarted by `resumeScene()`.
  graph.boucle = createSceneLoop({
    planifier: requestAnimationFrame,
    annuler: typeof cancelAnimationFrame === 'function' ? cancelAnimationFrame : null,
    horlogeMs: () => performance.now(),
    doitTourner: () => current === 'reseau' && !document.hidden && !!graph.G,
    pas(t, dt) {
    const cam = graph.G.camera();
    // the mist clears when the camera steps back: zooming out to see everything no longer
    // veils the scene.
    const fog = graph.G.scene().fog;
    if (fog && fog.base) fog.density = fogDensity(fog.base, cam.position.distanceTo(graph.G.controls().target));
    const tanH = Math.tan((cam.fov * Math.PI / 180) / 2);
    const host = graph.host;
    const hPx = (host ? host.clientHeight : 800) / 2;
    const wL = host ? host.clientWidth : 1200;
    const camDir = cam.getWorldDirection(new graph.V.THREE.Vector3());
    const pv = new graph.V.THREE.Vector3();
    const hover = graph.hoverNode ? graph.hoverNode.id : null;
    // labels are first all projected (one pass), then reframed and untangled together: a
    // single label does not know whether it overlaps another before all are placed.
    const pending = [];
    applySieve(t);

    if (!graph.waves) graph.waves = createWaves(graph.V.THREE, graph.G.scene());
    graph.waves.begin();
    for (const v of graph.aviz.values()) {
      pv.set(v.n.x, v.n.y, v.n.z);
      const dN = Math.max(1, pv.distanceTo(cam.position));
      const pxByUnite = hPx / (dN * tanH);
      const kS = Math.max(1, 5 / (v.base * pxByUnite));       // node >= 5 px
      v.sph.scale.setScalar(v.base * kS);
      v.halo.scale.setScalar(v.base * kS * HALO_K);
      extrasScale(v, v.base * kS);
      const headPx = v.base * kS * pxByUnite;   // the head, in px on screen
      dressBands(v, v.base * kS, headPx);   // the bands carry the names, or their color from afar
      const R = rendered();
      v.travaille = sessionSceneWorks(v.n, Date.now());
      v.jobDeFond = backgroundJob(v.n.sess) !== null;
      R.peindreSession(v, sessionSceneState(v.n), t);
      setColumn(v);   // the shaft follows the head
      if (R.anime && !REDUCED) R.anime(v, 'agent', t, dt);
      melt(v, t);
      if (R.g5) setWaves(v, t);
      // names always visible (role and repository, readable); on a long period, the main
      // ones only.
      labelSet(v.n.id, pv, cam, camDir, headPx * LABEL_K, hPx, wL, viewTag(v.n.id, hover), dN, pending);
    }

    graph.waves.end(t);

    // Humans: same minimum scale, ring included; their label "name · human" is permanent
    // (not only on hover): they are few, and it is the answer to "I do not see myself".
    for (const v of graph.hviz.values()) {
      pv.set(v.n.x, v.n.y, v.n.z);
      const dN = Math.max(1, pv.distanceTo(cam.position));
      const pxByUnite = hPx / (dN * tanH);
      const kS = Math.max(1, 5 / (v.base * pxByUnite));
      v.sph.scale.setScalar(v.base * kS);
      v.ring.scale.setScalar(v.base * kS);
      v.halo.scale.setScalar(v.base * kS * HALO_K);
      extrasScale(v, v.base * kS);
      rendered().peindreHumain(v, t);
      // an online teammate wears a soft gold halo (gold = humans)
      if (v.n.teammate && v.halo) {
        const ho = presenceHaloOpacity(v.n.presence, t);
        if (ho > 0 && !v.dim) {
          v.halo.visible = true;
          if (v.halo.material) { v.halo.material.opacity = ho; v.halo.material.color.set(colorsHuman(v.n).de); }
        }
      }
      if (rendered().anime && !REDUCED) rendered().anime(v, 'humain', t, dt);
      melt(v, t);
      // a human's label is never erased: highest priority, like the hovered node; on
      // overlap, the other label gives way.
      labelSet(v.n.id, pv, cam, camDir, v.base * kS * pxByUnite, hPx, wL, true, dN, pending, true);
    }

    // Threads: same scale logic, discreet rotation on themselves (cut in reduced motion);
    // the dashes of a closed thread replay at the diamond scale (distance traveled lives in
    // object space, world scale does not enter).
    for (const v of graph.tviz.values()) {
      pv.set(v.n.x, v.n.y, v.n.z);
      const dN = Math.max(1, pv.distanceTo(cam.position));
      const pxByUnite = hPx / (dN * tanH);
      const kS = Math.max(1, 5 / (v.base * pxByUnite));
      v.faces.scale.setScalar(v.base * kS);
      v.edges.scale.setScalar(v.base * kS);
      extrasScale(v, v.base * kS);
      if (!REDUCED && !rendered().simple && !rendered().epure) v.edges.rotation.y += dt * 0.00022;
      if (rendered().anime && !REDUCED) rendered().anime(v, 'fil', t, dt);
      melt(v, t);
      if (v.clos && v.edges.material.dashSize !== undefined) {
        const s = v.base * kS;
        if (v.tirets === undefined || Math.abs(s - v.tirets) / v.tirets > 0.02) {
          v.tirets = s;
          v.edges.material.dashSize = 2.4 / s;
          v.edges.material.gapSize = 1.6 / s;
        }
      }
      labelSet(v.n.id, pv, cam, camDir, v.base * kS * pxByUnite, hPx, wL, viewTag(v.n.id, hover), dN, pending);
    }

    // once all visible labels are projected, reframe them within the visible frame and erase
    // overlapping ones (the closest to camera wins; the hovered label stays visible).
    updateEnvelopes(cam, camDir, hPx, wL);
    updateGlows();
    if (rendered().g5) resolveTagsG5(pending, wL, hPx * 2, hover, followIslands(cam, hPx, wL));
    else resolveTags(pending, wL, hPx * 2, hover);
    if (graph.ilots) { updateTitlesIslets(); setTitlesIslets(cam, hPx, wL); }   // islands

    // Advanced mode: hot lines beat gently (materials shared by tier: all lines of one heat
    // beat together).
    if (rendered().anime && !REDUCED && graph.linkMats) {
      const k = 0.75 + 0.45 * (0.5 + 0.5 * Math.sin(t / 650));
      for (const m of graph.linkMats.values()) {
        if (m.userData.chaud) m.opacity = Math.min(1, m.userData.base * k);
      }
    }

    // A new line fades in (eight tiers, cached materials).
    for (const l of graph.links.values()) {
      if (l.__fondu === undefined) continue;
      if (l.__ne === undefined) l.__ne = t;
      const f = Math.min(1, Math.round(((t - l.__ne) / FADE_MS) * 8) / 8);
      if (f === l.__fondu) continue;
      l.__fondu = f >= 1 ? undefined : f;
      if (l.__lineObj) l.__lineObj.material = linkMaterial(l);
    }

    // Dashed lines: their Line geometry lives in world coordinates, the library does not
    // recompute the dash distance there.
    for (const l of graph.links.values()) {
      if (l.membre && l.__lineObj && l.__lineObj.computeLineDistances) {
        l.__lineObj.computeLineDistances();
      }
    }

    if (rendered().epure) clearBeams(); else updateBeams(t);
    drawElectrons(cam, hPx, tanH);
    },
  });
  graph.boucle.reveiller();
}
