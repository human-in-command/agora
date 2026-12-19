/*
 * Odea v2 — the user's interface, network-update-read.js:
 * the phases of a Network scene rebuild that read the overview: what changed (period, context,
 * layers), the read itself (window, sessions, threads, humans, guests), the teammates of the
 * active sharing, and the common size scale with the permanent labels. Each phase writes
 * its part of the shared scene state (`graph`) and hands over what the next phases need.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { h } from './core.js';
import { activeLayers } from './network-links.js';
import { armedWakeup, longPeriod, permanentTags, sizeScale } from './network-pure.js';
import { collectB2SharingModel, nodeVisibleUnderLayers } from './share-pure.js';
import { sceneWindow, temperature, threadLiveliness, windowCleanH } from './network.js';
import { graph } from './network-graph.js';
import { humKey, sessKey } from './network-facts.js';
import { humanThreadIdsByUser } from './human-presence-pure.js';
import { rendered } from './network-renders.js';
import { updateCaption } from './network-caption.js';

// The Work / Personal mode each overview read was filtered under: the scene resets its
// layout when a read of another mode arrives, not when the selector moves (a replay of the
// previous read in between must not consume the change).
const overviewModes = new WeakMap();

/** Notes the mode `ov` was read under (network.js, at each overview read). */
export function noteOverviewMode(ov, mode) {
  if (ov && typeof ov === 'object') overviewModes.set(ov, mode);
}

/** Period, Work / Personal context and layers: what changed since the last rendering. */
export function noteContext(rawOv) {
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
  return { contextChanged, resetLayout, applyReset };
}

/** The read of the overview: reduced window, visible sessions and threads, humans, guests. */
export function readOverview(rawOv) {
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
  return { ov, w, layers, sessions, threadList, humans, guests };
}

/** Teammates and standalone cross-team peers of the active sharing, and what is known of them. */
export function collectTeammates(R) {
  const { ov, layers, sessions, threadList, humans } = R;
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
  return { b2Model, teammates, teammateTeamsByHandle, teammateThreadsByHandle, teammateHasMachineByHandle,
    teammatePeerNameByHandle, teammatePresenceByHandle, teammateLastMessageByHandle };
}

/** The common size scale, the temperatures, the permanent labels and the legend. */
export function scaleAndTags(R, telling) {
  const { ov, w, sessions, threadList } = R;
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
}
