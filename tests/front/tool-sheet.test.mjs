// Pure unit tests: the sheet of a tool and the comparison of the tools, Machines screen
// (tool-sheet-pure.js — neither DOM nor network).
// COMMAND: node --test tests/front/tool-sheet.test.mjs
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const STATIC = fileURLToPath(new URL('../../web/', import.meta.url));
const T = await import(STATIC + 'js/tool-sheet-pure.js');

const host = (id, machine, more = {}) => ({ id, machine, sessions: [], installations: [], ...more });
const yes = { state: 'yes', kind: 'yes' };
const unsupported = (reason = 'adapter codex does not implement it') => ({ state: 'no', kind: 'unsupported', reason });
const unavailable = (reason) => ({ state: 'no', kind: 'unavailable', reason });
const notApplicable = (reason) => ({ state: 'no', kind: 'not_applicable', reason });
const legacyNo = { state: 'no', reason: 'adapter codex does not implement it' };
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

test('knowHow: yes, unsupported, unseen, and the machine that differs', () => {
  const a = host(1, 'a', { sessions: [session('codex', { 'odea/session.wake.push': yes, 'odea/session.busy.read': silent('not declared'),
    'odea/session.activity.read': yes, 'odea/session.effort.set': unsupported(), 'odea/session.tokens.read': yes })] });
  const b = host(2, 'b', { sessions: [session('codex', { 'odea/session.wake.push': yes, 'odea/session.effort.set': unsupported(), 'odea/session.tokens.read': legacyNo }),
    session('codex', { 'odea/session.model.read': yes }, 'unreachable')],
  installations: [installed('codex', { 'odea/host.session.spawn': yes })] });
  const know = T.knowHow('codex', [a, b, host(3, 'c')]);
  const of = (id) => know.find((k) => k.id === id);
  assert.equal(know.length, T.KNOW_HOW.length - 1, 'compact is hidden while 0 adapters declare it yes');
  assert.equal(of('compact'), undefined);
  assert.equal(of('quota'), undefined, 'quota belongs to Subscriptions');
  assert.deepEqual([of('wake').answer, of('wake').except], ['yes', []]);
  assert.equal(of('state').answer, 'yes', 'busy or activity: one is enough');
  assert.equal(of('launch').answer, 'yes', 'its installation says it');
  assert.equal(of('effort').answer, 'unsupported');
  assert.deepEqual([of('usage').answer, of('usage').except], ['yes', ['b']]);
  assert.equal(of('model').answer, 'yes', 'a session out of reach still says what its tool can do');
  assert.equal(of('models').answer, 'unseen');
  assert.deepEqual([...new Set(know.map((k) => k.subject))], ['launch', 'talk', 'follow', 'plan'], 'by subject');
});

test('knowHow: legacy fallback never mistakes silent reasons for unsupported', () => {
  for (const reason of ['not declared', 'not declared: no active connector', 'session has ended', 'no account attached to this session',
    "tool detected on this machine, to be confirmed by the owner in Odea's Machines view", "tool excluded by the owner in Odea's Machines view"]) {
    const p = host(1, 'a', { installations: [installed('codex', { 'odea/session.terminate': silent(reason) })] });
    assert.equal(T.knowHow('codex', [p]).find((k) => k.id === 'close').answer, 'unseen', reason);
  }
  assert.ok(T.knowHow('nothing', []).every((k) => k.answer === 'unseen'));
});

test('knowHow: distinguishes structured yes, unsupported, unavailable, and not_applicable; excludes quota; unhides compact dynamically', () => {
  const p = host(1, 'alpha', {
    installations: [
      installed('gemini', {
        'odea/host.models.list': yes,
        'odea/session.permission.answer': notApplicable('runs in autonomous bypass mode'),
        'odea/host.sessions.list': notApplicable('only spawned conversations are tracked'),
        'odea/account.quota.read': unavailable('no recent rate limit reported'),
        'odea/session.effort.set': unsupported('not declared'),
        'odea/session.wake.push': unavailable('CLI login required on alpha'),
      }),
      installed('claude-code', {
        'odea/session.compact.trigger': yes,
      }),
    ],
  });
  const know = T.knowHow('gemini', [p]);
  const of = (id) => know.find((k) => k.id === id);
  assert.equal(of('models').answer, 'yes', 'host.models.list maps to models');
  assert.equal(of('permission').answer, 'not_applicable', 'not_applicable stays distinct and is never a lack');
  assert.deepEqual(of('permission').notApplicable, [{ machine: 'alpha', reason: 'runs in autonomous bypass mode', code: null }]);
  assert.equal(of('find').answer, 'not_applicable');
  assert.equal(of('wake').answer, 'unavailable', 'unavailable stays distinct with per-machine reason');
  assert.deepEqual(of('wake').unavailable, [{ machine: 'alpha', reason: 'CLI login required on alpha', code: null }]);
  assert.equal(of('effort').answer, 'unsupported', 'structured unsupported beats legacy regex');
  assert.equal(of('quota'), undefined, 'quota is excluded even when declared');
  assert.equal(of('compact').answer, 'unseen', 'compact reappears automatically once any adapter declares it yes');
  assert.equal(T.knowHow('claude-code', [p]).find((k) => k.id === 'compact').answer, 'yes');
  assert.equal(T.abilities([p]).filter((a) => a.name).length, 0, 'known and excluded capabilities never leak as extras');
});

test('knowHow: machine-local unavailable does not degrade another machine yes, yet preserves local detail', () => {
  const a = host(1, 'alpha', { installations: [installed('codex', { 'odea/host.models.list': yes })] });
  const b = host(2, 'beta', { installations: [installed('codex', { 'odea/host.models.list': unavailable('not logged in') })] });
  const models = T.knowHow('codex', [a, b]).find((k) => k.id === 'models');
  assert.equal(models.answer, 'yes');
  assert.deepEqual(models.except, []);
  assert.deepEqual(models.unavailable, [{ machine: 'beta', reason: 'not logged in', code: null }]);
});

test('abilities: unknown connector capabilities show up by subject while machine and quota caps stay excluded', () => {
  const p = host(1, 'a', { installations: [installed('codex', { 'odea/session.plan.read': yes, 'odea/session.image_paste': unsupported(),
    'odea/host.session.resume': yes, 'odea/account.price.read': yes, 'mcp/calendar': yes,
    'odea/host.fs.browse': yes, 'odea/account.quota.read': yes })] });
  const extra = T.abilities([p]).filter((a) => a.name).map((a) => [a.id, a.subject, a.name]);
  assert.deepEqual(extra, [['odea/host.session.resume', 'launch', 'Host session resume'], ['odea/session.image_paste', 'talk', 'Session image paste'],
    ['odea/session.plan.read', 'follow', 'Session plan read'], ['odea/account.price.read', 'plan', 'Account price read'], ['mcp/calendar', 'more', 'Calendar']]);
  const know = T.knowHow('codex', [p]);
  assert.equal(know.find((k) => k.id === 'odea/session.plan.read').answer, 'yes');
  assert.equal(know.find((k) => k.id === 'odea/session.image_paste').answer, 'unsupported');
  assert.equal(T.knowHow('other', [p]).find((k) => k.id === 'mcp/calendar').answer, 'unseen', 'the other tools have not said');
});

test('verdict: counts unsupported as lacks and never penalizes unavailable or not_applicable', () => {
  const list = (y, unsup, u, unavail = 0, na = 0) => [
    ...Array(y).fill('yes'),
    ...Array(unsup).fill('unsupported'),
    ...Array(u).fill('unseen'),
    ...Array(unavail).fill('unavailable'),
    ...Array(na).fill('not_applicable'),
  ].map((answer) => ({ answer }));
  const kind = (...x) => T.verdict(list(...x)).kind;
  assert.equal(kind(11, 0, 0), 'all');
  assert.equal(kind(8, 3, 0), 'but');
  assert.equal(kind(6, 5, 0), 'some');
  assert.equal(kind(2, 3, 0), 'some', 'more lacks than skills');
  assert.equal(kind(2, 2, 7), 'seen');
  assert.equal(kind(0, 4, 7), 'none');
  assert.deepEqual(T.verdict(list(9, 0, 0, 1, 1)), {
    kind: 'all', yes: 9, no: 0, unsupported: 0, unavailable: 1, notApplicable: 1, unseen: 0, total: 10,
  });
});

test('bySubject, shortVersion', () => {
  const know = [{ id: 'a', subject: 'plan', answer: 'yes' }, { id: 'b', subject: 'launch', answer: 'yes' }, { id: 'c', subject: 'talk', answer: 'unsupported' }];
  assert.deepEqual(T.bySubject(know, 'yes').map((g) => [g.subject, g.items.length]), [['launch', 1], ['plan', 1]]);
  assert.deepEqual(T.bySubject(know).map((g) => g.subject), ['launch', 'talk', 'plan']);
  assert.equal(T.shortVersion('2026.12.10-878bda3'), '2026.12.10');
  assert.equal(T.shortVersion('1.5.29-beta'), '1.5.29-beta');
  assert.equal(T.shortVersion(null), '');
});

test('compareRows: every tool against every visible ability, differs, hasMissing, and details', () => {
  const p = host(1, 'a', { installations: [
    installed('codex', { 'odea/host.session.spawn': yes, 'odea/session.terminate': yes }),
    installed('gemini', { 'odea/host.session.spawn': unsupported(), 'odea/session.terminate': yes,
      'odea/session.permission.answer': notApplicable('headless') })] });
  const rows = T.compareRows(['codex', 'gemini', 'vibe'], [p]);
  const of = (id) => rows.find((r) => r.id === id);
  assert.equal(rows.length, T.KNOW_HOW.length - 1, 'compact omitted when 0 tools declare yes');
  assert.deepEqual([...of('launch').answers], [['codex', 'yes'], ['gemini', 'unsupported'], ['vibe', 'unseen']]);
  assert.equal(of('launch').differs, true);
  assert.equal(of('launch').hasMissing, true);
  assert.equal(of('close').differs, false, 'what was not seen does not set apart');
  assert.equal(of('close').hasMissing, false);
  assert.equal(of('permission').answers.get('gemini'), 'not_applicable');
  assert.equal(of('permission').hasMissing, false, 'not_applicable is never a lack');
});

test('every ability and subject has its words, service worker parity holds, and spheres are removed', async () => {
  const { DICT } = await import(STATIC + 'js/i18n-pure.js');
  const has = (key) => assert.ok(DICT.fr[key] && DICT.en[key], key);
  for (const [id] of T.KNOW_HOW) for (const end of ['', '_yes', '_no']) has(`machines.know_${id}${end}`);
  for (const s of T.SUBJECTS) has(`machines.subject_${s}`);
  const sw = readFileSync(STATIC + 'pwa/sw.js', 'utf8');
  for (const m of ['machines-board-pure.js', 'tool-icons.js', 'tool-sheet.js', 'tool-sheet-pure.js', 'tool-capabilities-pure.js']) {
    assert.ok(sw.includes(`'${m}'`), m);
  }
  assert.equal(sw.includes("'machine-sphere.js'"), false, 'dead sphere module removed from sw.js');
  assert.equal(sw.includes("'machine-sphere-pure.js'"), false, 'dead sphere pure module removed from sw.js');
  assert.ok(readFileSync(STATIC + 'index.html', 'utf8').includes('/static/css/tool-sheet.css'));
});

test('classifyCapability carries the notice code the server sent and leaves the connector text alone', () => {
  assert.deepEqual(T.classifyCapability({ state: 'no', kind: 'unavailable', reason: null, reason_code: 'tool_excluded' }),
    { status: 'unavailable', reason: null, code: 'tool_excluded' });
  assert.deepEqual(T.classifyCapability({ state: 'no', kind: 'unavailable', reason: 'CLI login required' }),
    { status: 'unavailable', reason: 'CLI login required', code: null });
});
