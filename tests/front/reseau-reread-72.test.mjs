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

test('a burst of 30 events in a minute starts at most 12 reads', () => {
  let last = null;
  let reads = 0;
  for (let i = 0; i < 30; i++) {
    const now = i * 2000;
    // The waiting read fires when its delay has passed: simulate the timer by advancing to it.
    let t = now;
    let d = R.rereadDecision({ last, now: t, inFlight: false });
    if (!d.run) { t += d.delayMs; d = R.rereadDecision({ last, now: t, inFlight: false }); }
    if (d.run && (last === null || t > last)) { reads++; last = t; }
  }
  assert.ok(reads <= 12, `reads: ${reads}`);
});
