/*
 * Odea v2 — the user's interface, poll-pure.js:
 * unified registry for periodic network polls, ready for SSE (/api/v3/ui/events).
 *
 * When SSE is disconnected (default), every registered poller runs at its base interval.
 * Calling `setSseConnected(true)` dynamically reschedules active pollers according to their
 * SSE policy (`'slow'` safety net, `'pause'`, or `'keep'`), and `setSseConnected(false)`
 * restores base cadences immediately.
 *
 * Pure logic (no DOM, no global timers required), tested by `node --test tests/front/poll.test.mjs`.
 */

// @ts-check

import { fastBeatViewIds } from './screens-pure.js';

/**
 * @typedef {object} PollEntry
 * @property {string} name
 * @property {() => void} fn
 * @property {number} [intervalMs]
 * @property {string} sse
 * @property {number} [sseFactor]
 * @property {number} [sseIntervalMs]
 * @property {boolean} respectHidden
 * @property {boolean} respectResuming
 * @property {(() => boolean)|null} when
 * @property {unknown} timer
 * @property {number|null} activeMs
 *
 * @typedef {object} PollRegisterOptions
 * @property {number} [intervalMs]
 * @property {string} [sse]
 * @property {number} [sseFactor]
 * @property {number} [sseIntervalMs]
 * @property {boolean} [respectHidden]
 * @property {boolean} [respectResuming]
 * @property {() => boolean} [when]
 *
 * @typedef {object} PollDeps
 * @property {(fn: () => void, ms: number) => unknown} [setInterval]
 * @property {(id: unknown) => void} [clearInterval]
 * @property {number} [defaultSseFactor]
 * @property {() => boolean} [isHidden]
 * @property {() => boolean} [isResuming]
 *
 * @typedef {object} PollSnapshot
 * @property {string} name
 * @property {number} [intervalMs]
 * @property {number|null} activeMs
 * @property {string} sse
 * @property {boolean} paused
 *
 * @typedef {object} PollRegistry
 * @property {(name: string, fn: () => void, opts?: PollRegisterOptions) => (() => void)} register
 * @property {(name: string) => boolean} unregister
 * @property {(connected: boolean) => boolean} setSseConnected
 * @property {() => boolean} isSseConnected
 * @property {() => PollSnapshot[]} list
 * @property {() => void} clearAll
 */

export const DEFAULT_SSE_FACTOR = 6;

/**
 * Views whose state reaches the page by no SSE event (a machine coming back): they keep the
 * base beat even while the event stream is connected, instead of the slowed safety net.
 */
export const FAST_BEAT_VIEWS = fastBeatViewIds();

/**
 * @param {string} view
 * @returns {boolean}
 */
export function viewNeedsFastBeat(view) {
  return FAST_BEAT_VIEWS.includes(view);
}

/**
 * Computes the effective interval (in ms) for a poller entry, or `null` when paused.
 * - `sseConnected === false`: always returns `entry.intervalMs`.
 * - `sseConnected === true`:
 *   - `sse: 'pause'` -> `null`
 *   - `sse: 'keep'`  -> `entry.intervalMs`
 *   - `sse: 'slow'` (default) -> `entry.sseIntervalMs` if positive, else
 *     `Math.round(entry.intervalMs * (entry.sseFactor || defaultFactor))`
 * @param {PollEntry|null|undefined} entry
 * @param {boolean} sseConnected
 * @param {number} [defaultFactor]
 * @returns {number|null}
 */
export function effectiveInterval(entry, sseConnected, defaultFactor = DEFAULT_SSE_FACTOR) {
  if (!entry || !(entry.intervalMs > 0)) return null;
  if (!sseConnected) return entry.intervalMs;
  const mode = entry.sse || 'slow';
  if (mode === 'pause') return null;
  if (mode === 'keep') return entry.intervalMs;
  if (entry.sseIntervalMs > 0) return entry.sseIntervalMs;
  const factor = entry.sseFactor > 0 ? entry.sseFactor : defaultFactor;
  return Math.round(entry.intervalMs * factor);
}

/**
 * Creates a polling registry with injectable timer and visibility/resumption hooks.
 * @param {PollDeps} [deps]
 * @returns {PollRegistry}
 */
export function createPollRegistry(deps = {}) {
  const setTimer = deps.setInterval || ((fn, ms) => globalThis.setInterval(fn, ms));
  const clearTimer = deps.clearInterval || ((id) => globalThis.clearInterval(id));
  const defaultFactor = deps.defaultSseFactor > 0 ? deps.defaultSseFactor : DEFAULT_SSE_FACTOR;
  const isHidden = deps.isHidden || (() => false);
  const isResuming = deps.isResuming || (() => false);

  /** @type {Map<string, PollEntry>} */
  const entries = new Map();
  let sseConnected = false;

  /** @param {PollEntry} entry */
  function stopTimer(entry) {
    if (entry.timer !== null) {
      clearTimer(entry.timer);
      entry.timer = null;
    }
    entry.activeMs = null;
  }

  /** @param {PollEntry} entry */
  function startTimer(entry) {
    stopTimer(entry);
    const ms = effectiveInterval(entry, sseConnected, defaultFactor);
    if (ms === null) return;
    entry.activeMs = ms;
    entry.timer = setTimer(() => {
      if (entry.respectHidden && isHidden()) return;
      if (entry.respectResuming && isResuming()) return;
      if (entry.when && !entry.when()) return;
      entry.fn();
    }, ms);
  }

  /**
   * Registers (or replaces) a named periodic poller. Returns an `unregister()` function.
   * @param {string} name
   * @param {() => void} fn
   * @param {PollRegisterOptions} [opts]
   * @returns {() => void}
   */
  function register(name, fn, opts = {}) {
    if (!name || typeof fn !== 'function') {
      throw new TypeError('register(name, fn, opts) requires a name and a callback');
    }
    const prev = entries.get(name);
    if (prev) stopTimer(prev);
    const entry = {
      name,
      fn,
      intervalMs: opts.intervalMs,
      sse: opts.sse || 'slow',
      sseFactor: opts.sseFactor,
      sseIntervalMs: opts.sseIntervalMs,
      respectHidden: opts.respectHidden !== false,
      respectResuming: !!opts.respectResuming,
      when: typeof opts.when === 'function' ? opts.when : null,
      timer: null,
      activeMs: null,
    };
    entries.set(name, entry);
    startTimer(entry);
    return () => {
      if (entries.get(name) === entry) unregister(name);
    };
  }

  /**
   * Stops and removes a named poller.
   * @param {string} name
   * @returns {boolean}
   */
  function unregister(name) {
    const entry = entries.get(name);
    if (!entry) return false;
    stopTimer(entry);
    entries.delete(name);
    return true;
  }

  /**
   * Switches SSE connection state and reschedules all active pollers whose effective
   * interval changed.
   * @param {boolean} connected
   * @returns {boolean}
   */
  function setSseConnected(connected) {
    const next = !!connected;
    if (next === sseConnected) return sseConnected;
    sseConnected = next;
    for (const entry of entries.values()) {
      const targetMs = effectiveInterval(entry, sseConnected, defaultFactor);
      if (targetMs !== entry.activeMs) startTimer(entry);
    }
    return sseConnected;
  }

  /**
   * @returns {boolean}
   */
  function isSseConnected() {
    return sseConnected;
  }

  /**
   * Returns a diagnostic snapshot of registered pollers.
   * @returns {PollSnapshot[]}
   */
  function list() {
    return Array.from(entries.values()).map((e) => ({
      name: e.name,
      intervalMs: e.intervalMs,
      activeMs: e.activeMs,
      sse: e.sse,
      paused: e.timer === null,
    }));
  }

  /**
   * Stops and removes every registered poller.
   * @returns {void}
   */
  function clearAll() {
    for (const entry of entries.values()) stopTimer(entry);
    entries.clear();
  }

  return { register, unregister, setSseConnected, isSseConnected, list, clearAll };
}
