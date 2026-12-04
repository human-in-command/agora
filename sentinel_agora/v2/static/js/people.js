/*
 * Agora v2 — interface, people.js:
 * the "People" screen (organizations, members, teams, invitations) and the arrival screen of
 * a guest.
 *
 * - The organization selector only appears from two organizations on (glossary §4); team
 *   lists, from two teams on.
 * - An invitation code is shown only once: it stays displayed (across refreshes) until "I
 *   wrote down the code".
 * - Arrival: `#invitation=<code>` (the shared link) or "I have an invitation" under the
 *   keypad. The code is removed from the address as soon as it is read; it only travels in
 *   request bodies.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { $, api, call, clear, errorBox, h, navigate, tag, when } from './core.js';
import { stamp } from './state.js';
import { teamAgentsSection, myLentAgentsCard } from './layouts.js';
import { allMyAgents } from './layout-pure.js';
import { openNewThread } from './participant-picker.js';
import { defaultOrganization, missedTick } from './core-pure.js';
import { CODE_MAX, codeMatches } from './logins-pure.js';
import { tn, tp } from './i18n-pure.js';
import { t } from './i18n.js';

const roleLabel = (r) => t('people.role_' + r) || r;
const ROLE = new Proxy({}, { get: (_, k) => roleLabel(String(k)) });
const STATE = new Proxy({}, { get: (_, k) => t('people.state_' + String(k)) || String(k) });
const isSyntheticEmail = (e) => typeof e === 'string' && e.endsWith('@agora.local');

let chosen = null;     // the displayed organization (id)
let showsCode = null;  // { org, code, lien, role, label, expires_at }, until "noted"

// -- the "People" screen -----------------------------------------------------------------

/**
 * `opts`: the options of `api` (`{delaiMs}`, the timeout of a poll), carried by the 20 s
 * tick only.
 */
export async function loadPeople(opts) {
  const el = $('#view-personnes');
  const optional = (p) => p.catch((e) => { if (missedTick(e)) throw e; return null; });
  let v;
  let availRes;
  let machinesRes;
  try {
    [v, availRes, machinesRes] = await Promise.all([
      api('GET', '/api/v3/ui/people', undefined, opts),
      optional(api('GET', '/api/v3/ui/availabilities', undefined, opts)),
      optional(api('GET', '/api/v3/machines', undefined, opts)),
    ]);
  } catch (e) {
    if (missedTick(e)) return; // a missed tick: the view stays, the next one starts again
    if (e.status !== 401) clear(el).appendChild(errorBox(e));
    return;
  }
  const shareCtx = {
    availabilities: (availRes && availRes.items) || [],
    myAgents: allMyAgents((machinesRes && machinesRes.machines) || []),
    reload: () => loadPeople(),
  };
  const mine = v.organizations.filter((o) => o.my_role);
  const others = v.organizations.filter((o) => !o.my_role);
  if (!mine.some((o) => o.id === chosen)) chosen = (defaultOrganization(mine) || {}).id ?? null;
  const org = mine.find((o) => o.id === chosen);
  clear(el);
  if (showsCode) el.appendChild(codeCard());
  if (mine.length > 1) {
    el.appendChild(h('div', { class: 'filters pp-orgs', role: 'group', 'aria-label': tp('people.org_aria') },
      mine.map((o) => h('button', { class: `chip pp-org-tab${o.id === chosen ? ' on' : ''}`, type: 'button',
        onclick: () => { chosen = o.id; loadPeople(); } },
        h('span', { class: 'pp-org-tab-name', text: o.name }),
        h('span', { class: 'pp-org-tab-meta',
          text: `${tn('people.teams', o.teams.length)} · ${tn('people.members', o.members.length)}` })))));
  }
  if (org) el.appendChild(organisationView(org, v, shareCtx));
  else el.appendChild(h('div', { class: 'empty', text: t('people.no_org') }));
  if (v.platform_admin) el.appendChild(platformView(others, v));
}

function organisationView(o, v, shareCtx) {
  const main = [];
  main.push(teamsCard(o, v.me, shareCtx));
  main.push(membersCard(o));
  if (o.can_manage) {
    main.push(inviteCard(o, v.roles, o.my_role === 'owner'));
    if (o.invitations.length) main.push(invitationsCard(o));
    if ((o.former || []).length) main.push(withdrawnCard(o));
  }
  // The last owner does not leave (the server refuses it): no button.
  const owners = o.members.filter((m) => m.role === 'owner').length;
  if (!(o.my_role === 'owner' && owners <= 1)) main.push(leaveCard(o));
  const aside = o.my_role !== 'guest'
    ? h('aside', { class: 'pp-aside' }, myLentAgentsCard(shareCtx.availabilities, shareCtx.reload))
    : null;
  return h('div', { class: 'pp-org' },
    organisationTitle(o, shareCtx),
    h('div', { class: aside ? 'pp-layout' : 'pp-single' },
      h('div', { class: 'pp-main' }, main),
      aside));
}

/**
 * Count unique active shared agents lent to any team in this organization.
 */
function orgLentCount(o, shareCtx) {
  const teamIds = new Set((o.teams || []).map((t) => t.id));
  const seen = new Set();
  for (const a of (shareCtx && shareCtx.availabilities) || []) {
    if (!a || a.active === false || !a.team || !teamIds.has(a.team.id)) continue;
    seen.add(`${a.agent ? a.agent.name : ''}@${a.agent ? a.agent.machine : ''}`);
  }
  return seen.size;
}

/**
 * The organization header banner: display title, role badge, inline Rename control,
 * summary stats, and last-refresh timestamp.
 */
function organisationTitle(o, shareCtx) {
  const msg = state();
  const name = h('input', { type: 'text', maxlength: '100', autocomplete: 'off',
    'aria-label': tp('people.new_org_name_aria') });
  let form = null;
  const lentCount = orgLentCount(o, shareCtx);
  const statsParts = [
    tn('people.teams', o.teams.length),
    tn('people.members', o.members.length),
    o.my_role !== 'guest' ? tn('people.lent_agents', lentCount) : null,
  ].filter(Boolean).join(' · ');
  const titleRow = h('div', { class: 'pp-org-title-row' },
    h('h1', { class: 'pp-org-title', text: o.name }),
    tag(ROLE[o.my_role] || o.my_role, 'pp-role'),
    o.can_manage ? h('button', { class: 'link pp-rename', type: 'button', text: t('people.rename'),
      onclick: () => { titleRow.hidden = true; form.hidden = false; name.value = o.name; name.focus(); name.select(); } }) : null);
  const headerMain = h('div', { class: 'pp-org-head-main' },
    titleRow,
    h('p', { class: 'pp-org-stats faint', text: statsParts }));
  const stampEl = h('span', { class: 'pp-org-stamp faint', text: stamp() });
  if (!o.can_manage) {
    return h('header', { class: 'pp-org-head' }, headerMain, stampEl);
  }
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
    h('button', { class: 'btn small', type: 'button', text: tp('people.cancel'), onclick: close }), msg);
  headerMain.insertBefore(form, headerMain.lastChild);
  return h('header', { class: 'pp-org-head' }, headerMain, stampEl);
}

/**
 * Disable an account (confirmed) or reactivate it (direct). Returns { bouton, plein } for a
 * row of a member or removed account.
 */
function accountAction(o, c) {
  const filePath = (what) => `/api/v3/ui/organizations/${o.id}/accounts/${encodeURIComponent(c.login)}/${what}`;
  if (c.state === 'suspended') {
    const msg = state();
    const button = h('button', { class: 'btn small', type: 'button', text: tp('people.enable'),
      onclick: async () => {
        button.disabled = true;
        try { await api('POST', filePath('enable')); loadPeople(); }
        catch (e) { button.disabled = false; if (e.status !== 401) say(msg, e); }
      } });
    return { bouton: button, plein: msg };
  }
  const k = confirm(tp('people.disable'),
    tp('people.disable_text', { login: c.login }),
    () => api('POST', filePath('disable')));
  return { bouton: k.bouton, plein: h('div', null, k.bande, k.msg) };
}

/**
 * The accounts removed from the organization (which arrived through one of its invitations),
 * for its admins: disable or reactivate them.
 */
function withdrawnCard(o) {
  const lines = o.former.map((c) => {
    const g = c.elsewhere ? null : accountAction(o, c);
    return h('div', { class: 'pp-line' },
      h('div', { class: 'pp-who' },
        h('span', { class: 'mono', text: c.login }),
        c.display_name && c.display_name.toLowerCase() !== c.login ? h('span', { class: 'faint', text: c.display_name }) : null,
        c.email && !isSyntheticEmail(c.email) ? h('span', { class: 'faint pp-email', text: c.email }) : null),
      h('div', { class: 'pp-line-end' },
        c.state === 'suspended' ? tag(tp('people.disabled'), 'archive') : tag(tp('people.active'), 'frais'),
        c.elsewhere ? h('span', { class: 'faint', text: tp('people.elsewhere') }) : g.bouton),
      g ? h('div', { class: 'pp-full' }, g.plein) : null);
  });
  return h('details', { class: 'card pp-former' },
    h('summary', { class: 'pp-former-summary' },
      h('span', { class: 'pp-title', text: tn('people.former', o.former.length) })),
    h('div', { class: 'pp-former-body' }, lines));
}

/** A status message (success or error) under an action. */
function state() { return h('div', { class: 'pp-msg', role: 'status' }); }
/** The address field of a guest (the server judges the form). */
function emailField(id, label) {
  return h('input', { ...(id ? { id } : { 'aria-label': label }), type: 'email', maxlength: '254',
    autocomplete: 'off', autocapitalize: 'none', spellcheck: 'false', placeholder: tp('people.email_ph'),
    class: 'pp-champ-email' });
}
function say(msg, e) { clear(msg).appendChild(e instanceof Error || (e && e.body) ? errorBox(e) : h('div', { class: 'ok-line', text: e })); }

/** An inline confirmation: the button opens a "Confirm / Cancel" strip. */
function confirm(label, text, action) {
  const msg = state();
  const strip = h('div', { class: 'confirm', hidden: true },
    h('div', { class: 'faint', text: text }),
    h('div', { class: 'actions' },
      h('button', { class: 'btn small danger', type: 'button', text: tp('people.confirm'),
        onclick: async (ev) => {
          ev.target.disabled = true;
          try { await action(); strip.hidden = true; loadPeople(); } catch (e) {
            ev.target.disabled = false;
            if (e.status !== 401) say(msg, e);
          }
        } }),
      h('button', { class: 'btn small', type: 'button', text: tp('people.cancel'),
        onclick: () => { strip.hidden = true; clear(msg); } })));
  const button = h('button', { class: 'btn small danger', type: 'button', text: label,
    onclick: () => { strip.hidden = false; } });
  return { bouton: button, bande: strip, msg };
}

function membersCard(o) {
  const lines = o.members.map((m) => {
    const removable = o.can_manage && !m.is_me && (m.role !== 'owner' || o.my_role === 'owner');
    const g = removable ? accountAction(o, m) : null;
    const c = removable ? confirm(tp('people.remove'),
      tp('people.remove_text', { login: m.login, org: o.name }),
      () => api('DELETE', `/api/v3/ui/organizations/${o.id}/members/${encodeURIComponent(m.login)}`)) : null;
    return h('div', { class: 'pp-line' },
      h('div', { class: 'pp-who' },
        h('span', { class: 'mono', text: m.login }),
        m.display_name && m.display_name.toLowerCase() !== m.login
          ? h('span', { class: 'faint', text: m.display_name }) : null,
        // The address, the account identifier (look-alikes, namesakes).
        m.email && !isSyntheticEmail(m.email) ? h('span', { class: 'faint pp-email', text: m.email }) : null,
        m.is_me ? h('span', { class: 'faint', text: tp('people.me') }) : null),
      h('div', { class: 'pp-line-end' },
        tag(ROLE[m.role] || m.role, m.role === 'owner' ? 'op' : ''),
        m.state === 'suspended' ? tag(tp('people.disabled'), 'archive') : null,
        c ? c.bouton : null, g ? g.bouton : null),
      c || g ? h('div', { class: 'pp-full' }, c ? c.bande : null, c ? c.msg : null, g ? g.plein : null) : null);
  });
  return h('div', { class: 'card' },
    h('div', { class: 'pp-title', text: tn('people.members', o.members.length) }), lines);
}

/** The default team is named "Général" in the database. */
const teamName = (e) => (e.is_default && e.name === 'Général' ? tp('people.team_general') : e.name);

function teamsCard(o, me, shareCtx) {
  const several = o.teams.length > 1;
  // A guest filed into a team sees nothing of it: the screen says so, to them and to whoever
  // files them there.
  const guests = new Set(o.members.filter((m) => m.role === 'guest').map((m) => m.login));
  const iAmGuest = o.my_role === 'guest';
  const blocks = o.teams.map((t) => {
    const msg = state();
    const members = h('div', { class: 'pp-members' },
      t.members.length ? t.members.map((login) => h('span', { class: 'pp-member' },
        h('span', { class: 'mono', text: login }),
        o.can_manage && !t.is_default ? h('button', { class: 'pp-x', type: 'button', title: tp('people.team_remove', { login, team: teamName(t) }),
          'aria-label': tp('people.team_remove', { login, team: teamName(t) }), text: '×',
          onclick: async () => {
            try { await api('DELETE', `/api/v3/ui/teams/${t.id}/members/${encodeURIComponent(login)}`); loadPeople(); }
            catch (e) { if (e.status !== 401) say(msg, e); }
          } }) : null))
        : h('span', { class: 'faint', text: tp('people.nobody') }));
    const outside = o.members.filter((m) => !t.members.includes(m.login));
    const addition = o.can_manage && !t.is_default && outside.length ? (() => {
      const sel = h('select', { 'aria-label': tp('people.team_add_aria', { team: teamName(t) }) },
        h('option', { value: '', text: tp('ppl.add') }),
        outside.map((m) => h('option', { value: m.login, text: m.login })));
      sel.addEventListener('change', async () => {
        if (!sel.value) return;
        try { await api('POST', `/api/v3/ui/teams/${t.id}/members`, { login: sel.value }); loadPeople(); }
        catch (e) { if (e.status !== 401) say(msg, e); }
      });
      return h('div', { class: 'pp-add' }, sel);
    })() : null;
    const canOpenThread = !iAmGuest && me && t.members.includes(me.login);
    let inviteLinkBtn = null;
    if (o.can_manage) {
      inviteLinkBtn = h('button', {
        class: 'btn small', type: 'button',
        text: tp('people.team_invite_link'),
        title: tp('people.team_invite_link_tip'),
        onclick: () => invite(o, { role: 'member', team_id: t.id, label: teamName(t) },
          inviteLinkBtn, msg, () => {}, { autoCopy: true }),
      });
    }
    const openThreadBtn = canOpenThread ? h('button', {
      class: 'btn small', type: 'button',
      text: tp('people.team_open_thread'),
      title: tp('people.team_open_thread_tip'),
      onclick: () => {
        navigate('/fils');
        openNewThread({ teamId: t.id });
      },
    }) : null;
    const teamActions = (inviteLinkBtn || openThreadBtn)
      ? h('div', { class: 'pp-team-actions' }, inviteLinkBtn, openThreadBtn) : null;
    return h('div', { class: 'pp-team pp-team-card' },
      h('div', { class: 'pp-team-head' },
        h('div', { class: 'pp-who pp-team-title' },
          h('b', { text: teamName(t) }),
          h('span', { class: 'pp-team-count', text: tn('people.members', t.members.length) }),
          t.is_default ? h('span', { class: 'faint', text: tp('people.whole_org') }) : null),
        teamActions),
      members, addition,
      !iAmGuest && t.members.some((l) => guests.has(l))
        ? h('div', { class: 'faint pp-note-guest',
          text: tp('people.guest_in_team', { noms: t.members.filter((l) => guests.has(l)).join(', ') }) }) : null,
      // The team's available agents, always expanded, with inline management for own agents.
      !iAmGuest && !t.is_default && me && t.members.includes(me.login)
        ? teamAgentsSection(t, {
          myAvailabilities: shareCtx ? shareCtx.availabilities : [],
          myAgents: shareCtx ? shareCtx.myAgents : [],
          myLogin: me.login,
          reload: shareCtx ? shareCtx.reload : () => loadPeople(),
          onInviteInThread: (teamId) => {
            navigate('/threads');
            openNewThread({ teamId });
          },
        }) : null, msg);
  });
  let create = null;
  if (o.can_manage) {
    const msg = state();
    const name = h('input', { type: 'text', maxlength: '100', autocomplete: 'off', placeholder: tp('people.team_name'),
      'aria-label': tp('people.team_name_aria') });
    const go = async () => {
      if (!name.value.trim()) { name.focus(); return; }
      try {
        await api('POST', `/api/v3/ui/organizations/${o.id}/teams`, { name: name.value.trim() });
        name.value = name.defaultValue; loadPeople();
      } catch (e) { if (e.status !== 401) say(msg, e); }
    };
    name.addEventListener('keydown', (ev) => { if (ev.key === 'Enter') { ev.preventDefault(); go(); } });
    create = h('div', { class: 'pp-form' },
      h('div', { class: 'field pp-field' }, name),
      h('button', { class: 'btn small', type: 'button', text: tp('people.team_create'), onclick: go }), msg);
  }
  return h('div', { class: 'card pp-teams-card' },
    h('div', { class: 'pp-title', text: several ? tn('people.teams', o.teams.length) : tp('people.team') }),
    h('p', { class: 'faint hint pp-teams-hint', text: tp('people.teams_hint') }),
    iAmGuest ? h('p', { class: 'hint pp-note-guest', text: tp('people.guest_me') }) : null,
    h('div', { class: 'pp-teams-list' }, blocks), create);
}

function inviteCard(o, roles, owner) {
  const msg = state();
  const roleName = h('select', { id: `inv-role-${o.id}` },
    roles.filter((r) => r !== 'guest' && (owner || r !== 'owner')).map((r) => h('option', { value: r, text: ROLE[r] || r, selected: r === 'member' })));
  // Default to the first non-default team when one exists.
  const defaultTeam = o.teams.find((t) => !t.is_default) || null;
  const team = o.teams.length ? h('select', { id: `inv-eq-${o.id}` },
    h('option', { value: '', text: tp('people.none_f') }),
    o.teams.map((t) => h('option', {
      value: String(t.id), text: teamName(t), selected: !!(defaultTeam && t.id === defaultTeam.id),
    }))) : null;
  const forWhom = h('input', { id: `inv-pour-${o.id}`, type: 'text', maxlength: '100', autocomplete: 'off',
    placeholder: tp('people.invite_for') });
  // Optional email address (Agora generates a one-time link and sends no email).
  const email = emailField(`inv-email-${o.id}`);
  const button = h('button', { class: 'btn primary small', type: 'button', text: tp('people.invite_create'),
    onclick: () => {
      invite(o, {
        role: roleName.value,
        team_id: team && team.value ? Number(team.value) : null,
        label: forWhom.value.trim() || null,
        email: email.value.trim() || null,
      }, button, msg,
      () => { forWhom.value = forWhom.defaultValue; email.value = email.defaultValue; });
    } });
  return h('div', { class: 'card' },
    h('div', { class: 'pp-title', text: tp('people.invite') }),
    h('p', { class: 'faint hint pp-invite-hint', text: tp('people.invite_no_email_hint') }),
    h('div', { class: 'pp-grid' },
      team ? h('div', { class: 'field' }, h('label', { for: `inv-eq-${o.id}`, text: tp('people.team') }), team) : null,
      h('div', { class: 'field' }, h('label', { for: `inv-role-${o.id}`, text: tp('people.role') }), roleName),
      h('div', { class: 'field' }, h('label', { for: `inv-pour-${o.id}`, text: tp('people.for') }), forWhom),
      h('div', { class: 'field' }, h('label', { for: `inv-email-${o.id}`, text: tp('people.email_opt') }), email)),
    h('div', { class: 'actions' }, button), msg);
}

async function invite(o, body, button, msg, clearValue, opts = {}) {
  button.disabled = true;
  clear(msg);
  try {
    const r = await api('POST', `/api/v3/ui/organizations/${o.id}/invitations`, body);
    const lien = `${location.origin}/#invitation=${r.code}`;
    let autoCopied = false;
    if (opts.autoCopy && navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
      try { await navigator.clipboard.writeText(lien); autoCopied = true; }
      catch (e) { /* clipboard denied */ }
    }
    showsCode = { org: o.name, code: r.code, role: r.role, label: r.label, email: r.email, expires_at: r.expires_at,
      lien, autoCopied };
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
      h('span', { class: 'faint', text: ` · ${ROLE[c.role] || c.role}${c.email ? ' · ' + c.email : ''}${c.label ? tp('people.code_for', { label: c.label }) : ''}` })),
    h('div', { class: 'code-big pp-code-val', text: c.code }),
    h('p', { class: 'faint hint', text: tp('people.code_once', { quand: when(c.expires_at) }) }),
    h('div', { class: 'actions' },
      h('button', { class: 'btn small', type: 'button', text: tp('people.copy_link'), onclick: () => copy(c.lien, status) }),
      h('button', { class: 'btn small', type: 'button', text: tp('people.copy_code'), onclick: () => copy(c.code, status) }),
      status),
    h('div', { class: 'actions' },
      h('button', { class: 'btn small primary', type: 'button', text: tp('people.code_noted'),
        onclick: () => { showsCode = null; loadPeople(); } })));
}

function invitationsCard(o) {
  const line = (i) => {
    const c = i.state === 'pending' ? confirm(tp('people.remove'), tp('people.code_dies'),
      () => api('POST', `/api/v3/ui/organizations/${o.id}/invitations/${i.id}/revoke`)) : null;
    const detail = [i.email, ROLE[i.role] || i.role, i.team ? tp('people.inv_team', { team: i.team }) : null,
      i.state === 'pending' ? tp('people.inv_until', { quand: when(i.expires_at) })
        : i.state === 'used' ? tp('people.inv_used_by', { login: i.used_by || '—', quand: when(i.used_at) }) : null,
      i.created_by ? tp('people.inv_from', { login: i.created_by }) : null].filter(Boolean).join(' · ');
    return h('div', { class: 'pp-line' },
      h('div', { class: 'pp-who' }, h('span', { text: i.label || i.email || tp('people.inv_unnamed') }),
        h('span', { class: 'faint', text: detail })),
      h('div', { class: 'pp-line-end' },
        tag(STATE[i.state] || i.state, i.state === 'pending' ? 'frais' : 'archive'),
        c ? c.bouton : null),
      c ? h('div', { class: 'pp-full' }, c.bande, c.msg) : null);
  };
  const vivid = o.invitations.filter((i) => i.state === 'pending');
  const passed = o.invitations.filter((i) => i.state !== 'pending');
  return h('div', { class: 'card' },
    h('div', { class: 'pp-title', text: vivid.length ? tn('people.pending', vivid.length) : tp('people.invitations') }),
    vivid.map(line),
    passed.length ? h('details', { class: 'pp-passed' },
      h('summary', { text: tn('people.past', passed.length) }),
      passed.map(line)) : null);
}

function leaveCard(o) {
  const c = confirm(tp('people.leave'),
    tp('people.leave_text', { org: o.name }),
    () => api('POST', `/api/v3/ui/organizations/${o.id}/leave`));
  return h('div', { class: 'pp-leave' }, c.bouton, c.bande, c.msg);
}

// -- the platform (its admin only) ------------------------------------------------------

function platformView(others, v) {
  const msg = state();
  const name = h('input', { type: 'text', maxlength: '100', autocomplete: 'off', placeholder: tp('people.org_name'),
    'aria-label': tp('people.org_name_aria') });
  const go = async () => {
    if (!name.value.trim()) { name.focus(); return; }
    try {
      await api('POST', '/api/v3/ui/organizations', { name: name.value.trim() });
      name.value = name.defaultValue; loadPeople();
    } catch (e) { if (e.status !== 401) say(msg, e); }
  };
  name.addEventListener('keydown', (ev) => { if (ev.key === 'Enter') { ev.preventDefault(); go(); } });
  const lines = others.map((o) => {
    const m = state();
    const email = emailField(null, tp('people.owner_email_aria', { org: o.name }));
    const button = h('button', { class: 'btn small', type: 'button', text: tp('people.invite_owner'),
      onclick: () => {
        if (!email.value.trim()) { say(m, new Error(tp('people.need_owner_email'))); email.focus(); return; }
        invite(o, { role: 'owner', team_id: null, label: null, email: email.value.trim() }, button, m,
          () => { email.value = email.defaultValue; });
      } });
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
 * The arrival screen. `connecte`: the user of the open session, if any (they can join with
 * their account). `fini(cree)`: what comes next.
 */
export function openInvitation(code, connected, done, cancel) {
  const screen = $('#invitation') || document.body.appendChild(h('div', { class: 'lock', id: 'invitation' }));
  screen.hidden = false;
  const msg = h('p', { class: 'lock-msg', role: 'status', 'aria-live': 'polite' });
  const field = (id, label, attrs) => {
    const input = h('input', { id, ...attrs });
    return { input, el: h('div', { class: 'field' }, h('label', { for: id, text: label }), input) };
  };
  const c = field('inv-code', tp('arrive.code_label'), { type: 'text', autocomplete: 'off', autocapitalize: 'characters',
    spellcheck: 'false', maxlength: '40', placeholder: 'XXXX-XXXX-XXXX-XXXX', class: 'mono' });
  c.input.value = code || '';
  // No login to choose anymore. The invitation address is the sign-in identifier (shown, not
  // editable); the displayed name is separate, proposed from the address (invitation
  // preview, without a session).
  const address = h('div', { class: 'field pp-address', hidden: true },
    h('span', { class: 'faint', text: tp('arrive.login_label') }),
    h('b', { class: 'mono' }),
    // For the password manager: the identifier of the created account.
    h('input', { type: 'email', name: 'username', autocomplete: 'username', hidden: true, tabindex: '-1' }));
  const name = field('inv-nom', tp('arrive.name'), { type: 'text', autocomplete: 'name', maxlength: '100' });
  // 8 characters at least, free text (letters, digits, spaces, punctuation); the full
  // keyboard, mobile included.
  const p1 = field('inv-p1', tp('arrive.p1'), { type: 'password',
    autocomplete: 'new-password', autocapitalize: 'none', spellcheck: 'false', maxlength: String(CODE_MAX) });
  const p2 = field('inv-p2', tp('arrive.p2'), { type: 'password',
    autocomplete: 'new-password', autocapitalize: 'none', spellcheck: 'false', maxlength: String(CODE_MAX) });
  const created = h('div', { class: 'pp-creation' }, address, name.el, p1.el, p2.el);
  let withAccount = !!connected;
  const title = h('p', { class: 'lock-title', text: tp('arrive.title') });

  // The preview: organization, address, proposed name (the typed name stays).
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
      msg.classList.remove('err'); msg.textContent = '';
    } catch (e) {
      if (preview !== raw) return;
      const b = e.body || {};
      error(b.why ? `${b.why} ${b.what_to_do || ''}`.trim() : e.message);
    }
  }
  c.input.addEventListener('input', readPreview);

  const error = (t) => { msg.textContent = t; msg.classList.add('err'); };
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
      p1.input.value = ''; p2.input.value = '';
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
      h('button', { class: 'btn', type: 'button', text: tp('people.cancel'),
        onclick: () => { screen.hidden = true; clear(screen); cancel(); } })),
    toggle));
  (code ? (withAccount ? send : name.input) : c.input).focus();
  if (code) readPreview();
}
