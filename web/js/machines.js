/*
 * Agora v2 — the user's interface, machines.js:
 * the "Machines" screen, as one board (GH #3): a column per machine, and in rows what the
 * user decides. At the top, each machine: its sphere (a dot per session, machine-sphere.js),
 * its name, its state, "···"; below, what awaits a decision; then the rights of the machine (launch on the others, accept new projects), its
 * tools (a click on the name opens its sheet) and its projects, under their
 * filter. On a phone, one machine at a time: a rail of the machines, and the sheet of the
 * one in the middle. What is rare stands behind "···": its sessions (the Sessions screen),
 * its folders, its details (connector, accounts, administration drawn by admin.js), and
 * "Reconnect" on one that is off. "Connect a machine" stands in the corner of the board
 * (machine-connect.js); at the foot, the ignored projects, the machines at rest and the
 * removed ones. Two more views, drawn by tool-sheet.js: /machines/tools/<tool>, the sheet of
 * a tool, and /machines/tools, all of them side by side.
 *
 * Inventory/project lines live in machines-inventory.js (re-exported here for Projects and
 * Subscriptions); interactive cells and header controls live in machines-cells.js; cell
 * calculations live in machines-board-pure.js. Code, API routes and internal names keep "poste".
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { $, api, clear, errorBox, h, toolName } from './core.js';
import { isPlatformAdmin, setBadge } from './state.js';
import { enrollDesk, freshAnnouncement, machineAdmin, readAdminMachines,
  readEnrollments, removedBlock } from './admin.js';
import { connectButton, connecting, connectPanel, reconnectButton, reconnectPanel } from './machine-connect.js';
import { connectableTools } from './outils.js';
import { tn, tp } from './i18n-pure.js';
import { contextMode } from './context-filter-pure.js';
import { currentContextFilter } from './context-filter.js';
import { machineLentSummaryLine, readDispositions } from './layouts.js';
import { machinesSheet } from './machines-pure.js';
import { placeRepositories } from './repositories-pure.js';
import { missedTick } from './core-pure.js';
import { capPending, filterItems, filterVisible, mergeViewState, pendingActions, pendingFor,
  restorable, sameSkip, sameSnapshot, snapshotOf, typingSkip } from './machines-view-pure.js';
import { anyLaunchRight, boardColumns, ignoredRepos, pendingRows, projectRows, toolRows,
  trustOf, withoutPending } from './machines-board-pure.js';
import { compareLink, placeToolStrip, toolComparison, toolSheet } from './tool-sheet.js';
import { toolsTarget } from './tool-sheet-pure.js';
import { accountsLines, action, connectorFacts, groupInv, icon, ignoredLines, lineSystem,
  machineFlow, machineTools, repoLine, rootBlocks, sectionIgnores, setDefaultReload,
  tagConnector } from './machines-inventory.js';
import { createMachineCells, machineState, message, pendingLabel, projectName, sphere,
  sphereHead, toolTitle } from './machines-cells.js';

export { action, repoLine, sectionIgnores, tagConnector };

// -- the view state
// ---------------------------------------------------------------------------------
//
// What is unfolded (a machine's panel), the machine chosen on a phone and
// the project filter are the user's: kept across rereads and for the browser session.

const VIEW_KEY = 'agora.machines.view';
const PHONE = globalThis.matchMedia ? globalThis.matchMedia('(max-width: 760px)') : { matches: false };
let view = readView();
let focusedKey = null;      // the key that had the focus before the rebuild under way
let pendingDrawn = [];      // the decisions last drawn (where the focus goes after an action)
let asking = null;          // the key of the disc whose unticking awaits a confirmation
let focusTarget = null;     // the key to focus once the view is reread ('title': the screen's)
let pendingMore = false;    // "See the N others" unfolded
const examined = new Set(); // the enrollment codes unfolded in place

function readView() {
  try { return mergeViewState(JSON.parse(sessionStorage.getItem(VIEW_KEY)), null); } catch (e) { return mergeViewState(null, null); }
}
function saveView() {
  try { sessionStorage.setItem(VIEW_KEY, JSON.stringify(view)); } catch (e) { /* private mode: kept in memory */ }
}
let target = null;          // the view the address asks: a tool, the comparison; null: the board
let lit = null;             // the tool whose sheet leads to the comparison
let boardScroll = 0;        // where the board was when a tool was opened

/**
 * The address asks the Machines screen for a tool or the comparison (`segments`: after
 * `machines`); the screen is drawn at once from what was read, if it was. `shown`: the
 * Machines screen was already the one displayed.
 */
export function askMachines(segments, shown) {
  const next = toolsTarget(segments);
  const from = target;
  if (JSON.stringify(next) === JSON.stringify(from)) return;
  const page = $('main');
  if (!from && shown) boardScroll = page.scrollTop;
  if (!next) lit = null;
  else if (next.compare) lit = (shown && from && from.tool) || null;
  target = next;
  asking = null;
  if (!lastLoaded || !$('#view-postes .machines-page')) return;
  redraw();
  if (!shown) return;
  page.scrollTop = next ? 0 : boardScroll;
  if (next) $('#view-postes h1').focus({ preventScroll: true });
  else if (from && from.tool) focusOn(`sheet|${from.tool}`);
}

/** Draws the screen again as last read. */
function redraw() {
  if (lastLoaded) renderMachineScreen($('#view-postes'), lastLoaded, true);
}

/** Puts the focus on the control of that key. */
function focusOn(key) {
  const el = $(`#view-postes [data-key="${CSS.escape(key)}"]`);
  if (el) el.focus({ preventScroll: true });
}

/** Changes what is unfolded, then draws it. */
function show(change) {
  Object.assign(view, change);
  saveView();
  redraw();
}

// What connecting a machine needs of the screen: drawing it again as read, rereading it, and
// the machines it read.
const CONNECT_VIEW = {
  redraw,
  reload: () => loadMachineScreen(),
  machines: () => (lastLoaded && lastLoaded.data.machines) || [],
};

if (PHONE.addEventListener) {
  PHONE.addEventListener('change', () => {
    const el = $('#view-postes');
    if (el && el.classList.contains('on')) redraw();
  });
}

/** Opens a panel of a machine; `then`: the button of that panel to press. */
function openPanel(c, kind, then = null) {
  show({ panel: { id: c.id, kind }, sel: c.id });
  const box = document.getElementById('mb-panel');
  if (!box) return;
  box.focus({ preventScroll: true });
  const b = then && box.querySelector(then);
  if (b) {
    const fold = b.closest('details');
    if (fold) fold.open = true;
    b.click();
  }
  (b || box).scrollIntoView({ block: 'nearest' });
}

const cells = createMachineCells({
  getAsking: () => asking,
  setAsking: (k) => { asking = k; },
  setFocusTarget: (k) => { focusTarget = k; },
  getPendingDrawn: () => pendingDrawn,
  getPendingMore: () => pendingMore,
  togglePendingMore: () => { pendingMore = !pendingMore; },
  examined,
  redraw,
  focusOn,
  openPanel,
  reload: loadMachineScreen,
  connectView: CONNECT_VIEW,
});

setDefaultReload(loadMachineScreen);

/** After an action: the focus on its control, or on the next decision, else on the title. */
function placeFocusAfterAction(el) {
  if (!focusTarget) return;
  const focusKey = focusTarget;
  focusTarget = null;
  const at = [...el.querySelectorAll('[data-key]')].find((x) => x.dataset.key === focusKey);
  const b = at && (at.matches('button') ? at : at.querySelector('button:not([aria-disabled="true"])'));
  (b || el.querySelector('h1')).focus({ preventScroll: true });
}

// -- panels under the machine heads
// ---------------------------------------------------------------------------------

/** The panel "Folders" or "Details" of a machine. */
function machinePanel(c, m) {
  const p = c.host;
  const folders = view.panel.kind === 'folders';
  const roots = (p && p.inventory && p.inventory.roots) || [];
  const accounts = p ? (p.tool_accounts || []).map((id) => m.accountsById.get(id)).filter(Boolean) : [];
  const body = folders
    ? (roots.length ? rootBlocks(p, roots) : h('div', { class: 'faint mb-empty', text: tp('machines.no_root') }))
    : [p ? h('div', { class: 'mb-facts' }, tagConnector(p), lineSystem(p.system)) : null,
      p ? connectorFacts(p) : null, p ? machineFlow(p) : null,
      accounts.length ? groupInv(tp('machines.accounts'), accountsLines(p, accounts)) : null,
      // Shown when agents of this machine are shared with a team; managed on the Teams screen.
      p ? machineLentSummaryLine(p.machine, m.availabilities && m.availabilities.items) : null,
      // Its token, its identities, "Merge…", "Remove…": for the one who administers it.
      c.token ? machineAdmin(c.token, m.tokensList, loadMachineScreen) : null];
  return h('section', { class: 'mb-panel', id: 'mb-panel', tabindex: '-1', 'aria-labelledby': 'mb-panel-title' },
    h('div', { class: 'mb-panel-h' }, h('h2', { id: 'mb-panel-title', text: `${c.name} · ${tp(folders ? 'machines.folders' : 'machines.details')}` }),
      h('button', { class: 'btn small', type: 'button', text: tp('common.close'), onclick: () => show({ panel: null }) })),
    body);
}

/** The panels open under the heads: connecting, reconnecting, a machine's own. */
function openPanels(columns, m) {
  const own = view.panel && columns.find((c) => String(c.id) === String(view.panel.id));
  const out = [connectPanel(CONNECT_VIEW, (p) => machineTools(p).filter((o) => o.etat !== 'excluded' && o.etat !== 'absent').length),
    // The pending codes are examined in the board; the desk keeps its guide and the last
    // decisions.
    connecting() && m.enrollments ? enrollDesk({ pending: { items: [] }, recent: m.enrollments.recent }, loadMachineScreen) : null,
    ...columns.map((c) => (c.host ? reconnectPanel(c.host, CONNECT_VIEW) : null)),
    own ? machinePanel(own, m) : null].filter(Boolean);
  return out.length ? h('div', { class: 'mb-panels' }, out) : null;
}

// -- the board
// ---------------------------------------------------------------------------------

function pageTitle() {
  return h('div', { class: 'machines-title mb-title' }, h('h1', { tabindex: '-1', text: tp('nav.postes') }), connectButton(CONNECT_VIEW));
}

/** A row: its label, then a cell per machine (`cell(column, msg)`), then its message. */
function boardRow(label, columns, cell, cssClass = '') {
  const msg = message();
  return h('div', { class: `mb-row ${cssClass}`.trim() }, h('div', { class: 'mb-label' }, label),
    columns.map((c) => h('div', { class: 'mb-cell' }, cell(c, msg))), msg);
}

function boardSection(title, aside = null) {
  return h('div', { class: 'mb-section' }, h('h2', { text: title }), aside);
}

/** The field that filters the projects; null under FILTER_FROM of them. `draw(query)`. */
function projectFilter(n, draw) {
  if (!filterVisible({ n, query: view.query, focused: focusedKey === 'field|filter|projects', wasShown: view.shown })) {
    view.query = '';
    view.shown = false;
    return null;
  }
  view.shown = true;
  const input = h('input', { type: 'search', class: 'mb-filter', value: view.query, placeholder: tp('machines.search_project'),
    'aria-label': tp('machines.search_project'), autocomplete: 'off', spellcheck: 'false', dataset: { key: 'filter|projects', pollFree: '' } });
  input.addEventListener('input', () => { view.query = input.value; saveView(); draw(input.value); });
  return input;
}

/**
 * The projects, under their filter; nothing when all of them await a decision above.
 * `line(row)`: the row of a project; `total`: how many there are, waiting included.
 */
function projectList(rows, line, title, total) {
  if (!rows.length && total) return null;
  const box = h('div', { class: 'mb-list' });
  const draw = (q) => {
    const found = filterItems(rows, q, (r) => [r.name, ...[...r.cells.values()].flatMap((x) => x.repos.map((d) => d.path))]);
    box.replaceChildren(...(found.length ? found.map(line)
      : [h('div', { class: 'faint mb-empty', text: tp(rows.length ? 'machines.filter_none' : 'machines.no_depot_declared') })]));
  };
  const filter = projectFilter(rows.length, draw);
  draw(view.query);
  return [boardSection(title, filter), box];
}

/** What to do on a machine without any tool. */
const noTool = () => h('p', { class: 'mb-empty', text: tp('machines.no_tool', { tools: connectableTools().join(', ') }) });

function pendingRow(row, columns, m) {
  if (row.kind === 'enrollment') return cells.enrollmentRow(row, m);
  const tool = row.kind === 'tool' ? m.tools.find((r) => r.tool === row.key) : null;
  const project = row.kind === 'repository' ? m.projects.find((r) => r.key === row.key) : null;
  return boardRow(pendingLabel(row, m), columns, (c, msg) => {
    const x = row.items.get(c.id);
    if (x) return cells.pendingChoice(x, msg);
    return tool ? cells.toolCell(c, tool, msg, m.accountsById) : project ? cells.projectCell(c, project, msg, m.claimed) : null;
  }, 'mb-go');
}

/** The board: a column per machine. */
function boardView(columns, m) {
  const toolLine = (r) => boardRow(toolTitle(r.tool, r.deprecated), columns, (c, msg) => cells.toolCell(c, r, msg, m.accountsById));
  const { visible, rest } = capPending(m.pending);
  const tools = withoutPending(m.tools, m.pending, 'tool');
  const rights = [
    anyLaunchRight(columns, m.machines) ? boardRow(tp('machines.right_launch'), columns, (c, msg) => cells.launchCell(c, msg, m.machines), 'mb-right') : null,
    columns.some((c) => trustOf(c.host)) ? boardRow(tp('machines.right_trust'), columns, cells.trustCell, 'mb-right') : null].filter(Boolean);
  return h('div', { class: 'mb-scroll' }, h('div', { class: `mb-board n${Math.min(columns.length, 5)}`, style: `--n:${columns.length}` },
    h('div', { class: 'mb-bands', 'aria-hidden': 'true' }, h('i'), columns.map((c) => h('b', { class: c.health }))),
    h('div', { class: 'mb-row mb-spheres' }, pageTitle(), columns.map(sphereHead)),
    h('div', { class: 'mb-row mb-heads' }, h('div'), columns.map((c, i) => h('div', { class: `mb-head ${c.health}` },
      h('div', { class: 'mb-owner', text: c.owner && c.owner !== (columns[i - 1] || {}).owner ? tp('machines.owned_by', { owner: c.owner }) : '' }),
      h('span', { class: 'mb-machine', text: c.name }), machineState(c),
      c.health === 'cut' && c.host ? reconnectButton(c.host, CONNECT_VIEW) : null, cells.machineMenu(c, m)))),
    openPanels(columns, m),
    (pendingMore ? m.pending : visible).map((r) => pendingRow(r, columns, m)), cells.pendingMoreButton(rest),
    rights.length ? [boardSection(tp('machines.rights')), rights] : null,
    tools.length || !m.tools.length ? [boardSection(tp('machines.tools'), m.tools.length ? compareLink() : null), tools.length ? tools.map(toolLine) : noTool()] : null,
    projectList(withoutPending(m.projects, m.pending, 'repository'), (r) => boardRow(projectName(r, columns, m.claimed), columns,
      (c, msg) => cells.projectCell(c, r, msg, m.claimed)), tp('machines.repos'), m.projects.length)));
}

// -- the phone
// ---------------------------------------------------------------------------------

/** A line of the sheet: its label, then what it holds. */
function sheetLine(label, content, msg, cssClass = '') {
  return h('div', { class: `mb-line ${cssClass}`.trim() }, h('div', { class: 'mb-label' }, label), h('div', { class: 'mb-cell' }, content), msg);
}

/** The sheet of one machine: what awaits, its rights, its tools, its projects. */
function machineSheet(c, m) {
  const line = (label, cell, cssClass) => { const msg = message(); const x = cell(msg); return x ? sheetLine(label, x, msg, cssClass) : null; };
  const here = (r) => r.cells.has(c.id);
  const pending = m.pending.filter((r) => r.kind === 'enrollment' || r.items.has(c.id));
  const { visible, rest } = capPending(pending);
  const rights = [line(tp('machines.right_launch'), (msg) => cells.launchCell(c, msg, m.machines), 'mb-right'),
    line(tp('machines.right_trust'), (msg) => cells.trustCell(c, msg), 'mb-right')].filter(Boolean);
  const tools = withoutPending(m.tools, pending, 'tool').filter(here);
  return h('div', { class: 'mb-sheet' },
    openPanels(m.columns, m),
    c.health === 'cut' && c.host ? reconnectButton(c.host, CONNECT_VIEW) : null,
    (pendingMore ? pending : visible).map((r) => (r.kind === 'enrollment' ? cells.enrollmentRow(r, m)
      : line(pendingLabel(r, m), (msg) => cells.pendingChoice(r.items.get(c.id), msg), 'mb-go'))),
    cells.pendingMoreButton(rest),
    rights.length ? [boardSection(tp('machines.its_rights')), rights] : null,
    tools.length || !m.tools.some(here) ? [boardSection(tp('machines.its_tools'), m.tools.length ? compareLink() : null), tools.length
      ? tools.map((r) => line(toolTitle(r.tool, r.deprecated), (msg) => cells.toolCell(c, r, msg, m.accountsById))) : noTool()] : null,
    projectList(withoutPending(m.projects, pending, 'repository').filter(here),
      (r) => line(projectName(r, [c], m.claimed), (msg) => cells.projectCell(c, r, msg, m.claimed)), tp('machines.its_projects'), m.projects.filter(here).length));
}

/** One machine at a time: the rail of the machines, then the sheet of the one chosen. */
function phoneView(columns, m) {
  const chosen = columns.find((c) => String(c.id) === String(view.sel))
    || columns.find((c) => m.pending.some((r) => r.items.has(c.id))) || columns[0];
  const rail = h('div', { class: 'mb-rail' }, columns.map((c) => {
    const n = pendingFor(pendingDrawn, c.id);
    const on = c === chosen;
    return h('div', { class: `mb-pick ${c.health}${on ? ' on' : ''}`, dataset: { id: String(c.id) } },
      h('button', { class: 'mb-pick-b', type: 'button', 'aria-pressed': String(on), dataset: { key: `pick|${c.id}` }, onclick: () => show({ sel: c.id }) },
        sphere(c), h('span', { class: 'mb-machine' }, c.name, n ? h('i', { class: 'mb-bead', title: tn('machines.to_decide', n), text: String(n) }) : null), machineState(c),
        c.owner ? h('span', { class: 'mb-owner', text: tp('machines.owned_by', { owner: c.owner }) }) : null),
      on ? cells.machineMenu(c, m) : null);
  }));
  // A swipe chooses the machine that stops in the middle.
  let settle = null;
  rail.addEventListener('scroll', () => {
    clearTimeout(settle);
    settle = setTimeout(() => {
      if (!rail.isConnected || rail.dataset.placing) return;
      const middle = rail.scrollLeft + rail.clientWidth / 2;
      const gap = (x) => Math.abs(x.offsetLeft + x.offsetWidth / 2 - middle);
      const nearest = [...rail.children].reduce((a, b) => (gap(b) < gap(a) ? b : a));
      const id = nearest.dataset.id;
      if (id !== String(chosen.id)) show({ sel: columns.find((c) => String(c.id) === id).id });
    }, 140);
  }, { passive: true });
  return h('div', { class: 'mb-phone' }, pageTitle(), rail, machineSheet(chosen, m));
}

/** Centers the machine chosen on the rail, without taking it for a swipe. */
function placeRail(el) {
  const rail = el.querySelector('.mb-rail');
  const on = rail && rail.querySelector('.mb-pick.on');
  if (!on) return;
  rail.dataset.placing = '1';
  rail.scrollLeft = on.offsetLeft + on.offsetWidth / 2 - rail.clientWidth / 2;
  setTimeout(() => { delete rail.dataset.placing; }, 250);
}

/** The ignored projects of the caller's machines, folded; null without any. */
function ignoredSection(columns, claimed) {
  const groups = columns.filter((c) => c.host && c.mine).map((c) => [c, ignoredRepos(c.host)]).filter(([, l]) => l.length);
  if (!groups.length) return null;
  return h('details', { class: 'dp-ignores', dataset: { key: 'ignored|all' } },
    h('summary', { class: 'dp-under-title', text: tp('machines.ignored_n', { n: groups.reduce((n, [, l]) => n + l.length, 0) }) }),
    groups.map(([c, l]) => groupInv(c.name, ignoredLines(c.host, l, loadMachineScreen, claimed))));
}

// -- the view state across the beat's rebuild (GH #3, F4)
// ---------------------------------------------------------------
//
// A field keeps its key from its `data-key`, else its `id`; a fold (`details`) or a
// confirmation box (`[data-keep-hidden]`) from its `data-key`. Checkboxes are not kept:
// their state is the server's.
const FIELDS = 'input:not([type=checkbox]):not([type=radio]), select, textarea';
const keyOf = (n) => n.dataset.key || n.id || null;
let lastSnapshot = null;
let lastLoaded = null;
let renderedAt = 0;          // when the view was last drawn (ms)
let typingSince = null;      // when a beat first waited for the user typing in a filter

/**
 * Whether the user is typing in a non-empty filter of the view. The other fields of the
 * view (an enrollment's name or reason, a removal's cause) keep stopping the beat entirely
 * (`busy`, state.js); a filter is `data-poll-free` and waits a bounded time here.
 */
function typingIn(el) {
  const a = document.activeElement;
  return !!a && el.contains(a) && a.hasAttribute('data-poll-free') && a.value !== '';
}

/** What the user changed in the view, per key, and the key that has the focus. */
function captureView(el) {
  const saved = new Map();
  el.querySelectorAll(FIELDS).forEach((n) => {
    const k = keyOf(n);
    if (!k) return;
    let start = null;
    let end = null;
    try { start = n.selectionStart; end = n.selectionEnd; } catch (e) { /* select, number: no caret */ }
    saved.set(`field|${k}`, { value: n.value, start, end });
  });
  el.querySelectorAll('details[data-key]').forEach((n) => saved.set(`fold|${n.dataset.key}`, { open: n.open }));
  el.querySelectorAll('[data-keep-hidden][data-key]').forEach((n) => saved.set(`box|${n.dataset.key}`, { hidden: n.hidden }));
  const a = document.activeElement;
  const focus = a && el.contains(a) && a !== el ? (a.matches(FIELDS) ? `field|${keyOf(a)}` : keyOf(a)) : null;
  return { saved, focus };
}

/** Puts back on the rebuilt view what `captureView` recorded. */
function restoreView(el, { saved, focus }) {
  el.querySelectorAll(FIELDS).forEach((n) => {
    const r = restorable(saved.get(`field|${keyOf(n)}`), 'field');
    if (!r) return;
    n.value = r.value;
    if (focus === `field|${keyOf(n)}`) {
      n.focus({ preventScroll: true });
      try { n.setSelectionRange(r.start, r.end); } catch (e) { /* no caret */ }
    }
  });
  el.querySelectorAll('details[data-key]').forEach((n) => {
    const r = restorable(saved.get(`fold|${n.dataset.key}`), 'fold');
    if (r) n.open = r.open;
  });
  el.querySelectorAll('[data-keep-hidden][data-key]').forEach((n) => {
    const r = restorable(saved.get(`box|${n.dataset.key}`), 'box');
    if (r) n.hidden = r.hidden;
  });
  if (focus && !focus.startsWith('field|')) {
    const n = [...el.querySelectorAll('[data-key], [id]')].find((x) => keyOf(x) === focus);
    if (n) n.focus({ preventScroll: true });
  }
}

function renderMachineScreen(el, loaded, rendered) {
  const { data, availabilities, directory, tokens, enrollments, announcement } = loaded;
  lastSnapshot = snapshotOf(data, availabilities, directory, tokens, enrollments, announcement, contextMode(currentContextFilter()));
  renderedAt = Date.now();
  typingSince = null;
  const kept = rendered ? captureView(el) : null;
  focusedKey = kept ? kept.focus : null;
  const sheet = machinesSheet(data.machines, tokens && tokens.actives, tokens && tokens.withRetired);
  const columns = boardColumns(sheet.cards);
  view = mergeViewState(view, columns.map((c) => c.id));
  const accountsById = new Map((data.tool_accounts || []).map((c) => [c.id, c]));
  pendingDrawn = pendingActions(data.machines, accountsById, enrollments);
  // What the board draws (the Work / Personal filter applies on the server: sessions and
  // repositories come filtered).
  const m = {
    columns, machines: data.machines, accountsById, availabilities, enrollments,
    claimed: placeRepositories((directory && directory.items) || [], data.machines).claimed,
    tokensList: tokens ? tokens.actives : [],
    codes: new Map(((enrollments && enrollments.pending && enrollments.pending.items) || []).map((e) => [e.user_code, e])),
    pending: pendingRows(pendingDrawn), tools: toolRows(columns, machineTools, toolName), projects: projectRows(columns),
  };
  if (target && columns.length) {
    const options = { phone: PHONE.matches, toolSwitch: cells.toolSwitch, toolCell: (c, r, msg) => cells.toolCell(c, r, msg, m.accountsById), message, redraw, lit, msg: message() };
    el.replaceChildren(h('div', { class: 'machines-page mb-page tool-page' },
      target.tool ? toolSheet(target.tool, m, options) : toolComparison(m, options)));
    if (kept) restoreView(el, kept);
    placeToolStrip(el);
    placeFocusAfterAction(el);
    return;
  }
  const body = !columns.length
    ? [pageTitle(), openPanels(columns, m), m.pending.map((r) => pendingRow(r, columns, m)), h('div', { class: 'empty', text: tp('machines.none_yet') })]
    : PHONE.matches ? phoneView(columns, m) : boardView(columns, m);
  el.replaceChildren(h('div', { class: `machines-page mb-page n${Math.min(columns.length, 5)}`, style: `--n:${columns.length}` },
    announcement ? h('div', { class: 'ok-line mannouncement', role: 'status', text: announcement }) : null,
    body,
    ignoredSection(columns, m.claimed),
    sheet.quiet.length ? h('div', { class: 'machines-quiet' }, icon('chevron'),
      tn('machines.idle', sheet.quiet.length),
      h('span', { class: 'mono', text: sheet.quiet.join(' · ') })) : null,
    tokens ? removedBlock(sheet.removed, m.tokensList, loadMachineScreen, CONNECT_VIEW) : null));
  if (kept) restoreView(el, kept);
  placeRail(el);
  placeFocusAfterAction(el);
}

globalThis.addEventListener('agora:context-filter', () => {
  lastSnapshot = null;
  const el = $('#view-postes');
  // A filter change rereads: the server filters sessions and repositories.
  if (el && lastLoaded && el.classList.contains('on')) loadMachineScreen();
});

export async function loadMachineScreen(opts) {
  const el = $('#view-postes');
  // The beat (POLL_MS, slower with the event stream) carries the poll timeout; the user's first load and the reread after an
  // action carry none.
  const tick = !!(opts && opts.delaiMs);
  const now = Date.now();
  if (typingSkip({ tick, typing: typingIn(el), waitingSince: typingSince, now })) {
    if (typingSince == null) typingSince = now;
    return;
  }
  let data;
  let availabilities;
  let directory;
  let tokens = null;        // the administration pages; null when unreadable
  let enrollments = null;   // the enrollment desk; null for anyone but the platform admin
  // A missed tick of an optional read counts like one of the others: the view stays.
  const optional = (read) => read.catch((e) => { if (missedTick(e)) throw e; return null; });
  try {
    const reads = [api('GET', '/api/v3/machines', undefined, opts),
      readDispositions(opts),
      // The directory tells which project each declared repository belongs to; without it,
      // every project leads to its entry without a sheet.
      optional(api('GET', '/api/v3/ui/projects', undefined, opts)),
      // Without the administration, a machine shows neither token nor action.
      optional(readAdminMachines(opts))];
    if (isPlatformAdmin()) reads.push(optional(readEnrollments(opts)));
    [data, availabilities, directory, tokens, enrollments] = await Promise.all(reads);
  } catch (e) {
    if (missedTick(e)) return; // a missed tick: the view stays, the next one starts again
    lastSnapshot = null;
    if (e.status !== 401) clear(el).appendChild(errorBox(e));
    return;
  }
  if (enrollments) setBadge(enrollments.pending.items.length);
  const announcement = freshAnnouncement();
  const loaded = { data, availabilities, directory, tokens, enrollments, announcement };
  lastLoaded = loaded;
  const snap = snapshotOf(data, availabilities, directory, tokens, enrollments, announcement, contextMode(currentContextFilter()));
  const rendered = !!el.querySelector('.machines-page');
  if (sameSkip({ tick, rendered, same: sameSnapshot(lastSnapshot, snap), renderedAt, now: Date.now() })) {
    typingSince = null;
    return;
  }
  renderMachineScreen(el, loaded, rendered);
}
