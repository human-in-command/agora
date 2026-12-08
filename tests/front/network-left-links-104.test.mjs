// Unit tests: the Network view hides links to threads a session has left (agora#104).
// Live (`slice` null): `withoutDeparted` drops `threads[].sessions` entries flagged
// `member: false` while leaving the thread's own visibility (warm/cold) untouched.
// In replay (`slice` set), historical speakers stay intact.
//
// COMMAND (from the repository root):
//   node --test tests/front/network-left-links-104.test.mjs

import test from 'node:test';
import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const R = await import(fileURLToPath(new URL('../../web/js/network-pure.js', import.meta.url)));

function makeWindow() {
  return {
    sessions: [
      { code: 'stay', session_id: 1, state: 'listening', messages: 3 },
      { code: 'left', session_id: 2, state: 'listening', messages: 2 },
      { code: 'lone', session_id: 3, state: 'listening', messages: 1 },
    ],
    threads: [
      {
        id: 10,
        state: 'open',
        messages: 5,
        sessions: [
          { code: 'stay', messages: 3, recent: 1, member: true },
          { code: 'left', messages: 2, recent: 0, member: false },
        ],
        members: [],
        humans: [],
      },
      {
        id: 11,
        state: 'open',
        messages: 1,
        sessions: [
          { code: 'lone', messages: 1, recent: 1, member: false },
        ],
        members: [],
        humans: [],
      },
      {
        id: 12,
        state: 'open',
        messages: 1,
        sessions: [
          // Omitted `member` (legacy or synthetic fixture) defaults to kept.
          { code: 'stay', messages: 1, recent: 0 },
        ],
        members: [],
        humans: [],
      },
    ],
    humans: [],
  };
}

test('live: drops departed session links while keeping current participants and legacy entries', () => {
  const w = makeWindow();
  const out = R.withoutDeparted(w);
  assert.deepEqual(out.threads.find((t) => t.id === 10).sessions.map((p) => p.code), ['stay']);
  assert.deepEqual(out.threads.find((t) => t.id === 12).sessions.map((p) => p.code), ['stay']);
});

test('live: a thread whose only speaker left stays in the view (visibility unchanged)', () => {
  const w = makeWindow();
  const out = R.withoutDeparted(w);
  const t11 = out.threads.find((t) => t.id === 11);
  assert.ok(t11, 'thread 11 must remain visible even after its only speaker leaves');
  assert.deepEqual(t11.sessions, []);
  assert.equal(t11.messages, 1);
});

test('live: sessions list is untouched when a session leaves a thread', () => {
  const w = makeWindow();
  const out = R.withoutDeparted(w);
  assert.deepEqual(out.sessions.map((s) => s.code), ['stay', 'left', 'lone']);
});

test('replay: historical speakers stay intact when a slice is active', () => {
  const w = makeWindow();
  const out = R.withoutDeparted(w, { debutMs: 0, finMs: 60000 });
  assert.equal(out, w);
});

test('no-op when no departed links exist and input is never mutated', () => {
  const w = makeWindow();
  const before = JSON.stringify(w);
  R.withoutDeparted(w);
  assert.equal(JSON.stringify(w), before);

  const clean = {
    ...w,
    threads: [w.threads[2]],
  };
  assert.equal(R.withoutDeparted(clean), clean);
  assert.equal(R.withoutDeparted(null), null);
});
