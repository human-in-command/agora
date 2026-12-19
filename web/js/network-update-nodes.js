/*
 * Odea v2 — the user's interface, network-update-nodes.js:
 * the nodes and links of a Network scene rebuild: sessions, threads with their links, humans
 * (with guests and teammates), mute members. Each phase fills the build `B` (`nodes`, `links`,
 * `sig`, `lkeys`, `nodeOfCode`) in the order the engine expects.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { $ } from './core.js';
import { drawnHumanThreads, drawnThreadSessions } from './network-pure.js';
import { dressThread } from './network-viz.js';
import { linkSerie } from './network-arrival.js';
import { graph } from './network-graph.js';
import { humKey, sessKey } from './network-facts.js';
import { nodeRadius, radiusHuman, threadRadius } from './network-sizes.js';
import { sessionSceneColor } from './network-session-state.js';

/** A fresh build: what the phases below fill. */
export function newBuild() {
  return { nodes: [], links: [], sig: [], lkeys: new Set(), nodeOfCode: new Map() };   // code -> ball (thread links)
}

/** One ball per session of the period. */
export function buildSessions(R, B) {
  const { sessions, threadList, isReplay, b2Model } = R;
  const { nodes, sig, nodeOfCode } = B;
  // Nodes keep their object (hence place); only fields move. One ball per session of the
  // period: color by agent (server slot), size by its messages.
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
}

/** Threads that spoke over the period, and their links to sessions and mute members. */
export function buildThreads(R, B) {
  const { w, threadList, isReplay } = R;
  const { nodes, links, sig, lkeys, nodeOfCode } = B;
  // Threads that spoke over the period: a diamond linked to each session that wrote there,
  // and dotted to its mute members (the user's point: a guest is part of the discussion even
  // without having written).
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
}

/** Humans, guests and teammates: full nodes, linked to their threads. `M` = `collectTeammates`. */
export function buildHumans(R, B, M, telling) {
  const { w, threadList, isReplay } = R;
  const { nodes, links, sig, lkeys } = B;
  const { teammateTeamsByHandle, teammateThreadsByHandle, teammateHasMachineByHandle,
    teammatePeerNameByHandle, teammatePresenceByHandle, teammateLastMessageByHandle } = M;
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
}

/** Mute member humans of a thread of the view. */
export function buildMuteHumans(R, B) {
  const { threadList } = R;
  const { links, sig, lkeys } = B;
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
}
