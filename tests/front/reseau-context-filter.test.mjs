// Pure unit tests for the Work / Personal context filter across the Network view
// (`contextFilterWindow`, `contextFilterOverviewWindow`, `contextFilterOverview`,
// `filterRecentByContext`, `contextFilterPulseLines` in network-pure.js, G5 ghost-island
// regression in network-g5-pure.js, and wiring in network-scene.js / network.js).
// Neither DOM nor server.
//
// COMMAND (from the repository root):
//   node --test tests/front/reseau-context-filter.test.mjs

import assert from 'node:assert/strict';
import test from 'node:test';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

const STATIC = fileURLToPath(new URL('../../web/', import.meta.url));
const R = await import(STATIC + 'js/network-pure.js');
const G5 = await import(STATIC + 'js/network-g5-pure.js');
const C = await import(STATIC + 'js/context-filter-pure.js');
const S = await import(STATIC + 'js/share-pure.js');
const SCENE = readFileSync(STATIC + 'js/network-scene.js', 'utf8');
const VIEW = readFileSync(STATIC + 'js/network.js', 'utf8');

const SESS = (code, tags, extra = {}) => ({ code, context_tags: tags, state: 'listening', messages: 0, threads: [], ...extra });
const THR = (id, tags, extra = {}) => ({ id, context_tags: tags, state: 'open', messages: 0, sessions: [], members: [], series: [0, 0, 0], ...extra });

const sessions = [
  SESS('w1', ['work']), SESS('p1', ['personal']), SESS('b1', ['personal', 'work']), SESS('u1', []),
  SESS('p2', ['personal'], { delivery_blocked: 'no deliverer' }), SESS('p3', ['personal']),
];
const threads = [
  THR(1, ['work']), THR(2, ['personal']), THR(3, []),
  THR(4, ['personal'], { awaits_me: true, sessions: [{ code: 'p3', messages: 2 }] }),
  THR(5, ['personal'], { my_wakeup: true }),
];

test('All (both): everything stays, nothing counted hidden', () => {
  const r = R.contextFilterWindow(sessions, threads, C.filterForMode('both'));
  assert.equal(r.sessions, sessions);
  assert.equal(r.threads, threads);
  assert.deepEqual(r.hidden, { sessions: 0, threads: 0 });
});

test('Pro: all personal-only sessions and threads leave, including blocked and awaited ones', () => {
  const r = R.contextFilterWindow(sessions, threads, C.filterForMode('work'));
  assert.deepEqual(r.sessions.map((s) => s.code), ['w1', 'b1', 'u1'],
    'all personal-only sessions (including blocked p2 and awaited-thread p3) leave; untagged and dual stay');
  assert.deepEqual(r.threads.map((t) => t.id), [1, 3],
    'all personal-only threads (including awaited 4 and wake-up 5) leave; work 1 and untagged 3 stay');
  assert.deepEqual(r.hidden, { sessions: 3, threads: 3 });
});

test('Perso: work-only projects leave', () => {
  const r = R.contextFilterWindow(sessions, threads, C.filterForMode('personal'));
  assert.deepEqual(r.sessions.map((s) => s.code), ['p1', 'b1', 'u1', 'p2', 'p3']);
  assert.deepEqual(r.threads.map((t) => t.id), [2, 3, 4, 5]);
  assert.deepEqual(r.hidden, { sessions: 1, threads: 1 });
});

test('missing lists and fields never throw; a missing tag list counts as untagged', () => {
  assert.deepEqual(R.contextFilterWindow(undefined, null, C.filterForMode('work')),
    { sessions: [], threads: [], hidden: { sessions: 0, threads: 0 } });
  const r = R.contextFilterWindow([{ code: 'x' }], [{ id: 9 }], C.filterForMode('work'));
  assert.equal(r.sessions.length, 1);
  assert.equal(r.threads.length, 1);
});

test('contextFilterOverviewWindow returns the exact window untouched when unfiltered', () => {
  const w = { buckets: 3, series: [5, 2, 1], sessions, threads, humans: [], guests: [], counts: { threads: 5 } };
  assert.equal(R.contextFilterOverviewWindow(w, C.filterForMode('both')), w);
});

test('contextFilterOverviewWindow filters sessions, threads, guests, humans, counts and series', () => {
  const w = {
    buckets: 3,
    series: [10, 4, 6],
    counts: { messages: 20, threads: 3, listening: 2, busy: 1, paused: 1, silent: 1, humans: 1, guests: 2 },
    sessions: [
      SESS('w1', ['work'], { session_id: 1, state: 'listening', threads: [{ thread_id: 10, messages: 5 }, { thread_id: 20, messages: 1 }] }),
      SESS('w2', ['work'], { session_id: 2, state: 'busy', threads: [{ thread_id: 10, messages: 2 }] }),
      SESS('p1', ['personal'], { session_id: 3, state: 'listening', threads: [{ thread_id: 20, messages: 8 }] }),
      SESS('p2', ['personal'], { session_id: 4, state: 'listening', push_paused_at: '2026-12-08T10:00:00Z' }),
      SESS('p3', ['personal'], { session_id: 5, state: 'unreachable' }),
      SESS('e1', ['work'], { session_id: 6, state: 'ended', ended_at: '2026-12-08T09:00:00Z' }),
    ],
    threads: [
      THR(10, ['work'], {
        messages: 7, series: [3, 1, 3],
        sessions: [{ code: 'w1', messages: 5 }, { code: 'w2', messages: 2 }],
        humans: [{ handle: 'op@agora', messages: 1, recent: 1 }],
      }),
      THR(20, ['personal'], {
        messages: 10, series: [6, 2, 2],
        sessions: [{ code: 'p1', messages: 8 }],
        humans: [{ handle: 'op@agora', messages: 2, recent: 2 }],
      }),
      THR(30, ['personal', 'work'], {
        messages: 3, series: [1, 1, 1],
        sessions: [{ code: 'w1', messages: 2 }, { code: 'p1', messages: 1 }],
        members: ['w2', 'p1'],
      }),
    ],
    humans: [
      { handle: 'op@agora', messages: 3, recent: 3, threads: [{ thread_id: 10, messages: 1 }, { thread_id: 20, messages: 2 }] },
    ],
    guests: [
      { handle: 'g1@gw', thread_id: 10, active: true },
      { handle: 'g2@gw', thread_id: 20, active: true },
    ],
  };

  const out = R.contextFilterOverviewWindow(w, C.filterForMode('work'));
  assert.deepEqual(out.sessions.map((s) => s.code), ['w1', 'w2', 'e1']);
  assert.deepEqual(out.sessions[0].threads, [{ thread_id: 10, messages: 5 }]);
  assert.deepEqual(out.threads.map((t) => t.id), [10, 30]);
  assert.deepEqual(out.threads[1].sessions, [{ code: 'w1', messages: 2 }],
    'hidden session p1 is pruned from mixed thread 30');
  assert.deepEqual(out.threads[1].members, ['w2'],
    'hidden mute member p1 is pruned from mixed thread 30');
  assert.deepEqual(out.guests.map((g) => g.handle), ['g1@gw'],
    'guest of hidden personal thread 20 leaves with its thread');
  assert.deepEqual(out.humans[0].threads, [{ thread_id: 10, messages: 1 }]);
  assert.equal(out.humans[0].messages, 1);
  assert.equal(out.humans[0].recent, 1);
  assert.deepEqual(out.series, [4, 2, 4], 'timeline series is recomputed from visible threads only');
  assert.deepEqual(out.counts, {
    messages: 10, threads: 2, listening: 1, busy: 1, paused: 0, silent: 0, humans: 1, guests: 1,
  });
  assert.deepEqual(out.context_hidden, { sessions: 3, threads: 1 });
});

test('contextFilterOverview drops personal sharing teams and liaisons so B2 ring disappears under Pro', () => {
  const ov = {
    window: {
      buckets: 2, series: [2, 2],
      sessions: [
        SESS('w1', ['work'], { session_id: 1 }),
        SESS('p1', ['personal'], { session_id: 2, liaisons: [{ id: 7, name: 'Personal Team' }] }),
      ],
      threads: [
        THR(1, ['work'], { messages: 2, series: [1, 1] }),
        THR(2, ['personal'], { messages: 2, series: [1, 1], team_id: 7, sharing: { team: { id: 7, name: 'Personal Team' } } }),
      ],
      humans: [], guests: [],
    },
    liaisons: [{ session_code: 'p1', team: { id: 7, name: 'Personal Team' } }],
    teams: [{
      id: 7, name: 'Personal Team',
      agents: [{ session_code: 'p1', name: 'agent-p1' }],
      shared_threads: [{ id: 2, subject: 'Personal shared', state: 'open' }],
    }],
    sharing: {
      active: true,
      teams: [{
        id: 7, name: 'Personal Team',
        agents: [{ session_code: 'p1', name: 'agent-p1' }],
        shared_threads: [{ id: 2, subject: 'Personal shared', state: 'open' }],
      }],
    },
  };

  assert.equal(R.contextFilterOverview(ov, C.filterForMode('both')), ov);
  const workOv = R.contextFilterOverview(ov, C.filterForMode('work'));
  assert.equal(workOv.liaisons.length, 0);
  assert.equal(workOv.teams.length, 0);
  assert.equal(workOv.sharing.active, false);
  assert.equal(S.hasActiveSharing(workOv), false);
  assert.deepEqual(S.sharedThreadsList(workOv), []);
});

test('filterRecentByContext filters on thread_id only so visible threads never lose events from hidden sessions', () => {
  const rawOv = {
    window: {
      sessions: [
        SESS('w1', ['work']),
        SESS('p1', ['personal'], { handoff_codes: ['p0'] }),
      ],
      threads: [THR(1, ['work']), THR(2, ['personal']), THR(3, [])],
    },
  };
  const recent = {
    items: [
      { id: 1, thread_id: 1, session_code: 'w1' },
      { id: 2, thread_id: 2, session_code: 'p1' },
      { id: 3, thread_id: 3, session_code: 'p1' },
      { id: 4, thread_id: 999, session_code: 'new1' },
    ],
    deliveries: [
      { thread_id: 1, session_code: 'w1', upto: 1 },
      { thread_id: 2, session_code: 'p1', upto: 2 },
      { thread_id: 3, session_code: 'p1', upto: 3 },
      { thread_id: 999, session_code: 'new1', upto: 4 },
    ],
  };

  assert.equal(R.filterRecentByContext(recent, rawOv, C.filterForMode('both')), recent);
  const filtered = R.filterRecentByContext(recent, rawOv, C.filterForMode('work'));
  assert.deepEqual(filtered.items.map((x) => x.id), [1, 3, 4],
    'hidden thread 2 is dropped; visible 1, untagged 3 written by personal session p1, and brand-new 999 stay');
  assert.deepEqual(filtered.deliveries.map((x) => x.thread_id), [1, 3, 999]);
});

test('contextFilterPulseLines matches the scene, hiding personal sessions even when awaited or blocked', () => {
  const rawOv = {
    window: {
      sessions: [
        SESS('w1', ['work'], { session_id: 10 }),
        SESS('p1', ['personal'], { session_id: 20 }),
        SESS('pAwaited', ['personal'], { session_id: 25 }),
      ],
      threads: [
        THR(4, ['personal'], { awaits_me: true, sessions: [{ code: 'pAwaited', messages: 1 }] }),
      ],
    },
  };
  const lines = [
    { a: { handle: 'work@host' }, s: { session_id: 10, code: 'w1' } },
    { a: { handle: 'perso@host' }, s: { session_id: 20, code: 'p1' } },
    { a: { handle: 'awaited@host' }, s: { session_id: 25, code: 'pAwaited', context_tags: ['personal'] } },
    { a: { handle: 'tagged@host' }, s: { session_id: 30, code: 'p2', context_tags: ['personal'] } },
    { a: { handle: 'blocked@host' }, s: { session_id: 31, code: 'p3', context_tags: ['personal'], delivery_blocked: 'err' } },
    { a: { handle: 'untagged@host' }, s: { session_id: 40, code: 'u1' } },
  ];
  assert.equal(R.contextFilterPulseLines(lines, rawOv, C.filterForMode('both')), lines);
  const kept = R.contextFilterPulseLines(lines, rawOv, C.filterForMode('work'));
  assert.deepEqual(kept.map((x) => x.s.code), ['w1', 'u1'],
    'only work w1 and untagged u1 stay; personal sessions leave even if awaited or delivery_blocked');
});

test('G5 regression: resetting memory on context filter switch leaves zero ghost islands', () => {
  const now = 1_700_000_000_000;
  const bothLayout = G5.layoutG5({
    sessions: [
      { id: 's:w1', code: 'w1', repo: 'work-repo', travaille: false, pct: 30 },
      { id: 's:p1', code: 'p1', repo: 'personal-repo', travaille: false, pct: 40 },
    ],
    fils: [],
    humains: [{ id: 'h:op@agora' }],
  }, { format: 16 / 9, now });
  assert.deepEqual(bothLayout.iles.map((i) => i.repo).sort(), ['personal-repo', 'work-repo']);

  // Keeping organic memory turns removed repos into ghost islands (expected for natural departures).
  const withMemory = G5.layoutG5({
    sessions: [{ id: 's:w1', code: 'w1', repo: 'work-repo', travaille: false, pct: 30 }],
    fils: [],
    humains: [{ id: 'h:op@agora' }],
  }, { format: 16 / 9, memoire: bothLayout.memoire, now: now + 1000 });
  assert.equal(withMemory.iles.some((i) => i.repo === 'personal-repo' && i.n === 0), true,
    'organic decay keeps a ghost island when memory is preserved');

  // Clearing memory on a context filter switch removes filtered islands immediately.
  const afterFilterSwitch = G5.layoutG5({
    sessions: [{ id: 's:w1', code: 'w1', repo: 'work-repo', travaille: false, pct: 30 }],
    fils: [],
    humains: [{ id: 'h:op@agora' }],
  }, { format: 16 / 9, memoire: null, now: now + 1000 });
  assert.deepEqual(afterFilterSwitch.iles.map((i) => i.repo), ['work-repo']);
  assert.equal(afterFilterSwitch.iles.every((i) => i.n > 0 && i.fade === undefined), true);
});

test('scene resets G5 memory, clears decay timer, reframes and filters /ui/recent on context switch', () => {
  assert.match(SCENE, /const ctxFilter = currentContextFilter\(\);/);
  assert.doesNotMatch(SCENE, /loadFilter\(globalThis\.localStorage\)/);
  assert.match(SCENE, /const contextChanged = graph\.contextMode !== undefined && graph\.contextMode !== ctxMode;/);
  assert.match(SCENE, /if \(graph\.updating\) return;/);
  assert.match(SCENE, /graph\.updating = true;\s*\n\s*try \{ markGraph\(\); \} finally \{ graph\.updating = false; \}/);
  assert.match(SCENE, /if \(applyReset\) \{\s*\n\s*graph\.g5Memoire = null;\s*\n\s*graph\.ilesSig = null;\s*\n\s*graph\.ilesStyle = null;\s*\n\s*clearTimeout\(graph\.decayT\);\s*\n\s*\}\s*\n[\s\S]*?if \(rendered\(\)\.g5\) setG5\(\);/);
  assert.match(SCENE, /const ov = contextFilterOverview\(rawOv, ctxFilter\);/);
  assert.match(SCENE, /if \(contextChanged && !graph\.dragging && graph\.nodes\.size\) frameView\(true, 400\);/);
  assert.match(SCENE, /const r = filterRecentByContext\(rawR, graph\.rawOv, currentContextFilter\(\)\);/);
});

test('view replays the whole Network screen (desktop and phone) on context filter changes', () => {
  assert.match(VIEW, /addEventListener\('agora:context-filter', \(\) => \{\s*\n\s*if \(dataClean && current === 'reseau'\) renderNetwork\(\);/);
  assert.match(VIEW, /contextFilterOverview\(dataClean\.ov, f\)/);
  assert.match(VIEW, /contextFilterPulseLines\(rawLines, dataClean && dataClean\.ov, currentContextFilter\(\)\)/);
});

test('contextFilterOverview hides personal-tagged team completely: perimeter, teammates, foreign sessions, ended liaisons, guests and org halo', () => {
  const ov = {
    window: {
      buckets: 2, series: [2, 2],
      sessions: [
        SESS('w1', ['work'], {
          session_id: 1, is_mine: true,
          liaisons: [{ id: 7, name: 'Home Team', context_tags: ['personal'] }],
        }),
        SESS('ext1', [], {
          session_id: 2, is_mine: false, owner_display_name: 'Alice',
          liaisons: [{ id: 7, name: 'Home Team', context_tags: ['personal'] }],
        }),
        SESS('ext2', [], {
          session_id: 3, is_mine: false, owner_display_name: 'Bob',
          threads: [{ thread_id: 20, messages: 2 }],
        }),
      ],
      threads: [
        THR(1, ['work'], { messages: 1, series: [1, 0] }),
        THR(20, ['work'], {
          messages: 3, series: [1, 2], team_id: 7,
          sharing: { team: { id: 7, name: 'Home Team', context_tags: ['personal'] } },
          sessions: [{ code: 'ext2', messages: 2 }],
        }),
      ],
      humans: [],
      guests: [{ handle: 'gw1@gw', thread_id: 20, active: true }],
    },
    organizations: [{ id: 100, name: 'Family Org', member_count: 3, team_count: 1 }],
    liaisons: [
      { open: false, session_code: null, team: { id: 7, name: 'Home Team', organization_id: 100, context_tags: ['personal'] } },
      { open: true, session_code: null, team: { id: 7, name: 'Home Team', organization_id: 100, context_tags: ['personal'] } },
      { open: true, session_code: 'w1', team: { id: 7, name: 'Home Team', organization_id: 100, context_tags: ['personal'] } },
    ],
    teams: [{
      id: 7, name: 'Home Team', organization_id: 100, organization: 'Family Org',
      context_tags: ['personal'],
      members: [
        { user_id: 1, display_name: 'Me', is_me: true },
        { user_id: 2, display_name: 'Alice', is_me: false },
        { user_id: 3, display_name: 'Bob', is_me: false },
      ],
      agents: [{ name: 'Alice Claude', session_code: null, open: true }],
      shared_threads: [{ id: 20, subject: 'Weekend plan', state: 'open' }],
    }],
    sharing: {
      active: true,
      organizations: [{ id: 100, name: 'Family Org', member_count: 3, team_count: 1 }],
      teams: [{
        id: 7, name: 'Home Team', organization_id: 100, organization: 'Family Org',
        context_tags: ['personal'],
        members: [
          { user_id: 1, display_name: 'Me', is_me: true },
          { user_id: 2, display_name: 'Alice', is_me: false },
        ],
        agents: [{ name: 'Alice Claude', session_code: null, open: true }],
        shared_threads: [{ id: 20, subject: 'Weekend plan', state: 'open' }],
      }],
    },
  };

  const workOv = R.contextFilterOverview(ov, C.filterForMode('work'));
  assert.deepEqual(workOv.window.sessions.map((s) => s.code), ['w1'],
    'foreign sessions ext1 and ext2 vanish with their personal team; own work session w1 stays');
  assert.deepEqual(workOv.window.sessions[0].liaisons, [],
    'hidden personal team liaison badge is pruned from kept own session w1');
  assert.deepEqual(workOv.window.threads.map((t) => t.id), [1],
    'personal team thread 20 vanishes because the team label takes precedence over project tags');
  assert.deepEqual(workOv.window.guests, [],
    'gateway contact on hidden team thread vanishes');
  assert.deepEqual(workOv.liaisons, [],
    'all hidden-team liaisons vanish, including open:false and null session_code');
  assert.deepEqual(workOv.teams, []);
  assert.deepEqual(workOv.organizations, []);
  assert.equal(workOv.sharing.active, false);
  assert.deepEqual(workOv.sharing.teams, []);
  assert.deepEqual(workOv.sharing.organizations, []);
  assert.equal(S.hasActiveSharing(workOv), false);
  assert.equal(S.collectB2SharingModel(workOv, workOv.window.sessions, workOv.window.threads), null);

  // Recent events and watch drawer pulse lines stay consistent with team filtering.
  const recent = R.filterRecentByContext({
    items: [{ id: 1, thread_id: 1 }, { id: 2, thread_id: 20 }],
    deliveries: [{ thread_id: 1 }, { thread_id: 20 }],
  }, ov, C.filterForMode('work'));
  assert.deepEqual(recent.items.map((x) => x.id), [1]);
  assert.deepEqual(recent.deliveries.map((x) => x.thread_id), [1]);

  const pulse = R.contextFilterPulseLines([
    { a: { handle: 'w1@h' }, s: { session_id: 1, code: 'w1' } },
    { a: { handle: 'ext1@h' }, s: { session_id: 2, code: 'ext1' } },
  ], ov, C.filterForMode('work'));
  assert.deepEqual(pulse.map((r) => r.s.code), ['w1']);

  // G5 layout drops B2 perimeter immediately when sharing flips to null on filter switch.
  const b2Full = S.collectB2SharingModel(ov, ov.window.sessions, ov.window.threads);
  const withTeam = G5.layoutG5({
    sessions: [{ id: 's:w1', code: 'w1', repo: 'work-repo', isMine: true, travaille: false, pct: 20 }],
    fils: [],
    humains: [{ id: 'h:me@agora' }],
    sharing: b2Full,
  }, { format: 16 / 9, now: 1_700_000_000_000 });
  assert.ok(withTeam.b2 && withTeam.b2.quarters.length === 1, 'unfiltered layout includes B2 team quarter');

  const afterFilter = G5.layoutG5({
    sessions: [{ id: 's:w1', code: 'w1', repo: 'work-repo', isMine: true, travaille: false, pct: 20 }],
    fils: [],
    humains: [{ id: 'h:me@agora' }],
  }, { format: 16 / 9, memoire: null, now: 1_700_000_001_000 });
  assert.equal(afterFilter.b2, undefined, 'filtered solo layout removes B2 team perimeter immediately');
});

test('contextFilterOverview keeps work, dual and untagged teams while hiding personal-only team peers and org', () => {
  const ov = {
    window: {
      buckets: 1, series: [2],
      sessions: [
        SESS('w1', ['work'], { session_id: 1, is_mine: true }),
        SESS('extPersonal', ['personal'], {
          session_id: 2, is_mine: false, owner_display_name: 'Alice',
          liaisons: [{ id: 7, name: 'Personal Team', context_tags: ['personal'] }],
        }),
        SESS('extBoth', ['personal', 'work'], {
          session_id: 3, is_mine: false, owner_display_name: 'Bob',
          liaisons: [
            { id: 7, name: 'Personal Team', context_tags: ['personal'] },
            { id: 8, name: 'Work Team', context_tags: ['work'] },
          ],
        }),
      ],
      threads: [
        THR(10, ['work'], { messages: 1, series: [1], team_id: 8 }),
        THR(20, ['personal'], { messages: 1, series: [1], team_id: 7 }),
      ],
      humans: [], guests: [],
    },
    organizations: [
      { id: 1, name: 'Family', member_count: 2, team_count: 1 },
      { id: 2, name: 'Work Corp', member_count: 4, team_count: 3 },
    ],
    liaisons: [
      { open: true, session_code: null, team: { id: 7, name: 'Personal Team', organization_id: 1, context_tags: ['personal'] } },
      { open: true, session_code: null, team: { id: 8, name: 'Work Team', organization_id: 2, context_tags: ['work'] } },
    ],
    teams: [
      {
        id: 7, name: 'Personal Team', organization_id: 1, organization: 'Family', context_tags: ['personal'],
        members: [{ user_id: 2, display_name: 'Alice', is_me: false }, { user_id: 3, display_name: 'Bob', is_me: false }],
        agents: [{ name: 'Alice Claude', session_code: null }], shared_threads: [{ id: 20, state: 'open' }],
      },
      {
        id: 8, name: 'Work Team', organization_id: 2, organization: 'Work Corp', context_tags: ['work'],
        members: [{ user_id: 3, display_name: 'Bob', is_me: false }],
        agents: [{ name: 'Bob Claude', session_code: null }], shared_threads: [{ id: 10, state: 'open' }],
      },
      {
        id: 9, name: 'Dual Team', organization_id: 2, organization: 'Work Corp', context_tags: ['personal', 'work'],
        members: [{ user_id: 4, display_name: 'Carol', is_me: false }],
        agents: [], shared_threads: [],
      },
      {
        id: 10, name: 'Untagged Team', organization_id: 2, organization: 'Work Corp', context_tags: [],
        members: [{ user_id: 5, display_name: 'Dave', is_me: false }],
        agents: [], shared_threads: [],
      },
    ],
    sharing: {
      active: true,
      organizations: [
        { id: 1, name: 'Family', member_count: 2, team_count: 1 },
        { id: 2, name: 'Work Corp', member_count: 4, team_count: 3 },
      ],
      teams: [
        { id: 7, name: 'Personal Team', organization_id: 1, organization: 'Family', context_tags: ['personal'], members: [], agents: [{ name: 'Alice Claude' }], shared_threads: [] },
        { id: 8, name: 'Work Team', organization_id: 2, organization: 'Work Corp', context_tags: ['work'], members: [], agents: [{ name: 'Bob Claude' }], shared_threads: [] },
        { id: 9, name: 'Dual Team', organization_id: 2, organization: 'Work Corp', context_tags: ['personal', 'work'], members: [], agents: [], shared_threads: [] },
        { id: 10, name: 'Untagged Team', organization_id: 2, organization: 'Work Corp', context_tags: [], members: [], agents: [], shared_threads: [] },
      ],
    },
  };

  const workOv = R.contextFilterOverview(ov, C.filterForMode('work'));
  assert.deepEqual(workOv.teams.map((t) => t.id), [8, 9, 10]);
  assert.deepEqual(workOv.organizations.map((o) => o.name), ['Work Corp']);
  assert.equal(S.organizationSummary(workOv).name, 'Work Corp');
  assert.deepEqual(workOv.window.sessions.map((s) => s.code), ['w1', 'extBoth']);
  assert.deepEqual(workOv.window.sessions[1].liaisons.map((l) => l.id), [8]);

  const b2 = S.collectB2SharingModel(workOv, workOv.window.sessions, workOv.window.threads);
  assert.ok(b2);
  assert.deepEqual(b2.teams.map((t) => t.id), [8, 9, 10]);
  assert.deepEqual(b2.peers.map((p) => p.name).sort(), ['Bob', 'Carol', 'Dave'],
    'Alice (Personal Team only) vanishes completely and never spawns as a standalone peer');
  assert.deepEqual(b2.standalonePeers, []);
});
