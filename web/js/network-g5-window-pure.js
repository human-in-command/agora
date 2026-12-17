// @ts-check
/*
 * Odea v2 — network-g5-window-pure.js: the window of the G5 layout, normalized: every session with its lent team, the threads with their members, the islands by repository, the lent shares and the threads owned by my agents. It reads the measures, the lent plan and the islands: layer 4.
 *
 * Pure logic: neither DOM nor network.
 */

import { ownThreads } from './network-g5-islands-pure.js';
import { G5, NO_REPOSITORY, footprint } from './network-g5-measures-pure.js';
import { lentTeamOf } from './network-g5-perimeter-pure.js';

/**
 * The window, normalized: every session with its lent team, the threads with their members,
 * the islands by repository, the lent shares and the threads owned by my agents. Every step
 * of the layout reads from here; nothing else reads the raw entry.
 */
export function g5Model(entry, settings) {
  /** @type {typeof G5 & {memoire?: *, now?: number|null, tighten?: boolean, glideMs?: number|null}} */
  const r = { ...G5, ...settings };
  const b2Active = Boolean(entry && entry.sharing);
  const mem = r.memoire && r.memoire.iles && r.memoire.sessions ? r.memoire : null;
  const allSessions = (entry.sessions || []).map((s) => ({
    id: s.id, code: s.code || null, relais: s.relais || null,
    repo: s.repo || NO_REPOSITORY, travaille: !!s.travaille, pct: s.pct, r: footprint(s.pct),
    isMine: s.isMine !== false, ownerName: s.ownerName || null,
    lentTeam: lentTeamOf(s, entry.sharing, b2Active),
  }));
  // my agents lent to one team sit in that team's quarter, not on a repository island
  const sessions = b2Active ? allSessions.filter((s) => s.isMine && s.lentTeam == null) : allSessions;
  const extSessions = b2Active ? allSessions.filter((s) => !s.isMine) : [];
  const lentSessions = b2Active ? allSessions.filter((s) => s.isMine && s.lentTeam != null) : [];
  const byId = new Map(allSessions.map((n) => [n.id, n]));
  const ownById = new Map(sessions.map((n) => [n.id, n]));
  const threads = (entry.fils || []).map((f) => {
    const allPs = [...new Set(f.membres || [])].map((id) => byId.get(id)).filter(Boolean);
    const ownPs = b2Active ? allPs.filter((p) => ownById.has(p.id)) : allPs;
    // only someone else's sessions share a thread: mine lent to a team are on no island, yet
    // they remain mine
    const extPs = b2Active ? allPs.filter((p) => !p.isMine) : [];
    return {
      id: f.id, msgs: f.msgs || 0, humain: !!f.humain,
      shared: Boolean(f.shared || extPs.length > 0),
      teamId: f.teamId ?? null,
      ps: ownPs,   // on my islands: they arrange them
      mine: b2Active ? allPs.filter((p) => p.isMine) : allPs,   // the lent ones too: they place the thread
      extPs,
    };
  });

  // the affinity between repositories
  const sharing = new Map();
  for (const f of threads) {
    const rs = [...new Set(f.ps.map((p) => p.repo))];
    for (const a of rs) for (const b of rs) if (a !== b) sharing.set(a + '|' + b, (sharing.get(a + '|' + b) || 0) + 1);
  }

  // the islands
  const byRepository = new Map();
  for (const n of sessions) {
    if (!byRepository.has(n.repo)) byRepository.set(n.repo, []);
    byRepository.get(n.repo).push(n);
  }
  // repositories whose agents are lent to ONE team: their island straddles the circle
  const lentShares = new Map(), lentTeams = new Map();
  for (const ls of lentSessions) {
    if (!lentTeams.has(ls.repo)) lentTeams.set(ls.repo, []);
    lentTeams.get(ls.repo).push(ls.lentTeam);
  }
  for (const [repo, list] of lentTeams) {
    const n = (byRepository.get(repo) || []).length;
    if (n && new Set(list).size === 1) lentShares.set(repo, Math.min(0.5, Math.max(0.25, list.length / (n + list.length))));
  }
  const ownOnes = ownThreads(b2Active ? threads.filter((f) => !f.shared) : threads);
  const now = Number.isFinite(r.now) ? r.now : null;
  return { entry, r, b2Active, mem, sessions, extSessions, lentSessions, threads, sharing,
    byRepository, lentTeams, lentShares, ownOnes, now };
}
