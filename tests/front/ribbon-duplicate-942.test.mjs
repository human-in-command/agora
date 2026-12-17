// Pure unit tests for #942: a machine that declares a tool without a key creates an account
// nothing connects (no machine runs it) for the provider. The header ribbon no longer shows
// it beside the connected account of the same provider, the Subscriptions screen keeps it,
// and the only account of a provider always shows.

import assert from 'node:assert/strict';
import { test } from 'node:test';

import {
  canonicalAccountName,
  filterOrphanAccounts,
  isUnmeasuredConnected,
} from '../../web/js/account-quota-pure.js';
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
// What a keyless declaration leaves behind: empty capabilities (no machine entry, so nothing
// runs it) and one installation, nothing ever measured.
const unconnectedDuplicate = {
  id: 2,
  provider: 'anthropic',
  label: 'Claude',
  machines: [],
  installations: installation,
  quotas: [],
};

test('the rule reads the duplicate as unconnected and the measured account as connected', () => {
  assert.equal(isUnmeasuredConnected([unconnectedDuplicate]), false);
  assert.equal(isUnmeasuredConnected([measured]), true);
});

test('the ribbon drops an unconnected account beside a connected one of its provider', () => {
  assert.deepEqual(filterOrphanAccounts([measured, unconnectedDuplicate]), [measured]);
  // The order of the rows does not decide which one shows.
  assert.deepEqual(filterOrphanAccounts([unconnectedDuplicate, measured]), [measured]);
});

test('a connected account without a meter keeps its row beside a measured one', () => {
  // A second account of the same provider, working but not measured: no meter, no reading.
  const connectedWithoutMeter = {
    id: 3,
    provider: 'anthropic',
    label: 'Claude Team',
    machines: machine,
    installations: [],
    quotas: [],
  };
  assert.equal(isUnmeasuredConnected([connectedWithoutMeter]), true);
  assert.deepEqual(
    filterOrphanAccounts([measured, connectedWithoutMeter]),
    [measured, connectedWithoutMeter],
  );
});

test('a machine that could not authenticate leaves its account unconnected', () => {
  const authFailed = {
    ...unconnectedDuplicate,
    id: 4,
    machines: [{ machine: 'host-a', tools: ['claude'], state: 'detected', error_code: 'auth_failed' }],
  };
  assert.equal(isUnmeasuredConnected([authFailed]), false);
  assert.deepEqual(filterOrphanAccounts([measured, authFailed]), [measured]);
});

test('a refusal row is not a meter: it does not make a ghost worth a row', () => {
  const refusedOnly = {
    ...unconnectedDuplicate,
    id: 5,
    quotas: [{ scope: 'account', window: 'day', utilization: 100, source: 'out_of_credit' }],
  };
  assert.deepEqual(filterOrphanAccounts([measured, refusedOnly]), [measured]);
});

test('an account carrying a real reading stays, even with no machine on it', () => {
  const readWithoutMachine = { ...measured, id: 6, machines: [] };
  assert.deepEqual(
    filterOrphanAccounts([readWithoutMachine, unconnectedDuplicate]),
    [readWithoutMachine],
  );
});

test('the Subscriptions screen keeps the duplicate, where its owner acts on it', () => {
  const shown = shownAccounts([measured, unconnectedDuplicate]);
  assert.deepEqual(shown.map((c) => c.id), [1, 2]);
  // It still tells the two apart by name.
  assert.equal(canonicalAccountName(measured, [measured, unconnectedDuplicate]), 'Claude Pro');
  assert.equal(canonicalAccountName(unconnectedDuplicate, [measured, unconnectedDuplicate]), 'Claude');
});

test('the only account of a provider always shows, connected or not', () => {
  const alone = { ...unconnectedDuplicate, id: 8, provider: 'zai' };
  assert.deepEqual(filterOrphanAccounts([alone]), [alone]);
  assert.deepEqual(shownAccounts([alone]), [alone]);
});

test('a suspended duplicate keeps its struck-through row', () => {
  const suspended = { ...unconnectedDuplicate, id: 9, suspended: true };
  assert.deepEqual(filterOrphanAccounts([measured, suspended]), [measured, suspended]);
});

test('a local account of the same provider is never hidden', () => {
  const local = {
    id: 10,
    provider: 'anthropic',
    label: 'Local server',
    type: 'local',
    machines: machine,
    installations: [],
    quotas: [],
  };
  assert.deepEqual(filterOrphanAccounts([measured, local]), [measured, local]);
});

test('a measured provider keeps its second measured account', () => {
  const second = { ...measured, id: 11, label: 'Claude Team', quotas: meter(80) };
  assert.deepEqual(filterOrphanAccounts([measured, second]), [measured, second]);
});
