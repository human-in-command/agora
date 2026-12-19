/*
 * Odea v2 — the user's interface, state.js:
 * shared UI state and lightweight shell helpers extracted from app.js so views and core.js
 * can read navigation state without importing the entry point (no circular imports).
 */

import { touchedField } from './core-pure.js';
import { formatHourMinute } from './formats-pure.js';
import { tp } from './i18n-pure.js';

export const POLL_MS = 20000;

export const appEl = /** @type {HTMLElement} */ (typeof document !== 'undefined' ? document.querySelector('#app') : null);

export let current = null;       // displayed view
export let threadId = null;      // open thread (/threads/<id>)
export let docRef = null;        // Markdown document open in the thread layer

export function setCurrent(v) { current = v; }
export function setThreadId(v) { threadId = v; }
export function setDocRef(v) { docRef = v; }

let platformAdmin = true;
let currentUser = null;

/** Whether the signed-in user administers the platform (the enrollment desk is theirs). */
export function isPlatformAdmin() { return platformAdmin; }
export function setPlatformAdmin(v) { platformAdmin = !!v; }

/** Signed-in user identity (id, login, display_name) from GET /api/v3/ui/session. */
export function getCurrentUser() { return currentUser; }
export function setCurrentUser(user) {
  if (!user) { currentUser = null; return; }
  currentUser = {
    id: user.id != null ? user.id : (user.user_id != null ? user.user_id : null),
    login: user.login || null,
    display_name: user.display_name || null,
  };
}

export function lockVisible() {
  const el = /** @type {HTMLElement|null} */ (typeof document !== 'undefined' ? document.querySelector('#lock') : null);
  return !!(el && !el.hidden);
}

let lockHandler = null;

/** Registers the lock screen callback owned by app.js. */
export function registerLockHandler(fn) { lockHandler = fn; }

/** Opens the lock screen with an optional status message. */
export function showLock(message) {
  if (lockHandler) lockHandler(message);
}

/** Updates all enrollment badge counters in the shell. */
export function setBadge(n) {
  if (typeof document === 'undefined') return;
  /** @type {NodeListOf<HTMLElement>} */ (document.querySelectorAll('[data-badge]')).forEach((b) => {
    b.textContent = String(n);
    b.hidden = !n;
  });
}

/**
 * A view where the user is acting (touched field, open confirmation) does not redraw.
 * `touchedField` (core-pure.js): a field filled by code or a box never clicked does not
 * count, otherwise the view's poll would never resume.
 */
export function busy(viewEl) {
  if (!viewEl) return false;
  if (viewEl.querySelector('.confirm:not([hidden])')) return true;
  // A field marked `data-poll-free` (a list filter: a view preference the view restores
  // itself, not work in progress) neither blocks by its text nor by its focus; the view
  // bounds its own wait (machines.js).
  const free = (i) => i.hasAttribute('data-poll-free');
  if (Array.from(viewEl.querySelectorAll('input')).some((i) => !free(i) && touchedField(i))) return true;
  const a = document.activeElement;
  return !!(a && viewEl.contains(a) && !free(a) && (a.tagName === 'INPUT' || a.tagName === 'TEXTAREA'));
}

/** Formatted "updated at HH:MM" stamp in Paris time. */
export function stamp() {
  return tp('network.updated', { heure: formatHourMinute(new Date()) });
}

// Age of a sign of life, by the server clock (`now`, core.js). `byType`: thresholds per
// agent type, for the legend of the `inactive` state.
export const pulseClock = { windowS: 45, expireH: 72, byType: {} };

export function notePulseClock(page) {
  if (!page) return;
  if (page.window_s) pulseClock.windowS = page.window_s;
  if (page.expire_after_h) pulseClock.expireH = page.expire_after_h;
  if (page.sessions_by_type) pulseClock.byType = page.sessions_by_type;
}
