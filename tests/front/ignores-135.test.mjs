// Pure unit tests: an ignored and unticked repository leaves "À approuver" for the
// group's `ignores` list; ticked, it stays where it is.
//
// COMMAND (from the repository root):
//   node --test tests/front/ignores-135.test.mjs

import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const P = await import(fileURLToPath(new URL(
  '../../sentinel_agora/v2/static/js/machines-pure.js', import.meta.url)));

const depot = (x) => ({ key: '/s/a', path: '/s/a', name: 'a', tools: ['claude-code'],
  state: 'detected', checked: false, under_root: null, declared: true, ignored: false, ...x });

test('un dépôt ignoré quitte « À approuver » pour `ignores`', () => {
  const [g] = P.repoGroups([depot({ key: '/s/a', name: 'a' }), depot({ key: '/s/b', name: 'b', ignored: true })], []);
  assert.deepEqual(g.aApprouver.map((d) => d.name), ['a']);
  assert.deepEqual(g.ignores.map((d) => d.name), ['b']);
  assert.deepEqual(g.depots.map((d) => d.name), ['a']);
});

test('un dépôt coché reste approuvé même marqué ignoré', () => {
  const [g] = P.repoGroups([depot({ name: 'a', checked: true, state: 'confirmed', ignored: true })], []);
  assert.deepEqual(g.approuves.map((d) => d.name), ['a']);
  assert.deepEqual(g.ignores, []);
});

test('sans champ `ignore` (serveur plus ancien) : rien n’est ignoré', () => {
  const d = depot({ name: 'a' });
  delete d.ignore;
  const [g] = P.repoGroups([d], []);
  assert.equal(g.aApprouver.length, 1);
  assert.deepEqual(g.ignores, []);
});
