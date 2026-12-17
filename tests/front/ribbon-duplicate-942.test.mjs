// Pure unit tests for #942: a machine that declares a tool without a key creates an
// unmeasured account for the provider. The header ribbon no longer shows it beside the
// connected account of the same provider, the Subscriptions screen keeps it, and the only
// account of a provider always shows.

import assert from 'node:assert/strict';
import { test } from 'node:test';

import { canonicalAccountName, filterOrphanAccounts } from '../../web/js/account-quota-pure.js';
import { shownAccounts } from '../../web/js/machines-pure.js';

const machine = [{ machine: 'host-a', tools: ['claude'], state: 'detected' }];
const installation = [{ id: 7, tool: 'claude', tool_account_id: 2 }];
const meter = (pct = 42) => [{ scope: 'account', window: '5h', utilization: pct, source: 'connector' }];

const measured = {
  id: 1,
  provider: 'anthropic',
  label: 'Claude Pro',
  machines: machine,
  installations: installation,
  quotas: meter(),
};
// What a keyless declaration leaves behind: bound to a machine, nothing ever measured.
const unmeasuredDuplicate = {
  id: 2,
  provider: 'anthropic',
  label: 'Claude',
  machines: machine,
  installations: installation,
  quotas: [],
};

test('the ribbon drops an unmeasured duplicate beside a measured account of its provider', () => {
  assert.deepEqual(filterOrphanAccounts([measured, unmeasuredDuplicate]), [measured]);
  // The order of the rows does not decide which one shows.
  assert.deepEqual(filterOrphanAccounts([unmeasuredDuplicate, measured]), [measured]);
});

test('the Subscriptions screen keeps the duplicate, where its owner acts on it', () => {
  const shown = shownAccounts([measured, unmeasuredDuplicate]);
  assert.deepEqual(shown.map((c) => c.id), [1, 2]);
  // It still tells the two apart by name.
  assert.equal(canonicalAccountName(measured, [measured, unmeasuredDuplicate]), 'Claude Pro');
  assert.equal(canonicalAccountName(unmeasuredDuplicate, [measured, unmeasuredDuplicate]), 'Claude');
});

test('the only account of a provider always shows, measured or not', () => {
  const alone = { ...unmeasuredDuplicate, id: 3, provider: 'zai' };
  assert.deepEqual(filterOrphanAccounts([alone]), [alone]);
  assert.deepEqual(shownAccounts([alone]), [alone]);
});

test('a refusal row is not a meter: the pair stays until a real reading exists', () => {
  const refusedOnly = {
    ...unmeasuredDuplicate,
    id: 4,
    quotas: [{ scope: 'account', window: 'day', utilization: 100, source: 'out_of_credit' }],
  };
  const measuredRefusal = { ...measured, id: 5, quotas: refusedOnly.quotas };
  assert.deepEqual(filterOrphanAccounts([measuredRefusal, refusedOnly]), [measuredRefusal, refusedOnly]);
});

test('a suspended duplicate keeps its struck-through row', () => {
  const suspended = { ...unmeasuredDuplicate, id: 6, suspended: true };
  assert.deepEqual(filterOrphanAccounts([measured, suspended]), [measured, suspended]);
});

test('a local account of the same provider is never hidden', () => {
  const local = {
    id: 8,
    provider: 'anthropic',
    label: 'Turbine',
    type: 'local',
    machines: machine,
    installations: [],
    quotas: [],
  };
  assert.deepEqual(filterOrphanAccounts([measured, local]), [measured, local]);
});

test('a measured provider keeps its second measured account', () => {
  const second = { ...measured, id: 9, label: 'Claude Team', quotas: meter(80) };
  assert.deepEqual(filterOrphanAccounts([measured, second]), [measured, second]);
});
