// Pure unit tests: one screen for the machines — what the directory (tools, projects,
// sessions) and the administration pages (tokens, identities, removed machines) put
// together: the cards, the quiet ones, the removed ones; and the line under the title
// of the Subscriptions screen (machines-pure.js — neither DOM nor network).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const STATIC = fileURLToPath(new URL('../../web/', import.meta.url));
const P = await import(STATIC + 'js/machines-pure.js');

const directory = (machine, more = {}) => ({
  id: machine, machine, sessions: [], installations: [], tool_accounts: [], connector: null, ...more,
});
const token = (name, more = {}) => ({ id: name, name, kind: 'machine', is_operator: false, active_token: { uses_count: 3 }, identities: [], ...more });

test('an active machine of the directory, with or without token, has a card', () => {
  const alive = directory('box1', { connector: { alive: true } });
  const busy = directory('box2', { sessions: [{}, {}] });
  const sheet = P.machinesSheet([alive, busy], [token('box2')], [token('box2')]);
  assert.deepEqual(sheet.cards.map((c) => [c.host.machine, !!c.token, c.lively]), [['box1', false, true], ['box2', true, true]]);
  assert.deepEqual(sheet.quiet, []);
  assert.deepEqual(sheet.removed, []);
});

test("a quiet machine with a token keeps a card; without one, its name only", () => {
  const sheet = P.machinesSheet([directory('box1'), directory('box2'), directory('box3')],
    [token('box2')], [token('box2')]);
  assert.deepEqual(sheet.cards.map((c) => c.host.machine), ['box2']);
  assert.equal(sheet.cards[0].lively, false);
  assert.deepEqual(sheet.quiet, ['box1', 'box3']);
  const cut = P.machinesSheet([directory('box1', { access_cut: true }), directory('box2')], null, undefined);
  assert.deepEqual([cut.cards.map((c) => c.host.machine), cut.quiet], [['box1'], ['box2']], 'access cut: a card, to reconnect it');
});

test('a machine only the administration knows has a card, without directory', () => {
  const sheet = P.machinesSheet([directory('box1')], [token('box1'), token('box9')], [token('box1'), token('box9')]);
  assert.deepEqual(sheet.cards.map((c) => [c.host && c.host.machine, c.token.name]), [['box1', 'box1'], [null, 'box9']]);
  assert.equal(sheet.cards[1].lively, false);
});

test('the removed machines leave the cards and the quiet line for the foot of the screen', () => {
  const gone = token('old', { retired_at: '2026-11-01T10:00:00Z' });
  const sheet = P.machinesSheet([directory('box1'), directory('old', { connector: { alive: false } })],
    [token('box1')], [token('box1'), gone]);
  assert.deepEqual(sheet.cards.map((c) => c.host.machine), ['box1']);
  assert.deepEqual(sheet.quiet, []);
  assert.deepEqual(sheet.removed.map((m) => m.name), ['old']);
});

test("machines are matched by id", () => {
  const mine = token('box1', { id: 1, mine: true });
  const theirs = token('box1', { id: 2, mine: false });
  const other = token('box2', { id: 3, mine: true });
  const hosts = [directory('box1', { id: 1 }), directory('box1', { id: 2, mine: false })];
  const sheet = P.machinesSheet(hosts, [mine, theirs], [mine, theirs]);
  assert.deepEqual(sheet.cards.map((c) => [c.host.id, c.token.id]), [[1, 1], [2, 2]]);
  const removed = P.machinesSheet(hosts, [mine], [mine, { ...theirs, retired_at: '2026-11-01T10:00:00Z' }]);
  assert.deepEqual(removed.cards.map((c) => c.host.id), [1]);
  assert.deepEqual(P.mergeCandidates(mine, [mine, theirs, other]).map((m) => m.id), [3]);
  assert.deepEqual(P.mergeCandidates(theirs, [mine, theirs, other]), []);
});

test('the operator token never gives a card', () => {
  const withOperator = P.machinesSheet([], [token('op', { is_operator: true })], [token('op', { is_operator: true })]);
  assert.deepEqual(withOperator, { cards: [], quiet: [], removed: [] });
});

test('without the administration (unreadable), the directory alone is drawn', () => {
  const sheet = P.machinesSheet([directory('box1', { sessions: [{}] }), directory('box2')], null, undefined);
  assert.deepEqual(sheet.cards.map((c) => [c.host.machine, c.token]), [['box1', null]]);
  assert.deepEqual(sheet.quiet, ['box2']);
  assert.deepEqual(P.machinesSheet([], [], []), { cards: [], quiet: [], removed: [] });
});

test('what makes a machine active', () => {
  assert.equal(P.machineIsLively(directory('a')), false);
  assert.equal(P.machineIsLively(directory('a', { connector: { alive: false } })), true);
  assert.equal(P.machineIsLively(directory('a', { installations: [{}] })), true);
  assert.equal(P.machineIsLively(directory('a', { tool_accounts: [7] })), true);
  assert.equal(P.machineIsLively(directory('a', { sessions: [{}] })), true);
  assert.equal(P.machineIsLively(null), false);
});

test('the line under the title of the Subscriptions screen counts the accounts and the providers', async () => {
  const I = await import(STATIC + 'js/i18n-pure.js');
  I.setAppLanguage('fr');
  assert.equal(P.subscriptionsSubtitle({ comptes: 3, fournisseurs: 2 }), '3 comptes · 2 fournisseurs');
  assert.equal(P.subscriptionsSubtitle({ comptes: 1, fournisseurs: 1 }), '1 compte · 1 fournisseur');
  assert.equal(P.subscriptionsSubtitle({}), 'Aucun compte d’outil déclaré sur les machines.');
  I.setAppLanguage('en');
  assert.equal(P.subscriptionsSubtitle({ comptes: 3, fournisseurs: 2 }), '3 accounts · 2 providers');
  assert.equal(P.subscriptionsSubtitle({ comptes: 0 }), 'No tool account declared on the machines.');
});

test('the labels of an account on a machine and of a measure, in words', async () => {
  const I = await import(STATIC + 'js/i18n-pure.js');
  I.setAppLanguage('fr');
  assert.equal(P.machineState('detected'), I.translate('fr', 'machines.inv_to_confirm'));
  assert.equal(P.machineState('inconnu'), 'inconnu');
  assert.equal(P.reliability('assumed'), I.translate('fr', 'machines.reliability_assumed'));
  assert.equal(P.reliability('autre'), 'autre');
});
