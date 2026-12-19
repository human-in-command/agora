/*
 * Odea v2 — the user's interface, sessions.js:
 * the "Sessions" screen: all sessions, whatever their threads, to end them by hand: nothing
 * closes by itself. Session context and "Follow up silent ones" come from "For You"; only
 * the end exception stays as a tag (server `fin`). Multiple selection, "End the selection…":
 * the confirmation strip says the real effect per session before sending, then the result per
 * session. The actions ("⋯" menu, strips) are those of session-actions.js, the same as the
 * card of a thread and the Network sheet. "Select all" (indeterminate state if partial); the
 * list is filed by machine into foldable sections (`<details>`, folded state kept in the
 * browser).
 *
 * Shared visual primitives live in sessions-shared.js; the 3-column overview cards live in
 * sessions-cards.js; the open/hibernated/ended tables live in sessions-tables.js.
 *
 * Data: GET /api/v3/ui/sessions; GET /api/v3/ui/overview?window_h=3; GET
 * /api/v3/ui/sessions-muettes; GET /api/v3/activity.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { tn, tp } from './i18n-pure.js';
import { $, api, afterAction, appendAll, modelLabel, clear, errorBox, h, navigate, doSessionName,
  toolName } from './core.js';
import { choiceChips, createFilterBar } from './filter-bar.js';
import { applyFilters, hasFilters, pruneFilters, withValues } from './filter-bar-pure.js';
import { baseModel } from './usage-pure.js';
import { threadAAddStrip, handoffNoteStrip, handoffStrip, batchHandoffStrip, renameStrip, terminateStrip,
  endEffect, sessionItems, readSessions, readScreenSessions, menuIsOpen, forgetSessions, openThreadWith } from './session-actions.js';
import { noHandoffCause, handoffBatch } from './handoff-pure.js';
import { counter as autoCounter } from './auto-handoff-pure.js';
import { isHibernatedSession, splitSessionTabs } from './warm-hibernate-pure.js';
import { sessionsSilent } from './for-you.js';
import { openNewThread } from './participants.js';
import { missedTick } from './core-pure.js';
import { knownStates, readActivity, workingOnes } from './activity.js';
import { withFold, repoSlots, repoColors, searchSessions, filedCounts, countMachines,
  selectionEffect, sessionDims, machineFilter, machineFromPath, writtenFolds, readFolds,
  arrangeSessions, openSummary, sortSessions } from './sessions-pure.js';
import { endLabel, setSessionPalette, setTints } from './sessions-shared.js';
import { createSessionCards } from './sessions-cards.js';
import { createSessionTables } from './sessions-tables.js';

const SORTS = [['activite', 'ss.sort_activity'], ['contexte', 'ss.sort_ctx'], ['tokens', 'ss.sort_tokens'], ['cost', 'ss.sort_cost']];
const VIEWS = [['colonnes', 'ss.view_cols'], ['liste', 'ss.view_list']];
// What there is to do with an open session, in the order of the columns ('': all of them).
const STATES = [['', 'ss.all'], ['travail', 'ss.col_work'], ['veille', 'ss.col_idle'], ['nettoyer', 'ss.col_end']];
const FOLDS_STORE = 'odea.sessions.plies';   // the folded groups, per browser
const SORT_STORE = 'odea.sessions.tri';      // the sort, per browser
const VIEW_STORE = 'odea.sessions.vue';      // columns or list, per browser
// Visible lines of a column before "+ N others": 8 on desktop, 5 on phones (stacked columns).
const columnMax = () => (window.matchMedia('(max-width: 640px)').matches ? 5 : 8);

let tab = 'ouvertes';         // ouvertes | hibernees | terminees
const ENDED_PAGE = 50;
let endedPage = 1;
let openView = readStore(VIEW_STORE) === 'liste' ? 'liste' : 'colonnes';
const SORT_MODES = new Set(SORTS.map(([id]) => id));
let sortBy = SORT_MODES.has(readStore(SORT_STORE)) ? readStore(SORT_STORE) : 'activite';   // activity (server order), context, tokens or cost; remembered
/** @type {Record<string, string[]>} */
let filters = {};              // the choices of the filter bar (filter-bar-pure.js)
let search = '';               // the words typed in it
let oneColumn = '';            // the only column shown ('': the three of them)
let pathMachine = null;        // the machine the address last asked for
let manyMachines = false;      // a card only says its machine when there are several
const selected = new Set();    // checked ids (open ones only)
const expanded = new Set();    // columns unfolded beyond columnMax()
// End requested from the machine by this browser, until the server says it (`fin_demandee`)
// at the reread following the action.
const requested = new Set();
let stripEl = null;            // the open strip (kept from one reread to the next)
let last = null;               // the last read {data, parId}
let setView = null;            // the last successful GET /api/v3/ui/overview (heat, colors)
// "Follow up the silent ones", from "For You": its button and panel survive screen rereads.
let silentOnes = null;
let folded = readFolds(readStore(FOLDS_STORE));   // keys of the folded groups (machines)

function readStore(key) { try { return localStorage.getItem(key); } catch (e) { return null; } }
function writeStore(key, v) {
  try { localStorage.setItem(key, v); } catch (e) { /* storage refused: in memory */ }
}

// phones and desktop do not lay the screen out the same; switching redraws it.
try { window.matchMedia('(max-width: 640px)').addEventListener('change', () => render()); } catch (e) { /* old browser */ }

function view() { return $('#view-sessions'); }
// A filter change rereads the list: the server filters it.
addEventListener('odea:context-filter', async () => {
  if (!last || !view()) return;
  await loadSessions(true);
  const kept = pruneFilters(last.data.sessions || [], dims(), filters);
  if (kept !== filters) { filters = kept; render(); }
});

/**
 * Loads and renders the screen. `full`: navigation (rereads everything); otherwise the 20 s
 * heartbeat, which does not redraw under an open menu.
 * `opts`: the options of `api` (`{delaiMs}`, the timeout of a poll), carried by the 20 s
 * tick only.
 */
export async function loadSessions(full, opts) {
  const el = view();
  if (!el) return;
  if (!full && menuIsOpen()) return;
  const [rs, ov] = await Promise.allSettled([readScreenSessions(opts),
    api('GET', '/api/v3/ui/overview?window_h=3', undefined, opts), readActivity(opts)]);
  if (ov.status === 'fulfilled') {
    setView = ov.value;
    setSessionPalette(
      repoSlots(ov.value.window && ov.value.window.sessions),
      repoColors(ov.value.window && ov.value.window.sessions),
    );
  }
  let r;
  if (rs.status === 'fulfilled') r = rs.value;
  else {
    const e = rs.reason;
    if (e && e.status === 401) return;
    if (!last && !missedTick(e)) { clear(el).appendChild(errorBox(e)); return; }
    r = last;
  }
  last = r;
  // A requested end leaves the list of "requested" once the session is no longer open; a
  // selection, once the session cannot be checked.
  for (const id of [...requested]) {
    const s = r.parId.get(id);
    if (!s || s.ended_at || s.requested_end) requested.delete(id);
  }
  for (const id of [...selected]) {
    const s = r.parId.get(id);
    if (!s || !checkable(s)) selected.delete(id);
  }
  render();
  showLinkedSession();
}

let linkedShown = '';  // the link already followed: its line is scrolled to only once

/** A link to one session (`/sessions#s<id>`): its line is marked, and shown on arrival. */
function showLinkedSession() {
  const m = /^#s(\d+)$/.exec(location.hash);
  if (!m) { linkedShown = ''; return; }
  let line = $(`[data-id="${m[1]}"]`, view());
  if (!line) {
    // It may be on the other tab, filtered out or under "+ N others": the first arrival
    // brings it out.
    const s = last && last.parId.get(Number(m[1]));
    if (!s || linkedShown === m[0]) return;
    tab = isHibernatedSession(s) ? 'hibernees' : s.ended_at ? 'terminees' : 'ouvertes';
    for (const id of ['nettoyer', 'veille']) expanded.add(id);
    eraseFilters();
    line = $(`[data-id="${m[1]}"]`, view());
    if (!line) return;
  }
  line.classList.add('ss-linked');
  if (linkedShown === m[0]) return;
  linkedShown = m[0];
  const group = line.closest('details');
  if (group) group.open = true;
  line.scrollIntoView({ block: 'center' });
}

/**
 * Checkable: without an end already requested, and endable OR handoff-able (a session held
 * outside Odea cannot be ended from here but can be handed off). Whether ending is possible
 * is the server's answer (`endEffect`), never `ended_at`: a session that is only asleep is
 * ended from here, one that has really finished is not.
 */
function checkable(s) {
  if (requested.has(s.id)) return false;
  return endEffect(s).actif || (!s.ended_at && !noHandoffCause(s));
}

/**
 * The end is already requested from its machine (said by the server, or by this browser
 * right after the action).
 */
function endRequested(s) { return !!s.requested_end || requested.has(s.id); }

/** The dimensions of the filter bar, for the tab shown. */
function dims() {
  const dimensions = sessionDims(tab === 'terminees', { tool: toolName, model: modelLabel, baseModel: (m) => baseModel(m), end: endLabel }, Date.now());
  return tab === 'hibernees' ? dimensions.filter((d) => d.key !== 'context' && d.key !== 'end') : dimensions;
}

/** The machine in the address (a link of the Machines screen) becomes a choice of the bar. */
function followPath() {
  const now = machineFromPath(location.pathname);
  if (now === pathMachine) return;
  filters = withValues(filters, 'machine', machineFilter(filters.machine, pathMachine, now));
  pathMachine = now;
}

/** The choices change: an address that named a machine no longer says what is shown. */
function pruneTabFilters(rows) {
  filters = pruneFilters(rows, dims(), filters);
  const valid = new Set(dims().map((dimension) => dimension.key));
  for (const key of Object.keys(filters)) if (!valid.has(key)) filters = withValues(filters, key, []);
}

function choose(next) {
  filters = next;
  endedPage = 1;
  if (pathMachine && String(filters.machine || '') !== pathMachine) {
    pathMachine = null;
    navigate(`/sessions${location.hash}`, true);
  }
  render();
}

function eraseFilters() {
  search = '';
  oneColumn = '';
  choose({});
}

/** Is the list narrowed by anything? */
function narrowed() {
  return hasFilters(filters) || !!search.trim() || (tab === 'ouvertes' && !!oneColumn);
}

function nothing(text) { return h('div', { class: 'ss-nothing', text }); }

const viewCtx = {
  selected,
  expanded,
  checkable,
  endRequested,
  columnMax,
  narrowed,
  nothing,
  endedPageSize: ENDED_PAGE,
  getOneColumn: () => oneColumn,
  getManyMachines: () => manyMachines,
  getSortBy: () => sortBy,
  getSetView: () => setView,
  getSilentOnes: () => silentOnes,
  getStripEl: () => stripEl,
  getFolded: () => folded,
  getEndedPage: () => endedPage,
  onToggleFold: (key, open) => {
    folded = withFold(folded, key, open);
    writeStore(FOLDS_STORE, writtenFolds(folded));
  },
  onMoreEnded: () => { endedPage += 1; render(); },
  render,
  actionsList,
  openStrip,
  closeStrip,
  reread,
  afterEnd,
};

const cards = createSessionCards(viewCtx);
const tables = createSessionTables(viewCtx);

// The page is mounted once: the filter bar keeps its node, so that what is typed or opened
// there survives the rereads.
/** @type {{ bar: ReturnType<typeof createFilterBar>, head: HTMLElement, sort: HTMLElement, alert: HTMLElement, body: HTMLElement, dock: HTMLElement, page?: HTMLElement } | null} */
let zones = null;

function mountPage() {
  const zone = (cls) => h('div', { class: cls });
  const bar = createFilterBar({ onChange: choose, onFind: (q) => { search = q; endedPage = 1; render(); }, onClear: eraseFilters });
  if (!silentOnes) silentOnes = sessionsSilent();
  zones = { bar, head: zone('ss-top'), sort: zone('ss-sort'), alert: zone('ss-off'), body: zone('ss-body'), dock: zone('') };
  zones.page = h('div', { class: 'ss-page' }, zones.head, silentOnes.panneau, bar.el, zones.sort, zones.alert, zones.body,
    zones.dock);
  return zones;
}

function render() {
  const el = view();
  if (!el || !last) return;
  if (!zones) mountPage();
  if (!zones.page.isConnected) clear(el).appendChild(zones.page);
  const focus = zones.page.contains(document.activeElement)
    ? /** @type {HTMLElement} */ (document.activeElement).dataset.fb : null;
  followPath();
  // The Work / Personal filter applies on the server: the sessions come filtered.
  const everyOne = last.data.sessions || [];
  setTints(everyOne);
  const { open: openOnes, hibernated: hibernatedOnes, ended: endedOnes } = splitSessionTabs(everyOne);
  const inTerminated = tab === 'terminees';
  const inHibernated = tab === 'hibernees';
  const inOpen = !inTerminated && !inHibernated;
  const inTab = inHibernated ? hibernatedOnes : inTerminated ? endedOnes : openOnes;
  manyMachines = countMachines(openOnes).length > 1;
  // the single "working" rule, that of the header.
  const now = Date.now();
  const file = (l) => arrangeSessions(l, now, workingOnes(), knownStates());
  const only = (l) => {
    if (!inOpen || !oneColumn) return l;
    const ids = new Set(file(l)[oneColumn].map((x) => (x.s || x).id));
    return l.filter((s) => ids.has(s.id));
  };
  const found = searchSessions(inTab, search);
  const filtered = applyFilters(found, dims(), filters);
  const lines = !inOpen
    ? filtered.sort((a, b) => Date.parse(b.ended_at || b.last_seen_at || 0) - Date.parse(a.ended_at || a.last_seen_at || 0))
    : only(sortSessions(filtered, sortBy));

  // nothing above the bar depends on it.
  appendAll(clear(zones.head), [
    h('div', { class: 'ss-title' }, h('h1', { text: tp('nav.sessions') }), h('span', { class: 'pt-fill' }),
      h('button', {
        class: 'btn primary small nf-button ss-nf-btn', type: 'button',
        text: tp('ss.new_thread_btn'),
        title: tp('ss.new_thread_tip'),
        onclick: () => openNewThread({ machineInitiale: (filters.machine || []).length === 1 ? filters.machine[0] : '' }),
      })),
    h('div', { class: 'ss-controls' }, choiceChips([
      ['ouvertes', tp('ss.tab_open'), String(openOnes.length)],
      ['hibernees', tp('wh.tab'), String(hibernatedOnes.length)],
      ['terminees', tp('ss.tab_ended'), String(endedOnes.length)],
    ], tab, (v) => {
      const groups = splitSessionTabs(last.data.sessions || []);
      tab = v; endedPage = 1;
      pruneTabFilters(v === 'hibernees' ? groups.hibernated : v === 'terminees' ? groups.ended : groups.open);
      render();
    }, tp('ss.tab_aria')),
    ...(inOpen ? [h('div', { class: 'ss-layout' },
      choiceChips(SORTS.map(([id, k]) => [id, tp(k)]), sortBy, (id) => { sortBy = id; writeStore(SORT_STORE, id); render(); }, tp('ss.sort_aria')),
      choiceChips(VIEWS.map(([id, k]) => [id, tp(k)]), openView, (v) => { openView = v; if (v === 'colonnes') oneColumn = ''; writeStore(VIEW_STORE, v); render(); }, tp('ss.view_aria')))] : [])),
  ]);

  const counts = inOpen ? filedCounts(file(filtered)) : null;
  zones.bar.update({
    find: search,
    // The state chips duplicate the three columns, so they only lead the list view.
    lead: counts && openView === 'liste' ? choiceChips(STATES.map(([id, k]) => [id, tp(k), String(counts[id])]), oneColumn,
      (id) => { oneColumn = id; render(); }, tp('ss.states_aria')) : null,
    dims: dims(), every: inTab, rows: only(found), state: filters,
    narrowed: !!search.trim() || (inOpen && !!oneColumn),
  });

  drawSort(lines, !inOpen);
  appendAll(clear(zones.alert), last.data.active === false ? [tp('ss.actions_off')] : []);
  appendAll(clear(zones.body), [
    inHibernated ? tables.hibernatedTable(lines)
      : inTerminated ? tables.terminatedTable(lines)
        : !lines.length ? nothing(tp(narrowed() ? 'ss.empty_open_filtered' : 'ss.empty_open'))
          : openView === 'colonnes' ? cards.columns(file(lines)) : tables.openList(lines),
  ]);
  const sb = selectionBar();
  const hasDock = !!(stripEl || sb);
  zones.page.classList.toggle('with-dock', hasDock);
  const existingDock = zones.dock.firstElementChild;
  if (stripEl && existingDock && existingDock.contains(stripEl)) {
    const oldSelection = existingDock.querySelector('.ss-selbar');
    if (oldSelection) oldSelection.remove();
    if (sb) existingDock.appendChild(sb);
  } else {
    const nextDock = hasDock ? h('div', { class: 'ss-dock' }, stripEl, sb) : null;
    appendAll(clear(zones.dock), [nextDock]);
  }
  if (focus && !zones.page.contains(document.activeElement)) {
    /** @type {HTMLElement[]} */ ([...zones.page.querySelectorAll('[data-fb]')]).find((n) => n.dataset.fb === focus)?.focus({ preventScroll: true });
  }
}

/** How many sessions, the fullest of them and the handoffs of the day; how to lay them out. */
function drawSort(lines, inTerminated) {
  const top = inTerminated ? null : openSummary(lines).plusHaut;
  const auto = !inTerminated && last.data.auto_handoff ? autoCounter(last.data.auto_handoff.today) : null;
  appendAll(clear(zones.sort), [
    h('p', { class: `ss-count${narrowed() ? ' is-narrowed' : ''}` }, h('b', { text: tn('ss.n_sessions', lines.length) }),
      top ? h('span', { text: tp('ss.highest_ctx', { n: top.pourcentage, nom: top.nom }) }) : null,
      auto ? h('span', { text: auto }) : null),
  ]);
}

// -- actions
// ---------------------------------------------------------------------------------

/**
 * The "⋯" menu of a row: the common verbs, reread at opening time (the row can be 20 s old).
 */
async function actionsList(s0) {
  let s = s0;
  try { s = (await readSessions()).parId.get(s0.id) || s0; } catch (e) { s = s0; }
  return {
    titre: isHibernatedSession(s) ? tp('wh.menu_title', { nom: doSessionName(s) })
      : s.ended_at ? tp('ss.menu_ended', { nom: doSessionName(s) }) : tp('ss.menu_open', { nom: doSessionName(s) }),
    items: sessionItems(s, {
      // the same full menu as the card of a thread and the Network sheet; "Remove from this
      // thread" greyed here (outside a thread).
      ouvrirFil: () => /** @type {(s: Parameters<typeof openThreadWith>[0], open?: unknown, opts?: unknown) => Promise<void>} */ (openThreadWith)(s, openStrip, { fermer: closeStrip }),
      ajouterAFil: () => openStrip(threadAAddStrip(s, { fermer: closeStrip, apres: reread })),
      // hand off, read the handoff.
      relayer: () => openStrip(handoffStrip(s, { fermer: closeStrip, apres: reread })),
      passation: s.handoff ? () => openStrip(handoffNoteStrip(s, { fermer: closeStrip })) : null,
      apres: reread,
      renommer: s.code ? () => openStrip(renameStrip(s, { fermer: closeStrip, apres: reread })) : null,
      terminer: () => openStrip(terminateStrip([s], { fermer: closeStrip, apres: afterEnd })),
    }),
  };
}

function selectionBar() {
  if (!selected.size || !last || tab !== 'ouvertes') return null;
  const chosenOnes = [...selected].map((id) => last.parId.get(id)).filter(Boolean);
  if (!chosenOnes.length) return null;
  // the batch handoff: 10 at most, the button says so.
  const batch = handoffBatch(chosenOnes);
  const terminable = chosenOnes.filter((s) => endEffect(s).actif).length;
  return h('div', { class: 'ss-selbar surface', role: 'region', 'aria-label': tp('ss.selection_aria') },
    h('b', { text: tn('ss.n_selected', chosenOnes.length) }),
    h('span', { class: 'ss-recap', text: tp('ss.end_colon', { long: selectionEffect(chosenOnes.map((s) => endEffect(s).mode)) }) }),
    h('span', { class: 'pt-fill' }),
    h('button', { class: 'btn', type: 'button', text: tp('ss.deselect_all'),
      onclick: () => { selected.clear(); render(); } }),
    h('button', { class: 'btn ss-handoff-batch', type: 'button', text: batch.libelle, title: batch.titre,
      disabled: !!stripEl || batch.desactive,
      onclick: () => openStrip(batchHandoffStrip(chosenOnes, { fermer: closeStrip, apres: afterHandoff })) }),
    h('button', { class: 'btn danger ss-terminate', type: 'button', text: tp('ss.end_selection'),
      disabled: !!stripEl || !terminable,
      title: terminable ? null : tp('ss.sel_none_endable'),
      onclick: () => openStrip(terminateStrip(chosenOnes, { fermer: closeStrip, apres: afterEnd })) }));
}

function openStrip(el) {
  stripEl = el;
  render();
  // on phones, focus goes to the action, not to the comment field (the keyboard would cover
  // the confirmation).
  const go = phone() && $('.gs-strip-act .btn:last-child', el);
  if (go) go.focus({ preventScroll: true }); else el.focusGeste();
}

function phone() { return window.matchMedia('(max-width: 640px)').matches; }

function closeStrip() {
  stripEl = null;
  render();
}

// after an action that touches a session (here, in a thread or on Network), the screen
// rereads through the action signal.
function reread() { forgetSessions(); }
afterAction('sessions', () => loadSessions(true));

/**
 * after the batch handoff, a handed-off session leaves the selection; a refused one stays,
 * the strip says why.
 */
function afterHandoff(results) {
  for (const r of results || []) if (r.ok) selected.delete(r.session_id);
  reread();
}

/**
 * After "end": a done session leaves the selection; in process mode, it stays open until its
 * machine has stopped the process, and the line says so. A refused one stays selected, the
 * strip says why.
 */
function afterEnd(results) {
  for (const r of results || []) {
    if (!r.ok) continue;
    selected.delete(r.session_id);
    if (r.mode === 'process') requested.add(r.session_id);
  }
  reread();
}
