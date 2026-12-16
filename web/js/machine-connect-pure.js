/*
 * Odea v2 — the user's interface, machine-connect-pure.js:
 * what the gesture that connects a machine needs to know: whether a card offers
 * "Reconnect", which system the gesture is for, the file a Windows machine opens, which
 * machine just arrived.
 *
 * Pure logic (neither DOM nor network): unit tests in tests/front/machine-connect.test.mjs.
 */

// @ts-check

/**
 * A machine row, as far as the connect gesture reads it.
 * @typedef {object} MachineRow
 * @property {string} [kind]
 * @property {string} [machine]
 * @property {boolean} [mine]
 * @property {string} [retired_at]
 * @property {string} [merged_into]
 * @property {{os?: string, wsl?: boolean}} [system]
 */

/**
 * The `.cmd` file a Windows machine opens: its name and its batch content.
 * @typedef {object} WindowsFile
 * @property {string} name
 * @property {string} content
 */

/**
 * The browser's `navigator`, as far as `browserSystem` reads it.
 * @typedef {object} BrowserNav
 * @property {string} [userAgent]
 * @property {number} [maxTouchPoints]
 */

import { isMine, machineHealth } from './machines-view-pure.js';

/** Whether the card offers "Reconnect": a machine of the caller that does not answer. */
/** @param {MachineRow} p @returns {boolean} */
export function canReconnect(p) {
  return isMine(p) && (p.kind || 'machine') === 'machine' && machineHealth(p) !== 'live';
}

/** Whether "Reconnect" brings back a retired machine: the caller's own, merged into none. */
/** @param {MachineRow|null|undefined} m @returns {boolean} */
export function canReturn(m) {
  return !!m && m.mine === true && (m.kind || 'machine') === 'machine' && !!m.retired_at && !m.merged_into;
}

/**
 * The system the gesture is for: 'windows', 'macos', 'linux', 'wsl' (a Linux inside
 * Windows), or null when the machine never said: every gesture is then shown.
 */
/** @param {MachineRow|null|undefined} p @returns {string|null} */
export function reconnectSystem(p) {
  const sys = (p && p.system) || {};
  if (sys.os === 'windows') return 'windows';
  if (sys.os === 'darwin') return 'macos';
  if (sys.os === 'linux') return sys.wsl ? 'wsl' : 'linux';
  return null;
}

// What a batch file keeps as is between double quotes: plain ASCII, neither quote nor %.
const BATCH_SAFE = /^[\x20-\x7e]+$/;

/**
 * The file a Windows machine opens with a double click: the PowerShell line of the server,
 * wrapped in a batch file (a double click on a .ps1 opens an editor). The window stays open
 * on a failure only. `{name, content}`, or null if the line cannot be wrapped safely: the
 * screen then shows the line alone.
 */
/** @param {string} machine @param {string} line @returns {WindowsFile|null} */
export function windowsFile(machine, line) {
  const name = String(machine || '');
  const l = String(line || '');
  if (!/^[a-z0-9][a-z0-9-]*$/i.test(name)) return null;
  if (!BATCH_SAFE.test(l) || /["%]/.test(l)) return null;
  return {
    name: `odea-${name}.cmd`,
    content: ['@echo off', 'title Odea',
      `powershell -NoProfile -ExecutionPolicy Bypass -Command "${l}"`,
      'if errorlevel 1 pause', ''].join('\r\n'),
  };
}

/**
 * The system this browser runs on: 'windows', 'macos', 'linux', 'phone' (a tablet too: no
 * agent runs there), or null when it does not say. `nav`: the browser's `navigator`.
 */
/** @param {BrowserNav|null|undefined} nav @returns {string|null} */
export function browserSystem(nav) {
  const ua = String((nav && nav.userAgent) || '');
  if (/Android|iPhone|iPad|Mobile/i.test(ua)) return 'phone';
  // An iPad says it is a Mac; a Mac has no touch screen.
  if (/Macintosh/i.test(ua)) return nav.maxTouchPoints > 1 ? 'phone' : 'macos';
  if (/Windows/i.test(ua)) return 'windows';
  return /Linux|X11/i.test(ua) ? 'linux' : null;
}

const answers = (p) => isMine(p) && (p.kind || 'machine') === 'machine' && machineHealth(p) === 'live';

/** The names of the machines of the caller that answer. */
/** @param {MachineRow[]|null|undefined} machines @returns {string[]} */
export function answering(machines) {
  return (machines || []).filter(answers).map((p) => p.machine);
}

/** The machine that answers and did not in `before` (`answering`); null: none yet. */
/** @param {MachineRow[]|null|undefined} machines @param {string[]} before @returns {MachineRow|null} */
export function newcomer(machines, before) {
  return (machines || []).find((p) => answers(p) && !before.includes(p.machine)) || null;
}
