/*
 * Agora v2 — interface, people.js:
 * the Teams & Organization screen (/teams) and the arrival screen of a guest.
 *
 * Progressive disclosure layout (3 levels):
 * - Level 1 (landing): single-line organization header (+ New team, + Invite) and
 *   a 2-tab bar separating daily usage (Teams grid) from administration (Members & Access).
 * - Level 2 (on click): inline team management drawer, + New team drawer, and 1-click
 *   + Invite link drawer (with optional email/role collapsed by default).
 * - Level 3 (Members & Access tab): member directory with human presence and per-row
 *   overflow menu for destructive actions, pending invitations, collapsed former members,
 *   and a discreet Leave organization link.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { $, api, call, clear, errorBox, h, navigate, tag, when } from './core.js';
import { currentContextFilter } from './context-filter.js';
import { cleanTags, contextLabels, contextMode, contextTagLabel, nextTags, tagPills } from './context-filter-pure.js';
import { stamp } from './state.js';
import { openNewThread } from './participant-picker.js';
import { defaultOrganization, missedTick } from './core-pure.js';
import { CODE_MAX, codeMatches } from './logins-pure.js';
import { humanPresenceLine } from './human-presence-pure.js';
import {
  availableInviteRoles,
  canDeleteTeam,
  canLeaveOrganization,
  canManageMember,
  canOpenTeamThread,
  defaultInviteTeamId,
  displayTeamName,
  filterOrgByContext,
  formatHiddenPeopleNote,
  formatMemberLabel,
  memberLookup,
  needsTeamBeforeInvite,
  normalizePeopleTab,
  orgSummaryStats,
  resolveInvitationTeamName,
  splitInvitations,
  teamThreadCount,
} from './people-pure.js';
import { tn, tp } from './i18n-pure.js';
import { t } from './i18n.js';

const roleLabel = (r) => t('people.role_' + r) || r;
const ROLE = new Proxy({}, { get: (_, k) => roleLabel(String(k)) });
const STATE = new Proxy({}, { get: (_, k) => t('people.state_' + String(k)) || String(k) });
const isSyntheticEmail = (e) => typeof e === 'string' && e.endsWith('@agora.local');

let chosen = null;           // active organization id
let activeTab = 'teams';     // 'teams' | 'members'
let openDrawer = null;       // null | 'new-team' | 'invite'
let managingTeamId = null;   // team id currently expanded for Level 2 management
let showsCode = null;        // { org, code, lien, role, label, email, expires_at, autoCopied }
let lastPayload = null;      // last GET /api/v3/ui/people payload for instant local UI toggles
const recentInviteLinks = new Map(); // invitation id -> one-time link created in this session

let menuDismissBound = false;

function closeAllRowMenus() {
  const root = $('#view-personnes');
  if (!root) return;
  for (const menu of root.querySelectorAll('.pp-row-menu:not([hidden])')) {
    menu.hidden = true;
  }
  for (const btn of root.querySelectorAll('.pp-more-btn[aria-expanded="true"]')) {
    btn.setAttribute('aria-expanded', 'false');
  }
}

function ensureMenuDismissListeners() {
  if (menuDismissBound) return;
  menuDismissBound = true;
  document.addEventListener('click', (ev) => {
    if (!ev.target || !ev.target.closest || !ev.target.closest('.pp-more-wrap')) {
      closeAllRowMenus();
    }
  });
  document.addEventListener('keydown', (ev) => {
    if (ev.key === 'Escape') closeAllRowMenus();
  });
}

// -- the "Teams & Organization" screen ---------------------------------------------------

/**
 * `opts`: the options of `api` (`{delaiMs}`, the timeout of a poll), carried by the 20 s
 * tick only.
 */
export async function loadPeople(opts) {
  const el = $('#view-personnes');
  let v;
  try {
    v = await api('GET', '/api/v3/ui/people', undefined, opts);
  } catch (e) {
    if (missedTick(e)) return; // a missed tick: the view stays, the next one starts again
    if (e.status !== 401) clear(el).appendChild(errorBox(e));
    return;
  }
  lastPayload = v;
  renderPeople(v);
}

function rerenderLocal() {
  if (lastPayload) renderPeople(lastPayload);
}

function renderPeople(v) {
  ensureMenuDismissListeners();
  const el = $('#view-personnes');
  const ctxFilter = currentContextFilter();
  const mine = (v.organizations || []).filter((o) => o.my_role);
  const others = (v.organizations || []).filter((o) => !o.my_role);
  if (!mine.some((o) => o.id === chosen)) {
    chosen = (defaultOrganization(mine) || {}).id ?? null;
    openDrawer = null;
    managingTeamId = null;
  }
  const rawOrg = mine.find((o) => o.id === chosen);
  const scoped = rawOrg ? filterOrgByContext(rawOrg, ctxFilter) : { org: null, hiddenTeams: 0, hiddenMembers: 0 };
  const org = scoped.org;
  if (org && !org.can_manage) {
    openDrawer = null;
    managingTeamId = null;
  }
  if (org && managingTeamId != null && !(org.teams || []).some((team) => team.id === managingTeamId)) {
    managingTeamId = null;
  }
  activeTab = normalizePeopleTab(activeTab);

  clear(el);
  if (showsCode) el.appendChild(codeCard());
  if (mine.length > 1) {
    el.appendChild(h('div', { class: 'filters pp-orgs', role: 'group', 'aria-label': tp('people.org_aria') },
      mine.map((o) => {
        const tabOrg = filterOrgByContext(o, ctxFilter).org;
        return h('button', {
          class: `chip pp-org-tab${o.id === chosen ? ' on' : ''}`,
          type: 'button',
          onclick: () => {
            chosen = o.id;
            openDrawer = null;
            managingTeamId = null;
            rerenderLocal();
          },
        },
        h('span', { class: 'pp-org-tab-name', text: o.name }),
        h('span', {
          class: 'pp-org-tab-meta',
          text: `${tn('people.teams', (tabOrg.teams || []).length)} · ${tn('people.members', (tabOrg.members || []).length)}`,
        }));
      })));
  }
  if (org) {
    el.appendChild(organisationView(org, v, {
      hiddenTeams: scoped.hiddenTeams,
      hiddenMembers: scoped.hiddenMembers,
      ctxFilter,
      rawOrg,
    }));
  } else el.appendChild(h('div', { class: 'empty', text: t('people.no_org') }));
  if (v.platform_admin) el.appendChild(platformView(others));
}

function organisationView(o, v, ctx = {}) {
  const hiddenTeams = ctx.hiddenTeams || 0;
  const hiddenMembers = ctx.hiddenMembers || 0;
  const ctxFilter = ctx.ctxFilter || currentContextFilter();
  const rawOrg = ctx.rawOrg || o;
  const stats = orgSummaryStats(o);
  const drawer = o.can_manage && openDrawer === 'new-team'
    ? newTeamDrawer(o)
    : o.can_manage && openDrawer === 'invite'
      ? inviteDrawer(o, v.roles, o.my_role === 'owner')
      : null;

  const panel = activeTab === 'members'
    ? membersTabView(o, rawOrg)
    : teamsTabView(o, v.me, hiddenTeams, ctxFilter);

  return h('div', { class: 'pp-org' },
    organisationHeader(o, stats, hiddenTeams, hiddenMembers, ctxFilter),
    drawer,
    organisationTabs(stats),
    h('div', { class: 'pp-tab-panel', role: 'tabpanel' }, panel));
}

/**
 * Level 1 header: single-line organization banner with title (Fraunces in Editorial),
 * role badge, inline rename toggle, summary counts, and progressive-disclosure CTA buttons.
 */
function organisationHeader(o, stats, hiddenTeams = 0, hiddenMembers = 0, ctxFilter = null) {
  const msg = state();
  const name = h('input', {
    type: 'text',
    maxlength: '100',
    autocomplete: 'off',
    'aria-label': tp('people.new_org_name_aria'),
  });
  let form = null;

  const hiddenSuffix = formatHiddenPeopleNote(
    hiddenTeams,
    hiddenMembers,
    contextLabels()[contextMode(ctxFilter)],
    tn,
    tp,
  );
  const statsText = `${tn('people.teams', stats.teamCount)} · ${tn('people.members', stats.memberCount)}${hiddenSuffix}`;
  const titleRow = h('div', { class: 'pp-org-title-row' },
    h('h1', { class: 'pp-org-title', text: o.name }),
    tag(ROLE[o.my_role] || o.my_role, 'pp-role'),
    o.can_manage ? h('button', {
      class: 'link pp-rename',
      type: 'button',
      text: t('people.rename'),
      onclick: () => {
        titleRow.hidden = true;
        form.hidden = false;
        name.value = o.name;
        name.focus();
        name.select();
      },
    }) : null);

  const headerMain = h('div', { class: 'pp-org-head-main' },
    titleRow,
    h('p', { class: 'pp-org-stats faint' },
      h('span', { text: statsText }),
      h('span', { class: 'pp-org-stamp', text: ` · ${stamp()}` })),
    h('p', { class: 'pp-privacy-note faint', text: tp('people.private_space_note') }));

  if (o.can_manage) {
    const close = () => { form.hidden = true; titleRow.hidden = false; clear(msg); };
    const go = async () => {
      const n = name.value.trim();
      if (!n) { name.focus(); return; }
      if (n === o.name) { close(); return; }
      try { await api('PATCH', `/api/v3/ui/organizations/${o.id}`, { name: n }); loadPeople(); }
      catch (e) { if (e.status !== 401) say(msg, e); }
    };
    name.addEventListener('keydown', (ev) => {
      if (ev.key === 'Enter') { ev.preventDefault(); go(); }
      if (ev.key === 'Escape') { ev.preventDefault(); close(); }
    });
    form = h('div', { class: 'pp-form pp-renaming', hidden: true },
      h('div', { class: 'field pp-field' }, name),
      h('button', { class: 'btn small primary', type: 'button', text: tp('people.do_rename'), onclick: go }),
      h('button', { class: 'btn small', type: 'button', text: tp('people.cancel'), onclick: close }),
      msg);
    headerMain.insertBefore(form, headerMain.lastChild);
  }

  const actions = o.can_manage ? h('div', { class: 'pp-org-actions' },
    h('button', {
      class: `btn small${openDrawer === 'new-team' ? ' active' : ''}`,
      type: 'button',
      'aria-expanded': String(openDrawer === 'new-team'),
      text: tp('people.cta_new_team'),
      onclick: () => {
        openDrawer = openDrawer === 'new-team' ? null : 'new-team';
        rerenderLocal();
        if (openDrawer === 'new-team') {
          const inp = $('#view-personnes .pp-drawer-team input');
          if (inp) inp.focus();
        }
      },
    }),
    h('button', {
      class: `btn small primary${openDrawer === 'invite' ? ' active' : ''}`,
      type: 'button',
      'aria-expanded': String(openDrawer === 'invite'),
      text: tp('people.cta_invite'),
      onclick: () => {
        openDrawer = openDrawer === 'invite' ? null : 'invite';
        rerenderLocal();
      },
    })) : null;

  return h('header', { class: 'pp-org-head' }, headerMain, actions);
}

/**
 * 2-tab navigation separating daily team usage from administration.
 */
function organisationTabs(stats) {
  const tabBtn = (id, label, count, pendingCount = 0) => h('button', {
    class: `pp-tab${activeTab === id ? ' on' : ''}`,
    type: 'button',
    role: 'tab',
    'data-tab': id,
    'aria-selected': String(activeTab === id),
    onclick: () => {
      if (activeTab === id) return;
      activeTab = id;
      rerenderLocal();
    },
  },
  h('span', { class: 'pp-tab-label', text: label }),
  h('span', { class: 'pp-tab-count', text: String(count) }),
  pendingCount > 0 ? h('span', {
    class: 'pp-tab-pending',
    title: tn('people.pending', pendingCount),
    text: `+${pendingCount}`,
  }) : null);

  return h('nav', { class: 'pp-tabs', role: 'tablist', 'aria-label': tp('people.tabs_aria') },
    tabBtn('teams', tp('people.tab_teams'), stats.teamCount),
    tabBtn('members', tp('people.tab_members'), stats.memberCount, stats.pendingInviteCount));
}

// -- Level 2 drawers (+ New team, + Invite) ----------------------------------------------

function newTeamDrawer(o) {
  const msg = state();
  const name = h('input', {
    type: 'text',
    maxlength: '100',
    autocomplete: 'off',
    placeholder: tp('people.team_name'),
    'aria-label': tp('people.team_name_aria'),
  });
  const submitBtn = h('button', {
    class: 'btn small primary',
    type: 'button',
    text: tp('people.team_create'),
  });
  const go = async () => {
    const trimmed = name.value.trim();
    if (!trimmed) { name.focus(); return; }
    submitBtn.disabled = true;
    try {
      await api('POST', `/api/v3/ui/organizations/${o.id}/teams`, { name: trimmed });
      openDrawer = null;
      activeTab = 'teams';
      await loadPeople();
    } catch (e) {
      submitBtn.disabled = false;
      if (e.status !== 401) say(msg, e);
    }
  };
  submitBtn.addEventListener('click', go);
  name.addEventListener('keydown', (ev) => {
    if (ev.key === 'Enter') { ev.preventDefault(); go(); }
    if (ev.key === 'Escape') { ev.preventDefault(); openDrawer = null; rerenderLocal(); }
  });

  return h('section', { class: 'card pp-drawer pp-drawer-team', 'aria-label': tp('people.new_team_title') },
    h('div', { class: 'pp-drawer-head' },
      h('span', { class: 'pp-title', text: tp('people.new_team_title') }),
      h('button', {
        class: 'link pp-drawer-close',
        type: 'button',
        text: tp('people.close'),
        onclick: () => { openDrawer = null; rerenderLocal(); },
      })),
    h('div', { class: 'pp-drawer-row' },
      h('div', { class: 'field pp-field' }, name),
      submitBtn),
    msg);
}

/**
 * Simplified + Invite drawer: requires an explicit target team (never silently adding
 * invited members to a default team). When the organization has 0 teams, prompts to
 * create a team inline first before generating an invitation link.
 */
function inviteDrawer(o, roles, isOwner) {
  const msg = state();
  const drawerHead = h('div', { class: 'pp-drawer-head' },
    h('span', { class: 'pp-title', text: tp('people.invite_title', { org: o.name }) }),
    h('button', {
      class: 'link pp-drawer-close',
      type: 'button',
      text: tp('people.close'),
      onclick: () => { openDrawer = null; rerenderLocal(); },
    }));

  if (needsTeamBeforeInvite(o)) {
    const teamName = h('input', {
      type: 'text',
      maxlength: '100',
      autocomplete: 'off',
      placeholder: tp('people.team_name'),
      'aria-label': tp('people.team_name_aria'),
    });
    const createBtn = h('button', {
      class: 'btn small primary',
      type: 'button',
      text: tp('people.team_create'),
    });
    const createFirstTeam = async () => {
      const trimmed = teamName.value.trim();
      if (!trimmed) { teamName.focus(); return; }
      createBtn.disabled = true;
      try {
        await api('POST', `/api/v3/ui/organizations/${o.id}/teams`, { name: trimmed });
        openDrawer = 'invite';
        await loadPeople();
      } catch (e) {
        createBtn.disabled = false;
        if (e.status !== 401) say(msg, e);
      }
    };
    createBtn.addEventListener('click', createFirstTeam);
    teamName.addEventListener('keydown', (ev) => {
      if (ev.key === 'Enter') { ev.preventDefault(); createFirstTeam(); }
      if (ev.key === 'Escape') { ev.preventDefault(); openDrawer = null; rerenderLocal(); }
    });

    return h('section', { class: 'card pp-drawer pp-drawer-invite pp-invite-empty-teams', 'aria-label': tp('people.invite') },
      drawerHead,
      h('p', { class: 'faint hint pp-invite-need-team', text: tp('people.invite_need_team') }),
      h('div', { class: 'pp-drawer-row' },
        h('div', { class: 'field pp-field' }, teamName),
        createBtn),
      msg);
  }

  const defaultId = defaultInviteTeamId(o.teams);
  const teamSelect = h('select', {
    id: `inv-eq-${o.id}`,
    'aria-label': tp('people.invite_team'),
  },
  o.teams.map((team) => h('option', {
    value: String(team.id),
    text: displayTeamName(team, tp('people.team_general')),
    selected: String(team.id) === defaultId,
  })));

  const allowedRoles = availableInviteRoles(roles, isOwner);
  const roleSelect = h('select', { id: `inv-role-${o.id}` },
    allowedRoles.map((r) => h('option', {
      value: r,
      text: ROLE[r] || r,
      selected: r === 'member',
    })));
  const email = emailField(`inv-email-${o.id}`);
  const forWhom = h('input', {
    id: `inv-pour-${o.id}`,
    type: 'text',
    maxlength: '100',
    autocomplete: 'off',
    placeholder: tp('people.invite_for'),
  });

  const generateBtn = h('button', {
    class: 'btn primary small',
    type: 'button',
    text: tp('people.invite_generate'),
    onclick: () => {
      const selectedTeamId = Number(teamSelect.value);
      if (!selectedTeamId) return;
      invite(o, {
        role: roleSelect.value || 'member',
        team_id: selectedTeamId,
        label: forWhom.value.trim() || null,
        email: email.value.trim() || null,
      }, generateBtn, msg, () => {
        forWhom.value = '';
        email.value = '';
        openDrawer = null;
      }, { autoCopy: true });
    },
  });

  return h('section', { class: 'card pp-drawer pp-drawer-invite', 'aria-label': tp('people.invite') },
    drawerHead,
    h('div', { class: 'pp-invite-quick' },
      h('div', { class: 'field pp-invite-team-field' },
        h('label', { for: `inv-eq-${o.id}`, text: tp('people.invite_team') }),
        teamSelect),
      generateBtn),
    h('p', { class: 'faint hint pp-invite-hint', text: tp('people.invite_no_email_hint') }),
    h('details', { class: 'pp-invite-options' },
      h('summary', { class: 'pp-invite-options-summary', text: tp('people.invite_options') }),
      h('div', { class: 'pp-grid pp-invite-options-body' },
        h('div', { class: 'field' }, h('label', { for: `inv-email-${o.id}`, text: tp('people.email_opt') }), email),
        h('div', { class: 'field' }, h('label', { for: `inv-role-${o.id}`, text: tp('people.role') }), roleSelect),
        h('div', { class: 'field' }, h('label', { for: `inv-pour-${o.id}`, text: tp('people.for') }), forWhom))),
    msg);
}

// -- Tab 1: Teams grid (Level 1 + Level 2 inline Manage) ---------------------------------

async function setTeamContextTags(team, which, msg) {
  const tags = nextTags(team.context_tags, which);
  try {
    const updated = await api('PUT', `/api/v3/ui/teams/${team.id}/context-tags`, { context_tags: tags });
    team.context_tags = cleanTags(updated && updated.context_tags);
    clear(msg);
    rerenderLocal();
  } catch (e) {
    if (e.status !== 401) say(msg, e);
  }
}

function renderTeamContextControl(o, team, msg) {
  if (o.can_manage) {
    return h('span', { class: 'rp-ctx-tags', role: 'group', 'aria-label': contextLabels().team_tag_group },
      ...tagPills(team.context_tags).map((p) => h('button', {
        class: 'rp-ctx-pill' + (p.on ? ' on' : ''),
        type: 'button',
        'aria-pressed': p.on ? 'true' : 'false',
        'data-context-tag': p.tag,
        onclick: (ev) => { ev.stopPropagation(); setTeamContextTags(team, p.tag, msg); },
      }, h('span', { class: 'rp-ctx-check', 'aria-hidden': 'true', text: p.on ? '✓' : '+' }), p.label)));
  }
  const label = contextTagLabel(team.context_tags);
  return label ? h('span', { class: 'dp-ctx', title: contextLabels().team_tag_group, text: label }) : null;
}

function teamsTabView(o, me, hiddenTeams = 0, ctxFilter = null) {
  const guests = new Set((o.members || []).filter((m) => m.role === 'guest').map((m) => m.login));
  const membersMap = memberLookup(o.members);
  const iAmGuest = o.my_role === 'guest';

  const cards = (o.teams || []).map((team) => teamCard(o, team, me, membersMap, guests, iAmGuest));
  const body = cards.length > 0
    ? h('div', { class: 'pp-teams-grid' }, cards)
    : (hiddenTeams > 0
      ? h('div', { class: 'empty', text: tp('people.context_hidden_empty', { mode: contextLabels()[contextMode(ctxFilter)] }) })
      : h('div', { class: 'pp-teams-grid' }, cards));
  return h('div', { class: 'pp-teams-pane' },
    iAmGuest ? h('p', { class: 'hint pp-note-guest', text: tp('people.guest_me') }) : null,
    body);
}

function teamCard(o, team, me, membersMap, guests, iAmGuest) {
  const msg = state();
  const name = displayTeamName(team, tp('people.team_general'));
  const isManaging = o.can_manage && managingTeamId === team.id;
  const isMyTeam = Boolean(me && me.login && (team.members || []).includes(me.login));
  const canOpen = canOpenTeamThread(o, team, me);

  const memberChips = (team.members || []).length
    ? team.members.map((login) => {
      const info = formatMemberLabel(login, membersMap);
      const chipTitle = info.primary !== login ? `${info.primary} (@${login})` : login;
      return h('span', { class: 'pp-member', title: chipTitle },
        h('span', { class: 'pp-member-name', text: info.primary }),
        isManaging && !team.is_default ? h('button', {
          class: 'pp-x',
          type: 'button',
          title: tp('people.team_remove', { login, team: name }),
          'aria-label': tp('people.team_remove', { login, team: name }),
          text: '×',
          onclick: async () => {
            try {
              await api('DELETE', `/api/v3/ui/teams/${team.id}/members/${encodeURIComponent(login)}`);
              loadPeople();
            } catch (e) { if (e.status !== 401) say(msg, e); }
          },
        }) : null);
    })
    : [h('span', { class: 'faint', text: tp('people.nobody') })];

  let manageDrawer = null;
  if (isManaging) {
    const outside = (o.members || []).filter((m) => !(team.members || []).includes(m.login));
    const addControl = !team.is_default && outside.length ? (() => {
      const sel = h('select', { 'aria-label': tp('people.team_add_aria', { team: name }) },
        h('option', { value: '', text: tp('ppl.add') }),
        outside.map((m) => {
          const label = m.display_name && m.display_name.toLowerCase() !== m.login
            ? `${m.display_name} (${m.login})` : m.login;
          return h('option', { value: m.login, text: label });
        }));
      sel.addEventListener('change', async () => {
        if (!sel.value) return;
        try {
          await api('POST', `/api/v3/ui/teams/${team.id}/members`, { login: sel.value });
          loadPeople();
        } catch (e) { if (e.status !== 401) say(msg, e); }
      });
      return h('div', { class: 'pp-add' }, sel);
    })() : null;

    const copyInviteBtn = h('button', {
      class: 'btn small',
      type: 'button',
      text: tp('people.team_invite_copy'),
      title: tp('people.team_invite_link_tip'),
      onclick: () => invite(
        o,
        { role: 'member', team_id: team.id, label: name },
        copyInviteBtn,
        msg,
        () => {},
        { autoCopy: true },
      ),
    });

    const threadCount = teamThreadCount(team);
    const deletable = canDeleteTeam(o, team);
    const del = deletable ? confirm(
      tp('people.team_delete'),
      tp('people.team_delete_confirm', { team: name }),
      async () => {
        await api('DELETE', `/api/v3/ui/teams/${team.id}`);
        managingTeamId = null;
      },
    ) : null;
    const deleteBtn = deletable ? h('button', {
      class: 'link pp-team-delete-btn',
      type: 'button',
      text: tp('people.team_delete'),
      onclick: () => del.open(),
    }) : h('button', {
      class: 'link pp-team-delete-btn',
      type: 'button',
      disabled: true,
      title: tp('people.team_delete_not_empty', { n: threadCount }),
      text: tp('people.team_delete'),
    });

    manageDrawer = h('div', { class: 'pp-team-manage' },
      team.is_default ? h('p', { class: 'faint pp-team-default-note', text: tp('people.team_default_note') }) : null,
      addControl,
      h('div', { class: 'pp-team-manage-actions' }, copyInviteBtn, deleteBtn),
      del ? del.bande : null,
      del ? del.msg : null);
  }

  const openThreadBtn = canOpen ? h('button', {
    class: 'btn small',
    type: 'button',
    text: tp('people.team_open_thread_short'),
    title: tp('people.team_open_thread_tip'),
    onclick: () => {
      navigate('/fils');
      openNewThread({ teamId: team.id });
    },
  }) : null;

  const manageBtn = o.can_manage ? h('button', {
    class: `link pp-team-manage-btn${isManaging ? ' on' : ''}`,
    type: 'button',
    'aria-expanded': String(isManaging),
    'aria-label': tp('people.team_manage_aria', { team: name }),
    text: isManaging ? tp('people.team_manage_close') : tp('people.team_manage'),
    onclick: () => {
      managingTeamId = isManaging ? null : team.id;
      rerenderLocal();
    },
  }) : null;

  const guestNote = !iAmGuest && (team.members || []).some((l) => guests.has(l))
    ? h('div', {
      class: 'faint pp-note-guest',
      text: tp('people.guest_in_team', { noms: team.members.filter((l) => guests.has(l)).join(', ') }),
    }) : null;

  return h('article', { class: `card pp-team-card${isManaging ? ' managing' : ''}` },
    h('div', { class: 'pp-team-head' },
      h('div', { class: 'pp-team-title' },
        h('h2', { class: 'pp-team-name', text: name }),
        h('span', { class: 'pp-team-count', text: tn('people.members', (team.members || []).length) }),
        team.is_default ? h('span', { class: 'faint pp-team-default-tag', text: tp('people.whole_org') }) : null,
        isMyTeam ? h('span', { class: 'pp-team-mine', text: tp('people.team_member_badge') }) : null),
      renderTeamContextControl(o, team, msg)),
    h('div', { class: 'pp-members' }, memberChips),
    guestNote,
    manageDrawer,
    msg,
    (openThreadBtn || manageBtn) ? h('footer', { class: 'pp-team-foot' }, openThreadBtn, manageBtn) : null);
}

// -- Tab 2: Members & Access (Level 3) ---------------------------------------------------

function membersTabView(o, rawOrg = o) {
  const { pending, past } = splitInvitations(o.invitations);
  const blocks = [membersCard(o)];
  if (o.can_manage && (pending.length > 0 || past.length > 0)) {
    blocks.push(invitationsCard(o, pending, past));
  }
  if (o.can_manage && (o.former || []).length > 0) {
    blocks.push(withdrawnCard(o));
  }
  if (canLeaveOrganization(rawOrg)) {
    blocks.push(leaveCard(o));
  }
  return h('div', { class: 'pp-members-pane' }, blocks);
}

/**
 * Per-row overflow menu button (`⋯`) hiding destructive actions from the default scan.
 */
function rowOverflowMenu(ariaLabel, items) {
  const valid = items.filter(Boolean);
  if (!valid.length) return null;
  const menu = h('div', { class: 'pp-row-menu', role: 'menu', hidden: true });
  const btn = h('button', {
    class: 'pp-more-btn',
    type: 'button',
    'aria-label': ariaLabel,
    'aria-haspopup': 'menu',
    'aria-expanded': 'false',
    text: '⋯',
    onclick: (ev) => {
      ev.stopPropagation();
      const willOpen = menu.hidden;
      closeAllRowMenus();
      menu.hidden = !willOpen;
      btn.setAttribute('aria-expanded', String(willOpen));
    },
  });
  for (const item of valid) {
    menu.appendChild(h('button', {
      class: `pp-row-menu-item${item.danger ? ' danger' : ''}`,
      type: 'button',
      role: 'menuitem',
      text: item.label,
      onclick: (ev) => {
        ev.stopPropagation();
        closeAllRowMenus();
        item.onSelect();
      },
    }));
  }
  return h('div', { class: 'pp-more-wrap' }, btn, menu);
}

/**
 * Build confirmation strip + trigger callback for disabling/reactivating an account.
 */
function accountActionSpec(o, c) {
  const filePath = (what) => `/api/v3/ui/organizations/${o.id}/accounts/${encodeURIComponent(c.login)}/${what}`;
  if (c.state === 'suspended') {
    const msg = state();
    return {
      menuItem: {
        label: tp('people.enable'),
        danger: false,
        onSelect: async () => {
          try { await api('POST', filePath('enable')); loadPeople(); }
          catch (e) { if (e.status !== 401) say(msg, e); }
        },
      },
      plein: msg,
    };
  }
  const k = confirm(tp('people.disable'),
    tp('people.disable_text', { login: c.login }),
    () => api('POST', filePath('disable')));
  return {
    menuItem: {
      label: tp('people.disable'),
      danger: true,
      onSelect: () => { k.open(); },
    },
    plein: h('div', null, k.bande, k.msg),
  };
}

function membersCard(o) {
  const lines = (o.members || []).map((m) => {
    const manageable = canManageMember(o, m);
    const acc = manageable ? accountActionSpec(o, m) : null;
    const rem = manageable ? confirm(tp('people.remove'),
      tp('people.remove_text', { login: m.login, org: o.name }),
      () => api('DELETE', `/api/v3/ui/organizations/${o.id}/members/${encodeURIComponent(m.login)}`)) : null;

    const overflow = manageable ? rowOverflowMenu(tp('people.member_actions_aria', { login: m.login }), [
      acc ? acc.menuItem : null,
      rem ? { label: tp('people.remove'), danger: true, onSelect: () => rem.open() } : null,
    ]) : null;

    const pres = m.is_me ? null : humanPresenceLine(m.presence);
    const hasDisplay = m.display_name && m.display_name.toLowerCase() !== m.login;

    return h('div', { class: 'pp-line pp-member-row' },
      h('div', { class: 'pp-who' },
        h('span', {
          class: `pp-member-dot${pres && pres.etat === 'online' ? ' online' : ''}`,
          'aria-hidden': 'true',
        }),
        hasDisplay ? h('span', { class: 'pp-member-primary', text: m.display_name }) : null,
        h('span', { class: hasDisplay ? 'mono faint' : 'mono', text: m.login }),
        m.email && !isSyntheticEmail(m.email) ? h('span', { class: 'faint pp-email', text: m.email }) : null,
        m.is_me ? h('span', { class: 'faint', text: tp('people.me') }) : null),
      h('div', { class: 'pp-line-end' },
        pres ? h('span', { class: `pp-presence pp-presence-${pres.etat}`, text: pres.texte }) : null,
        tag(ROLE[m.role] || m.role, m.role === 'owner' ? 'op' : ''),
        m.state === 'suspended' ? tag(tp('people.disabled'), 'archive') : null,
        overflow),
      rem || acc ? h('div', { class: 'pp-full' }, rem ? rem.bande : null, rem ? rem.msg : null, acc ? acc.plein : null) : null);
  });

  return h('section', { class: 'card pp-members-card' },
    h('div', { class: 'pp-title', text: tn('people.members', (o.members || []).length) }),
    lines);
}

function invitationsCard(o, pending, past) {
  const line = (i) => {
    const isPending = !i.state || i.state === 'pending';
    const rev = isPending ? confirm(tp('people.revoke'), tp('people.code_dies'),
      () => api('POST', `/api/v3/ui/organizations/${o.id}/invitations/${i.id}/revoke`)) : null;
    const teamLabel = resolveInvitationTeamName(i, o.teams, tp('people.team_general'));
    const detail = [
      i.email,
      ROLE[i.role] || i.role,
      teamLabel ? tp('people.inv_team', { team: teamLabel }) : null,
      isPending && i.expires_at ? tp('people.inv_until', { quand: when(i.expires_at) })
        : i.state === 'used' ? tp('people.inv_used_by', { login: i.used_by || '—', quand: when(i.used_at) }) : null,
      i.created_by ? tp('people.inv_from', { login: i.created_by }) : null,
    ].filter(Boolean).join(' · ');

    const link = recentInviteLinks.get(i.id) || (i.code ? `${location.origin}/#invitation=${i.code}` : null);
    const copyStatus = link ? h('span', { class: 'faint pp-copy-status', role: 'status' }) : null;
    const copyBtn = isPending && link ? h('button', {
      class: 'btn small',
      type: 'button',
      text: tp('people.copy_link'),
      onclick: () => copy(link, copyStatus),
    }) : null;
    const revokeBtn = rev ? h('button', {
      class: 'link pp-revoke-link',
      type: 'button',
      text: tp('people.revoke'),
      onclick: () => rev.open(),
    }) : null;

    return h('div', { class: 'pp-line' },
      h('div', { class: 'pp-who' },
        h('span', { class: 'pp-inv-label', text: i.label || i.email || tp('people.inv_unnamed') }),
        h('span', { class: 'faint', text: detail })),
      h('div', { class: 'pp-line-end' },
        !isPending ? tag(STATE[i.state] || i.state, 'archive') : null,
        copyBtn,
        copyStatus,
        revokeBtn),
      rev ? h('div', { class: 'pp-full' }, rev.bande, rev.msg) : null);
  };

  return h('section', { class: 'card pp-invitations-card' },
    h('div', { class: 'pp-title', text: pending.length ? tn('people.pending', pending.length) : tp('people.invitations') }),
    pending.map(line),
    past.length ? h('details', { class: 'pp-passed' },
      h('summary', { text: tn('people.past', past.length) }),
      past.map(line)) : null);
}

/**
 * Collapsed accordion for accounts removed from the organization.
 */
function withdrawnCard(o) {
  const lines = (o.former || []).map((c) => {
    const acc = c.elsewhere ? null : accountActionSpec(o, c);
    const overflow = acc ? rowOverflowMenu(tp('people.member_actions_aria', { login: c.login }), [acc.menuItem]) : null;
    return h('div', { class: 'pp-line' },
      h('div', { class: 'pp-who' },
        h('span', { class: 'mono', text: c.login }),
        c.display_name && c.display_name.toLowerCase() !== c.login ? h('span', { class: 'faint', text: c.display_name }) : null,
        c.email && !isSyntheticEmail(c.email) ? h('span', { class: 'faint pp-email', text: c.email }) : null),
      h('div', { class: 'pp-line-end' },
        c.state === 'suspended' ? tag(tp('people.disabled'), 'archive') : tag(tp('people.active'), 'frais'),
        c.elsewhere ? h('span', { class: 'faint', text: tp('people.elsewhere') }) : overflow),
      acc ? h('div', { class: 'pp-full' }, acc.plein) : null);
  });
  return h('details', { class: 'card pp-former' },
    h('summary', { class: 'pp-former-summary' },
      h('span', { class: 'pp-title', text: tn('people.former', o.former.length) })),
    h('div', { class: 'pp-former-body' }, lines));
}

function leaveCard(o) {
  const c = confirm(tp('people.leave'),
    tp('people.leave_text', { org: o.name }),
    () => api('POST', `/api/v3/ui/organizations/${o.id}/leave`));
  const linkBtn = h('button', {
    class: 'link pp-leave-link',
    type: 'button',
    text: tp('people.leave'),
    onclick: () => c.open(),
  });
  return h('div', { class: 'pp-leave' }, linkBtn, c.bande, c.msg);
}

// -- Shared form & invitation helpers ----------------------------------------------------

/** A status message (success or error) under an action. */
function state() { return h('div', { class: 'pp-msg', role: 'status' }); }

/** The address field of a guest (the server judges the form). */
function emailField(id, label) {
  return h('input', {
    ...(id ? { id } : { 'aria-label': label }),
    type: 'email',
    maxlength: '254',
    autocomplete: 'off',
    autocapitalize: 'none',
    spellcheck: 'false',
    placeholder: tp('people.email_ph'),
    class: 'pp-champ-email',
  });
}

function say(msg, e) {
  clear(msg).appendChild(e instanceof Error || (e && e.body) ? errorBox(e) : h('div', { class: 'ok-line', text: e }));
}

/** An inline confirmation: returns { bouton, bande, msg, open }. */
function confirm(label, text, action) {
  const msg = state();
  const strip = h('div', { class: 'confirm', hidden: true },
    h('div', { class: 'faint', text }),
    h('div', { class: 'actions' },
      h('button', {
        class: 'btn small danger',
        type: 'button',
        text: tp('people.confirm'),
        onclick: async (ev) => {
          ev.target.disabled = true;
          try { await action(); strip.hidden = true; loadPeople(); }
          catch (e) {
            ev.target.disabled = false;
            if (e.status !== 401) say(msg, e);
          }
        },
      }),
      h('button', {
        class: 'btn small',
        type: 'button',
        text: tp('people.cancel'),
        onclick: () => { strip.hidden = true; clear(msg); },
      })));
  const open = () => { strip.hidden = false; };
  const button = h('button', { class: 'btn small danger', type: 'button', text: label, onclick: open });
  return { bouton: button, bande: strip, msg, open };
}

async function invite(o, body, button, msg, clearValue, opts = {}) {
  button.disabled = true;
  clear(msg);
  try {
    const r = await api('POST', `/api/v3/ui/organizations/${o.id}/invitations`, body);
    const lien = `${location.origin}/#invitation=${r.code}`;
    if (r.id != null) recentInviteLinks.set(r.id, lien);
    let autoCopied = false;
    if (opts.autoCopy && navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
      try { await navigator.clipboard.writeText(lien); autoCopied = true; }
      catch (e) { /* clipboard denied */ }
    }
    showsCode = {
      org: o.name,
      code: r.code,
      role: r.role,
      label: r.label,
      email: r.email,
      expires_at: r.expires_at,
      lien,
      autoCopied,
    };
    clearValue();
    await loadPeople();
    const card = $('#view-personnes .pp-code');
    if (card) card.scrollIntoView({ block: 'start', behavior: 'smooth' });
  } catch (e) {
    if (e.status !== 401) say(msg, e);
  } finally {
    button.disabled = false;
  }
}

async function copy(text, status) {
  try { await navigator.clipboard.writeText(text); status.textContent = tp('people.copied'); }
  catch (e) { status.textContent = tp('people.copy_manually'); }
}

function codeCard() {
  const c = showsCode;
  const status = h('span', { class: 'faint', role: 'status', text: c.autoCopied ? tp('people.link_copied_auto') : '' });
  return h('div', { class: 'card pp-code', role: 'region', 'aria-label': tp('people.code_aria') },
    h('div', { class: 'pp-title' }, tp('people.invitation_in', { org: c.org }),
      h('span', {
        class: 'faint',
        text: ` · ${ROLE[c.role] || c.role}${c.email ? ' · ' + c.email : ''}${c.label ? tp('people.code_for', { label: c.label }) : ''}`,
      })),
    h('div', { class: 'code-big pp-code-val', text: c.code }),
    h('p', { class: 'faint hint', text: tp('people.code_once', { quand: when(c.expires_at) }) }),
    h('div', { class: 'actions' },
      h('button', { class: 'btn small', type: 'button', text: tp('people.copy_link'), onclick: () => copy(c.lien, status) }),
      h('button', { class: 'btn small', type: 'button', text: tp('people.copy_code'), onclick: () => copy(c.code, status) }),
      status),
    h('div', { class: 'actions' },
      h('button', {
        class: 'btn small primary',
        type: 'button',
        text: tp('people.code_noted'),
        onclick: () => { showsCode = null; rerenderLocal(); },
      })));
}

// -- the platform (its admin only) -------------------------------------------------------

function platformView(others) {
  const msg = state();
  const name = h('input', {
    type: 'text',
    maxlength: '100',
    autocomplete: 'off',
    placeholder: tp('people.org_name'),
    'aria-label': tp('people.org_name_aria'),
  });
  const go = async () => {
    if (!name.value.trim()) { name.focus(); return; }
    try {
      await api('POST', '/api/v3/ui/organizations', { name: name.value.trim() });
      name.value = name.defaultValue;
      loadPeople();
    } catch (e) { if (e.status !== 401) say(msg, e); }
  };
  name.addEventListener('keydown', (ev) => { if (ev.key === 'Enter') { ev.preventDefault(); go(); } });
  const lines = others.map((o) => {
    const m = state();
    const email = emailField(null, tp('people.owner_email_aria', { org: o.name }));
    const button = h('button', {
      class: 'btn small',
      type: 'button',
      text: tp('people.invite_owner'),
      onclick: () => {
        if (!email.value.trim()) { say(m, new Error(tp('people.need_owner_email'))); email.focus(); return; }
        invite(o, { role: 'owner', team_id: null, label: null, email: email.value.trim() }, button, m,
          () => { email.value = email.defaultValue; });
      },
    });
    return h('div', { class: 'pp-line pp-platform-line' },
      h('div', { class: 'pp-who' }, h('b', { text: o.name }),
        h('span', { class: 'faint', text: `${tn('people.members', o.member_count)} · ${tn('people.teams', o.team_count)}` }),
        o.state !== 'active' ? tag(tp('people.suspended'), 'warn') : null),
      h('div', { class: 'pp-platform-actions' },
        h('div', { class: 'field pp-field' }, email), button),
      h('div', { class: 'pp-full' }, m));
  });
  return h('div', { class: 'pp-platform' },
    h('div', { class: 'section-title' }, h('span', { text: tp('people.platform') })),
    h('div', { class: 'card' },
      h('div', { class: 'pp-title', text: tp('people.other_orgs') }),
      h('p', { class: 'faint hint', text: tp('people.other_orgs_hint') }),
      lines.length ? lines : h('div', { class: 'faint', text: tp('people.other_none') }),
      h('div', { class: 'pp-form' },
        h('div', { class: 'field pp-field' }, name),
        h('button', { class: 'btn small', type: 'button', text: tp('people.org_create'), onclick: go }), msg)));
}

// -- the arrival of a guest --------------------------------------------------------------

/** The code of a `#invitation=<code>` link, removed from the address right away. */
export function linkCode() {
  const m = /^#invitation(?:=([^&]*))?$/.exec(location.hash || '');
  if (!m) return null;
  history.replaceState(null, '', location.pathname + location.search);
  return decodeURIComponent(m[1] || '');
}

/**
 * The arrival screen. `connected`: the user of the open session, if any (they can join
 * with their account). `done(created)`: what comes next.
 */
export function openInvitation(code, connected, done, cancel) {
  const screen = $('#invitation') || document.body.appendChild(h('div', { class: 'lock', id: 'invitation' }));
  screen.hidden = false;
  const msg = h('p', { class: 'lock-msg', role: 'status', 'aria-live': 'polite' });
  const field = (id, label, attrs) => {
    const input = h('input', { id, ...attrs });
    return { input, el: h('div', { class: 'field' }, h('label', { for: id, text: label }), input) };
  };
  const c = field('inv-code', tp('arrive.code_label'), {
    type: 'text',
    autocomplete: 'off',
    autocapitalize: 'characters',
    spellcheck: 'false',
    maxlength: '40',
    placeholder: 'XXXX-XXXX-XXXX-XXXX',
    class: 'mono',
  });
  c.input.value = code || '';
  const address = h('div', { class: 'field pp-address', hidden: true },
    h('span', { class: 'faint', text: tp('arrive.login_label') }),
    h('b', { class: 'mono' }),
    h('input', { type: 'email', name: 'username', autocomplete: 'username', hidden: true, tabindex: '-1' }));
  const name = field('inv-nom', tp('arrive.name'), { type: 'text', autocomplete: 'name', maxlength: '100' });
  const p1 = field('inv-p1', tp('arrive.p1'), {
    type: 'password',
    autocomplete: 'new-password',
    autocapitalize: 'none',
    spellcheck: 'false',
    maxlength: String(CODE_MAX),
  });
  const p2 = field('inv-p2', tp('arrive.p2'), {
    type: 'password',
    autocomplete: 'new-password',
    autocapitalize: 'none',
    spellcheck: 'false',
    maxlength: String(CODE_MAX),
  });
  const created = h('div', { class: 'pp-creation' }, address, name.el, p1.el, p2.el);
  let withAccount = !!connected;
  const title = h('p', { class: 'lock-title', text: tp('arrive.title') });

  let preview = null;
  async function readPreview() {
    const raw = c.input.value.replace(/[\s-]/g, '');
    if (raw.length !== 16 || raw === preview) return;
    preview = raw;
    try {
      const a = await call('POST', '/api/v3/ui/invitations/preview', { code: c.input.value });
      if (preview !== raw) return;
      title.textContent = tp('people.invitation_in', { org: a.organization });
      if (a.email) {
        address.hidden = false;
        address.querySelector('b').textContent = a.email;
        address.querySelector('input').value = a.email;
      }
      if (a.display_name && !name.input.value.trim()) name.input.value = a.display_name;
      msg.classList.remove('err');
      msg.textContent = '';
    } catch (e) {
      if (preview !== raw) return;
      const b = e.body || {};
      error(b.why ? `${b.why} ${b.what_to_do || ''}`.trim() : e.message);
    }
  }
  c.input.addEventListener('input', readPreview);

  const error = (text) => { msg.textContent = text; msg.classList.add('err'); };
  async function doSend(ev) {
    ev.preventDefault();
    msg.classList.remove('err');
    let body;
    if (withAccount) body = { code: c.input.value, as_current_user: true };
    else {
      if (!codeMatches(p1.input.value)) { error(tp('arrive.p_short')); p1.input.focus(); return; }
      if (p1.input.value !== p2.input.value) { error(tp('arrive.p_differ')); p2.input.focus(); return; }
      body = { code: c.input.value, display_name: name.input.value.trim() || null, personal_code: p1.input.value };
    }
    send.disabled = true;
    msg.textContent = tp('arrive.checking');
    try {
      const r = await call('POST', '/api/v3/ui/invitations/accept', body);
      p1.input.value = '';
      p2.input.value = '';
      if (r.new_user) {
        const loginHint = r.user.email && !isSyntheticEmail(r.user.email) ? r.user.email : r.user.login;
        try { localStorage.setItem('agora.login', loginHint); } catch (e) { /* storage refused */ }
      }
      screen.hidden = true;
      clear(screen);
      done(r);
    } catch (e) {
      send.disabled = false;
      const b = e.body || {};
      error(b.why ? `${b.why} ${b.what_to_do || ''}`.trim() : e.message);
    }
  }

  const send = h('button', { class: 'btn primary', type: 'submit' });
  const toggle = h('button', { class: 'link pp-toggle', type: 'button' });
  function adjust() {
    created.hidden = withAccount;
    send.textContent = withAccount ? tp('arrive.join_as', { login: connected.login }) : tp('arrive.create');
    toggle.hidden = !connected;
    toggle.textContent = withAccount ? tp('arrive.other') : tp('arrive.use_mine', { login: connected ? connected.login : '' });
  }
  toggle.addEventListener('click', () => { withAccount = !withAccount; adjust(); msg.textContent = ''; });
  adjust();

  clear(screen).appendChild(h('form', { class: 'lock-box pp-arrival', onsubmit: doSend, autocomplete: 'on' },
    h('div', { class: 'wordmark' },
      h('img', { class: 'mark', src: '/static/icons/constellation.svg', alt: '', width: 28, height: 28 }),
      h('span', { class: 'mot', text: 'Agora' })),
    title,
    c.el, created, msg,
    h('div', { class: 'actions pp-actions' }, send,
      h('button', {
        class: 'btn',
        type: 'button',
        text: tp('people.cancel'),
        onclick: () => { screen.hidden = true; clear(screen); cancel(); },
      })),
    toggle));
  (code ? (withAccount ? send : name.input) : c.input).focus();
  if (code) readPreview();
}

addEventListener('agora:context-filter', () => {
  if (lastPayload && $('#view-personnes')) renderPeople(lastPayload);
});
