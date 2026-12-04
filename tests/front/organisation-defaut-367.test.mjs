// the organization the People screen opens without a choice.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const STATIC = fileURLToPath(new URL('../../sentinel_agora/v2/static/', import.meta.url));
const { defaultOrganization } = await import(STATIC + 'js/core-pure.js');

test('celle où le rôle donne le plus, pas la première par le nom', () => {
  const orgs = [{ id: 2, my_role: 'member' }, { id: 1, my_role: 'owner' }, { id: 3, my_role: 'admin' }];
  assert.equal(defaultOrganization(orgs).id, 1);
  assert.equal(defaultOrganization(orgs.filter((o) => o.id !== 1)).id, 3);
});

test('à rôle égal la première ; aucune organisation : null', () => {
  assert.equal(defaultOrganization([{ id: 5, my_role: 'member' }, { id: 4, my_role: 'member' }]).id, 5);
  assert.equal(defaultOrganization([]), null);
});
