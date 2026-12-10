// Pure unit tests: poll-pure.js — unified network polling registry and SSE slowdown/pause.

import test from 'node:test';
import assert from 'node:assert/strict';

const { createPollRegistry, effectiveInterval, DEFAULT_SSE_FACTOR } = await import(
  new URL('../../web/js/poll-pure.js', import.meta.url));

function fakeClock() {
  let nextId = 1;
  const active = new Map();
  return {
    active,
    setInterval(fn, ms) {
      const id = nextId++;
      active.set(id, { fn, ms });
      return id;
    },
    clearInterval(id) {
      active.delete(id);
    },
    tick(id) {
      const t = active.get(id);
      if (t) t.fn();
    },
    tickAll() {
      for (const t of Array.from(active.values())) t.fn();
    },
  };
}

test('effectiveInterval preserves base interval when SSE is disconnected', () => {
  assert.equal(effectiveInterval({ intervalMs: 5000 }, false), 5000);
  assert.equal(effectiveInterval({ intervalMs: 5000, sse: 'pause' }, false), 5000);
  assert.equal(effectiveInterval({ intervalMs: 60000, sse: 'keep' }, false), 60000);
});

test('effectiveInterval applies slow, pause, keep, and explicit overrides when SSE is connected', () => {
  assert.equal(effectiveInterval({ intervalMs: 5000 }, true), 5000 * DEFAULT_SSE_FACTOR);
  assert.equal(effectiveInterval({ intervalMs: 5000, sseFactor: 4 }, true), 20000);
  assert.equal(effectiveInterval({ intervalMs: 5000, sseIntervalMs: 45000 }, true), 45000);
  assert.equal(effectiveInterval({ intervalMs: 2000, sse: 'pause' }, true), null);
  assert.equal(effectiveInterval({ intervalMs: 60000, sse: 'keep' }, true), 60000);
});

test('register schedules at base cadence and respects hidden, resuming, and when guards', () => {
  const clock = fakeClock();
  let hidden = false;
  let resuming = false;
  let allowed = true;
  let calls = 0;

  const reg = createPollRegistry({
    setInterval: clock.setInterval,
    clearInterval: clock.clearInterval,
    isHidden: () => hidden,
    isResuming: () => resuming,
  });

  const stop = reg.register('for-you', () => { calls += 1; }, {
    intervalMs: 5000,
    respectHidden: true,
    respectResuming: true,
    when: () => allowed,
  });

  assert.equal(clock.active.size, 1);
  assert.equal(reg.list()[0].activeMs, 5000);

  clock.tickAll();
  assert.equal(calls, 1);

  hidden = true;
  clock.tickAll();
  assert.equal(calls, 1);

  hidden = false;
  resuming = true;
  clock.tickAll();
  assert.equal(calls, 1);

  resuming = false;
  allowed = false;
  clock.tickAll();
  assert.equal(calls, 1);

  allowed = true;
  clock.tickAll();
  assert.equal(calls, 2);

  stop();
  assert.equal(clock.active.size, 0);
  assert.equal(reg.list().length, 0);
});

test('setSseConnected reschedules slow/pause pollers and restores them on disconnect', () => {
  const clock = fakeClock();
  const reg = createPollRegistry({
    setInterval: clock.setInterval,
    clearInterval: clock.clearInterval,
    defaultSseFactor: 6,
  });

  reg.register('for-you', () => {}, { intervalMs: 5000, sse: 'slow' });
  reg.register('recent', () => {}, { intervalMs: 2000, sse: 'pause' });
  reg.register('version', () => {}, { intervalMs: 60000, sse: 'keep' });

  assert.equal(reg.isSseConnected(), false);
  assert.equal(clock.active.size, 3);

  reg.setSseConnected(true);
  assert.equal(reg.isSseConnected(), true);
  assert.equal(clock.active.size, 2); // 'recent' paused
  const byName = Object.fromEntries(reg.list().map((x) => [x.name, x]));
  assert.equal(byName['for-you'].activeMs, 30000);
  assert.equal(byName['recent'].paused, true);
  assert.equal(byName['recent'].activeMs, null);
  assert.equal(byName['version'].activeMs, 60000);

  // Disconnecting restores all 3 timers at their original cadences
  reg.setSseConnected(false);
  assert.equal(clock.active.size, 3);
  const restored = Object.fromEntries(reg.list().map((x) => [x.name, x]));
  assert.equal(restored['for-you'].activeMs, 5000);
  assert.equal(restored['recent'].activeMs, 2000);
  assert.equal(restored['recent'].paused, false);
  assert.equal(restored['version'].activeMs, 60000);
});

test('re-registering the same name replaces the previous timer cleanly', () => {
  const clock = fakeClock();
  const reg = createPollRegistry({
    setInterval: clock.setInterval,
    clearInterval: clock.clearInterval,
  });

  let hits = '';
  const stopA = reg.register('doc', () => { hits += 'A'; }, { intervalMs: 20000 });
  const stopB = reg.register('doc', () => { hits += 'B'; }, { intervalMs: 10000 });

  assert.equal(clock.active.size, 1);
  clock.tickAll();
  assert.equal(hits, 'B');

  // Calling the stale unregister handle from A must not stop B
  stopA();
  assert.equal(clock.active.size, 1);

  stopB();
  assert.equal(clock.active.size, 0);
});

test('viewNeedsFastBeat: only the Machines screen keeps the base beat under SSE', async () => {
  const { viewNeedsFastBeat } = await import(new URL('../../web/js/poll-pure.js', import.meta.url));
  assert.equal(viewNeedsFastBeat('postes'), true);
  assert.equal(viewNeedsFastBeat('threads'), false);
  assert.equal(viewNeedsFastBeat(null), false);
});
