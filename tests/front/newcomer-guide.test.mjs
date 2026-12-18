// Newcomer guide of For You (#1049): the pure logic that draws what the server decided.
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { stepViews, installLine, toolLink, approvalBody, subjectOf, askBody, launchedThread, welcomeName, launchFailureText } from '../../web/js/newcomer-guide-pure.js';

const guide = (over = {}) => ({
  steps: [{ id: 'connect', state: 'done' }, { id: 'agent', state: 'done' }, { id: 'ask', state: 'current' }],
  machine: 'laptop', agents: [{ machine_id: 7, machine: 'laptop', tool: 'x-tool', name: 'X', state: 'ready' }],
  recommended: null, others: [], ask: { machine: 'laptop', tool: 'x-tool', name: 'X' }, ...over,
});

test('stepViews numbers the steps and says what a done step chose', () => {
  const v = stepViews(guide());
  assert.deepEqual(v.map((s) => [s.n, s.id, s.state]), [[1, 'connect', 'done'], [2, 'agent', 'done'], [3, 'ask', 'current']]);
  assert.deepEqual(v[0].done, { key: 'guide.done_machine', params: { machine: 'laptop' } });
  assert.deepEqual(v[1].done, { key: 'guide.done_agent', params: { agent: 'X' } });
  assert.equal(v[2].done, null);
});

test('installLine takes the line of the system, else the first the tool has', () => {
  const tool = { install: { linux: 'L', windows: 'W' } };
  assert.equal(installLine(tool, 'windows'), 'W');
  assert.equal(installLine(tool, 'macos'), 'L');
  assert.equal(installLine(tool, null), 'L');
  assert.equal(installLine({ install: {} }, 'linux'), '');
  assert.equal(installLine(null, 'linux'), '');
});

test('toolLink points to the official page, else to the Machines screen', () => {
  assert.deepEqual(toolLink({ doc_url: 'https://e.test' }), { href: 'https://e.test', external: true });
  assert.deepEqual(toolLink({ doc_url: '' }), { href: '/machines', external: false });
});

test('approvalBody is the existing tool approval', () => {
  assert.deepEqual(approvalBody(guide().agents[0]), { machine_id: 7, kind: 'tool', key: 'x-tool', state: 'confirmed' });
});

test('askBody opens a thread with the approved agent and chooses nothing else', () => {
  const b = askBody(guide(), '  What does this folder do?\nMore detail  ');
  assert.deepEqual(b, { machine: 'laptop', tool: 'x-tool', brief: 'What does this folder do?\nMore detail',
    starter: true, new_thread: { subject: 'What does this folder do?' } });
  assert.equal(askBody(guide(), ' a '), null);
  assert.equal(askBody(guide({ ask: null }), 'long enough'), null);
});

test('subjectOf cuts a long first line at a word', () => {
  const s = subjectOf(`${'word '.repeat(40)}end`);
  assert.ok(s.length <= 80 && !s.endsWith(' '));
});

test('launchedThread reads the thread of the launch answer', () => {
  assert.equal(launchedThread({ action: { thread_id: 12 } }), 12);
  assert.equal(launchedThread({ thread_id: 5 }), 5);
  assert.equal(launchedThread({}), null);
});

test('a refused first question is said in the interface language, never the raw server text', () => {
  const raw = 'model claude-haiku-5-5 is not in tool claude-code catalog on machine nomade';
  const model = launchFailureText({ status: 422, body: { error: 'invalid_field', why: raw, fields: [{ name: 'model', problem: 'not in tool catalog' }] } }, {}, 'Claude Code');
  assert.doesNotMatch(model, /catalog|model claude/);
  assert.match(model, /Claude Code/);
  const other = launchFailureText({ status: 500, body: { error: 'internal', why: 'boom' } }, {}, 'Claude Code');
  assert.doesNotMatch(other, /boom/);
  assert.notEqual(model, other);
  const known = launchFailureText({ status: 409, body: { error: 'tool_to_confirm', tool: 'x', machine: 'm' } }, { tool: 'x', machine: 'm' }, 'X');
  assert.match(known, /m/);
});

test('a connector that cannot prepare the starter folder is told to update, in the interface language', () => {
  const text = launchFailureText({ status: 409, body: { error: 'starter_unavailable', why: 'The connector of machine', details: { machine: 'laptop', tool: 't' } } }, {}, 'OpenCode');
  assert.match(text, /laptop/);
  assert.match(text, /OpenCode/);
  assert.doesNotMatch(text, /The connector of machine/);
});

test('welcomeName falls back from display name to login', () => {
  assert.equal(welcomeName({ display_name: 'Emma', login: 'e' }), 'Emma');
  assert.equal(welcomeName({ display_name: null, login: 'e' }), 'e');
  assert.equal(welcomeName(null), '');
});

test('the guide modules are registered in sw.js, and no tool name is written in them', () => {
  const sw = readFileSync(new URL('../../web/pwa/sw.js', import.meta.url), 'utf8');
  for (const m of ['newcomer-guide.js', 'newcomer-guide-pure.js']) assert.ok(sw.includes(`'${m}'`), m);
  for (const f of ['newcomer-guide.js', 'newcomer-guide-pure.js']) {
    const src = readFileSync(new URL(`../../web/js/${f}`, import.meta.url), 'utf8');
    assert.doesNotMatch(src, /opencode|claude|codex|gemini/i, f);
  }
});
