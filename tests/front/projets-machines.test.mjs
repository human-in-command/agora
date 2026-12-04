// Pure unit tests: where the repositories the machines declare stand in the
// directory of projects — which project a declared repository belongs to (its
// presence meets it), the machines of a project and what to approve on each,
// the declared repositories no project claims, and the addresses of the
// Projects screen (repositories-pure.js — neither DOM nor network).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const STATIC = fileURLToPath(new URL('../../sentinel_agora/v2/static/', import.meta.url));
const R = await import(STATIC + 'js/repositories-pure.js');

const HOST = (machine, keys) => ({
  machine, connector: { alive: true },
  repositories: keys.map((key) => ({ key, path: key, name: key.split('/').pop(), tools: ['claude-code'], checked: true })),
});

test('a declared repository meets the presence it is under, above or equal to', () => {
  const d = { key: '/home/u/src/a' };
  assert.equal(R.repositoryMeetsPresence(d, '/home/u/src/a'), true);
  assert.equal(R.repositoryMeetsPresence(d, '/home/u/src/a/'), true);
  // The presence is a sub-folder of the declared repository.
  assert.equal(R.repositoryMeetsPresence(d, '/home/u/src/a/connector'), true);
  // The declared repository is nested in the presence.
  assert.equal(R.repositoryMeetsPresence(d, '/home/u/src'), true);
  // A sibling whose name starts the same way is another folder.
  assert.equal(R.repositoryMeetsPresence(d, '/home/u/src/ab'), false);
  assert.equal(R.repositoryMeetsPresence(d, '/home/u/other'), false);
  assert.equal(R.repositoryMeetsPresence(d, ''), false);
  assert.equal(R.repositoryMeetsPresence({ key: '' }, '/home/u/src/a'), false);
});

test('paths compare without case, with either slash, as the server does', () => {
  assert.equal(R.repositoryMeetsPresence({ key: '/home/u/src/a' }, '/Home/U/SRC/A'), true);
  assert.equal(R.repositoryMeetsPresence({ key: 'c:\\sources\\trading' }, 'C:/Sources/Trading/src'), true);
  assert.equal(R.repositoryMeetsPresence({ key: 'c:\\sources\\trading' }, 'C:/Sources/Trading2'), false);
  // The path serves when the key is missing.
  assert.equal(R.repositoryMeetsPresence({ path: '/home/u/src/a' }, '/home/u/src/a/docs'), true);
});

test('each declared repository belongs to the project whose presence meets it, on its machine only', () => {
  const alpha = { id: 1, display_name: 'u/alpha', presences: [{ machine: 'box1', path: '/home/u/src/alpha' }] };
  const parent = { id: 2, display_name: 'u/lib', presences: [{ machine: 'box1', path: '/home/u/lib' }] };
  const archived = { id: 3, display_name: 'u/old', presences: [{ machine: 'box1', path: '/home/u/src/old', archived_at: '2026-11-01T00:00:00Z' }] };
  const machines = [HOST('box1', ['/home/u/src/alpha', '/home/u/src/old', '/home/u/src/other', '/home/u/lib/x']),
    HOST('box2', ['/home/u/src/alpha', '/home/u/src/beta'])];
  const { claimed, sheetless } = R.placeRepositories([alpha, parent, archived], machines);
  assert.deepEqual([...claimed.keys()], ['box1|/home/u/src/alpha', 'box1|/home/u/lib/x']);
  assert.equal(claimed.get('box1|/home/u/src/alpha'), alpha);
  assert.equal(claimed.get('box1|/home/u/lib/x'), parent);
  // Not claimed: the archived presence does not count, nor a presence declared on another machine.
  assert.deepEqual(sheetless.map((d) => `${d.machine} ${d.key}`), [
    'box1 /home/u/src/old', 'box1 /home/u/src/other', 'box2 /home/u/src/alpha', 'box2 /home/u/src/beta']);
  for (const d of sheetless) assert.equal(d.host.machine, d.machine);
  assert.equal(sheetless[0].name, 'old');
});

test('of two projects meeting the same repository, the first of the directory wins the link', () => {
  const first = { id: 1, presences: [{ machine: 'box1', path: '/home/u/src' }] };
  const second = { id: 2, presences: [{ machine: 'box1', path: '/home/u/src/app' }] };
  const { claimed, sheetless } = R.placeRepositories([first, second], [HOST('box1', ['/home/u/src/app'])]);
  assert.equal(claimed.get('box1|/home/u/src/app'), first);
  assert.deepEqual(sheetless, []);
  assert.deepEqual(R.placeRepositories([], undefined), { claimed: new Map(), sheetless: [] });
});

test('the machines of a project: one entry per presence, in the order served, with what to approve', () => {
  const project = { id: 7, presences: [
    { machine: 'box2', path: '/home/u/src/beta', role: 'copy' },
    { machine: 'box1', path: '/home/u/src/alpha' },
  ] };
  const machines = [HOST('box1', ['/home/u/src/alpha', '/home/u/src/alpha/vendor', '/home/u/src/gamma']),
    HOST('box2', ['/home/u/src/beta']), HOST('box3', ['/home/u/src/alpha'])];
  const entries = R.projectMachines(project, machines);
  assert.deepEqual(entries.map((e) => e.machine), ['box2', 'box1']);
  assert.deepEqual(entries[0].repositories.map((d) => d.key), ['/home/u/src/beta']);
  assert.equal(entries[0].role, 'copy');
  assert.deepEqual(entries[1].repositories.map((d) => d.key), ['/home/u/src/alpha', '/home/u/src/alpha/vendor']);
  assert.equal(entries[1].host.machine, 'box1');
});

test('a project declared at a folder and in a sub-folder shows each repository once, under the deepest presence', () => {
  const project = { id: 8, presences: [
    { machine: 'box1', path: '/home/u/src' },
    { machine: 'box1', path: '/home/u/src/app' },
  ] };
  const machines = [HOST('box1', ['/home/u/src/app/core', '/home/u/src/tool'])];
  const [root, app] = R.projectMachines(project, machines);
  assert.deepEqual(root.repositories.map((d) => d.key), ['/home/u/src/tool']);
  assert.deepEqual(app.repositories.map((d) => d.key), ['/home/u/src/app/core']);
});

test('a machine that declared nothing, or is absent, has nothing to approve', () => {
  const project = { id: 9, presences: [{ machine: 'box9', path: '/home/u/src/a' }, { machine: 'box1', path: '/home/u/src/a' }] };
  const [away, there] = R.projectMachines(project, [HOST('box1', ['/home/u/src/a'])]);
  assert.equal(away.host, null);
  assert.deepEqual(away.repositories, []);
  assert.equal(there.host.machine, 'box1');
  assert.deepEqual(R.projectMachines({ id: 10, presences: [] }, [HOST('box1', ['/x'])]), []);
  assert.deepEqual(R.projectMachines(null, undefined), []);
});

test('the addresses of the Projects screen: a sheet, a project without a sheet, and back', () => {
  assert.equal(R.projectPath(12), '/projects/12');
  const address = R.sheetlessPath('box1', '/home/u/src/a b');
  assert.equal(address, '/projects/sans-fiche/box1/%2Fhome%2Fu%2Fsrc%2Fa%20b');
  assert.deepEqual(R.projectsTarget(['12']), { id: 12 });
  assert.deepEqual(R.projectsTarget(address.split('/').slice(2)), { machine: 'box1', key: '/home/u/src/a b' });
  // A Windows key keeps its backslashes, lower case as the server keys it.
  const windows = R.sheetlessPath('Box1', 'c:\\sources\\trading');
  assert.deepEqual(R.projectsTarget(windows.split('/').slice(2)), { machine: 'Box1', key: 'c:\\sources\\trading' });
  assert.equal(R.projectsTarget([]), null);
  assert.equal(R.projectsTarget(['sans-fiche', 'box1']), null);
  assert.equal(R.projectsTarget(['sans-fiche', 'box1', 'a', 'b']), null);
  assert.equal(R.projectsTarget(['12', 'sheet']), null);
  assert.equal(R.projectsTarget(undefined), null);
});
