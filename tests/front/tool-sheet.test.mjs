// Pure unit tests: the sheet of a tool and the comparison of the tools, Machines screen
// (tool-sheet-pure.js — neither DOM nor network).
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const STATIC = fileURLToPath(new URL('../../web/', import.meta.url));
const T = await import(STATIC + 'js/tool-sheet-pure.js');

const host = (id, machine, more = {}) => ({ id, machine, sessions: [], installations: [], ...more });
const yes = { state: 'yes' };
const no = { state: 'no', reason: 'adapter codex does not implement it' };
const silent = (reason) => ({ state: 'no', reason });
const session = (tool, capabilities, state = 'listening') => ({ agent_type: tool, state, capabilities });
const installed = (tool, capabilities, state = 'confirmed') => ({ tool, state, capabilities });

test('toolsTarget, toolPath: the address of a sheet and of the comparison', () => {
  assert.equal(T.toolsTarget([]), null);
  assert.equal(T.toolsTarget(['elsewhere']), null);
  assert.deepEqual(T.toolsTarget(['tools']), { compare: true });
  assert.deepEqual(T.toolsTarget(['tools', '']), { compare: true });
  assert.deepEqual(T.toolsTarget(['tools', '%E0%A4%A']), { compare: true }, 'a broken address');
  assert.equal(T.toolPath('a tool/x'), '/machines/tools/a%20tool%2Fx');
  assert.deepEqual(T.toolsTarget(T.toolPath('a tool/x').split('/').slice(2)), { tool: 'a tool/x' });
});

test('knowHow: yes, no, not seen yet, and the machine that differs', () => {
  const a = host(1, 'a', { sessions: [session('codex', { 'agora/session.wake.push': yes, 'agora/session.busy.read': silent('not declared'),
    'agora/session.activity.read': yes, 'agora/session.compact.trigger': no, 'agora/session.tokens.read': yes })] });
  const b = host(2, 'b', { sessions: [session('codex', { 'agora/session.wake.push': yes, 'agora/session.compact.trigger': no, 'agora/session.tokens.read': no }),
    session('codex', { 'agora/session.model.read': yes }, 'unreachable')],
  installations: [installed('codex', { 'agora/host.session.spawn': yes })] });
  const know = T.knowHow('codex', [a, b, host(3, 'c')]);
  const of = (id) => know.find((k) => k.id === id);
  assert.equal(know.length, T.KNOW_HOW.length);
  assert.deepEqual([of('wake').answer, of('wake').except], ['yes', []]);
  assert.equal(of('state').answer, 'yes', 'busy or activity: one is enough');
  assert.equal(of('launch').answer, 'yes', 'its installation says it');
  assert.equal(of('compact').answer, 'no');
  assert.deepEqual([of('usage').answer, of('usage').except], ['yes', ['b']]);
  assert.equal(of('model').answer, 'yes', 'a session out of reach still says what its tool can do');
  assert.equal(of('models').answer, 'unseen');
  assert.deepEqual([...new Set(know.map((k) => k.subject))], ['launch', 'talk', 'follow', 'plan'], 'by subject');
});

test('knowHow: what Odea does not know is never "it cannot"', () => {
  for (const reason of ['not declared', 'not declared: no active connector', 'session has ended', 'no account attached to this session',
    "tool detected on this machine, to be confirmed by the owner in Odea's Machines view", "tool excluded by the owner in Odea's Machines view"]) {
    const p = host(1, 'a', { installations: [installed('codex', { 'agora/session.terminate': silent(reason) })] });
    assert.equal(T.knowHow('codex', [p]).find((k) => k.id === 'close').answer, 'unseen', reason);
  }
  assert.ok(T.knowHow('nothing', []).every((k) => k.answer === 'unseen'));
});

test('knowHow: structured kind takes precedence over reason regex and reads agora/host.models.list', () => {
  const p = host(1, 'a', {
    installations: [installed('gemini', {
      'agora/host.models.list': { state: 'yes', kind: 'yes' },
      'agora/session.permission.answer': { state: 'no', kind: 'not_applicable', reason: 'runs in autonomous bypass mode' },
      'agora/host.sessions.list': { state: 'no', kind: 'not_applicable', reason: 'only spawned conversations are tracked' },
      'agora/account.quota.read': { state: 'no', kind: 'unavailable', reason: 'no recent Codex session rate limit reported' },
      'agora/session.compact.trigger': { state: 'no', kind: 'unsupported', reason: 'not declared' },
    })],
  });
  const know = T.knowHow('gemini', [p]);
  const of = (id) => know.find((k) => k.id === id);
  assert.equal(of('models').answer, 'yes', 'host.models.list maps to models');
  assert.equal(of('permission').answer, 'unseen', 'not_applicable is never a refusal');
  assert.equal(of('find').answer, 'unseen', 'not_applicable is never a refusal');
  assert.equal(of('quota').answer, 'unseen', 'unavailable transient reason is never a refusal');
  assert.equal(of('compact').answer, 'no', 'unsupported kind beats NOT_A_REFUSAL regex');
  assert.equal(T.abilities([p]).filter((a) => a.name).length, 0, 'agora/host.models.list is known in KNOW_HOW');
});

test('abilities: one that a connector starts declaring shows up by itself, by subject', () => {
  const p = host(1, 'a', { installations: [installed('codex', { 'agora/session.plan.read': yes, 'agora/session.image_paste': no,
    'agora/host.session.resume': yes, 'agora/account.price.read': yes, 'mcp/calendar': yes, 'agora/host.fs.browse': yes })] });
  const extra = T.abilities([p]).filter((a) => a.name).map((a) => [a.id, a.subject, a.name]);
  assert.deepEqual(extra, [['agora/host.session.resume', 'launch', 'Host session resume'], ['agora/session.image_paste', 'talk', 'Session image paste'],
    ['agora/session.plan.read', 'follow', 'Session plan read'], ['agora/account.price.read', 'plan', 'Account price read'], ['mcp/calendar', 'more', 'Calendar']]);
  const know = T.knowHow('codex', [p]);
  assert.equal(know.find((k) => k.id === 'agora/session.plan.read').answer, 'yes');
  assert.equal(know.find((k) => k.id === 'agora/session.image_paste').answer, 'no');
  assert.equal(T.knowHow('other', [p]).find((k) => k.id === 'mcp/calendar').answer, 'unseen', 'the other tools have not said');
});

test('verdict: the sentence under the name', () => {
  const list = (y, n, u) => [...Array(y).fill('yes'), ...Array(n).fill('no'), ...Array(u).fill('unseen')].map((answer) => ({ answer }));
  const kind = (...x) => T.verdict(list(...x)).kind;
  assert.equal(kind(13, 0, 0), 'all');
  assert.equal(kind(10, 3, 0), 'but');
  assert.equal(kind(8, 5, 0), 'some');
  assert.equal(kind(2, 3, 0), 'some', 'more lacks than skills');
  assert.equal(kind(2, 2, 9), 'seen');
  assert.equal(kind(0, 4, 9), 'none');
  assert.deepEqual(T.verdict(list(8, 5, 0)), { kind: 'some', yes: 8, no: 5, unseen: 0, total: 13 });
});

test('bySubject, shortVersion', () => {
  const know = [{ id: 'a', subject: 'plan', answer: 'yes' }, { id: 'b', subject: 'launch', answer: 'yes' }, { id: 'c', subject: 'talk', answer: 'no' }];
  assert.deepEqual(T.bySubject(know, 'yes').map((g) => [g.subject, g.items.length]), [['launch', 1], ['plan', 1]]);
  assert.deepEqual(T.bySubject(know).map((g) => g.subject), ['launch', 'talk', 'plan']);
  assert.equal(T.shortVersion('2026.12.10-878bda3'), '2026.12.10');
  assert.equal(T.shortVersion('1.5.29-beta'), '1.5.29-beta');
  assert.equal(T.shortVersion(null), '');
});

test('compareRows: every tool against every ability, and what sets them apart', () => {
  const p = host(1, 'a', { installations: [
    installed('codex', { 'agora/host.session.spawn': yes, 'agora/session.terminate': yes }),
    installed('gemini', { 'agora/host.session.spawn': no, 'agora/session.terminate': yes })] });
  const rows = T.compareRows(['codex', 'gemini', 'vibe'], [p]);
  const of = (id) => rows.find((r) => r.id === id);
  assert.equal(rows.length, T.KNOW_HOW.length);
  assert.deepEqual([...of('launch').answers], [['codex', 'yes'], ['gemini', 'no'], ['vibe', 'unseen']]);
  assert.equal(of('launch').differs, true);
  assert.equal(of('close').differs, false, 'what was not seen does not set apart');
});

test('every ability and subject has its words, and the new modules are in the service worker', async () => {
  const { DICT } = await import(STATIC + 'js/i18n-pure.js');
  const has = (key) => assert.ok(DICT.fr[key] && DICT.en[key], key);
  for (const [id] of T.KNOW_HOW) for (const end of ['', '_yes', '_no']) has(`machines.know_${id}${end}`);
  for (const s of T.SUBJECTS) has(`machines.subject_${s}`);
  const sw = readFileSync(STATIC + 'pwa/sw.js', 'utf8');
  for (const m of ['machines-board-pure.js', 'tool-icons.js', 'tool-sheet.js', 'tool-sheet-pure.js']) assert.ok(sw.includes(`'${m}'`), m);
  assert.ok(readFileSync(STATIC + 'index.html', 'utf8').includes('/static/css/tool-sheet.css'));
});
