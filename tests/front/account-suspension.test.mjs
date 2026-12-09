// Pure unit test of provider suspension (#121): a suspended provider is struck through in
// the header ribbon, placed last, and shown even without a quota window; the
// Subscriptions cards offer a "Suspend <provider>" / "<provider> suspended" toggle.
//
// COMMAND (from the repository root):
//   node --test tests/front/account-suspension.test.mjs

import { test } from 'node:test';
import assert from 'node:assert/strict';

import { isSuspendedProvider, orderProvidersByImportance, ribbonKeepsAccount,
         bareSuspendedEntry } from '../../web/js/plan-metering.js';
import { accountSuspendToggle } from '../../web/js/machines-pure.js';
import { formatLevelCandidateReason } from '../../web/js/model-selection-pure.js';
import { setAppLanguage } from '../../web/js/i18n-pure.js';

test('isSuspendedProvider: suspension holds per provider', () => {
  assert.equal(isSuspendedProvider([{ provider: 'anthropic', suspended: true }]), true);
  assert.equal(isSuspendedProvider([
    { provider: 'openai', suspended: true },
    { provider: 'openai', suspended: false },
  ]), true);
  assert.equal(isSuspendedProvider([{ provider: 'openai' }]), false);
  assert.equal(isSuspendedProvider([]), false);
  assert.equal(isSuspendedProvider(null), false);
});

test('ribbonKeepsAccount: a suspended provider stays visible without quota window', () => {
  assert.equal(ribbonKeepsAccount({ quotas: [{ window: '5h' }] }), true);
  assert.equal(ribbonKeepsAccount({ quotas: [], suspended: true }), true);
  assert.equal(ribbonKeepsAccount({ quotas: [] }), false);
  assert.equal(ribbonKeepsAccount(null), false);
});

test('bareSuspendedEntry: name only, suspended, for a suspended provider', () => {
  const cs = [{ provider: 'anthropic', suspended: true, quotas: [] }];
  const e = bareSuspendedEntry(cs, 'Claude');
  assert.equal(e.provider, 'anthropic');
  assert.equal(e.name, 'Claude');
  assert.equal(e.suspended, true);
  assert.equal(e.bare, true);
  assert.equal(bareSuspendedEntry([{ provider: 'openai', quotas: [] }], 'Codex'), null);
});

test('orderProvidersByImportance places suspended providers last, after manual-only', () => {
  const ordered = orderProvidersByImportance([
    { provider: 'anthropic', name: 'Claude', suspended: true, tokens7d: 900_000 },
    { provider: 'custom', name: 'Custom', manualOnly: true, tokens7d: 10 },
    { provider: 'openrouter', name: 'OpenRouter', backup: true, tokens7d: 50 },
    { provider: 'zai', name: 'GLM', tokens7d: 20 },
  ]);
  assert.deepEqual(ordered.map((x) => x.provider), ['zai', 'openrouter', 'custom', 'anthropic']);
});

test('accountSuspendToggle names the provider, gives the next state and pressed class', () => {
  setAppLanguage('fr');
  const off = accountSuspendToggle({ provider_label: 'Claude', label: 'Max', suspended: false });
  const on = accountSuspendToggle({ provider_label: 'Claude', label: 'Max', suspended: true });
  assert.equal(off.label, 'Suspendre Claude');
  assert.equal(off.next, true);
  assert.equal(off.cssClass, 'cp-suspend');
  assert.equal(on.label, 'Claude suspendu');
  assert.equal(on.next, false);
  assert.equal(on.cssClass, 'cp-suspend on');
  assert.match(on.ariaLabel, /Claude/);
  setAppLanguage('en');
  assert.equal(accountSuspendToggle({ provider: 'openai', suspended: false }).label, 'Suspend openai');
  assert.equal(accountSuspendToggle({ provider_label: 'Codex', suspended: true }).label, 'Codex suspended');
});

test('formatLevelCandidateReason says suspended before manual only', () => {
  assert.equal(formatLevelCandidateReason({ suspended: true, manual_only: true }, 'en'), 'suspended');
  assert.equal(formatLevelCandidateReason({ suspended: true }, 'fr'), 'suspendu');
});
