/*
 * Odea v2 — the user's interface, machines.js:
 * the "Machines" screen as a compact progressive-disclosure list (#728, Lot 1):
 * one line per machine (name, state, counters, pending pill when applicable), with an
 * inline 4-tab detail drawer unfolded on demand (Tools, Projects, Rights & folders,
 * Advanced), search + status filter + client-side pagination for large fleets (20–150+),
 * and an on-demand comparative Rights table. Two tool views remain drawn by tool-sheet.js:
 * /machines/tools/<tool> and /machines/tools.
 *
 * Inventory/project lines live in machines-inventory.js (re-exported here for Projects and
 * Subscriptions); interactive controls & inline detail live in machines-cells.js; pure
 * list calculations live in machines-list-pure.js. Code, API routes and internal names
 * keep "poste".
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { $, api, clear, errorBox, h, toolName } from './core.js';
import { isPlatformAdmin, setBadge } from './state.js';
import { enrollDesk, freshAnnouncement, readAdminMachines, readEnrollments,
  removedBlock } from './admin.js';
import { connectButton, connecting, connectPanel, reconnectButton, reconnectPanel } from './machine-connect.js';
import { tn, tp } from './i18n-pure.js';
import { contextMode } from './context-filter-pure.js';
import { currentContextFilter } from './context-filter.js';
import { readDispositions } from './layouts.js';
import { machinesSheet } from './machines-pure.js';
import { placeRepositories } from './repositories-pure.js';
import { missedTick } from './core-pure.js';
import { capPending, pendingActions, restorable, sameSkip, sameSnapshot, snapshotOf,
  typingSkip } from './machines-view-pure.js';
import { anyLaunchRight, boardColumns, ignoredRepos, projectRows, toolRows,
  trustOf } from './machines-board-pure.js';
import { filterMachineColumns, machineCounters, MACHINES_PAGE_SIZE, mergeListViewState,
  paginateMachines, pendingCountByMachine, statusFilterCounts } from './machines-list-pure.js';
import { placeToolStrip, toolComparison, toolSheet } from './tool-sheet.js';
import { TOOLS_PATH, toolsTarget } from './tool-sheet-pure.js';
import { action, groupInv, ignoredLines, machineTools, repoLine, sectionIgnores,
  setDefaultReload, tagConnector } from './machines-inventory.js';
import { createMachineCells, machineState, message, pendingItemLabel } from './machines-cells.js';

export { action, repoLine, sectionIgnores, tagConnector };

// -- the view state
// ---------------------------------------------------------------------------------

const VIEW_KEY = 'odea.machines.list.view';
const PHONE = globalThis.matchMedia ? globalThis.matchMedia('(max-width: 760px)') : { matches: false };

let view = readView();
let focusedKey = null;
let pendingDrawn = [];
let asking = null;
let focusTarget = null;
let pendingMore = false;
const examined = new Set();

function readView() {
  try { return mergeListViewState(JSON.parse(sessionStorage.getItem(VIEW_KEY)), null); } catch (e) { return mergeListViewState(null, null); }
}
function saveView() {
  try { sessionStorage.setItem(VIEW_KEY, JSON.stringify(view)); } catch (e) { /* private mode: kept in memory */ }
}

let target = null;
let lit = null;
let boardScroll = 0;

/**
 * The address asks the Machines screen for a tool or the comparison (`segments`: after
 * `machines`); the screen is drawn at once from what was read, if it was.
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

function redraw() {
  if (lastLoaded) renderMachineScreen($('#view-postes'), lastLoaded, true);
}

function focusOn(key) {
  const el = $(`#view-postes [data-key="${CSS.escape(key)}"]`);
  if (el) el.focus({ preventScroll: true });
}

function show(change) {
  Object.assign(view, change);
  saveView();
  redraw();
}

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

function openMachineTab(machineId, tab = 'tools', then = null) {
  show({ openMachine: machineId, openTab: tab });
  const box = document.getElementById(`ml-detail-${machineId}`);
  if (!box) return;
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
  getView: () => view,
  getFocusedKey: () => focusedKey,
  saveView,
  show,
  examined,
  redraw,
  focusOn,
  openMachineTab,
  reload: loadMachineScreen,
  connectView: CONNECT_VIEW,
});

setDefaultReload(loadMachineScreen);

function placeFocusAfterAction(el) {
  if (!focusTarget) return;
  const focusKey = focusTarget;
  focusTarget = null;
  const at = [...el.querySelectorAll('[data-key]')].find((x) => x.dataset.key === focusKey);
  const b = at && (at.matches('button') ? at : at.querySelector('button:not([aria-disabled="true"])'));
  (b || el.querySelector('h1')).focus({ preventScroll: true });
}

// -- header & on-demand panels
// ---------------------------------------------------------------------------------

function pageHeader(columns, m) {
  const total = columns.length;
  const live = columns.filter((c) => c.health === 'live').length;
  const pendingN = pendingDrawn.length;
  const summaryParts = [
    tn('machines.summary_machines', total),
    live ? tn('machines.summary_active', live) : tp('machines.summary_none_active'),
    pendingN ? tn('machines.to_decide', pendingN) : tp('machines.summary_nothing_pending'),
  ];
  const hasRights = columns.length >= 2 && (anyLaunchRight(columns, m.machines) || columns.some((c) => trustOf(c.host)));
  return h('header', { class: 'ml-header' },
    h('div', { class: 'ml-header-left' },
      h('div', { class: 'machines-title ml-title-wrap' },
        h('h1', { tabindex: '-1', text: tp('nav.postes') })),
      total ? h('p', { class: 'ml-summary', text: summaryParts.join(' · ') }) : null),
    h('div', { class: 'ml-header-actions' },
      m.tools.length ? h('a', { class: 'btn small ml-tools-btn', href: TOOLS_PATH, dataset: { key: 'tools-compare' },
        text: tp('machines.tools_and_capabilities') }) : null,
      hasRights ? h('button', { class: `btn small ml-rights-btn${view.showRights ? ' on' : ''}`, type: 'button',
        'aria-expanded': String(view.showRights), dataset: { key: 'toggle-rights' },
        text: tp(view.showRights ? 'machines.rights_hide' : 'machines.rights_show'),
        onclick: () => show({ showRights: !view.showRights }) }) : null,
      connectButton(CONNECT_VIEW)));
}

function openPanels(columns, m) {
  const out = [
    connectPanel(CONNECT_VIEW, (p) => machineTools(p).filter((o) => o.etat !== 'excluded' && o.etat !== 'absent').length),
    connecting() && m.enrollments ? enrollDesk({ pending: { items: [] }, recent: m.enrollments.recent }, loadMachineScreen) : null,
    ...columns.map((c) => (c.host ? reconnectPanel(c.host, CONNECT_VIEW) : null)),
  ].filter(Boolean);
  return out.length ? h('div', { class: 'ml-panels' }, out) : null;
}

/** On-demand comparative rights table across machines. */
function rightsTable(columns, m) {
  if (!view.showRights || !columns.length) return null;
  const hasLaunch = anyLaunchRight(columns, m.machines);
  const hasTrust = columns.some((c) => trustOf(c.host));
  if (!hasLaunch && !hasTrust) return null;
  return h('section', { class: 'ml-rights-box', 'aria-label': tp('machines.rights') },
    h('div', { class: 'ml-box-head' },
      h('h2', { text: tp('machines.rights_comparative') }),
      h('button', { class: 'btn small', type: 'button', text: tp('common.close'), onclick: () => show({ showRights: false }) })),
    h('div', { class: 'ml-table-scroll' },
      h('table', { class: 'ml-rights-table' },
        h('thead', null, h('tr', null,
          h('th', { text: tp('machines.col_machine') }),
          hasLaunch ? h('th', { text: tp('machines.right_launch') }) : null,
          hasTrust ? h('th', { text: tp('machines.right_trust') }) : null)),
        h('tbody', null, columns.map((c) => {
          const msgL = message();
          const msgT = message();
          return h('tr', null,
            h('td', { class: 'ml-rt-name' },
              h('span', { class: `ml-dot ${c.health}`, 'aria-hidden': 'true' }),
              h('span', { text: c.name })),
            hasLaunch ? h('td', null, cells.launchCell(c, msgL, m.machines) || h('span', { class: 'ml-muted', text: '—' }), msgL) : null,
            hasTrust ? h('td', null, h('div', { class: 'ml-rt-trust' }, cells.trustCell(c, msgT) || h('span', { class: 'ml-muted', text: '—' })), msgT) : null);
        })))));
}

// -- pending decisions strip (Lot 1 baseline; Lot 2 adds grouping & bulk approve)
// ---------------------------------------------------------------------------------

function pendingStrip(m) {
  if (!pendingDrawn.length) return null;
  const { visible, rest } = capPending(pendingDrawn);
  const shown = pendingMore ? pendingDrawn : visible;
  const moreBtn = cells.pendingMoreButton(rest);
  return h('section', { class: 'ml-pending-strip', id: 'ml-pending', 'aria-label': tp('machines.pending_heading') },
    h('div', { class: 'ml-pending-strip-head' },
      h('h2', { text: tp('machines.pending_heading') }),
      h('span', { class: 'ml-gold-pill', text: String(pendingDrawn.length) })),
    shown.map((x) => {
      if (x.kind === 'enrollment') return cells.enrollmentRow(x, m);
      const msg = message();
      return h('div', { class: 'ml-pend-row' },
        h('div', { class: 'ml-pend-main' },
          h('span', { class: 'ml-muted', text: x.machine }),
          ...pendingItemLabel(x, m.claimed)),
        cells.pendingChoice(x, msg),
        msg);
    }),
    moreBtn ? h('div', { class: 'ml-pending-more-wrap' }, moreBtn) : null);
}

// -- compact 1-row-per-machine list
// ---------------------------------------------------------------------------------

function machineRow(c, m, pendingCount) {
  const isOpen = String(view.openMachine) === String(c.id);
  const counts = machineCounters(c, machineTools);
  const counters = [
    tn('machines.count_tools', counts.tools),
    tn('machines.count_projects', counts.projects),
    counts.sessions ? tn('machines.count_sessions', counts.sessions) : null,
  ].filter(Boolean).join(' · ');

  return h('div', { class: `ml-item ${c.health}${isOpen ? ' open' : ''}`, dataset: { machine: c.name } },
    h('div', { class: 'ml-row' },
      h('button', { class: 'ml-row-trigger', type: 'button', 'aria-expanded': String(isOpen),
        'aria-controls': `ml-detail-${c.id}`, dataset: { key: `row|${c.id}` },
        onclick: () => show({ openMachine: isOpen ? null : c.id }) },
        h('span', { class: 'ml-chev', 'aria-hidden': 'true', text: isOpen ? '▾' : '▸' }),
        h('span', { class: `ml-dot ${c.health}`, 'aria-hidden': 'true' }),
        h('span', { class: 'ml-name-col' },
          h('span', { class: 'ml-machine-name', text: c.name }),
          c.owner ? h('span', { class: 'ml-owner', text: tp('machines.owned_by', { owner: c.owner }) }) : null),
        machineState(c),
        h('span', { class: 'ml-counters', text: counters }),
        pendingCount ? h('span', { class: 'ml-gold-pill', text: tn('machines.to_decide', pendingCount) }) : h('span', { class: 'ml-no-pend' })),
      h('div', { class: 'ml-row-actions' },
        c.health === 'cut' && c.host ? reconnectButton(c.host, CONNECT_VIEW) : null,
        cells.machineMenu(c, m))),
    isOpen ? cells.machineDetailDrawer(c, m, counts) : null);
}

function machinesList(columns, m) {
  const pendingCounts = pendingCountByMachine(pendingDrawn);
  const bucket = statusFilterCounts(columns, pendingCounts);
  const listBox = h('div', { class: 'ml-list' });

  const drawRows = () => {
    const filtered = filterMachineColumns(columns, {
      query: view.machineQuery,
      status: view.status,
      pendingCounts,
      toolsOf: machineTools,
    });
    const page = paginateMachines(filtered, view.limit);
    const nodes = page.visible.length
      ? page.visible.map((c) => machineRow(c, m, pendingCounts.get(c.id) || 0))
      : [h('p', { class: 'ml-empty', text: tp('machines.filter_none') })];
    if (page.remaining > 0) {
      nodes.push(h('div', { class: 'ml-pager' },
        h('span', { class: 'ml-muted', text: tp('machines.showing_of', { shown: page.visible.length, total: page.total }) }),
        h('button', { class: 'btn small', type: 'button',
          text: tp('machines.show_more_n', { n: Math.min(MACHINES_PAGE_SIZE, page.remaining) }),
          dataset: { key: 'machines-more' },
          onclick: () => { view.limit += MACHINES_PAGE_SIZE; saveView(); drawRows(); } })));
    }
    listBox.replaceChildren(...nodes);
  };

  let toolbar = null;
  if (columns.length >= 2) {
    const search = h('input', { type: 'search', class: 'mb-filter', value: view.machineQuery,
      placeholder: tp('machines.search_machines'), 'aria-label': tp('machines.search_machines'),
      autocomplete: 'off', spellcheck: 'false', dataset: { key: 'filter|machines', pollFree: '' } });
    search.classList.add('ml-search');
    search.addEventListener('input', () => { view.machineQuery = search.value; saveView(); drawRows(); });

    const pill = (id, key, n) => h('button', {
      class: `ml-pill${view.status === id ? ' on' : ''}`,
      type: 'button',
      'aria-pressed': String(view.status === id),
      dataset: { key: `status|${id}` },
      text: tp(key, { n }),
      onclick: () => show({ status: id }),
    });
    const pills = [
      pill('all', 'machines.filter_all', bucket.total),
      bucket.live && bucket.live < bucket.total ? pill('live', 'machines.filter_live', bucket.live) : null,
      bucket.away ? pill('away', 'machines.filter_away', bucket.away) : null,
      bucket.pending ? pill('pending', 'machines.filter_pending', bucket.pending) : null,
    ].filter(Boolean);
    toolbar = h('div', { class: 'ml-toolbar' }, search,
      pills.length > 1 ? h('div', { class: 'ml-pills', role: 'group', 'aria-label': tp('machines.filter_status_label') }, pills) : null);
  }

  drawRows();
  return h('section', { class: 'ml-section', 'aria-label': tp('machines.list_aria') }, toolbar, listBox);
}

function ignoredSection(columns, claimed) {
  const groups = columns.filter((c) => c.host && c.mine).map((c) => [c, ignoredRepos(c.host)]).filter(([, l]) => l.length);
  if (!groups.length) return null;
  return h('details', { class: 'dp-ignores ml-footer-fold', dataset: { key: 'ignored|all' } },
    h('summary', { class: 'dp-under-title', text: tp('machines.ignored_n', { n: groups.reduce((n, [, l]) => n + l.length, 0) }) }),
    groups.map(([c, l]) => groupInv(c.name, ignoredLines(c.host, l, loadMachineScreen, claimed))));
}

// -- view state across the beat's rebuild
// ---------------------------------------------------------------------------------

const FIELDS = 'input:not([type=checkbox]):not([type=radio]), select, textarea';
const keyOf = (n) => n.dataset.key || n.id || null;
let lastSnapshot = null;
let lastLoaded = null;
let renderedAt = 0;
let typingSince = null;

function typingIn(el) {
  const a = document.activeElement;
  return !!a && el.contains(a) && a.hasAttribute('data-poll-free') && a.value !== '';
}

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
  view = mergeListViewState(view, columns.map((c) => c.id));
  const accountsById = new Map((data.tool_accounts || []).map((c) => [c.id, c]));
  pendingDrawn = pendingActions(data.machines, accountsById, enrollments);
  const m = {
    columns, machines: data.machines, accountsById, availabilities, enrollments,
    claimed: placeRepositories((directory && directory.items) || [], data.machines).claimed,
    tokensList: tokens ? tokens.actives : [],
    codes: new Map(((enrollments && enrollments.pending && enrollments.pending.items) || []).map((e) => [e.user_code, e])),
    tools: toolRows(columns, machineTools, toolName), projects: projectRows(columns),
  };
  if (target && columns.length) {
    const options = { phone: PHONE.matches, toolSwitch: cells.toolSwitch, toolCell: (c, r, msg) => cells.toolCell(c, r, msg), message, redraw, lit, msg: message() };
    el.replaceChildren(h('div', { class: 'machines-page mb-page tool-page' },
      target.tool ? toolSheet(target.tool, m, options) : toolComparison(m, options)));
    if (kept) restoreView(el, kept);
    placeToolStrip(el);
    placeFocusAfterAction(el);
    return;
  }
  const body = !columns.length
    ? [pageHeader(columns, m), openPanels(columns, m), pendingStrip(m), h('div', { class: 'empty', text: tp('machines.none_yet') })]
    : [pageHeader(columns, m), openPanels(columns, m), rightsTable(columns, m), pendingStrip(m), machinesList(columns, m)];
  el.replaceChildren(h('div', { class: 'machines-page ml-page' },
    announcement ? h('div', { class: 'ok-line mannouncement', role: 'status', text: announcement }) : null,
    body,
    ignoredSection(columns, m.claimed),
    sheet.quiet.length ? h('div', { class: 'machines-quiet ml-footer-quiet' },
      tn('machines.idle', sheet.quiet.length), ' · ',
      h('span', { class: 'mono', text: sheet.quiet.join(' · ') })) : null,
    tokens ? removedBlock(sheet.removed, m.tokensList, loadMachineScreen, CONNECT_VIEW) : null));
  if (kept) restoreView(el, kept);
  placeFocusAfterAction(el);
}

globalThis.addEventListener('odea:context-filter', () => {
  lastSnapshot = null;
  const el = $('#view-postes');
  if (el && lastLoaded && el.classList.contains('on')) loadMachineScreen();
});

globalThis.addEventListener('odea:lang', () => {
  const el = $('#view-postes');
  if (el && lastLoaded && el.classList.contains('on')) redraw();
});

export async function loadMachineScreen(opts) {
  const el = $('#view-postes');
  const tick = !!(opts && opts.delaiMs);
  const now = Date.now();
  if (typingSkip({ tick, typing: typingIn(el), waitingSince: typingSince, now })) {
    if (typingSince == null) typingSince = now;
    return;
  }
  let data;
  let availabilities;
  let directory;
  let tokens = null;
  let enrollments = null;
  const optional = (read) => read.catch((e) => { if (missedTick(e)) throw e; return null; });
  try {
    const reads = [api('GET', '/api/v3/machines', undefined, opts),
      readDispositions(opts),
      optional(api('GET', '/api/v3/ui/projects', undefined, opts)),
      optional(readAdminMachines(opts))];
    if (isPlatformAdmin()) reads.push(optional(readEnrollments(opts)));
    [data, availabilities, directory, tokens, enrollments] = await Promise.all(reads);
  } catch (e) {
    if (missedTick(e)) return;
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
