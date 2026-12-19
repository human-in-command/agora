/*
 * Odea v2 — the user's interface, network-g5.js:
 * the "Islands" (G5) layout applied to the Network scene: computes the places of the nodes,
 * pins them, glides them softly to their new place, frames the camera on the crown and sets
 * the height of a session column. Owner of the glide (`graph.glisse`, `graph.g5Memory`).
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { DA } from './network-style.js';
import { G5_CAMERA, GLIDE_STEP_MS, pctOf, repoG5 } from './network-g5-facts.js';
import { GLIDE, columnHead, layoutG5 } from './network-g5-pure.js';
import { REDUCED, replayCut } from './network.js';
import { activeLayers } from './network-links.js';
import { current } from './state.js';
import { dressThread } from './network-viz.js';
import { frameView } from './network-frame.js';
import { graph } from './network-graph.js';
import { rendered } from './network-renders.js';
import { sessionWorks } from './network-session-state.js';
import { updateIslands } from './network-islands.js';
import { usefulZone } from './network-zone.js';

/**
 * Computes the G5 layout of the graph nodes and pins each: a new node is placed there right
 * away, an already placed one slides there (force `g5`, the simulation is restarted if a
 * target moved).
 */
export function setG5() {
  const G = graph.G;
  if (!G || !rendered().g5) return;
  const { nodes } = G.graphData();
  const idOf = (code) => { const e = graph.byCode && graph.byCode.get(code); return e ? e.node.id : null; };
  const written = new Set();
  for (const x of graph.humains || []) for (const p of x.threads || []) written.add(p.thread_id);
  const entry = { sessions: [], fils: [], humains: [] };
  const b2Model = graph.b2Model || null;
  if (b2Model) {
    // what a layer hides takes no room either: the scene tightens, and the view with it
    const layers = activeLayers(graph.dernierOv);
    entry.sharing = { ...b2Model,
      teams: !layers || layers.teams ? b2Model.teams : [],
      organization: !layers || layers.organization ? b2Model.organization : null };
  }
  for (const n of nodes) {
    if (n.fil) {
      n.__humainEcrit = written.has(n.fil.id);
      const members = [...(n.fil.sessions || []).map((p) => idOf(p.code)), ...(n.fil.members || []).map(idOf)];
      // the human takes part (writes there or is a member): the thread goes up to the top
      // floor
      const human = n.__humainEcrit || !!((n.fil.humans || []).length || (n.fil.human_members || []).length);
      const sh = n.fil.sharing || n.fil.partage;
      const teamId = n.fil.team_id ?? (sh && sh.team && sh.team.id) ?? null;
      entry.fils.push({
        id: n.id,
        msgs: n.fil.messages || 0,
        membres: members.filter(Boolean),
        humain: human,
        shared: Boolean(sh || teamId != null),
        teamId,
      });
    } else if (n.humain) {
      const humThreads = [];
      if (n.invite) {
        if (n.humain.thread_id != null) humThreads.push('t:' + n.humain.thread_id);
        for (const p of n.humain.threads || []) {
          if (p && p.thread_id != null) humThreads.push('t:' + p.thread_id);
        }
      } else if (n.teammate) {
        for (const id of n.humain.teamThreadIds || []) {
          if (id != null) humThreads.push('t:' + id);
        }
        for (const p of n.humain.threads || []) {
          if (p && p.thread_id != null) humThreads.push('t:' + p.thread_id);
        }
      }
      entry.humains.push({
        id: n.id,
        invite: Boolean(n.invite),
        teammate: Boolean(n.teammate),
        peerName: n.peerName || n.humain.display_name || n.humain.name || null,
        // guests sit on a ring in the direction of their threads (beyond the teams when shown);
        // teammates pass their thread links so compass orientation can align human-only peers.
        fils: [...new Set(humThreads)],
      });
    }
    else if (n.sess) entry.sessions.push({
      id: n.id, code: n.sess.code || null, relais: n.sess.handoff_codes || [],
      repo: repoG5(n), travaille: sessionWorks(n.sess), pct: pctOf(n.sess),
      isMine: n.sess.is_mine !== false,
      ownerName: n.sess.owner_display_name || null,
      liaisonTeams: (n.sess.liaisons || n.sess.liaison || []).map((t) => t.id),
    });
  }
  // the proportion of the useful zone of the panel (without the bars laid on it): the number
  // of rows follows it
  const wL = (graph.host && graph.host.clientWidth) || 800, earlyH = (graph.host && graph.host.clientHeight) || 500;
  const z = usefulZone(wL, earlyH);
  const format = wL / Math.max(120, earlyH - z.haut - z.bas);
  const inReplay = replayCut() !== null;
  const memory = !inReplay && graph.g5Memory
    && Math.abs((graph.g5Memory.format || format) - format) / format < 0.25 ? graph.g5Memory : null;
  // the clock drives the glides; a replayed slice is always drawn afresh
  const now = Date.now(), glideMs = REDUCED ? 0 : GLIDE.ms;
  const lay = (from, at, tighten = false) => layoutG5(entry, /** @type {any} */ ({ format, elevation: G5_CAMERA.elevation, memoire: from, now: at, glideMs, tighten }));
  const d = lay(memory, inReplay ? undefined : now, !!graph.layersChanged);
  if (!inReplay) graph.g5Memory = d.memoire;
  scheduleGlide(d.gliding);
  // sessions left, or a layer changed: the view goes, in the same time, where the scene goes
  const follow = d.tightens;
  graph.layersChanged = false;
  let moves = false;
  for (const n of nodes) {
    const p = d.sessions.get(n.id) || d.fils.get(n.id) || d.humains.get(n.id);
    if (!p) continue;
    n.__g5 = { x: p.x, y: p.y, z: p.z };
    if (!Number.isFinite(n.fx) || !Number.isFinite(n.fy) || !Number.isFinite(n.fz)) {
      n.x = n.fx = p.x; n.y = n.fy = p.y; n.z = n.fz = p.z;
      n.vx = n.vy = n.vz = 0;
      moves = true;
    } else if (Math.abs(n.fx - p.x) + Math.abs(n.fy - p.y) + Math.abs(n.fz - p.z) > 0.05) moves = true;
  }
  for (const v of graph.tviz.values()) dressThread(v);   // the ring of threads the human writes in
  graph.g5 = d;
  updateIslands();
  // New data already restart the engine; otherwise the restart waits for the library to have
  // set up its simulation (restarting before made the frame fail).
  if (moves && !graph.donneesNeuves) {
    clearTimeout(graph.g5T);
    graph.g5T = setTimeout(() => { if (graph.G) graph.G.d3ReheatSimulation(); }, 30);
  }
  graph.donneesNeuves = false;
  if (follow && graph.framed && !graph.userMoved) {
    if (!d.gliding) frameOn(d, REDUCED ? 0 : 400);
    else frameOn(lay(d.memoire, now + GLIDE.ms), GLIDE.ms);
  }
}

/** Lays out again on its own while something glides. */
function scheduleGlide(gliding) {
  clearTimeout(graph.decayT);
  if (!gliding) return;
  graph.decayT = setTimeout(() => {
    if (!graph.G || !rendered().g5 || current !== 'reseau') return;   // the next view read resumes
    if (graph.dragging) { scheduleGlide(gliding); return; }
    setG5();
  }, GLIDE_STEP_MS);
}

/** Frames the layout `d` in `ms`, where its nodes will be rather than where they are. */
function frameOn(d, ms) {
  const was = graph.g5, places = [];
  for (const n of graph.nodes.values()) {
    const p = d.sessions.get(n.id) || d.fils.get(n.id) || d.humains.get(n.id);
    if (!p) continue;
    places.push([n, n.x, n.y, n.z, n.__g5]);
    n.x = p.x; n.y = p.y; n.z = p.z; n.__g5 = { x: p.x, y: p.y, z: p.z };
  }
  graph.g5 = d;
  frameView(false, ms);
  graph.g5 = was;
  for (const [n, x, y, z, g5] of places) { n.x = x; n.y = y; n.z = z; n.__g5 = g5; }
}

/**
 * When the simulation stops: each G5 node has its exact place (at one frame per second, the
 * slide has not always finished); true if a restart was needed to place it.
 */
export function finishG5() {
  if (!rendered().g5 || !graph.G) return false;
  let remainder = false;
  for (const n of graph.nodes.values()) {
    const c = n.__g5;
    if (!c || !Number.isFinite(n.fx)) continue;
    if (Math.abs(n.fx - c.x) + Math.abs(n.fy - c.y) + Math.abs(n.fz - c.z) > 0.05) {
      n.fx = c.x; n.fy = c.y; n.fz = c.z; remainder = true;
    }
  }
  if (remainder) graph.G.d3ReheatSimulation();
  return remainder;
}

/**
 * The shaft of a session, at each frame: from ground to its head (the node is at the head
 * center).
 */
export function setColumn(v) {
  if (!v.colonne) return;
  const on = !!rendered().g5;
  v.colonne.visible = on; v.aretes.visible = on && (!v.unite || !!/** @type {any} */ (DA).gardeFut);
  if (v.socle) v.socle.visible = on;
  if (v.colArmature) { v.colArmature.base.visible = on; v.colArmature.cap.visible = on; }
  if (v.unite) for (const o of v.unite.objets) if (!on) o.visible = false;
  if (!on) return;
  const head = columnHead(0).ts * 0.42;
  const hc = Math.max(0.5, (Number.isFinite(v.n.y) ? v.n.y : 0) - head);
  v.colonne.position.y = -head; v.colonne.scale.set(1, hc, 1);
  v.aretes.position.y = -head; v.aretes.scale.set(1, hc, 1);
  if (v.socle) { v.socle.visible = on; v.socle.position.y = 0.3 - (Number.isFinite(v.n.y) ? v.n.y : 0); }
  if (v.colArmature) {
    v.colArmature.base.position.y = 0.55 - (Number.isFinite(v.n.y) ? v.n.y : 0);
    v.colArmature.cap.position.y = -head;
  }
  if (v.unite) {
    const R = graph.g5 && graph.g5.regle;
    v.unite.poser(Number.isFinite(v.n.y) ? v.n.y : 0, head, R ? R.socle + R.hmax : hc, performance.now(), !!v.travaille && !REDUCED);
  }
}
