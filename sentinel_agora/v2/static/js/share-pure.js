/*
 * Agora v2 — interface, share-pure.js:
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

/** "essai-claude (Essai)": the name and, if different, the owner. */
export function who(x) {
  if (!x || !x.name) return '—';
  return x.owner && x.owner !== x.name ? `${x.name} (${x.owner})` : x.name;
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
