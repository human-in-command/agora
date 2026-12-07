import test from 'node:test';
import assert from 'node:assert/strict';
import { sessionBusy, transitiveWorkingThreads, BACKGROUND_JOB } from '../../sentinel_agora/v2/static/js/activity-pure.js';

test('sessionBusy treats both working turns and background jobs as busy', () => {
  assert.equal(sessionBusy({ activity: { state: 'working', stale: false } }), true);
  assert.equal(sessionBusy({ activity: { state: 'idle', detail: BACKGROUND_JOB, stale: false } }), true);
  assert.equal(sessionBusy({ activity: { state: 'idle', detail: '', stale: false } }), false);
  assert.equal(sessionBusy({ activity: { state: 'idle', detail: BACKGROUND_JOB, stale: true } }), false);
  assert.equal(sessionBusy({ in_turn: true }), true);
});

test('transitiveWorkingThreads propagates across arbitrary depth delegation chains without sideways leak', () => {
  const threads = [
    // Human-facing root thread #100 with Dispatcher (session 10)
    {
      id: 100, state: 'open',
      participants: [
        { agent_type: 'human', handle: 'owner' },
        { agent_type: 'agent', session_id: 10, handle: 'dispatcher' },
        { agent_type: 'agent', session_id: 99, handle: 'bystander' },
      ],
    },
    // Agent-only delegation chain: 10 -> 20 -> 30 -> 40 (depth 4, plus cycle 40 -> 10)
    {
      id: 101, state: 'open',
      participants: [
        { agent_type: 'agent', session_id: 10, handle: 'dispatcher' },
        { agent_type: 'agent', session_id: 20, handle: 'worker-b' },
      ],
    },
    {
      id: 102, state: 'open',
      participants: [
        { agent_type: 'agent', session_id: 20, handle: 'worker-b' },
        { agent_type: 'agent', session_id: 30, handle: 'worker-c' },
      ],
    },
    {
      id: 103, state: 'open',
      participants: [
        { agent_type: 'agent', session_id: 30, handle: 'worker-c' },
        { agent_type: 'agent', session_id: 40, handle: 'worker-d' },
        { agent_type: 'agent', session_id: 10, handle: 'dispatcher' }, // cycle back to 10
      ],
    },
    // Unrelated human-facing thread #200 sharing idle bystander (session 99) and using 'humain'
    {
      id: 200, state: 'open',
      participants: [
        { agent_type: 'humain', handle: 'owner' },
        { agent_type: 'agent', session_id: 99, handle: 'bystander' },
      ],
    },
  ];

  const busy = new Set([40]);
  const names = new Map([[40, 'Worker D']]);
  const res = transitiveWorkingThreads(threads, busy, new Set(), names);

  assert.equal(res.has(103), true);
  assert.equal(res.get(103).direct, true);
  assert.equal(res.has(102), true);
  assert.equal(res.has(101), true);
  assert.equal(res.has(100), true);
  assert.equal(res.get(100).direct, false);
  assert.equal(res.get(100).via, 'Worker D');
  // Unrelated human thread #200 must NOT light up sideways via idle bystander 99.
  assert.equal(res.has(200), false);
});
