// Pure unit tests for #503:
// Operator billing tier override (Auto / Free / Paid) in Subscriptions & header ribbon.
//
// COMMAND (from the repository root):
//   node --test tests/front/billing-tier-override-503.test.mjs

import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

import { DICT, setAppLanguage, tp } from '../../web/js/i18n-pure.js';
import { orderProvidersByImportance, providerBillingTier } from '../../web/js/plan-metering.js';

const STATIC = fileURLToPath(new URL('../../web/', import.meta.url));

test('FR/EN i18n keys for billing tier override exist and differ where expected', () => {
  const keys = [
    'abonnements.billing_tier',
    'abonnements.billing_tier_aria',
    'abonnements.tier_auto',
    'abonnements.tier_free',
    'abonnements.tier_paid',
    'abonnements.tier_detected',
  ];
  for (const k of keys) {
    assert.ok(DICT.fr[k], `missing FR key ${k}`);
    assert.ok(DICT.en[k], `missing EN key ${k}`);
  }
  try {
    setAppLanguage('fr');
    assert.equal(tp('abonnements.tier_auto'), 'Auto');
    assert.equal(tp('abonnements.tier_free'), 'Gratuit');
    assert.equal(tp('abonnements.tier_paid'), 'Payant');
    assert.equal(tp('abonnements.tier_detected', { tier: 'Gratuit' }), 'détecté : Gratuit');

    setAppLanguage('en');
    assert.equal(tp('abonnements.tier_auto'), 'Auto');
    assert.equal(tp('abonnements.tier_free'), 'Free');
    assert.equal(tp('abonnements.tier_paid'), 'Paid');
    assert.equal(tp('abonnements.tier_detected', { tier: 'Free' }), 'detected: Free');
  } finally {
    setAppLanguage('fr');
  }
});

test('ribbon billing tier and ordering reflect server-resolved effective billing_tier', () => {
  // Paid plan overridden to free moves into Free tier.
  const paidAsFree = {
    provider: 'anthropic',
    plan: 'max',
    billing_tier: 'free',
    detected_billing_tier: 'paid',
    billing_tier_override: 'free',
    effective_billing_tier: 'free',
  };
  assert.equal(providerBillingTier([paidAsFree]), 'free');

  // Free plan overridden to paid moves into Paid tier.
  const freeAsPaid = {
    provider: 'opencode',
    plan: 'free',
    billing_tier: 'paid',
    detected_billing_tier: 'free',
    billing_tier_override: 'paid',
    effective_billing_tier: 'paid',
  };
  assert.equal(providerBillingTier([freeAsPaid]), 'paid');

  // Local account remains Local.
  const localAcc = {
    provider: 'local-llm',
    type: 'local',
    billing_tier: 'local',
    billing_tier_override: null,
    effective_billing_tier: 'local',
  };
  assert.equal(providerBillingTier([localAcc]), 'local');

  const ordered = orderProvidersByImportance([
    { provider: 'opencode', name: 'OpenCode Zen', billingTier: providerBillingTier([freeAsPaid]), tokens7d: 100_000, bindingPct: 10 },
    { provider: 'anthropic', name: 'Claude', billingTier: providerBillingTier([paidAsFree]), tokens7d: 50_000, bindingPct: 20 },
    { provider: 'local-llm', name: 'Local', billingTier: providerBillingTier([localAcc]), tokens7d: 10_000, bindingPct: 5 },
  ]);
  assert.deepEqual(ordered.map((x) => x.provider), ['local-llm', 'anthropic', 'opencode']);
});

test('subscriptions.js wires billingTierChoice cleanly without optimistic state', () => {
  const subs = [readFileSync(STATIC + 'js/subscriptions.js', 'utf8'),
    readFileSync(STATIC + 'js/subscriptions-drawer.js', 'utf8')].join('\n');
  assert.match(subs, /function billingTierChoice\(c, all, msg/);
  assert.match(subs, /if \(isLocalAccount\(c\)\) return null;/);
  assert.match(subs, /\/api\/v3\/ui\/tool-accounts\/\$\{c\.id\}\/billing-tier/);
  assert.match(subs, /billing_tier_override:\s*opt\.value/);
  assert.match(subs, /refreshPlans\(\)/);
  assert.match(subs, /billingTierChoice\(c, all, manualMsg/);

  const css = readFileSync(STATIC + 'css/account-cards.css', 'utf8');
  assert.match(css, /#view-abonnements \.sp-tier\b/);
  assert.match(css, /#view-abonnements \.sp-tier-note\b/);
});
