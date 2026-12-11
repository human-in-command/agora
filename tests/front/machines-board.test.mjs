// Pure unit tests: the board of the Machines screen (GH #3) — its columns, its rows, what a
// tool can do (machines-board-pure.js — neither DOM nor network).
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const STATIC = fileURLToPath(new URL('../../web/', import.meta.url));
const B = await import(STATIC + 'js/machines-board-pure.js');

const host = (id, machine, more = {}) => ({ id, machine, connector: { alive: true }, sessions: [], installations: [],
  inventory: { tools: [], roots: [] }, repositories: [], ...more });
const column = (p) => B.boardColumns([{ host: p, token: null }])[0];
const repo = (name, more = {}) => ({ key: `/src/${name}`, path: `/src/${name}`, name, declared: true, checked: true, ignored: false, ...more });

test('boardColumns: mine first as served, then each other owner\'s; a token alone has its column', () => {
  const cols = B.boardColumns([
    { host: host(1, 'theirs-b', { mine: false, owner: 'zoe' }), token: null },
    { host: host(2, 'tower'), token: { id: 2 } },
    { host: host(3, 'theirs-a', { mine: false, owner: 'camille' }), token: null },
    { host: host(4, 'laptop', { connector: { alive: false } }), token: null },
    { host: null, token: { id: 5, name: 'new-box' } },
  ]);
  assert.deepEqual(cols.map((c) => [c.name, c.mine, c.owner, c.health]), [
    ['tower', true, null, 'live'], ['laptop', true, null, 'away'], ['new-box', true, null, 'declared_only'],
    ['theirs-a', false, 'camille', 'live'], ['theirs-b', false, 'zoe', 'live'],
  ]);
  assert.deepEqual(B.boardColumns(null), []);
});

test('trustOf: one answer for the confirmed roots, null without one', () => {
  const p = (...roots) => ({ inventory: { roots } });
  const a = { path: '/home/x/src', state: 'confirmed', trust_new: true };
  const b = { path: 'C:\\Work', state: 'confirmed', trust_new: false };
  assert.equal(B.trustOf(p()), null);
  assert.equal(B.trustOf(p({ ...a, state: 'detected' })), null);
  assert.equal(B.trustOf(null), null);
  assert.equal(B.trustOf(p(a)).state, 'on');
  assert.equal(B.trustOf(p(b)).state, 'off');
  assert.deepEqual([B.trustOf(p(a, b)).state, B.trustOf(p(a, b)).trusted], ['partial', ['/home/x/src']]);
  assert.deepEqual(['/home/x/src/', 'C:\\Work', '/', ''].map(B.folderName), ['src', 'Work', '/', '']);
});

test('anyLaunchRight: only where there is another machine to launch on', () => {
  const a = host(1, 'a', { launches_elsewhere: true });
  const b = host(2, 'b', { launches_elsewhere: false });
  assert.equal(B.anyLaunchRight([column(a)], [a]), false);
  assert.equal(B.anyLaunchRight([column(a), column(b)], [a, b]), true);
});

test('toolRows: the most widespread first, the deprecated last, nowhere no row', () => {
  const tools = { 1: [{ outil: 'codex', etat: 'confirmed', version: '1.2' }, { outil: 'old', etat: 'confirmed', deprecie: true }, { outil: 'gone', etat: 'absent' }],
    2: [{ outil: 'codex', etat: 'excluded' }, { outil: 'gemini', etat: 'detected' }, { outil: 'old', etat: 'confirmed' }],
    3: [{ outil: 'gemini', etat: 'detected' }, { outil: 'seen' }] };
  const cols = [column(host(1, 'a')), column(host(2, 'b')), column(host(3, 'c', { mine: false }))];
  const rows = B.toolRows(cols, (p) => tools[p.id]);
  assert.deepEqual(rows.map((r) => r.tool), ['codex', 'gemini', 'seen', 'old']);
  assert.deepEqual([...rows[0].cells].map(([id, x]) => [id, x.state, x.version]), [[1, 'on', '1.2'], [2, 'off', null]]);
  assert.equal(rows[1].cells.get(2).state, 'new');
  assert.equal(rows[1].cells.get(3).state, 'off', 'the choice on someone else\'s machine is not mine');
  assert.deepEqual([rows[2].cells.get(3).state, rows[2].cells.get(3).fixed], ['on', true], 'seen by its sessions only');
});

test('projectRows: a name is a row, on every machine that has it; the ignored ones stay out', () => {
  const a = host(1, 'a', { repositories: [repo('zeta'), repo('Agora'), repo('skip', { checked: false, ignored: true }), repo('wait', { checked: false })] });
  const b = host(2, 'b', { repositories: [repo('agora', { checked: false, state: 'excluded', declared: false }), repo('agora', { key: '/two', checked: false, declared: false })] });
  const rows = B.projectRows([column(a), column(b)]);
  assert.deepEqual(rows.map((r) => [r.name, r.cells.size]), [['Agora', 2], ['wait', 1], ['zeta', 1]]);
  assert.equal(rows[0].cells.get(2).state, 'off');
  assert.equal(rows[0].cells.get(2).repos.length, 2);
  assert.equal(rows[1].cells.get(1).state, 'new');
  assert.deepEqual(B.ignoredRepos(a).map((d) => d.name), ['skip']);
});

test('pendingRows: one row for the same thing on several machines; it leaves the rows below', () => {
  const x = (id, kind, key, machineId, label = key) => ({ id, kind, key, label, machineId });
  const rows = B.pendingRows([x('e', 'enrollment', 'K7'), x('t1', 'tool', 'codex', 1), x('t2', 'tool', 'codex', 2),
    x('r1', 'repository', '/src/app', 1, 'App'), x('r2', 'repository', '/old/app', 1, 'app')]);
  assert.deepEqual(rows.map((r) => [r.kind, r.key, r.items.size]),
    [['enrollment', 'K7', 0], ['tool', 'codex', 2], ['repository', 'app', 1], ['repository', 'app', 1]]);
  assert.deepEqual(B.withoutPending([{ tool: 'codex' }, { tool: 'gemini' }], rows, 'tool'), [{ tool: 'gemini' }]);
  assert.deepEqual(B.withoutPending([{ key: 'app' }, { key: 'other' }], rows, 'repository'), [{ key: 'other' }]);
});

test('knowHow: yes, no, not seen yet, and the machine that differs', () => {
  const yes = { state: 'yes' };
  const no = { state: 'no', reason: 'the tool cannot' };
  const unseen = { state: 'no', reason: 'not declared: no active connector' };
  const s = (caps, state = 'listening') => ({ agent_type: 'codex', state, capabilities: caps });
  const a = host(1, 'a', { sessions: [s({ 'agora/session.wake.push': yes, 'agora/session.busy.read': unseen, 'agora/session.activity.read': yes,
    'agora/session.compact.trigger': no, 'agora/session.tokens.read': yes })] });
  const b = host(2, 'b', { sessions: [s({ 'agora/session.wake.push': yes, 'agora/session.compact.trigger': no, 'agora/session.tokens.read': no }),
    s({ 'agora/session.model.read': yes }, 'ended')],
  installations: [{ tool: 'codex', state: 'confirmed', capabilities: { 'agora/host.session.spawn': yes } }] });
  const know = B.knowHow('codex', [a, b, host(3, 'c')], (x) => x.state !== 'ended');
  const of = (id) => know.find((k) => k.id === id);
  assert.equal(know.length, B.KNOW_HOW.length);
  assert.deepEqual(of('wake'), { id: 'wake', answer: 'yes', except: [] });
  assert.equal(of('state').answer, 'yes', 'busy or activity: one is enough');
  assert.equal(of('launch').answer, 'yes', 'its installation says it');
  assert.equal(of('compact').answer, 'no');
  assert.deepEqual(of('usage'), { id: 'usage', answer: 'yes', except: ['b'] });
  assert.equal(of('model').answer, 'unseen', 'an unreachable session says nothing');
  const order = know.map((k) => k.answer);
  assert.deepEqual(order, [...order].sort((x, y) => ['yes', 'no', 'unseen'].indexOf(x) - ['yes', 'no', 'unseen'].indexOf(y)));
});

test('every phrase of the know-how has its words, and the new modules are in the service worker', async () => {
  const { DICT } = await import(STATIC + 'js/i18n-pure.js');
  for (const [id] of B.KNOW_HOW) assert.ok(DICT.fr[`machines.know_${id}`] && DICT.en[`machines.know_${id}`], id);
  const sw = readFileSync(STATIC + 'pwa/sw.js', 'utf8');
  for (const m of ['machines-board-pure.js', 'tool-icons.js']) assert.ok(sw.includes(`'${m}'`), m);
});

test('toolSessions, projectSessions: what unticking does to the open sessions', () => {
  const p = host(1, 'tower', { sessions: [
    { agent_type: 'claude-code', repo: 'my-app' }, { agent_type: 'cursor-agent', repo: 'my-app' }, { agent_type: 'zcode', repo: 'my_app' },
    { agent_type: 'claude-code', repo: 'other' }, { agent_type: 'claude-code', repo: null }] });
  assert.equal(B.toolSessions(p, 'claude-code'), 3);
  assert.equal(B.toolSessions(p, 'codex'), 0);
  assert.deepEqual(B.projectSessions(p, 'My_App'), { n: 3, stopped: 1, launched: ['zcode'] });
  assert.deepEqual(B.projectSessions(p, 'other'), { n: 1, stopped: 0, launched: [] });
  assert.deepEqual(B.projectSessions(p, 'absent'), { n: 0, stopped: 0, launched: [] });
  assert.deepEqual([B.toolSessions(null, 'codex'), B.projectSessions(null, 'a').n], [0, 0]);
});
