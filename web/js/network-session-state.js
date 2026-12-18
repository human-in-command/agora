/*
 * Odea v2 — the user's interface, network-session-state.js:
 * what the Network scene says of a session right now: working, background job, color, state
 * (closed list: the states of `sessionState` plus `hibernated`). Stateless: reads the measured
 * activity, `graph` and the causal ignition of `tracking`.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { activitySession } from './activity.js';
import { agentColor, paletteScene, replayCut, repoSlot } from './network.js';
import { graph } from './network-graph.js';
import { h, sessionState } from './core.js';
import { isBackgroundJobDetail, knownState, sessionActivityState } from './activity-pure.js';
import { showsHibernatedBadge } from './warm-hibernate-pure.js';
import { tracking } from './network-tracking.js';
import { workingSynced } from './network-pure.js';

/**
 * is the session working right now? The measured activity (GET /v2 activity, that of the top
 * "working" counter), not the listening state: "busy" only says it is not listening.
 */
export function sessionWorks(s) {
  const a = s && s.session_id != null ? activitySession(s.session_id) : null;
  return !!a && sessionActivityState(a) === 'working';
}

export function nodeWorks(n, nowMs) {
  const srv = sessionWorks(n && n.sess);
  if (!n || replayCut() !== null) return srv;
  return workingSynced(tracking.allumage, n.id, srv, nowMs);
}

/**
 * The turn is over, but a job runs in the background (Claude Code `shell`): not work;
 * returns since when (ISO), or null.
 */
export function backgroundJob(s) {
  const a = s && s.session_id != null ? activitySession(s.session_id) : null;
  const act = a && a.activity;
  return act && knownState(act) === 'idle' && isBackgroundJobDetail(act.detail) ? (act.since || '') : null;
}

export function sessionSceneColor(s) {
  if (s && s.is_mine === false && graph.b2Model && s.color_slot == null && !s.color_hex) {
    const P = paletteScene();
    if (P.depots && P.depots.length) {
      const seed = String(s.owner_display_name || s.agent_handle || s.code || '');
      let h = 0;
      for (let i = 0; i < seed.length; i++) h = (h * 31 + seed.charCodeAt(i)) >>> 0;
      return repoSlot(h % P.depots.length);
    }
  }
  return agentColor(s);
}

export function sessionSceneState(n) {
  const s = n && n.sess;
  if (s && (showsHibernatedBadge(s) || s.state === 'hibernated')) return 'hibernated';
  const st = sessionState(s);
  if (s && s.is_mine === false && graph.b2Model && s.state !== 'ended') {
    if (n.__inOpenSharedThread || st === 'injoignable') return 'ecoute';
  }
  return st;
}

export function sessionSceneWorks(n, nowMs) {
  if (n && n.sess && n.sess.is_mine === false && graph.b2Model && n.sess.state !== 'ended' && n.__inOpenSharedThread) {
    return true;
  }
  return nodeWorks(n, nowMs);
}
