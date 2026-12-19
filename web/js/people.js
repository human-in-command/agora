/*
 * Odea v2 — interface, people.js:
 * the Teams & Organization screen (/teams) and public re-exports for guest arrival.
 *
 * Progressive disclosure layout (3 levels):
 * - Level 1 (landing): single-line organization header (+ New team, + Invite) and
 *   a 2-tab bar separating daily usage (Teams grid) from administration (Members & Access).
 * - Level 2 (on click): inline team management drawer (open to managers, and to whoever
 *   lent an agent to the team: their loans, each with Edit and Remove), plus + New team and
 *   + Invite drawers (people-members.js).
 * - Level 3 (Members & Access tab, people-members.js): member directory with human presence
 *   and per-row overflow menus, invitations, former accounts, and Leave organization link.
 * - Shared form helpers, platform admin block, and guest arrival live in people-ui.js.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

/** @template {keyof import('../../tests/front/types/api.generated.js').Routes} R @typedef {import('../../tests/front/types/api.generated.js').Reply<R>} Reply */
/** @typedef {import('../../tests/front/types/api.generated.js').UiPeopleOrg} UiPeopleOrg */
import { $, api, clear, errorBox, h, navigate, tag } from './core.js';
import { stamp } from './state.js';
import { isFiltering, unfilteredPath } from './context-filter-pure.js';
import { currentContextFilter } from './context-filter.js';
import { openNewThread } from './participant-picker.js';
import { defaultOrganization, missedTick } from './core-pure.js';
import {
  canDeleteTeam,
  canOpenTeamThread,
  displayTeamName,
  formatMemberLabel,
  memberLookup,
  normalizePeopleTab,
  orgSummaryStats,
  teamThreadCount,
} from './people-pure.js';
import { tn, tp } from './i18n-pure.js';
import { t } from './i18n.js';
import { ROLE, state, say, confirm, codeCard, platformView, linkCode, openInvitation } from './people-ui.js';
import { readDispositions, lentAgentsBlock } from './layouts.js';
import { canOpenTeamManage, hasLoansInTeams, lentAgentLines } from './layout-pure.js';
import { ensureMenuDismissListeners, newTeamDrawer, inviteDrawer, membersTabView } from './people-members.js';

export { linkCode, openInvitation };

let chosen = null;           // active organization id
let activeTab = 'teams';     // 'teams' | 'members'
let openDrawer = null;       // null | 'new-team' | 'invite'
let managingTeamId = null;   // team id currently expanded for Level 2 management
let showsCode = null;        // { org, code, lien, role, label, email, expires_at, autoCopied }
/** @type {Reply<'GET /api/v3/ui/people'> | null} */
let lastPayload = null;      // last GET /api/v3/ui/people payload for instant local UI toggles
let shownTeamIds = null;     // org id -> Set of team ids the filtered read kept; null without a filter
/** @type {NonNullable<Reply<'GET /api/v3/ui/availabilities'>['items']>} */
let lastLoans = [];          // the user's availabilities (GET /api/v3/ui/availabilities), read once
const recentInviteLinks = new Map(); // invitation id -> one-time link created in this session

// -- the "Teams & Organization" screen ---------------------------------------------------

/**
 * `opts`: the options of `api` (`{delaiMs}`, the timeout of a poll), carried by the 20 s
 * tick only.
 */
export async function loadPeople(opts) {
  const el = $('#view-personnes');
  let v;
  let scoped = null;
  let loans = null;
  try {
    // Members, invitations, leaving and inviting are access management: never filtered. Under
    // a filter, a second read gives the team cards the server keeps (agora#111).
    [v, scoped, loans] = await Promise.all([
      /** @type {Promise<Reply<'GET /api/v3/ui/people'>>} */ (api('GET', unfilteredPath('/api/v3/ui/people'), undefined, opts)),
      isFiltering(currentContextFilter())
        ? /** @type {Promise<Reply<'GET /api/v3/ui/people'>>} */ (api('GET', '/api/v3/ui/people', undefined, opts))
        : null,
      readDispositions(opts),   // never refuses: without the loans the drawer shows the rest
    ]);
  } catch (e) {
    if (missedTick(e)) return; // a missed tick: the view stays, the next one starts again
    if (e.status !== 401) clear(el).appendChild(errorBox(e));
    return;
  }
  lastPayload = v;
  lastLoans = (loans && loans.items) || [];
  shownTeamIds = scoped
    ? new Map((scoped.organizations || []).map((o) => [o.id, new Set((/** @type {UiPeopleOrg} */ (o).teams || []).map((team) => team.id))]))
    : null;
  renderPeople(v, lastLoans);
}

function rerenderLocal() {
  if (lastPayload) renderPeople(lastPayload, lastLoans);
}

/** The organization as the Teams tab shows it: only the team cards the filtered read kept. */
function withShownTeams(o) {
  const kept = shownTeamIds && shownTeamIds.get(o.id);
  if (!kept) return o;
  return { ...o, teams: (o.teams || []).filter((team) => kept.has(team.id)) };
}

async function invite(o, body, button, msg, clearValue, opts = {}) {
  button.disabled = true;
  clear(msg);
  try {
    const r = /** @type {Reply<'POST /api/v3/ui/organizations/{org_id}/invitations'>} */ (await api('POST', `/api/v3/ui/organizations/${o.id}/invitations`, body));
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

const screenCtx = {
  loadPeople,
  rerenderLocal,
  setOpenDrawer: (v) => { openDrawer = v; },
  setActiveTab: (v) => { activeTab = v; },
  invite,
  recentInviteLinks,
};

/** @param {Reply<'GET /api/v3/ui/people'>} v */
function renderPeople(v, loans) {
  ensureMenuDismissListeners();
  const el = $('#view-personnes');
  // The Work / Personal filter applies on the server and only to the team cards; members
  // and invitations are access management and stay whole.
  const mine = /** @type {UiPeopleOrg[]} */ ((v.organizations || []).filter((o) => o.my_role));
  const others = (v.organizations || []).filter((o) => !o.my_role);
  if (!mine.some((o) => o.id === chosen)) {
    chosen = (defaultOrganization(mine) || {}).id ?? null;
    openDrawer = null;
    managingTeamId = null;
  }
  const org = mine.find((o) => o.id === chosen) || null;
  if (org && !org.can_manage) {
    openDrawer = null;
    // A member who is not a manager keeps a drawer open while they have a loan in a team.
    if (!hasLoansInTeams(loans, withShownTeams(org).teams)) managingTeamId = null;
  }
  if (org && managingTeamId != null && !(withShownTeams(org).teams || []).some((team) => team.id === managingTeamId)) {
    managingTeamId = null;
  }
  activeTab = normalizePeopleTab(activeTab);

  clear(el);
  if (showsCode) el.appendChild(codeCard(showsCode, () => { showsCode = null; rerenderLocal(); }));
  if (mine.length > 1) {
    el.appendChild(h('div', { class: 'filters pp-orgs', role: 'group', 'aria-label': tp('people.org_aria') },
      mine.map((o) => {
        const tabOrg = withShownTeams(o);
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
    el.appendChild(organisationView(org, v, loans));
  } else el.appendChild(h('div', { class: 'empty', text: t('people.no_org') }));
  if (v.platform_admin) el.appendChild(platformView(others, screenCtx));
}

function organisationView(o, v, loans) {
  const shown = withShownTeams(o);
  const stats = orgSummaryStats(shown);
  const drawer = o.can_manage && openDrawer === 'new-team'
    ? newTeamDrawer(o, screenCtx)
    : o.can_manage && openDrawer === 'invite'
      ? inviteDrawer(o, v.roles, o.my_role === 'owner', screenCtx)
      : null;

  const panel = activeTab === 'members'
    ? membersTabView(o, screenCtx)
    : teamsTabView(shown, v.me, loans);

  return h('div', { class: 'pp-org' },
    organisationHeader(o, stats),
    drawer,
    organisationTabs(stats),
    h('div', { class: 'pp-tab-panel', role: 'tabpanel' }, panel));
}

/**
 * Level 1 header: single-line organization banner with title (Fraunces in Editorial),
 * role badge, inline rename toggle, summary counts, and progressive-disclosure CTA buttons.
 */
function organisationHeader(o, stats) {
  const msg = state();
  const name = h('input', {
    type: 'text',
    maxlength: '100',
    autocomplete: 'off',
    'aria-label': tp('people.new_org_name_aria'),
  });
  let form = null;

  const statsText = `${tn('people.teams', stats.teamCount)} · ${tn('people.members', stats.memberCount)}`;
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

// -- Tab 1: Teams grid (Level 1 + Level 2 inline Manage) ---------------------------------

function teamsTabView(o, me, loans) {
  const guests = new Set((o.members || []).filter((m) => m.role === 'guest').map((m) => m.login));
  const membersMap = memberLookup(o.members);
  const iAmGuest = o.my_role === 'guest';

  const cards = (o.teams || []).map((team) => teamCard(o, team, me, membersMap, guests, iAmGuest, loans));
  const body = h('div', { class: 'pp-teams-grid' }, cards);
  return h('div', { class: 'pp-teams-pane' },
    iAmGuest ? h('p', { class: 'hint pp-note-guest', text: tp('people.guest_me') }) : null,
    body);
}

function teamCard(o, team, me, membersMap, guests, iAmGuest, loans) {
  const msg = state();
  const name = displayTeamName(team, tp('people.team_general'));
  const mine = lentAgentLines(loans, team.id);
  const canManageDrawer = canOpenTeamManage(o.can_manage, mine);
  const isManaging = canManageDrawer && managingTeamId === team.id;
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
    const canManageOrg = !!o.can_manage;
    const outside = canManageOrg ? (o.members || []).filter((m) => !(team.members || []).includes(m.login)) : [];
    const addControl = canManageOrg && !team.is_default && outside.length ? (() => {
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
      loadPeople,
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
      mine.length ? lentAgentsBlock(mine, loadPeople) : null,
      canManageOrg ? h('div', { class: 'pp-team-manage-actions' }, copyInviteBtn, deleteBtn) : null,
      canManageOrg && del ? del.bande : null,
      canManageOrg && del ? del.msg : null);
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

  const manageBtn = canManageDrawer ? h('button', {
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
        isMyTeam ? h('span', { class: 'pp-team-mine', text: tp('people.team_member_badge') }) : null)),
    h('div', { class: 'pp-members' }, memberChips),
    guestNote,
    manageDrawer,
    msg,
    (openThreadBtn || manageBtn) ? h('footer', { class: 'pp-team-foot' }, openThreadBtn, manageBtn) : null);
}

// A filter change rereads: the server filters the teams.
addEventListener('odea:context-filter', () => {
  if (lastPayload && $('#view-personnes')) loadPeople();
});
