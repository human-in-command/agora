/*
 * Odea v2 — the user's interface, reconnect-pure.js:
 * during an Odea restart, the interface does not freeze (the user reported that the front
 * end froze rather often while sub-agents redeployed). `call()` (core.js) recognizes an
 * "Odea unavailable" response, shows a discreet banner and probes the service until it
 * returns: a read waits for resumption then replays (the view keeps its content), an action
 * fails with a message saying whether it left, and is never replayed by itself: a write is
 * not idempotent.
 *
 * Pure logic, no imports (neither DOM nor network): unit tests in
 * tests/front/reconnexion.test.mjs.
 */

// @ts-check

import { tp } from './i18n-pure.js';

const MANDATE_HOLDER = new Set([502, 503, 504]);
const PROBES_MS = [1000, 1500, 2000, 3000, 5000];

/**
 * Odea does not answer: no response at all (status 0: connection refused, network), or the
 * proxy answers in its place (502, 503, 504 without an Odea error body). A 503 or 504 that
 * Odea itself returns carries its `error`: that is a response, not unavailability.
 * @param {number} status
 * @param {{error?: unknown}|null|undefined} body
 * @returns {boolean}
 */
export function unavailable(status, body) {
  if (status === 0) return true;
  if (!MANDATE_HOLDER.has(status)) return false;
  return !(body && typeof body.error === 'string');
}

/**
 * The delay before probe no. `n` (0, 1, …): fast first (a restart takes a few seconds), then
 * every 5 s.
 * @param {number} n
 * @returns {number}
 */
export function probeDelay(n) {
  return PROBES_MS[Math.min(Math.max(0, n), PROBES_MS.length - 1)];
}

/**
 * The banner text. Behind the proxy (502, 503, 504), it is a restart; without any response,
 * we do not know (network or service).
 * @param {number} status
 * @returns {string}
 */
export function bannerText(status) {
  return status === 0 ? tp('reconn.no_reply') : tp('reconn.restarting');
}

/**
 * The error body of an action that did not succeed for lack of Odea. 502/503: the proxy
 * passed nothing on, the action did not leave. No response or 504: the request may have
 * arrived before the outage, so check before resending.
 * @param {number} status
 * @returns {{error: string, why: string, what_to_do: string}}
 */
export function actionFailure(status) {
  if (status === 502 || status === 503) {
    return { error: 'agora_indisponible', why: tp('reconn.restart_why'),
      what_to_do: tp('reconn.restart_todo') };
  }
  return { error: 'agora_indisponible',
    why: tp('reconn.noreply_why'),
    what_to_do: tp('reconn.noreply_todo') };
}
