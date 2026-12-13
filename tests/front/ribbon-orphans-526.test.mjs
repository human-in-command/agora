// Pure unit tests for #526: the header quota ribbon drops unbound orphan duplicate
// accounts before grouping them by provider, with the same rule the Subscriptions screen
// applies (#515): a legacy row bound to no machine and no installation, even carrying a
// stale `out_of_credit` quota window, must not drive a provider tile beside the real
// machine-bound account. The drawing module needs a DOM: its wiring is checked at source
// level, like ribbon-tiers-opencode-codex-482.test.mjs does.
//
// COMMAND (from the repository root):
//   node --test tests/front/ribbon-orphans-526.test.mjs

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

import { ribbonAccounts, ribbonKeepsAccount } from '../../web/js/plan-metering.js';

// An account as GET /api/v3/machines or GET /api/v3/ui/quotas serves it (`tool_accounts[]`),
// reduced to what decides its place in the ribbon.
const account = (provider, extra = {}) => ({
  id: provider, provider, label: provider, machines: [], quotas: [], ...extra,
});
const onMachine = (provider, extra = {}) => account(provider,
  { machines: [{ machine: 'desk', tools: [], state: 'confirmed' }], ...extra });

const staleOrphan = (provider) => account(provider, {
  id: `${provider}-legacy`,
  quotas: [{ window: 'week', utilization: 100, source: 'out_of_credit' }],
});

test('ribbonAccounts: a stale out_of_credit orphan is dropped beside an active machine-bound account', () => {
  const orphan = staleOrphan('xai');
  const active = onMachine('xai', { id: 'xai-active' });
  const kept = ribbonAccounts([orphan, active]);
  assert.deepEqual(kept.map((c) => c.id), ['xai-active']);
  // the surviving account still belongs in the ribbon (a machine declares it)
  assert.ok(kept.every((c) => ribbonKeepsAccount(c)));
});

test('ribbonAccounts: an orphan alone keeps its place when no account of the provider is bound', () => {
  const orphan = staleOrphan('xai');
  assert.deepEqual(ribbonAccounts([orphan]).map((c) => c.id), ['xai-legacy']);
  // two unbound rows of the same provider: neither is an orphan of a bound account
  const second = account('xai', { id: 'xai-2' });
  assert.deepEqual(ribbonAccounts([orphan, second]).map((c) => c.id), ['xai-legacy', 'xai-2']);
});

test('ribbonAccounts: a suspended account always stays visible', () => {
  const orphan = staleOrphan('xai');
  const active = onMachine('xai', { id: 'xai-active' });
  const suspended = account('xai', { id: 'xai-suspended', suspended: true });
  assert.deepEqual(
    ribbonAccounts([orphan, suspended, active]).map((c) => c.id),
    ['xai-suspended', 'xai-active'],
  );
  // when the only machine-bound account is suspended, no active bound account exists:
  // the unbound row with a quota is not dropped
  const suspendedActive = onMachine('xai', { id: 'xai-bound-suspended', suspended: true });
  assert.deepEqual(
    ribbonAccounts([orphan, suspendedActive]).map((c) => c.id),
    ['xai-legacy', 'xai-bound-suspended'],
  );
});

test('ribbonAccounts: an installation counts as a real binding, like a machine', () => {
  const orphan = staleOrphan('xai');
  const installed = account('xai', {
    id: 'xai-installed',
    installations: [{ tool: 'codex', state: 'present' }],
  });
  assert.deepEqual(ribbonAccounts([orphan, installed]).map((c) => c.id), ['xai-installed']);
});

test('ribbonAccounts: null or empty input stays empty', () => {
  assert.deepEqual(ribbonAccounts(null), []);
  assert.deepEqual(ribbonAccounts([]), []);
});

test('plans.js wires ribbonAccounts before the ribbonKeepsAccount grouping (#526)', () => {
  const plans = readFileSync(new URL('../../web/js/plans.js', import.meta.url), 'utf8');
  assert.match(plans, /import \{[^}]*\bribbonAccounts\b[^}]*\} from '\.\/plan-metering\.js'/);
  assert.match(plans, /const mergedAccounts = ribbonAccounts\(mergeAccountDetails\(accountsLast, detailAccountsLast\)\);/);
});