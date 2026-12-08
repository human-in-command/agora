// Unit tests: the Network view refresh after a change signal (agora#72). Each `ui/events`
// event used to trigger a `/api/v3/ui/overview` read (up to 30 a minute during a burst of
// session activity). `rereadDecision` (network-pure.js) keeps one read in flight and at
// least REREAD_MIN_GAP_MS between two starts.
//
// COMMAND (from the repository root):
//   node --test tests/front/reseau-reread-72.test.mjs

import test from 'node:test';
import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const R = await import(fileURLToPath(new URL('../../web/js/network-pure.js', import.meta.url)));

test('the first signal reads at once', () => {
  assert.deepEqual(R.rereadDecision({ last: null, now: 1000, inFlight: false }), { run: true, delayMs: 0 });
});

test('a signal shortly after a read waits for the minimum gap', () => {
  const d = R.rereadDecision({ last: 10000, now: 12000, inFlight: false });
  assert.equal(d.run, false);
  assert.equal(d.delayMs, R.REREAD_MIN_GAP_MS - 2000);
});

test('a signal after the gap reads at once', () => {
  assert.equal(R.rereadDecision({ last: 10000, now: 10000 + R.REREAD_MIN_GAP_MS, inFlight: false }).run, true);
});

test('a read in flight is never doubled, even past the gap', () => {
  const d = R.rereadDecision({ last: 0, now: 60000, inFlight: true });
  assert.equal(d.run, false);
  assert.equal(d.delayMs, R.REREAD_BUSY_RETRY_MS);
});

test('a burst of 30 events in a minute starts at most 13 reads', () => {
  // Event-driven simulation: a signal every 2 s, one pending timer at most, a read lasting 1 s.
  let last = null;
  let reads = 0;
  let flightUntil = -1;
  let timerAt = null;
  const request = (now) => {
    const d = R.rereadDecision({ last, now, inFlight: now < flightUntil });
    if (d.run) { reads++; last = now; flightUntil = now + 1000; return; }
    if (timerAt === null) timerAt = now + d.delayMs;
  };
  for (let now = 0; now <= 60000; now += 100) {
    if (timerAt !== null && now >= timerAt) { timerAt = null; request(now); }
    if (now % 2000 === 0) request(now);
  }
  assert.ok(reads <= 13, `reads: ${reads}`);
  assert.ok(reads >= 8, `the view still follows: ${reads}`);
});

const C = await import(fileURLToPath(new URL('../../web/js/change-pure.js', import.meta.url)));

test('merged signals stay "stream" only when every one of them comes from the stream', () => {
  const stream = { fils: true, pourtoi: false, sessions: false, reseau: true, fil: null, stream: true };
  const action = { fils: false, pourtoi: false, sessions: false, reseau: true, fil: null };
  assert.equal(C.mergeScopes(stream, stream).stream, true);
  assert.equal(C.mergeScopes(stream, action).stream, undefined);
  assert.equal(C.mergeScopes(action, stream).stream, undefined);
  assert.equal(C.mergeScopes(null, stream).stream, true);
  assert.equal('stream' in C.mergeScopes(action, action), false);
});

// -- agora#94: the same gate feeds "For You", the thread list and the activity bar --------

const CP = await import(fileURLToPath(new URL('../../web/js/change-pure.js', import.meta.url)));

function fakeGate() {
  const st = { now: 0, timers: [], runs: 0, release: null };
  const gate = CP.createRereadGate({
    run: () => { st.runs++; return new Promise((res) => { st.release = res; }); },
    now: () => st.now,
    setTimer: (fn, ms) => st.timers.push({ fn, at: st.now + ms }),
  });
  st.gate = gate;
  st.advance = (ms) => {
    st.now += ms;
    const due = st.timers.filter((t) => t.at <= st.now);
    st.timers = st.timers.filter((t) => t.at > st.now);
    due.forEach((t) => t.fn());
  };
  return st;
}

test('the Network view still gets the decision from change-pure.js', () => {
  assert.equal(R.rereadDecision, CP.rereadDecision);
  assert.equal(R.REREAD_MIN_GAP_MS, CP.REREAD_MIN_GAP_MS);
});

test('a burst of stream signals becomes one read, then one read per gap', async () => {
  const st = fakeGate();
  for (let i = 0; i < 30; i++) st.gate.request({ stream: true });
  assert.equal(st.runs, 1); // the first starts at once; the rest wait behind it
  st.release(); await Promise.resolve(); await Promise.resolve();
  st.advance(1000);
  assert.equal(st.runs, 1); // gap not elapsed
  st.advance(CP.REREAD_MIN_GAP_MS);
  assert.equal(st.runs, 2); // one waiting read fetched the latest state
  assert.equal(st.timers.length, 0);
});

test('a read still in flight is never doubled by a waiting one', async () => {
  const st = fakeGate();
  st.gate.request({ stream: true });
  st.advance(CP.REREAD_MIN_GAP_MS + 10); // past the gap, but the first read has not returned
  st.gate.request({ stream: true });
  assert.equal(st.runs, 1);
  st.release(); await Promise.resolve(); await Promise.resolve();
  st.advance(CP.REREAD_BUSY_RETRY_MS);
  assert.equal(st.runs, 2);
});

test("the user's own actions read at once, without waiting", async () => {
  const st = fakeGate();
  st.gate.request({ stream: true });
  st.release(); await Promise.resolve(); await Promise.resolve();
  st.gate.request({ pourtoi: true }); // no `stream`: an action of the user
  assert.equal(st.runs, 2);
  st.gate.request(null);
  assert.equal(st.runs, 3);
});
