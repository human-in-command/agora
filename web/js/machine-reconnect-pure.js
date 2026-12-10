/*
 * Agora v2 — the user's interface, machine-reconnect-pure.js:
 * what "Reconnect" needs to know on the card of a machine that no longer answers: whether
 * the card offers it, which system the gesture is for, the file a Windows machine opens.
 *
 * Pure logic (neither DOM nor network): unit tests in tests/front/machine-reconnect.test.mjs.
 */

import { isMine, machineHealth } from './machines-view-pure.js';

/** Whether the card offers "Reconnect": a machine of the caller that does not answer. */
export function canReconnect(p) {
  return isMine(p) && (p.kind || 'machine') === 'machine' && machineHealth(p) !== 'live';
}

/**
 * The system the gesture is for: 'windows', 'macos', 'linux', 'wsl' (a Linux inside
 * Windows), or null when the machine never said: every gesture is then shown.
 */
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
export function windowsFile(machine, line) {
  const name = String(machine || '');
  const l = String(line || '');
  if (!/^[a-z0-9][a-z0-9-]*$/i.test(name)) return null;
  if (!BATCH_SAFE.test(l) || /["%]/.test(l)) return null;
  return {
    name: `agora-${name}.cmd`,
    content: ['@echo off', 'title Agora',
      `powershell -NoProfile -ExecutionPolicy Bypass -Command "${l}"`,
      'if errorlevel 1 pause', ''].join('\r\n'),
  };
}
