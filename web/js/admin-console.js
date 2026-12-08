/*
 * Agora v2 — the user's interface, admin-console.js:
 * the cloisonned /admin console of the platform administrator: system health,
 * accounts and organizations, the machine fleet and its enrollments, telemetry
 * and feedback. Everything is read from GET /api/v3/admin/overview (strictly
 * sealed server-side to the platform administrator) then reduced by the
 * allowlist of admin-console-pure.js: no private thread, message or credential
 * is ever rendered here. The screen also carries the "Standard user view"
 * switch, which hides the admin chrome of the whole interface; the Options
 * menu keeps the way back.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { $, $$, ago, api, clear, errorBox, h, machineLabel, navigate, tag, when } from './core.js';
import { missedTick } from './core-pure.js';
import { getCurrentUser, stamp } from './state.js';
import { admT, adminViewState, filterMachines, filterUsers, healthCards,
  readViewMode, sanitizeOverview, writeViewMode } from './admin-console-pure.js';

// The console filters, kept between the 20 s rereads: a query in progress is
// not lost when the view refreshes.
const admState = { query: '', sort: 'created', machines: 'all' };

function storage() {
  try { return window.localStorage; } catch (e) { return null; }
}

/**
 * Everything the interface shows of the administration: the Admin tab (platform
 * administrators in admin mode alone) and the Options re-entry (platform
 * administrators in standard-user mode alone). Called by app.js once the
 * session is known, and after every switch; the labels follow the live
 * language, without touching the shared catalog.
 */
export function syncAdminChrome(session) {
  const view = adminViewState(session, storage());
  const tab = $('.tab[data-view="admin"]');
  if (tab) {
    tab.hidden = !view.adminTab;
    tab.textContent = admT('adm.tab');
  }
  const entry = $('#menu-pop .menu-item[data-view="admin"]');
  if (entry) {
    entry.hidden = !view.reentry;
    const name = $('.menu-name', entry);
    const help = $('.menu-help', entry);
    if (name) name.textContent = admT('adm.back_admin');
    if (help) help.textContent = admT('adm.back_admin_help');
  }
  const viewEl = $('#view-admin');
  if (viewEl) viewEl.setAttribute('aria-label', admT('adm.title'));
  return view;
}

// A live language change re-says the two labels; nothing else moves.
addEventListener('agora:lang', () => { syncAdminChrome(currentUserSession()); });

// The Options entry is the way back: entering the console from standard-user
// view restores the admin mode (the Admin tab comes back) before the screen
// itself is drawn — the generic navigation wiring of app.js does the rest.
const reentry = $('#menu-pop .menu-item[data-view="admin"]');
if (reentry) reentry.addEventListener('click', () => {
  if (readViewMode(storage()) === 'standard') {
    writeViewMode(storage(), 'admin');
    syncAdminChrome(currentUserSession());
  }
});

/**
 * The "Standard user view" switch, at the head of the console: one click hides
 * every admin screen (tab and console) and returns to the home; the Options
 * menu keeps the way back. `reload`: what reapplies the chrome after the
 * switch.
 */
function standardViewSwitch() {
  return h('button', { class: 'btn adm-switch', type: 'button',
    text: admT('adm.switch_standard'), title: admT('adm.switch_standard_help'),
    onclick: () => {
      writeViewMode(storage(), 'standard');
      syncAdminChrome(currentUserSession());
      navigate('/');
    } });
}

/** The session as the chrome sees it: the signed-in account kept by state.js. */
function currentUserSession() {
  const user = getCurrentUser();
  return user ? { platform_admin: user.platform_admin } : null;
}

// -- the console -----------------------------------------------------------------------------

// The last overview read: the filters reread the lists from it, without a new
// request, between two ticks.
let lastOverview = null;

/**
 * The /admin screen: reads the platform overview (and the optional functional
 * telemetry), draws the four sections. The page is drawn once (title, switch,
 * filters); the 20 s tick then refreshes the data zones alone, so a query in
 * progress keeps both its value and its focus. `opts`: the options of `api`
 * (`{delaiMs}`, the timeout of a poll), carried by the tick only.
 */
export async function loadAdminConsole(opts) {
  const el = $('#view-admin');
  if (!el) return;
  // Arriving on /admin in standard-user view (bookmark, direct path) is a
  // return: the admin mode comes back with the screen.
  const session = currentUserSession();
  if (session && session.platform_admin && readViewMode(storage()) === 'standard') {
    writeViewMode(storage(), 'admin');
    syncAdminChrome(session);
  }
  const page = $('.adm-page', el) || mountConsole(el);
  const zones = {};
  for (const z of $$('[data-adm-zone]', page)) zones[z.dataset.admZone] = z;

  let raw;
  let telemetry = null;
  try {
    // The functional telemetry is optional: a platform without it keeps the
    // section, with its clean placeholder.
    const readTelemetry = api('GET', '/api/v3/admin/telemetry/functional', undefined, opts)
      .catch((e) => (missedTick(e) ? Promise.reject(e) : null));
    [raw, telemetry] = await Promise.all([
      api('GET', '/api/v3/admin/overview', undefined, opts), readTelemetry]);
  } catch (e) {
    if (missedTick(e)) return; // a missed tick: the view stays, the next one starts again
    if (e.status === 403) { // a non-admin session landed here: back to the home
      navigate('/');
      return;
    }
    if (e.status !== 401) {
      clear(zones.health).appendChild(errorBox(e));
    }
    return;
  }
  lastOverview = sanitizeOverview(raw);
  const stampEl = $('[data-adm-stamp]', page);
  if (stampEl) stampEl.textContent = admT('adm.updated', { quand: stamp() });

  drawHealth(zones.health, lastOverview.system);
  redrawLists(page, lastOverview);
  drawTelemetry(zones.telemetry, telemetry);
}

/** Draws the page skeleton, once: the controls stay, only the data moves. */
function mountConsole(el) {
  const queryInput = h('input', { type: 'search', class: 'adm-search', 'data-adm-query': '',
    placeholder: admT('adm.search_ph'), value: admState.query,
    'aria-label': admT('adm.search_ph'),
    oninput: (ev) => { admState.query = ev.currentTarget.value; redrawAll(); } });
  const sort = h('select', { class: 'adm-sort', 'data-adm-sort': '',
    'aria-label': admT('adm.sort_login'),
    onchange: (ev) => { admState.sort = ev.currentTarget.value; redrawAll(); } },
  ['created', 'login', 'machines', 'sessions'].map((k) => h('option', { value: k,
    selected: admState.sort === k, text: admT('adm.sort_' + k) })));
  const machineSeg = () => h('div', { class: 'seg adm-seg', role: 'group', 'aria-label': admT('adm.machines') },
    ['all', 'online', 'retired'].map((f) => h('button', {
      type: 'button', class: admState.machines === f ? 'on' : '',
      'aria-pressed': admState.machines === f ? 'true' : 'false',
      onclick: (ev) => {
        admState.machines = f;
        for (const b of ev.currentTarget.parentNode.children) b.classList.remove('on');
        ev.currentTarget.classList.add('on');
        redrawAll();
      } },
    admT('adm.machines_' + f))));
  return el.appendChild(h('div', { class: 'adm-page' },
    h('div', { class: 'adm-title' },
      h('div', null, h('h1', { text: admT('adm.title') }),
        h('p', { class: 'faint', text: admT('adm.subtitle') })),
      standardViewSwitch(),
      h('span', { class: 'adm-update faint', 'data-adm-stamp': '' })),
    h('div', { class: 'adm-grid' },
      h('section', { class: 'panel adm-section', 'aria-label': admT('adm.health') },
        h('div', { class: 'section-title' }, h('span', { text: admT('adm.health') })),
        h('div', { 'data-adm-zone': 'health' })),
      h('section', { class: 'panel adm-section', 'aria-label': admT('adm.users_orgs') },
        h('div', { class: 'section-title' }, h('span', { text: admT('adm.users_orgs') })),
        h('div', { class: 'adm-controls' }, queryInput, sort),
        h('div', { 'data-adm-zone': 'users' }),
        h('div', { class: 'adm-orgs', 'data-adm-orgs': '' })),
      h('section', { class: 'panel adm-section', 'aria-label': admT('adm.machines') },
        h('div', { class: 'section-title' }, h('span', { text: admT('adm.machines') })),
        machineSeg(),
        h('div', { 'data-adm-zone': 'machines' })),
      h('section', { class: 'panel adm-section', 'aria-label': admT('adm.telemetry') },
        h('div', { class: 'section-title' }, h('span', { text: admT('adm.telemetry') })),
        h('div', { 'data-adm-zone': 'telemetry' })))));
}

/** The lists from the last overview read (a filter or a tick). */
function redrawAll() {
  const page = $('.adm-page');
  if (page && lastOverview) redrawLists(page, lastOverview);
}

// -- system health ---------------------------------------------------------------------------

function drawHealth(zone, system) {
  const cards = healthCards(system);
  clear(zone).appendChild(h('div', { class: 'adm-cards' },
    cards.map((c) => h('div', { class: `adm-card${c.tone ? ' ' + c.tone : ''}` },
      h('span', { class: 'adm-card-label', text: c.label }),
      h('span', { class: 'adm-card-value', text: c.value })))));
}

function userLine(u) {
  return h('div', { class: 'adm-row' },
    h('span', { class: 'adm-who' },
      h('b', { text: u.login }),
      u.display_name && u.display_name !== u.login ? h('span', { class: 'faint', text: ` · ${u.display_name}` }) : null),
    u.platform_admin ? tag(admT('adm.user_admin'), 'op') : null,
    u.state !== 'active' ? tag(admT('adm.user_suspended'), 'warn') : null,
    h('span', { class: 'adm-facts faint',
      text: `${admT('adm.user_machines', { n: u.machine_count || 0 })} · ${admT('adm.user_sessions', { n: u.session_count || 0 })}` }),
    h('span', { class: 'adm-when faint', text: when(u.created_at) }));
}

function orgLine(o) {
  return h('div', { class: 'adm-row' },
    h('span', { class: 'adm-who' }, h('b', { text: o.name })),
    h('span', { class: 'adm-facts faint', text: admT('adm.org_members', { n: o.member_count || 0, t: o.team_count || 0 }) }));
}

// -- machines & enrollments ------------------------------------------------------------------

function machineLine(m) {
  return h('div', { class: 'adm-row' },
    machineLabel(m.name),
    m.is_operator ? tag(admT('adm.machine_operator'), 'faint') : null,
    m.retired ? tag(admT('adm.machine_retired'), 'warn')
      : tag(admT(m.online ? 'adm.machine_online' : 'adm.machine_offline'),
        m.online ? 'frais' : 'faint'),
    h('span', { class: 'adm-faint faint', text: m.owner_login || '—' }),
    h('span', { class: 'adm-when faint',
      text: m.last_seen_at ? admT('adm.machine_seen', { quand: ago(m.last_seen_at) }) : admT('adm.machine_never') }));
}

// -- telemetry & feedback --------------------------------------------------------------------

function drawTelemetry(zone, telemetry) {
  const items = (telemetry && telemetry.items) || [];
  if (!items.length) {
    // Absent or not mounted: the section stays, clean and explicit.
    clear(zone).appendChild(h('div', { class: 'empty', text: admT('adm.telemetry_absent') }));
    return;
  }
  clear(zone).appendChild(h('div', { class: 'card adm-telemetry' },
    items.slice(0, 20).map((x) => h('div', { class: 'adm-row' },
      h('span', { class: 'adm-who' }, h('b', { text: x.name || x.kind || '—' })),
      h('span', { class: 'adm-facts faint', text: String(x.summary || x.detail || '') }),
      x.at ? h('span', { class: 'adm-when faint', text: when(x.at) }) : null))));
}

// -- the lists (reread in place, without touching the controls) ------------------------------

function redrawLists(page, overview) {
  const usersZone = $('[data-adm-zone="users"]', page);
  const orgsZone = $('[data-adm-orgs]', page);
  const machinesZone = $('[data-adm-zone="machines"]', page);
  if (!usersZone) return;

  const users = filterUsers(overview.users, { query: admState.query, sort: admState.sort });
  clear(usersZone).appendChild(users.length
    ? h('div', { class: 'adm-list' }, users.map(userLine))
    : h('div', { class: 'empty', text: admT('adm.empty_users') }));

  if (orgsZone) {
    const orgs = overview.organizations || [];
    clear(orgsZone).appendChild(orgs.length
      ? h('div', { class: 'adm-list' }, orgs.map(orgLine))
      : h('div', { class: 'empty', text: admT('adm.empty_orgs') }));
  }

  if (machinesZone) {
    const machines = filterMachines(overview.machines,
      { query: admState.query, filter: admState.machines });
    clear(machinesZone).appendChild(machines.length
      ? h('div', { class: 'adm-list' }, machines.map(machineLine))
      : h('div', { class: 'empty', text: admT('adm.empty_machines') }));
  }
}
