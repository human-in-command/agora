// Billing tier and subscription/account facet rules for /usage — pure module tests.
// COMMAND (from repository root):
//   node --test tests/front/usage-billing.test.mjs

import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';

import {
  USAGE_BILLING_SLOTS,
  USAGE_BILLING_TIERS,
  billingTierLabel,
  computeBillingTierBreakdown,
  sessionBillingTier,
  sessionUsageAccountKey,
  usageAccountLabel,
} from '../../web/js/usage-billing-pure.js';

test('service worker caches the billing tier module', () => {
  const sw = readFileSync(new URL('../../web/pwa/sw.js', import.meta.url), 'utf8');
  assert.match(sw, /'usage-billing-pure\.js'/);
});

test('sessionBillingTier normalizes the structured field only', () => {
  for (const tier of USAGE_BILLING_TIERS) {
    assert.equal(sessionBillingTier({ billing_tier: tier }), tier);
  }
  assert.equal(sessionBillingTier({ billing_tier: ' Free ' }), 'free');
  assert.equal(sessionBillingTier({ billing_tier: 'PAID' }), 'paid');
  assert.equal(sessionBillingTier(null), 'unclassified');
  assert.equal(sessionBillingTier({}), 'unclassified');
  assert.equal(sessionBillingTier({ billing_tier: 'unknown' }), 'unclassified');
});

test('a :free-suffixed model never overrides the structured billing_tier', () => {
  assert.equal(sessionBillingTier({ model: 'gpt-5:free', billing_tier: 'paid' }), 'paid');
  assert.equal(sessionBillingTier({ model: 'claude-pro-42:free', billing_tier: 'local' }), 'local');
});

test('billingTierLabel maps tiers and unknowns', () => {
  assert.equal(billingTierLabel('free'), billingTierLabel('free'));
  assert.notEqual(billingTierLabel('free'), billingTierLabel('paid'));
  assert.notEqual(billingTierLabel('free'), billingTierLabel('local'));
  assert.equal(billingTierLabel('unclassified'), billingTierLabel('nonsense'));
});

test('sessionUsageAccountKey prefers account_label over provider and stays language-free', () => {
  assert.equal(sessionUsageAccountKey({ account_label: 'OpenAI Free', provider: 'openai' }), 'acc:OpenAI Free');
  assert.equal(sessionUsageAccountKey({ account_label: '  ChatGPT Plus  ', provider: 'openai' }), 'acc:ChatGPT Plus');
  assert.equal(sessionUsageAccountKey({ provider: 'anthropic' }), 'prov:anthropic');
  assert.equal(sessionUsageAccountKey({ provider: '  openrouter ' }), 'prov:openrouter');
  assert.equal(sessionUsageAccountKey(null), '');
  assert.equal(sessionUsageAccountKey({}), '');
  // Two accounts of the same provider keep distinct keys.
  assert.notEqual(
    sessionUsageAccountKey({ account_label: 'OpenAI Free', provider: 'openai' }),
    sessionUsageAccountKey({ account_label: 'ChatGPT Plus', provider: 'openai' }));
});

test('usageAccountLabel decodes keys and localizes bare providers through the callback', () => {
  assert.equal(usageAccountLabel('acc:OpenAI Free'), 'OpenAI Free');
  assert.equal(usageAccountLabel('prov:openai'), 'openai');
  assert.equal(usageAccountLabel('prov:openai', (p) => `<${p}>`), '<openai>');
  assert.equal(usageAccountLabel('', (p) => `<${p}>`), '');
  assert.equal(usageAccountLabel(null), '');
});

test('computeBillingTierBreakdown returns empty rows and zero totals for no data', () => {
  const out = computeBillingTierBreakdown([]);
  assert.deepEqual(out.rows, []);
  assert.equal(out.totalSessions, 0);
  assert.equal(out.totalCalls, 0);
  assert.equal(out.totalActiveTokens, 0);
  assert.equal(out.totalTokens, 0);
});

test('computeBillingTierBreakdown aggregates sessions, model calls, outside-cache tokens and total volume exactly', () => {
  const rows = [
    { billing_tier: 'free', input: 100, output: 50, tokens: 300, requests: 4 },
    { billing_tier: 'free', input: 10, output: 5, tokens: 30, requests: 6 },
    { billing_tier: 'paid', input: 400, output: 100, tokens: 700, requests: 20 },
    { billing_tier: 'local', input: 0, output: 25, tokens: 25, requests: 0 },
    { billing_tier: 'weird', input: 7, output: 3, tokens: 10, requests: 2 },
    { billing_tier: null, input: 0, output: 0, tokens: 5, requests: 0 },
  ];
  const out = computeBillingTierBreakdown(rows);
  assert.deepEqual(out.rows.map((r) => r.key), ['free', 'paid', 'local', 'unclassified']);
  assert.equal(out.totalSessions, 6);
  assert.equal(out.totalCalls, 4 + 6 + 20 + 0 + 2 + 0);
  assert.equal(out.totalActiveTokens, (100 + 50) + (10 + 5) + (400 + 100) + 25 + (7 + 3));
  assert.equal(out.totalTokens, 300 + 30 + 700 + 25 + 10 + 5);

  const by = new Map(out.rows.map((r) => [r.key, r]));
  assert.deepEqual([by.get('free').sessions, by.get('paid').sessions, by.get('local').sessions, by.get('unclassified').sessions],
    [2, 1, 1, 2]);
  assert.deepEqual([by.get('free').calls, by.get('paid').calls, by.get('local').calls, by.get('unclassified').calls],
    [10, 20, 0, 2]);
  assert.deepEqual([by.get('free').activeTokens, by.get('paid').activeTokens, by.get('local').activeTokens, by.get('unclassified').activeTokens],
    [165, 500, 25, 10]);
  assert.deepEqual([by.get('free').tokens, by.get('paid').tokens, by.get('local').tokens, by.get('unclassified').tokens],
    [330, 700, 25, 15]);

  for (const r of out.rows) {
    assert.equal(r.sessionShare, r.sessions / 6);
    assert.equal(r.callShare, r.calls / out.totalCalls);
    assert.equal(r.activeShare, r.activeTokens / out.totalActiveTokens);
    assert.equal(r.tokenShare, r.tokens / out.totalTokens);
    assert.equal(r.slot, USAGE_BILLING_SLOTS[r.key]);
    assert.equal(r.label, billingTierLabel(r.key));
  }
  // Shares sum to 1 for each metric.
  for (const k of ['sessionShare', 'callShare', 'activeShare', 'tokenShare']) {
    assert.ok(Math.abs(out.rows.reduce((a, r) => a + r[k], 0) - 1) < 1e-12);
  }
});
