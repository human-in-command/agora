// Pure unit tests: sse-pure.js — optional /api/v3/ui/events SSE client and silent fallback.

import test from 'node:test';
import assert from 'node:assert/strict';

const { createSseClient, parseChangeScope, DEFAULT_SSE_URL } = await import(
  new URL('../../web/js/sse-pure.js', import.meta.url));

function makeFakeEventSource() {
  const listeners = new Map();
  let closed = false;
  return {
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, []);
      listeners.get(type).push(fn);
    },
    emit(type, ev = {}) {
      for (const fn of listeners.get(type) || []) fn(ev);
    },
    close() {
      closed = true;
    },
    isClosed() {
      return closed;
    },
  };
}

test('parseChangeScope maps thread_id, session events, and falls back safely', () => {
  const msgScope = parseChangeScope(JSON.stringify({
    type: 'message.created',
    payload: { thread_id: 42, message_id: 7 },
  }));
  assert.deepEqual(msgScope, {
    fils: true,
    pourtoi: true,
    sessions: false,
    reseau: true,
    fil: 42,
  });

  const sessScope = parseChangeScope(JSON.stringify({
    type: 'session.ended',
    payload: {},
  }));
  assert.deepEqual(sessScope, {
    fils: false,
    pourtoi: true,
    sessions: true,
    reseau: true,
    fil: '*',
  });

  const actScope = parseChangeScope(JSON.stringify({
    type: 'session.activity',
    payload: {},
  }));
  assert.deepEqual(actScope, {
    fils: true,
    pourtoi: true,
    sessions: true,
    reseau: true,
    fil: '*',
  });

  const presScope = parseChangeScope(JSON.stringify({
    type: 'session.presence',
    payload: {},
  }));
  assert.deepEqual(presScope, {
    fils: true,
    pourtoi: true,
    sessions: true,
    reseau: true,
    fil: '*',
  });

  const fallback = parseChangeScope('not-json');
  assert.deepEqual(fallback, {
    fils: true,
    pourtoi: true,
    sessions: true,
    reseau: true,
    fil: '*',
  });
});

test('createSseClient enables SSE mode on open and dispatches agora:change on events', () => {
  const es = makeFakeEventSource();
  let openedUrl = null;
  const sseStates = [];
  const dispatched = [];

  const client = createSseClient({
    createEventSource: (url) => {
      openedUrl = url;
      return es;
    },
    setSseConnected: (v) => sseStates.push(v),
    dispatchChange: (scope) => dispatched.push(scope),
  });

  assert.equal(client.start(), true);
  assert.equal(openedUrl, DEFAULT_SSE_URL);

  es.emit('open');
  assert.deepEqual(sseStates, [true]);
  assert.equal(client.state().connected, true);

  es.emit('agora.change', {
    data: JSON.stringify({ type: 'message.created', payload: { thread_id: 19 } }),
  });
  assert.equal(dispatched.length, 1);
  assert.equal(dispatched[0].fil, 19);
  assert.equal(dispatched[0].pourtoi, true);

  client.stop();
  assert.equal(es.isClosed(), true);
  assert.deepEqual(sseStates, [true, false]);
  assert.equal(client.state().connected, false);
});

test('createSseClient silently falls back to polling on initial 404/error without retry loop', () => {
  let attempts = 0;
  let lastEs = null;
  const sseStates = [];

  const client = createSseClient({
    createEventSource: () => {
      attempts += 1;
      lastEs = makeFakeEventSource();
      return lastEs;
    },
    setSseConnected: (v) => sseStates.push(v),
  });

  assert.equal(client.start(), true);
  assert.equal(attempts, 1);

  // First-attempt error (e.g. 404 from Python server): closes permanently and disables retries.
  lastEs.emit('error');
  assert.equal(lastEs.isClosed(), true);
  assert.deepEqual(sseStates, [false]);
  assert.equal(client.state().disabled, true);
  assert.equal(client.state().connected, false);

  // Subsequent start() calls are no-ops (no reconnect storm).
  assert.equal(client.start(), false);
  assert.equal(attempts, 1);
});

test('createSseClient restores polling on transient drop after open and re-enables SSE on reconnect', () => {
  const es = makeFakeEventSource();
  const sseStates = [];

  const client = createSseClient({
    createEventSource: () => es,
    setSseConnected: (v) => sseStates.push(v),
  });

  client.start();
  es.emit('connected');
  assert.deepEqual(sseStates, [true]);

  // Transient network drop after having connected: do NOT permanently close.
  es.emit('error');
  assert.equal(es.isClosed(), false);
  assert.equal(client.state().disabled, false);
  assert.deepEqual(sseStates, [true, false]);

  // Browser EventSource reconnects automatically.
  es.emit('open');
  assert.deepEqual(sseStates, [true, false, true]);
  assert.equal(client.state().connected, true);
});
