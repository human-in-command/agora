// Unit tests for the redesigned Teams & Organization screen (/teams):
// pure helpers, progressive disclosure architecture, removal of agent-lending
// clutter from /teams, CSS color hygiene, and FR/EN i18n parity.
//
// COMMAND (from the repository root):
//   node --test tests/front/teams-screen-redesign.test.mjs

import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

const STATIC = fileURLToPath(new URL('../../web/', import.meta.url));
const P = await import(STATIC + 'js/people-pure.js');
const { setAppLanguage, tn, tp } = await import(STATIC + 'js/i18n-pure.js');

test('normalizePeopleTab defaults to teams and accepts members', () => {
  assert.equal(P.normalizePeopleTab('teams'), 'teams');
  assert.equal(P.normalizePeopleTab('members'), 'members');
  assert.equal(P.normalizePeopleTab('unknown'), 'teams');
  assert.equal(P.normalizePeopleTab(null), 'teams');
});

test('splitInvitations handles both explicit pending state and omitted server state', () => {
  const { pending, past } = P.splitInvitations([
    { id: 1, label: 'Alice' }, // Go server omits state for active pending invitations
    { id: 2, label: 'Bob', state: 'pending' },
    { id: 3, label: 'Carol', state: 'used' },
    { id: 4, label: 'Dave', state: 'revoked' },
  ]);
  assert.deepEqual(pending.map((i) => i.id), [1, 2]);
  assert.deepEqual(past.map((i) => i.id), [3, 4]);
});

test('defaultInviteTeamId prefers default General team and falls back to first team', () => {
  assert.equal(P.defaultInviteTeamId([
    { id: 2, name: 'Studio', is_default: 0 },
    { id: 1, name: 'Général', is_default: 1 },
  ]), '1');
  assert.equal(P.defaultInviteTeamId([
    { id: 5, name: 'Ops', is_default: 0 },
  ]), '5');
  assert.equal(P.defaultInviteTeamId([]), '');
});

test('resolveInvitationTeamName resolves team string or team_id with localized General', () => {
  const teams = [
    { id: 1, name: 'Général', is_default: 1 },
    { id: 2, name: 'Studio', is_default: 0 },
  ];
  assert.equal(P.resolveInvitationTeamName({ team_id: 1 }, teams, 'General'), 'General');
  assert.equal(P.resolveInvitationTeamName({ team_id: 2 }, teams, 'General'), 'Studio');
  assert.equal(P.resolveInvitationTeamName({ team: 'Général' }, teams, 'General'), 'General');
  assert.equal(P.resolveInvitationTeamName({ team: 'Design' }, teams, 'General'), 'Design');
  assert.equal(P.resolveInvitationTeamName({}, teams, 'General'), null);
});

test('formatMemberLabel prefers display_name and falls back to login', () => {
  const map = P.memberLookup([
    { login: 'alice', display_name: 'Alice Martin' },
    { login: 'bob', display_name: '' },
  ]);
  assert.equal(P.formatMemberLabel('alice', map).primary, 'Alice Martin');
  assert.equal(P.formatMemberLabel('bob', map).primary, 'bob');
  assert.equal(P.formatMemberLabel('unknown', map).primary, 'unknown');
});

test('orgSummaryStats counts teams, members, and pending invites for managers only', () => {
  const baseOrg = {
    can_manage: true,
    teams: [{ id: 1 }, { id: 2 }],
    members: [{ login: 'a' }, { login: 'b' }, { login: 'c' }],
    invitations: [{ id: 10 }, { id: 11, state: 'used' }],
  };
  assert.deepEqual(P.orgSummaryStats(baseOrg), {
    teamCount: 2,
    memberCount: 3,
    pendingInviteCount: 1,
  });
  assert.deepEqual(P.orgSummaryStats({ ...baseOrg, can_manage: false }), {
    teamCount: 2,
    memberCount: 3,
    pendingInviteCount: 0,
  });
});

test('permissions helpers guard member removal, org departure, and thread creation', () => {
  const org = {
    can_manage: true,
    my_role: 'admin',
    members: [
      { login: 'owner1', role: 'owner', is_me: false },
      { login: 'admin1', role: 'admin', is_me: true },
      { login: 'member1', role: 'member', is_me: false },
    ],
  };
  assert.equal(P.canManageMember(org, org.members[0]), false); // admin cannot remove owner
  assert.equal(P.canManageMember(org, org.members[1]), false); // cannot remove self
  assert.equal(P.canManageMember(org, org.members[2]), true);
  assert.equal(P.canLeaveOrganization(org), true);
  assert.equal(P.canLeaveOrganization({ ...org, my_role: 'owner' }), false); // last owner

  const team = { id: 1, members: ['owner1', 'member1'] };
  assert.equal(P.canOpenTeamThread(org, team, { login: 'member1' }), true);
  assert.equal(P.canOpenTeamThread(org, team, { login: 'admin1' }), false);
  assert.equal(P.canOpenTeamThread({ ...org, my_role: 'guest' }, team, { login: 'member1' }), false);
});

test('availableInviteRoles includes member, admin, guest and gates owner to owners', () => {
  const roles = ['owner', 'admin', 'member', 'guest'];
  assert.deepEqual(P.availableInviteRoles(roles, false), ['admin', 'member', 'guest']);
  assert.deepEqual(P.availableInviteRoles(roles, true), ['owner', 'admin', 'member', 'guest']);
});

test('people.js removes agent-lending UI and wires 2-tab progressive disclosure + human presence', () => {
  const js = readFileSync(STATIC + 'js/people.js', 'utf8');
  assert.doesNotMatch(js, /\bmyLentAgentsCard\b/);
  assert.doesNotMatch(js, /\bteamAgentsSection\b/);
  assert.doesNotMatch(js, /\ballMyAgents\b/);
  assert.doesNotMatch(js, /\/api\/v3\/ui\/availabilities/);
  assert.doesNotMatch(js, /\/api\/v3\/machines/);

  assert.match(js, /role:\s*'tablist'/);
  assert.match(js, /pp-teams-grid/);
  assert.match(js, /pp-team-manage/);
  assert.match(js, /pp-invite-options/);
  assert.match(js, /pp-more-btn/);
  assert.match(js, /pp-row-menu/);
  assert.match(js, /humanPresenceLine/);
  assert.match(js, /pp-leave-link/);
  assert.match(js, /pp-privacy-note/);
  assert.match(js, /pp-invite-empty-teams/);
  assert.match(js, /needsTeamBeforeInvite/);
  assert.match(js, /pp-team-delete-btn/);
  assert.match(js, /canDeleteTeam/);
  assert.match(js, /\/api\/v3\/ui\/teams\/\$\{team\.id\}/);
  assert.match(js, /\/api\/v3\/ui\/teams\/\$\{team\.id\}\/context-tags/);
  assert.match(js, /filterOrgByContext/);
  assert.match(js, /formatHiddenPeopleNote/);
  assert.match(js, /agora:context-filter/);
  assert.match(js, /rp-ctx-tags/);
  assert.doesNotMatch(js, /people\.none_f/);
});

test('filterOrgByContext hides teams of the other context with their exclusive members, guests and invitations', () => {
  const org = {
    id: 1,
    name: 'Studio',
    can_manage: true,
    teams: [
      { id: 10, name: 'Work Squad', context_tags: ['work'], members: ['me', 'alice', 'shared'] },
      { id: 20, name: 'Home Team', context_tags: ['personal'], members: ['me', 'bob', 'guest1', 'shared'] },
      { id: 30, name: 'Hybrid', context_tags: ['personal', 'work'], members: ['me', 'carol'] },
      { id: 40, name: 'General', context_tags: [], members: ['me', 'dave'] },
    ],
    members: [
      { login: 'me', role: 'owner', is_me: true },
      { login: 'alice', role: 'member', is_me: false },
      { login: 'bob', role: 'member', is_me: false },
      { login: 'guest1', role: 'guest', is_me: false },
      { login: 'shared', role: 'member', is_me: false },
      { login: 'carol', role: 'member', is_me: false },
      { login: 'dave', role: 'member', is_me: false },
      { login: 'unassigned', role: 'member', is_me: false },
    ],
    invitations: [
      { id: 1, team_id: 10, team: 'Work Squad', label: 'Work hire' },
      { id: 2, team_id: 20, team: 'Home Team', label: 'Home guest' },
      { id: 3, team_id: null, team: 'Home Team', label: 'Named home invite' },
      { id: 4, team_id: null, label: 'Org invite' },
    ],
  };

  // Both: untouched reference.
  const both = P.filterOrgByContext(org, { work: true, personal: true });
  assert.equal(both.org, org);
  assert.equal(both.hiddenTeams, 0);
  assert.equal(both.hiddenMembers, 0);

  // Work mode: Home Team leaves with its exclusive members/guests (bob, guest1) and invitations.
  const work = P.filterOrgByContext(org, { work: true, personal: false });
  assert.deepEqual(work.org.teams.map((t) => t.id), [10, 30, 40]);
  assert.equal(work.hiddenTeams, 1);
  assert.deepEqual(work.org.members.map((m) => m.login), ['me', 'alice', 'shared', 'carol', 'dave', 'unassigned']);
  assert.equal(work.hiddenMembers, 2);
  assert.deepEqual(work.org.invitations.map((i) => i.id), [1, 4]);

  // Personal mode: Work Squad leaves with its exclusive member (alice) and invitation.
  const personal = P.filterOrgByContext(org, { work: false, personal: true });
  assert.deepEqual(personal.org.teams.map((t) => t.id), [20, 30, 40]);
  assert.equal(personal.hiddenTeams, 1);
  assert.deepEqual(personal.org.members.map((m) => m.login), ['me', 'bob', 'guest1', 'shared', 'carol', 'dave', 'unassigned']);
  assert.equal(personal.hiddenMembers, 1);
  assert.deepEqual(personal.org.invitations.map((i) => i.id), [2, 3, 4]);
});

test('formatHiddenPeopleNote reports both hidden teams and hidden members in FR and EN', () => {
  setAppLanguage('fr');
  assert.equal(P.formatHiddenPeopleNote(0, 0, 'Pro', tn, tp), '');
  assert.equal(P.formatHiddenPeopleNote(1, 0, 'Pro', tn, tp), ' · 1 équipe masquée (filtre Pro)');
  assert.equal(P.formatHiddenPeopleNote(1, 2, 'Pro', tn, tp), ' · 1 équipe masquée, 2 membres masqués (filtre Pro)');
  assert.equal(P.formatHiddenPeopleNote(2, 1, 'Perso', tn, tp), ' · 2 équipes masquées, 1 membre masqué (filtre Perso)');

  setAppLanguage('en');
  assert.equal(P.formatHiddenPeopleNote(0, 0, 'Work', tn, tp), '');
  assert.equal(P.formatHiddenPeopleNote(1, 0, 'Work', tn, tp), ' · 1 team hidden (Work filter)');
  assert.equal(P.formatHiddenPeopleNote(1, 2, 'Work', tn, tp), ' · 1 team hidden, 2 members hidden (Work filter)');
  assert.equal(P.formatHiddenPeopleNote(2, 1, 'Personal', tn, tp), ' · 2 teams hidden, 1 member hidden (Personal filter)');
  setAppLanguage('fr');
});

test('needsTeamBeforeInvite detects organizations with 0 teams', () => {
  assert.equal(P.needsTeamBeforeInvite(null), true);
  assert.equal(P.needsTeamBeforeInvite({ teams: [] }), true);
  assert.equal(P.needsTeamBeforeInvite({ teams: [{ id: 3, name: 'Studio' }] }), false);
});

test('teamThreadCount and canDeleteTeam enforce manager role and 0 threads', () => {
  const managerOrg = { can_manage: true, my_role: 'owner' };
  const memberOrg = { can_manage: false, my_role: 'member' };

  assert.equal(P.teamThreadCount({ id: 1, thread_count: 0 }), 0);
  assert.equal(P.teamThreadCount({ id: 1, thread_count: 3 }), 3);
  assert.equal(P.teamThreadCount({ id: 1 }), 0);
  assert.equal(P.teamThreadCount({ id: 1, thread_count: -2 }), 0);

  assert.equal(P.canDeleteTeam(managerOrg, { id: 1, thread_count: 0 }), true);
  assert.equal(P.canDeleteTeam(managerOrg, { id: 1 }), true);
  assert.equal(P.canDeleteTeam(managerOrg, { id: 1, thread_count: 1 }), false);
  assert.equal(P.canDeleteTeam(memberOrg, { id: 1, thread_count: 0 }), false);
  assert.equal(P.canDeleteTeam(managerOrg, null), false);
});

test('people.css enforces Editorial variable hygiene and 2-column responsive grid', () => {
  const css = readFileSync(STATIC + 'css/people.css', 'utf8');
  // Strip comments before checking for raw hex or rgba() color literals.
  const stripped = css.replace(/\/\*[\s\S]*?\*\//g, '');
  assert.doesNotMatch(stripped, /#[0-9a-fA-F]{3,8}\b/);
  assert.doesNotMatch(stripped, /\brgba?\s*\(\s*\d/);
  assert.match(css, /\.pp-teams-grid/);
  assert.match(css, /repeat\(2,\s*minmax\(0,\s*1fr\)\)/);
  assert.match(css, /\.pp-tabs/);
  assert.match(css, /\.pp-row-menu/);
  assert.match(css, /rgb\(var\(--human-rgb\)\)/);
});

test('new Teams screen i18n keys exist in both FR and EN', () => {
  const keys = [
    'people.cta_new_team',
    'people.cta_invite',
    'people.tabs_aria',
    'people.tab_teams',
    'people.tab_members',
    'people.team_member_badge',
    'people.team_open_thread_short',
    'people.team_manage',
    'people.team_manage_close',
    'people.team_default_note',
    'people.team_invite_copy',
    'people.new_team_title',
    'people.invite_generate',
    'people.invite_options',
    'people.invite_team_default',
    'people.invite_team',
    'people.invite_need_team',
    'people.private_space_note',
    'people.team_delete',
    'people.team_delete_confirm',
    'people.team_delete_not_empty',
    'people.revoke',
    'people.close',
    'people.context_hidden_teams_one',
    'people.context_hidden_teams_many',
    'people.context_hidden_members_one',
    'people.context_hidden_members_many',
    'people.context_hidden_filter',
    'people.context_hidden_empty',
  ];
  for (const lang of ['fr', 'en']) {
    setAppLanguage(lang);
    for (const key of keys) {
      const val = tp(key);
      assert.ok(val && val !== key, `Missing ${lang} translation for ${key}`);
    }
  }
  setAppLanguage('fr');
});
