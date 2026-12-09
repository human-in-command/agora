// Pure unit test of account suspension (#121): a provider whose every account is
// suspended is struck through in the header ribbon and placed last; the Subscriptions
// card offers a Suspend / Resume toggle.
//
// COMMAND (from the repository root):
//   node --test tests/front/account-suspension.test.mjs

import { test } from 'node:test';
import assert from 'node:assert/strict';

import { isSuspendedProvider, orderProvidersByImportance } from '../../web/js/plan-metering.js';
import { accountSuspendToggle } from '../../web/js/machines-pure.js';
import { formatLevelCandidateReason } from '../../web/js/model-selection-pure.js';
import { setAppLanguage } from '../../web/js/i18n-pure.js';

test('isSuspendedProvider: only when every account of the provider is suspended', () => {
  assert.equal(isSuspendedProvider([{ provider: 'anthropic', suspended: true }]), true);
  assert.equal(isSuspendedProvider([
    { provider: 'openai', suspended: true },
    { provider: 'openai', suspended: false },
  ]), false);
  assert.equal(isSuspendedProvider([{ provider: 'openai' }]), false);
  assert.equal(isSuspendedProvider([]), false);
  assert.equal(isSuspendedProvider(null), false);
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

test('accountSuspendToggle: labels, next state and pressed class', () => {
  setAppLanguage('fr');
  const off = accountSuspendToggle({ label: 'Claude Max', suspended: false });
  const on = accountSuspendToggle({ label: 'Claude Max', suspended: true });
  assert.equal(off.label, 'Suspendre');
  assert.equal(off.next, true);
  assert.equal(off.cssClass, 'cp-suspend');
  assert.equal(on.label, 'Suspendu');
  assert.equal(on.next, false);
  assert.equal(on.cssClass, 'cp-suspend on');
  assert.match(on.ariaLabel, /Claude Max/);
  setAppLanguage('en');
  assert.equal(accountSuspendToggle({ suspended: false }).label, 'Suspend');
  assert.equal(accountSuspendToggle({ suspended: true }).label, 'Suspended');
});

test('formatLevelCandidateReason says suspended before manual only', () => {
  assert.equal(formatLevelCandidateReason({ suspended: true, manual_only: true }, 'en'), 'suspended');
  assert.equal(formatLevelCandidateReason({ suspended: true }, 'fr'), 'suspendu');
});
