// Pure unit tests: the view logic of the Machines screen (GH #3) — when the 20 s tick
// skips a rebuild, and what a rebuild puts back (machines-view-pure.js — neither DOM nor
// network).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const STATIC = fileURLToPath(new URL('../../web/', import.meta.url));
const V = await import(STATIC + 'js/machines-view-pure.js');
const { underRoot } = await import(STATIC + 'js/machines-pure.js');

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

// -- what awaits a decision

const conn = { alive: true };
const repo = (key, more = {}) => ({ key, path: key, name: key.split('/').pop(), tools: ['claude'], declared: true,
  checked: false, ignored: false, ...more });
const host = (machine, more = {}) => ({ machine, connector: conn, sessions: [], installations: [], tool_accounts: [],
  inventory: { tools: [], roots: [] }, repositories: [], ...more });

const busy = host('sentinel', {
  id: 1,
  repositories: [repo('/src/zeta'), repo('/src/alpha'), repo('/src/done', { checked: true }),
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

test('pendingActions: kinds in order, tool accounts auto-confirmed, ignored and no-longer-declared projects left out', () => {
  assert.equal(V.PENDING_KINDS.includes('tool_account'), false, 'tool_account is removed from PENDING_KINDS');
  const l = V.pendingActions([busy], accounts, desk);
  assert.deepEqual(l.map((x) => x.id), [
    'enrollment||K7Q-2LM',
    'tool|sentinel|opencode',
    'root|sentinel|/data',
    'repository|sentinel|/src/alpha', 'repository|sentinel|/ops/infra', 'repository|sentinel|/src/zeta',
  ]);
  const enr = l[0];
  assert.equal(enr.body, null, 'an enrollment is examined, never decided in one click');
  const infra = l.find((x) => x.key === '/ops/infra');
  assert.equal(infra.root, '/ops');
  assert.equal('zdr' in infra, false, 'legacy per-path zdr_required was removed in favor of project client_zdr');
  assert.equal(l.some((x) => x.kind === 'tool_account'), false, 'tool accounts are auto-confirmed and never await confirmation');
});

test('pendingActions uses case-sensitive root matching on Linux', () => {
  const machine = host('linux', {
    repositories: [repo('/Ops/project')],
    inventory: { tools: [], roots: [{ path: '/ops', state: 'confirmed' }] },
  });
  const item = V.pendingActions([machine], new Map(), null).find((entry) => entry.kind === 'repository');
  assert.equal(item.root, null);
});

test('pendingActions: someone else\'s machine never awaits me; absent `mine` is mine', () => {
  const theirs = host('gpu-box', { mine: false, owner: 'camille', repositories: [repo('/x/y')] });
  const legacy = host('old', { repositories: [repo('/a/b')] });
  const ids = V.pendingActions([theirs, legacy], new Map(), null).map((x) => x.id);
  assert.deepEqual(ids, ['repository|old|/a/b']);
});

test('pendingActions: without a connector the gestures are disabled; offline machines have no quick actions', () => {
  const none = host('mac', { connector: null, repositories: [repo('/p/q')] });
  const asleep = host('mini', { connector: { alive: false }, repositories: [repo('/p/r')] });
  const [a] = V.pendingActions([none, asleep], new Map(), null);
  assert.equal(a.enabled, false);
  assert.equal(a.reason, 'machines.no_service_tip');
  assert.equal(a.id, 'repository|mac|/p/q');
  assert.deepEqual(V.pendingActions([asleep], new Map(), null), []);
});

test('pendingActions: a project its owner unticked is decided, it does not come back', () => {
  const p = host('tower', { id: 1, repositories: [repo('/a/no', { state: 'excluded' }), repo('/a/new', { state: 'detected' })] });
  assert.deepEqual(V.pendingActions([p], new Map(), null).map((x) => x.key), ['/a/new']);
});

test('pendingActions: nothing to decide gives an empty list', () => {
  assert.deepEqual(V.pendingActions([host('calm')], new Map(), { pending: { items: [] } }), []);
});

test('capPending, pendingFor share the same list', () => {
  const l = V.pendingActions([busy], accounts, desk);
  assert.deepEqual(V.capPending([]), { visible: [], rest: 0 });
  assert.equal(V.capPending(l.slice(0, 5)).rest, 0);
  assert.equal(V.capPending(l).rest, l.length - 5);
  assert.equal(V.capPending(l).visible.length, 5);
  assert.equal(V.pendingFor(l, 1), 5, 'the enrollment is not a machine\'s');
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

// -- one machine

test('machineHealth: the five states of a connector', () => {
  assert.equal(V.machineHealth({ connector: { alive: true }, sessions: [] }), 'live');
  assert.equal(V.machineHealth({ connector: { alive: false }, sessions: [] }), 'away');
  assert.equal(V.machineHealth({ access_cut: true, connector: { alive: false }, sessions: [] }), 'cut');
  assert.equal(V.machineHealth({ access_cut: true, connector: null, sessions: [] }), 'cut', 'before it ever declared anything');
  assert.equal(V.machineHealth({ connector: null, sessions: [{}] }), 'no_service');
  assert.equal(V.machineHealth({ connector: null, sessions: [] }), 'declared_only');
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

test('mergeViewState: what names a machine that left is dropped; null keeps all', () => {
  const prev = { sel: 2, panel: { id: 2, kind: 'details' }, query: 'ag', shown: true };
  assert.deepEqual(V.mergeViewState(prev, [1, 2]), prev);
  assert.deepEqual(V.mergeViewState(prev, null), prev);
  assert.deepEqual(V.mergeViewState(prev, [1]), { ...prev, sel: null, panel: null });
  const empty = { sel: null, panel: null, query: '', shown: false };
  for (const bad of [null, 42, { panel: { id: 1, kind: 'nope' } }]) assert.deepEqual(V.mergeViewState(bad, [1]), empty);
});

// -- the beat is not stopped by a list filter (retouch after the demo captures)

test('a list filter is poll-free: busy() ignores it, the Machines view bounds its own wait', async () => {
  const { readFileSync } = await import('node:fs');
  const state = readFileSync(STATIC + 'js/state.js', 'utf8');
  const machines = readFileSync(STATIC + 'js/machines.js', 'utf8');
  const busyFn = state.slice(state.indexOf('export function busy('), state.indexOf('\n}\n', state.indexOf('export function busy(')));
  assert.match(busyFn, /data-poll-free/, 'busy() skips poll-free fields');
  assert.match(machines, /class: 'mb-filter'[\s\S]{0,300}pollFree: ''/, 'the filter of a list is poll-free');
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

test('repository root matching stays case-sensitive on Linux', () => {
  assert.equal(underRoot('/Ops/infra', ['/ops']), null);
  assert.equal(underRoot('/ops/infra', ['/ops']), '/ops');
});
