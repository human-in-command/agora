/*
 * Odea v2 — the user's interface, network.js:
 * the Network view orchestrator: period & overview polling, banner counters, drawer state,
 * shared scene<->list hover, heat/liveliness helpers, and unified public exports.
 *
 * Sub-modules:
 *  - `network-palette.js`: `--scene-*` CSS token palette and color resolvers
 *  - `network-timeline.js`: replayable bottom time strip and playback timer
 *  - `network-monitor.js`: below-900 px mobile activity monitor
 *  - `network-panels.js`: right drawer panels, sharing cockpit, detail sheets, presence table
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { tn, tp } from './i18n-pure.js';
import {
  $, $$, api, afterAction, appendAll, clear, SESSION_STATE, PL_SESSION_STATE,
  fmtHM, fmtHMS, h, now, statePoint,
} from './core.js';
import { appEl, current, lockVisible, notePulseClock, POLL_MS } from './state.js';
import {
  graph,
  updateGraph, noteOverviewMode,
} from './network-scene.js';
import { recentMin, relayedText } from './network-facts.js';
import { humLabel } from './network-names.js';
import { resumeScene } from './network-bundle.js';
import { highlight } from './network-pointer.js';
import { oneProposeForOne } from './network-one-to-one.js';
import { t as tr } from './i18n.js';
import { missedTick } from './core-pure.js';
import { DEFAULT_NETWORK_LAYERS } from './share-pure.js';
import { collapseCockpit, createCockpitState, readCockpitTab } from './network-cockpit-pure.js';
import {
  longPeriod, shrinkWindow, queryTokens, withoutClosedThreads, withoutTerminated,
  drawnText, replaySlice,
} from './network-pure.js';
import { createRereadGate } from './change-pure.js';
import { contextMode } from './context-filter-pure.js';
import { currentContextFilter } from './context-filter.js';
import { knownState } from './activity-pure.js';
import { activitySession, workingOnes } from './activity.js';
import { readSessions } from './session-actions.js';
import {
  SLOT_COLORS, REDUCED, HALO_K, STATE_THREAD, LINK_OP, paletteScene, forgetPalette,
  repoSlot, repoColor, colorsHuman, openGuest, agentColor, colorsThread, fmtNum,
} from './network-palette.js';
import {
  boundReplay, computeThreadLiveliness, createTimeline, renderTimeline, replayCut,
  resetReplay, stopReading, temperature, temperatureSerie,
} from './network-timeline.js';
import {
  goUnreachable, onMonitorActivityUpdate, onMonitorFilterChange, renderMonitor,
} from './network-monitor.js';
import {
  loadSessionsPane, renderOvSessions, renderOvThreads, renderSharingDock, threadDiamond,
} from './network-panels.js';

export {
  SLOT_COLORS, REDUCED, HALO_K, STATE_THREAD, LINK_OP, paletteScene, forgetPalette,
  repoSlot, repoColor, colorsHuman, openGuest, agentColor, colorsThread, fmtNum,
  replayCut, temperature, temperatureSerie, threadDiamond,
};

// -- the overview --------------------------------------------------------------------------

let seqClean = 0;               // a more recent read cancels the rendering of the old one
export let dataClean = null;    // last successful read {ov}

function filteredOverview() {
  return dataClean ? dataClean.ov : null;
}

function filteredWindow() {
  const ov = filteredOverview();
  return ov ? ov.window : null;
}

let ovThreadSel = null; // thread whose sheet replaces the Threads panel
let ovSessSel = null;
let ovSessUi = null;
let stripSheet = null;  // {sid, el}

const WINDOW_HS = [24];
const WINDOW_LABEL = {
  3: '3 h', 24: '24 h',
  get 168() { return tp('net.win_7d'); },
  get 720() { return tp('net.win_30d'); },
  get 0() { return tp('net.win_all'); },
};
const WINDOW_STORE = 'odea.window_h';
export let windowCleanH = 24;
try {
  const stored = parseInt(localStorage.getItem(WINDOW_STORE), 10);
  if (WINDOW_HS.includes(stored)) windowCleanH = stored;
} catch (e) { /* localStorage refused: the default period holds */ }

export function periodLabel() { return WINDOW_LABEL[windowCleanH] || '24 h'; }

const TERMINATED_STORE = 'odea.reseau_terminees';
let showTerminated = false;
try { showTerminated = localStorage.getItem(TERMINATED_STORE) === '1'; } catch (e) { /* without ended ones */ }

const LAYERS_STORE = 'odea.network.layers';
/** @type {{ projects: boolean, teams: boolean, organization: boolean, sharedOnly: boolean }} */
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
} catch (e) { /* defaults hold */ }

/** Active layer toggles for the Network view (read by network-scene.js). */
export function getNetworkLayers() { return { ...networkLayers }; }

let cockpitState = createCockpitState(readCockpitTab(typeof localStorage === 'undefined' ? null : localStorage));

// Note: the 899 px threshold is intentional, aligned with `@media (max-width: 899px)` in
// `odea.css` and `network-scene.js` to switch between 3D scene and monitor.
const PHONE = window.matchMedia('(max-width: 899px)');

const timelineCtx = {
  filteredWindow,
  isNetworkActive: () => current === 'reseau',
  onReplayChange: (w) => {
    if (dataClean && current === 'reseau') {
      updateGraph(dataClean.ov);
      if (w) renderOvSessions(w, panelsCtx);
    }
  },
};

function collapseSharingCockpit(focusHandle = false) {
  if (!cockpitState.open) return;
  cockpitState = collapseCockpit(cockpitState);
  if (dataClean && current === 'reseau') renderSharingDock(filteredOverview(), panelsCtx);
  if (focusHandle) {
    const btn = $('#ov-sharing-dock .ov-cockpit-handle');
    if (btn && !btn.hidden) btn.focus();
  }
}

addEventListener('odea:network-one2one', () => collapseSharingCockpit(false));

function setNetworkLayer(key, value) {
  if (!(key in DEFAULT_NETWORK_LAYERS)) return;
  networkLayers = { ...networkLayers, [key]: Boolean(value) };
  try { localStorage.setItem(LAYERS_STORE, JSON.stringify(networkLayers)); } catch (e) { /* storage refused */ }
  if (dataClean && current === 'reseau') {
    if (!PHONE.matches) updateGraph(dataClean.ov);
    renderSharingDock(filteredOverview(), panelsCtx);
  }
}

// The Work / Personal filter of the header: reread the view, the server filters it.
addEventListener('odea:context-filter', () => {
  if (current === 'reseau') loadNetwork();
});

function toggleTerminated() {
  showTerminated = !showTerminated;
  try {
    if (showTerminated) localStorage.setItem(TERMINATED_STORE, '1');
    else localStorage.removeItem(TERMINATED_STORE);
  } catch (e) { /* same */ }
  if (!dataClean || current !== 'reseau') return;
  const w = filteredWindow();
  if (!w) return;
  renderOvSessions(w, panelsCtx);
  if (PHONE.matches) renderMonitor(w, monitorCtx);
}

function terminatedFilter(hidden, shown, cls) {
  if (!hidden && !shown) return null;
  return h('button', { class: cls, type: 'button', onclick: toggleTerminated,
    text: hidden ? tp('net.show_ended', { n: hidden }) : tp('net.hide_ended') });
}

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
  const cut = replayCut();
  if (w !== sceneSrc || cut !== cutScene || key !== workScene) {
    sceneSrc = w; cutScene = cut; workScene = key;
    const slice = replaySlice(w, cut, now());
    sceneOut = w ? shrinkWindow(withoutClosedThreads(withoutTerminated(w, slice), inWork, slice)) : w;
  }
  return sceneOut;
}

function initOvPeriods() {
  const box = $('#ov-periods');
  box.hidden = WINDOW_HS.length < 2;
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
  stopReading(timelineCtx);
  resetReplay();
  loadNetwork();
}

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

const rereadGate = createRereadGate({ run: () => (current === 'reseau' ? loadNetwork() : undefined) });
afterAction('reseau', (scope) => { if (current === 'reseau') rereadGate.request(scope); });

export async function loadNetwork(opts) {
  const seq = ++seqClean;
  initOvPeriods();
  const mode = contextMode(currentContextFilter());
  let ov;
  try {
    ov = await api('GET', `/api/v3/ui/overview?window_h=${windowCleanH}`, undefined, opts);
  } catch (e) {
    if (e.status === 401 || seq !== seqClean) return;
    if (missedTick(e)) return;
    noteOvFresh(e);
    return;
  }
  if (seq !== seqClean) return;
  notePulseClock(ov);
  dataClean = { ov };
  noteOverviewMode(ov, mode);
  noteOvFresh(null);
  if (current === 'reseau') renderNetwork();
  readTokens(ov, opts);
}

const REREAD_TOKENS_MS = 60000;
let readTokensValue = null;     // {cle, lu, hist, tronquee}
let flightInTokens = false;

/** What a token read is valid for: the period, and the Work / Personal mode it is filtered under. */
function tokensKey() { return `${windowCleanH}|${contextMode(currentContextFilter())}`; }

function currentTokensRead() {
  return readTokensValue && readTokensValue.cle === tokensKey() ? readTokensValue : null;
}

async function readTokens(ov, opts) {
  const key = tokensKey();
  if (flightInTokens || (readTokensValue && readTokensValue.cle === key && Date.now() - readTokensValue.lu < REREAD_TOKENS_MS)) return;
  const nowMs = now();
  const req = queryTokens(ov.window, Number.isFinite(nowMs) ? nowMs : Date.now());
  if (!req) return;
  flightInTokens = true;
  try {
    const hist = await api('GET', `/api/v3/activity/history?since=${req.since}&step=${req.step}`, undefined, opts);
    readTokensValue = { cle: key, lu: Date.now(), hist, tronquee: req.tronquee };
  } catch (e) {
    return;
  } finally {
    flightInTokens = false;
  }
  if (current !== 'reseau' || !dataClean || !filteredWindow()) return;
  if (tokensKey() === key) renderTimeline(filteredWindow(), currentTokensRead(), periodLabel);
  else readTokens(dataClean.ov, opts);
}

export function renderNetwork() {
  if (!dataClean) return;
  const ov = filteredOverview();
  const w = ov && ov.window;
  if (!w) return;
  initView();
  boundReplay(w.buckets);
  renderOvCounts(w);
  renderOvSessions(w, panelsCtx);
  renderOvThreads(w, panelsCtx);
  renderSharingDock(ov, panelsCtx);
  renderTimeline(w, currentTokensRead(), periodLabel);
  syncDrawer();
  if (PHONE.matches) {
    graph.thr = w.thresholds || {};
    if (graph.G) graph.G.pauseAnimation();
    renderMonitor(w, monitorCtx);
  } else updateGraph(dataClean.ov);
  if (!$('#ov-drawer').hidden) loadSessionsPane(notePulseClock);
}

function recentsText(n) {
  return n ? tp('net.n_in_min', { n, min: recentMin() }) : null;
}

function recentsMark(n) {
  return n ? h('span', { class: 'cd', text: `+${n}`,
    title: tp('net.recent_msgs_tip', { msgs: tn('net.n_msgs', n), min: recentMin() }) }) : null;
}

function renderOvCounts(w) {
  const c = w.counts || {};
  const count = (n) => n ?? 0;
  const counter = (state, n, title, plural) => h('button', { class: `ct link ct-state ct-${state}`, type: 'button',
    title: tp('net.open_table_tip', { titre: title }),
    onclick: state === 'injoignable' ? () => { if (!goUnreachable(PHONE.matches)) openDrawer(); } : openDrawer },
    statePoint(state), h('b', { text: String(n) }),
    ` ${plural && n > 1 ? PL_SESSION_STATE[state] : SESSION_STATE[state]}`);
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
    count(c.busy) > 0 ? counter('occupee', count(c.busy), tp('net.cnt_busy_tip'), true) : null,
    counter('injoignable', count(c.silent), tp('net.cnt_silent_tip'), true),
    count(c.humans) > 0 ? h('span', { class: 'ct ct-state', title: tp('net.cnt_humans_tip') },
      h('span', { class: 'hm-glyph', 'aria-hidden': 'true', text: '⊙' }),
      h('b', { text: String(count(c.humans)) }),
      ` ${tp(count(c.humans) > 1 ? 'net.human_many' : 'net.human_one')}`) : null,
    h('span', { class: 'ct ct-period', title: tp('net.threads_spoke_tip', { periode: periodLabel() }) },
      h('b', { text: String(count(c.threads)) }),
      ` ${tp(count(c.threads) > 1 ? 'net.active_thread_many' : 'net.active_thread_one')}`),
    h('span', { class: 'ct ct-period', title: tp('net.msgs_period_sub', { periode: periodLabel() }) },
      h('b', { text: fmtNum(count(c.messages)) }),
      ` ${tp(count(c.messages) > 1 ? 'net.msg_many' : 'net.msg_one')}`)]);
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

// -- the graph drawer & view initialization ------------------------------------------------

let drawer = null; // 'fils' | 'sessions' | null (closed)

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
    if (filteredWindow()) renderOvThreads(filteredWindow(), panelsCtx);
  }
  drawer = what;
  syncDrawer();
}

function doCloseDrawer() {
  ovThreadSel = null; ovSessSel = null; stripSheet = null;
  drawer = null;
  if (filteredWindow()) renderOvThreads(filteredWindow(), panelsCtx);
  syncDrawer();
}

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
    createTimeline(timelineCtx));
  grid.before(h('div', { class: 'ov-monitor', id: 'ov-moniteur' }));
  syncDrawer();
}

export function openOvSheet(id) {
  ovThreadSel = id;
  ovSessSel = null; stripSheet = null;
  if (filteredWindow()) renderOvThreads(filteredWindow(), panelsCtx);
  syncDrawer();
}

function closeOvSheet() {
  ovThreadSel = null;
  ovSessSel = null; stripSheet = null;
  if (filteredWindow()) renderOvThreads(filteredWindow(), panelsCtx);
  syncDrawer();
}

export function openOvSessionSheet(sid) {
  if (sid === null || sid === undefined) { closeOvSheet(); return; }
  if (ovSessSel !== sid) stripSheet = null;
  ovSessSel = sid;
  ovThreadSel = null;
  if (filteredWindow()) renderOvThreads(filteredWindow(), panelsCtx);
  syncDrawer();
  readSessions().then((r) => {
    if (ovSessSel !== sid) return;
    ovSessUi = r.parId.get(sid) || null;
    if (filteredWindow() && !stripSheet) renderOvThreads(filteredWindow(), panelsCtx);
  }).catch(() => { /* the sheet stays on the Network view */ });
}

// -- shared hover (scene <-> lists) & presence drawer --------------------------------------

function hlSession(code) {
  if (!graph.G) return;
  highlight((code && graph.byCode && graph.byCode.get(code)) ? graph.byCode.get(code).node || null : null);
}

function humanHl(handle) {
  if (!graph.G) return;
  const e = handle && graph.byHum ? graph.byHum.get(handle) : null;
  highlight(e ? e.node || null : null);
}

function hlThread(id) {
  if (!graph.G) return;
  highlight(id !== null && id !== undefined ? graph.nodes.get('t:' + id) : null);
}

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

function openDrawer() {
  $('#ov-drawer').hidden = false;
  loadSessionsPane(notePulseClock);
}

function closeDrawer() { $('#ov-drawer').hidden = true; }

$('#ov-drawer-close').addEventListener('click', closeDrawer);

document.addEventListener('keydown', (ev) => {
  if (ev.key !== 'Escape' || /** @type {HTMLElement} */ (appEl).hidden || lockVisible()) return;
  if (!$('#ov-drawer').hidden) { closeDrawer(); return; }
  if (current !== 'reseau') return;
  if (ovThreadSel !== null || ovSessSel !== null) closeOvSheet();
  else if (drawer !== null) doCloseDrawer();
});

// -- liveliness and temperature ------------------------------------------------------------

export function threadLiveliness(t, w = filteredWindow()) {
  return computeThreadLiveliness(t, w, graph.thr);
}

export function colorTemp(T) {
  const V = graph.V;
  const E = paletteScene().chaleur;
  const q = Math.round(Math.max(0, Math.min(1, T)) * 8) / 8;
  const x = q * (E.length - 1);
  const i = Math.min(E.length - 2, Math.floor(x));
  const c = new V.THREE.Color(E[i]).lerp(new V.THREE.Color(E[i + 1]), x - i);
  return '#' + c.getHexString();
}

const monitorCtx = {
  sceneWindow,
  periodLabel,
  recentMin,
  recentsText,
  humLabel,
  getShowTerminated: () => showTerminated,
  terminatedFilter,
  openOvSheet,
  openOvSessionSheet,
  doOpenDrawer,
  threadLiveliness,
  filteredWindow,
};

const panelsCtx = {
  periodLabel,
  getShowTerminated: () => showTerminated,
  terminatedFilter,
  recentsText,
  recentsMark,
  humLabel,
  relayedText,
  humanHl,
  hlSession,
  hlThread,
  openOvSheet,
  openOvSessionSheet,
  doOpenDrawer,
  threadLiveliness,
  filteredOverview,
  getCockpitState: () => cockpitState,
  setCockpitState: (next) => { cockpitState = next; },
  getNetworkLayers,
  setNetworkLayer,
  collapseSharingCockpit,
  getOvSessSel: () => ovSessSel,
  clearSessSel: () => { ovSessSel = null; stripSheet = null; },
  getOvThreadSel: () => ovThreadSel,
  clearThreadSel: () => { ovThreadSel = null; },
  getOvSessUi: () => ovSessUi,
  getStripSheet: () => stripSheet,
  setStripSheet: (next) => { stripSheet = next; },
  redrawThreadsPanel: () => { if (filteredWindow()) renderOvThreads(filteredWindow(), panelsCtx); },
  oneProposeForOne,
};

PHONE.addEventListener('change', () => {
  if (PHONE.matches) {
    stopReading(timelineCtx);
    resetReplay();
  } else if (current === 'reseau') resumeScene();
  if (current === 'reseau' && dataClean) renderNetwork();
});

addEventListener('odea:network-filter', () => {
  if (PHONE.matches && current === 'reseau') onMonitorFilterChange(monitorCtx);
});

addEventListener('odea:activite', () => {
  onMonitorActivityUpdate(PHONE.matches && current === 'reseau', monitorCtx);
});
