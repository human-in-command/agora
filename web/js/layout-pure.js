// @ts-check
/*
 * Odea v2 — interface, layout-pure.js:
 * the pure logic of availability: the loans of the Teams screen (which agents the user
 * lent to a team, who may open the Manage drawer), the request bodies of the edit, the
 * conversion of a Paris time, the confirmation of withdrawal, and the selectors of a
 * team thread. No imports of the DOM or the network: tested by
 * tests/front/disposition.test.mjs and tests/front/team-sharing-ux.test.mjs.
 *
 * An availability carries the direction and an optional expiry, nothing else: no budget,
 * time window or threshold field.
 * Native ES module; the screen: layouts.js.
 */

const DIRECTION = { listen: 'disp.dir_listen', open: 'disp.dir_open', both: 'disp.dir_both' };

import { tp } from './i18n-pure.js';
import { parisParts } from './formats-pure.js';
import { externalAgentDisplayName, publicNameSource, shouldAppendOwner } from './agent-name-pure.js';

export function directionLabel(direction) { return tp(DIRECTION[direction] || DIRECTION.listen); }


/** "31/10/2026 23:30", in Paris time. */
function dayTime(iso) {
  const p = parisParts(new Date(iso));
  return `${p.day}/${p.month}/${p.year} ${p.hour}:${p.minute}`;
}

/** "2026-10-10T12:00" (Paris time, datetime-local field) -> ISO UTC; null if empty or
   unreadable. */
export function parisToIso(local) {
  const m = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})$/.exec(String(local || '').trim());
  if (!m) return null;
  const wanted = Date.UTC(+m[1], +m[2] - 1, +m[3], +m[4], +m[5]);
  let t = wanted;
  for (let i = 0; i < 2; i += 1) {   // two passes: the offset depends on the instant being
                                     // looked for
    const p = parisParts(new Date(t));
    t += wanted - Date.UTC(+p.year, +p.month - 1, +p.day, +p.hour, +p.minute);
  }
  return new Date(t).toISOString().replace('.000Z', 'Z');
}

/** The reverse: ISO UTC -> "2026-10-31T23:30" for the field; '' if missing. */
export function toLocalField(iso) {
  if (!iso) return '';
  const p = parisParts(new Date(iso));
  return `${p.year}-${p.month}-${p.day}T${p.hour}:${p.minute}`;
}

const way = (d) => (d in DIRECTION ? d : 'listen');

/** The PATCH body: only what changes (`expires_at: null` removes the expiry). */
export function changeBody(availability, { direction, expiration: expiry }) {
  const body = {};
  if (way(direction) !== availability.direction) body.direction = way(direction);
  if (expiry !== toLocalField(availability.expires_at)) body.expires_at = parisToIso(expiry);
  return body;
}

/** The withdrawal confirmation, word for word. */
export function withdrawalText(d) {
  return tp('disp.remove_confirm', { eq: d.team ? d.team.name : tp('disp.the_team') });
}

/** "Yes" by default while the liaison is running. */
export function stopByDefault(d) { return !!(d.liaison && d.liaison.open); }

/**
 * The route that stops the liaison, if the user wants it and the server offers it
 * (`stop_liaison` of the withdrawal response); otherwise null.
 */
export function liaisonStop(stop, wants) {
  if (!wants || !stop || !Number.isInteger(stop.session_id)) return null;
  return `/api/v3/ui/sessions/${stop.session_id}/terminate`;
}

/**
 * The team's agents for a selector: name and owner, neither machine nor plan; only a
 * listening agent can be invited.
 */
export function teamAgentOptions(items, alreadyAgents) {
  const alreadyNames = new Set();
  const alreadySessionIds = new Set();
  for (const x of alreadyAgents || []) {
    if (typeof x === 'string') {
      if (x.trim()) alreadyNames.add(x.trim().toLowerCase());
    } else if (x && typeof x === 'object') {
      if (x.name) alreadyNames.add(String(x.name).toLowerCase());
      if (x.session_id != null) alreadySessionIds.add(Number(x.session_id));
    }
  }
  return (items || [])
    .filter((a) => {
      if (a.session_id != null && alreadySessionIds.has(Number(a.session_id))) return false;
      if (a.name && alreadyNames.has(String(a.name).toLowerCase())) return false;
      return true;
    })
    .map((a) => {
      const owner = (a.owner && (a.owner.display_name || a.owner.login)) || '';
      const displayName = publicNameSource(a) ? externalAgentDisplayName(a) : a.name;
      const ownerPart = owner && shouldAppendOwner(a) ? ` · ${owner}` : '';
      return { ref: a.ref, name: displayName, actif: !!a.listening,
        libelle: `${displayName}${ownerPart}${a.listening ? '' : tp('disp.not_listening_suffix')}` };
    });
}

/**
 * The humans of team `teamId` that "ajouter…" of a team thread offers, from the People
 * screen (`GET /api/v3/ui/people`): neither oneself nor anyone already in the thread
 * (`alreadyNames`: the names of the participating human rows). The reference is the address:
 * the server resolves it within the team's scope.
 */
/** @param {import('../../tests/front/types/api.generated.js').Reply<'GET /api/v3/ui/people'> | null} people @param {number} teamId @param {Iterable<string>} [alreadyNames] */
export function teamHumanOptions(people, teamId, alreadyNames) {
  const already = new Set([...(alreadyNames || [])].map((n) => String(n).toLowerCase()));
  for (const o of (people && people.organizations) || []) {
    if (!('teams' in o)) continue; // an organization reduced to its counts lists no team
    const t = (o.teams || []).find((x) => x.id === teamId);
    if (!t) continue;
    const byLogin = new Map((o.members || []).map((m) => [m.login, m]));
    return (t.members || [])
      .filter((login) => !(byLogin.get(login) || {}).is_me && !already.has(String(login).toLowerCase()))
      .map((login) => {
        const m = byLogin.get(login) || /** @type {Partial<import('../../tests/front/types/api.generated.js').UiPeopleMember>} */ ({});
        return { ref: `${login}@agora`, actif: true, humain: true,
          libelle: m.display_name && m.display_name.toLowerCase() !== login ? `${m.display_name} (${login})` : login };
      });
  }
  return [];
}

/**
 * The hover of an agent in a team thread: its session name, never `name@machine`, nor the
 * machine, nor the repository (other members do not see them).
 */
export function teamParticipantTitle(p) {
  return [p.session_role || p.session_code ? tp('disp.liaison_named', { nom: p.session_role || p.session_code }) : tp('disp.agent_shared'),
    tp('disp.agent_shared_team')].filter((x, i, a) => a.indexOf(x) === i).join('\n');
}

/** Formats an availability expiry in Paris time, or returns the "no expiry" label. */
export function expiryLabel(iso) {
  return iso ? tp('disp.until', { d: dayTime(iso) }) : tp('disp.no_expiry');
}

/**
 * The user's availabilities lent to one team, as the Manage drawer of the Teams screen
 * lists them: one entry per loan — the agent, its machine, the end date or none — sorted
 * by agent name. Every item of GET /api/v3/ui/availabilities is the user's own; `raw` is
 * the availability itself, for the edit form and the withdrawal.
 */
export function lentAgentLines(availabilities, teamId) {
  return (availabilities || [])
    .filter((d) => d && d.team && d.team.id === teamId && d.agent)
    .map((d) => ({
      id: d.id,
      name: d.agent.name,
      machine: d.agent.machine,
      direction: d.direction || 'listen',
      expires_at: d.expires_at || null,
      liaisonOpen: !!(d.liaison && d.liaison.open),
      raw: d,
    }))
    .sort((a, b) => a.name.localeCompare(b.name) || a.id - b.id);
}

/**
 * Who may open the Manage drawer of a team card: the organization's managers, and whoever
 * lent an agent to that team — a plain member sees only their own loans there.
 */
export function canOpenTeamManage(canManageOrg, loans) {
  return !!canManageOrg || (loans || []).length > 0;
}

/**
 * Whether any of `teams` (team objects of GET /api/v3/ui/people) carries a loan of the
 * user: decides if a member who is not a manager keeps a drawer open.
 */
export function hasLoansInTeams(availabilities, teams) {
  const ids = new Set((teams || []).map((t) => t && t.id));
  return (availabilities || []).some((d) => d && d.team && ids.has(d.team.id));
}

/**
 * Read-only summary of shared agents for a single machine card on the Machines screen.
 * Returns null when the machine has no active shared agents.
 */
export function machineLentSummary(machineName, availabilities) {
  if (!machineName) return null;
  const items = (availabilities || []).filter(
    (d) => d.agent && d.agent.machine === machineName && d.active !== false,
  );
  if (!items.length) return null;
  const teams = [];
  const seen = new Set();
  for (const d of items) {
    const name = d.team && d.team.name;
    if (name && !seen.has(name)) { seen.add(name); teams.push(name); }
  }
  return { count: items.length, teams, items };
}

/**
 * Resolves the display label of the owner who lent an agent in a team thread.
 * Checks direct participant/author fields first, then falls back to the team's agents map.
 */
export function participantOwnerLabel(participant, teamAgentsByName) {
  if (!participant) return null;
  if (participant.owner_display_name) return String(participant.owner_display_name);
  if (participant.owner) {
    const o = participant.owner;
    if (typeof o === 'string') return o;
    if (o.display_name || o.login) return String(o.display_name || o.login);
  }
  if (participant.lent_by) return String(participant.lent_by);
  if (teamAgentsByName && typeof teamAgentsByName.get === 'function') {
    const byName = participant.name ? teamAgentsByName.get(String(participant.name).toLowerCase()) : null;
    if (byName) return byName;
    if (participant.handle) {
      const bare = String(participant.handle).split('@')[0].toLowerCase();
      const byHandle = teamAgentsByName.get(bare);
      if (byHandle) return byHandle;
    }
  }
  return null;
}

/**
 * Formats a pending team invite entry for the "Pending" section of a team thread's
 * participants card.
 */
export function pendingInviteMeta(inv) {
  if (!inv) return null;
  const rawReq = String(inv.requester_handle || '').trim();
  const requester = (rawReq.includes('@') ? rawReq.split('@')[0] : rawReq) || '—';
  const owner = String(inv.owner_name || '').trim() || '—';
  const agentName = String(inv.target_agent_name || '').trim() || '—';
  return {
    id: inv.id,
    agentId: inv.target_agent_id,
    agentName,
    ownerUserId: inv.owner_user_id,
    owner,
    requester,
    createdAt: inv.created_at || null,
    canDecide: !!inv.can_decide,
    subtitle: tp('ppl.pending_invite_meta', { requester, owner }),
  };
}

/**
 * Groups participants of a team thread into humans, lent agents, and optional pending invites.
 */
export function groupTeamParticipants(participants, humanType = 'human', pendingInvites = []) {
  const humans = [];
  const agents = [];
  for (const p of participants || []) {
    if (p && p.agent_type === humanType) humans.push(p);
    else if (p) agents.push(p);
  }
  const pending = (pendingInvites || []).map(pendingInviteMeta).filter(Boolean);
  return { humans, agents, pending };
}
