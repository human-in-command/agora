// Pure unit tests: the view logic of the Machines screen (GH #3) — when the 20 s tick
// skips a rebuild, and what a rebuild puts back (machines-view-pure.js — neither DOM nor
// network).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const STATIC = fileURLToPath(new URL('../../web/', import.meta.url));
const V = await import(STATIC + 'js/machines-view-pure.js');

// -- the 20 s tick (F4)

test('snapshotOf ignores the server clock, not the data', () => {
  const a = V.snapshotOf({ now: '2026-12-08T10:00:00Z', machines: [{ machine: 'box' }] }, { x: 1 });
  const b = V.snapshotOf({ now: '2026-12-08T10:00:20Z', machines: [{ machine: 'box' }] }, { x: 1 });
  const c = V.snapshotOf({ now: '2026-12-08T10:00:20Z', machines: [{ machine: 'box2' }] }, { x: 1 });
  assert.ok(V.sameSnapshot(a, b));
  assert.ok(!V.sameSnapshot(a, c));
  assert.ok(!V.sameSnapshot(null, a), 'no previous snapshot is never the same');
});

test('sameSkip: only an identical beat on a drawn view, for at most MAX_SAME_AGE_MS', () => {
  const t0 = 1_000_000;
  assert.ok(V.sameSkip({ tick: true, rendered: true, same: true, renderedAt: t0, now: t0 + 20000 }));
  assert.ok(!V.sameSkip({ tick: false, rendered: true, same: true, renderedAt: t0, now: t0 }), 'a user load or an action reread always draws');
  assert.ok(!V.sameSkip({ tick: true, rendered: false, same: true, renderedAt: t0, now: t0 }));
  assert.ok(!V.sameSkip({ tick: true, rendered: true, same: false, renderedAt: t0, now: t0 }));
  assert.ok(!V.sameSkip({ tick: true, rendered: true, same: true, renderedAt: t0, now: t0 + V.MAX_SAME_AGE_MS }),
    'relative times are refreshed after a while');
});

test('typingSkip: bounded in time — 3 beats of 20 s, 1 beat of 120 s', () => {
  const t0 = 1_000_000;
  const run = (beatMs) => {
    let since = null; let skipped = 0;
    for (let i = 0; i < 10; i += 1) {
      const now = t0 + i * beatMs;
      if (!V.typingSkip({ tick: true, typing: true, waitingSince: since, now })) return skipped;
      if (since == null) since = now;
      skipped += 1;
    }
    return skipped;
  };
  assert.equal(run(20000), 3);
  assert.equal(run(120000), 1);
  assert.ok(!V.typingSkip({ tick: true, typing: false, now: t0 }));
  assert.ok(!V.typingSkip({ tick: false, typing: true, now: t0 }));
});

test('restorable: a field gets its value and a caret within bounds back', () => {
  assert.deepEqual(V.restorable({ value: 'ws-lab', start: 2, end: 4 }, 'field'), { value: 'ws-lab', start: 2, end: 4 });
  assert.deepEqual(V.restorable({ value: 'ab', start: 9, end: null }, 'field'), { value: 'ab', start: 2, end: 2 });
  assert.deepEqual(V.restorable({ open: true }, 'fold'), { open: true });
  assert.deepEqual(V.restorable({ hidden: false }, 'box'), { hidden: false });
  assert.equal(V.restorable({ open: true }, 'field'), null);
  assert.equal(V.restorable(undefined, 'fold'), null);
});

// -- the "To decide" banner (lot 3)

const conn = { alive: true };
const repo = (key, more = {}) => ({ key, path: key, name: key.split('/').pop(), tools: ['claude'], declared: true,
  checked: false, ignored: false, ...more });
const host = (machine, more = {}) => ({ machine, connector: conn, sessions: [], installations: [], tool_accounts: [],
  inventory: { tools: [], roots: [] }, repositories: [], ...more });

const busy = host('sentinel', {
  repositories: [repo('/src/zeta'), repo('/src/alpha', { zdr_required: false }), repo('/src/done', { checked: true }),
    repo('/src/skip', { ignored: true }), repo('/src/gone', { declared: false }), repo('/ops/infra')],
  installations: [{ tool: 'claude-code', state: 'confirmed' }, { tool: 'opencode', version: '0.9.2', state: 'detected' }],
  inventory: { tools: [{ tool: 'claude-code', state: 'confirmed' }], roots: [{ path: '/ops', state: 'confirmed' }, { path: '/data', state: 'detected' }] },
  tool_accounts: [7, 8],
});
const accounts = new Map([
  [7, { id: 7, provider_label: 'Anthropic', label: 'pro', machines: [{ machine: 'sentinel', state: 'detected' }] }],
  [8, { id: 8, provider_label: 'OpenAI', label: 'team', machines: [{ machine: 'sentinel', state: 'confirmed' }] }],
]);
const desk = { pending: { items: [{ user_code: 'K7Q-2LM', machine: 'ws-lab', requested_at: '2026-12-08T10:00:00Z' }] }, recent: { items: [] } };

test('pendingActions: kinds in order, ignored and no-longer-declared projects left out', () => {
  const l = V.pendingActions([busy], accounts, desk);
  assert.deepEqual(l.map((x) => x.id), [
    'enrollment||K7Q-2LM',
    'repository|sentinel|/src/alpha', 'repository|sentinel|/ops/infra', 'repository|sentinel|/src/zeta',
    'tool|sentinel|opencode',
    'tool_account|sentinel|7',
    'root|sentinel|/data',
  ]);
  const enr = l[0];
  assert.equal(enr.body, null, 'an enrollment is examined, never decided in one click');
  const infra = l.find((x) => x.key === '/ops/infra');
  assert.equal(infra.root, '/ops');
  assert.equal(infra.zdr, true);
  assert.equal(l.find((x) => x.key === '/src/alpha').zdr, false);
  assert.deepEqual(l.find((x) => x.kind === 'tool_account').body, { kind: 'tool_account', tool_account_id: 7 });
});

test('pendingActions: someone else\'s machine never enters the banner; absent `mine` is mine', () => {
  const theirs = host('gpu-box', { mine: false, owner: 'camille', repositories: [repo('/x/y')] });
  const legacy = host('old', { repositories: [repo('/a/b')] });
  const ids = V.pendingActions([theirs, legacy], new Map(), null).map((x) => x.id);
  assert.deepEqual(ids, ['repository|old|/a/b']);
});

test('pendingActions: without a connector the gestures are disabled, with a reason; unresponsive keeps them', () => {
  const none = host('mac', { connector: null, repositories: [repo('/p/q')] });
  const asleep = host('mini', { connector: { alive: false }, repositories: [repo('/p/r')] });
  const [a, b] = V.pendingActions([none, asleep], new Map(), null);
  assert.equal(a.enabled, false);
  assert.equal(a.reason, 'machines.no_service_tip');
  assert.equal(b.enabled, true, 'a choice is recorded server-side, applies at once');
  assert.deepEqual(V.gestureState({ connector: { alive: false } }), { enabled: true, reason: null });
});

test('pendingActions: nothing to decide gives an empty list', () => {
  assert.deepEqual(V.pendingActions([host('calm')], new Map(), { pending: { items: [] } }), []);
});

test('capPending, pendingFor, pendingCounts share the same list', () => {
  const l = V.pendingActions([busy], accounts, desk);
  assert.deepEqual(V.capPending([]), { visible: [], rest: 0 });
  assert.equal(V.capPending(l.slice(0, 5)).rest, 0);
  assert.equal(V.capPending(l).rest, l.length - 5);
  assert.equal(V.capPending(l).visible.length, 5);
  assert.equal(V.pendingFor(l, 'sentinel'), 6, 'the enrollment is not a machine\'s');
  assert.deepEqual(V.pendingCounts(l), { toConfirm: 3, repos: 3, enrollments: 1 });
});

test('focusAfter: the next line, else the previous one, else the title', () => {
  const l = [{ id: 'a' }, { id: 'b' }, { id: 'c' }];
  assert.equal(V.focusAfter(l, 'a'), 'b');
  assert.equal(V.focusAfter(l, 'c'), 'b');
  assert.equal(V.focusAfter([{ id: 'a' }], 'a'), null);
  assert.equal(V.focusAfter(l, 'zz'), null);
});

test('toolStates: the owner\'s choice overrides the installation unless it is gone', () => {
  const p = { installations: [{ tool: 'a', state: 'detected' }, { tool: 'b', state: 'absent' }],
    inventory: { tools: [{ tool: 'a', state: 'confirmed' }, { tool: 'b', state: 'confirmed' }, { tool: 'c', state: 'detected', version: '1' }] } };
  assert.deepEqual(V.toolStates(p).map((o) => [o.tool, o.state]), [['a', 'confirmed'], ['b', 'absent'], ['c', 'detected']]);
});

// -- compact line, accordion, tabs, filter (lot 4)

test('machineHealth: the five states of a connector', () => {
  assert.equal(V.machineHealth({ connector: { alive: true }, sessions: [] }), 'live');
  assert.equal(V.machineHealth({ connector: { alive: false }, sessions: [] }), 'away');
  assert.equal(V.machineHealth({ access_cut: true, connector: { alive: false }, sessions: [] }), 'cut');
  assert.equal(V.machineHealth({ access_cut: true, connector: null, sessions: [] }), 'cut', 'before it ever declared anything');
  assert.equal(V.machineHealth({ connector: null, sessions: [{}] }), 'no_service');
  assert.equal(V.machineHealth({ connector: null, sessions: [] }), 'declared_only');
});

test('machineCounters: 31 projects of which 3 ignored count 28; sessions by state', () => {
  const repos = Array.from({ length: 31 }, (_, i) => repo(`/r/p${i}`, { checked: i >= 4, ignored: i >= 28 && i < 31 && false }));
  repos[28].ignored = true; repos[28].checked = false;
  repos[29].ignored = true; repos[29].checked = false;
  repos[30].ignored = true; repos[30].checked = false;
  repos[10].missing = true;
  const c = V.machineCounters({ repositories: repos, sessions: [{}, {}, {}] }, ['ecoute', 'ecoute', 'occupee']);
  assert.equal(c.repos.n, 28);
  assert.equal(c.repos.ignored, 3);
  assert.equal(c.repos.toApprove, 4);
  assert.equal(c.repos.missing, 1);
  assert.deepEqual(c.sessions, { n: 3, byState: { ecoute: 2, occupee: 1 } });
});

test('repoSections: to approve, active (most sessions first), others, ignored', () => {
  const repos = [repo('/a/zeta', { checked: true }), repo('/a/Éclair', { checked: true }), repo('/a/agora', { checked: true }),
    repo('/a/new'), repo('/a/gone', { checked: true, missing: true }), repo('/a/skip', { ignored: true }),
    repo('/a/kept', { ignored: true, checked: true })];
  const sessions = [{ repo: 'agora' }, { repo: 'agora' }, { repo: 'zeta' }];
  const s = V.repoSections(repos, sessions);
  assert.deepEqual(s.toApprove.map((d) => d.name), ['new']);
  assert.deepEqual(s.active.map((d) => [d.name, d.nSessions]), [['agora', 2], ['zeta', 1]]);
  assert.deepEqual(s.others.map((d) => d.name), ['Éclair', 'gone', 'kept'], 'accents ignored; an ignored but ticked project stays approved');
  assert.deepEqual(s.ignored.map((d) => d.name), ['skip']);
});

test('sessionGroups: fullest project first, no project last, by state within', () => {
  const order = { ecoute: 0, occupee: 1, injoignable: 2 };
  const items = [
    { s: { code: 'a', repo: 'visum' }, state: 'occupee' },
    { s: { code: 'b', repo: 'agora' }, state: 'occupee' },
    { s: { code: 'c' }, state: 'ecoute' },
    { s: { code: 'd', repo: 'agora' }, state: 'ecoute' },
    { s: { code: 'e', repo: 'agora' }, state: 'occupee' },
    { s: { code: 'f', repo: 'visum' }, state: 'ecoute' },
  ];
  const g = V.sessionGroups(items, order);
  assert.deepEqual(g.map((x) => x.repo), ['agora', 'visum', null]);
  assert.deepEqual(g[0].items.map((x) => x.s.code), ['d', 'b', 'e'], 'state, then server order');
  assert.deepEqual(g[1].items.map((x) => x.s.code), ['f', 'a']);
});

test('legendHead: five projects then the count of the others', () => {
  assert.deepEqual(V.legendHead([1, 2, 3]), { shown: [1, 2, 3], more: 0 });
  const l = Array.from({ length: 11 }, (_, i) => i);
  assert.equal(V.legendHead(l).shown.length, 5);
  assert.equal(V.legendHead(l).more, 6);
});

test('filterItems: accents and case ignored, partial path, empty query keeps all', () => {
  const items = [{ n: 'Éditorial', p: '/srv/themes/editorial' }, { n: 'agora', p: '/home/x/projects/agora' }];
  const f = (x) => [x.n, x.p];
  assert.deepEqual(V.filterItems(items, 'editorial', f).map((x) => x.n), ['Éditorial']);
  assert.deepEqual(V.filterItems(items, 'ÉDITO', f).map((x) => x.n), ['Éditorial']);
  assert.deepEqual(V.filterItems(items, 'projects/ag', f).map((x) => x.n), ['agora']);
  assert.equal(V.filterItems(items, '  ', f).length, 2);
});

test('filterVisible: from 8, and it does not vanish under the user\'s hands', () => {
  assert.equal(V.filterVisible({ n: 7 }), false);
  assert.equal(V.filterVisible({ n: 8 }), true);
  assert.equal(V.filterVisible({ n: 7, wasShown: true, query: 'ag' }), true);
  assert.equal(V.filterVisible({ n: 7, wasShown: true, focused: true }), true);
  assert.equal(V.filterVisible({ n: 7, wasShown: true }), false);
});

test('defaultExpanded: one machine open; few: busy or to decide; many: to decide only; saved wins', () => {
  const card = (machine, sessions = 0) => ({ host: host(machine, { sessions: Array(sessions).fill({}) }), lively: true });
  assert.deepEqual(V.defaultExpanded([card('solo')]), { solo: true });
  const three = [card('busy', 2), card('calm'), card('todo')];
  assert.deepEqual(V.defaultExpanded(three, { todo: 1 }), { busy: true, calm: false, todo: true });
  const ten = Array.from({ length: 10 }, (_, i) => card(`m${i}`, 3));
  const out = V.defaultExpanded(ten, { m4: 2 }, { m7: true, m4: false });
  assert.deepEqual(Object.entries(out).filter(([, v]) => v).map(([k]) => k), ['m7']);
  const token = { host: null, token: { name: 'lone' }, lively: false };
  assert.deepEqual(V.defaultExpanded([card('a'), token]), { a: false, lone: false });
});

test('defaultTab: the saved one, else Sessions if any, else Tools without a tool, else Projects', () => {
  assert.equal(V.defaultTab({ sessions: [{}] }), 'sessions');
  assert.equal(V.defaultTab({ sessions: [] }), 'repos');
  assert.equal(V.defaultTab({ sessions: [], noTool: true }), 'tools', 'no tool: the tab that says what to do');
  assert.equal(V.defaultTab({ sessions: [{}], noTool: true }), 'sessions');
  assert.equal(V.defaultTab({ sessions: [{}] }, 'settings'), 'settings');
  assert.equal(V.defaultTab({ sessions: [] }, 'nope'), 'repos');
});

test('mergeViewState: machines that left are purged; null keeps all', () => {
  const prev = { open: { a: true, gone: true }, tab: { a: 'tools', gone: 'repos' },
    query: { 'a|repos': 'x', 'gone|repos': 'y' }, shown: { 'a|repos': true, 'gone|tools': true } };
  assert.deepEqual(V.mergeViewState(prev, ['a']), { open: { a: true }, tab: { a: 'tools' },
    query: { 'a|repos': 'x' }, shown: { 'a|repos': true } });
  assert.deepEqual(V.mergeViewState(prev, null), prev);
  assert.deepEqual(V.mergeViewState(42, ['a']), { open: {}, tab: {}, query: {}, shown: {} });
});

// -- the beat is not stopped by a list filter (retouch after the demo captures)

test('a list filter is poll-free: busy() ignores it, the Machines view bounds its own wait', async () => {
  const { readFileSync } = await import('node:fs');
  const state = readFileSync(STATIC + 'js/state.js', 'utf8');
  const machines = readFileSync(STATIC + 'js/machines.js', 'utf8');
  const busyFn = state.slice(state.indexOf('export function busy('), state.indexOf('\n}\n', state.indexOf('export function busy(')));
  assert.match(busyFn, /data-poll-free/, 'busy() skips poll-free fields');
  assert.match(machines, /class: 'mc-filter'[\s\S]{0,300}pollFree: ''/, 'the filter of a list is poll-free');
});

test('launchesElsewhere: a box on my machines as soon as I have two', () => {
  const a = { id: 1, launches_elsewhere: true };
  const b = { id: 2, launches_elsewhere: false };
  const theirs = { id: 3, mine: false };
  assert.equal(V.launchesElsewhere(a, [a, b]), true);
  assert.equal(V.launchesElsewhere(b, [a, b, theirs]), false);
  assert.equal(V.launchesElsewhere(a, [a]), null, 'nowhere else to launch');
  assert.equal(V.launchesElsewhere(a, [a, theirs]), null, 'not on the machine of someone else');
  assert.equal(V.launchesElsewhere(theirs, [a, theirs]), null, 'the setting of someone else is not mine');
});
