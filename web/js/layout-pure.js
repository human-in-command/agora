// @ts-check
/*
 * Odea v2 — interface, layout-pure.js:
 * the pure logic of availability: which teams offer it, which agents a machine carries, the
 * sentences of the card, the request bodies, the conversion of a Paris time, the
 * confirmation of withdrawal. No imports, neither DOM nor network: tested by
 * tests/front/disposition.test.mjs.
 *
 * An availability carries the direction and an optional expiry, nothing else: no budget,
 * time window or threshold field.
 * Native ES module; the screen: layouts.js.
 */

const DIRECTION = { listen: 'disp.dir_listen', open: 'disp.dir_open', both: 'disp.dir_both' };
const TIME_ZONE = 'Europe/Paris';

/** What the availability implies, spelled out before it is granted. */
import { tp } from './i18n-pure.js';
import { parisParts } from './formats-pure.js';
import { externalAgentDisplayName, publicNameSource, shouldAppendOwner } from './agent-name-pure.js';
export const IMPLICATIONS = [
  'Ce que l’agent lit dans l’équipe est externe : il le traite comme venant de l’extérieur.',
  'Ses réponses se paient sur ton compte d’outil, sans limite : tu acceptes de payer.',
  'Odea ne garantit pas le périmètre des sujets : l’agent répond à ce qu’on lui demande.',
];

export function directionLabel(direction) { return tp(DIRECTION[direction] || DIRECTION.listen); }

/** The implications translated into the active language. */
export function implications() {
  return [tp('disp.imp_1'), tp('disp.imp_2'), tp('disp.imp_3')];
}

/**
 * The teams where an agent can be made available: those one is a member of, except "Général"
 * (the whole organization). `people`: GET /api/v3/ui/people.
 */
export function availableTeams(people) {
  const moi = people && people.me && people.me.login;
  const out = [];
  for (const o of (people && people.organizations) || []) {
    if (!o.my_role) continue;
    for (const t of o.teams || []) {
      if (!t.is_default && (t.members || []).includes(moi)) out.push({ id: t.id, nom: `${o.name} › ${t.name}` });
    }
  }
  return out;
}

export function canMakeAvailable(teams) { return (teams || []).length > 0; }

/**
 * The agents of a machine, as its sessions tell them (the machine has no agent card of its
 * own): one per name, with the number of open sessions.
 */
export function machineAgents(sessions) {
  const par = new Map();
  for (const s of sessions || []) {
    if (!s.name || !s.machine) continue;
    const handle = `${s.name}@${s.machine}`;
    if (!par.has(handle)) par.set(handle, { handle, name: s.name, machine: s.machine, agent_type: s.agent_type, sessions: 0, ouvertes: [] });
    par.get(handle).sessions += 1;
    // Its open sessions, to designate as the liaison.
    if (s.code && s.state !== 'ended') par.get(handle).ouvertes.push({ code: s.code, role: s.role || null });
  }
  return [...par.values()].sort((a, b) => a.handle.localeCompare(b.handle));
}


/** "31/10/2026 23:30", in Paris time. */
function dayTime(iso) {
  const p = parisParts(new Date(iso));
  return `${p.day}/${p.month}/${p.year} ${p.hour}:${p.minute}`;
}

/** "À disposition de Essai › Recette · écoute · jusqu'au 31/10/2026 23:30". */
export function cardSentence(d) {
  const eq = d.team ? [d.team.organization, d.team.name].filter(Boolean).join(' › ') : '';
  return [tp('disp.avail_for', { eq }), directionLabel(d.direction),
    d.expires_at ? tp('disp.until', { d: dayTime(d.expires_at) }) : null].filter(Boolean).join(' · ');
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

/** The body of POST /api/v3/ui/availabilities: the direction and the expiry, nothing else. */
export function creationBody({ handle, teamId, direction, expiration: expiry, session }) {
  const body = { agent: handle, team_id: teamId, direction: way(direction),
    expires_at: parisToIso(expiry), liaison: 'launch' };
  // A designated open session (its code) rather than a spawned liaison.
  if (session) { body.liaison = 'designate'; body.session = String(session); }
  return body;
}

/**
 * The liaison choices of an availability: spawn a new session (empty value), or designate an
 * open session (its code).
 */
export function liaisonChoice(openOnes) {
  return [{ valeur: '', texte: tp('disp.launch_new') },
    ...(openOnes || []).map((s) => ({ valeur: s.code,
      texte: s.role ? tp('disp.designate_role', { role: s.role, code: s.code }) : tp('disp.designate_code', { code: s.code }) }))];
}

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
export function teamHumanOptions(people, teamId, alreadyNames) {
  const already = new Set([...(alreadyNames || [])].map((n) => String(n).toLowerCase()));
  for (const o of (people && people.organizations) || []) {
    const t = (o.teams || []).find((x) => x.id === teamId);
    if (!t) continue;
    const byLogin = new Map((o.members || []).map((m) => [m.login, m]));
    return (t.members || [])
      .filter((login) => !(byLogin.get(login) || {}).is_me && !already.has(String(login).toLowerCase()))
      .map((login) => {
        const m = byLogin.get(login) || {};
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
 * Extracts all unique agents across all user machines (from GET /api/v3/machines),
 * preserving open sessions for liaison selection.
 */
export function allMyAgents(machines) {
  const byHandle = new Map();
  for (const m of machines || []) {
    for (const a of machineAgents(m && m.sessions)) {
      if (!byHandle.has(a.handle)) {
        byHandle.set(a.handle, { ...a, ouvertes: [...a.ouvertes] });
      } else {
        const cur = byHandle.get(a.handle);
        cur.sessions += a.sessions;
        const seen = new Set(cur.ouvertes.map((s) => s.code));
        for (const s of a.ouvertes) {
          if (!seen.has(s.code)) { cur.ouvertes.push(s); seen.add(s.code); }
        }
      }
    }
  }
  return [...byHandle.values()].sort((a, b) => a.handle.localeCompare(b.handle));
}

/**
 * Returns the user's agents not yet lent to `teamId`.
 */
export function availableAgentsForTeam(agents, myAvailabilities, teamId) {
  const already = new Set(
    (myAvailabilities || [])
      .filter((d) => d.team && d.team.id === teamId && d.agent)
      .map((d) => `${d.agent.name}@${d.agent.machine}`),
  );
  return (agents || []).filter((a) => !already.has(a.handle));
}

/**
 * Combines team agents (GET /api/v3/ui/teams/:id/agents) with the current user's
 * full availability objects (GET /api/v3/ui/availabilities) for a given team.
 * Current user's own shared agents are sorted first, then teammates' agents.
 */
export function mergeTeamAgents(teamAgents, myAvailabilities, teamId, myLogin) {
  const mineByTeam = (myAvailabilities || []).filter((d) => d.team && d.team.id === teamId);
  const byId = new Map(mineByTeam.map((d) => [d.id, d]));
  const byName = new Map(mineByTeam.map((d) => [d.agent && d.agent.name, d]));
  const seenIds = new Set();
  const out = [];

  for (const a of teamAgents || []) {
    const idMatch = typeof a.ref === 'string' && a.ref.startsWith('dispo:') ? Number(a.ref.slice(6)) : null;
    const ownerLogin = (a.owner && a.owner.login) || null;
    const ownerDisplay = (a.owner && (a.owner.display_name || a.owner.login)) || '—';
    const av = (idMatch != null && byId.get(idMatch))
      || (myLogin && ownerLogin === myLogin ? byName.get(a.name) : null)
      || null;
    if (av) seenIds.add(av.id);
    const isMine = !!(av || (myLogin && ownerLogin === myLogin));
    const displayName = (!isMine && publicNameSource(a)) ? externalAgentDisplayName(a) : a.name;
    out.push({
      name: displayName,
      ref: a.ref || (av ? `dispo:${av.id}` : null),
      ownerLogin,
      ownerDisplay,
      isMine,
      publicNameSource: publicNameSource(a) || null,
      listening: !!a.listening,
      opening: !!a.opening,
      direction: a.direction || (av && av.direction) || 'listen',
      expires_at: a.expires_at != null ? a.expires_at : (av ? av.expires_at : null),
      availability: av,
    });
  }

  // Include any of the user's own availabilities for this team that may be inactive/expired
  // so the user can still edit or remove them from the Teams view.
  for (const av of mineByTeam) {
    if (seenIds.has(av.id)) continue;
    const open = !!(av.liaison && av.liaison.open);
    out.push({
      name: av.agent ? av.agent.name : '—',
      ref: `dispo:${av.id}`,
      ownerLogin: myLogin || null,
      ownerDisplay: myLogin || '—',
      isMine: true,
      listening: open && (av.direction === 'listen' || av.direction === 'both'),
      opening: open && (av.direction === 'open' || av.direction === 'both'),
      direction: av.direction || 'listen',
      expires_at: av.expires_at || null,
      availability: av,
    });
  }

  return out.sort((a, b) => (a.isMine === b.isMine ? a.name.localeCompare(b.name) : (a.isMine ? -1 : 1)));
}

/**
 * Builds the "My lent agents" summary across all teams from GET /api/v3/ui/availabilities.
 */
export function myLentAgentsSummary(availabilities) {
  const items = (availabilities || []).map((d) => {
    const agentName = (d.agent && d.agent.name) || '—';
    const machine = (d.agent && d.agent.machine) || '';
    const handle = machine ? `${agentName}@${machine}` : agentName;
    const liaison = d.liaison || null;
    return {
      id: d.id,
      agentName,
      machine,
      handle,
      teamId: d.team ? d.team.id : null,
      teamName: (d.team && d.team.name) || '',
      orgName: (d.team && d.team.organization) || '',
      direction: d.direction || 'listen',
      expires_at: d.expires_at || null,
      active: d.active !== false,
      liaisonOpen: !!(liaison && liaison.open),
      liaisonLabel: liaison ? (liaison.role || liaison.code || null) : null,
      raw: d,
    };
  }).sort((a, b) => a.agentName.localeCompare(b.agentName) || a.teamName.localeCompare(b.teamName));

  const uniqueAgents = new Set(items.map((x) => x.handle));
  const uniqueTeams = new Set(items.filter((x) => x.teamId != null).map((x) => x.teamId));
  const activeLiaisons = items.filter((x) => x.liaisonOpen).length;
  return {
    totalAgents: uniqueAgents.size,
    totalTeams: uniqueTeams.size,
    activeLiaisons,
    items,
  };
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
