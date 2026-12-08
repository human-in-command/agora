// Unit tests: the Network view hides links to threads a session has left (agora#104)
// without altering thread visibility (including 7d/30d shrinkWindow), G5 island placement,
// or replay, while excluding departed threads from the session tooltip drawn-thread count.
//
// COMMAND (from the repository root):
//   node --test tests/front/network-left-links-104.test.mjs

import test from 'node:test';
import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const R = await import(fileURLToPath(new URL('../../web/js/network-pure.js', import.meta.url)));
const G = await import(fileURLToPath(new URL('../../web/js/network-g5-pure.js', import.meta.url)));

test('drawnThreadSessions: live drops member=false, keeps member=true and omitted; replay keeps all', () => {
  const thread = {
    id: 10,
    sessions: [
      { code: 'stay', messages: 3, member: true },
      { code: 'left', messages: 2, member: false },
      { code: 'legacy', messages: 1 },
    ],
  };
  assert.deepEqual(R.drawnThreadSessions(thread, false).map((p) => p.code), ['stay', 'legacy']);
  assert.deepEqual(R.drawnThreadSessions(thread, true).map((p) => p.code), ['stay', 'left', 'legacy']);
  assert.deepEqual(R.drawnThreadSessions(null, false), []);
});

test('7d/30d shrinkWindow keeps a low-volume thread whose only live speaker left (visibility unchanged)', () => {
  const w = {
    h: 168, // 7 days (long period)
    sessions: [
      { code: 's1', session_id: 1, state: 'listening', repo: 'alpha', messages: 10, recent: 0 },
      { code: 's2', session_id: 2, state: 'listening', repo: 'beta', messages: 10, recent: 0 },
    ],
    threads: [
      { id: 1, state: 'open', messages: 50, recent: 0, sessions: [{ code: 's1', messages: 50, member: true }], members: [] },
      { id: 2, state: 'open', messages: 40, recent: 0, sessions: [{ code: 's2', messages: 40, member: true }], members: [] },
      // Low volume (1 msg), recent=0, its only live speaker left (member: false):
      // shrinkWindow must still retain it because t.sessions stays intact.
      { id: 3, state: 'open', messages: 1, recent: 0, sessions: [{ code: 's1', messages: 1, member: false }], members: [] },
    ],
    humans: [],
  };

  const out = R.shrinkWindow(w, { maxFils: 2 });
  const t3 = out.threads.find((t) => t.id === 3);
  assert.ok(t3, 'thread 3 must still be kept by shrinkWindow on 7d/30d');
  assert.equal(t3.sessions.length, 1);
  assert.equal(t3.sessions[0].member, false);
  // Live link drawing omits it; replay keeps it.
  assert.deepEqual(R.drawnThreadSessions(t3, false), []);
  assert.deepEqual(R.drawnThreadSessions(t3, true).map((p) => p.code), ['s1']);
});

test('G5 layout: a thread whose speaker left stays anchored near its former speaker island (never jumps to human alone)', () => {
  // Build G5 placement input from intact t.sessions (matching setG5 in network-scene.js).
  const threadsBefore = [
    { id: 1, messages: 5, sessions: [{ code: 'a0', messages: 5, member: true }], members: [] },
    { id: 2, messages: 4, sessions: [{ code: 'b0', messages: 4, member: true }], members: [] },
  ];
  const threadsAfterLeave = [
    { id: 1, messages: 5, sessions: [{ code: 'a0', messages: 5, member: false }], members: [] },
    { id: 2, messages: 4, sessions: [{ code: 'b0', messages: 4, member: true }], members: [] },
  ];

  const toG5Entry = (threads) => ({
    sessions: [
      { id: 's:a0', repo: 'alpha', travaille: false, pct: 20 },
      { id: 's:b0', repo: 'beta', travaille: false, pct: 20 },
    ],
    fils: threads.map((t) => ({
      id: `t:${t.id}`,
      msgs: t.messages,
      membres: [...t.sessions.map((p) => `s:${p.code}`), ...t.members.map((c) => `s:${c}`)],
      humain: false,
    })),
    humains: [{ id: 'h' }],
  });

  const before = G.layoutG5(toG5Entry(threadsBefore));
  const after = G.layoutG5(toG5Entry(threadsAfterLeave));

  assert.deepEqual(after.fils.get('t:1'), before.fils.get('t:1'),
    'thread position must not shift when its speaker leaves');
  // Must NOT be at the "human alone" fallback (0, 24).
  const pos = after.fils.get('t:1');
  assert.ok(Math.hypot(pos.x - 0, pos.z - 24) > 5,
    `thread jumped near human-alone fallback: (${pos.x}, ${pos.z})`);
  // And no link is drawn live for thread 1.
  assert.deepEqual(R.drawnThreadSessions(threadsAfterLeave[0], false), []);
});

test('session tooltip drawn-thread count excludes left threads live and includes them in replay', () => {
  const s1 = {
    code: 's1',
    state: 'listening',
    messages: 5,
    recent: 1,
    threads: [{ thread_id: 10, messages: 3 }, { thread_id: 11, messages: 2 }],
  };
  const threads = [
    { id: 10, sessions: [{ code: 's1', messages: 3, member: true }], members: [] },
    { id: 11, sessions: [{ code: 's1', messages: 2, member: false }], members: [] },
    { id: 12, sessions: [], members: ['s1'] }, // mute current member
  ];

  // Live: thread 10 (member: true) + thread 12 (mute member) = 2; thread 11 excluded.
  assert.equal(R.drawnSessionThreadCount(s1, threads, false), 2);
  // Replay: all 3 threads counted.
  assert.equal(R.drawnSessionThreadCount(s1, threads, true), 3);
  // Fallback when scene threads are not passed: uses s.threads.length.
  assert.equal(R.drawnSessionThreadCount(s1, null, false), 2);

  // sessionFactsText uses the explicit drawn-thread count when provided.
  const liveFacts = R.sessionFactsText(s1, '24 h', 10, R.drawnSessionThreadCount(s1, [threads[0], threads[1]], false));
  const replayFacts = R.sessionFactsText(s1, '24 h', 10, R.drawnSessionThreadCount(s1, [threads[0], threads[1]], true));
  assert.match(liveFacts, /1 (fil|thread)\b/);
  assert.match(replayFacts, /2 (fils|threads)\b/);

  // Aggregated ended-session ball in shrinkWindow propagates member=false when all departed.
  const aggWindow = {
    h: 168,
    sessions: [
      { code: 'e1', session_id: 1, state: 'ended', repo: 'alpha', messages: 2, recent: 0 },
      { code: 'e2', session_id: 2, state: 'ended', repo: 'alpha', messages: 3, recent: 0 },
    ],
    threads: [
      { id: 20, state: 'open', messages: 5, recent: 0, sessions: [
        { code: 'e1', messages: 2, member: false },
        { code: 'e2', messages: 3, member: false },
      ], members: [] },
      { id: 21, state: 'open', messages: 2, recent: 0, sessions: [
        { code: 'e1', messages: 2, member: true },
      ], members: [] },
    ],
    humans: [],
  };
  const shrunk = R.shrinkWindow(aggWindow);
  const ball = shrunk.sessions.find((s) => s.agrege);
  assert.ok(ball, 'ended sessions should aggregate on 7d');
  assert.equal(R.drawnSessionThreadCount(ball, shrunk.threads, false), 1);
  assert.equal(R.drawnSessionThreadCount(ball, shrunk.threads, true), 2);
});
