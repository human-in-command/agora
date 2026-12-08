/*
 * Agora v2 — the user's interface, poll.js:
 * browser singleton wrapping poll-pure.js for all periodic network polls.
 *
 * When /api/v3/ui/events SSE is connected, call `setSseConnected(true)` to slow down or
 * pause redundant polling loops; call `setSseConnected(false)` on disconnect to restore
 * full polling cadences immediately.
 */

import { inResumption } from './core.js';
import { createPollRegistry } from './poll-pure.js';

const registry = createPollRegistry({
  setInterval: (fn, ms) => setInterval(fn, ms),
  clearInterval: (id) => clearInterval(id),
  isHidden: () => typeof document !== 'undefined' && !!document.hidden,
  isResuming: () => inResumption(),
});

export const registerPoll = registry.register;
export const unregisterPoll = registry.unregister;
export const setSseConnected = registry.setSseConnected;
export const isSseConnected = registry.isSseConnected;
export const listPolls = registry.list;
