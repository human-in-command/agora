// Pure unit tests: compact progressive-disclosure Machines list view model (#728, Lot 1)
// (machines-list-pure.js — neither DOM nor network).
// COMMAND: node --test tests/front/machines-list.test.mjs
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const STATIC = fileURLToPath(new URL('../../web/', import.meta.url));
const L = await import(STATIC + 'js/machines-list-pure.js');

const col = (id, name, { health = 'live', owner = null, tools = [], repos = [], sessions = [] } = {}) => ({
  id,
  name,
  health,
  owner,
  mine: !owner,
  host: {
    id,
    machine: name,
    sessions,
    repositories: repos,
    _tools: tools,
  },
});

const toolsOf = (host) => (host && host._tools) || [];

test('mergeListViewState preserves valid fields, drops departed openMachine, and falls back safely', () => {
  const saved = {
    openMachine: 2,
    openTab: 'projects',
    machineQuery: 'gpu',
    projectQuery: 'odea',
    projectFilterShown: true,
    status: 'pending',
    showRights: true,
    limit: 50,
  };
  assert.deepEqual(L.mergeListViewState(saved, [1, 2]), saved);
  assert.deepEqual(L.mergeListViewState(saved, null), saved);
  assert.equal(L.mergeListViewState(saved, [1]).openMachine, null);

  const defaults = {
    openMachine: null,
    openTab: 'tools',
    machineQuery: '',
    projectQuery: '',
    projectFilterShown: false,
    status: 'all',
    showRights: false,
    limit: L.MACHINES_PAGE_SIZE,
  };
  for (const bad of [null, 42, { openTab: 'bogus', status: 'bogus', limit: 3 }]) {
    assert.deepEqual(L.mergeListViewState(bad, [1]), defaults);
  }
});

test('pendingCountByMachine counts per-machine decisions and ignores cross-machine enrollments', () => {
  const counts = L.pendingCountByMachine([
    { kind: 'enrollment', machineId: null, key: 'ABC-123' },
    { kind: 'repository', machineId: 1, key: '/src/a' },
    { kind: 'tool', machineId: 1, key: 'codex' },
    { kind: 'root', machineId: 2, key: '/srv/work' },
  ]);
  assert.equal(counts.get(1), 2);
  assert.equal(counts.get(2), 1);
  assert.equal(counts.get(3), undefined);
  assert.equal(L.pendingCountByMachine(null).size, 0);
});

test('machineCounters counts active tools, approved projects, and open sessions cleanly', () => {
  const c = col(1, 'box-a', {
    tools: [
      { outil: 'claude-code', etat: 'confirmed' },
      { outil: 'codex', etat: 'detected' },
      { outil: 'cursor-ide', etat: 'excluded' },
      { outil: 'old-tool', etat: 'absent' },
    ],
    repos: [
      { name: 'alpha', path: '/src/alpha', checked: true, ignored: false },
      { name: 'beta', path: '/src/beta', checked: false, ignored: false },
      { name: 'skip', path: '/src/skip', checked: false, ignored: true },
    ],
    sessions: [{ id: 10 }, { id: 11 }],
  });
  assert.deepEqual(L.machineCounters(c, toolsOf), {
    tools: 2,
    totalTools: 3,
    projects: 1,
    totalProjects: 2,
    sessions: 2,
  });
  assert.deepEqual(L.machineCounters({ id: 9, host: null }, toolsOf), {
    tools: 0, totalTools: 0, projects: 0, totalProjects: 0, sessions: 0,
  });
});

test('statusFilterCounts tallies total, live, away (incl. cut), and pending machines', () => {
  const cols = [
    col(1, 'a', { health: 'live' }),
    col(2, 'b', { health: 'live' }),
    col(3, 'c', { health: 'away' }),
    col(4, 'd', { health: 'cut' }),
  ];
  const pending = new Map([[2, 3], [4, 1]]);
  assert.deepEqual(L.statusFilterCounts(cols, pending), { total: 4, live: 2, away: 2, pending: 2 });
});

test('filterMachineColumns filters by status and accent/case-insensitive search across name, owner, tools, repos', () => {
  const cols = [
    col(1, 'build-eu', {
      health: 'live',
      tools: [{ outil: 'codex', etat: 'confirmed' }, { outil: 'gone', etat: 'absent' }],
      repos: [{ name: 'Éditorial', path: '/srv/editorial' }],
    }),
    col(2, 'gpu-box', {
      health: 'away',
      owner: 'Camille',
      tools: [{ outil: 'gemini', etat: 'confirmed' }],
      repos: [{ name: 'eval-suite', path: '/data/eval' }],
    }),
    col(3, 'studio-win', { health: 'cut', tools: [{ outil: 'vibe', etat: 'confirmed' }] }),
  ];
  const pending = new Map([[1, 2]]);

  assert.deepEqual(L.filterMachineColumns(cols, { status: 'live' }).map((c) => c.name), ['build-eu']);
  assert.deepEqual(L.filterMachineColumns(cols, { status: 'away' }).map((c) => c.name), ['gpu-box', 'studio-win']);
  assert.deepEqual(L.filterMachineColumns(cols, { status: 'pending', pendingCounts: pending }).map((c) => c.name), ['build-eu']);
  assert.deepEqual(L.filterMachineColumns(cols, { query: 'editorial', toolsOf }).map((c) => c.name), ['build-eu']);
  assert.deepEqual(L.filterMachineColumns(cols, { query: 'camille', toolsOf }).map((c) => c.name), ['gpu-box']);
  assert.deepEqual(L.filterMachineColumns(cols, { query: 'VIBE', toolsOf }).map((c) => c.name), ['studio-win']);
  assert.deepEqual(L.filterMachineColumns(cols, { query: 'gone', toolsOf }).map((c) => c.name), [], 'absent tools do not match');
});

test('paginateMachines slices large fleets (150 machines) cleanly into chunks', () => {
  const fleet = Array.from({ length: 150 }, (_, i) => col(i + 1, `node-${i + 1}`));
  const p1 = L.paginateMachines(fleet, 25);
  assert.equal(p1.visible.length, 25);
  assert.equal(p1.remaining, 125);
  assert.equal(p1.total, 150);

  const p2 = L.paginateMachines(fleet, 200);
  assert.equal(p2.visible.length, 150);
  assert.equal(p2.remaining, 0);
});
