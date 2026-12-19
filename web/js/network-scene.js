/*
 * Odea v2 — the user's interface, network-scene.js:
 * the 3D scene of the Network view: bundle loading, graph, renderings, 1:1 thread by double
 * click, tooltips.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { $, appendAll, clear, h } from './core.js';
import { current } from './state.js';
import { sceneWindow, threadLiveliness, dataClean, windowCleanH, renderNetwork, temperature, replayCut } from './network.js';
import { markGraph } from './activity.js';
import { collectB2SharingModel, nodeVisibleUnderLayers } from './share-pure.js';
import { decide, volumeUpTo, sizeScale, permanentTags, armedWakeup, drawnThreadSessions, drawnHumanThreads, sceneHierarchy, longPeriod } from './network-pure.js';
import { humanPresenceLine, humanThreadIdsByUser } from './human-presence-pure.js';
import { graph } from './network-graph.js';
import { rendered } from './network-renders.js';
import { humKey, sessKey } from './network-facts.js';
import { updateCaption } from './network-caption.js';
import { guestTag, humLabel, threadTag } from './network-names.js';
import { sessionSceneColor } from './network-session-state.js';
import { nodeRadius, radiusHuman, radiusOf, threadRadius } from './network-sizes.js';
import { activeLayers } from './network-links.js';
import { resumeElectrons } from './network-electrons.js';
import { sessionTag } from './network-tags.js';
import { dressThread, redress } from './network-viz.js';
import { frameView } from './network-frame.js';
import { followNew, linkSerie, setArrival } from './network-arrival.js';
import { setG5 } from './network-g5.js';
import { setIslets } from './network-islets.js';
import { highlight } from './network-pointer.js';
import { bundle3d, noWebglMessage, resumeScene, webglOk, whenBundle3d } from './network-bundle.js';
import { pinHuman } from './network-render-switch.js';
import { initGraph } from './network-init.js';
export { networkActivity } from './network-electrons.js';   // read by app.js, which loads the scene lazily
export { loadBundle3d, pauseScene, resumeScene } from './network-bundle.js';   // read by app.js, which loads the scene lazily
export { closeDialogOneForOne } from './network-one-to-one.js';   // read by app.js, which loads the scene lazily
export { graph };

// -- the 3D graph ------------------------------------------------------------------
//
// three.js arrives through `window.AgoraVendor3D` (bundle served by the instance, loaded
// before this script). Nodes and links keep their object from one refresh to the next: their
// place is not recomputed from zero, the scene does not rebuild. The scene is organized by
// thread: threads are the anchors (charge -150; short links), a radial force attracts active
// ones to the center and pushes off ones to the edge; sessions group around the threads
// where they speak, a very connected session places itself between several threads.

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

// The Work / Personal mode each overview read was filtered under: the scene resets its
// layout when a read of another mode arrives, not when the selector moves (a replay of the
// previous read in between must not consume the change).
const overviewModes = new WeakMap();

/** Notes the mode `ov` was read under (network.js, at each overview read). */
export function noteOverviewMode(ov, mode) {
  if (ov && typeof ov === 'object') overviewModes.set(ov, mode);
}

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

  // Did the period or the Work / Personal context filter change since the last rendering?
  // On a filter switch, filtered-out islands must vanish at once (no fading ghost)
  // and the crown must tighten and reframe around what remains.
  const ctxMode = overviewModes.has(rawOv) ? overviewModes.get(rawOv) : graph.contextMode;
  const periodChanged = graph.periodH !== undefined && graph.periodH !== windowCleanH;
  const contextChanged = graph.contextMode !== undefined && graph.contextMode !== ctxMode;
  graph.periodH = windowCleanH;
  if (!graph.dragging) graph.contextMode = ctxMode;
  const shownLayers = JSON.stringify(activeLayers(rawOv));
  if (graph.shownLayers !== undefined && graph.shownLayers !== shownLayers) graph.layersChanged = true;
  graph.shownLayers = shownLayers;
  const resetLayout = periodChanged || contextChanged;
  const applyReset = resetLayout && !graph.dragging;
  if (applyReset) {
    for (const n of graph.nodes.values()) {
      delete n.fx; delete n.fy; delete n.fz;
    }
    graph.epingles.clear(); graph.mobiles.clear();
  }

  // The read for deferred drag replays (the Work / Personal filter applies on the server).
  graph.rawOv = rawOv;
  const ov = rawOv;
  // on 7 days and more, the scene draws the reduced period: a "N ended" ball per repository,
  // limited threads; 3 h and 24 h, the period as is (`network-pure.shrinkWindow`).
  const w = sceneWindow(ov.window);
  const layers = activeLayers(ov);
  const sessions = ((w && w.sessions) || []).filter((s) => !layers || nodeVisibleUnderLayers({ sess: s }, layers));
  const threadList = ((w && w.threads) || []).filter((t) => !layers || nodeVisibleUnderLayers({ fil: t }, layers));
  graph.sceneThreads = threadList;
  const humans = (w && w.humans) || [];
  // the user's humans, to name the 1:1 thread.
  graph.humains = humans;
  // code gateway guests: nodes at the level of humans (same shape, same place), amber;
  // outside `graph.humains` (neither the user at the center, nor "the human writes here").
  const guests = ((w && w.guests) || []).map((x) => ({ ...x, invite: true }));
  graph.invites = guests;

  // Teammates and standalone cross-team peers from active sharing.
  const b2Model = layers ? collectB2SharingModel(ov, sessions, threadList) : null;
  graph.b2Model = b2Model;
  const teammates = [];
  const teammateTeamsByHandle = new Map();
  const teammateThreadsByHandle = new Map();
  const teammateHasMachineByHandle = new Map();
  const teammatePeerNameByHandle = new Map();
  const teammatePresenceByHandle = new Map();
  const teammateLastMessageByHandle = new Map();
  // Threads each human joined or wrote in, by user id: links a teammate to their shared threads
  // even when they run no agent of their own.
  const humanThreadsByUser = humanThreadIdsByUser(threadList);
  if (b2Model && layers) {
    const humanByName = new Map();
    const firstToken = (raw) => String(raw || '').trim().toLowerCase().split(/[\s@]+/)[0] || '';
    for (const h of humans) {
      if (h.is_me) continue;
      if (h.handle) humanByName.set(String(h.handle).toLowerCase(), h);
      if (h.name) humanByName.set(String(h.name).toLowerCase(), h);
      if (h.display_name) humanByName.set(String(h.display_name).toLowerCase(), h);
      const tok = firstToken(h.name || h.handle);
      if (tok && !humanByName.has(tok)) humanByName.set(tok, h);
    }
    const teamRefById = new Map();
    for (const team of ov.teams || []) {
      if (team) teamRefById.set(team.id, { id: team.id, name: team.name, organization: team.organization_name });
    }
    for (const peer of b2Model.peers) {
      if (!layers.teams && !peer.standalone) continue;
      const existing = humanByName.get(String(peer.handle || '').toLowerCase())
        || humanByName.get(String(peer.name || '').toLowerCase())
        || humanByName.get(firstToken(peer.name));
      const teamRefs = peer.teamIds.map((id) => teamRefById.get(id)).filter(Boolean);
      const peerThreadIds = peer.userId != null && humanThreadsByUser.has(peer.userId)
        ? [...humanThreadsByUser.get(peer.userId)] : [];
      if (existing) {
        teammatePresenceByHandle.set(existing.handle, peer.presence || null);
        teammateLastMessageByHandle.set(existing.handle, {
          at: peer.lastMessageAt || null,
          sinceS: peer.lastMessageSinceS ?? null,
        });
        if (peerThreadIds.length) teammateThreadsByHandle.set(existing.handle, new Set(peerThreadIds));
        existing.teamThreadIds = [...new Set([...(existing.teamThreadIds || []), ...peerThreadIds])];
        teammateTeamsByHandle.set(existing.handle, teamRefs);
        teammateHasMachineByHandle.set(existing.handle, peer.hasMachine);
        teammatePeerNameByHandle.set(existing.handle, peer.name);
        continue;
      }
      teammates.push({
        handle: peer.handle,
        name: peer.name,
        display_name: peer.name,
        has_machine: peer.hasMachine,
        teammate: true,
        standalone: peer.standalone,
        teams: teamRefs,
        presence: peer.presence || null,
        last_message_at: peer.lastMessageAt || null,
        last_message_since_s: peer.lastMessageSinceS ?? null,
        user_id: peer.userId,
        teamThreadIds: peerThreadIds,
        messages: 0,
        threads: [],
      });
    }
  }
  const telling = [...humans, ...guests, ...teammates];

  // The common size scale: nmax = the largest volume of the period, sessions and threads
  // together: the same scale whatever the period. The human no longer counts (over 7 days
  // they set the scale and crushed everything), nor does an aggregated ball; their size is
  // capped there. State thresholds follow.
  graph.thr = (w && w.thresholds) || {};
  for (const t of threadList) { t.__temp = temperature(t, w); t.__viv = threadLiveliness(t, w); }
  graph.nmax = sizeScale({ sessions, threads: threadList });
  graph.longue = longPeriod(w);
  // on a long period, permanent labels for humans, what lives and the 25 largest; others on
  // hover.
  graph.permanentes = rendered().epure ? new Set([
    ...sessions.map((x) => sessKey(x)),
    ...telling.map((x) => humKey(x)),
    // every drawn thread (open) carries its name, not only those speaking now.
    ...threadList.map((t) => 't:' + t.id),
  ]) : graph.longue ? permanentTags([
    ...sessions.map((s) => ({ id: sessKey(s), vivant: s.state !== 'ended', poids: s.messages || 0 })),
    ...threadList.map((t) => ({ id: 't:' + t.id, vivant: (t.recent || 0) > 0 || !!armedWakeup(t),
      poids: t.messages || 0 })),
    ...telling.map((x) => ({ id: humKey(x), humain: true })),
  ]) : null;
  updateCaption(sessions, ov);

  // Labels follow (one per entity, for hover): departed ones go. The text is realigned at
  // each refresh.
  if (graph.labelLayer) {
    const seenOnes = new Set();
    const ensure = (key, text, thread) => {
      seenOnes.add(key);
      let el = graph.labels.get(key);
      if (!el) {
        // the transition softens hiding/showing on overlap (resolveTags, without
        // touching odea.css); the ellipsis cuts a title too long for the frame (max-width
        // set each frame by resolveTags according to real width).
        el = h('span', { class: `glabel ${thread} entree`,   // fade in (odea.css)
          style: 'transition: opacity .12s; overflow: hidden; text-overflow: ellipsis' });
        graph.labelLayer.appendChild(el);
        graph.labels.set(key, el);
      }
      if (text !== null && el.textContent !== text) el.textContent = text;
    };
    // the label of a session carries its state (dot) and, if it measures context, its
    // percentage: what reads without hover, hence also with a finger. Rebuilt only if one of
    // the three changes.
    for (const s of sessions) {
      const key = sessKey(s);
      ensure(key, null, 'agent');
      const el = graph.labels.get(key);
      if (s.session_id != null) el.dataset.s = String(s.session_id);
      sessionTag(el, s);
    }
    graph.sessionsEtiquetees = sessions;
    for (const x of humans) {
      const peerName = teammatePeerNameByHandle.get(x.handle);
      if (peerName) ensure(humKey(x), peerName, 'humain teammate');
      else ensure(humKey(x), humLabel(x), 'humain');
    }
    // "Jean · INVITÉ", amber (odea.css, `.glabel.humain.invite`)
    for (const x of guests) {
      ensure(humKey(x), null, 'humain invite');
      guestTag(graph.labels.get(humKey(x)), x);
    }
    for (const x of teammates) {
      const k = humKey(x);
      ensure(k, null, 'humain teammate');
      const el = graph.labels.get(k);
      const presLine = humanPresenceLine(x.presence);
      const subText = presLine ? presLine.texte : '';
      const tagSig = `${x.display_name || x.name}|${subText}`;
      if (el && el.dataset.tmSig !== tagSig) {
        el.dataset.tmSig = tagSig;
        appendAll(clear(el), [
          h('span', { class: 'gl-tm-name', text: x.display_name || x.name }),
          subText ? h('span', { class: 'gl-tm-sub', text: subText }) : null,
        ]);
      }
    }
    for (const t of threadList) {
      ensure('t:' + t.id, null, 'fil');
      threadTag(graph.labels.get('t:' + t.id), t);
    }
    for (const [key, el] of graph.labels) {
      if (!seenOnes.has(key)) { el.remove(); graph.labels.delete(key); }
    }
    graph.updating = true;
    try { markGraph(); } finally { graph.updating = false; }
  }

  // Nodes keep their object (hence place); only fields move. One ball per session of the
  // period: color by agent (server slot), size by its messages.
  const cut = replayCut();
  const isReplay = cut !== null;
  const openSharedCodes = new Set();
  if (b2Model) {
    for (const t of threadList) {
      if (t.state !== 'open') continue;
      const sh = t.sharing || t.partage;
      const teamId = t.team_id ?? (sh && sh.team && sh.team.id) ?? null;
      if (!sh && teamId == null) continue;
      for (const p of drawnThreadSessions(t, isReplay)) if (p && p.code) openSharedCodes.add(p.code);
      for (const code of t.members || []) if (code) openSharedCodes.add(code);
    }
  }
  const nodes = [], links = [], sig = [];
  const nodeOfCode = new Map();   // code -> ball (thread links)
  graph.byCode = new Map();
  graph.byHum = new Map();
  for (const s of sessions) {
    const key = sessKey(s);
    sig.push(key);
    let n = graph.nodes.get(key);
    if (!n) { n = { id: key }; graph.nodes.set(key, n); }
    n.sess = s;
    n.fil = null;
    n.msgs = s.messages;
    n.__inOpenSharedThread = openSharedCodes.has(s.code);
    nodes.push(n);
    nodeOfCode.set(s.code, n);
    graph.byCode.set(s.code, { s, node: n });
    // the folded sessions of the chain lead to the same node (their late messages and
    // deliveries leave from it).
    for (const c of s.handoff_codes || []) graph.byCode.set(c, { s, node: n });
    const v = graph.aviz.get(key);
    if (v) { // attest right away, even if the library does not redraw
      v.base = nodeRadius(n);
      v.sph.scale.setScalar(v.base);
      // The agent color, repainted by `peindreSession` according to state (grey if
      // unreachable): forget the already painted state.
      v.sph.userData.col = sessionSceneColor(s);
      v.etatPeint = null;
    }
  }

  // Threads that spoke over the period: a diamond linked to each session that wrote there,
  // and dotted to its mute members (the user's point: a guest is part of the discussion even
  // without having written).
  const lkeys = new Set();
  for (const t of threadList) {
    const key = 't:' + t.id;
    sig.push(key);
    let n = graph.nodes.get(key);
    if (!n) { n = { id: key }; graph.nodes.set(key, n); }
    n.fil = t;
    n.sess = null;
    nodes.push(n);
    const tv = graph.tviz.get(key);
    if (tv) { tv.base = threadRadius(n); dressThread(tv); }
    for (const p of drawnThreadSessions(t, isReplay)) {
      const A = nodeOfCode.get(p.code);
      if (!A) continue;
      const lkey = `t${t.id}|${A.id}`;
      lkeys.add(lkey);
      sig.push(lkey);
      let o = graph.links.get(lkey);
      if (!o) { o = { __fondu: 0 }; graph.links.set(lkey, o); }   // fades in
      o.source = A;
      o.target = n;
      o.__tid = t.id;
      o.__code = p.code;
      o.msgs = p.messages;
      o.recents = p.recent || 0;
      o.membre = false;
      linkSerie(o, p.series, w);
      links.push(o);
    }
    // Mute members: invited, not yet written in the period; linked dotted, without volume.
    for (const code of t.members || []) {
      const A = nodeOfCode.get(code);
      if (!A) continue;
      const lkey = `t${t.id}|${A.id}`;
      if (lkeys.has(lkey)) continue;
      lkeys.add(lkey);
      sig.push(lkey);
      let o = graph.links.get(lkey);
      if (!o) { o = { __fondu: 0 }; graph.links.set(lkey, o); }   // fades in
      Object.assign(o, { source: A, target: n, __tid: t.id, __code: code, msgs: 0, recents: 0,
        membre: true, series: null, __temp: null });
      links.push(o);
    }
  }

  // the series of a human in a thread, if the server gives it
  // (`threads[].humans[].series`).
  const humanSerie = new Map();
  for (const t of threadList) {
    for (const p of t.humans || []) if (p.series) humanSerie.set(`${t.id}|${p.handle}`, p.series);
  }

  // Humans: full nodes, linked to the threads they wrote in over the period: same link
  // language as a session (membership), without code or repository. Always there, even mute:
  // the answer to "I do not see myself"; a mute session can leave, a human cannot. Their
  // messages send an electron toward the thread, like those of a session.
  for (const x of telling) {
    const key = humKey(x);
    sig.push(key);
    let n = graph.nodes.get(key);
    if (!n) { n = { id: key }; graph.nodes.set(key, n); }
    n.humain = x;
    n.invite = !!x.invite;   // guests
    n.teammate = Boolean(x.teammate || teammateTeamsByHandle.has(x.handle));
    n.peerName = teammatePeerNameByHandle.get(x.handle) || x.display_name || x.name || null;
    n.teams = x.teams || teammateTeamsByHandle.get(x.handle) || null;
    n.presence = x.presence || teammatePresenceByHandle.get(x.handle) || null;
    const tmLast = teammateLastMessageByHandle.get(x.handle);
    n.last_message_at = x.last_message_at ?? (tmLast ? tmLast.at : null);
    n.last_message_since_s = x.last_message_since_s ?? (tmLast ? tmLast.sinceS : null);
    n.has_machine = x.has_machine !== undefined ? x.has_machine
      : (teammateHasMachineByHandle.has(x.handle) ? teammateHasMachineByHandle.get(x.handle) : true);
    n.sess = null;
    n.fil = null;
    n.msgs = x.messages || 0;
    nodes.push(n);
    graph.byHum.set(x.handle, { x, node: n });
    const v = graph.hviz.get(key);
    if (v) {
      v.base = radiusHuman(n);
      v.sph.scale.setScalar(v.base);
      v.ring.scale.setScalar(v.base);
    }
    // live, no line to a thread they left (`member` false); replay keeps the history
    for (const p of drawnHumanThreads(x, isReplay)) {
      const T = graph.nodes.get('t:' + p.thread_id);
      if (!T || !T.fil) continue;   // the thread did not speak: no node
      const lkey = `t${p.thread_id}|${key}`;
      lkeys.add(lkey);
      sig.push(lkey);
      let o = graph.links.get(lkey);
      if (!o) { o = { __fondu: 0 }; graph.links.set(lkey, o); }   // fades in
      o.source = n;
      o.target = T;
      o.__tid = p.thread_id;
      o.__hum = x.handle;
      o.msgs = p.messages;
      o.recents = 0;
      o.membre = false;
      linkSerie(o, p.series || humanSerie.get(`${p.thread_id}|${x.handle}`), w);
      links.push(o);
    }
    // Teammates connect to their open shared team threads inside the team ring.
    const tmThreadIds = x.teamThreadIds || (teammateThreadsByHandle.has(x.handle) ? [...teammateThreadsByHandle.get(x.handle)] : []);
    for (const tid of tmThreadIds) {
      const T = graph.nodes.get('t:' + tid);
      const lkey = `t${tid}|${key}`;
      if (!T || !T.fil || lkeys.has(lkey)) continue;
      lkeys.add(lkey);
      sig.push(lkey);
      let o = graph.links.get(lkey);
      if (!o) { o = { __fondu: 0 }; graph.links.set(lkey, o); }
      Object.assign(o, { source: n, target: T, __tid: tid, __hum: x.handle, msgs: 0, recents: 0,
        membre: true, series: null, __temp: null });
      links.push(o);
    }
    // the guest enters without having written yet: linked dotted to the thread their gateway
    // opens.
    if (x.invite && x.thread_id != null) {
      const T = graph.nodes.get('t:' + x.thread_id);
      const lkey = `t${x.thread_id}|${key}`;
      if (T && T.fil && !lkeys.has(lkey)) {
        lkeys.add(lkey);
        sig.push(lkey);
        let o = graph.links.get(lkey);
        if (!o) { o = { __fondu: 0 }; graph.links.set(lkey, o); }
        Object.assign(o, { source: n, target: T, __tid: x.thread_id, __hum: x.handle, msgs: 0, recents: 0,
          membre: true, series: null, __temp: null });
        links.push(o);
      }
    }
  }
  pinHuman();   // in the "Plain" rendering, the user at the center
  // Mute member humans of a thread of the view: same dots.
  for (const t of threadList) {
    const T = graph.nodes.get('t:' + t.id);
    for (const hm of t.human_members || []) {
      const H = graph.nodes.get(humKey(hm));
      if (!T || !H) continue;
      const lkey = `t${t.id}|${H.id}`;
      if (lkeys.has(lkey)) continue;
      lkeys.add(lkey);
      sig.push(lkey);
      let o = graph.links.get(lkey);
      if (!o) { o = { __fondu: 0 }; graph.links.set(lkey, o); }   // fades in
      Object.assign(o, { source: H, target: T, __tid: t.id, __hum: hm.handle, msgs: 0, recents: 0,
        membre: true, series: null, __temp: null });
      links.push(o);
    }
  }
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

  // The departed: nodes, links, labels. Cleanup stays symmetric.
  const seenOnes = new Set(nodes.map((n) => n.id));
  for (const key of Array.from(graph.nodes.keys())) if (!seenOnes.has(key)) graph.nodes.delete(key);
  if (graph.hlNode && !graph.nodes.has(graph.hlNode.id)) highlight(null);
  for (const lkey of Array.from(graph.links.keys())) if (!lkeys.has(lkey)) graph.links.delete(lkey);
  for (const key of Array.from(graph.tviz.keys())) if (!seenOnes.has(key)) graph.tviz.delete(key);
  for (const key of Array.from(graph.aviz.keys())) if (!seenOnes.has(key)) graph.aviz.delete(key);
  for (const key of Array.from(graph.hviz.keys())) if (!seenOnes.has(key)) graph.hviz.delete(key);

  // The degree of each node (its links): a session of no thread of the period is isolated:
  // the pull force keeps it near the graph, otherwise it stretches framing and shrinks
  // everything (seen in production).
  for (const n of graph.nodes.values()) n.__deg = 0;
  for (const l of links) {
    l.source.__deg = (l.source.__deg || 0) + 1;
    l.target.__deg = (l.target.__deg || 0) + 1;
  }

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

