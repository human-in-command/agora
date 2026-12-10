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
import { buildConductCardModel, conductT, sanitizeConductTelemetry } from './admin-conduct-pure.js';
import { MIN_USES_FOR_RATE, buildCommandsCardModel, commandsT, sanitizeCommandUsage } from './admin-commands-pure.js';

// The console filters, kept between the 20 s rereads: a query in progress is
// not lost when the view refreshes.
const admState = { query: '', sort: 'created', machines: 'all', conductWindow: '7d', commandsWindow: '7d' };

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

// The last overview and conduct telemetry read: filters and window toggles
// redraw in place, without a new request, between two ticks.
let lastOverview = null;
let lastConduct = null;
let lastCommands = null;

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
  lastConduct = sanitizeConductTelemetry(telemetry);
  lastCommands = sanitizeCommandUsage(telemetry);
  const stampEl = $('[data-adm-stamp]', page);
  if (stampEl) stampEl.textContent = admT('adm.updated', { quand: stamp() });

  drawHealth(zones.health, lastOverview.system);
  redrawLists(page, lastOverview);
  drawConduct(zones.conduct, lastConduct);
  drawCommands(zones.commands, lastCommands);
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
  const conductSeg = () => h('div', { class: 'seg adm-conduct-seg', role: 'group', 'aria-label': conductT('cond.title') },
    ['7d', '30d'].map((w) => h('button', {
      type: 'button', class: admState.conductWindow === w ? 'on' : '',
      'aria-pressed': admState.conductWindow === w ? 'true' : 'false',
      onclick: (ev) => {
        admState.conductWindow = w;
        for (const b of ev.currentTarget.parentNode.children) {
          b.classList.remove('on');
          b.setAttribute('aria-pressed', 'false');
        }
        ev.currentTarget.classList.add('on');
        ev.currentTarget.setAttribute('aria-pressed', 'true');
        const zone = $('[data-adm-zone="conduct"]', el);
        if (zone) drawConduct(zone, lastConduct);
      } },
    conductT('cond.win_' + w))));
  const commandsSeg = () => h('div', { class: 'seg adm-conduct-seg', role: 'group', 'aria-label': commandsT('cmd.title') },
    ['7d', '30d'].map((w) => h('button', {
      type: 'button', class: admState.commandsWindow === w ? 'on' : '',
      'aria-pressed': admState.commandsWindow === w ? 'true' : 'false',
      onclick: (ev) => {
        admState.commandsWindow = w;
        for (const b of ev.currentTarget.parentNode.children) {
          b.classList.toggle('on', b === ev.currentTarget);
          b.setAttribute('aria-pressed', b === ev.currentTarget ? 'true' : 'false');
        }
        drawCommands($('[data-adm-zone="commands"]', el), lastCommands);
      } },
    commandsT('cmd.win_' + w))));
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
      h('section', { class: 'panel adm-section adm-conduct-section', 'aria-label': conductT('cond.title') },
        h('div', { class: 'adm-conduct-head' },
          h('div', { class: 'section-title' }, h('span', { text: conductT('cond.title') })),
          conductSeg()),
        h('div', { 'data-adm-zone': 'conduct' })),
      h('section', { class: 'panel adm-section adm-wide', 'aria-label': commandsT('cmd.title') },
        h('div', { class: 'adm-conduct-head' },
          h('div', { class: 'section-title' }, h('span', { text: commandsT('cmd.title') })),
          commandsSeg()),
        h('div', { 'data-adm-zone': 'commands' })),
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
    m.retired ? tag(admT('adm.machine_retired'), 'warn')
      : tag(admT(m.online ? 'adm.machine_online' : 'adm.machine_offline'),
        m.online ? 'frais' : 'faint'),
    h('span', { class: 'adm-faint faint', text: m.owner_login || '—' }),
    h('span', { class: 'adm-when faint',
      text: m.last_seen_at ? admT('adm.machine_seen', { quand: ago(m.last_seen_at) }) : admT('adm.machine_never') }));
}

// -- discipline & guardrails -----------------------------------------------------------------

function drawConduct(zone, sanitized) {
  if (!zone) return;
  const model = buildConductCardModel(sanitized, admState.conductWindow, { maxAgents: 8 });
  clear(zone);
  if (!model.available) {
    zone.appendChild(h('div', { class: 'empty', text: conductT('cond.unavailable') }));
    return;
  }
  const kpiBar = h('div', { class: 'adm-conduct-kpis' },
    model.kpis.map((k) => h('div', { class: `adm-card${k.tone ? ' ' + k.tone : ''}` },
      h('span', { class: 'adm-card-label', text: k.label }),
      h('span', { class: 'adm-card-value', text: k.value }))));
  zone.appendChild(kpiBar);

  if (model.empty) {
    zone.appendChild(h('div', { class: 'empty adm-conduct-empty', text: conductT('cond.empty', { days: model.days }) }));
    return;
  }

  if (model.rules.length) {
    zone.appendChild(h('div', { class: 'adm-conduct-sub faint', text: conductT('cond.by_rule') }));
    zone.appendChild(h('table', { class: 'adm-conduct-table' },
      h('thead', null, h('tr', null,
        h('th', { text: conductT('cond.col_rule') }),
        h('th', { class: 'num', text: conductT('cond.col_reminded') }),
        h('th', { class: 'num', text: conductT('cond.col_followed') }),
        h('th', { class: 'num', text: conductT('cond.col_ignored') }),
        h('th', { class: 'num', text: conductT('cond.col_blocked') }),
        h('th', { class: 'num', text: conductT('cond.col_rate') }))),
      h('tbody', null, model.rules.map((r) => h('tr', null,
        h('td', { class: 'adm-conduct-name', title: r.rule, text: r.label }),
        h('td', { class: 'num mono', text: String(r.reminded) }),
        h('td', { class: 'num mono', text: String(r.followed) }),
        h('td', { class: 'num mono', text: String(r.ignored) }),
        h('td', { class: `num mono${r.blockedTone ? ' ' + r.blockedTone : ''}`, text: String(r.blocked) }),
        h('td', { class: `num mono${r.rateTone ? ' ' + r.rateTone : ''}`, text: r.rateText }))))));
  }

  if (model.agents.length) {
    zone.appendChild(h('div', { class: 'adm-conduct-sub faint', text: conductT('cond.by_agent') }));
    zone.appendChild(h('table', { class: 'adm-conduct-table' },
      h('thead', null, h('tr', null,
        h('th', { text: conductT('cond.col_agent') }),
        h('th', { class: 'num', text: conductT('cond.col_reminded') }),
        h('th', { class: 'num', text: conductT('cond.col_followed') }),
        h('th', { class: 'num', text: conductT('cond.col_ignored') }),
        h('th', { class: 'num', text: conductT('cond.col_blocked') }),
        h('th', { class: 'num', text: conductT('cond.col_rate') }))),
      h('tbody', null, model.agents.map((a) => h('tr', null,
        h('td', { class: 'adm-conduct-name mono', text: a.handle }),
        h('td', { class: 'num mono', text: String(a.reminded) }),
        h('td', { class: 'num mono', text: String(a.followed) }),
        h('td', { class: 'num mono', text: String(a.ignored) }),
        h('td', { class: `num mono${a.blockedTone ? ' ' + a.blockedTone : ''}`, text: String(a.blocked) }),
        h('td', { class: `num mono${a.rateTone ? ' ' + a.rateTone : ''}`, text: a.rateText }))))));
    if (model.extraAgentCount > 0) {
      zone.appendChild(h('div', { class: 'adm-conduct-more faint', text: conductT('cond.more_agents', { n: model.extraAgentCount }) }));
    }
  }
}

// -- agent commands --------------------------------------------------------------------------

/** A table of the card: `cols` `[{label, tip, num}]`, then rows of cells. */
function commandsTable(cols, rows) {
  return h('div', { class: 'adm-scroll' }, h('table', { class: 'adm-conduct-table' },
    h('thead', null, h('tr', null, cols.map((c) => h('th', { class: c.num ? 'num' : '', title: c.tip || null, text: c.label })))),
    h('tbody', null, rows.map((cells) => h('tr', null, cells)))));
}

function drawCommands(zone, sanitized) {
  if (!zone) return;
  const model = buildCommandsCardModel(sanitized, admState.commandsWindow);
  clear(zone);
  if (!model.available || model.empty) {
    zone.appendChild(h('div', { class: 'empty adm-conduct-empty',
      text: model.available ? commandsT('cmd.empty', { days: model.days }) : commandsT('cmd.unavailable') }));
    return;
  }
  const col = (key, tip) => ({ label: commandsT('cmd.col_' + key), tip: tip ? commandsT('cmd.tip_' + key) : null, num: true });
  const name = (text) => h('td', { class: 'adm-conduct-name mono', text });
  const num = (v, tone) => h('td', { class: `num mono${tone ? ' ' + tone : ''}`, text: String(v) });
  const counts = [col('uses'), col('failures', true), col('refused', true)];
  const countCells = (x) => [num(x.uses), num(x.failures, x.tone), num(x.refused)];

  zone.appendChild(commandsTable(
    [{ label: commandsT('cmd.col_command') }, ...counts, { label: commandsT('cmd.col_error') }, col('p50', true), col('p95', true)],
    model.commands.map((c) => [name(c.command), ...countCells(c),
      h('td', { class: 'mono faint', text: c.error }), num(c.p50), num(c.p95)])));
  if (model.extraCommands) {
    zone.appendChild(h('div', { class: 'adm-conduct-more faint', text: commandsT('cmd.more', { n: model.extraCommands }) }));
  }

  const agents = (title, tip, rows) => h('div', null,
    h('div', { class: 'adm-conduct-sub faint', title: tip, text: title }),
    rows.length
      ? commandsTable([{ label: commandsT('cmd.col_agent') }, ...counts], rows.map((a) => [name(a.handle), ...countCells(a)]))
      : h('div', { class: 'faint', text: commandsT('cmd.no_failing') }));
  if (model.active.length) {
    zone.appendChild(h('div', { class: 'adm-commands-agents' },
      agents(commandsT('cmd.most_active'), null, model.active),
      agents(commandsT('cmd.most_failing'), commandsT('cmd.most_failing_tip', { n: MIN_USES_FOR_RATE }), model.failing)));
  }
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
