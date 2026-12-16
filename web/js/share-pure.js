// @ts-check
/*
 * Odea v2 — interface, share-pure.js:
 * shared activity, visible to the owner: nothing transparent nor invisible, without
 * notification. In the Network view, an "Organization › Team" ring surrounds the liaison and
 * the open shared threads (on the pattern of repository envelopes) and the liaison's line
 * animates when a message passes, even written by someone else's agent; the availability
 * card says what the agent did in the team (announcements made or taken: who, when, state,
 * link).
 *
 * Without an availability, none of this appears: the server marks no thread (`partage` null)
 * nor session (`liaison` empty). Someone else's agent is read by its name and owner, never
 * by its machine (the server does not send it).
 *
 * Pure logic, no imports (neither DOM nor network): unit tests in
 * tests/front/partage.test.mjs. Rendering: network.js, network-scene.js, app.js (real-time
 * balls), layouts.js (card).
 */

/** "Essai › Recette"; '' without a team. */
import { tp } from './i18n-pure.js';
import { externalAgentDisplayName, publicNameSource, shouldAppendOwner } from './agent-name-pure.js';
export function teamLabel(sharing) {
  const t = sharing && sharing.team;
  return t ? [t.organization, t.name].filter(Boolean).join(' › ') : '';
}

/** A liaison session: it holds an active availability. */
export function isLiaison(s) { return !!(s && (s.liaisons || s.liaison || []).length); }

/**
 * A liaison stays outside the envelope of its repository: it has its team ring, two forces
 * do not fight over it.
 */
export function outsideRepo(n) { return !!(n && n.sess && isLiaison(n.sess)); }

const place = (n) => Number.isFinite(n.x) && Number.isFinite(n.y) && Number.isFinite(n.z);

/**
 * The placed nodes of each team: its liaison sessions and its open shared threads. Key: the
 * team id; value: label, nodes, center (average). No availability: no entry.
 */
export function teamGroups(nodes) {
  const par = new Map();
  const append = (team, n) => {
    if (!team || team.id == null) return;
    if (!par.has(team.id)) {
      par.set(team.id, { id: team.id, libelle: teamLabel({ team }), noeuds: [], cx: 0, cy: 0, cz: 0 });
    }
    const g = par.get(team.id);
    g.noeuds.push(n); g.cx += n.x; g.cy += n.y; g.cz += n.z;
  };
  for (const n of nodes) {
    if (!place(n)) continue;
    if (n.sess) for (const t of n.sess.liaisons || n.sess.liaison || []) append(t, n);
    else if (n.fil && (n.fil.sharing || n.fil.partage) && (n.fil.state === 'open' || n.fil.state === 'ouvert')) {
      append((n.fil.sharing || n.fil.partage).team, n);
    } else if (n.teammate && Array.isArray(n.teams)) {
      for (const t of n.teams) append(t, n);
    }
  }
  for (const g of par.values()) {
    g.cx /= g.noeuds.length; g.cy /= g.noeuds.length; g.cz /= g.noeuds.length;
  }
  return par;
}

/**
 * The keys of the lines from my sessions to thread `tid` ("t<id>|s:…"): the ball of an
 * external message starts on the liaison line.
 */
export function threadLinks(keys, tid) {
  const pre = `t${tid}|s:`;
  return [...keys].filter((k) => k.startsWith(pre));
}

/** "Billing Platform · Claude Code (Alice)" or localized neutral fallback without duplicating owner. */
export function who(x) {
  if (!x) return '—';
  const name = publicNameSource(x) ? externalAgentDisplayName(x) : x.name;
  if (!name) return '—';
  if (!shouldAppendOwner(x)) return name;
  return x.owner && x.owner !== name ? `${name} (${x.owner})` : name;
}

const STATES = { open: 'part.st_open', taken: 'part.st_taken', released: 'part.st_released', revoked: 'part.st_revoked' };

export function activityState(state) { return STATES[state] ? tp(STATES[state]) : state; }

/** The line of an announcement on the card: who made it, who took it. */
export function activitySentence(x) {
  const taker = x.role === 'taker' ? tp('part.your_agent') : (x.taker ? who(x.taker) : null);
  const start = x.role === 'announcer' ? tp('part.posted_by_yours') : tp('part.posted_by', { qui: who(x.author) });
  return `${start} · ${taker ? tp('part.taken_by', { qui: taker }) : tp('part.not_taken')}`;
}

/** The section title: "Essai › Recette activity". */
export function activityTitle(d) { return tp('part.activity_title', { eq: teamLabel(d) }); }

/** Default visibility toggles for the Network view sharing layers. */
export const DEFAULT_NETWORK_LAYERS = Object.freeze({
  projects: true,
  teams: true,
  organization: true,
  sharedOnly: false,
});

const isOpenState = (state) => !state || state === 'open' || state === 'ouvert';

/**
 * True iff the overview actually has active sharing: server flag, at least one liaison,
 * or at least one team with shared agents or open shared threads. Solo users get false.
 */
export function hasActiveSharing(overview) {
  if (!overview || typeof overview !== 'object') return false;
  if (overview.sharing && overview.sharing.active) return true;
  if (Array.isArray(overview.liaisons) && overview.liaisons.length > 0) return true;
  const teams = Array.isArray(overview.teams) ? overview.teams : [];
  for (const team of teams) {
    if (Array.isArray(team.agents) && team.agents.length > 0) return true;
    if (Array.isArray(team.shared_threads) && team.shared_threads.some((th) => isOpenState(th && th.state))) {
      return true;
    }
  }
  return false;
}

/**
 * Active organization summary for the Network view halo, or null when nothing is shared
 * or no organization metadata is present.
 */
export function organizationSummary(overview) {
  if (!hasActiveSharing(overview)) return null;
  const orgs = Array.isArray(overview.organizations) && overview.organizations.length
    ? overview.organizations
    : (overview.sharing && Array.isArray(overview.sharing.organizations) ? overview.sharing.organizations : []);
  const primary = orgs.find((o) => o && o.name);
  if (primary) {
    const teamCount = primary.team_count != null
      ? Number(primary.team_count)
      : (primary.teamCount != null ? Number(primary.teamCount) : (Array.isArray(primary.teams) ? primary.teams.length : 0));
    const memberCount = primary.member_count != null
      ? Number(primary.member_count)
      : (primary.memberCount != null ? Number(primary.memberCount) : 0);
    return { name: String(primary.name), memberCount, teamCount };
  }
  const teams = Array.isArray(overview.teams) ? overview.teams : [];
  const withOrg = teams.find((t) => t && t.organization_name);
  if (!withOrg) return null;
  const orgTeams = teams.filter((t) => t && t.organization_name === withOrg.organization_name);
  const memberIds = new Set();
  for (const t of orgTeams) {
    for (const m of t.members || []) {
      const key = m && (m.user_id != null ? `u:${m.user_id}` : m.display_name);
      if (key) memberIds.add(key);
    }
  }
  return {
    name: String(withOrg.organization_name),
    memberCount: memberIds.size,
    teamCount: orgTeams.length,
  };
}

/**
 * Collects open shared team threads across `overview.teams` (and `overview.window.threads`
 * as fallback), deduplicated by thread id, for the Network "Shared threads" panel.
 */
export function sharedThreadsList(overview) {
  if (!overview || typeof overview !== 'object') return [];
  const byId = new Map();
  for (const team of overview.teams || []) {
    if (!team) continue;
    const label = teamLabel({ team: { name: team.name, organization: team.organization_name } });
    for (const th of team.shared_threads || []) {
      if (!th || th.id == null || !isOpenState(th.state)) continue;
      byId.set(th.id, {
        id: th.id,
        subject: th.subject || '',
        state: th.state || 'open',
        participantCount: th.participant_count ?? th.participantCount ?? 0,
        visibility: th.visibility || 'team',
        teamId: team.id ?? null,
        teamName: team.name || '',
        organizationName: team.organization_name || '',
        teamLabel: label,
      });
    }
  }
  const winThreads = (overview.window && Array.isArray(overview.window.threads)) ? overview.window.threads : [];
  for (const th of winThreads) {
    if (!th || th.id == null || byId.has(th.id)) continue;
    const sh = th.sharing || th.partage;
    if (!sh && th.team_id == null) continue;
    if (!isOpenState(th.state)) continue;
    const team = sh && sh.team;
    const participantCount = th.participant_count ?? (
      (th.sessions || []).length + (th.humans || []).length + (th.external || []).length
    );
    byId.set(th.id, {
      id: th.id,
      subject: th.subject || '',
      state: th.state || 'open',
      participantCount,
      visibility: (sh && sh.visibility) || 'team',
      teamId: th.team_id ?? (team && team.id) ?? null,
      teamName: (team && team.name) || '',
      organizationName: (team && team.organization) || '',
      teamLabel: team ? teamLabel({ team }) : '',
    });
  }
  return [...byId.values()];
}

/**
 * Whether a scene node or envelope is visible under the active Network layer toggles.
 * When `sharedOnly` is enabled, keeps team rings, organization halo (if enabled), liaison
 * sessions, shared threads, and human/teammate nodes; hides private repos, private sessions,
 * and private threads.
 */
export function nodeVisibleUnderLayers(node, layers) {
  if (!node) return false;
  const L = layers ? { ...DEFAULT_NETWORK_LAYERS, ...layers } : DEFAULT_NETWORK_LAYERS;
  if (node.organisation || node.type === 'organization') return Boolean(L.organization);
  if (node.equipe === true || node.type === 'team') return Boolean(L.teams);
  if (node.type === 'repo' || (node.equipe === false && !node.sess && !node.fil && !node.humain && !node.teammate)) {
    return Boolean(L.projects) && !L.sharedOnly;
  }
  if (!L.sharedOnly) return true;
  if (node.humain || node.teammate) return true;
  if (node.sess) return isLiaison(node.sess) || node.sess.is_mine === false;
  if (node.fil) return Boolean(node.fil.sharing || node.fil.partage || node.fil.team_id != null);
  return true;
}

function normPersonKey(raw) {
  return String(raw || '').trim().toLowerCase();
}

/**
 * Builds the normalized sharing model for the 3D Network perimeter layout:
 * - `teams`: only teams the current user belongs to (excluding the implicit default team
 *   when named teams exist), each with its assigned non-duplicated peers;
 * - `peers`: every other person (teammates + cross-team peers owning an external session),
 *   placed once in their primary team (most shared threads with me, else first team), or
 *   marked `standalone: true` when they belong to none of my teams;
 * - `organization`: active organization summary (`{ name }` or null).
 * Returns null when sharing is inactive (solo mode stays untouched).
 */
export function collectB2SharingModel(overview, sessions = [], threads = []) {
  if (!hasActiveSharing(overview)) return null;
  const rawTeams = Array.isArray(overview.teams) ? overview.teams.filter(Boolean) : [];
  const hasNamedTeam = rawTeams.some((t) => !t.is_default);
  const myTeams = rawTeams.filter((t) => {
    if (hasNamedTeam && t.is_default) return false;
    return true;
  });
  const myTeamIds = new Set(myTeams.map((t) => t.id));

  // Map external sessions by code and by normalized owner display name.
  const extSessions = (sessions || []).filter((s) => s && s.is_mine === false);
  const extByCode = new Map();
  for (const s of extSessions) {
    if (s.code) extByCode.set(s.code, s);
  }

  // Count shared threads per (teamId, normalizedOwnerName) for primary-team tie-breaking.
  const sharedCountByTeamOwner = new Map();
  const bumpShared = (tid, ownerKey) => {
    if (tid == null || !ownerKey) return;
    const k = `${tid}|${ownerKey}`;
    sharedCountByTeamOwner.set(k, (sharedCountByTeamOwner.get(k) || 0) + 1);
  };
  for (const th of threads || []) {
    if (!th) continue;
    const sh = th.sharing || th.partage;
    const tid = th.team_id ?? (sh && sh.team && sh.team.id) ?? null;
    if (tid == null || !myTeamIds.has(tid)) continue;
    const seenOwners = new Set();
    for (const p of th.sessions || []) {
      const s = p && extByCode.get(p.code);
      if (s && s.owner_display_name) seenOwners.add(normPersonKey(s.owner_display_name));
    }
    for (const code of th.members || []) {
      const s = extByCode.get(code);
      if (s && s.owner_display_name) seenOwners.add(normPersonKey(s.owner_display_name));
    }
    for (const h of th.humans || []) {
      if (h && (h.display_name || h.name || h.handle)) {
        seenOwners.add(normPersonKey(h.display_name || h.name || h.handle));
      }
    }
    for (const ownerKey of seenOwners) bumpShared(tid, ownerKey);
  }

  // Collect all teammates across my teams, deduplicated by user_id or normalized name.
  const peersByKey = new Map();
  const peerByName = new Map();
  for (const team of myTeams) {
    for (const m of team.members || []) {
      if (!m || m.is_me) continue;
      const name = String(m.display_name || m.handle || '').trim();
      if (!name) continue;
      const nKey = normPersonKey(name);
      const uKey = m.user_id != null ? `u:${m.user_id}` : `n:${nKey}`;
      let peer = peersByKey.get(uKey) || peerByName.get(nKey);
      if (!peer) {
        const handle = m.handle || (m.user_id != null ? `teammate-${m.user_id}` : `teammate-${nKey}`);
        peer = {
          key: uKey,
          handle,
          name,
          userId: m.user_id ?? null,
          hasMachine: Boolean(m.has_machine),
          presence: m.presence || null,
          lastMessageAt: m.last_message_at || null,
          lastMessageSinceS: m.last_message_since_s ?? null,
          teamIds: [],
          primaryTeamId: null,
          standalone: false,
          sessionCodes: [],
        };
        peersByKey.set(uKey, peer);
        peerByName.set(nKey, peer);
        if (m.handle) peerByName.set(normPersonKey(m.handle), peer);
      } else {
        if (m.has_machine) peer.hasMachine = true;
        if (m.presence && (!peer.presence || (Number(m.presence.since_s) || 0) < (Number(peer.presence.since_s) || 0))) {
          peer.presence = m.presence;
        }
        if (m.last_message_at && (!peer.lastMessageAt || m.last_message_at > peer.lastMessageAt)) {
          peer.lastMessageAt = m.last_message_at;
          peer.lastMessageSinceS = m.last_message_since_s ?? null;
        }
      }
      if (!peer.teamIds.includes(team.id)) peer.teamIds.push(team.id);
    }
  }

  // Attach external sessions to their owner peer; create standalone peer if outside my teams.
  for (const s of extSessions) {
    const owner = String(s.owner_display_name || '').trim();
    if (!owner) continue;
    const nKey = normPersonKey(owner);
    let peer = peerByName.get(nKey);
    if (!peer) {
      const uKey = `n:${nKey}`;
      peer = {
        key: uKey,
        handle: `peer-${nKey.replace(/[^a-z0-9_-]+/g, '-')}`,
        name: owner,
        userId: null,
        hasMachine: true,
        teamIds: [],
        primaryTeamId: null,
        standalone: true,
        sessionCodes: [],
      };
      peersByKey.set(uKey, peer);
      peerByName.set(nKey, peer);
    }
    if (s.code && !peer.sessionCodes.includes(s.code)) peer.sessionCodes.push(s.code);
  }

  // Assign each peer once to a single primary team (most shared threads with me, else first).
  const peers = [...peersByKey.values()];
  for (const peer of peers) {
    if (!peer.teamIds.length) {
      peer.primaryTeamId = null;
      peer.standalone = true;
    } else if (peer.teamIds.length === 1) {
      peer.primaryTeamId = peer.teamIds[0];
      peer.standalone = false;
    } else {
      const nKey = normPersonKey(peer.name);
      let bestTid = peer.teamIds[0];
      let bestScore = sharedCountByTeamOwner.get(`${bestTid}|${nKey}`) || 0;
      for (let i = 1; i < peer.teamIds.length; i++) {
        const tid = peer.teamIds[i];
        const sc = sharedCountByTeamOwner.get(`${tid}|${nKey}`) || 0;
        if (sc > bestScore) {
          bestScore = sc;
          bestTid = tid;
        }
      }
      peer.primaryTeamId = bestTid;
      peer.standalone = false;
    }
  }

  const teams = myTeams.map((t) => ({
    id: t.id,
    name: String(t.name || ''),
    organizationName: String(t.organization_name || ''),
    isDefault: Boolean(t.is_default),
    peers: peers.filter((p) => p.primaryTeamId === t.id),
  }));

  return {
    teams,
    peers,
    standalonePeers: peers.filter((p) => p.standalone),
    organization: organizationSummary(overview),
  };
}
