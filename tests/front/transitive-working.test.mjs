import test from 'node:test';
import assert from 'node:assert/strict';
import {
  sessionBusy,
  sessionWorking,
  sessionBackgroundJob,
  transitiveWorkingThreads,
  parseServerWorkingThreads,
  parseServerBackgroundJobThreads,
  workingDiamondLabel,
  backgroundJobLabel,
  threadWorkingInfo,
  threadBackgroundJobInfo,
  BACKGROUND_JOB,
  BACKGROUND_JOB_EN,
} from '../../web/js/activity-pure.js';
import {
  forYouThreadWorking,
  forYouThreadBackgroundJob,
  forYouParts,
  threadSignature,
} from '../../web/js/for-you-pure.js';
import { setAppLanguage, currentAppLanguage } from '../../web/js/i18n-pure.js';

test('sessionBusy treats both working turns and background jobs as busy', () => {
  assert.equal(sessionBusy({ activity: { state: 'working', stale: false } }), true);
  assert.equal(sessionBusy({ activity: { state: 'idle', detail: BACKGROUND_JOB, stale: false } }), true);
  assert.equal(sessionBusy({ activity: { state: 'idle', detail: BACKGROUND_JOB_EN, stale: false } }), true);
  assert.equal(sessionBusy({ activity: { state: 'idle', detail: '', stale: false } }), false);
  assert.equal(sessionBusy({ activity: { state: 'idle', detail: BACKGROUND_JOB, stale: true } }), false);
  assert.equal(sessionBusy({ in_turn: true }), true);
});

test('sessionWorking and sessionBackgroundJob cleanly separate active LLM work from background jobs', () => {
  const active = { activity: { state: 'working', stale: false } };
  const inTurn = { in_turn: true, activity: { state: 'unknown', stale: false } };
  const bgFr = { in_turn: false, activity: { state: 'idle', detail: BACKGROUND_JOB, stale: false } };
  const bgEn = { in_turn: false, activity: { state: 'idle', detail: BACKGROUND_JOB_EN, stale: false } };
  const bgStale = { in_turn: false, activity: { state: 'idle', detail: BACKGROUND_JOB, stale: true } };
  const workingWithBg = { activity: { state: 'working', detail: BACKGROUND_JOB, stale: false } };

  assert.equal(sessionWorking(active), true);
  assert.equal(sessionBackgroundJob(active), false);

  assert.equal(sessionWorking(inTurn), true);
  assert.equal(sessionBackgroundJob(inTurn), false);

  assert.equal(sessionWorking(bgFr), false);
  assert.equal(sessionBackgroundJob(bgFr), true);

  assert.equal(sessionWorking(bgEn), false);
  assert.equal(sessionBackgroundJob(bgEn), true);

  assert.equal(sessionWorking(bgStale), false);
  assert.equal(sessionBackgroundJob(bgStale), false);

  assert.equal(sessionWorking(workingWithBg), true);
  assert.equal(sessionBackgroundJob(workingWithBg), false);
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

test('parseServerWorkingThreads parses authoritative map and returns null when absent', () => {
  assert.equal(parseServerWorkingThreads(null), null);
  assert.equal(parseServerWorkingThreads({ machines: [] }), null);

  const parsed = parseServerWorkingThreads({
    working_threads: {
      '10': { has_working_agent: true, direct: true, via: null, working_agents: ['Direct Worker'] },
      '11': { has_working_agent: true, direct: false, via: 'Child Worker', working_agents: ['Child Worker'] },
      '12': { has_working_agent: false, direct: false, via: null, working_agents: [] },
    },
  });
  assert.equal(parsed.size, 2);
  assert.deepEqual(parsed.get(10), { direct: true, via: null, working_agents: ['Direct Worker'] });
  assert.deepEqual(parsed.get(11), { direct: false, via: 'Child Worker', working_agents: ['Child Worker'] });
  assert.equal(parsed.has(12), false);
});

test('forYouThreadWorking and workingDiamondLabel support FR and EN parity', () => {
  const prevLang = currentAppLanguage();
  try {
    setAppLanguage('fr');
    const idle = forYouThreadWorking({ thread_id: 1, has_working_agent: false });
    assert.equal(idle.active, false);
    assert.equal(idle.label, '');

    const directFr = forYouThreadWorking({
      thread_id: 2,
      has_working_agent: true,
      working_via: null,
      working_agents: ['Direct Worker'],
    });
    assert.equal(directFr.active, true);
    assert.equal(directFr.direct, true);
    assert.equal(directFr.label, 'Au travail : Direct Worker');

    const transFr = forYouThreadWorking({
      thread_id: 3,
      has_working_agent: true,
      working_via: 'Child Worker',
      working_agents: ['Child Worker'],
    });
    assert.equal(transFr.active, true);
    assert.equal(transFr.direct, false);
    assert.equal(transFr.via, 'Child Worker');
    assert.equal(transFr.label, 'En cours via Child Worker');

    assert.equal(workingDiamondLabel(null), 'Agent au travail dans ce fil');

    setAppLanguage('en');
    const directEn = threadWorkingInfo({
      id: 2,
      has_working_agent: true,
      working_via: null,
      working_agents: ['Direct Worker'],
    });
    assert.equal(directEn.label, 'Working: Direct Worker');

    const transEn = forYouThreadWorking({
      thread_id: 3,
      has_working_agent: true,
      working_via: 'Child Worker',
      working_agents: ['Child Worker'],
    });
    assert.equal(transEn.label, 'In progress via Child Worker');
    assert.equal(workingDiamondLabel(null), 'Agent working in this thread');
  } finally {
    setAppLanguage(prevLang);
  }
});

test('forYouParts and threadSignature change when has_working_agent flips without touching top cards', () => {
  const idleThread = { thread_id: 42, subject: 'Build', has_working_agent: false, working_via: null, working_agents: [] };
  const busyThread = { thread_id: 42, subject: 'Build', has_working_agent: true, working_via: 'Child Worker', working_agents: ['Child Worker'] };

  assert.notEqual(threadSignature(idleThread, false), threadSignature(busyThread, false));

  const p1 = forYouParts({ questions: [], threads: [idleThread] });
  const p2 = forYouParts({ questions: [], threads: [busyThread] });
  assert.equal(p1.haut, p2.haut);
  assert.notEqual(p1.fils, p2.fils);
});

test('parseServerBackgroundJobThreads separates background jobs from active LLM working threads', () => {
  assert.equal(parseServerBackgroundJobThreads(null), null);
  assert.equal(parseServerBackgroundJobThreads({ machines: [] }), null);

  const payload = {
    working_threads: {
      '10': { has_working_agent: true, direct: true, via: null, working_agents: ['Coder'], has_background_job: false, background_job_agents: [] },
      '11': { has_working_agent: false, direct: false, via: null, working_agents: [], has_background_job: true, background_job_agents: ['Bg Watcher'] },
      '12': { has_working_agent: true, direct: true, via: null, working_agents: ['Coder'], has_background_job: true, background_job_agents: ['Log Tailer'] },
    },
  };

  const working = parseServerWorkingThreads(payload);
  assert.equal(working.has(10), true);
  assert.equal(working.has(11), false);
  assert.equal(working.has(12), true);

  const bg = parseServerBackgroundJobThreads(payload);
  assert.equal(bg.has(10), false);
  assert.deepEqual(bg.get(11), { background_job_agents: ['Bg Watcher'] });
  assert.deepEqual(bg.get(12), { background_job_agents: ['Log Tailer'] });
});

test('forYouThreadBackgroundJob and backgroundJobLabel support FR and EN parity', () => {
  const prevLang = currentAppLanguage();
  try {
    setAppLanguage('fr');
    const none = forYouThreadBackgroundJob({ thread_id: 1, has_background_job: false });
    assert.equal(none.active, false);
    assert.equal(none.label, '');

    const bgFr = forYouThreadBackgroundJob({
      thread_id: 2,
      has_background_job: true,
      background_job_agents: ['Bg Watcher', 'Log Tailer'],
    });
    assert.equal(bgFr.active, true);
    assert.equal(bgFr.label, 'Job de fond : Bg Watcher, Log Tailer');
    assert.equal(backgroundJobLabel({ background_job_agents: [] }), 'Job de fond en cours dans ce fil');

    setAppLanguage('en');
    const bgEn = threadBackgroundJobInfo({
      id: 2,
      has_background_job: true,
      background_job_agents: ['Bg Watcher'],
    });
    assert.equal(bgEn.active, true);
    assert.equal(bgEn.label, 'Background job: Bg Watcher');
    assert.equal(backgroundJobLabel(null), 'Background job running in this thread');
  } finally {
    setAppLanguage(prevLang);
  }
});

test('forYouParts and threadSignature change when has_background_job flips without touching top cards', () => {
  const idleThread = { thread_id: 55, subject: 'Watch', has_working_agent: false, has_background_job: false, background_job_agents: [] };
  const bgThread = { thread_id: 55, subject: 'Watch', has_working_agent: false, has_background_job: true, background_job_agents: ['Bg Watcher'] };

  assert.notEqual(threadSignature(idleThread, false), threadSignature(bgThread, false));
  const p1 = forYouParts({ questions: [], threads: [idleThread] });
  const p2 = forYouParts({ questions: [], threads: [bgThread] });
  assert.equal(p1.haut, p2.haut);
  assert.notEqual(p1.fils, p2.fils);
});
