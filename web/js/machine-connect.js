/*
 * Odea v2 — the user's interface, machine-connect.js:
 * connecting a machine, on the Machines screen. Two ways in, one panel open at a time:
 *  - "Connect a machine", at the top: the one gesture of the system this browser runs on
 *    (the others one click away), then the machine that arrived;
 *  - "Reconnect", on a machine that no longer answers: switch it on (it comes
 *    back by itself), then the gesture of its system if it does not, or at once if its
 *    access was cut; next to a retired one, which its code brings back.
 * The gesture is a file to open on Windows, a line to paste elsewhere; a web page installs
 * nothing. It carries a single-use code (`POST /api/v3/ui/installations`, 10 min), passed
 * as an argument of the script, never in the URL, and bound to the machine of "Reconnect"
 * (`{machine}`): that one can only bring this machine back. The state lives at module
 * level: the beat redraws the screen without closing the panel.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { api, errorBox, h } from './core.js';
import { answering, browserSystem, canReconnect, canReturn, newcomer, reconnectSystem, windowsFile } from './machine-connect-pure.js';
import { tn, tp } from './i18n-pure.js';

// How often the open panel looks for the machine, and how long an answer may take. It stops
// with the code (10 min): the beat of the screen then takes over.
const LOOK_EVERY_MS = 5000;
const LOOK_TIMEOUT_MS = 4000;

// { machine, code: {data, end} | null, busy, error, view }; `machine`: the one to reconnect, null
// for a new one, with then `system` (the gesture shown) and `before` (the machines that
// already answered). `view`: the view of the panel's last draw — a redraw of the screen draws
// the panel again with a fresh view, and the code, the countdown and the looks answer to that
// one, the card on the page, not to the first draw.
let current = null;
let timer = null;
let lookedAt = 0;
let looking = false;

const idOf = (machine) => (machine === null ? 'machine-connect'
  : `reconnect-${String(machine).replace(/[^A-Za-z0-9_-]/g, '_')}`);
const mmss = (s) => `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`;
const left = (s) => (s && s.code ? Math.max(0, Math.round((s.code.end - Date.now()) / 1000)) : 0);

function stopTimer() { clearInterval(timer); timer = null; }

function closePanel() { current = null; stopTimer(); }

/** Asks a code (bound to the machine to reconnect), then redraws the panel. */
async function prepare(view) {
  const state = current;
  if (!state || state.busy) return;
  state.busy = true;
  state.error = null;
  state.view = view;
  try {
    const data = await api('POST', '/api/v3/ui/installations',
      state.machine === null ? {} : { machine: state.machine });
    state.code = { data, end: Date.now() + data.expires_in * 1000 };
  } catch (err) {
    if (err.status !== 401) state.error = err;
  }
  state.busy = false;
  if (current !== state) return;  // closed, or opened on another machine meanwhile
  if (state.code && !timer) timer = setInterval(tick, 1000);
  if (state.view) state.view.redraw();
}

function tick() {
  const state = current;
  if (!state) { stopTimer(); return; }
  const s = left(state);
  if (!s) {
    state.code = null;
    stopTimer();
    if (state.view) state.view.redraw();
    return;
  }
  const box = document.getElementById(idOf(state.machine));
  const rest = box && box.querySelector('.inst-rest');
  if (rest) rest.textContent = tp('admin.valid_for', { duree: mmss(s) });
  const seen = box && box.offsetParent !== null && document.visibilityState === 'visible';
  if (seen && !looking && Date.now() - lookedAt >= LOOK_EVERY_MS) look(state);
}

/** Whether the awaited machine answers: the screen is then reread. */
async function look(state) {
  looking = true;
  lookedAt = Date.now();
  try {
    const data = await api('GET', '/api/v3/machines', undefined, { delaiMs: LOOK_TIMEOUT_MS });
    const came = state.machine === null ? newcomer(data.machines, state.before)
      : answering(data.machines).includes(state.machine);
    if (current === state && came && state.view) await state.view.reload();
  } catch (e) { /* a missed look: the next one starts again */ }
  looking = false;
}

/** Hands the file to the browser. */
function download(file) {
  const url = URL.createObjectURL(new Blob([file.content], { type: 'application/octet-stream' }));
  const a = h('a', { href: url, download: file.name });
  document.body.appendChild(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 10000);
}

/**
 * Copying a line: clipboard if the context is secure, else selection + execCommand (http on
 * the LAN), and failing that the selection alone.
 */
async function copy(pre, status) {
  const text = pre.textContent;
  try {
    await navigator.clipboard.writeText(text);
    status.textContent = tp('admin.copied');
    return;
  } catch (e) { /* not a secure context: fallback below */ }
  const r = document.createRange(); r.selectNodeContents(pre);
  const sel = window.getSelection(); sel.removeAllRanges(); sel.addRange(r);
  let ok = false;
  try { ok = document.execCommand('copy'); } catch (e) { ok = false; }
  status.textContent = ok ? tp('admin.copied') : tp('admin.selected_copy_manually');
}

/** A line to paste: its title, the line, "Copy". */
function commandLine(title, text) {
  const pre = h('pre', { class: 'inst-cmd', text: text });
  const status = h('span', { class: 'faint inst-copie', role: 'status' });
  return h('div', { class: 'inst-line' },
    h('div', { class: 'inst-os', text: title }),
    pre,
    h('div', { class: 'actions' },
      h('button', { class: 'btn small', type: 'button', text: tp('common.copy'),
        onclick: () => copy(pre, status) }),
      status));
}

/**
 * The gesture of `system` (null: not known, one line per family), once the code arrived.
 * `name`: what the file of a Windows machine is called after.
 */
function gesture(system, name, data) {
  const step = (key) => h('p', { class: 'mc-reconnect-step', text: tp(key) });
  const { unix, windows } = data.commands;
  if (system === 'windows') {
    const file = windowsFile(name, windows);
    const line = [step('reconnect.step_powershell'), commandLine('PowerShell', windows)];
    if (!file) return line;
    return [step('reconnect.step_file'),
      h('div', { class: 'actions' }, h('button', { class: 'btn primary', type: 'button',
        dataset: { key: `reconnect-file|${name}` }, text: tp('reconnect.download'), onclick: () => download(file) })),
      h('p', { class: 'faint hint', text: tp('reconnect.windows_warning') }),
      h('details', { class: 'mc-reconnect-line', dataset: { key: `reconnect-line|${name}` } },
        h('summary', { text: tp('reconnect.or_line') }), line)];
  }
  if (system) return [step(`reconnect.step_${system}`), commandLine(tp('reconnect.terminal'), unix)];
  return [step('reconnect.step_any'), commandLine('Linux, macOS', unix), commandLine('Windows (PowerShell)', windows)];
}

/**
 * The foot of a panel: how long the code still lives (or a new one), then "Close".
 * `waiting`: says also that the machine is awaited.
 */
function panelActions(state, view, waiting = false, closable = true) {
  return h('div', { class: 'actions inst-actions' },
    state.code && waiting ? h('span', { class: 'faint', role: 'status', text: tp('reconnect.waiting') }) : null,
    state.code ? h('span', { class: 'inst-rest', text: tp('admin.valid_for', { duree: mmss(left(state)) }) })
      : state.busy ? null : h('button', { class: 'btn small', type: 'button', text: tp('reconnect.prepare'),
        onclick: () => { prepare(view); view.redraw(); } }),
    closable ? closeButton(view) : null);
}

function closeButton(view) {
  return h('button', { class: 'btn small', type: 'button', text: tp('common.close'),
    onclick: () => { closePanel(); view.redraw(); } });
}

// The systems a new machine can have.
const SYSTEMS = { windows: 'Windows', macos: 'Mac', linux: 'Linux' };

/**
 * The button "Connect a machine". `view`: `{redraw, reload, machines}`, what draws the
 * screen again as read, rereads it, and says the machines it read.
 */
export function connectButton(view) {
  const open = !!current && current.machine === null;
  return h('button', { class: 'btn primary', type: 'button', text: tp('connect.button'),
    'aria-expanded': String(open), 'aria-controls': idOf(null), dataset: { key: 'machine-connect' },
    onclick: () => {
      closePanel();
      if (!open) {
        current = { machine: null, code: null, busy: false, error: null,
          system: browserSystem(navigator), before: answering(view.machines()) };
        if (current.system !== 'phone') prepare(view);
      }
      view.redraw();
    } });
}

/** The panel of "Connect a machine"; null when closed. `nTools(p)`: the tools of a machine. */
export function connectPanel(view, nTools) {
  const state = current;
  if (!state || state.machine !== null) return null;
  state.view = view;
  const box = (...content) => h('section', { class: 'card mc-reconnect mc-connect', id: idOf(null),
    'aria-label': tp('connect.button') }, content);
  if (state.system === 'phone') {
    return box(h('p', null, h('b', { text: tp('connect.phone') })),
      commandLine(tp('connect.address'), location.origin), h('div', { class: 'actions inst-actions' }, closeButton(view)));
  }
  const came = newcomer(view.machines(), state.before);
  if (came) {
    state.code = null;
    stopTimer();
    const n = nTools(came);
    return box(h('div', { class: 'ok-line', role: 'status', text: [tp('connect.came', { machine: came.machine }),
      n ? tn('connect.tools', n) : null].filter(Boolean).join(' ') }), closeButton(view));
  }
  return box(connectSteps(state, view, true));
}

/** The systems switch, the gesture and the foot of the open "Connect a machine" panel. */
function connectSteps(state, view, closable) {
  return [
    h('div', { class: 'mc-connect-systems', role: 'group', 'aria-label': tp('connect.which') },
      h('b', { text: tp('connect.which') }),
      Object.entries(SYSTEMS).map(([key, name]) => h('button', { class: 'btn small', type: 'button', text: name,
        'aria-pressed': String(state.system === key), dataset: { key: `machine-connect|${key}` },
        onclick: () => { state.system = key; view.redraw(); } }))),
    state.code ? gesture(state.system, 'connect', state.code.data) : null,
    state.error ? errorBox(state.error) : null,
    panelActions(state, view, true, closable)];
}

/**
 * The same panel without its card and without "Close", for a screen that holds it open (the
 * newcomer guide of For You). It opens itself on first call and keeps its code while the
 * screen redraws; `view`: `{redraw, reload}`. Call `stopConnect` when the screen no longer
 * shows it.
 */
export function connectInline(view) {
  if (!current || current.machine !== null) {
    closePanel();
    current = { machine: null, code: null, busy: false, error: null,
      system: browserSystem(navigator), before: [] };
    if (current.system !== 'phone') prepare(view);
  }
  const state = current;
  state.view = view;
  if (state.system === 'phone') {
    return h('div', { id: idOf(null) }, h('p', null, h('b', { text: tp('connect.phone') })),
      commandLine(tp('connect.address'), location.origin));
  }
  return h('div', { id: idOf(null), class: 'mc-connect' }, connectSteps(state, view, false));
}

/** Closes the inline panel and stops its timer. */
export const stopConnect = closePanel;

/**
 * The button "Reconnect" of a card; null for a machine that answers, or that is someone
 * else's. `view`: `{redraw, reload}`, what draws the screen again as read, and rereads it.
 */
export function reconnectButton(p, view) {
  if (!canReconnect(p)) return null;
  const open = !!current && current.machine === p.machine;
  return h('button', { class: 'btn small mc-reconnect-b', type: 'button', text: tp('reconnect.button'),
    'aria-label': tp('reconnect.button_aria', { machine: p.machine }), 'aria-expanded': String(open),
    'aria-controls': idOf(p.machine), dataset: { key: `reconnect|${p.machine}` },
    onclick: () => toggleReconnect(p, view) });
}

/** Opens the panel of "Reconnect" of a machine, or closes it. */
export function toggleReconnect(p, view) {
  const open = !!current && current.machine === p.machine;
  closePanel();
  if (!open) {
    current = { machine: p.machine, code: null, busy: false, error: null };
    prepare(view);
  }
  view.redraw();
}

/** Whether the panel of "Connect a machine" is open. */
export const connecting = () => !!current && current.machine === null;

/**
 * "Reconnect" next to a retired machine: `{button, panel}`, each null without one. `m`: the
 * machine as the administration serves it.
 */
export function returnControl(m, view) {
  if (!canReturn(m)) return { button: null, panel: null };
  const p = { machine: m.name, kind: m.kind, mine: true, retired: true };
  return { button: reconnectButton(p, view), panel: reconnectPanel(p, view) };
}

/** The panel of the card whose "Reconnect" is open; null on the others. */
export function reconnectPanel(p, view) {
  const state = current;
  if (!state || state.machine !== p.machine) return null;
  state.view = view;
  const back = !!(p.connector && p.connector.alive);
  if (back) { state.code = null; stopTimer(); }
  const box = (...content) => h('section', { class: 'mc-reconnect', id: idOf(p.machine),
    'aria-label': tp('reconnect.button_aria', { machine: p.machine }) }, content);
  if (back) {
    return box(h('div', { class: 'ok-line', role: 'status', text: tp('reconnect.back', { machine: p.machine }) }), closeButton(view));
  }
  if (p.retired) {
    return box(
      h('p', { class: 'mc-reconnect-lead' }, h('b', { text: tp('reconnect.returns', { machine: p.machine }) }),
        state.code ? [' ', h('span', { class: 'faint', role: 'status', text: tp('reconnect.waiting') })] : null),
      h('p', { class: 'mc-reconnect-else', text: tp('reconnect.on_machine', { machine: p.machine }) }),
      state.code ? gesture(reconnectSystem(p), p.machine, state.code.data) : null,
      state.error ? errorBox(state.error) : null,
      panelActions(state, view));
  }
  const cut = !!p.access_cut;   // switching it on is not enough
  return box(
    h('p', { class: 'mc-reconnect-lead' }, h('b', { text: tp(cut ? 'reconnect.access_cut' : 'reconnect.turn_on', { machine: p.machine }) }),
      state.code ? [' ', h('span', { class: 'faint', role: 'status', text: tp('reconnect.waiting') })] : null),
    h('p', { class: 'mc-reconnect-else', text: tp(cut ? 'reconnect.give_back' : 'reconnect.still_absent', { machine: p.machine }) }),
    state.code ? gesture(reconnectSystem(p), p.machine, state.code.data) : null,
    state.error ? errorBox(state.error) : null,
    panelActions(state, view));
}
