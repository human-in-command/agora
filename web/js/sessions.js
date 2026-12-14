/*
 * Agora v2 — the user's interface, sessions.js:
 * the "Sessions" screen: all sessions, whatever their threads, to end them by hand: nothing
 * closes by itself. Session context and "Follow up silent ones" come from "For You"; only
 * the end exception stays as a tag (server `fin`). Multiple selection, "End the selection…":
 * the confirmation strip says the real effect per session before sending, then the result per
 * session. The actions ("⋯" menu, strips) are those of session-actions.js, the same as the
 * card of a thread and the Network sheet. "Select all" (indeterminate state if partial); the
 * list is filed by machine into foldable sections (`<details>`, folded state kept in the
 * browser).
 * The full ⋯ menu; the requested end comes from the server (`fin_demandee`). "Hand off the
 * selection…" (10 at most): a session can be checked if it can be ended OR handed off.
 *
 * The filters are the bar shared with Usage and Documents (filter-bar.js): search, what there
 * is to do, then machine, project, tool, model and context. Nothing above the bar depends on
 * it. A link of the Machines screen (`/sessions/machine/<name>`) arrives with its machine
 * chosen.
 *
 * "Sessions v2": the open ones filed by what there is to do, in three columns: To clean up
 * (unreachable, without open thread, silent), At work (by the thread they write in, hottest
 * on top), On standby (by repository); rule in sessions-pure.js. Each session carries a
 * context ring (color of its repository, that of Network) and its state as a dot. A "List"
 * toggle gives the 6-column table, filed by machine; ended ones are read there too. The strip
 * of an action and the selection bar (the real effect: processes stopped, closed in Agora only, impossible) hold
 * at the bottom of the screen.
 *
 * The activity known from the machine arranges At work / On standby; At work, one card per
 * session (state, detail, duration, tokens / h).
 *
 * Data: GET /api/v3/ui/sessions; GET /api/v3/ui/overview?window_h=3 (heat of threads, `recents`, and
 * repository palette slots); GET /api/v3/ui/sessions-muettes (the rule of silent ones); GET
 * /api/v3/activity (by activity.js). Actions: POST /api/v3/ui/sessions/{id}/terminer, POST
 * /api/v3/ui/sessions/terminer, POST …/{id}/role, POST …/{id}/relais, POST
 * /api/v3/ui/sessions/relais, GET /api/v3/ui/relais/{id}/passation.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { tn, tp } from './i18n-pure.js';
import { modelPill } from './model-pure.js';
import { $, ago, api, afterAction, appendAll, modelBadge, modelLabel, clear, editorialSlotColors, errorBox, SESSION_STATE, h, hasRepo,
  navigate, doSessionName, textPresence, svgIcon, tag, viewText, toolName, when } from './core.js';
import { choiceChips, createFilterBar } from './filter-bar.js';
import { applyFilters, hasFilters, pruneFilters, withValues } from './filter-bar-pure.js';
import { baseModel } from './usage-pure.js';
import { threadAAddStrip, handoffNoteStrip, handoffStrip, batchHandoffStrip, renameStrip, terminateStrip, menuButton, endEffect,
  openThreads, sessionItems, readSessions, readScreenSessions, menuIsOpen, forgetSessions, openThreadWith, endText } from './session-actions.js';
import { handoffTag, noHandoffCause, handoffBatch, successorOf } from './handoff-pure.js';
import { counter as autoCounter, tags as autoTags } from './auto-handoff-pure.js';
import { hibernatedBadge, isHibernatedSession, splitSessionTabs } from './warm-hibernate-pure.js';
import { sessionsSilent } from './for-you.js';
import { openNewThread } from './participants.js';
import { sessionInitials } from './machines-pure.js';
import { blockedText, missedTick } from './core-pure.js';
import { repoBase, createTints, LIGHT_BACKGROUNDS, DARK_BACKGROUNDS, sessionFold } from './tints-pure.js';
import { activityOf, knownStates, readActivity, activitySession, workingOnes } from './activity.js';
import { duration, kTokens, shortTool, timePart, stateText, tokensPerHourText, tokensTitle,
  totalTokensPerHour } from './activity-pure.js';
import { flattenByThread, withFold, toggleSelection, cleanButton, repoSlots, repoColors, searchSessions,
  filedCounts, countMachines, isOpen, shownState, selectionState, selectionEffect, measureState, endException,
  shortenedThreads, groupOpen, groupByRepo, groupByThread, groupByMachine, sessionDims, machineFilter,
  contextTooLarge, ALERT_THRESHOLD, contextGauge, workGauge, limitTo, machineFromPath, ringLevel, writtenFolds, readFolds, arrangeSessions,
  regroup, openSummary, contextText, maxText, contextTitle, sortSessions } from './sessions-pure.js';

const END_KEYS = { detached: 'ss.fin_ended', expired: 'ss.fin_expired', restarted: 'ss.fin_relaunched',
  token_revoked: 'ss.fin_revoked' };
const endLabel = (reason) => (END_KEYS[reason] ? tp(END_KEYS[reason]) : reason || tp('ss.fin_ended'));
const V2_STATE = {
  get ecoute() { return SESSION_STATE.ecoute; },
  get occupee() { return SESSION_STATE.occupee; },
  get injoignable() { return SESSION_STATE.injoignable; },
  get tour() { return tp('ss.state_turn'); },
};
const CAUSE = {
  get injoignable() { return tp('ss.reason_unreach'); },
  get sans_fil() { return tp('ss.reason_no_thread'); },
};
const SORTS = [['activite', 'ss.sort_activity'], ['contexte', 'ss.sort_ctx']];
const VIEWS = [['colonnes', 'ss.view_cols'], ['liste', 'ss.view_list']];
// What there is to do with an open session, in the order of the columns ('': all of them).
const STATES = [['', 'ss.all'], ['travail', 'ss.col_work'], ['veille', 'ss.col_idle'], ['nettoyer', 'ss.col_end']];
const FOLDS_STORE = 'agora.sessions.plies';   // the folded groups, per browser
const SORT_STORE = 'agora.sessions.tri';      // the sort, per browser
const VIEW_STORE = 'agora.sessions.vue';      // columns or list, per browser
// Visible lines of a column before "+ N others": 8 on desktop, 5 on phones (stacked
// columns).
const columnMax = () => (window.matchMedia('(max-width: 640px)').matches ? 5 : 8);

let tab = 'ouvertes';         // ouvertes | hibernees | terminees
const ENDED_PAGE = 50;
let endedPage = 1;
let openView = readStore(VIEW_STORE) === 'liste' ? 'liste' : 'colonnes';
let sortBy = readStore(SORT_STORE) === 'contexte' ? 'contexte' : 'activite';   // activity (server order) or context; remembered
let filters = {};              // the choices of the filter bar (filter-bar-pure.js)
let search = '';              // the words typed in it
let oneColumn = '';             // the only column shown ('': the three of them)
let pathMachine = null;       // the machine the address last asked for
let manyMachines = false;      // a card only says its machine when there are several
const selected = new Set();     // checked ids (open ones only)
const expanded = new Set();       // columns unfolded beyond columnMax()
// End requested from the machine by this browser, until the server says it (`fin_demandee`)
// at the reread following the action.
const requested = new Set();
let stripEl = null;              // the open strip (kept from one reread to the next)
let last = null;             // the last read {data, parId}
let setView = null;          // the last successful GET /api/v3/ui/overview (heat, colors)
let slots = new Map();           // repository → palette slot (Network)
let colors = new Map();        // repository → free color (wins over the slot)
// The color of a session, that of its messages in a thread (shade of the base of its
// repository, free color or slot, contrasted for each theme): registers reset when slots,
// colors or sessions change, shades assigned by session number (stable from one sort or view
// to another).
const tints = createTints((i, pal) => sessionFold(i, DARK_BACKGROUNDS, pal), DARK_BACKGROUNDS, editorialSlotColors);
const lightTints = createTints((i, pal) => sessionFold(i, LIGHT_BACKGROUNDS, pal), LIGHT_BACKGROUNDS, editorialSlotColors);
let tintsKey = null;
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
addEventListener('agora:context-filter', async () => {
  if (!last || !view()) return;
  await loadSessions(true);
  const kept = pruneFilters(last.data.sessions || [], dims(), filters);
  if (kept !== filters) { filters = kept; render(); }
});

/**
 * Loads and renders the screen. `full`: navigation (rereads everything); otherwise the 20 s
 * heartbeat, which does not redraw under an open menu.
 */
/**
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
    slots = repoSlots(ov.value.window && ov.value.window.sessions);
    colors = repoColors(ov.value.window && ov.value.window.sessions);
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
 * Checkable: open, without an end already requested, and endable OR handoff-able (a session
 * held outside Agora cannot be ended from here but can be handed off).
 */
function checkable(s) {
  return !s.ended_at && !requested.has(s.id) && (endEffect(s).actif || !noHandoffCause(s));
}

/**
 * The end is already requested from its machine (said by the server, or by this browser
 * right after the action).
 */
function endRequested(s) { return !!s.requested_end || requested.has(s.id); }

/** The dimensions of the filter bar, for the tab shown. */
function dims() {
  const dimensions = sessionDims(tab === 'terminees', { tool: toolName, model: modelLabel, baseModel: (m) => baseModel(m), end: endLabel });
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

// The page is mounted once: the filter bar keeps its node, so that what is typed or opened
// there survives the rereads.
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
  const focus = zones.page.contains(document.activeElement) ? document.activeElement.dataset.fb : null;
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
    choiceChips([
      ['ouvertes', tp('ss.tab_open'), String(openOnes.length)],
      ['hibernees', tp('wh.tab'), String(hibernatedOnes.length)],
      ['terminees', tp('ss.tab_ended'), String(endedOnes.length)],
    ], tab, (v) => {
      const groups = splitSessionTabs(last.data.sessions || []);
      tab = v; endedPage = 1;
      pruneTabFilters(v === 'hibernees' ? groups.hibernated : v === 'terminees' ? groups.ended : groups.open);
      render();
    }, tp('ss.tab_aria')),
    // Bar 1 also carries the Sort/View toggles (open sessions only), above the filters.
    ...(inOpen ? [h('div', { class: 'ss-layout' },
      choiceChips(SORTS.map(([id, k]) => [id, tp(k)]), sortBy, (id) => { sortBy = id; writeStore(SORT_STORE, id); render(); }, tp('ss.sort_aria')),
      choiceChips(VIEWS.map(([id, k]) => [id, tp(k)]), openView, (v) => { openView = v; writeStore(VIEW_STORE, v); render(); }, tp('ss.view_aria')))] : []),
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
    inHibernated ? hibernatedTable(lines)
      : inTerminated ? terminatedTable(lines)
        : !lines.length ? nothing(tp(narrowed() ? 'ss.empty_open_filtered' : 'ss.empty_open'))
          : openView === 'colonnes' ? columns(file(lines)) : openList(lines),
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
    [...zones.page.querySelectorAll('[data-fb]')].find((n) => n.dataset.fb === focus)?.focus({ preventScroll: true });
  }
}

/** Is the list narrowed by anything? */
function narrowed() {
  return hasFilters(filters) || !!search.trim() || (tab === 'ouvertes' && !!oneColumn);
}

function nothing(text) { return h('div', { class: 'ss-nothing', text }); }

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

// -- the three columns ----------------------------------------------------------

const ICONS = {
  nettoyer: 'M4 7h16M9 7V4h6v3M6 7l1 13h10l1-13',
  travail: 'M3 12h4l3-7 4 14 3-7h4',
  veille: 'M12 3a9 9 0 1 0 9 9 7 7 0 0 1-9-9z',
};
function icon(name) {
  return svgIcon(ICONS[name], { viewBox: '0 0 24 24', className: 'ss-ic-svg' });
}

function columns(rank) {
  const total = kTokens(totalTokensPerHour(rank.travail.map((s) => activitySession(s.id)).filter(Boolean)));
  const of = {
    travail: () => column('travail', tp('ss.col_work'), [String(rank.travail.length), total ? `${total} tokens / h` : null]
      .filter(Boolean).join(' · '), tp('ss.stat_working_tip'), rank.travail, () => workBody(rank.travail)),
    veille: () => column('veille', tp('ss.col_idle'), String(rank.veille.length), tp('ss.col_idle_sub'),
      rank.veille, () => eveBody(rank.veille), h('div', { class: 'ss-col-actions' }, silentOnes.bouton)),
    nettoyer: () => column('nettoyer', tp('ss.col_end'), String(rank.nettoyer.length), tp('ss.col_end_sub'),
      rank.nettoyer.map((x) => x.s), () => cleanBody(rank.nettoyer), batchEnd(rank.nettoyer.map((x) => x.s))),
  };
  if (oneColumn) return h('div', { class: 'ss-cols is-one' }, of[oneColumn]());
  return h('div', { class: 'ss-cols' }, Object.values(of).map((f) => f()));
}

function column(id, title, n, tip, sessions, body, actionsList) {
  const { box } = allSlot(sessions, tp('ss.select_group', { titre: title }));
  return h('section', { class: `ss-col surface ${id}${sessions.length === 0 ? ' is-empty' : ''}`, 'aria-label': title },
    h('div', { class: 'ss-col-h', title: tip }, box, h('span', { class: 'ss-ic' }, icon(id)), h('h2', { text: title }),
      h('span', { class: 'ss-col-n', text: n }), sessions.length ? actionsList || null : null),
    sessions.length ? body() : h('div', { class: 'ss-empty', text: id === 'nettoyer' ? tp('ss.empty_end')
      : id === 'travail' ? tp('ss.empty_work') : tp('ss.empty_idle') }));
}

/** The first sessions of a column; all of them when it is the only one shown. */
function limited(items, id) {
  return limitTo(items, columnMax(), !!oneColumn || expanded.has(id));
}

function othersMore(id, remainder) {
  if (oneColumn) return null;
  if (expanded.has(id)) {
    return h('button', { class: 'ss-more', type: 'button', text: tp('ss.collapse'), onclick: () => { expanded.delete(id); render(); } });
  }
  return remainder ? h('button', { class: 'ss-more', type: 'button', text: tn('ss.plus_more', remainder),
    onclick: () => { expanded.add(id); render(); } }) : null;
}

/** The items of a line, the missing ones left out, a dot between them. */
function dotted(items) {
  return items.filter(Boolean).flatMap((x, i) => (i ? [' · ', x] : [x]));
}

function cleanBody(items) {
  const { visibles: visible, reste: remainder } = limited(items, 'nettoyer');
  return h('div', { class: 'ss-col-l' },
    visible.map(({ s, raison: cause }) => card(s, {
      under: [h('b', { class: cause === 'injoignable' ? 'ss-cause w' : 'ss-cause', text: CAUSE[cause] }),
        manyMachines ? s.machine || tp('ss.no_host') : null,
        // "seen" = the last sign of life, as in Network.
        cause === 'injoignable' ? blockedText(s) || viewText(s) : null],
      end: oneEnd(s),
    })),
    othersMore('nettoyer', remainder));
}

/**
 * one card per session, in the order of the thread it writes in (or by context, if the sort
 * says so): name and tokens of the hour; repository · thread · tool; the machine's state, its
 * detail and since when; the share of the hour worked. Without measured activity, Agora's
 * state (mid-turn, busy, or the age of the last activity).
 */
function workBody(sessions) {
  const flat = flattenByThread(groupByThread(sessions, setView && setView.window ? setView.window.threads : null));
  if (sortBy === 'contexte') flat.sort((a, b) => sessions.indexOf(a.s) - sessions.indexOf(b.s));
  return h('div', { class: 'ss-col-l' }, flat.map(({ s, fil: thread }) => {
    const a = activitySession(s.id);
    const tokens = a ? tokensPerHourText(a) : null;
    return card(s, {
      figure: tokens && tokens !== '—' ? h('span', { class: 'ss-tokens', title: tokensTitle(a), text: tokens }) : null,
      under: [repo(s),
        thread ? h('a', { href: `/threads/${thread.id}`, title: `#${thread.id} ${thread.subject}`, text: thread.subject || tp('ss.thread_n', { id: thread.id }) }) : null,
        shortTool(s.tool || s.agent_type || (a && a.tool))],
      state: workState(s),
    });
  }));
}

function workState(s) {
  const l = activityOf(s.id);
  if (l) {
    const next = [l.detail, l.depuisS != null ? tp('ss.for_dur', { d: duration(l.depuisS) }) : null].filter(Boolean);
    return h('div', { class: 'ss-act-e', title: stateText(l) },
      h('i', { class: `act-p ${l.etat}`, 'aria-hidden': 'true' }), h('b', { text: l.libelle }),
      next.length ? ` · ${next.join(' · ')}` : null);
  }
  const e = shownState(s);
  const act = s.last_activity || {};
  return h('div', { class: 'ss-act-e inconnue', title: tp('ss.state_agora_tip') },
    h('i', { class: 'act-p', 'aria-hidden': 'true' }),
    e === 'tour' || e === 'occupee' ? V2_STATE[e] : tp('ss.active_ago', { ago: act.at ? ago(act.at) : '—' }));
}

function eveBody(sessions) {
  // by repository, unless the sort says by context.
  const byContext = sortBy === 'contexte';
  const flat = byContext ? sessions.map((s) => ({ depot: null, s }))
    : groupByRepo(sessions).flatMap((g) => g.sessions.map((s) => ({ depot: g.depot, s })));
  const { visibles: visible, reste: remainder } = limited(flat, 'veille');
  const out = [];
  let current;
  for (const { depot: d, s } of visible) {
    if (!byContext && d !== current) { out.push(h('div', { class: 'ss-repo-t', text: d || tp('ss.no_repo') })); current = d; }
    const act = s.last_activity || {};
    out.push(card(s, { under: [byContext ? repo(s) : null, manyMachines ? s.machine : null, act.at ? ago(act.at) : '—'] }));
  }
  return h('div', { class: 'ss-col-l' }, out, othersMore('veille', remainder));
}

/**
 * A session as a card: box, ring, name and grey line, ⋯ menu; below, its state, its
 * exceptions as tags, its model and gauges, its actions. What is not measured is not shown.
 */
function card(s, { under, figure = null, state = null, end = null }) {
  return h('div', { class: `ss-s st-${shownState(s)}` + (selected.has(s.id) ? ' sel' : '') + (checkable(s) ? '' : ' fige'),
    dataset: { id: String(s.id) } },
  sessionSlot(s),
  ring(s),
  h('div', { class: 'ss-s-t' },
    h('div', { class: 'ss-s-h' }, h('b', { class: 'ss-name', title: nameTitle(s) }, doSessionName(s), contextMarker(s)), figure),
    h('small', {}, dotted(under))),
  menuButton(doSessionName(s), () => actionsList(s)),
  h('div', { class: 'ss-s-b' },
    state,
    waitingLine(s),
    tags(s, true),
    h('div', { class: 'ss-meta' }, gauges(s)),
    h('div', { class: 'ss-foot' }, quickActions(s), modelBadge(s.model, s.effort, s), end)));
}

/** the red mark next to the name: context beyond the threshold. */
function contextMarker(s) {
  return contextTooLarge(s)
    ? h('i', { class: 'ss-alert', role: 'img', 'aria-label': tp('ss.ctx_over_alert', { seuil: ALERT_THRESHOLD }),
      title: tp('ss.ctx_over_alert', { seuil: ALERT_THRESHOLD }) }) : null;
}

/** A named and figured gauge: name, bar, figure (tooltip = detail). */
function namedGauge(kind, j) {
  return h('span', { class: `ss-jg ${kind} ${j.niveau}`, title: j.titre, role: 'img',
    'aria-label': `${j.nom} ${j.texte}` },
  h('span', { class: 'ss-jg-n', text: j.nom }),
  h('span', { class: 'ss-jg-b', 'aria-hidden': 'true' }, h('i', { style: `width:${Math.round(j.part * 1000) / 10}%` })),
  h('span', { class: 'ss-jg-v', text: j.texte }));
}

/**
 * the two gauges, at the same place on each card: "Work" (minutes of the last hour) and
 * "Context" (window fill); a gauge without a measure is left out, and all of them on a session
 * nothing reaches any more.
 */
function gauges(s) {
  if (shownState(s) === 'injoignable') return null;
  const a = activitySession(s.id);
  const jt = workGauge(a ? timePart(a) : null);
  if (a && a.last_hour && Number.isFinite(a.last_hour.working_seconds)) {
    jt.titre = tp('ss.worked_dur', { d: duration(a.last_hour.working_seconds) });
  }
  const m = s.metrics;
  const jc = contextGauge(m);
  if (m && m.context_max && jc.part) jc.titre += `\n${tp('ss.window_of', { max: maxText(m.context_max) })}`;
  return [jc.niveau !== 'inconnu' ? namedGauge('contexte', jc) : null, jt.niveau !== 'inconnu' ? namedGauge('travail', jt) : null];
}

function quickActions(s) {
  if (!s || s.ended_at || shownState(s) === 'injoignable') return null;
  return h('div', { class: 'ss-actions-quick' },
    h('button', {
      type: 'button', class: 'ss-action-link',
      text: tp('ss.quick_new_thread'),
      title: tp('ss.quick_new_tip', { nom: doSessionName(s) }),
      onclick: () => openThreadWith(s, openStrip, { fermer: closeStrip }),
    }),
    h('button', {
      type: 'button', class: 'ss-action-link',
      text: tp('ss.quick_add_thread'),
      title: tp('ss.quick_add_tip', { nom: doSessionName(s) }),
      onclick: () => openStrip(threadAAddStrip(s, { fermer: closeStrip, apres: reread })),
    }));
}

// -- end from To clean up ("End" on one card: phones only, CSS) --

/**
 * "End the N" of the group: the strip of all sessions of the group (the effect of each),
 * only the endable ones leave.
 */
function batchEnd(sessions) {
  if (!sessions.length) return null;
  const b = cleanButton(sessions.map((s) => endEffect(s).mode));
  return h('div', { class: 'ss-col-actions ss-end-batch' },
    h('button', { class: 'btn danger ss-end-batch-b', type: 'button', text: b.libelle,
      disabled: !!stripEl || b.desactive,
      title: b.desactive ? tp('ss.group_none_endable') : null,
      onclick: () => openStrip(terminateStrip(sessions, { fermer: closeStrip, apres: afterEnd,
        complement: selectionEffect(sessions.map((s) => endEffect(s).mode)) + '.' })) }));
}

/** "End" on the card of a session to clean up that can be. */
function oneEnd(s) {
  if (!endEffect(s).actif || endRequested(s)) return null;
  return h('button', { class: 'btn danger ss-end-one', type: 'button', text: tp('ss.end_btn'),
    'aria-label': tp('ss.end_aria', { nom: doSessionName(s) }), disabled: !!stripEl,
    onclick: () => openStrip(terminateStrip([s], { fermer: closeStrip, apres: afterEnd })) });
}

/**
 * The exception tags: end requested, end impossible, end in Agora only, handoff, compaction
 * requested; null without exception.
 */
function tags(s, short) {
  const e = endEffect(s);
  const l = [];
  if (endRequested(s)) l.push(tag(short ? tp('ss.tag_end_req_short') : tp('ss.tag_end_req_long'), 'ok', e.long));
  else if (endException(e.mode)) l.push(tag(short ? tp('ss.tag_agora_only') : endException(e.mode), 'nonoff', e.long));
  else if (!e.actif) l.push(tag(short ? tp('ss.tag_cant_end') : tp('ss.end_prefix', { texte: endText(e) }), 'nonoff', endText(e)));
  const r = handoffTag(s.handoff);
  if (r) l.push(tag(r.texte, 'nonoff', r.titre));
  // "auto handoff", "no auto handoff".
  for (const a of autoTags(s)) l.push(tag(a.texte, 'nonoff', a.titre));
  if (s.compaction_requested != null) {
    l.push(tag(tp('ss.tag_compact'), 'nonoff', tp('ss.tag_compact_tip')));
  }
  return l.length ? h('span', { class: 'ss-tags' }, l) : null;
}

const pct = (s) => (s && s.metrics && s.metrics.percent != null ? s.metrics.percent : null);
/** The base of a repository: its free color, else its slot; null without a slot. */
const repoBaseValue = (repo) => (slots.has(repo) ? repoBase({ slot: slots.get(repo), hex: colors.get(repo) }) : null);

function setTints(sessions) {
  const withSlot = sessions.filter((s) => s.code && slots.has(s.repo)).sort((a, b) => a.id - b.id);
  const key = JSON.stringify([[...slots], [...colors], withSlot.map((s) => s.id)]);
  if (key === tintsKey) return;
  tintsKey = key;
  const t = { slots: Object.fromEntries(slots), colors: Object.fromEntries(colors), takeovers: {} };
  tints.poser(t); lightTints.poser(t);
  for (const s of withSlot) { tints.couleur(s.code, s.repo); lightTints.couleur(s.code, s.repo); }
}

/**
 * The ring: context as an arc (repository slot, amber from 50%, red beyond 85%), initials in
 * the session color, state as a dot.
 */
function ring(s) {
  const hib = isHibernatedSession(s);
  const p = (s.ended_at || hib) ? null : pct(s);
  const e = hib ? 'hibernee' : s.ended_at ? 'terminee' : shownState(s);
  const base = repoBaseValue(s.repo);
  const c = base && s.code
    ? `--c:${base};--sess:${tints.couleur(s.code, s.repo)};--sess-light:${lightTints.couleur(s.code, s.repo)}`
    : null;
  const state = hib ? tp('wh.badge') : s.ended_at ? tp('ss.fin_ended') : V2_STATE[e];
  return h('span', { class: `ss-o ${ringLevel(p)}${c ? ' teinte' : ''}`, style: `--p:${p ?? 0}${c ? `;${c}` : ''}`,
    role: 'img', 'aria-label': p != null ? `${state}, ${tp('ss.ctx_pct', { p })}` : state,
    title: p != null ? `${state} · ${tp('ss.ctx_pct', { p })}` : `${state} · ${tp('ss.ctx_unmeasured_tip')}` },
  h('span', { class: 'ss-o-i', text: sessionInitials(doSessionName(s)) }),
  h('i', { class: `ss-o-e ${e}` }));
}

function nameTitle(s) {
  return [`${s.handle}#${s.code} · ${tp('ss.session_n', { id: s.id })}`, blockedText(s), s.waiting, textPresence(s),
    originTitle(s)].filter(Boolean).join('\n');
}

/**
 * the sentence "what to expect" from the tool, in small under the card name: only what is
 * out of the ordinary: "wakes by itself at each message" is the norm of spawned tools (the
 * same sentence, reread from the server), it would repeat on each card; the name tooltip and
 * the Machines Know-how keep it for all.
 */
const ORDINARY_WAITINGS = new Set([
  'wakes automatically on every message',
  'se réveille seul à chaque message',
]);
function waitingLine(s) {
  return s.waiting && !ORDINARY_WAITINGS.has(s.waiting)
    ? h('small', { class: 'ss-waiting', text: s.waiting }) : null;
}

// -- the 6-column list (open ones, filed by machine) and the ended ones
// ----------------------

/**
 * a "select all" box on `lignes`: indeterminate state if only part is, disabled without a
 * checkable session. `libelle`: what it says (list, column or machine).
 */
function allSlot(lines, label) {
  const e = selectionState(lines, selected, checkable);
  const box = h('input', { type: 'checkbox', class: 'ss-slot', checked: e.etat === 'toutes',
    disabled: !e.cochables, 'aria-label': label,
    title: e.cochables ? `${label} (${tp('ss.n_of_m', { n: e.cochees, m: e.cochables })})`
      : tp('ss.none_selectable') });
  box.indeterminate = e.etat === 'partielle';
  box.addEventListener('click', (ev) => ev.stopPropagation());
  box.addEventListener('change', () => {
    const after = toggleSelection(lines, selected, checkable);
    selected.clear();
    for (const id of after) selected.add(id);
    render();
  });
  return { box, e };
}

function openList(lines) {
  const { box, e } = allSlot(lines, tp('ss.select_all'));
  return h('div', { class: 'ss-list surface', role: 'table', 'aria-label': tp('ss.open_table_aria') },
    h('div', { class: 'ss-list-h' },
      h('label', { class: 'ss-all' }, box, h('span', { text: tp('ss.select_all') }),
        h('span', { class: 'ss-all-n', text: e.cochables ? tp('ss.n_of_m', { n: e.cochees, m: e.cochables }) : tp('ss.nothing_to_select') })),
      h('span', { class: 'pt-fill' }), silentOnes.bouton),
    header(false),
    // filed by machine (foldable) from two machines on.
    regroup(lines) ? groupByMachine(lines).map((g) => machineGroup(g)) : openBlock(lines));
}

/** The sessions of a group, the unreachable apart, at the bottom. */
function openBlock(lines) {
  const g = groupOpen(lines);
  return [g.joignables.map(openLine),
    g.injoignables.length ? h('div', { class: 'ss-under', role: 'row' },
      h('span', { role: 'cell', text: tp('ss.unreach_sep', { n: g.injoignables.length }) })) : null,
    g.injoignables.map(openLine)];
}

/**
 * a machine, as a native foldable section (`<details>`), with its count and box; the folded
 * state is kept in the browser.
 */
function machineGroup(g) {
  const { box, e } = allSlot(g.lignes, tp('ss.select_host', { titre: g.titre }));
  const det = h('details', { class: 'ss-grp', open: isOpen(folded, g.cle), dataset: { cle: g.cle } },
    h('summary', { class: 'ss-grp-t' }, box,
      h('span', { class: 'ss-grp-name', text: g.titre }),
      h('span', { class: 'ss-grp-n', text: tn('ss.n_sessions', g.lignes.length) }),
      e.cochees ? h('span', { class: 'ss-grp-sel', text: tn('ss.n_selected', e.cochees) }) : null),
    openBlock(g.lignes));
  det.addEventListener('toggle', () => {
    folded = withFold(folded, g.cle, det.open);
    writeStore(FOLDS_STORE, writtenFolds(folded));
  });
  return det;
}

function header(terminated) {
  const cols = terminated
    ? ['', tp('ss.col_session'), tp('ss.col_ended_at'), tp('ss.col_repo_model'), '']
    : ['', tp('ss.col_session'), tp('ss.col_state'), tp('ss.gauge_ctx'), tp('ss.gauge_work'), tp('ss.col_repo_model'), tp('ss.col_open_threads'), ''];
  return h('div', { class: 'ss-l ss-head', role: 'row' }, cols.map((c) => h('span', { role: 'columnheader', text: c })));
}

function repo(s) { return hasRepo(s.repo) ? s.repo : tp('ss.no_repo'); }

/**
 * Machine · tool · origin, the grey line under the name ("successor of X" for the successor
 * of a handoff).
 */
function greyedMeta(s, next) {
  return [s.machine || '—', toolName(s.tool || s.agent_type),
    s.origin && s.origin.agora ? tp('ss.origin_launched') : tp('ss.origin_external'), successorOf(s), next].filter(Boolean).join(' · ');
}

function originTitle(s) {
  return s.origin && s.origin.agora
    ? (s.origin.requester
      ? tp('ss.origin_agora_by', { id: s.origin.action_id, par: s.origin.requester })
      : tp('ss.origin_agora', { id: s.origin.action_id }))
    : tp('ss.origin_external_tip');
}

/** The names of open threads, as pills; "no open thread" otherwise. */
function linksThreads(fo, max) {
  if (!fo.length) return [h('span', { class: 'ss-aucun', text: tp('ss.no_open_thread') })];
  const { visibles: visible, reste: remainder } = shortenedThreads(fo, max);
  return [...visible.map((f) => h('a', { class: 'ss-thread', href: `/threads/${f.id}`, title: `#${f.id} ${f.subject}` },
    h('span', { text: f.subject || tp('ss.thread_n', { id: f.id }) }))), remainder ? h('span', { class: 'ss-threads-more', text: `+${remainder}` }) : null];
}

function sessionSlot(s) {
  const e = endEffect(s);
  const ok = checkable(s);
  const box = h('input', { type: 'checkbox', class: 'ss-slot', checked: selected.has(s.id),
    disabled: !ok, 'aria-label': tp('ss.select_aria', { nom: doSessionName(s) }),
    title: ok ? [e.actif ? tp('ss.end_colon', { long: e.long }) : tp('ss.end_prefix', { texte: endText(e) }),
      noHandoffCause(s) ? tp('ss.handoff_reason', { raison: noHandoffCause(s) }) : tp('ss.can_handoff')].join(' · ')
      : endRequested(s) ? tp('ss.end_already_req') : tp('ss.end_cap_prefix', { texte: endText(e) }) });
  box.addEventListener('change', () => {
    if (box.checked) selected.add(s.id); else selected.delete(s.id);
    render();
  });
  return box;
}

function openLine(s) {
  const fo = openThreads(s);
  const act = s.last_activity || {};
  const e = shownState(s);
  const unreachable = e === 'injoignable';
  // unreachable, the line says "seen": the last sign of life (`viewText`, the Network rule),
  // not the last turn or message.
  const actTxt = unreachable ? viewText(s) : act.at ? ago(act.at) : '—';
  const actTitle = unreachable ? tp('ss.last_seen_tip')
    : act.at ? `${when(act.at)} (${act.source === 'turn' ? tp('ss.src_turn')
      : act.source === 'message' ? tp('ss.src_message') : tp('ss.src_start')})` : '';
  const p = pct(s);
  const m = s.metrics;
  const em = measureState(m);
  const max = m ? maxText(m.context_max) : null;
  // the state of the measure decides the display: a cumulative total does not compare, a
  // failure shows with its reason, an old value greys; the dash stays the absence. FAILURE
  // even takes precedence over the unreachable state: the reason of a missing measure is not
  // hidden (a case seen for real).
  const classCtx = em === 'echec' ? 'echec'
    : unreachable || em == null || em === 'non_mesuree' ? 'inconnu'
      : em === 'mesuree' ? ringLevel(p) : em;
  const ctxTxt = em === 'echec' ? tp('ss.ctx_fail') : unreachable ? '—' : contextText(m);
  const presence = unreachable ? null : textPresence(s);
  // the line says "delivery blocked" and the reason, in plain words.
  const blocking = blockedText(s);
  const saidState = blocking ? tp('ss.delivery_blocked') : V2_STATE[e];
  const aT = activitySession(s.id);
  const jt = workGauge(aT ? timePart(aT) : null);
  if (aT && aT.last_hour && Number.isFinite(aT.last_hour.working_seconds)) jt.titre = tp('ss.worked_dur', { d: duration(aT.last_hour.working_seconds) });
  return h('div', { class: `ss-l st-${e}` + (selected.has(s.id) ? ' sel' : '') + (checkable(s) ? '' : ' fige'),
    role: 'row', dataset: { id: String(s.id) } },
  h('span', { class: 'ss-c-slot' }, sessionSlot(s)),
  h('div', { class: 'ss-who' }, ring(s),
    h('div', { class: 'ss-who-t' },
      h('b', { class: 'ss-name', title: nameTitle(s) }, doSessionName(s), contextMarker(s)),
      h('small', { class: 'ss-neutral', title: originTitle(s),
        text: greyedMeta(s, unreachable ? actTxt : tp('ss.started_ago', { ago: ago(s.started_at) })) }),
      // (phones only) repository then "model · effort", the same writing rule as the pill of
      // the repository column.
      h('small', { class: 'ss-neutral-m', text: [repo(s), (modelPill(s.model, s.effort, s) || {}).texte]
        .filter(Boolean).join(' · ') }),
      blocking ? h('small', { class: 'ss-blocked', text: blocking }) : null,
      presence ? h('small', { class: 'ss-presence', text: presence }) : null,
      tags(s, false))),
  h('div', { class: 'ss-c-state' }, h('b', { text: saidState }),
    h('small', { title: actTitle, text: actTxt })),
  h('div', { class: `ss-c-ctx ${classCtx}`,
    title: m && (em === 'echec' || !unreachable) ? (contextTitle(m) || (max ? tp('ss.ctx_pct_of', { p, max }) : tp('ss.ctx_pct', { p }))) : '' },
    ctxTxt, max && (em === 'mesuree') && !unreachable ? h('small', { text: tp('ss.of_max', { max }) }) : null),
  h('div', { class: `ss-c-trav ${jt.niveau}`, title: jt.titre, text: jt.texte }),
  h('div', { class: 'ss-c-repo' }, h('b', { class: repoBaseValue(s.repo) ? 'teinte' : '',
    style: repoBaseValue(s.repo) ? `--c:${repoBaseValue(s.repo)}` : null, text: repo(s) }),
  modelBadge(s.model, s.effort, s)),
  h('div', { class: 'ss-c-threads' }, ...linksThreads(fo, 2)),
  h('span', { class: 'ss-c-menu' }, menuButton(doSessionName(s), () => actionsList(s))),
  // Phones: state, activity, context, first thread.
  h('div', { class: 'ss-mob' },
    h('div', { class: 'ss-mob-l' }, h('span', { class: 'e', text: saidState }), h('span', { text: actTxt }),
      unreachable ? null : h('span', { class: 'm', text: tp('ss.mob_ctx', { v: contextText(m) }) }),
      unreachable ? null : h('span', { class: 'm', text: tp('ss.mob_work', { v: jt.texte }) })),
    unreachable || !fo.length ? null : h('div', { class: 'ss-c-threads' }, ...linksThreads(fo, 1))));
}

function hibernatedTable(lines) {
  if (!lines.length) return nothing(tp(narrowed() ? 'wh.empty_search' : 'wh.empty'));
  const cols = ['', tp('ss.col_session'), tp('wh.col_hibernated_at'), tp('ss.col_repo_model'), ''];
  return h('div', { class: 'ss-list surface terminees hibernees', role: 'table', 'aria-label': tp('wh.table_aria') },
    h('div', { class: 'ss-l ss-head', role: 'row' }, cols.map((c) => h('span', { role: 'columnheader', text: c }))),
    lines.map(hibernatedLine));
}

function hibernatedLine(s) {
  const badge = hibernatedBadge(s);
  const fo = openThreads(s);
  const hibAt = s.ended_at || s.last_seen_at;
  return h('div', { class: 'ss-l terminee hibernee st-hibernee', role: 'row', dataset: { id: String(s.id) } },
    h('span', { class: 'ss-c-slot' }),
    h('div', { class: 'ss-who' }, ring(s),
      h('div', { class: 'ss-who-t' },
        h('div', { class: 'ss-hib-head' },
          h('b', { class: 'ss-name', title: `${s.handle}#${s.code} · ${tp('ss.session_n', { id: s.id })}`, text: doSessionName(s) }),
          badge ? h('span', { class: 'ss-hib-badge', title: badge.tip, text: badge.text }) : null),
        h('small', { class: 'ss-neutral', title: originTitle(s), text: greyedMeta(s, null) }),
        badge ? h('small', { class: 'ss-hib-wake', text: badge.wakeNote }) : null,
        fo.length ? h('div', { class: 'ss-c-threads ss-hib-threads' }, ...linksThreads(fo, 3)) : null,
        h('small', { class: 'ss-neutral-m', text: [repo(s), hibAt ? tp('wh.since', { quand: when(hibAt) }) : null].filter(Boolean).join(' · ') }))),
    h('div', { class: 'ss-c-act' }, hibAt ? when(hibAt) : '—', h('small', { text: tp('wh.col_wake') })),
    h('div', { class: 'ss-c-repo' }, h('b', { text: repo(s) }), modelBadge(s.model, s.effort, s)),
    h('span', { class: 'ss-c-menu' }, menuButton(doSessionName(s), () => actionsList(s))));
}

function terminatedTable(lines) {
  if (!lines.length) return nothing(tp(narrowed() ? 'ss.empty_ended_search' : 'ss.empty_ended'));
  const visible = lines.slice(0, endedPage * ENDED_PAGE);
  const remainder = lines.length - visible.length;
  return h('div', { class: 'ss-ended-paged' },
    h('div', { class: 'ss-list surface terminees', role: 'table', 'aria-label': tp('ss.ended_table_aria') },
      header(true), visible.map(terminatedLine)),
    remainder > 0 ? h('button', { class: 'ss-more', type: 'button', text: tn('ss.plus_more', remainder),
      onclick: () => { endedPage += 1; render(); } }) : null);
}

function terminatedLine(s) {
  const txtEnd = endLabel(s.end_reason);
  return h('div', { class: 'ss-l terminee st-terminee', role: 'row', dataset: { id: String(s.id) } },
    h('span', { class: 'ss-c-slot' }),
    h('div', { class: 'ss-who' }, ring(s),
      h('div', { class: 'ss-who-t' },
        h('b', { class: 'ss-name', title: `${s.handle}#${s.code} · ${tp('ss.session_n', { id: s.id })}`, text: doSessionName(s) }),
        h('small', { class: 'ss-neutral', title: originTitle(s), text: greyedMeta(s, null) }),
        h('small', { class: 'ss-neutral-m', text: [repo(s), `${txtEnd} ${when(s.ended_at)}`].join(' · ') }))),
    h('div', { class: 'ss-c-act' }, when(s.ended_at), s.end_reason === 'detached' ? null : h('small', { text: txtEnd })),
    h('div', { class: 'ss-c-repo' }, h('b', { text: repo(s) }), modelBadge(s.model, s.effort, s)),
    h('span', { class: 'ss-c-menu' }, menuButton(doSessionName(s), () => actionsList(s))));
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
      ouvrirFil: () => openThreadWith(s, openStrip, { fermer: closeStrip }),
      ajouterAFil: () => openStrip(threadAAddStrip(s, { fermer: closeStrip, apres: reread })),
      // hand off, read the handoff.
      relayer: () => openStrip(handoffStrip(s, { fermer: closeStrip, apres: reread })),
      passation: s.handoff ? () => openStrip(handoffNoteStrip(s, { fermer: closeStrip })) : null,
      // after "Do not hand off automatically", the screen rereads.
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
