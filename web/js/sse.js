/*
 * Agora v2 — the user's interface, sse.js:
 * browser singleton wiring optional /api/v3/ui/events SSE into the unified
 * polling registry (`poll.js`) and the `agora:change` signal (`core.js`).
 */

import { signal } from './core.js';
import { setSseConnected } from './poll.js';
import { createSseClient, DEFAULT_SSE_URL } from './sse-pure.js';

const client = createSseClient({
  url: DEFAULT_SSE_URL,
  createEventSource: (url) => (typeof EventSource === 'function' ? new EventSource(url) : null),
  setSseConnected,
  // Marked as coming from the stream: a view may rate-limit these, never the user's own actions.
  dispatchChange: (scope) => signal({ ...scope, stream: true }),
});

export const startSse = client.start;
export const stopSse = client.stop;
export const sseState = client.state;
