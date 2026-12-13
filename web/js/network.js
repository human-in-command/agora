/*
 * Agora v2 — the user's interface, network.js:
 * the Network view: period, banner, panels of sessions and threads, sheet of a thread,
 * shared hover, sessions drawer.
 * On a computer, the graph alone: panels move into a right drawer, the replayable time strip
 * at the bottom.
 * On phones, an activity monitor in place of the scene.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { localizeServerText, tn, tp } from './i18n-pure.js';
import { formatInteger, formatShortDay, formatShortDayTime } from './formats-pure.js';
import { $, $$, sessionAddress, ageS, ago, agoView, all, api, afterAction, appendAll, modelBadge, clear, errorBox,
  ORDER_STATE, SESSION_STATE, PL_SESSION_STATE, sessionState, fmtHM, fmtHMS, h, lifeAgeS, now, navigate, identText, doSessionName, parse,
  statePill, plural, statePoint, textPresence, THREAD_STATE, toolName, when } from './core.js';
import { appEl, current, lockVisible, notePulseClock, POLL_MS } from './state.js';
import { graph, highlight, humLabel, oneProposeForOne, recentMin, resumeScene, relayedText,
  updateGraph, noteOverviewMode } from './network-scene.js';
import { measuresText } from './participants.js';
import { t as tr } from './i18n.js';
import { networkWakeupPictogram } from './wakeups-display.js';
import { dateOrTime, wakeupTip } from './wakeups-display-pure.js';
import { blockedText, missedTick } from './core-pure.js';
import { DEFAULT_NETWORK_LAYERS, hasActiveSharing, sharedThreadsList, teamLabel, who } from './share-pure.js';
import { cockpitHandleSummary, collapseCockpit, createCockpitState, readCockpitTab,
  selectCockpitTab, toggleCockpit, writeCockpitTab } from './network-cockpit-pure.js';
import { freeColor, SLOT_COLORS, sceneTint } from './tints-pure.js';
import { shortAge, cutBound, heatAt, liveHeat, pulsePath, classifyThreads, cutOfPoint, sliceStart,
  sinceWindow, sinceRecent,
  lastSlice, live, livelinessState, mainThread, initials, barLevel, heatLevel,
  actorOrder, readingStep, longPeriod, recency, recencyAt, shrinkWindow, replayByStroke, axisMarkers, queryTokens, actorSeries, timelineSeries,
  withoutClosedThreads, withoutTerminated, listedSessions, drawnText, openClosedText, tokensTitle, tokensBySlice, replaySlice, liveliness,
  sessionSubscriptionTool,
  } from './network-pure.js';
import { waveDrawing } from './network-waves-pure.js';
import { createRereadGate } from './change-pure.js';
import { contextMode } from './context-filter-pure.js';
import { currentContextFilter } from './context-filter.js';
import { knownState, kTokens } from './activity-pure.js';
import { activitySession, workingOnes } from './activity.js';
import { createFilterBar, filterKinds, networkFilter } from './network-filter.js';
import { filterCounts, keptForState, scheduledThreads, seatedCodes } from './network-filter-pure.js';
import { threadAAddStrip, handoffNoteStrip, handoffStrip, renameStrip, terminateStrip, menuButton, endEffect,
  openThreads, sessionItems, readSessions, forgetSessions, endText } from './session-actions.js';

// -- the overview ----
//
// A single period (the banner) drives everything: the scene, the two right panels and the
// counters. Data come from the `window` object of `/api/v3/ui/overview?window_h=`: the sessions
// and threads that spoke, counters, state thresholds. The scene keeps its engine (forces,
// agent colors, thread heat): only the data changes: the period replaces the 30 days and the
// filter.

let seqClean = 0;        // a more recent read cancels the rendering of the old one
export let dataClean = null;    // last successful read {ov}
// The Work / Personal filter applies on the server (`context`, sent by `api()`).
function filteredOverview() {
  return dataClean ? dataClean.ov : null;
}
function filteredWindow() {
  const ov = filteredOverview();
  return ov ? ov.window : null;
}
let ovThreadSel = null; // thread whose sheet replaces the Threads panel
// the session (number) whose sheet replaces the Threads panel, its row of GET
// /api/v3/ui/sessions once read, and the confirmation strip open on it, kept from one rendering
// to the next (the panel is redone at each view reread).
let ovSessSel = null;
let ovSessUi = null;
let stripSheet = null;  // {sid, el}
export const REDUCED = window.matchMedia('(prefers-reduced-motion: reduce)').matches;

// The period: 24 h by default (3 h earlier), up to "since forever"; the choice is stored.
// The user's decisions: 3 h, 24 h and 7 days only, since beyond the scene is too dense. Then
// 24 h only, no more choice: without closed threads, 3 h, 24 h and 7 days showed nearly the
// same scene; the strip replays the day. A former stored choice goes back to 24 h; the
// period banner hides.
const WINDOW_HS = [24];
const WINDOW_LABEL = {
  3: '3 h', 24: '24 h',
  get 168() { return tp('net.win_7d'); },
  get 720() { return tp('net.win_30d'); },
  get 0() { return tp('net.win_all'); },
};
const WINDOW_STORE = 'agora.window_h';
export let windowCleanH = 24;
try {
  const stored = parseInt(localStorage.getItem(WINDOW_STORE), 10);
  if (WINDOW_HS.includes(stored)) windowCleanH = stored;
} catch (e) { /* localStorage refused: the default period holds */ }

export function periodLabel() { return WINDOW_LABEL[windowCleanH] || '24 h'; }

// the lists of the view (Sessions drawer, "Who is working") hide ended sessions; a discreet
// filter brings them back, and its choice is remembered like the period.
const TERMINATED_STORE = 'agora.reseau_terminees';
let showTerminated = false;
try { showTerminated = localStorage.getItem(TERMINATED_STORE) === '1'; } catch (e) { /* localStorage refused: without ended ones */ }

const LAYERS_STORE = 'agora.network.layers';
let networkLayers = { ...DEFAULT_NETWORK_LAYERS };
try {
  const saved = JSON.parse(localStorage.getItem(LAYERS_STORE) || 'null');
  if (saved && typeof saved === 'object') {
    networkLayers = {
      projects: saved.projects !== false,
      teams: saved.teams !== false,
      organization: saved.organization !== false,
      sharedOnly: Boolean(saved.sharedOnly),
    };
  }
} catch (e) { /* localStorage refused or malformed: defaults hold */ }

/** Active layer toggles for the Network view (read by network-scene.js). */
export function getNetworkLayers() { return { ...networkLayers }; }

let cockpitState = createCockpitState(readCockpitTab(typeof localStorage === 'undefined' ? null : localStorage));

function collapseSharingCockpit(focusHandle = false) {
  if (!cockpitState.open) return;
  cockpitState = collapseCockpit(cockpitState);
  if (dataClean && current === 'reseau') renderSharingDock(filteredOverview());
  if (focusHandle) {
    const btn = $('#ov-sharing-dock .ov-cockpit-handle');
    if (btn && !btn.hidden) btn.focus();
  }
}

addEventListener('agora:network-one2one', () => collapseSharingCockpit(false));

function setNetworkLayer(key, value) {
  if (!(key in DEFAULT_NETWORK_LAYERS)) return;
  networkLayers = { ...networkLayers, [key]: Boolean(value) };
  try { localStorage.setItem(LAYERS_STORE, JSON.stringify(networkLayers)); } catch (e) { /* storage refused */ }
  if (dataClean && current === 'reseau') {
    if (!PHONE.matches) updateGraph(dataClean.ov);
    renderSharingDock(filteredOverview());
  }
}

// The Work / Personal filter of the header: reread the view, the server filters it (3D
// scene, panels, counters, timeline, sharing dock and phone monitor follow).
addEventListener('agora:context-filter', () => {
  if (current === 'reseau') loadNetwork();
});

/** Toggles the filter and replays the lists carrying it. */
function toggleTerminated() {
  showTerminated = !showTerminated;
  try {
    if (showTerminated) localStorage.setItem(TERMINATED_STORE, '1');
    else localStorage.removeItem(TERMINATED_STORE);
  } catch (e) { /* same */ }
  if (!dataClean || current !== 'reseau') return;
  const w = filteredWindow();
  if (!w) return;
  renderOvSessions(w);
  if (PHONE.matches) renderMonitor(w);
}

/**
 * The discreet filter: "show ended (N)" when the list hides some (N what it would bring
 * back), "hide ended" when it shows some; null if there are none. `cls` dresses the button
 * according to its list.
 */
function terminatedFilter(hidden, shown, cls) {
  if (!hidden && !shown) return null;
  return h('button', { class: cls, type: 'button', onclick: toggleTerminated,
    text: hidden ? tp('net.show_ended', { n: hidden }) : tp('net.hide_ended') });
}

// The window the scene draws: on 7 days and more, limited threads
// (`network-pure.shrinkWindow`); 3 h and 24 h, the period itself.
// Without ended sessions live, nor threads that keep nobody there; in replay, without those
// not alive at the replayed slice (`network-pure.withoutTerminated`): the "N ended" then only
// group those. Panels, drawer, monitor and counters keep everything. Computed once per read
// and slice (replay redraws without rereading).
// Nor closed threads live, nor sessions holding only them, except working ones
// (`network-pure.withoutClosedThreads`); activity changes without the read changing, so the
// computation key carries it.
let sceneSrc = null;
let cutScene = null;
let workScene = '';
let sceneOut = null;
export function sceneWindow(w) {
  const activeOnes = workingOnes();
  const inWork = new Set(((w && w.sessions) || [])
    .filter((s) => s.session_id != null && (activeOnes ? activeOnes.has(s.session_id)
      : knownState((activitySession(s.session_id) || {}).activity) === 'working'))
    .map((s) => s.code));
  const key = [...inWork].sort().join(',');
  if (w !== sceneSrc || replayRun !== cutScene || key !== workScene) {
    sceneSrc = w; cutScene = replayRun; workScene = key;
    const slice = replaySlice(w, replayRun, now());
    sceneOut = w ? shrinkWindow(withoutClosedThreads(withoutTerminated(w, slice), inWork, slice)) : w;
  }
  return sceneOut;
}

function initOvPeriods() {
  const box = $('#ov-periods');
  box.hidden = WINDOW_HS.length < 2;   // a single period: nothing to choose
  if (box.hidden) return;
  if (box.firstChild) { syncOvPeriods(); return; }
  for (const hours of WINDOW_HS) {
    const b = h('button', { type: 'button', text: WINDOW_LABEL[hours],
      title: hours ? tp('net.win_tip', { label: WINDOW_LABEL[hours] })
                    : tp('net.since_first_msg') });
    b.addEventListener('click', () => setWindow(hours));
    box.appendChild(b);
  }
  syncOvPeriods();
}

function syncOvPeriods() {
  $$('#ov-periods button').forEach((b, i) => {
    b.classList.toggle('on', WINDOW_HS[i] === windowCleanH);
    b.setAttribute('aria-pressed', WINDOW_HS[i] === windowCleanH ? 'true' : 'false');
  });
}

function setWindow(hours) {
  if (hours === windowCleanH) return;
  windowCleanH = hours;
  try { localStorage.setItem(WINDOW_STORE, String(hours)); } catch (e) { /* same */ }
  syncOvPeriods();
  stopReading();
  replayRun = null; // slices change with the period: back to live
  loadNetwork(); // the whole screen follows, without waiting for the next cycle
}

// The banner state: the time of the last successful refresh; a failure says so in red
// (displayed data stay, dated).
function noteOvFresh(err) {
  const el = $('#ov-updated');
  if (err) {
    const why = (err.body && err.body.why) || err.message || tp('net.unknown_err');
    el.className = 'ov-updated bad';
    el.textContent = dataClean ? tp('net.upd_fail', { heure: fmtHMS.format(new Date()) }) : tp('net.upd_err', { why });
    el.title = why;
    return;
  }
  el.className = 'ov-updated';
  el.title = '';
  el.textContent = tp('net.upd_ok', { heure: fmtHM.format(new Date()), s: POLL_MS / 1000 });
}

// an action touching sessions or threads (end, rename, spawn, color of a repository…)
// rereads the view, if displayed.
// The signal also fires for every `ui/events` event: reads are coalesced (one in flight, at
// least REREAD_MIN_GAP_MS between two starts) so a burst of events does not become a burst
// of `/ui/overview` calls.
// The user's own actions (end, rename, launch...) show their effect at once; only the
// stream's signals are rate-limited.
const rereadGate = createRereadGate({ run: () => (current === 'reseau' ? loadNetwork() : undefined) });

afterAction('reseau', (scope) => { if (current === 'reseau') rereadGate.request(scope); });

/**
 * `opts`: the options of `api` (`{delaiMs}`, the timeout of a poll), carried by the 20 s
 * tick only.
 */
export async function loadNetwork(opts) {
  const seq = ++seqClean;
  initOvPeriods();
  // The Work / Personal mode this read is filtered under (`api()` sends it now).
  const mode = contextMode(currentContextFilter());
  let ov;
  try {
    ov = await api('GET', `/api/v3/ui/overview?window_h=${windowCleanH}`, undefined, opts);
  } catch (e) {
    if (e.status === 401 || seq !== seqClean) return;
    if (missedTick(e)) return; // a missed tick: the view stays, the next one starts again
    noteOvFresh(e);
    return;
  }
  if (seq !== seqClean) return; // a more recent read left in the meantime
  notePulseClock(ov); // `window_s`: the age thresholds; the clock itself is read from
                      // responses
  dataClean = { ov };
  noteOverviewMode(ov, mode);
  noteOvFresh(null);
  if (current === 'reseau') renderNetwork();
  readTokens(ov, opts);
}

// tokens produced under the strip, reread at most once a minute (the measure is per minute)
// or on period change.
const REREAD_TOKENS_MS = 60000;
let readTokensValue = null;     // {cle, lu, hist, tronquee}
let flightInTokens = false;

/** What a token read is valid for: the period, and the Work / Personal mode it is filtered under. */
function tokensKey() { return `${windowCleanH}|${contextMode(currentContextFilter())}`; }

async function readTokens(ov, opts) {
  const key = tokensKey();
  if (flightInTokens || (readTokensValue && readTokensValue.cle === key && Date.now() - readTokensValue.lu < REREAD_TOKENS_MS)) return;
  // The server time comes from the corrected clock (`maintenant`), the overview `now` is no
  // longer sent.
  const nowMs = now();
  const req = queryTokens(ov.window, Number.isFinite(nowMs) ? nowMs : Date.now());
  if (!req) return;
  flightInTokens = true;
  try {
    const hist = await api('GET', `/api/v3/activity/history?since=${req.since}&step=${req.step}`, undefined, opts);
    readTokensValue = { cle: key, lu: Date.now(), hist, tronquee: req.tronquee };
  } catch (e) {
    return; // history missing or refused: the strip keeps its messages
  } finally {
    flightInTokens = false;
  }
  if (current !== 'reseau' || !dataClean || !filteredWindow()) return;
  if (tokensKey() === key) renderTimeline(filteredWindow());
  else readTokens(dataClean.ov, opts); // the period or the filter changed during the read
}

export function renderNetwork() {
  if (!dataClean) return;
  const ov = filteredOverview();
  const w = ov && ov.window;
  if (!w) return; // response without a period: nothing to render
  initView();
  replayRun = cutBound(replayRun, w.buckets);
  renderOvCounts(w);
  renderOvSessions(w);
  renderOvThreads(w);
  renderSharingDock(ov);
  renderTimeline(w);
  syncDrawer(); // a sheet whose object left the period has closed
  if (PHONE.matches) {
    // on phones, the monitor; the scene does not load.
    graph.thr = w.thresholds || {};
    if (graph.G) graph.G.pauseAnimation();
    renderMonitor(w);
  } else updateGraph(dataClean.ov);
  if (!$('#ov-drawer').hidden) loadSessionsPane();
}

/**
 * "4 in 10 min", the recent messages of a row; null without recent message (nothing shows).
 */
function recentsText(n) {
  return n ? tp('net.n_in_min', { n, min: recentMin() }) : null;
}

function recentsMark(n) {
  return n ? h('span', { class: 'cd', text: `+${n}`,
    title: tp('net.recent_msgs_tip', { msgs: tn('net.n_msgs', n), min: recentMin() }) }) : null;
}

/**
 * The banner counters: instant listening (clicking opens the sessions table as a drawer),
 * threads and messages of the period, humans (without session: they do not listen, they are
 * there). The number lives in <b>: the end of the label never repeats it.
 */
function renderOvCounts(w) {
  const c = w.counts || {};
  const count = (n) => n ?? 0;
  // appendAll, not append: a missing (null) counter was written "null".
  // The three states, in order, with their color; "busy" only when there are some.
  // On phones, the counter of unreachable ones leads to their list in the monitor (each line
  // opens the sheet); elsewhere, the table.
  const counter = (state, n, title, plural) => h('button', { class: `ct link ct-state ct-${state}`, type: 'button',
    title: tp('net.open_table_tip', { titre: title }),
    onclick: state === 'injoignable' ? () => { if (!goUnreachable()) openDrawer(); } : openDrawer },
    statePoint(state), h('b', { text: String(n) }),
    ` ${plural && n > 1 ? PL_SESSION_STATE[state] : SESSION_STATE[state]}`);
  // on a computer, only the "listening" pill stays on top; the other states and the update
  // time move to its hover.
  const summary = [
    `${count(c.busy)} ${SESSION_STATE.occupee}`,
    `${count(c.silent)} ${count(c.silent) > 1 ? PL_SESSION_STATE.injoignable : SESSION_STATE.injoignable}`,
    tn('net.n_humans', count(c.humans)),
  ].join(' · ');
  const listening = counter('ecoute', count(c.listening), tp('net.cnt_listening_tip'));
  listening.title = `${tp('net.cnt_listening_tip')}\n${summary}\n`
    + tp('net.click_open_table', { upd: $('#ov-updated').textContent });
  appendAll(clear($('#net-stats')), [
    listening,
    count(c.busy) > 0 ? counter('occupee', count(c.busy),
      tp('net.cnt_busy_tip'), true) : null,
    counter('injoignable', count(c.silent), tp('net.cnt_silent_tip'), true),
    count(c.humans) > 0 ? h('span', { class: 'ct ct-state',
      title: tp('net.cnt_humans_tip') },
      h('span', { class: 'hm-glyph', 'aria-hidden': 'true', text: '⊙' }),
      h('b', { text: String(count(c.humans)) }),
      ` ${tp(count(c.humans) > 1 ? 'net.human_many' : 'net.human_one')}`) : null,
    h('span', { class: 'ct ct-period', title: tp('net.threads_spoke_tip', { periode: periodLabel() }) },
      h('b', { text: String(count(c.threads)) }),
      ` ${tp(count(c.threads) > 1 ? 'net.active_thread_many' : 'net.active_thread_one')}`),
    h('span', { class: 'ct ct-period', title: tp('net.msgs_period_sub', { periode: periodLabel() }) },
      h('b', { text: fmtNum(count(c.messages)) }),
      ` ${tp(count(c.messages) > 1 ? 'net.msg_many' : 'net.msg_one')}`)]);
  // The period counters, bottom right of the graph (computer): "active threads" opens their
  // list in the drawer. When the scene draws fewer (long periods, or without threads of
  // ended sessions), it says so.
  const drawn = drawnText(count(c.threads), (sceneWindow(w).threads || []).length);
  const openList = (w.threads || []).filter((t) => t.state !== 'closed').length;
  const closedList = Math.max(0, count(c.threads) - openList);
  const partsAccount = [tr(openList > 1 ? 'net.open_many' : 'net.open_one', { n: openList })];
  if (closedList) partsAccount.push(tr(closedList > 1 ? 'net.closed_many' : 'net.closed_one', { n: closedList }));
  const account = partsAccount.join(' · ');
  appendAll(clear($('#ov-stats')), [
    h('button', { class: 'ov-stat', type: 'button',
      title: tp('net.threads_spoke_tip', { periode: periodLabel() })
        + (drawn ? tp('net.scene_draws_tip', { n: drawn.split(' ')[0] })
          + (longPeriod(w) ? tp('net.scene_draws_long') : '') : '')
        + tp('net.click_list'),
      onclick: () => doOpenDrawer('fils') },
      h('b', { text: String(count(c.threads)) }),
      tr(count(c.threads) > 1 ? 'net.thread_many' : 'net.thread_one'),
      h('span', { class: 'faint', text: ` · ${account}` })),
    h('button', { class: 'ov-stat', type: 'button',
      title: tp('net.msgs_by_sess_tip', { periode: periodLabel() }),
      onclick: () => doOpenDrawer('sessions') },
      h('b', { text: fmtNum(count(c.messages)) }),
      tp(count(c.messages) > 1 ? 'net.msg_many' : 'net.msg_one'))]);
}

// -- the graph alone --------------------------------------------
//
// On a computer, the right column becomes a drawer over the graph: the list of threads, that
// of sessions, or the sheet opened by a click in the scene. Same panels as before (shared
// hover, sheets, actions); agora.css hides them while the drawer is closed. Below 900 px,
// the same drawer becomes a full-screen sheet, opened from the activity monitor.

let drawer = null; // 'fils' | 'sessions' | null (closed)

/** Sets the drawer state on the grid: an open sheet wins. */
function syncDrawer() {
  const grid = $('#ov-grid');
  if (!grid) return;
  const view = (ovThreadSel !== null || ovSessSel !== null) ? 'fiche' : (drawer || '');
  grid.dataset.tiroir = view;
  $$('.ov-drawer-head [data-onglet]').forEach((b) => {
    const on = b.dataset.onglet === (view === 'fiche' ? 'fils' : view);
    b.classList.toggle('on', on);
    b.setAttribute('aria-pressed', on ? 'true' : 'false');
  });
}

export function doOpenDrawer(what) {
  if (ovThreadSel !== null || ovSessSel !== null) {
    ovThreadSel = null; ovSessSel = null; stripSheet = null;
    if (filteredWindow()) renderOvThreads(filteredWindow());
  }
  drawer = what;
  syncDrawer();
}

function doCloseDrawer() {
  ovThreadSel = null; ovSessSel = null; stripSheet = null;
  drawer = null;
  if (filteredWindow()) renderOvThreads(filteredWindow());
  syncDrawer();
}

/**
 * The elements of the graph alone, created once: drawer header, period counters, strip. The
 * heat ramp is only in the Legend.
 */
function initView() {
  const grid = $('#ov-grid');
  if (!grid || $('#ov-frise')) return;
  const tab = (what, text) => h('button', { class: 'ov-tab', type: 'button', text: text,
    dataset: { onglet: what }, onclick: () => doOpenDrawer(what) });
  $('.ov-side', grid).prepend(h('div', { class: 'ov-drawer-head' },
    tab('fils', tp('nav.threads')), tab('sessions', tp('nav.sessions')),
    h('button', { class: 'ov-drawer-close', type: 'button', 'aria-label': tp('visio.close'), text: '✕',
      onclick: doCloseDrawer })));
  grid.append(
    h('aside', { class: 'ov-sharing-dock', id: 'ov-sharing-dock', hidden: true }),
    h('div', { class: 'ov-stats', id: 'ov-stats' }),
    createTimeline());
  grid.before(h('div', { class: 'ov-monitor', id: 'ov-moniteur' }));
  syncDrawer();
}

// -- the time strip -----------------------------------------
//
// The histogram of the period's messages, slice by slice (sum of thread `series`: exact).
// Playing or dragging: the scene shows the chosen slice (network-scene.js): heat and state of
// threads, heat of lines, sizes by volume until then, and what has not spoken yet dimmed.
// The session state (listening, busy) stays that of now: the note says so. Without series
// per line, only threads are replayed.
// An ended session only appears there if it was alive at the slice.

let replayRun = null;     // replayed slice; null: live
let reading = null;   // playback timer
const timeline = {};     // its elements

/** The replayed slice (null: live), read by the scene. */
export function replayCut() { return replayRun; }

/**
 * The label of a slice: its time (3 h, 24 h), day and time (7 days), the day (30 days, since
 * forever; taken at noon, safe at time changes).
 */
function sliceLabel(w, i) {
  const since = sinceWindow(w, now());
  if (!Number.isFinite(since)) return '';
  const startValue = sliceStart(since, w.bucket_min, i);
  if (w.bucket_min >= 1440) return formatShortDay(new Date(startValue + 720 * 60000));
  const end = new Date(startValue + w.bucket_min * 60000);
  const start = w.bucket_min >= 240 ? formatShortDayTime(new Date(startValue)) : fmtHM.format(new Date(startValue));
  return `${start} – ${fmtHM.format(end)}`;
}

function startLabel(w) { return momentLabel(w, 0); }

/** The start of slice `i`, in the period format. */
function momentLabel(w, i) {
  const since = sinceWindow(w, now());
  if (!Number.isFinite(since)) return '';
  const startValue = sliceStart(since, w.bucket_min, i);
  if (w.bucket_min >= 1440) return formatShortDay(new Date(startValue + 720 * 60000));
  return w.bucket_min >= 240 ? formatShortDayTime(new Date(startValue)) : fmtHM.format(new Date(startValue));
}

function sliceText(w) {
  return w.bucket_min >= 1440 ? tp('net.one_day') : w.bucket_min >= 60 ? `${w.bucket_min / 60} h` : `${w.bucket_min} min`;
}

function createTimeline() {
  timeline.bouton = h('button', { class: 'ov-reading', type: 'button', 'aria-label': tp('net.replay_period'),
    onclick: toggleReading }, h('span', { class: 'icon', 'aria-hidden': 'true' }));
  timeline.debut = h('span', { class: 'ov-f-start' });
  timeline.barres = h('div', { class: 'ov-bars', 'aria-hidden': 'true' });
  timeline.tokens = h('div', { class: 'ov-tokens', 'aria-hidden': 'true', hidden: true });
  timeline.trace = h('i', { class: 'ov-f-trace' });
  timeline.curseur = h('s', { class: 'ov-f-cursor' });
  timeline.rail = h('div', { class: 'ov-rail', role: 'slider', tabindex: '0',
    'aria-label': tp('net.replay_instant'), 'aria-valuemin': '0' },
    timeline.barres, timeline.tokens, timeline.trace, timeline.curseur);
  timeline.fin = h('button', { class: 'ov-f-end', type: 'button', text: tr('net.now'),
    title: tp('net.back_live'), onclick: () => { stopReading(); setReplay(null); } });
  timeline.note = h('div', { class: 'ov-f-note', hidden: true });
  timeline.el = h('div', { class: 'ov-timeline', id: 'ov-frise', role: 'group', 'aria-label': tp('net.timeline_aria') },
    timeline.note, timeline.bouton, timeline.debut, timeline.rail, timeline.fin);

  const toPoint = (ev) => {
    const w = filteredWindow();
    if (!w) return;
    const r = timeline.rail.getBoundingClientRect();
    setReplay(cutBound(cutOfPoint((ev.clientX - r.left) / (r.width || 1), w.buckets), w.buckets));
  };
  timeline.rail.addEventListener('pointerdown', (ev) => {
    stopReading();
    timeline.rail.setPointerCapture(ev.pointerId);
    toPoint(ev);
  });
  timeline.rail.addEventListener('pointermove', (ev) => {
    if (timeline.rail.hasPointerCapture(ev.pointerId)) toPoint(ev);
  });
  timeline.rail.addEventListener('keydown', (ev) => {
    const w = filteredWindow();
    if (!w) return;
    const end = w.buckets - 1;
    const here = replayRun === null ? end : replayRun;
    const target = { ArrowLeft: here - 1, ArrowDown: here - 1, ArrowRight: here + 1, ArrowUp: here + 1,
      Home: 0, End: end }[ev.key];
    if (target === undefined) return;
    ev.preventDefault();
    stopReading();
    setReplay(cutBound(target, w.buckets));
  });
  return timeline.el;
}

/** The bars and labels of the period. */
function renderTimeline(w) {
  if (!timeline.el) return;
  // the server total series (all threads), like the counters.
  const seriesEntry = timelineSeries(w);
  const max = Math.max(0, ...seriesEntry);
  appendAll(clear(timeline.barres), seriesEntry.map((n) => h('u', {
    class: `n${barLevel(n, max)}`,
    style: `height:${n && max ? Math.max(12, Math.round((n / max) * 100)) : 0}%` })));
  const read = readTokensValue && readTokensValue.cle === tokensKey() ? readTokensValue : null;
  const tokens = read ? tokensBySlice(read.hist, w, now()) : [];
  const tmax = Math.max(0, ...tokens);
  timeline.tokens.hidden = !tmax;
  appendAll(clear(timeline.tokens), tmax ? tokens.map((n) => h('u', {
    class: `n${barLevel(n, tmax)}`,
    style: `height:${n ? Math.max(12, Math.round((n / tmax) * 100)) : 0}%` })) : []);
  timeline.debut.textContent = startLabel(w);
  timeline.rail.setAttribute('aria-valuemax', String(Math.max(0, w.buckets - 1)));
  const tokensLine = tokensTitle(tmax ? kTokens(tokens.reduce((a, b) => a + b, 0)) : '', read && read.tronquee);
  timeline.el.title = tp('net.timeline_tip', { periode: periodLabel(), tranche: sliceText(w) })
    + (replayByStroke(w.threads)
      ? tp('net.timeline_tip_edges')
      : tp('net.timeline_tip_threads'))
    + (tokensLine ? `\n${tokensLine}` : '');
  updateTimeline(w);
}

/** The cursor, note and button according to the replayed slice. */
function updateTimeline(w) {
  if (!timeline.el || !w) return;
  const end = w.buckets - 1;
  const here = replayRun === null ? end : replayRun;
  const part = w.buckets ? (here + 1) / w.buckets : 1;
  timeline.trace.style.width = `${part * 100}%`;
  timeline.curseur.style.left = `${part * 100}%`;
  timeline.el.classList.toggle('replay', replayRun !== null);
  for (const bars of [timeline.barres, timeline.tokens]) {
    bars.querySelectorAll('u').forEach((u, i) => u.classList.toggle('after', replayRun !== null && i > replayRun));
  }
  const label = replayRun === null ? tp('net.now') : sliceLabel(w, replayRun);
  timeline.rail.setAttribute('aria-valuenow', String(here));
  timeline.rail.setAttribute('aria-valuetext', label);
  timeline.note.hidden = replayRun === null;
  if (replayRun !== null) {
    appendAll(clear(timeline.note), [h('b', { text: label }), replayByStroke(w.threads)
      ? tp('net.replay_note_edges')
      : tp('net.replay_note_threads')]);
  }
  timeline.bouton.classList.toggle('on', reading !== null);
  timeline.bouton.setAttribute('aria-label', reading !== null ? tp('net.pause_replay') : tp('net.replay_period'));
  timeline.bouton.title = reading !== null ? tp('net.pause_short') : tp('net.replay_period');
}

/**
 * Replays slice `coupe` (null: live): the scene repaints, without rereading the server or
 * moving nodes. The rule also holds for the Sessions drawer: an ended one alive at the slice
 * comes back there.
 */
function setReplay(cut) {
  replayRun = cut;
  const w = filteredWindow();
  updateTimeline(w);
  if (dataClean && current === 'reseau') {
    updateGraph(dataClean.ov);
    if (w) renderOvSessions(w);
  }
}

function stopReading() {
  if (reading === null) return;
  clearInterval(reading);
  reading = null;
  updateTimeline(filteredWindow());
}

function toggleReading() {
  if (reading !== null) { stopReading(); return; }
  const w = filteredWindow();
  if (!w || w.buckets < 2) return;
  reading = setInterval(() => {
    const ww = filteredWindow();
    if (!ww || current !== 'reseau') { stopReading(); return; }
    const next = cutBound(replayRun + 1, ww.buckets);
    if (next === null) { stopReading(); setReplay(null); return; }
    setReplay(next);
  }, readingStep(w.buckets));
  setReplay(replayRun === null ? 0 : replayRun);
}

// -- the activity monitor ------------------------------------
//
// Below 900 px, the 3D scene gives way to a monitor (the "Network on phones" mockup): what
// is moving now, readable at the thumb. Same period, same data as the scene; a thread or a
// session opens in the drawer (its sheet, the ⋯ of its actions). The 3D bundle is not loaded
// (network-scene.js); on desktop, nothing changes.

// Note: the 899 px threshold is intentional, aligned with `@media (max-width: 899px)` in
// `agora.css` and `network-scene.js` to switch between 3D scene and monitor.
const PHONE = window.matchMedia('(max-width: 899px)');
const LINES_MONITOR = 6;
const NS_SVG = 'http://www.w3.org/2000/svg';

PHONE.addEventListener('change', () => {
  if (PHONE.matches) {
    stopReading();
    replayRun = null;
  } else if (current === 'reseau') resumeScene();
  if (current === 'reseau' && dataClean) renderNetwork();
});

let monitorBar = null;   // the quick filters, on top of the monitor
let wMonitor = null;   // the monitor window, for "Working" at each activity read

/** The sessions of the scene and the filters each answers to, for the bar of the monitor. */
function monitorKinds(w) {
  const scene = sceneWindow(w), seated = seatedCodes(scheduledThreads(scene.threads));
  const drawn = scene.sessions || [];
  return { drawn, kinds: drawn.map((s) => filterKinds(s, seated)) };
}

function renderMonitor(w) {
  const el = $('#ov-moniteur');
  if (!el) return;
  wMonitor = w;
  if (!monitorBar) monitorBar = createFilterBar('mo-filter');
  const { drawn, kinds } = monitorKinds(w);   // those of the scene, like its numbers
  monitorBar.update(filterCounts(kinds), false);
  const chosen = networkFilter();
  if (chosen.size) {
    const shown = [];
    drawn.forEach((s, i) => {
      const on = kinds[i].filter((k) => chosen.has(k));
      if (on.length) shown.push({ s, on, whole: keptForState(on, chosen) });
    });
    const codes = new Set(shown.filter((x) => x.whole).map((x) => x.s.code));
    const armed = chosen.has('scheduled') ? scheduledThreads(w.threads) : [];
    const threads = (w.threads || []).filter((t) => t.state === 'open'
      && ((t.sessions || []).some((p) => codes.has(p.code)) || (t.members || []).some((c) => codes.has(c))
        || (armed.includes(t) && shown.some(({ s }) => seatedCodes([t]).has(s.code)))));
    appendAll(clear(el), [monitorBar.el, filteredMonitor(w, shown, armed),
      threads.length ? threadsMonitor({ ...w, threads }) : null]);
    return;
  }
  const threadList = w.threads || [];
  const sessions = w.sessions || [];
  const humans = w.humans || [];
  const min = recentMin();
  const recentCount = threadList.reduce((n, t) => n + (t.recent || 0), 0);
  const figure = (n, text, title, cls) => h('div', { class: 'mo-figure' + (cls ? ` ${cls}` : ''), title: title },
    h('b', { text: fmtNum(n) }), text);
  const head = h('section', { class: 'mo-head' },
    h('h1', { text: tp('net.mon_now') }),
    h('div', { class: 'mo-figures' },
      figure(threadList.filter((t) => t.recent > 0).length, tp('net.mon_hot_threads'),
        tp('net.mon_hot_tip', { min }), 'chaud'),
      figure(recentCount, tp('net.mon_msgs_min', { min }), tp('net.mon_msgs_tip', { min })),
      figure(sessions.filter((s) => s.recent > 0).length + humans.filter((x) => x.recent > 0).length,
        tp('net.mon_writing'), tp('net.mon_writing_tip', { min }))));
  // act first: "Who is working" and the unreachable on top, each line opens the session
  // sheet; "Right now" and the histogram move below.
  appendAll(clear(el), [monitorBar.el, whoMonitor(w), unreachableMonitor(w), head, graphMonitor(w),
    threadsMonitor(w), liveMonitor(w)]);
}

/**
 * The sessions the quick filter keeps, the latest to speak first; each line opens its sheet.
 * One kept for a wake-up only names a thread that has one (`armed`).
 */
function filteredMonitor(w, sessions, armed) {
  if (!sessions.length) return null;
  const list = [...sessions].sort(({ s: a }, { s: b }) => (b.recent || 0) - (a.recent || 0) || (b.messages || 0) - (a.messages || 0));
  return h('section', { class: 'mo-sec' }, list.map(({ s, on, whole }) => {
    const thread = whole ? mainThread(w.threads || [], { code: s.code })
      : mainThread(armed, { code: s.code }) || armed.find((t) => seatedCodes([t]).has(s.code));
    return h('button', { class: 'mo-who', type: 'button', onclick: () => openOvSessionSheet(s.session_id),
      title: sessionAddress(s), style: `--sess:${agentColor(s)};--part:0` },
    h('span', { class: 'mo-ring', 'aria-hidden': 'true' }, h('span', { text: initials(doSessionName(s)) })),
    h('span', { class: 'mo-t' }, h('b', { text: doSessionName(s) }),
      h('small', { text: thread ? thread.subject : s.machine || '' })),
    networkFilter().size < 2 ? null
      : h('span', { class: 'mo-state', text: on.map((k) => tp(`net.filter_${k}`)).join(' · ') }));
  }));
}

/**
 * the live unreachable sessions of the period, freshest first (the table order); each line
 * opens its sheet (its threads, "End"). Six at first, "the N others" unfolds the list here.
 */
let allUnreachable = false;
function unreachableMonitor(w) {
  const list = (w.sessions || []).filter((s) => s.state !== 'ended' && sessionState(s) === 'injoignable')
    .sort((a, b) => lifeAgeS(a) - lifeAgeS(b));
  if (!list.length) return null;
  const seenOnes = allUnreachable ? list : list.slice(0, LINES_MONITOR);
  const remainder = list.length - seenOnes.length;
  return h('section', { class: 'mo-sec mo-inj', id: 'mo-injoignables' },
    h('h2', { class: 'mo-kicker', text: tp('net.mon_unreach', { n: list.length }) }),
    seenOnes.map((s) => h('button', { class: 'mo-who', type: 'button', onclick: () => openOvSessionSheet(s.session_id),
      title: `${sessionAddress(s)} — ${SESSION_STATE.injoignable}` + (textPresence(s) ? `\n${textPresence(s)}` : ''),
      style: `--sess:${agentColor(s)};--part:0` },
    h('span', { class: 'mo-ring', 'aria-hidden': 'true' }, h('span', { text: initials(doSessionName(s)) })),
    h('span', { class: 'mo-t' }, h('b', { text: doSessionName(s) }),
      h('small', { text: agoView(s) || textPresence(s) || s.machine || '' })))),
    remainder > 0 ? h('button', { class: 'mo-all', type: 'button', text: tp('net.mon_more_others', { n: remainder }),
      onclick: () => { allUnreachable = true; if (filteredWindow()) renderMonitor(filteredWindow()); } }) : null);
}

/**
 * On phones, brings the list of unreachable ones on screen; false if the monitor is not
 * there (desktop) or the list is empty: the table opens.
 */
function goUnreachable() {
  const sec = PHONE.matches ? $('#mo-injoignables') : null;
  if (!sec) return false;
  sec.scrollIntoView({ behavior: REDUCED ? 'auto' : 'smooth', block: 'start' });
  return true;
}

/** The period messages, slice by slice (like the strip). */
function graphMonitor(w) {
  const seriesEntry = timelineSeries(w);
  const max = Math.max(0, ...seriesEntry);
  const total = seriesEntry.reduce((a, b) => a + b, 0);
  return h('section', { class: 'mo-card mo-graphe' },
    h('div', { class: 'mo-kicker' },
      h('span', { text: tp('net.mon_msgs_period', { periode: periodLabel() }) }),
      h('span', { class: 'mo-live', title: $('#ov-updated').textContent, text: tp('net.mon_live') })),
    h('div', { class: 'mo-bars', role: 'img',
      'aria-label': tp('net.mon_chart_aria', { msgs: tn('net.n_msgs', total), periode: periodLabel(), tranche: sliceText(w) }) },
    seriesEntry.map((n) => h('u', { class: `n${barLevel(n, max)}`,
      style: `height:${n && max ? Math.max(6, Math.round((n / max) * 100)) : 0}%` }))),
    h('div', { class: 'mo-axis' },
      axisMarkers(w.buckets).map((i) => h('span', { text: momentLabel(w, i) })),
      h('span', { text: tr('net.now') })));
}

/**
 * "Working": the period's humans, and the sessions that are working (the single rule of
 * activity-pure.js: a turn in progress, or a message less than 3 min old, that of the header
 * and Sessions), who wrote in the last minutes first. The ring: its share of the period
 * messages; the pulse: its messages slice by slice (empty without series per line). A
 * session opens its sheet. Without ended ones, the discreet filter brings them back.
 */
function whoMonitor(w) {
  const threadList = w.threads || [];
  const threadOf = (who) => { const t = mainThread(threadList, who); return t ? t.subject : null; };
  const { sessions, cachees: hidden } = listedSessions(w, replaySlice(w, replayRun, now()), showTerminated);
  const actors = [];
  const ids = workingOnes();
  // gateway guests, like humans, in amber.
  for (const x of [...(w.humans || []), ...(w.guests || [])]) {
    if (!x.messages && !x.recent) continue;
    const seriesEntry = actorSeries(threadList, w.buckets, { handle: x.handle });
    actors.push({ nom: x.guest ? `${x.display_name || humLabel(x)} · ${tp('net.guest')}` : humLabel(x),
      couleur: colorsHuman({ ...x, invite: x.guest }).de, serie: seriesEntry, humain: true,
      recents: x.recent || 0, messages: x.messages || 0, derniere: lastSlice(seriesEntry),
      sous: threadOf({ handle: x.handle }) || (x.guest ? tp('net.guest') : tp('net.human_one')), etat: tp('net.human_one'),
      titre: x.guest ? tp('net.guest_handle_tip', { handle: x.handle }) : tp('net.human_handle_tip', { handle: x.handle }) });
  }
  for (const s of sessions) {
    const state = sessionState(s);
    if (!ids || !ids.has(s.session_id)) continue;
    const seriesEntry = actorSeries(threadList, w.buckets, { code: s.code });
    actors.push({ nom: doSessionName(s), couleur: agentColor(s), serie: seriesEntry, occupe: state === 'occupee',
      recents: s.recent || 0, messages: s.messages || 0, derniere: lastSlice(seriesEntry),
      sous: threadOf({ code: s.code }) || textPresence(s) || s.machine || '',
      etat: s.state === 'ended' ? tp('ss.fin_ended') : SESSION_STATE[state],
      titre: `${sessionAddress(s)} — ${SESSION_STATE[state]}` + (textPresence(s) ? `\n${textPresence(s)}` : ''),
      ouvrir: () => openOvSessionSheet(s.session_id) });
  }
  const all = (w.sessions || []).length + (w.humans || []).length;
  const filter = terminatedFilter(hidden, sessions.some((s) => s.state === 'ended'), 'mo-all');
  const footer = all ? h('button', { class: 'mo-all', type: 'button', onclick: () => doOpenDrawer('sessions'),
    text: tp('net.mon_all_sessions', { n: all }) }) : null;
  if (!actors.length) {
    return h('section', { class: 'mo-sec mo-travaillent', 'data-n': '0' }, h('h2', { class: 'mo-kicker', text: tp('ss.col_work') }),
      h('div', { class: 'empty', text: tp('net.mon_none_working') }), filter, footer);
  }
  const seenOnes = actors.sort(actorOrder).slice(0, LINES_MONITOR);
  const maxMsg = Math.max(1, ...actors.map((a) => a.messages));
  const pulseMax = Math.max(0, ...seenOnes.flatMap((a) => a.serie || []));
  // `data-n`: working sessions, beyond the lines shown.
  return h('section', { class: 'mo-sec mo-travaillent', 'data-n': String(actors.filter((a) => !a.humain).length) },
    h('h2', { class: 'mo-kicker', text: tp('ss.col_work') }),
    seenOnes.map((a) => h(a.ouvrir ? 'button' : 'div', {
      class: 'mo-who' + (a.humain ? ' humain' : ''), type: a.ouvrir ? 'button' : null, onclick: a.ouvrir,
      title: `${a.titre}\n${tp('net.msgs_on_period', { msgs: tn('net.n_msgs', a.messages), periode: periodLabel() })}`
        + (a.recents ? `\n${recentsText(a.recents)}` : ''),
      style: `--sess:${a.couleur};--part:${Math.max(4, Math.round((a.messages / maxMsg) * 100))}`,
    },
      h('span', { class: 'mo-ring', 'aria-hidden': 'true' }, h('span', { text: initials(a.nom) })),
      h('span', { class: 'mo-t' }, h('b', { text: a.nom }), h('small', { text: a.sous })),
      pulse(a.serie, pulseMax),
      h('span', { class: 'mo-state' + (a.recents ? ' written' : ''),
        text: a.recents ? `+${a.recents}` : a.etat }))),
    filter,
    footer);
}

// activity reread (every 20 s), "Working" follows, like the header.
addEventListener('agora:network-filter', () => {
  if (PHONE.matches && current === 'reseau' && wMonitor) renderMonitor(wMonitor);
});
addEventListener('agora:activite', () => {
  if (networkFilter().size && PHONE.matches && current === 'reseau' && wMonitor) { renderMonitor(wMonitor); return; }
  if (monitorBar && wMonitor) {
    monitorBar.update(filterCounts(monitorKinds(wMonitor).kinds), false);
  }
  const el = wMonitor && $('#ov-moniteur .mo-travaillent');
  if (el) el.replaceWith(whoMonitor(wMonitor));
});

function pulse(seriesEntry, max) {
  const svg = document.createElementNS(NS_SVG, 'svg');
  svg.setAttribute('class', 'mo-pulse');
  svg.setAttribute('viewBox', '0 -1 74 27');
  svg.setAttribute('preserveAspectRatio', 'none');
  svg.setAttribute('aria-hidden', 'true');
  if (seriesEntry) {
    const p = document.createElementNS(NS_SVG, 'path');
    p.setAttribute('d', pulsePath(seriesEntry, max, 74, 26));
    if (!seriesEntry.some(Boolean)) p.setAttribute('class', 'flat');
    svg.appendChild(p);
  }
  return svg;
}

/**
 * "Where it heats up": threads from the liveliest to the most dead; the gauge is their
 * liveliness, that of the diamonds and lines of the scene (same notches, same colors), the
 * number the recent messages, else the age of the last. A thread opens its sheet.
 */
function threadsMonitor(w) {
  const threadList = w.threads || [];
  const footer = threadList.length ? h('button', { class: 'mo-all', type: 'button', onclick: () => doOpenDrawer('fils'),
    text: tp('net.mon_all_threads', { n: threadList.length }) }) : null;
  if (!threadList.length) {
    return h('section', { class: 'mo-sec' }, h('h2', { class: 'mo-kicker', text: tp('net.mon_active_threads') }),
      h('div', { class: 'empty', text: tp('net.no_thread_period', { periode: periodLabel() }) }));
  }
  const ramp = paletteScene().chaleur;
  const heat = (t) => threadLiveliness(t, w);
  const seenOnes = classifyThreads(threadList, heat).slice(0, LINES_MONITOR);
  // Liveliness saturates fast: the length reads relative to the liveliest, the color stays
  // the scene's notch.
  const hotMore = Math.max(1e-6, ...seenOnes.map(heat));
  return h('section', { class: 'mo-sec' },
    h('h2', { class: 'mo-kicker', text: tp('net.mon_active_threads') }),
    seenOnes.map((t) => {
      const T = heat(t);
      const level = heatLevel(T);
      return h('button', { class: 'mo-thread', type: 'button', onclick: () => openOvSheet(t.id),
        title: `${t.subject} · ${tp('net.msgs_on_period', { msgs: tn('net.n_msgs', t.messages), periode: periodLabel() })}`
          + (t.recent ? ` · ${recentsText(t.recent)}` : '') + ` · ${tp('net.last_msg_ago', { ago: ago(t.last_activity_at) })}` },
        h('b', { text: t.subject }),
        // the clock and time of the next wake-up, like the scene label
        t.next_wakeup && t.next_wakeup.at ? h('span', { class: 'mo-wakeup' },
          networkWakeupPictogram(t.next_wakeup), dateOrTime(t.next_wakeup.at)) : null,
        h('span', { class: `mo-gauge n${level}`, style: `--chaleur:${ramp[Math.max(1, level)]}` },
          h('i', { style: `width:${Math.max(4, Math.round((T / hotMore) * 100))}%` })),
        h('span', { class: 'mo-n' + (t.recent ? ' vif' : ''),
          text: t.recent ? `+${t.recent}` : shortAge(ageS(t.last_activity_at)) }));
    }),
    footer);
}

/**
 * "Live": the last messages of the period threads (the last three of each), most recent
 * first; a message opens the thread sheet.
 */
function liveMonitor(w) {
  const byCode = new Map((w.sessions || []).map((s) => [s.code, s]));
  const items = live(w.threads, LINES_MONITOR);
  if (!items.length) return null;
  return h('section', { class: 'mo-sec' },
    h('h2', { class: 'mo-kicker', text: tp('net.mon_live_feed') }),
    items.map(({ m, fil: thread }) => {
      const s = m.author_code ? byCode.get(m.author_code) : null;
      const name = s ? doSessionName(s)
        : m.author_name ? m.author_name.charAt(0).toUpperCase() + m.author_name.slice(1) : (m.author_code || '—');
      const d = parse(m.created_at);
      return h('button', { class: 'mo-ev', type: 'button', onclick: () => openOvSheet(thread.id),
        title: m.summary || m.excerpt || '' },
        h('span', { class: 'mo-time', text: d ? fmtHM.format(d) : '' }),
        h('span', { class: 'mo-e', 'aria-hidden': 'true' }),
        h('span', { class: 'mo-ev-t' },
          h('b', { text: name, style: s ? `color:${agentColor(s)}` : null }),
          h('span', { class: 'mo-to', text: `→ ${thread.subject}` })));
    }));
}

/**
 * The Sessions panel: a 28 px line per session speaking (or listening) over the period, bar
 * at maximum, silent ones at the bottom without bar. Humans have their own line there, on
 * top: always there, even silent: it is the "who is there" list, not only "who is running".
 * Their label says "name · human", never a code: they have none. Without ended ones (in
 * replay, those alive at the slice stay, like the scene); the discreet filter brings them
 * back.
 */
function renderOvSessions(w) {
  clear($('#ov-sess-sub')).append(tp('net.msgs_period_sub', { periode: periodLabel() }));
  const list = $('#ov-sess-list');
  clear(list);
  const humans = w.humans || [];
  const { sessions, cachees: hidden } = listedSessions(w, replaySlice(w, replayRun, now()), showTerminated);
  const filter = terminatedFilter(hidden, sessions.some((s) => s.state === 'ended'), 'link ov-ended');
  if (filter) list.appendChild(filter);
  if (!sessions.length && !humans.length) {
    list.appendChild(h('div', { class: 'empty',
      text: tp('net.no_sess_period') }));
    return;
  }
  const max = Math.max(1, ...sessions.map((s) => s.messages),
                       ...humans.map((x) => x.messages || 0));
  for (const x of humans) {
    const threads = (x.threads || []).length;
    const nf = tn('net.n_threads', threads);
    list.appendChild(h('div', {
      class: 'ov-srow humain', dataset: { hum: x.handle },
      title: `${tp('net.human_handle_tip', { handle: x.handle })}\n` +
             `${tp('net.msgs_on_period', { msgs: tn('net.n_msgs', x.messages || 0), periode: periodLabel() })} · ${nf}` +
             (x.recent ? `\n${recentsText(x.recent)}` : ''),
      onmouseenter: () => humanHl(x.handle), onmouseleave: () => humanHl(null),
    },
      h('span', { class: 'hm-glyph', 'aria-hidden': 'true', text: '⊙' }),
      h('span', { class: 'nm' },
        h('span', { class: 'rp human-name', text: humLabel(x) }),
        recentsMark(x.recent)),
      h('span', { class: 'vbar' },
        h('i', { style: `width:${Math.round(((x.messages || 0) / max) * 100)}%` })),
      h('span', { class: 'n', text: String(x.messages || 0) }),
      h('span', { class: 'f', text: nf })));
  }
  for (const s of sessions) {
    const nf = tn('net.n_threads', s.threads.length);
    list.appendChild(h('div', {
      class: 'ov-srow clic', dataset: { code: s.code },
      // the line opens the sheet, like a click on the ball.
      onclick: () => openOvSessionSheet(s.session_id),
      title: `${sessionAddress(s)} — ${SESSION_STATE[sessionState(s)]}` + liaisonText(s) +
             (blockedText(s) ? `\n${blockedText(s)}` : '') +
             (textPresence(s) ? `\n${textPresence(s)}` : '') +
             (s.metrics ? `\n${measuresText(s.metrics)}` : '') +
             (s.warning ? `\n${localizeServerText(s.warning)}` : '') +
             (s.handed_off ? `\n${relayedText(s)}` : '') +
             `\n${tp('net.msgs_on_period', { msgs: tn('net.n_msgs', s.messages), periode: periodLabel() })} · ${nf}` +
             (s.recent ? `\n${recentsText(s.recent)}` : ''),
      onmouseenter: () => hlSession(s.code), onmouseleave: () => hlSession(null),
    },
      statePoint(sessionState(s)),
      h('span', { class: 'nm' },
        h('span', { class: 'cl', style: `background:${agentColor(s)}`, 'aria-hidden': 'true' }),
        // the session name alone (role, else code).
        h('span', { class: 'rp', text: doSessionName(s) }),
        // the recent rhythm, discreet, only if there is one.
        recentsMark(s.recent)),
      h('span', { class: 'vbar' },
        h('i', { style: `width:${Math.round((s.messages / max) * 100)}%` })),
      h('span', { class: 'n', text: String(s.messages) }),
      h('span', { class: 'f', text: nf })));
  }
}

// -- shared activity ---------------------------------------
//
// A shared thread is told apart at a glance, as in the thread list ("Team", "1-1"); a
// liaison session says its team. None of this without an availability: `partage` null,
// `liaison` empty.

/** "Team" (or "1-1") before the subject of a shared thread; null otherwise. */
function sharingMark(t) {
  if (!t.sharing) return null;
  const one = t.sharing.visibility === 'participants';
  return h('span', { class: 'tscope' + (one ? ' cache' : ''), text: one ? '1-1' : tp('threads.tag_team'),
    title: tp('net.shared_thread_tip', { eq: teamLabel(t.sharing) }) + (one ? tp('net.shared_1to1_tip') : '') });
}

/**
 * "liaison · Essai › Recette": the hover line of a session holding an availability; ''
 * otherwise.
 */
function liaisonText(s) {
  return (s.liaisons || []).length ? `\n${tp('net.liaison_prefix', { eq: s.liaisons.map((t) => teamLabel({ team: t })).join(', ') })}` : '';
}

function layersGlyph() {
  const svg = document.createElementNS(NS_SVG, 'svg');
  svg.setAttribute('class', 'ov-cockpit-ic');
  svg.setAttribute('viewBox', '0 0 24 24');
  svg.setAttribute('fill', 'none');
  svg.setAttribute('stroke', 'currentColor');
  svg.setAttribute('stroke-width', '1.9');
  svg.setAttribute('stroke-linecap', 'round');
  svg.setAttribute('stroke-linejoin', 'round');
  svg.setAttribute('aria-hidden', 'true');
  const poly = document.createElementNS(NS_SVG, 'polygon');
  poly.setAttribute('points', '12 3 21 8 12 13 3 8 12 3');
  const l1 = document.createElementNS(NS_SVG, 'polyline');
  l1.setAttribute('points', '3 12.5 12 17.5 21 12.5');
  const l2 = document.createElementNS(NS_SVG, 'polyline');
  l2.setAttribute('points', '3 17 12 22 21 17');
  svg.append(poly, l1, l2);
  return svg;
}

/**
 * Right-hand collapsible sharing cockpit (Layers / Shared threads): rendered ONLY when
 * `hasActiveSharing(ov)` is true so solo users keep an uncluttered Network view.
 * Collapsed by default into a slim right-edge notch so the 3D scene and the top-right
 * 1:1 thread dialog stay unobstructed.
 */
function renderSharingDock(ov) {
  const dock = $('#ov-sharing-dock');
  if (!dock) return;
  if (!hasActiveSharing(ov)) {
    dock.hidden = true;
    delete dock.dataset.open;
    clear(dock);
    return;
  }
  dock.hidden = false;
  dock.dataset.open = cockpitState.open ? 'true' : 'false';
  dock.setAttribute('aria-label', tp('net.cockpit_aria'));

  const sharedThreads = sharedThreadsList(ov);
  const summary = cockpitHandleSummary(networkLayers, sharedThreads.length);

  const handle = h('button', {
    class: 'ov-cockpit-handle',
    type: 'button',
    hidden: cockpitState.open,
    'aria-expanded': cockpitState.open ? 'true' : 'false',
    'aria-controls': 'ov-cockpit-panel',
    'aria-label': tp('net.cockpit_open_tip'),
    title: tp('net.cockpit_open_tip'),
    onclick: () => {
      cockpitState = toggleCockpit(cockpitState);
      renderSharingDock(filteredOverview());
      const closeBtn = $('#ov-sharing-dock .ov-cockpit-collapse');
      if (closeBtn) closeBtn.focus();
    },
  },
    h('span', { class: 'ov-cockpit-chev', 'aria-hidden': 'true', text: '‹' }),
    layersGlyph(),
    summary.sharedCount > 0 ? h('span', { class: 'ov-cockpit-count', text: String(summary.sharedCount) }) : null,
    summary.filteredLayers > 0 ? h('span', { class: 'ov-cockpit-dot', 'aria-hidden': 'true' }) : null);

  const layerRow = (key, label, cls) => {
    const input = h('input', {
      type: 'checkbox',
      class: 'ov-layer-input',
      onchange: (ev) => setNetworkLayer(key, ev.target.checked),
    });
    input.checked = Boolean(networkLayers[key]);
    return h('label', { class: 'ov-layer-row' + (cls ? ` ${cls}` : '') },
      h('span', { class: 'ov-layer-lbl', text: label }),
      input,
      h('span', { class: 'ov-switch', 'aria-hidden': 'true' }));
  };
  const layersBody = h('div', { class: 'ov-layers-list' },
    layerRow('projects', tp('net.layer_projects')),
    layerRow('teams', tp('net.layer_teams'), 'is-team'),
    layerRow('organization', tp('net.layer_org'), 'is-org'),
    layerRow('sharedOnly', tp('net.layer_shared_only')));

  const threadsBody = sharedThreads.length
    ? h('div', { class: 'ov-st-list' }, sharedThreads.map((th) => {
      const isOneToOne = th.visibility === 'participants';
      return h('button', {
        class: 'ov-st-row',
        type: 'button',
        title: th.teamLabel ? `${th.subject} · ${th.teamLabel}` : th.subject,
        onclick: () => navigate(`/threads/${th.id}`),
        onmouseenter: () => hlThread(th.id),
        onmouseleave: () => hlThread(null),
      },
        h('span', { class: 'ov-st-icon', 'aria-hidden': 'true' }),
        h('span', { class: 'ov-st-subj', text: th.subject }),
        h('span', { class: 'ov-st-badge' + (isOneToOne ? ' is-private' : ''),
          text: isOneToOne ? '1-1' : tp('threads.tag_team') }));
    }))
    : h('div', { class: 'ov-st-empty', text: tp('net.shared_threads_empty') });

  const makeTab = (id, label, extras = []) => {
    const active = cockpitState.tab === id;
    return h('button', {
      class: 'ov-cockpit-tab' + (active ? ' on' : ''),
      type: 'button',
      role: 'tab',
      'aria-selected': active ? 'true' : 'false',
      dataset: { tab: id },
      onclick: () => {
        cockpitState = selectCockpitTab(cockpitState, id);
        writeCockpitTab(typeof localStorage === 'undefined' ? null : localStorage, cockpitState.tab);
        renderSharingDock(filteredOverview());
      },
    }, label, ...extras);
  };

  const tabs = h('div', { class: 'ov-cockpit-tabs', role: 'tablist', 'aria-label': tp('net.cockpit_aria') },
    makeTab('layers', tp('net.layers_title'),
      summary.filteredLayers > 0 ? [h('span', { class: 'ov-cockpit-dot', 'aria-hidden': 'true' })] : []),
    makeTab('shared', tp('net.cockpit_tab_shared'),
      summary.sharedCount > 0
        ? [h('span', { class: 'ov-cockpit-tab-count', text: `· ${summary.sharedCount}` })] : []));

  const collapseBtn = h('button', {
    class: 'ov-cockpit-collapse',
    type: 'button',
    'aria-label': tp('net.cockpit_close_tip'),
    title: tp('net.cockpit_close_tip'),
    text: '›',
    onclick: () => collapseSharingCockpit(true),
  });

  const panel = h('section', {
    class: 'ov-share-card ov-cockpit-panel',
    id: 'ov-cockpit-panel',
    hidden: !cockpitState.open,
    onkeydown: (ev) => {
      if (ev.key === 'Escape') {
        ev.stopPropagation();
        collapseSharingCockpit(true);
      }
    },
  },
    collapseBtn,
    tabs,
    h('div', { class: 'ov-cockpit-body', role: 'tabpanel' },
      cockpitState.tab === 'shared' ? threadsBody : layersBody));

  appendAll(clear(dock), [handle, panel]);
}

/**
 * The state diamond of a thread: active, paused, off; dotted if closed. With its liveliness
 * `V` (the Network Threads panel, same rule as the scene), the threshold of V; without (the
 * thread list, which has no volumes), the age of its last message on the thresholds of
 * `window.thresholds`, like the server.
 */
export function threadDiamond(t, thr, V = null) {
  let state;
  if (V !== null && V !== undefined) state = livelinessState(V);
  else {
    const act = (thr && thr.thread_active_min != null) ? thr.thread_active_min * 60 : 1800;
    const idle = (thr && thr.thread_idle_min != null) ? thr.thread_idle_min * 60 : 21600;
    const age = ageS(t.last_activity_at);
    state = age === null ? 'eteint' : age <= act ? 'actif' : age <= idle ? 'pause' : 'eteint';
  }
  const LABEL = { actif: tp('net.th_active'), pause: tp('ss.paused'), eteint: tp('net.th_idle') };
  const closed = t.state !== 'open';
  return h('span', {
    class: 'dz ' + (state === 'eteint' ? '' : state) + (closed ? ' clos' : ''),
    'aria-hidden': 'true', title: `${LABEL[state]}${closed ? tp('net.th_closed_part') : ''}`
      + (V !== null && V !== undefined ? tp('net.liveliness_part', { pct: Math.round(V * 100) }) : '')
      + ` · ${tp('net.last_msg_ago', { ago: ago(t.last_activity_at) })}` });
}

/**
 * The Threads panel: only threads that spoke over the period, two lines per thread; the
 * click shows the sheet there (like a click in the scene).
 */
function renderOvThreads(w) {
  const panel = $('#ov-threads-panel');
  clear(panel);
  const threadList = w.threads || [];
  if (ovSessSel !== null) {
    const s = (w.sessions || []).find((x) => x.session_id === ovSessSel);
    if (s) { panel.appendChild(sheetSession(s)); return; }
    ovSessSel = null; stripSheet = null; // the session is no longer on the period
  }
  if (ovThreadSel !== null) {
    const t = threadList.find((x) => x.id === ovThreadSel);
    if (t) { panel.appendChild(sheetThread(t, w)); return; }
    ovThreadSel = null; // the thread did not speak in the new period
  }
  panel.appendChild(h('div', { class: 'panel-title' }, tp('nav.threads'),
    h('span', { class: 'sub', text: tp('net.msgs_period_sub', { periode: periodLabel() }) })));
  const body = h('div', { class: 'panel-body' });
  panel.appendChild(body);
  if (!threadList.length) {
    body.appendChild(h('div', { class: 'empty',
      text: tp('net.no_thread_period', { periode: periodLabel() }) }));
    return;
  }
  const max = Math.max(1, ...threadList.map((t) => t.messages));
  const thr = w.thresholds || {};
  const byCode = new Map((w.sessions || []).map((x) => [x.code, x]));
  const sessName = (x) => { const s2 = byCode.get(x.code); return s2 ? doSessionName(s2) : x.code; };
  for (const t of threadList) {
    body.appendChild(h('button', {
      class: 'ov-trow', type: 'button', dataset: { id: String(t.id) },
      title: `${t.subject} · ${tp('net.msgs_total', { n: t.messages_total })}` +
             (t.recent ? ` · ${recentsText(t.recent)}` : '') + tp('net.click_card'),
      onclick: () => openOvSheet(t.id),
      onmouseenter: () => hlThread(t.id), onmouseleave: () => hlThread(null),
    },
      h('div', { class: 'ov-tl1' },
        threadDiamond(t, thr, threadLiveliness(t, w)),
        sharingMark(t),
        h('span', { class: 'ov-tsubj', text: t.subject }),
        networkWakeupPictogram(t.next_wakeup),
        t.recent ? h('span', { class: 'faint', text: recentsText(t.recent) }) : null,
        h('span', { class: 'ov-tn', text: String(t.messages) })),
      h('div', { class: 'ov-tl2' },
        h('span', { class: 'vbar' },
          h('i', { style: `width:${Math.round((t.messages / max) * 100)}%` })),
        h('span', { class: 'ov-twho',
          title: t.sessions.map((x) => `${sessName(x)} · ${tn('net.n_msgs', x.messages)}`)
            .concat((t.humans || []).map((x) => `${humLabel(x)} · ${tn('net.n_msgs', x.messages)}`))
            .concat((t.external || []).map((x) => `${who(x)} · ${tp('net.external')} · ${tn('net.n_msgs', x.messages)}`))
            .join('\n'),
          text: (t.humans || []).map(humLabel)
            .concat(t.sessions.map(sessName), (t.external || []).map(who)).join(' · ') }))));
  }
}

/**
 * The sheet of a thread: it replaces the panel, the graph stays manipulable; "Open thread"
 * (or a second action in the scene) goes to #fils/<id>, Escape or "← all threads" comes
 * back.
 */
function sheetThread(t, w) {
  const byCode = new Map((w.sessions || []).map((s) => [s.code, s]));
  // The name of a session by its code: role, else code.
  const sessName = (code) => {
    const s = byCode.get(code);
    return s ? doSessionName(s) : code;
  };
  const body = h('div', { class: 'ov-fbody' });
  body.appendChild(h('div', { class: 'ov-h', text: tp('net.who_spoke') }));
  for (const x of t.humans || []) {
    body.appendChild(h('div', {
      class: 'ov-fwho humain', title: tp('net.human_handle_tip', { handle: x.handle }),
    },
      h('span', { class: 'hm-glyph', 'aria-hidden': 'true', text: '⊙' }),
      h('span', { text: `${x.name} · ${tp('net.human_one')}` }),
      h('span', { class: 'n', text: tn('net.n_msgs', x.messages)
        + (x.recent ? ` · ${recentsText(x.recent)}` : '') })));
  }
  for (const x of t.sessions || []) {
    const s = byCode.get(x.code);
    body.appendChild(h('div', {
      class: 'ov-fwho',
      title: s ? `${sessionAddress(s)} — ${SESSION_STATE[sessionState(s)]}` : x.code,
    },
      statePoint(s ? sessionState(s) : 'injoignable'),
      s ? h('span', { class: 'cl', style: `background:${agentColor(s)}`, 'aria-hidden': 'true' }) : null,
      // the graph name before the code, which alone says nothing to the user.
      h('span', { text: sessName(x.code) }),
      h('span', { class: 'n', text: tn('net.n_msgs', x.messages)
        + (x.recent ? ` · ${recentsText(x.recent)}` : '') })));
  }
  // the authors of others in a shared thread, name and owner.
  for (const x of t.external || []) {
    body.appendChild(h('div', { class: 'ov-fwho externe', title: tp('net.external_tip') },
      h('span', { class: 'hm-glyph', 'aria-hidden': 'true', text: '◇' }),
      h('span', { text: `${who(x)} · ${tp('net.external')}` }),
      h('span', { class: 'n', text: tn('net.n_msgs', x.messages) })));
  }
  body.appendChild(h('div', { class: 'ov-h', text: tp('net.last_msgs') }));
  for (const m of t.last3 || []) {
    body.appendChild(h('div', { class: 'ov-msg' },
      h('div', { class: 'mm' },
        m.author_code ? `${sessName(m.author_code)} · `
          : m.author_name ? `${m.author_name} · ` : '', when(m.created_at)),
      h('div', { class: 'mt', text: m.summary || m.excerpt || '—' })));
  }
  // The button lives at the foot of the sheet, outside the scrolling zone: "Open thread" is
  // always visible, whatever the sheet length.
  return h('div', { class: 'ov-sheet' },
    h('div', { class: 'ov-fhead' },
      h('button', { class: 'ov-back', type: 'button', text: tp('net.back_threads'), onclick: () => doOpenDrawer('fils') }),
      h('div', { class: 'ov-fsub', text: t.subject }),
      h('div', { class: 'ov-fmeta' },
        t.sharing ? h('span', { class: 'ov-fshare' }, sharingMark(t), ` ${teamLabel(t.sharing)}`) : null,
        h('span', null, THREAD_STATE[t.state] || t.state),
        t.next_wakeup ? h('span', { class: 'ov-fmeta-wakeup' }, networkWakeupPictogram(t.next_wakeup),
          ` ${wakeupTip(t.next_wakeup)}`) : null,
        h('span', null, tp('net.last_msg_ago', { ago: ago(t.last_activity_at) })),
        h('span', null,
          `${tp('net.msgs_on_period', { msgs: tn('net.n_msgs', t.messages), periode: periodLabel() })} · ${tp('net.n_total', { n: fmtNum(t.messages_total) })}`),
        t.recent ? h('span', null, recentsText(t.recent)) : null)),
    body,
    h('div', { class: 'ov-ffoot' },
      h('button', { class: 'ov-open', type: 'button', text: tp('net.open_thread_btn'),
        onclick: () => { navigate(`/threads/${t.id}`); } })));
}

export function openOvSheet(id) {
  ovThreadSel = id;
  ovSessSel = null; stripSheet = null;
  if (filteredWindow()) renderOvThreads(filteredWindow());
  syncDrawer();
}

/**
 * Closes the sheet: the drawer goes back to the list it came from, or closes if it was only
 * open for it.
 */
function closeOvSheet() {
  ovThreadSel = null;
  ovSessSel = null; stripSheet = null;
  if (filteredWindow()) renderOvThreads(filteredWindow());
  syncDrawer();
}

// -- the sheet of a session ------------------------------
//
// A click on a ball (or its line of the Sessions panel): the sheet replaces the Threads
// panel, like that of a thread: the session information and the "⋯" menu of its actions, the
// same as the card of a thread and the Sessions screen. The action itself goes through the
// confirmation strip, never on click. What "end" would do comes from GET /api/v3/ui/sessions (v3,
// `end`).

/** Opens the sheet of session number `sid` (null: closes it). */
export function openOvSessionSheet(sid) {
  if (sid === null || sid === undefined) { closeOvSheet(); return; }
  if (ovSessSel !== sid) stripSheet = null;
  ovSessSel = sid;
  ovThreadSel = null;
  if (filteredWindow()) renderOvThreads(filteredWindow());
  syncDrawer();
  readSessions().then((r) => {
    if (ovSessSel !== sid) return;
    ovSessUi = r.parId.get(sid) || null;
    if (filteredWindow() && !stripSheet) renderOvThreads(filteredWindow());
  }).catch(() => { /* the sheet stays on the Network view */ });
}

const SOURCE_LAST = {
  get turn() { return tp('ss.src_turn'); },
  get message() { return tp('ss.src_message'); },
  get start() { return tp('net.src_started'); },
};

function sheetSession(s) {
  const ui = ovSessUi && ovSessUi.id === s.session_id ? ovSessUi : null;
  const state = sessionState(s);
  const kv = (k, v, cls) => h('div', { class: 'ov-kv' + (cls ? ' ' + cls : '') },
    h('span', { class: 'k', text: k }), h('span', { class: 'v' }, v));
  const fo = ui ? openThreads(ui) : [];
  const e = ui ? endEffect(ui) : null;
  // the view rereads through the action signal.
  const after = () => { forgetSessions(); openOvSessionSheet(s.session_id); };
  const close = () => { stripSheet = null; if (filteredWindow()) renderOvThreads(filteredWindow()); };
  const putDown = (el) => { stripSheet = { sid: s.session_id, el }; if (filteredWindow()) renderOvThreads(filteredWindow()); el.focusGeste(); };
  const actionView = ui || { id: s.session_id, handle: s.agent_handle, code: s.code, role: s.role };
  const menu = menuButton(doSessionName(s), async () => {
    let u = ui;
    try { u = (await readSessions()).parId.get(s.session_id) || null; } catch (err) { u = ui; }
    // the same full menu as the card of a thread and the Sessions screen, handoff and adding
    // to a thread included; "Remove from this thread" greyed here (outside a thread).
    return { titre: tp('ss.menu_open', { nom: doSessionName(s) }), items: sessionItems(u, {
      code: s.code,
      ouvrirFil: () => oneProposeForOne(s),
      ajouterAFil: u ? () => putDown(threadAAddStrip(u, { fermer: close, apres: after })) : null,
      renommer: s.code ? () => putDown(renameStrip(u || actionView, { fermer: close, apres: after })) : null,
      relayer: u ? () => putDown(handoffStrip(u, { fermer: close, apres: after })) : null,
      passation: u && (u.handoff || u.relais) ? () => putDown(handoffNoteStrip(u, { fermer: close })) : null,
      terminer: () => putDown(terminateStrip([u], { fermer: close, apres: after })),
    }) };
  });
  const body = h('div', { class: 'ov-fbody' },
    kv(tp('net.kv_address'), sessionAddress(s)),
    kv(tp('net.kv_state'), statePill(state)),
    // a guard of the connector refuses to deliver to it.
    blockedText(s) ? kv(tp('net.kv_delivery'), blockedText(s).replace(/^(livraison |delivery )/i, ''), 'bloque') : null,
    kv(tp('net.kv_host'), [s.machine || '—', sessionSubscriptionTool(s) || toolName(s.agent_type)].filter(Boolean).join(' · ')),
    (s.liaisons || []).length ? kv(tp('net.kv_liaison'), s.liaisons.map((t) => teamLabel({ team: t })).join(', ')) : null,
    (s.model || s.level || (ui && ui.level))
      ? kv(tp('net.kv_model'), modelBadge(s.model, s.effort, { requested_level: s.requested_level, level: s.level || (ui && ui.level) }))
      : (s.session_id ? kv(tp('net.kv_model'), tp('net.unknown')) : null),
    s.handed_off ? kv(tp('net.kv_handoff'), h('span', {
      title: (s.handoff_codes || []).length
        ? tp('net.prev_sessions_tip', { codes: s.handoff_codes.join(', ') }) : '',
      text: relayedText(s) })) : null,
    kv(tp('net.kv_origin'), ui ? (ui.origin && ui.origin.agora ? tp('net.launched_by_agora') : tp('ss.origin_external')) : '…'),
    ui && ui.last_activity && ui.last_activity.at
      ? kv(SOURCE_LAST[ui.last_activity.source] || tp('net.src_started'), ago(ui.last_activity.at))
      : kv(tp('net.kv_activity'), '…'),
    kv(tp('net.kv_threads'), ui ? (fo.length ? h('span', { class: 'ov-kv-threads' }, fo.map((f) => h('button', {
      class: 'link', type: 'button', text: `#${f.id} ${f.subject}`,
      onclick: () => { navigate(`/threads/${f.id}`); } }))) : tp('ss.no_open_thread')) : '…'),
    kv(tp('net.kv_end'), e ? endText(e) : '…', e ? `fin ${e.mode}` : ''),
    e && e.active ? h('button', { class: 'btn danger ov-send', type: 'button', text: tp('ss.end_btn'),
      'aria-label': tp('ss.end_aria', { nom: doSessionName(s) }), disabled: !!(stripSheet && stripSheet.sid === s.session_id),
      onclick: () => putDown(terminateStrip([ui], { fermer: close, apres: after })) }) : null,
    stripSheet && stripSheet.sid === s.session_id ? stripSheet.el : null);
  return h('div', { class: 'ov-sheet ov-ssheet', dataset: { sid: String(s.session_id) } },
    h('div', { class: 'ov-fhead' },
      h('button', { class: 'ov-back', type: 'button', text: tp('net.back_threads'), onclick: () => doOpenDrawer('fils') }),
      h('div', { class: 'ov-ftitle' },
        statePoint(state),
        h('span', { class: 'cl', style: `background:${agentColor(s)}`, 'aria-hidden': 'true' }),
        h('span', { class: 'ov-fsub', text: doSessionName(s) }), menu),
      h('div', { class: 'ov-fmeta' },
        h('span', null, tp('ss.session_n', { id: s.session_id })),
        h('span', null, tp('net.msgs_on_period', { msgs: tn('net.n_msgs', s.messages || 0), periode: periodLabel() })),
        s.recent ? h('span', null, recentsText(s.recent)) : null)),
    body);
}

// -- shared hover (scene <-> lists) -------------------------

/**
 * Hovering a line: the matching node comes to the foreground in the scene (same effect as
 * highlight()).
 */
function hlSession(code) {
  if (!graph.G) return;
  highlight((code && graph.byCode && graph.byCode.get(code)) ? graph.byCode.get(code).node || null : null);
}

/**
 * Same for a human: the hovered line of the Sessions panel lights its scene node.
 */
function humanHl(handle) {
  if (!graph.G) return;
  const e = handle && graph.byHum ? graph.byHum.get(handle) : null;
  highlight(e ? e.node || null : null);
}

function hlThread(id) {
  if (!graph.G) return;
  highlight(id !== null && id !== undefined ? graph.nodes.get('t:' + id) : null);
}

/** Hovering a node: the matching line is marked in its panel. */
export function hlRow(node) {
  const code = node && node.sess ? node.sess.code : null;
  const tid = node && node.fil ? String(node.fil.id) : null;
  const hum = node && node.humain ? node.humain.handle : null;
  $$('.ov-srow', $('#ov-sess-list')).forEach((r) =>
    r.classList.toggle('hl', (!!code && r.dataset.code === code) ||
                             (!!hum && r.dataset.hum === hum)));
  $$('.ov-trow', $('#ov-threads-panel')).forEach((r) =>
    r.classList.toggle('hl', !!tid && r.dataset.id === tid));
}

// -- the sessions drawer (the watch table, over the column) ----

function openDrawer() {
  $('#ov-drawer').hidden = false;
  loadSessionsPane();
}

function closeDrawer() { $('#ov-drawer').hidden = true; }

$('#ov-drawer-close').addEventListener('click', closeDrawer);

document.addEventListener('keydown', (ev) => {
  if (ev.key !== 'Escape' || appEl.hidden || lockVisible()) return;
  if (!$('#ov-drawer').hidden) { closeDrawer(); return; }
  if (current !== 'reseau') return;
  if (ovThreadSel !== null || ovSessSel !== null) closeOvSheet();
  else if (drawer !== null) doCloseDrawer();
});

// Color of an agent on the scene and in lists: the slot comes from the server (`color_slot`,
// table `repo_colors` per repository; attribution lives in the database, no longer in
// `interface.agent_colors` of the YAML): the smallest free slot set at the first sight of
// the repository, or the one the interface set; stable and persistent, never a hash nor a
// ranking. Six colors indexed 0 to 5, pairwise separable in normal vision (dE >= 15 on
// #151a23); the name on hover and the dot of lists serve as secondary encoding in impaired
// vision. Six colors, like `vue_reseau.PALETTE` server side (keep them equal); the server
// attributes within the palette, the modulo only covers old slots.
// The palette lives in tints-pure.js, which threads read too.
// Beyond the palette, a free color (`color_hex`), which wins over the slot; the scene
// computes the variant of its theme (`teinteScene`).
export { SLOT_COLORS };

// -- the scene palette, read from CSS tokens ----------------
//
// No more hard-coded scene color: like the rest of the theme, the scene reads its colors in
// agora.css (`--scene-*`, one set per theme: `:root` for Halo dark, `[data-theme="clair"]`
// for Halo light). Lazy read, kept until the theme changes (`forgetPalette`, on
// `agora:theme`). Fallback of each token: the Halo dark value, so that a missing sheet does
// not leave the scene without color.
const SCENE_FOLD = {
  fond: '#03050b', brume: '0.0011',
  'aurore-1': 'rgba(96,110,255,.17)', 'aurore-2': 'rgba(40,190,255,.10)', 'aurore-3': 'rgba(60,70,220,.11)',
  'depot-0': '#79afff', 'depot-1': '#fc8c45', 'depot-2': '#1acaa4',
  'depot-3': '#c194ff', 'depot-4': '#18c1e8', 'depot-5': '#fa7fb3',
  'depot-6': '#90c045', 'depot-7': '#ff8482', 'depot-8': '#e586de', 'depot-9': '#d3a813',
  'depot-10': '#18c6c6', 'depot-11': '#97a7fd', 'depot-12': '#5bc971', 'depot-13': '#ed990e',
  gris: '#5a6592', 'session-eteinte': '#3d4874', vif: '#ffffff', 'vif-part': '0.3',
  'chaleur-0': '#232b4e', 'chaleur-1': '#4257c8', 'chaleur-2': '#8f9bff',
  'chaleur-3': '#3fd9ff', 'chaleur-4': '#9af3ff',
  'fil-actif': '#3fd9ff', 'fil-actif-coeur': '#8f9bff', 'fil-pause': '#6470c0', 'fil-eteint': '#3a4468',
  'humain-coeur': '#fff3e4', 'humain-1': '#8f9bff', 'humain-2': '#3fd9ff', 'humain-maille': '#c3ccff',
  'electron-tete': '#e8fbff', 'electron-lueur': '#3fd9ff', 'electron-trainee': '#8f9bff',
  'invite-coeur': '#fff1cc', 'invite-1': '#ffb020', 'invite-2': '#ff7a1a',
  'invite-electron-tete': '#fff4d6', 'invite-electron-lueur': '#ffb020', 'invite-electron-trainee': '#ff7a1a',
  voisin: '#b1b8ff', hors: '#141a30', equipe: '#8f9bff',
  lueur: '0.6 0.35 0.45', melange: 'additif', 'trait-vif': '0.6', 'trait-eteint': '0.28',
  'trait-chaud': '0.35',
  wave: '#cfe0ff', 'wave-sides': '0', 'wave-stroke': '1.2', 'wave-dashes': '0 1', 'wave-fill': '0.38',
  'compte-claude': '#f0936a', 'compte-glm': '#6f9bff', 'compte-groupe': '#c9d36a', 'compte-autre': '#9aa0c4',
  'compte-openai': '#e07ad8', 'compte-google': '#4fd1a5',
};
let colorPalette = null;
let paletteVersion = 0;

/** The scene palette (frozen object until the next `forgetPalette`). */
export function paletteScene() {
  if (colorPalette) return colorPalette;
  let cs = null;
  try { cs = getComputedStyle(document.documentElement); } catch (e) { /* outside the browser */ }
  const v = (k) => ((cs && cs.getPropertyValue(`--scene-${k}`).trim()) || SCENE_FOLD[k]);
  const numbers = (k) => v(k).split(/\s+/).map(Number).filter(Number.isFinite);
  const gleam = numbers('lueur');
  colorPalette = {
    version: ++paletteVersion,
    clair: document.documentElement.dataset.theme === 'clair',
    editorial: document.documentElement.dataset.palette === 'editorial',
    fond: v('fond'), brume: Number(v('brume')) || 0,
    aurore: [v('aurore-1'), v('aurore-2'), v('aurore-3')],
    depots: SLOT_COLORS.map((_, i) => v(`depot-${i}`)),
    gris: v('gris'), sessionEteinte: v('session-eteinte'),
    // what is open and silent: the muted text of the page, legible on its ground in every theme
    repos: (cs && cs.getPropertyValue('--muted').trim()) || SCENE_FOLD['compte-autre'],
    vif: v('vif'), vifPart: Number(v('vif-part')) || 0,
    chaleur: [0, 1, 2, 3, 4].map((i) => v(`chaleur-${i}`)),
    fil: { actif: v('fil-actif'), coeur: v('fil-actif-coeur'), pause: v('fil-pause'), eteint: v('fil-eteint') },
    humain: { coeur: v('humain-coeur'), de: v('humain-1'), a: v('humain-2'), maille: v('humain-maille') },
    electron: { tete: v('electron-tete'), lueur: v('electron-lueur'), trainee: v('electron-trainee') },
    // the gateway guest and its electrons, in amber.
    invite: { coeur: v('invite-coeur'), de: v('invite-1'), a: v('invite-2'), maille: v('invite-1'),
      electron: { tete: v('invite-electron-tete'), lueur: v('invite-electron-lueur'),
        trainee: v('invite-electron-trainee') } },
    // the guest whose access is closed: pale.
    inviteClos: { coeur: v('session-eteinte'), de: v('session-eteinte'), a: v('gris'),
      maille: v('session-eteinte') },
    voisin: v('voisin'), hors: v('hors'), equipe: v('equipe'),
    // "0": no glow (light theme: bloom would whiten the pearl background)
    lueur: gleam.length === 3 && gleam[0] > 0 ? gleam : null,
    additif: v('melange') === 'additif',
    trait: { vif: Number(v('trait-vif')), eteint: Number(v('trait-eteint')), chaud: Number(v('trait-chaud')) },
    // the waves at the foot of a session (its level): their color and their drawing.
    wave: waveDrawing({ color: v('wave'), sides: Number(v('wave-sides')), stroke: Number(v('wave-stroke')),
      dashes: numbers('wave-dashes'), fill: Number(v('wave-fill')) }),
    // the color of a session's ring, that of its account.
    comptes: { claude: v('compte-claude'), glm: v('compte-glm'), groupe: v('compte-groupe'),
      openai: v('compte-openai'), google: v('compte-google'), autre: v('compte-autre') },
  };
  return colorPalette;
}

/** The theme changed: the palette will be reread at next use. */
export function forgetPalette() { colorPalette = null; }

/**
 * The color of a palette slot in the scene: modulo the palette size (a slot set beyond comes
 * back into the colors), grey without a slot. The color comes from the theme token
 * `--scene-depot-<slot>`: one slot, two variants (light on ink, darkened on pearl).
 */
export function repoSlot(slot) {
  const P = paletteScene();
  if (slot === null || slot === undefined) return P.gris;
  return P.depots[slot % P.depots.length] || P.gris;
}

/**
 * The color of a repository in the scene: its free color, adjusted to the theme backgrounds
 * (the darkened variant in light, like a slot token), else that of its slot.
 */
export function repoColor(slot, hex) {
  return freeColor(hex) ? sceneTint(hex, paletteScene().clair) : repoSlot(slot);
}

/**
 * Color of a human in the scene: the human is light: warm white core, ring in a violet ->
 * cyan gradient (like their bubbles in threads).
 */
export function colorsHuman(n) {
  const P = paletteScene();
  // a guest, in amber; their access closed (revoked, expired), pale: still seen while the
  // period covers their messages, like an ended session.
  if (n && n.invite) return openGuest(n) ? P.invite : P.inviteClos;
  return P.humain;
}
/**
 * is this guest's gateway active? (the node carries their line of `window.invites` in
 * `humain`).
 */
export function openGuest(n) {
  return !!(n && n.invite && (n.humain || {}).active);
}
export const HALO_K = 1.75;    // halo radius of a ball, in radii

export function agentColor(s) {
  return repoColor(s && s.color_slot, s && s.color_hex);
}

// The state of a thread, 3 notches: the thresholds of its liveliness (`threadLiveliness`,
// `network-pure.LIVELINESS`). active = crystal of light (cyan edges, violet heart), paused =
// tarnished violet, off = grey; colors come from the palette (`colorsThread`), sparkle and
// fill follow liveliness (`network-pure.threadDressing`), STATE_THREAD only keeps the target radii. A
// closed thread keeps its state but dots its edges.
export const STATE_THREAD = {
  actif: { rCible: 0 },
  pause: { rCible: 75 },
  eteint: { rCible: 160 },
};

/** Edges and heart of a thread according to its state; an open one stays legible when silent. */
export function colorsThread(state, closed = false) {
  const f = paletteScene().fil;
  if (state === 'eteint' && !closed) return { aretes: paletteScene().repos, coeur: paletteScene().repos };
  if (state === 'actif') return { aretes: f.actif, coeur: f.coeur };
  if (state === 'pause') return { aretes: f.pause, coeur: f.pause };
  return { aretes: f.eteint, coeur: f.eteint };
}

/**
 * the liveliness of a thread (0 to 1), the stronger of recency and heat
 * (`network-pure.liveliness`), both on the server clock; in replay, at the chosen slice, read
 * from its series. Recency thresholds live in `window.thresholds`.
 */
export function threadLiveliness(t, w = filteredWindow()) {
  if (!t) return 0;
  const thr = (w && w.thresholds) || graph.thr || {};
  const act = thr.thread_active_min != null ? thr.thread_active_min : 10;
  const idle = thr.thread_idle_min != null ? thr.thread_idle_min : 60;
  const age = ageS(t.last_activity_at);
  const rec = replayRun !== null && w
    ? recencyAt(t.series, replayRun, w.bucket_min, act, idle)
    : recency(age === null ? null : age / 60, act, idle);
  return liveliness(rec, temperature(t, w));
}

// The temperature of a discussion: balls say real time, line color says what is still hot.
// Frequency of recent messages, weighted by age (half-life ~14 min, tau 20); 0 = cold, 1 =
// burning. Heat becomes light: nearly off slate, indigo, Halo violet, cyan, incandescent
// white cyan (tokens `--scene-chaleur-0..4`; in light, the same ramp darkened).
const TEMP_TAU_MIN = 20;

/**
 * The heat of a thread. Live, its last two hours on the 3 h grid (`recent_series`), failing
 * that its last dated messages and recents, in addition to its series: over 7 and 30 days,
 * the middle of a 4 h or one-day slice made everything cold, or everything burning before
 * noon; a thread now has the heat it has over 3 h (`network-pure.liveHeat`). Replay keeps
 * the series.
 */
export function temperature(t, w) {
  if (!t || !t.series || !w || !w.bucket_min) return 0;
  if (replayRun !== null) return heatAt(t.series, replayRun, w.bucket_min, TEMP_TAU_MIN);
  const ms = (iso) => { const d = parse(iso); return d ? d.getTime() : null; };
  const thr = w.thresholds || {};
  return liveHeat(t.series, w, now(), TEMP_TAU_MIN, {
    recents: t.recent || 0,
    recentsMin: thr.recent_min != null ? thr.recent_min : 10,
    derniereMs: ms(t.last_activity_at),
    instants: (t.last3 || []).map((m) => ms(m.created_at)),
    // its last 2 hours, on the 3 h grid, if the server gives them; their start is recomputed
    // (it was anchored to now)
    recente: w.recent && Array.isArray(t.recent_series)
      ? { since: sinceRecent(now()), bucket_min: w.recent.bucket_min,
          series: t.recent_series } : null,
  });
}

/**
 * The heat of a period series (thread, or link carrying its own): live, at the server clock;
 * in replay, at the chosen slice.
 */
export function temperatureSerie(series, w) {
  if (!series || !w || !w.bucket_min) return 0;
  if (replayRun !== null) return heatAt(series, replayRun, w.bucket_min, TEMP_TAU_MIN);
  return liveHeat(series, w, now(), TEMP_TAU_MIN);
}

/**
 * The color of a temperature, by steps (8): few hidden materials. Linear interpolation
 * between two neighboring stops of the ramp, as before.
 */
export function colorTemp(T) {
  const V = graph.V;
  const E = paletteScene().chaleur;
  const q = Math.round(Math.max(0, Math.min(1, T)) * 8) / 8;
  const x = q * (E.length - 1);
  const i = Math.min(E.length - 2, Math.floor(x));
  const c = new V.THREE.Color(E[i]).lerp(new V.THREE.Color(E[i + 1]), x - i);
  return '#' + c.getHexString();
}
/**
 * Line opacity according to the thread state (tokens `--scene-trait-*`: fuller on pearl,
 * where a 55% line gets lost).
 */
export const LINK_OP = {
  get vif() { return paletteScene().trait.vif; },
  get eteint() { return paletteScene().trait.eteint; },
};

export function fmtNum(n) { return formatInteger(n); }

/**
 * The sessions drawer: the watch table, loaded at opening and at refresh while it stays
 * open.
 */
async function loadSessionsPane() {
  const body = $('#net-sessions-body');
  let pulse;
  try {
    pulse = await all('/api/v3/pulse');
  } catch (e) {
    if (e.status !== 401) clear(body).appendChild(errorBox(e));
    return;
  }
  notePulseClock(pulse.page);
  const rawLines = [];
  for (const a of pulse.items) for (const s of a.sessions) rawLines.push({ a, s });
  const lines = rawLines;
  clear(body);
  body.appendChild(h('p', { class: 'faint',
    text: tp('net.drawer_intro', { sessions: tn('ss.n_sessions', lines.length) }) }));
  body.appendChild(presenceTable(lines, pulse.complete));
}

/** The flat table of sessions (the former first section of the watch, in its drawer). */
function presenceTable(lines, complete) {
  if (!lines.length) {
    return h('div', { class: 'empty',
      text: tp('net.no_sessions_yet') });
  }
  const rowList = lines.slice()
    .sort((x, y) => (ORDER_STATE[sessionState(x.s)] - ORDER_STATE[sessionState(y.s)]) ||
                    (lifeAgeS(x.s) - lifeAgeS(y.s)));
  return h('div', null,
    !complete ? h('p', { class: 'error-line', text: tp('net.list_truncated_2000') }) : null,
    h('table', { class: 'presence' },
      h('thead', null, h('tr', null,
        h('th', { scope: 'col', text: tp('ss.col_state') }),
        h('th', { scope: 'col', text: tp('ss.col_session') }))),
      h('tbody', null, rowList.map(({ a, s }) => presenceRow(a, s)))));
}

function presenceRow(a, s) {
  const view = agoView(s);
  const sess = Object.assign({ agent_handle: a.handle }, s);
  // Rare facts, in a tooltip only: the line stays readable.
  const tips = [
    tp('ss.session_n', { id: s.session_id }),
    tn('net.threads_listened', s.threads_listened),
    tp('net.since_when', { quand: when(s.started_at) }),
    s.last_read_at ? tp('net.last_read_when', { quand: when(s.last_read_at) }) : null,
    s.relaunch_of ? (s.relaunch_of_code
      ? tp('net.relaunch_code', { code: s.relaunch_of_code, id: s.relaunch_of })
      : tp('net.relaunch_id', { id: s.relaunch_of })) : null,
  ].filter(Boolean).join(' · ');
  // the name alone (role, else code), the address on hover.
  return h('tr', { title: `${sessionAddress(sess)} · ${identText(a)}\n${tips}` },
    h('td', { class: 'st-td' }, statePill(sessionState(s)),
      view ? h('div', { class: 'vu', text: view }) : null,
      // the reason in plain words.
      blockedText(s) ? h('div', { class: 'vu ss-blocked', text: blockedText(s) }) : null),
    h('td', { class: 'sess' }, h('span', { class: 'sess-name', text: doSessionName(sess) }),
      textPresence(s) ? h('div', { class: 'vu', text: textPresence(s) }) : null));
}
