/*
 * Pure helpers for the Teams & Organization screen (/teams).
 * No DOM access: tested directly under Node.
 */

import { isFiltering, matchesContextFilter } from './context-filter-pure.js';

export const PEOPLE_TABS = Object.freeze(['teams', 'members']);

/** Normalize the active tab name to one of the two supported tabs. */
export function normalizePeopleTab(tab) {
  return tab === 'members' ? 'members' : 'teams';
}

/** True when an invitation is still pending (handles both explicit state and server-filtered lists). */
export function isPendingInvitation(inv) {
  if (!inv) return false;
  return !inv.state || inv.state === 'pending';
}

/** Partition invitations into pending and historical buckets. */
export function splitInvitations(invitations) {
  const pending = [];
  const past = [];
  for (const inv of invitations || []) {
    if (!inv) continue;
    if (isPendingInvitation(inv)) pending.push(inv);
    else past.push(inv);
  }
  return { pending, past };
}

/** Format a team name, localizing the default General team when untouched. */
export function displayTeamName(team, generalLabel = 'General') {
  if (!team) return '';
  if (team.is_default && (team.name === 'Général' || team.name === 'General')) {
    return generalLabel;
  }
  return team.name || '';
}

/** Resolve the team label for an invitation record (supports team name or team_id). */
export function resolveInvitationTeamName(inv, teams, generalLabel = 'General') {
  if (!inv) return null;
  if (inv.team) {
    if (inv.team === 'Général' || inv.team === 'General') {
      const def = (teams || []).find((t) => t && t.is_default);
      if (def && def.name === inv.team) return generalLabel;
    }
    return inv.team;
  }
  if (inv.team_id != null) {
    const found = (teams || []).find((t) => t && Number(t.id) === Number(inv.team_id));
    if (found) return displayTeamName(found, generalLabel);
  }
  return null;
}

/** Pick the default team id for the 1-click invite flow (prefers the default General team). */
export function defaultInviteTeamId(teams) {
  const list = teams || [];
  const def = list.find((t) => t && t.is_default);
  if (def && def.id != null) return String(def.id);
  const first = list.find((t) => t && t.id != null);
  return first ? String(first.id) : '';
}

/** Build a lookup map login -> member object for an organization. */
export function memberLookup(members) {
  const map = new Map();
  for (const m of members || []) {
    if (m && m.login) map.set(m.login, m);
  }
  return map;
}

/** Resolve a readable human label for a team member login. */
export function formatMemberLabel(login, membersMap) {
  const m = membersMap ? membersMap.get(login) : null;
  if (m && m.display_name && m.display_name.trim()) {
    return { primary: m.display_name.trim(), login: m.login, member: m };
  }
  return { primary: login || '', login: login || '', member: m || null };
}

/** Summary counts for the organization header and tab badges. */
export function orgSummaryStats(org) {
  const teams = (org && org.teams) || [];
  const members = (org && org.members) || [];
  const { pending } = splitInvitations(org && org.invitations);
  return {
    teamCount: teams.length,
    memberCount: members.length,
    pendingInviteCount: org && org.can_manage ? pending.length : 0,
  };
}

/** True when the current manager is allowed to remove or disable this member. */
export function canManageMember(org, member) {
  if (!org || !org.can_manage || !member || member.is_me) return false;
  return member.role !== 'owner' || org.my_role === 'owner';
}

/** True when the current user can leave the organization (last owner cannot leave). */
export function canLeaveOrganization(org) {
  if (!org) return false;
  const owners = (org.members || []).filter((m) => m && m.role === 'owner').length;
  return !(org.my_role === 'owner' && owners <= 1);
}

/** True when the current user can start a team thread from this team card. */
export function canOpenTeamThread(org, team, me) {
  if (!org || org.my_role === 'guest' || !team || !me || !me.login) return false;
  return Array.isArray(team.members) && team.members.includes(me.login);
}

/** Filter invite role options for the optional role selector in the invite drawer. */
export function availableInviteRoles(roles, isOwner) {
  const list = Array.isArray(roles) && roles.length ? roles : ['owner', 'admin', 'member', 'guest'];
  return list.filter((r) => isOwner || r !== 'owner');
}

/** True when the organization has no teams yet and must create one before inviting. */
export function needsTeamBeforeInvite(org) {
  return !org || !Array.isArray(org.teams) || org.teams.length === 0;
}

/** Return the non-negative thread count reported for a team (defaults to 0). */
export function teamThreadCount(team) {
  const n = Number((team && team.thread_count) || 0);
  return Number.isFinite(n) && n > 0 ? Math.floor(n) : 0;
}

/** True when the current manager can safely delete this team (must have 0 threads). */
export function canDeleteTeam(org, team) {
  if (!org || !org.can_manage || !team || team.id == null) return false;
  return teamThreadCount(team) === 0;
}

/**
 * Filters an organization's teams, members (including guests) and invitations under the
 * active Work / Personal context filter:
 * - teams labelled only for the other context are hidden;
 * - members and guests who belong ONLY to hidden teams are hidden (always keeps `is_me`
 *   and members not assigned to any team);
 * - invitations targeting a hidden team are hidden.
 * Returns `{ org, hiddenTeams, hiddenMembers }` without mutating `org`.
 */
export function filterOrgByContext(org, filter) {
  if (!org || !isFiltering(filter)) {
    return { org, hiddenTeams: 0, hiddenMembers: 0 };
  }
  const rawTeams = Array.isArray(org.teams) ? org.teams : [];
  const visibleTeams = [];
  const hiddenTeamsList = [];
  const hiddenTeamIds = new Set();
  const hiddenTeamNames = new Set();
  const inVisibleTeam = new Set();
  const inHiddenTeam = new Set();

  for (const team of rawTeams) {
    if (!team) continue;
    if (matchesContextFilter(team.context_tags, filter)) {
      visibleTeams.push(team);
      for (const login of team.members || []) inVisibleTeam.add(login);
    } else {
      hiddenTeamsList.push(team);
      if (team.id != null) hiddenTeamIds.add(Number(team.id));
      if (team.name) hiddenTeamNames.add(team.name);
      for (const login of team.members || []) inHiddenTeam.add(login);
    }
  }

  const rawMembers = Array.isArray(org.members) ? org.members : [];
  const visibleMembers = rawMembers.filter((m) => {
    if (!m) return false;
    if (m.is_me) return true;
    if (inHiddenTeam.has(m.login) && !inVisibleTeam.has(m.login)) return false;
    return true;
  });

  const rawInvitations = Array.isArray(org.invitations) ? org.invitations : [];
  const visibleInvitations = rawInvitations.filter((inv) => {
    if (!inv) return false;
    if (inv.team_id != null && hiddenTeamIds.has(Number(inv.team_id))) return false;
    if (inv.team_id == null && inv.team && hiddenTeamNames.has(inv.team)) return false;
    return true;
  });

  const hiddenTeams = hiddenTeamsList.length;
  const hiddenMembers = rawMembers.length - visibleMembers.length;
  if (hiddenTeams === 0 && hiddenMembers === 0 && visibleInvitations.length === rawInvitations.length) {
    return { org, hiddenTeams: 0, hiddenMembers: 0 };
  }
  return {
    org: {
      ...org,
      teams: visibleTeams,
      members: visibleMembers,
      invitations: visibleInvitations,
    },
    hiddenTeams,
    hiddenMembers,
  };
}

/**
 * Formats the header suffix counting teams and members hidden by the active context filter.
 * Returns '' when nothing is hidden.
 */
export function formatHiddenPeopleNote(hiddenTeams, hiddenMembers, modeLabel, tn, tp) {
  const parts = [];
  if (hiddenTeams > 0) parts.push(tn('people.context_hidden_teams', hiddenTeams));
  if (hiddenMembers > 0) parts.push(tn('people.context_hidden_members', hiddenMembers));
  if (!parts.length) return '';
  return ` · ${parts.join(', ')} (${tp('people.context_hidden_filter', { mode: modeLabel })})`;
}
