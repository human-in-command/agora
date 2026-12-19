/*
 * Odea v2 — the user's interface, core.js:
 * Shared core hub: re-exports DOM/time helpers (`core-dom.js`) and labels/identity helpers
 * (`core-ident.js`), provides model pill/label helpers, SPA navigation, authenticated API
 * calls, reconnection probing, action change signalling, pagination, and error rendering.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { h } from './core-dom.js';
import { tp } from './i18n-pure.js';
import { shouldRenavigateSamePath } from './anchor-pure.js';
import { appEl, current, docRef, showLock, threadId } from './state.js';
import { mergeScopes, actionScope, affectedViews } from './change-pure.js';
import { probeDelay, actionFailure, unavailable, bannerText } from './reconnect-pure.js';
import { createReader, formatApiError, recordServerClock } from './core-pure.js';
import { briefLabel, modelPill } from './model-pure.js';
import { recordCallFront } from './telemetry.js';
import { loadFilter, withContextParam } from './context-filter-pure.js';

export {
  $, $$, ageS, ago, agoView, appendAll, clear, copyButton, copyNotice, copyText,
  fmtHM, fmtHMS, h, ifText, lifeAgeS, now, parse, plural, recordServerClock, span,
  svgIcon, timeDateWhen, viewText, when,
} from './core-dom.js';

export {
  byRepo, clearTints, DECISION_KIND, doSessionName, editorialSlotColors, ENROLL_STATE,
  hasRepo, HUMAN_TYPE, humanAgent, ident, identText, machineLabel, ORDER_STATE,
  PL_SESSION_STATE, repoHead, SESSION_STATE, sessionAddress, sessionNameEl, sessionState,
  sessionStyle, statePill, statePoint, tag, textPresence, THREAD_STATE, toolLabel,
  toolName,
} from './core-ident.js';

// -- the model of a session, as a short label ---------------------------------------------

/**
 * The short label of a model: its declared `libelle` (catalogue entry), otherwise "Sonnet
 * 5.5" for a Claude identifier, otherwise the last segment. The rule is that of the pill
 * (`model-pure.js::briefLabel`): a model is written the same everywhere.
 */
export function modelLabel(m) { return briefLabel(m); }

/**
 * THE level / model pill of a session, written the same everywhere (rule: model-pure.js):
 * when Odea's resolved cognitive level is known, shows the translated tier label
 * ("Avancé" / "Advanced") with the raw model + reasoning effort on hover; otherwise falls
 * back to "Sonnet 5.5 · medium" (or the model alone if effort is unknown). Returns null when
 * neither model nor level is known.
 */
export function modelBadge(model, effort, level = null) {
  const p = modelPill(model, effort, level);
  if (!p) return null;
  if (p.niveau) {
    return h('span', {
      class: 'tag modele ppl-niveau',
      text: p.niveau.label,
      title: p.titre,
      'aria-label': p.titre,
    });
  }
  return h('span', { class: 'tag modele', title: p.titre },
    p.modele, p.effort ? h('span', { class: 'eff', text: ` · ${p.effort}` }) : null);
}

// -- API & navigation ---------------------------------------------------------------------

class ApiError extends Error {
  constructor(status, body) {
    super((body && body.why) || tp('core.error_status', { status }));
    this.status = status;
    this.body = body || {};
  }
}

/**
 * Go to a screen: a real path (`/threads/118`), put in history; app.js listens to
 * "odea:navigation" (and popstate for Back) and renders the screen.
 */
export function navigate(filePath, replaceBlock) {
  const currentPath = location.pathname + location.search + location.hash;
  if (currentPath === filePath) {
    if (!shouldRenavigateSamePath(currentPath, filePath)) return;
    dispatchEvent(new Event('odea:navigation'));
    return;
  }
  history[replaceBlock ? 'replaceState' : 'pushState'](null, '', filePath);
  dispatchEvent(new Event('odea:navigation'));
}

/**
 * call(): reading a response, its retries and, on a weak network, merging identical GETs in
 * flight and the timeout of poll reads, conditional revalidation (memorized ETag, 304
 * replayed from memory). The mechanics live in core-pure.js, tested without DOM; the resume
 * banner (probe, below) stays here.
 */
export const call = createReader({
  fetch: (filePath, query) => fetch(filePath, query),
  indisponible: unavailable, echecGeste: actionFailure, attendreReprise: awaitResume, ApiError,
  noterDate: recordServerClock,
  noterAppel: recordCallFront,
});

// -- reconnection -------------------------------------------------------------------------

let resumption = null;

/** Odea is unavailable and the interface is waiting for it to return. */
export function inResumption() { return resumption !== null; }

function awaitResume(status) {
  if (!resumption) resumption = probe(status);
  return resumption;
}

async function probe(status) {
  const banner = h('div', { id: 'bandeau-reprise', class: 'resume-banner', role: 'status',
    text: bannerText(status) });
  document.body.appendChild(banner);
  for (let n = 0; ; n++) {
    await new Promise((r) => setTimeout(r, probeDelay(n)));
    let s = 0;
    let d = null;
    try {
      const r = await fetch('/api/v3/health', { cache: 'no-store' });
      s = r.status;
      try { d = await r.json(); } catch (e) { d = null; }
    } catch (e) { s = 0; }
    if (!unavailable(s, d)) break;
  }
  banner.remove();
  resumption = null;
  window.dispatchEvent(new CustomEvent('odea:reprise'));
}

// Expired session: after the first 401, no authenticated call leaves anymore until unlocking
// (showApp -> reopenApi).
let cutSession = false;
let riseSession = false;
export function reopenApi() { cutSession = false; riseSession = true; }
function cutoff() {
  cutSession = true;
  if (riseSession) showLock(tp('core.session_ended_lock'));
}
function localRefusal() {
  return new ApiError(401, { error: 'interface_locked', why: tp('core.session_ended'),
    what_to_do: tp('core.enter_code') });
}

/**
 * Authenticated call: a 401 brings back to the code screen. A successful call that changes a
 * state signals the change. `opts`: the options of `call` (`{delaiMs}`, the timeout of a
 * poll).
 */
export async function api(method, path, body, opts) {
  if (cutSession) throw localRefusal();
  // The Work / Personal filter travels with every read: the server filters its lists.
  if (method === 'GET') path = withContextParam(path, loadFilter(globalThis.localStorage));
  let r;
  try {
    r = await call(method, path, body, opts);
  } catch (e) {
    if (e.status === 401) cutoff();
    throw e;
  }
  signal(actionScope(method, path, body));
  return r;
}

/**
 * A raw-body file (an attachment, one file per request, without multipart). Like api(): a
 * 401 brings back to the code screen, a success signals the action. Returns the response
 * JSON.
 */
export async function sendFile(path, file) {
  if (cutSession) throw localRefusal();
  let res;
  try {
    res = await fetch(path, { method: 'POST', credentials: 'same-origin', cache: 'no-store',
      headers: { 'X-Odea-Interface': '1',
        'Content-Type': file.type || 'application/octet-stream' }, body: file });
  } catch (e) {
    throw new ApiError(0, { error: 'reseau', why: tp('core.agora_unresponsive'),
      what_to_do: tp('core.check_network') });
  }
  let data = null;
  try { data = await res.json(); } catch (e) { data = null; }
  if (!res.ok) {
    if (res.status === 401) cutoff();
    throw new ApiError(res.status, data);
  }
  signal(actionScope('POST', path, undefined));
  return data;
}

/**
 * The bytes of an authenticated resource (an attachment), as a Blob: an `<img>` tag does not
 * send the interface header.
 */
export async function readFile(path) {
  if (cutSession) throw localRefusal();
  let res;
  try {
    res = await fetch(path, { credentials: 'same-origin', cache: 'no-store',
      headers: { 'X-Odea-Interface': '1' } });
  } catch (e) {
    throw new ApiError(0, { error: 'reseau', why: tp('core.agora_unresponsive'),
      what_to_do: tp('core.retry_shortly') });
  }
  if (!res.ok) {
    let data = null;
    try { data = await res.json(); } catch (e) { data = null; }
    if (res.status === 401) cutoff();
    throw new ApiError(res.status, data);
  }
  return res.blob();
}

// -- after an action ----------------------------------------------------------------------

const SIGNAL_MS = 80;
let waitingInScope = null;
let signalTimer = null;

/**
 * Signals a change of scope `p` (null: nothing). For an action that does not go through the
 * API (following a thread, stored in this browser).
 */
export function signal(p) {
  if (!p) return;
  waitingInScope = mergeScopes(waitingInScope, p);
  clearTimeout(signalTimer);
  signalTimer = setTimeout(() => {
    const detail = waitingInScope;
    waitingInScope = null;
    window.dispatchEvent(new CustomEvent('odea:change', { detail }));
  }, SIGNAL_MS);
}

/**
 * Wires the view `key` ('liste', 'fil', 'pourtoi', 'sessions', 'reseau', 'document') to the
 * signal: `reread(scope)` when an action touches it, according to the screen of the moment.
 * To be called at module load of the view.
 */
export function afterAction(key, reread) {
  window.addEventListener('odea:change', (ev) => {
    if (appEl.hidden) return;
    const ctx = { vue: current, filOuvert: threadId, docFil: docRef ? docRef.fil : null };
    if (affectedViews(/** @type {CustomEvent} */ (ev).detail, ctx).has(key)) reread(/** @type {CustomEvent} */ (ev).detail);
  });
}

/**
 * All pages of a paginated list (10 at most: lists are short). `opts`: the options of `api`
 * (`{delaiMs}`, the timeout of a poll). `total` is the first page's; null when the server
 * gave none.
 */
export async function all(path, opts) {
  const items = [];
  let cursor = null;
  let total = null;
  for (let i = 0; i < 10; i++) {
    const separator = path.includes('?') ? '&' : '?';
    const page = await api('GET', path + separator + 'limit=200' +
                           (cursor ? '&after=' + encodeURIComponent(cursor) : ''), undefined, opts);
    if (i === 0 && typeof page.total === 'number') total = page.total;
    items.push(...page.items);
    if (!page.has_more || !page.next_cursor) return { items, page, total, complete: true };
    cursor = page.next_cursor;
  }
  return { items, page: null, total, complete: false };
}

export function errorBox(e) {
  const { why, whatToDo } = formatApiError(e);
  return h('div', { class: 'error-line', role: 'alert' },
    why,
    whatToDo ? h('div', { class: 'faint', text: whatToDo }) : null);
}
