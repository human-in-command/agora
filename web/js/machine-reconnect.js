/*
 * Agora v2 — the user's interface, machine-reconnect.js:
 * "Reconnect", on the card of a machine that no longer answers (Machines screen). The panel
 * says to switch the machine on (it comes back by itself), then the one gesture of its
 * system if it does not: a file to open on Windows, a line to paste elsewhere. The code is
 * bound to this machine (`POST /api/v3/ui/installations {machine}`): it can only bring that
 * one back. The state lives at module level: the beat redraws the screen without closing
 * the panel.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { api, errorBox, h } from './core.js';
import { commandLine, mmss } from './admin.js';
import { canReconnect, reconnectSystem, windowsFile } from './machine-reconnect-pure.js';
import { tp } from './i18n-pure.js';

// How often the open panel looks for the machine, and how long an answer may take. It stops
// with the code (10 min): the beat of the screen then takes over.
const LOOK_EVERY_MS = 5000;
const LOOK_TIMEOUT_MS = 4000;

let current = null;   // { machine, code: {data, end} | null, busy, error }
let timer = null;
let lookedAt = 0;
let looking = false;

const idOf = (machine) => `reconnect-${String(machine).replace(/[^A-Za-z0-9_-]/g, '_')}`;
const left = (s) => (s && s.code ? Math.max(0, Math.round((s.code.end - Date.now()) / 1000)) : 0);

function stopTimer() { clearInterval(timer); timer = null; }

function closePanel() { current = null; stopTimer(); }

/** Asks a code bound to the machine of the panel, then redraws it. */
async function prepare(view) {
  const state = current;
  if (!state || state.busy) return;
  state.busy = true;
  state.error = null;
  try {
    const data = await api('POST', '/api/v3/ui/installations', { machine: state.machine });
    state.code = { data, end: Date.now() + data.expires_in * 1000 };
  } catch (err) {
    if (err.status !== 401) state.error = err;
  }
  state.busy = false;
  if (current !== state) return;  // closed, or opened on another machine meanwhile
  if (state.code && !timer) timer = setInterval(() => tick(view), 1000);
  view.redraw();
}

function tick(view) {
  const state = current;
  if (!state) { stopTimer(); return; }
  const s = left(state);
  if (!s) {
    state.code = null;
    stopTimer();
    view.redraw();
    return;
  }
  const box = document.getElementById(idOf(state.machine));
  const rest = box && box.querySelector('.inst-rest');
  if (rest) rest.textContent = tp('admin.valid_for', { duree: mmss(s) });
  const seen = box && box.offsetParent !== null && document.visibilityState === 'visible';
  if (seen && !looking && Date.now() - lookedAt >= LOOK_EVERY_MS) look(state, view);
}

/** Whether the machine answers again: the screen is then reread. */
async function look(state, view) {
  looking = true;
  lookedAt = Date.now();
  try {
    const data = await api('GET', '/api/v3/machines', undefined, { delaiMs: LOOK_TIMEOUT_MS });
    const p = (data.machines || []).find((x) => x.machine === state.machine);
    if (current === state && p && p.connector && p.connector.alive) await view.reload();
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

/** The gesture of the machine's system, once the code arrived. */
function gesture(p, data) {
  const system = reconnectSystem(p);
  const step = (key) => h('p', { class: 'mc-reconnect-step', text: tp(key) });
  const { unix, windows } = data.commands;
  if (system === 'windows') {
    const file = windowsFile(p.machine, windows);
    const line = [step('reconnect.step_powershell'), commandLine('PowerShell', windows)];
    if (!file) return line;
    return [step('reconnect.step_file'),
      h('div', { class: 'actions' }, h('button', { class: 'btn primary', type: 'button',
        dataset: { key: `reconnect-file|${p.machine}` }, text: tp('reconnect.download'), onclick: () => download(file) })),
      h('p', { class: 'faint hint', text: tp('reconnect.windows_warning') }),
      h('details', { class: 'mc-reconnect-line', dataset: { key: `reconnect-line|${p.machine}` } },
        h('summary', { text: tp('reconnect.or_line') }), line)];
  }
  if (system) return [step(`reconnect.step_${system}`), commandLine(tp('reconnect.terminal'), unix)];
  return [step('reconnect.step_any'), commandLine('Linux, macOS', unix), commandLine('Windows (PowerShell)', windows)];
}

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
    onclick: () => {
      closePanel();
      if (!open) {
        current = { machine: p.machine, code: null, busy: false, error: null };
        prepare(view);
      }
      view.redraw();
    } });
}

/** The panel of the card whose "Reconnect" is open; null on the others. */
export function reconnectPanel(p, view) {
  const state = current;
  if (!state || state.machine !== p.machine) return null;
  const back = !!(p.connector && p.connector.alive);
  if (back) { state.code = null; stopTimer(); }
  const close = h('button', { class: 'btn small', type: 'button', text: tp('common.close'),
    onclick: () => { closePanel(); view.redraw(); } });
  const box = (...content) => h('section', { class: 'mc-reconnect', id: idOf(p.machine),
    'aria-label': tp('reconnect.button_aria', { machine: p.machine }) }, content);
  if (back) {
    return box(h('div', { class: 'ok-line', role: 'status', text: tp('reconnect.back', { machine: p.machine }) }), close);
  }
  return box(
    h('p', { class: 'mc-reconnect-lead' }, h('b', { text: tp('reconnect.turn_on', { machine: p.machine }) }),
      state.code ? [' ', h('span', { class: 'faint', role: 'status', text: tp('reconnect.waiting') })] : null),
    h('p', { class: 'mc-reconnect-else', text: tp('reconnect.still_absent', { machine: p.machine }) }),
    state.code ? gesture(p, state.code.data) : null,
    state.error ? errorBox(state.error) : null,
    h('div', { class: 'actions inst-actions' },
      state.code ? h('span', { class: 'inst-rest', text: tp('admin.valid_for', { duree: mmss(left(state)) }) })
        : state.busy ? null : h('button', { class: 'btn small', type: 'button', text: tp('reconnect.prepare'),
          onclick: () => { prepare(view); view.redraw(); } }),
      close));
}
