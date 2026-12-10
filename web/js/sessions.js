/*
 * Agora v2 — the user's interface, sessions.js:
 * the "Sessions" screen: all sessions, whatever their threads, to end them by hand: nothing
 * closes by itself. Session context and "Follow up silent ones" come from "For You"; only
 * the end exception stays as a tag (server `fin`); sort activity / context; filter by
 * machine (`/sessions/machine/<name>`). Multiple selection, "End the selection…": the
 * confirmation strip says the real effect per session before sending, then the result per
 * session. The actions ("⋯" menu, strips) are those of session-actions.js, the same as the
 * card of a thread and the Network sheet. "Select all" (indeterminate state if partial); the
 * list is filed by machine into foldable sections (`<details>`, folded state kept in the
 * browser).
 * The full ⋯ menu; the requested end comes from the server (`fin_demandee`). Filter by
 * context size (all / ≥ 50% / ≥ 75%); "Hand off the selection…" (10 at most): a session can
 * be checked if it can be ended OR handed off.
 *
 * "Sessions v2": the open ones filed by what there is to do, in three columns: To clean up
 * (unreachable, without open thread, silent), At work (by the thread they write in, hottest
 * on top), On standby (by repository); rule in sessions-pure.js. Each session carries a
 * context ring (color of its repository, that of Network) and its state as a dot. A "List"
 * toggle gives the 6-column table, filed by machine; ended ones are read there too. Machine
 * pills are the filter links; search filters in the browser. The strip of an action and the
 * selection bar (the real effect: processes stopped, closed in Agora only, impossible) hold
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
import { $, ago, api, afterAction, modelBadge, clear, editorialSlotColors, errorBox, SESSION_STATE, h, hasRepo,
  navigate, doSessionName, plural, textPresence, svgIcon, tag, viewText, toolName, when } from './core.js';
import { threadAAddStrip, handoffNoteStrip, handoffStrip, batchHandoffStrip, renameStrip, terminateStrip, menuButton, endEffect,
  openThreads, sessionItems, readSessions, readScreenSessions, menuIsOpen, forgetSessions, openThreadWith, endText } from './session-actions.js';
import { handoffTag, noHandoffCause, handoffBatch, successorOf } from './handoff-pure.js';
import { counter as autoCounter, tags as autoTags, k as kAuto } from './auto-handoff-pure.js';
import { sessionsSilent } from './for-you.js';
import { openNewThread } from './participants.js';
import { sessionInitials } from './machines-pure.js';
import { blockedText, missedTick } from './core-pure.js';
import { repoBase, createTints, LIGHT_BACKGROUNDS, DARK_BACKGROUNDS, sessionFold } from './tints-pure.js';
import { activityOf, knownStates, readActivity, activitySession, workingOnes } from './activity.js';
import { duration, kTokens, shortTool, timePart, stateText, tokensPerHourText, tokensTitle,
  totalTokensPerHour } from './activity-pure.js';
import { flattenByThread, withFold, toggleSelection, filterButton, cleanButton, repoSlots, repoColors, machineSessionsPath, searchSessions,
  figuresV2, countMachines, isOpen, shownState, selectionState, selectionEffect, measureState, endException,
  shortenedThreads, filterContext, CONTEXT_FILTERS, groupOpen, groupByRepo, groupByThread, groupByMachine,
  contextTooLarge, ALERT_THRESHOLD, contextGauge, workGauge, limitTo, machineFromPath, ringLevel, writtenFolds, readFolds, arrangeSessions,
  regroup, openSummary, contextText, maxText, contextTitle, sortSessions } from './sessions-pure.js';

const LABEL_END = {
  get expiree() { return tp('ss.fin_expired'); },
  get detachee() { return tp('ss.fin_manual'); },
  get terminee() { return tp('ss.fin_ended'); },
  get fermee() { return tp('ss.fin_closed'); },
  get remplacee() { return tp('ss.fin_replaced'); },
  get relancee() { return tp('ss.fin_relaunched'); },
};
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
const FOLDS_STORE = 'agora.sessions.plies';   // the folded groups, per browser
const SORT_STORE = 'agora.sessions.tri';      // the sort, per browser
const VIEW_STORE = 'agora.sessions.vue';      // columns or list, per browser
// Visible lines of a column before "+ N others": 8 on desktop, 5 on phones (stacked
// columns).
const columnMax = () => (window.matchMedia('(max-width: 640px)').matches ? 5 : 8);

let tab = 'ouvertes';         // ouvertes | terminees
let openView = readStore(VIEW_STORE) === 'liste' ? 'liste' : 'colonnes';
let sortBy = readStore(SORT_STORE) === 'contexte' ? 'contexte' : 'activite';   // activity (server order) or context; remembered
let thresholdCtx = null;             // filter by context (null, 50, 75)
let search = '';              // search, in the browser
let filtersPanel = false;      // on phones, the "Filter" panel open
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

// The search field survives rereads (input and cursor).
const field = h('input', { type: 'search', class: 'ss-search-i', placeholder: tp('ss.search_ph'),
  'aria-label': tp('ss.search_aria'), autocomplete: 'off', spellcheck: 'false' });
field.addEventListener('input', () => { search = field.value; render(); });
// phones and desktop do not lay the screen out the same; switching redraws it.
try { window.matchMedia('(max-width: 640px)').addEventListener('change', () => render()); } catch (e) { /* old browser */ }

function view() { return $('#view-sessions'); }
// A filter change rereads the list: the server filters it.
addEventListener('agora:context-filter', () => { if (last && view()) loadSessions(true); });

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
  const line = $(`[data-id="${m[1]}"]`, view());
  if (!line) {
    // It may be on the other tab (open or ended): the first arrival goes there.
    const s = last && last.parId.get(Number(m[1]));
    const wanted = s && s.ended_at ? 'terminees' : 'ouvertes';
    if (s && tab !== wanted && linkedShown !== m[0]) { tab = wanted; render(); showLinkedSession(); }
    return;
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

/** The filter by machine (link from the Machines screen), read from the address. */
function filterMachine() { return machineFromPath(location.pathname); }

function chips(list, isActive, choose, label) {
  return h('div', { class: 'ss-seg', role: 'group', 'aria-label': label },
    list.map(([id, lib]) => h('button', { class: 'chip' + (id === isActive ? ' on' : ''), type: 'button',
      'aria-pressed': id === isActive ? 'true' : 'false', text: lib, onclick: () => choose(id) })));
}

function filterGroup(k, ...children) {
  return h('div', { class: 'ss-fgr' }, h('span', { class: 'ss-k', text: k }), ...children);
}

/** The machine pills: links (the filter is in the address). */
function machinesPills(lines, machineName) {
  const l = countMachines(lines);
  if (l.length < 2 && !machineName) return null;
  const link = (href, text, n, on) => h('a', { class: 'chip' + (on ? ' on' : ''), href,
    'aria-current': on ? 'true' : null }, text, h('span', { class: 'ss-n', text: String(n) }));
  return filterGroup(tp('ss.machine'), h('div', { class: 'ss-seg' },
    link('/sessions', tp('ss.all_hosts'), lines.length, !machineName),
    l.map((x) => link(machineSessionsPath(x.machine), x.machine || tp('ss.no_host'), x.n, x.machine === machineName)),
    machineName && !l.some((x) => x.machine === machineName) ? link(machineSessionsPath(machineName), machineName, 0, true) : null));
}

function figure(v, txt, cls, title) {
  return h('div', { class: 'ss-ch' + (cls ? ' ' + cls : ''), title: title || null },
    h('b', { text: String(v) }), h('span', { text: txt }));
}

function render() {
  const el = view();
  if (!el) return;
  if (!last) return;
  const focus = document.activeElement === field;
  const machineName = filterMachine();
  const everyOne = last.data.sessions || [];
  setTints(everyOne);
  const states = knownStates();
  // The Work / Personal filter applies on the server: the sessions come filtered.
  const allOnes = everyOne;
  const inTerminated = tab === 'terminees';
  const inTab = allOnes.filter((s) => (inTerminated ? !!s.ended_at : !s.ended_at));
  const base = inTab.filter((s) => !machineName || s.machine === machineName);
  const openOnes = allOnes.filter((s) => !s.ended_at && (!machineName || s.machine === machineName));
  const nbTerminated = allOnes.filter((s) => s.ended_at && (!machineName || s.machine === machineName)).length;
  const now = Date.now();
  // the single "working" rule, that of the header.
  const ids = workingOnes();
  const ch = figuresV2(openOnes, arrangeSessions(openOnes, now, ids, states));
  const top = openSummary(openOnes).plusHaut;
  const threshold = inTerminated ? null : thresholdCtx;
  const lines = sortSessions(searchSessions(filterContext(base, threshold), search),
    inTerminated ? 'activite' : sortBy);
  const txtFilter = threshold != null || search.trim()
    ? tp('ss.filter_count', { n: lines.length || tp('ss.none_fem'), total: base.length })
      + (threshold != null ? tp('ss.filter_ctx_part', { seuil: threshold }) : '')
      + (search.trim() ? tp('ss.filter_q_part', { q: search.trim() }) : '')
    : null;
  if (!silentOnes) silentOnes = sessionsSilent();
  const inColumns = !inTerminated && openView === 'colonnes';

  // what depends on no filter (title, views, silent panel) is on top; the Machine pill comes
  // next, and everything it changes (figures, ended counter) sits below. Sort, Context and
  // search do not touch the figures.
  const title = h('div', { class: 'ss-title' },
    h('div', { class: 'ss-title-t' }, h('h1', { text: tp('nav.sessions') }),
      h('p', { text: inTerminated ? tp('ss.sub_ended')
        : tp('ss.sub_open') }),
      autoSuccessorLine(last.data.auto_handoff)),
    h('span', { class: 'pt-fill' }),
    inTerminated ? null : h('div', { class: 'ss-views' }, chips(VIEWS.map(([id, k]) => [id, tp(k)]), openView,
      (v) => { openView = v; writeStore(VIEW_STORE, v); render(); }, tp('ss.view_aria'))),
    h('button', {
      class: 'btn primary small nf-button ss-nf-btn', type: 'button',
      text: tp('ss.new_thread_btn'),
      title: tp('ss.new_thread_tip'),
      onclick: () => openNewThread({ machineInitiale: machineName || '' }),
    }));

  const summary = h('div', { class: 'ss-summary' },
    h('div', { class: 'ss-figures' },
      figure(ch.ouvertes, tp(ch.ouvertes > 1 ? 'usage.open_many' : 'usage.open_one')),
      figure(ch.ecoute, tp('ss.stat_listening'), 'v'),
      figure(ch.travail, tp('ss.stat_working'), 't', tp('ss.stat_working_tip')),
      figure(ch.nettoyer, tp('ss.stat_to_end'), 'r', tp('ss.stat_to_end_tip')),
      top ? h('div', { class: 'ss-ch haut' }, h('b', { text: `${top.pourcentage} %` }),
        h('span', { text: tp('ss.highest_ctx', { nom: top.nom }) })) : null),
    h('span', { class: 'pt-fill' }),
    h('div', { class: 'ss-views' },
      h('button', { class: 'chip ss-term' + (inTerminated ? ' on' : ''), type: 'button', 'aria-pressed': inTerminated ? 'true' : 'false',
        onclick: () => { tab = inTerminated ? 'ouvertes' : 'terminees'; render(); } },
      inTerminated ? tp('ss.tab_open') : tp('ss.tab_ended'),
      h('b', { text: String(inTerminated ? openOnes.length : nbTerminated) }))));

  const pills = machinesPills(inTab, machineName);
  const filters = h('div', { class: 'ss-tools' },
    h('div', { class: 'ss-filters' },
      inTerminated ? null : filterGroup(tp('ss.sort_label'), chips(SORTS.map(([id, k]) => [id, tp(k)]), sortBy, (id) => { sortBy = id; writeStore(SORT_STORE, id); render(); }, tp('ss.sort_aria'))),
      inTerminated ? null : filterGroup(tp('ss.gauge_ctx'), chips(CONTEXT_FILTERS.map(([v, lib]) => [v, v == null ? tp('ss.ctx_all') : lib]), thresholdCtx,
        (v) => { thresholdCtx = v; render(); }, tp('ss.ctx_filter_aria')))),
    h('label', { class: 'ss-search' }, h('span', { class: 'ss-magnifier', 'aria-hidden': 'true' }), field));

  let body;
  if (inTerminated) body = terminatedTable(lines);
  else if (inColumns) body = columns(arrangeSessions(lines, now, ids, states), now);
  else body = openList(lines);

  const d = dock();
  const alert = last.data.active === false ? h('div', { class: 'ss-alert',
    text: tp('ss.actions_off') }) : null;
  if (phone()) {
    // on phones, the counters, then "Filter", then the sessions; the rest (explanation,
    // columns / list, ended, machines, search, sort, context) in the panel.
    const bf = filterButton({ terminees: inTerminated, machine: machineName, seuil: threshold, recherche: search });
    const terminated = summary.querySelector('.ss-views');
    summary.querySelector('.pt-fill')?.remove();
    terminated?.remove();
    const views = title.querySelector('.ss-views');
    title.querySelector('h1')?.remove();
    title.querySelector('.pt-fill')?.remove();
    views?.remove();
    const bar = h('div', { class: 'ss-filter-l' + (bf.n ? ' actif' : '') },
      h('button', { class: 'chip ss-filter' + (filtersPanel ? ' on' : ''), type: 'button',
        'aria-expanded': filtersPanel ? 'true' : 'false', 'aria-controls': 'ss-panneau-f',
        title: bf.n ? bf.noms.join(' · ') : null,
        onclick: () => { filtersPanel = !filtersPanel; render(); } },
      h('span', { class: 'ss-filter-i', 'aria-hidden': 'true' }), h('span', { class: 'ss-filter-t', text: bf.libelle })),
      bf.n ? h('button', { class: 'chip ss-effacer', type: 'button', text: tp('ss.clear_all'),
        'aria-label': tp('ss.clear_filters_aria', { filtres: bf.noms.join(', ') }), onclick: eraseFilters }) : null);
    const panel = filtersPanel ? h('div', { class: 'ss-panel-f surface', id: 'ss-panneau-f' },
      title, h('div', { class: 'ss-views' }, views ? views.firstChild : null, terminated ? terminated.firstChild : null),
      pills ? h('div', { class: 'ss-tools ss-machine' }, h('div', { class: 'ss-filters' }, pills)) : null,
      filters) : null;
    clear(el).appendChild(h('div', { class: 'ss-page' + (d ? ' with-dock' : '') },
      silentOnes.panneau, summary, bar, panel,
      txtFilter ? h('div', { class: 'ss-filter-n', role: 'status', text: txtFilter }) : null,
      alert, body, d));
    if (focus) field.focus();
    return;
  }
  const page = h('div', { class: 'ss-page' + (d ? ' with-dock' : '') },
    title, silentOnes.panneau,
    pills ? h('div', { class: 'ss-tools ss-machine' }, h('div', { class: 'ss-filters' }, pills)) : null,
    summary, filters,
    txtFilter ? h('div', { class: 'ss-filter-n', role: 'status', text: txtFilter }) : null,
    alert, body, d);
  clear(el).appendChild(page);
  if (focus) field.focus();
}

/**
 * "Clear all" (phones): ended, machine, context and search; the sort and the columns / list
 * toggle filter nothing, they stay.
 */
function eraseFilters() {
  tab = 'ouvertes';
  thresholdCtx = null;
  search = '';
  field.value = '';
  if (filterMachine()) navigate('/sessions');
  render();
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

function columns(rank, now) {
  const threadList = setView && setView.window ? setView.window.threads : null;
  const threads = groupByThread(rank.travail, threadList);
  const total = kTokens(totalTokensPerHour(rank.travail.map((s) => activitySession(s.id)).filter(Boolean)));
  return h('div', { class: 'ss-cols' },
    column('nettoyer', tp('ss.col_end'), String(rank.nettoyer.length), tp('ss.col_end_sub'),
      rank.nettoyer.map((x) => x.s), cleanBody(rank.nettoyer), batchEnd(rank.nettoyer.map((x) => x.s))),
    column('travail', tp('ss.col_work'), [tn('ss.n_sessions', rank.travail.length), total ? `${total} tokens / h` : null]
      .filter(Boolean).join(' · '),
      threadList ? tp('ss.col_work_sub')
        : tp('ss.col_work_sub_no_heat'),
      rank.travail, workBody(threads)),
    column('veille', tp('ss.col_idle'), String(rank.veille.length), tp('ss.col_idle_sub'),
      rank.veille, eveBody(rank.veille), h('div', { class: 'ss-col-actions' }, silentOnes.bouton)));
}

function column(id, title, n, under, sessions, body, actionsList) {
  const { box } = allSlot(sessions, tp('ss.select_group', { titre: title }));
  return h('section', { class: `ss-col surface ${id}${sessions.length === 0 ? ' is-empty' : ''}`, 'aria-label': title },
    h('div', { class: 'ss-col-h' }, box, h('span', { class: 'ss-ic' }, icon(id)), h('h2', { text: title }),
      h('span', { class: 'ss-col-n', text: n })),
    h('div', { class: 'ss-col-d', text: under }),
    actionsList || null,
    sessions.length ? body : h('div', { class: 'ss-empty', text: id === 'nettoyer' ? tp('ss.empty_end')
      : id === 'travail' ? tp('ss.empty_work') : tp('ss.empty_idle') }));
}

function othersMore(id, remainder) {
  if (expanded.has(id)) {
    return h('button', { class: 'ss-more', type: 'button', text: tp('ss.collapse'), onclick: () => { expanded.delete(id); render(); } });
  }
  return remainder ? h('button', { class: 'ss-more', type: 'button', text: tn('ss.plus_more', remainder),
    onclick: () => { expanded.add(id); render(); } }) : null;
}

function cleanBody(items) {
  const { visibles: visible, reste: remainder } = limitTo(items, columnMax(), expanded.has('nettoyer'));
  return h('div', { class: 'ss-col-l' },
    visible.map(({ s, raison: cause }) => {
      // "seen" = the last sign of life, as in Network.
      const under = [s.machine || tp('ss.no_host'), cause === 'injoignable' ? blockedText(s) || viewText(s)
        : tp('ss.no_open_thread')].join(' · ');
      return cardLine(s, under, h('span', { class: 'ss-cause-c' + (cause === 'injoignable' ? ' w' : ''), text: CAUSE[cause] }),
        oneEnd(s));
    }),
    othersMore('nettoyer', remainder));
}

/**
 * one card per session, in the order of the thread it writes in: name and tokens of the
 * hour; repository · thread · tool; the machine's state, its detail and since when; the
 * share of the hour worked. Without measured activity, Agora's state (mid-turn, busy, or the
 * age of the last activity).
 */
function workBody(groups) {
  return h('div', { class: 'ss-col-l' }, flattenByThread(groups).map(({ s, fil: thread }) => workCard(s, thread)));
}

function workCard(s, thread) {
  const ok = checkable(s);
  const a = activitySession(s.id);
  const l = activityOf(s.id);
  const part = a ? timePart(a) : null;
  let state;
  if (l) {
    const next = [l.detail, l.depuisS != null ? tp('ss.for_dur', { d: duration(l.depuisS) }) : null].filter(Boolean);
    state = h('div', { class: 'ss-act-e', title: stateText(l) },
      h('i', { class: `act-p ${l.etat}`, 'aria-hidden': 'true' }), h('b', { text: l.libelle }),
      next.length ? ` · ${next.join(' · ')}` : null);
  } else {
    const e = shownState(s);
    const act = s.last_activity || {};
    state = h('div', { class: 'ss-act-e inconnue', title: tp('ss.state_agora_tip') },
      h('i', { class: 'act-p', 'aria-hidden': 'true' }),
      e === 'tour' || e === 'occupee' ? V2_STATE[e] : tp('ss.active_ago', { ago: act.at ? ago(act.at) : '—' }));
  }
  return h('div', { class: `ss-s ss-act st-${shownState(s)}` + (selected.has(s.id) ? ' sel' : '') + (ok ? '' : ' fige'),
    dataset: { id: String(s.id) } },
  sessionSlot(s),
  h('div', { class: 'ss-act-c' },
    h('div', { class: 'ss-act-h' },
      h('b', { class: 'ss-name', title: nameTitle(s) }, doSessionName(s), contextMarker(s)),
      h('span', { class: 'ss-act-k', title: a ? tokensTitle(a) : tp('ss.tokens_unmeasured'),
        text: a ? tokensPerHourText(a) : '—' })),
    h('small', { class: 'ss-act-q' }, [repo(s),
      thread ? h('a', { href: `/threads/${thread.id}`, title: `#${thread.id} ${thread.subject}`, text: thread.subject || tp('ss.thread_n', { id: thread.id }) }) : null,
      shortTool(s.tool || s.agent_type || (a && a.tool))].filter(Boolean).flatMap((x, i) => (i ? [' · ', x] : [x]))),
    modelLine(s),
    waitingLine(s),
    state,
    gauges(s, part),
    tags(s, true),
    quickActions(s)),
  menuButton(doSessionName(s), () => actionsList(s)));
}

function eveBody(sessions) {
  const flat = groupByRepo(sessions).flatMap((g) => g.sessions.map((s) => ({ depot: g.depot, s })));
  const { visibles: visible, reste: remainder } = limitTo(flat, columnMax(), expanded.has('veille'));
  const out = [];
  let current;
  for (const { depot: d, s } of visible) {
    if (d !== current) { out.push(h('div', { class: 'ss-repo-t', text: d || tp('ss.no_repo') })); current = d; }
    const act = s.last_activity || {};
    const under = [s.machine && countMachines(sessions).length > 1 ? s.machine : null,
      act.at ? ago(act.at) : null].filter(Boolean).join(' · ');
    out.push(cardLine(s, under || '—', null));
  }
  return h('div', { class: 'ss-col-l' }, out, othersMore('veille', remainder));
}

/**
 * A session as a compact card: box, ring, name and grey line, what it has to say on the
 * right, ⋯ menu; exceptions as tags.
 */
/**
 * the "model · effort" pill of a card, on its own line: the grey line above truncates
 * (ellipsis) and would hide it; null if the model is unknown.
 */
function modelLine(s) {
  const p = modelBadge(s.model, s.effort, s.level);
  return p ? h('div', { class: 'ss-pm' }, p) : null;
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
 * the line of the two gauges: "Work" (minutes of the last hour) and "Context" (window fill),
 * at the same place on each card. `part`: if already known (At work card).
 */
function gauges(s, part) {
  const a = activitySession(s.id);
  const p = part !== undefined ? part : (a ? timePart(a) : null);
  const jt = workGauge(p);
  if (a && jt.niveau !== 'inconnu' && a.last_hour && Number.isFinite(a.last_hour.working_seconds)) {
    jt.titre = tp('ss.worked_dur', { d: duration(a.last_hour.working_seconds) });
  }
  const jc = contextGauge(s.metrics, shownState(s) === 'injoignable');
  const m = s.metrics;
  if (m && m.contexte_max && jc.part) jc.titre += `\n${tp('ss.window_of', { max: maxText(m.context_max) })}`;
  return h('div', { class: 'ss-jgs' }, namedGauge('travail', jt), namedGauge('contexte', jc));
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

function cardLine(s, under, right, end) {
  const ok = checkable(s);
  return h('div', { class: `ss-s st-${shownState(s)}` + (selected.has(s.id) ? ' sel' : '') + (ok ? '' : ' fige')
    + (end ? ' with-end' : ''),
    dataset: { id: String(s.id) } },
  sessionSlot(s),
  ring(s),
  h('div', { class: 'ss-s-t' },
    h('b', { class: 'ss-name', title: nameTitle(s) }, doSessionName(s), contextMarker(s)),
    h('small', { text: under }),
    modelLine(s),
    waitingLine(s),
    tags(s, true),
    quickActions(s)),
  right,
  menuButton(doSessionName(s), () => actionsList(s)),
  end || null,
  gauges(s));
}

// -- end from To clean up, on phones (CSS hides these buttons on desktop) --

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
 * the state of automatic handoff and the day's counter, under the title (all machines:
 * nothing here depends on filters); the setting is changed in the header. Null when off with
 * no handoff of the day.
 */
function autoSuccessorLine(r) {
  if (!r || (!r.active && !r.today)) return null;
  const state = r.active ? tp('ss.auto_on', { seuil: kAuto(r.threshold) }) : tp('ss.auto_off');
  return h('p', { class: 'ss-auto', title: tp('ss.auto_tip'),
    text: [state, autoCounter(r.today)].filter(Boolean).join(' · ') });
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
  const p = s.ended_at ? null : pct(s);
  const e = s.ended_at ? 'terminee' : shownState(s);
  const base = repoBaseValue(s.repo);
  const c = base && s.code
    ? `--c:${base};--sess:${tints.couleur(s.code, s.repo)};--sess-light:${lightTints.couleur(s.code, s.repo)}`
    : null;
  const state = s.ended_at ? tp('ss.fin_ended') : V2_STATE[e];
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
  const box = h('input', { type: 'checkbox', class: 'ss-slot', checked: e.etat === tp('ss.all_hosts'),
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
  if (!lines.length) {
    return h('div', { class: 'ss-list surface' }, h('div', { class: 'ss-list-h' }, h('span', { class: 'pt-fill' }), silentOnes.bouton),
      h('div', { class: 'empty', text: thresholdCtx != null || search.trim()
        ? tp('ss.empty_open_filtered') : tp('ss.empty_open') }));
  }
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
    ? ['', tp('ss.col_session'), tp('ss.col_end_reason'), tp('ss.col_ended_at'), tp('ss.col_repo_model'), '']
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
      h('small', { class: 'ss-neutral-m', text: [repo(s), (modelPill(s.model, s.effort, s.level) || {}).texte]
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
  modelBadge(s.model, s.effort, s.level)),
  h('div', { class: 'ss-c-threads' }, ...linksThreads(fo, 2)),
  h('span', { class: 'ss-c-menu' }, menuButton(doSessionName(s), () => actionsList(s))),
  // Phones: state, activity, context, first thread.
  h('div', { class: 'ss-mob' },
    h('div', { class: 'ss-mob-l' }, h('span', { class: 'e', text: saidState }), h('span', { text: actTxt }),
      unreachable ? null : h('span', { class: 'm', text: tp('ss.mob_ctx', { v: contextText(m) }) }),
      unreachable ? null : h('span', { class: 'm', text: tp('ss.mob_work', { v: jt.texte }) })),
    unreachable || !fo.length ? null : h('div', { class: 'ss-c-threads' }, ...linksThreads(fo, 1))));
}

function terminatedTable(lines) {
  if (!lines.length) {
    return h('div', { class: 'ss-list surface' }, h('div', { class: 'empty', text: search.trim()
      ? tp('ss.empty_ended_search') : tp('ss.empty_ended') }));
  }
  return h('div', { class: 'ss-list surface terminees', role: 'table', 'aria-label': tp('ss.ended_table_aria') },
    header(true), lines.map(terminatedLine));
}

function terminatedLine(s) {
  const txtEnd = LABEL_END[s.end_reason] || s.end_reason || tp('ss.fin_ended');
  return h('div', { class: 'ss-l terminee st-terminee', role: 'row', dataset: { id: String(s.id) } },
    h('span', { class: 'ss-c-slot' }),
    h('div', { class: 'ss-who' }, ring(s),
      h('div', { class: 'ss-who-t' },
        h('b', { class: 'ss-name', title: `${s.handle}#${s.code} · ${tp('ss.session_n', { id: s.id })}`, text: doSessionName(s) }),
        h('small', { class: 'ss-neutral', title: originTitle(s), text: greyedMeta(s, null) }),
        h('small', { class: 'ss-neutral-m', text: [repo(s), `${txtEnd} ${when(s.ended_at)}`].join(' · ') }))),
    h('div', { class: 'ss-c-state' }, h('b', { text: txtEnd })),
    h('div', { class: 'ss-c-act', text: when(s.ended_at) }),
    h('div', { class: 'ss-c-repo' }, h('b', { text: repo(s) }), modelBadge(s.model, s.effort, s.level)),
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
    titre: s.ended_at ? tp('ss.menu_ended', { nom: doSessionName(s) }) : tp('ss.menu_open', { nom: doSessionName(s) }),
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

/**
 * The bottom of the screen: the open action strip, then the selection bar; null with
 * neither.
 */
function dock() {
  const sb = selectionBar();
  if (!stripEl && !sb) return null;
  return h('div', { class: 'ss-dock' }, stripEl, sb);
}

function selectionBar() {
  if (!selected.size || !last || tab === 'terminees') return null;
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
