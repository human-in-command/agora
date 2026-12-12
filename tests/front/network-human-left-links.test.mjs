// Unit tests: the Network view hides links to threads a human has left ("Leave"), as it does
// for a session (network-left-links-104.test.mjs): live, no line and no delivery to a thread
// the human left; replay keeps the history; a payload without `member` (older server, a
// guest) stays linked; the thread visibility and the long-period reduction are unchanged,
// and keep the flag.
//
// COMMAND (from the repository root):
//   node --test tests/front/network-human-left-links.test.mjs

import test from 'node:test';
import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const R = await import(fileURLToPath(new URL('../../web/js/network-pure.js', import.meta.url)));

const ME = 'clara@agora';

/** A human of the overview: three threads written in over the period, the second one left. */
function human(extra = {}) {
  return {
    handle: ME, messages: 9, recent: 0,
    threads: [
      { thread_id: 1, messages: 5, member: true },
      { thread_id: 2, messages: 3, member: false },
      { thread_id: 3, messages: 1 },
    ],
    ...extra,
  };
}

/**
 * The links `updateGraph` builds for a human (network-scene.js): one per entry of
 * `drawnHumanThreads` whose thread has its node among `threadIds`.
 */
function linksOf(who, threadIds, isReplay) {
  return R.drawnHumanThreads(who, isReplay)
    .filter((p) => threadIds.includes(p.thread_id))
    .map((p) => ({ __hum: who.handle, __tid: p.thread_id, msgs: p.messages }));
}

test('drawnHumanThreads: live drops member=false, keeps member=true and omitted; replay keeps all', () => {
  assert.deepEqual(R.drawnHumanThreads(human(), false).map((p) => p.thread_id), [1, 3]);
  assert.deepEqual(R.drawnHumanThreads(human(), true).map((p) => p.thread_id), [1, 2, 3]);
  assert.deepEqual(R.drawnHumanThreads(human()).map((p) => p.thread_id), [1, 3], 'without a mode: live');
  // a payload without the flag (older server, a guest, a teammate) stays linked
  const guest = { invite: true, handle: 'jean@x', threads: [{ thread_id: 9, messages: 2 }] };
  assert.deepEqual(R.drawnHumanThreads(guest, false), [{ thread_id: 9, messages: 2 }]);
  assert.deepEqual(R.drawnHumanThreads({ handle: ME }, false), []);
  assert.deepEqual(R.drawnHumanThreads(null, false), []);
  assert.deepEqual(R.drawnHumanThreads({ threads: [null, { thread_id: 4 }] }, false), [{ thread_id: 4 }]);
});

test('live: no link to the thread the human left; replay: the history stays linked', () => {
  const before = JSON.stringify(human());
  assert.deepEqual(linksOf(human(), [1, 2, 3], false).map((l) => l.__tid), [1, 3]);
  assert.deepEqual(linksOf(human(), [1, 2, 3], true).map((l) => l.__tid), [1, 2, 3]);
  // a thread without its node gets no link, as before
  assert.deepEqual(linksOf(human(), [2], false), []);
  assert.deepEqual(linksOf(human(), [2], true).map((l) => l.__tid), [2]);
  assert.equal(JSON.stringify(human()), before, 'the human is not modified');
});

test('humanParticipations and humanDeliveries follow the drawn links', () => {
  const live = R.humanParticipations(linksOf(human(), [1, 2, 3], false));
  const replay = R.humanParticipations(linksOf(human(), [1, 2, 3], true));
  assert.deepEqual([...live.get(ME)], [1, 3]);
  assert.deepEqual([...replay.get(ME)], [1, 2, 3]);
  // a message of another author goes back up to the human node, unless they left the thread
  const messages = [1, 2, 3].map((thread_id) => ({ thread_id, auteur: 'other@x' }));
  assert.deepEqual(R.humanDeliveries(messages, live), [
    { hum: ME, thread_id: 1, n: 1 }, { hum: ME, thread_id: 3, n: 1 }]);
  assert.deepEqual(R.humanDeliveries(messages, replay).map((x) => x.thread_id), [1, 2, 3]);
});

test('human tooltip count: live excludes the left thread, replay counts it, mute member threads count', () => {
  const threads = [
    { id: 1, human_members: [] },
    { id: 2, human_members: [] },
    { id: 3, human_members: [] },
    { id: 4, human_members: [{ handle: ME }] },            // mute member: a dotted line
    { id: 5, human_members: [{ handle: 'other@agora' }] },
  ];
  assert.equal(R.drawnHumanThreadCount(human(), threads, false), 3);   // 1, 3, 4
  assert.equal(R.drawnHumanThreadCount(human(), threads, true), 4);    // 1, 2, 3, 4
  // written and mute member at once: one thread
  assert.equal(R.drawnHumanThreadCount(human(), [{ id: 1, human_members: [{ handle: ME }] }], false), 1);
  assert.equal(R.drawnHumanThreadCount(null, threads, false), 0);
});

test('human tooltip count: a thread outside the scene counts for nothing', () => {
  // the scene kept threads 1 and 4 only: thread 3, written without a flag, is not in it
  const scene = [{ id: 1, human_members: [] }, { id: 4, human_members: [{ handle: ME }] }];
  assert.equal(R.drawnHumanThreadCount(human(), scene, false), 2);    // 1 written, 4 mute
  assert.equal(R.drawnHumanThreadCount(human(), scene, true), 2);     // thread 2, replayed, is not in it either
  // as in `updateGraph`: a line whose thread has no node is not drawn
  assert.deepEqual(linksOf(human(), scene.map((t) => t.id), true).map((l) => l.__tid), [1]);
  assert.equal(R.drawnHumanThreadCount(human(), [], false), 0);
  assert.equal(R.drawnHumanThreadCount(human(), [null, { id: 1 }], false), 1);
});

test('human tooltip count without the threads of the scene: the drawn lines, left thread excluded live', () => {
  assert.equal(R.drawnHumanThreadCount(human(), null, false), 2);     // 1, 3: thread 2 was left
  assert.equal(R.drawnHumanThreadCount(human(), undefined), 2);       // live by default
  assert.equal(R.drawnHumanThreadCount(human(), {}, false), 2);       // not a list: the same
  assert.equal(R.drawnHumanThreadCount(human(), null, true), 3);      // replay: 1, 2, 3
  assert.equal(R.drawnHumanThreadCount({ handle: ME }, null, false), 0);
  assert.equal(R.drawnHumanThreadCount({ handle: ME, threads: [null, { thread_id: 4 }] }, null, false), 1);
});

test('7d/30d shrinkWindow keeps the flag: a left thread gets no live line, replay keeps it', () => {
  const w = {
    h: 168, since: '2026-10-13T12:00:00.000000Z', bucket_min: 240, buckets: 42, counts: { threads: 3 },
    sessions: [{ code: 's1', session_id: 1, state: 'listening', repo: 'alpha', messages: 51, recent: 0 }],
    threads: [
      { id: 1, state: 'open', messages: 50, recent: 0, members: [],
        sessions: [{ code: 's1', messages: 50, member: true }], humans: [{ handle: ME, messages: 50, member: true }] },
      { id: 2, state: 'open', messages: 1, recent: 0, members: [],
        sessions: [{ code: 's1', messages: 1, member: true }], humans: [{ handle: ME, messages: 1, member: false }] },
      { id: 3, state: 'open', messages: 1, recent: 0, members: [], sessions: [],
        humans: [{ handle: ME, messages: 1 }] },
    ],
    humans: [human()],
  };
  const out = R.shrinkWindow(w, { maxFils: 2 });
  // the reduction keeps the threads of the volume and those where a live session spoke:
  // thread 2 stays, with its history and its flag (visibility unchanged)
  assert.deepEqual(out.threads.map((t) => t.id), [1, 2]);
  assert.equal(out.threads[1].humans[0].member, false);
  assert.deepEqual(out.humans[0].threads, [
    { thread_id: 1, messages: 5, member: true }, { thread_id: 2, messages: 3, member: false }]);
  assert.deepEqual(R.drawnHumanThreads(out.humans[0], false).map((p) => p.thread_id), [1]);
  assert.deepEqual(R.drawnHumanThreads(out.humans[0], true).map((p) => p.thread_id), [1, 2]);
  assert.equal(w.humans[0].threads.length, 3, 'the window is not modified');
});

test('withoutTerminated and withoutClosedThreads keep the flag on the lines they keep', () => {
  const w = {
    sessions: [{ code: 'x', state: 'ended', messages: 3 }],
    threads: [
      { id: 1, state: 'open', sessions: [], members: [], humans: [], human_members: [{ handle: ME }] },
      { id: 2, state: 'open', sessions: [{ code: 'x', messages: 3 }], members: [], humans: [] },
      { id: 3, state: 'closed', sessions: [], members: [], humans: [{ handle: ME }] },
    ],
    humans: [{ handle: ME, threads: [
      { thread_id: 1, member: true }, { thread_id: 2, member: false }, { thread_id: 3, member: false }] }],
  };
  // the ended session leaves with thread 2, which keeps nobody
  const lessEnded = R.withoutTerminated(w);
  assert.deepEqual(lessEnded.threads.map((t) => t.id), [1, 3]);
  assert.deepEqual(lessEnded.humans[0].threads, [{ thread_id: 1, member: true }, { thread_id: 3, member: false }]);
  // live, the closed thread leaves with its line
  const live = R.withoutClosedThreads(lessEnded);
  assert.deepEqual(live.threads.map((t) => t.id), [1]);
  assert.deepEqual(live.humans[0].threads, [{ thread_id: 1, member: true }]);
});
