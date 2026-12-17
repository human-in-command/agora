/*
 * Odea v2 — the user's interface, sse-pure.js:
 * optional Server-Sent Events client for /api/v3/ui/events with silent fallback
 * to classic polling when the backend does not expose the SSE endpoint.
 *
 * Pure logic (no DOM, no global EventSource required), tested by
 * `node --test tests/front/sse.test.mjs`.
 */

// @ts-check

/**
 * @typedef {object} SseScope
 * @property {boolean} fils
 * @property {boolean} pourtoi
 * @property {boolean} sessions
 * @property {boolean} reseau
 * @property {string} fil
 *
 * @typedef {object} SseEventSourceLike
 * @property {(type: string, listener: (ev: {data?: string}) => void) => void} addEventListener
 * @property {() => void} close
 *
 * @typedef {object} SseClientDeps
 * @property {string} [url]
 * @property {((url: string) => (SseEventSourceLike|null))} [createEventSource]
 * @property {((b: boolean) => void)} [setSseConnected]
 * @property {((s: SseScope) => void)} [dispatchChange]
 *
 * @typedef {object} SseClientState
 * @property {boolean} connected
 * @property {boolean} disabled
 * @property {boolean} everOpened
 * @property {boolean} active
 *
 * @typedef {object} SseClient
 * @property {() => boolean} start
 * @property {() => void} stop
 * @property {() => SseClientState} state
 */

export const DEFAULT_SSE_URL = '/api/v3/ui/events';

/** @type {SseScope} */
const BROAD_SCOPE = Object.freeze({
  fils: true,
  pourtoi: true,
  sessions: true,
  reseau: true,
  fil: '*',
});

/**
 * Converts a raw SSE `odea.change` JSON data frame into an `odea:change`
 * scope object compatible with `change-pure.js` (`affectedViews`).
 */
export function parseChangeScope(rawData) {
  if (!rawData || typeof rawData !== 'string') {
    return { ...BROAD_SCOPE };
  }
  let parsed;
  try {
    parsed = JSON.parse(rawData);
  } catch {
    return { ...BROAD_SCOPE };
  }
  if (!parsed || typeof parsed !== 'object') {
    return { ...BROAD_SCOPE };
  }

  const type = typeof parsed.type === 'string' ? parsed.type : '';
  const payload = parsed.payload && typeof parsed.payload === 'object' ? parsed.payload : {};
  const threadId = Number.isInteger(payload.thread_id) && payload.thread_id > 0
    ? payload.thread_id
    : null;

  if (threadId !== null) {
    return {
      fils: true,
      pourtoi: true,
      sessions: type.startsWith('session.') || type.startsWith('handoff.'),
      reseau: true,
      fil: threadId,
    };
  }
  if (type === 'session.activity' || type === 'session.presence') {
    return {
      fils: true,
      pourtoi: true,
      sessions: true,
      reseau: true,
      fil: '*',
    };
  }
  if (type.startsWith('session.') || type.startsWith('handoff.')) {
    return {
      fils: false,
      pourtoi: true,
      sessions: true,
      reseau: true,
      fil: '*',
    };
  }
  return { ...BROAD_SCOPE };
}

/**
 * Creates a resilient optional SSE client:
 * - When `/api/v3/ui/events` opens, calls `setSseConnected(true)` and forwards
 *   every `odea.change` event through `dispatchChange(scope)`.
 * - If the very first connection attempt fails (e.g. 404 on a server without SSE),
 *   closes the EventSource immediately and disables further reconnect attempts so
 *   polling continues silently with zero console spam.
 * - If a previously opened stream drops temporarily, calls `setSseConnected(false)`
 *   so full polling resumes while the browser's EventSource reconnects automatically.
 */
export function createSseClient(deps = {}) {
  const url = deps.url || DEFAULT_SSE_URL;
  const createEventSource = typeof deps.createEventSource === 'function' ? deps.createEventSource : null;
  const setSseConnected = typeof deps.setSseConnected === 'function' ? deps.setSseConnected : () => {};
  const dispatchChange = typeof deps.dispatchChange === 'function' ? deps.dispatchChange : () => {};

  let source = null;
  let everOpened = false;
  let connected = false;
  let disabled = false;

  function markConnected() {
    everOpened = true;
    if (!connected) {
      connected = true;
      setSseConnected(true);
    }
  }

  function handleChange(ev) {
    markConnected();
    const scope = parseChangeScope(ev && typeof ev.data === 'string' ? ev.data : '');
    dispatchChange(scope);
  }

  function handleError() {
    if (connected) {
      connected = false;
    }
    setSseConnected(false);

    if (!everOpened) {
      disabled = true;
      if (source) {
        try { source.close(); } catch { /* ignore close failure */ }
        source = null;
      }
    }
  }

  function start() {
    if (disabled || source || !createEventSource) return false;
    let es;
    try {
      es = createEventSource(url);
    } catch {
      disabled = true;
      setSseConnected(false);
      return false;
    }
    if (!es) {
      disabled = true;
      setSseConnected(false);
      return false;
    }
    source = es;
    es.addEventListener('open', markConnected);
    es.addEventListener('connected', markConnected);
    es.addEventListener('odea.change', handleChange);
    es.addEventListener('error', handleError);
    return true;
  }

  function stop() {
    if (source) {
      try { source.close(); } catch { /* ignore close failure */ }
      source = null;
    }
    connected = false;
    setSseConnected(false);
  }

  function state() {
    return {
      connected,
      disabled,
      everOpened,
      active: source !== null,
    };
  }

  return { start, stop, state };
}
