// Pure unit tests for #482:
// 1. Header ribbon tier hierarchy (Local -> Free -> Paid), reserving Backup strictly for
//    explicit `backup: true` accounts.
// 2. Provider display label `OpenCode Zen` for `opencode` (distinct from the `opencode` tool).
// 3. FR/EN localization of the Codex rate-limit unavailability reason.
//
// COMMAND (from the repository root):
//   node --test tests/front/ribbon-tiers-opencode-codex-482.test.mjs

import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';

import {
  BILLING_TIER_ORDER,
  bareLocalEntry,
  blockState,
  isBackupProvider,
  localizeCause,
  orderProvidersByImportance,
  providerBillingTier,
  ribbonDisplayName,
  ribbonKeepsAccount,
  ribbonTierLabel,
  shortCause,
} from '../../web/js/plan-metering.js';
import { subscriptionShortName } from '../../web/js/subscription-models-pure.js';
import { COMPTES, providerName, subscriptionToolPair, toolDisplayName } from '../../web/js/outils.js';
import { DICT, setAppLanguage } from '../../web/js/i18n-pure.js';

const NOW = Date.parse('2026-10-07T18:40:00Z');
const minsAgo = (min) => new Date(NOW - min * 60000).toISOString();

test('isBackupProvider reserves Backup strictly for explicit backup: true accounts', () => {
  assert.equal(isBackupProvider([{ provider: 'local-llm', type: 'local', billing_tier: 'local' }]), false);
  assert.equal(isBackupProvider([{ provider: 'opencode', billing_tier: 'free', plan: 'free' }]), false);
  assert.equal(isBackupProvider([{ provider: 'openrouter', plan: 'free' }]), false);
  assert.equal(isBackupProvider([{ provider: 'mistral', plan: 'trial' }]), false);
  assert.equal(isBackupProvider([{ provider: 'zai', plan: 'gratuit' }]), false);
  assert.equal(isBackupProvider([{ provider: 'openai', plan: 'essai' }]), false);
  assert.equal(isBackupProvider([{ provider: 'anthropic', billing_tier: 'paid', plan: 'max' }]), false);
  assert.equal(isBackupProvider([{ provider: 'custom', backup: true }]), true);
  assert.equal(isBackupProvider([{ provider: 'custom', billing_tier: 'free', backup: true }]), true);
  assert.equal(isBackupProvider([]), false);
  assert.equal(isBackupProvider(null), false);
});

test('providerBillingTier resolves Local -> Free -> Paid hierarchy cleanly', () => {
  assert.deepEqual(BILLING_TIER_ORDER, ['local', 'free', 'paid']);
  assert.equal(providerBillingTier([{ provider: 'local-llm', type: 'local', billing_tier: 'local' }]), 'local');
  assert.equal(providerBillingTier([{ provider: 'local-llm', type: 'local' }]), 'local');
  assert.equal(providerBillingTier([{ provider: 'opencode', billing_tier: 'free' }]), 'free');
  assert.equal(providerBillingTier([{ provider: 'openrouter', plan: 'free' }]), 'free');
  assert.equal(providerBillingTier([{ provider: 'mistral', plan: 'trial' }]), 'free');
  assert.equal(providerBillingTier([{ provider: 'anthropic', billing_tier: 'paid', plan: 'max' }]), 'paid');
  assert.equal(providerBillingTier([{ provider: 'anthropic', billing_tier: 'paid', plan: 'free' }]), 'paid');
  assert.equal(providerBillingTier([{ provider: 'anthropic', plan: 'max' }]), 'paid');
  assert.equal(providerBillingTier([]), 'paid');
});

test('orderProvidersByImportance orders Local -> Free -> Paid (including unmeasured in their tier) before Backup, Manual and Suspended', () => {
  const ordered = orderProvidersByImportance([
    { provider: 'suspended-p', name: 'Suspended', suspended: true, tokens7d: 999_000 },
    { provider: 'unmeasured-paid', name: 'Unmeasured Paid', unmeasured: true, billingTier: 'paid', tokens7d: 500_000 },
    { provider: 'unmeasured-free', name: 'Unmeasured Free', unmeasured: true, billingTier: 'free', tokens7d: 500_000 },
    { provider: 'manual-p', name: 'Manual', manualOnly: true, billingTier: 'local', tokens7d: 400_000 },
    { provider: 'backup-p', name: 'Backup', backup: true, billingTier: 'free', tokens7d: 300_000 },
    { provider: 'anthropic', name: 'Claude', billingTier: 'paid', tokens7d: 500_000, bindingPct: 60 },
    { provider: 'zai', name: 'GLM', billingTier: 'paid', tokens7d: 100_000, bindingPct: 40 },
    { provider: 'openrouter', name: 'OpenRouter', billingTier: 'free', tokens7d: 50_000, bindingPct: 12 },
    { provider: 'opencode', name: 'OpenCode Zen', billingTier: 'free', tokens7d: 80_000, bindingPct: 20 },
    { provider: 'local-llm', name: 'Local', billingTier: 'local', tokens7d: 10_000, bindingPct: 5 },
  ]);
  assert.deepEqual(
    ordered.map((x) => x.provider),
    ['local-llm', 'opencode', 'openrouter', 'unmeasured-free', 'anthropic', 'zai', 'unmeasured-paid', 'backup-p', 'manual-p', 'suspended-p'],
  );
});

test('ribbonTierLabel localizes Local, Free and Paid in FR and EN', () => {
  try {
    setAppLanguage('fr');
    assert.equal(ribbonTierLabel('local'), 'Local');
    assert.equal(ribbonTierLabel('free'), 'Gratuit');
    assert.equal(ribbonTierLabel('paid'), 'Payant');
    setAppLanguage('en');
    assert.equal(ribbonTierLabel('local'), 'Local');
    assert.equal(ribbonTierLabel('free'), 'Free');
    assert.equal(ribbonTierLabel('paid'), 'Paid');
  } finally {
    setAppLanguage('fr');
  }
});

test('opencode subscription provider renders as OpenCode Zen, distinct from the OpenCode tool', () => {
  assert.equal(providerName('opencode'), 'OpenCode Zen');
  assert.equal(COMPTES.opencode, 'OpenCode Zen');
  assert.equal(toolDisplayName('opencode'), 'OpenCode');
  assert.equal(subscriptionToolPair(providerName('opencode'), 'opencode'), 'OpenCode Zen · OpenCode');
  assert.equal(subscriptionShortName({ provider: 'opencode', provider_label: 'OpenCode', label: 'OpenCode Zen' }, []), 'OpenCode Zen');
  assert.equal(subscriptionShortName({ provider: 'opencode' }, []), 'OpenCode Zen');
  assert.equal(ribbonDisplayName({ provider: 'opencode', label: 'OpenCode Zen', provider_label: 'OpenCode Zen' }), 'OpenCode Zen');
  assert.equal(ribbonDisplayName({ provider: 'opencode', label: 'OpenCode' }), 'OpenCode Zen');
  assert.equal(ribbonDisplayName({ provider: 'openrouter', label: 'OpenRouter' }), 'OpenRouter');
  assert.equal(ribbonDisplayName({ provider: 'cursor', provider_label: 'Cursor', label: 'Acme Corp' }), 'Cursor');
  assert.equal(ribbonDisplayName({ provider: 'anthropic', label: 'Claude Max' }), 'Claude');
});

test('bareLocalEntry surfaces live local readiness and slots in the Local tier (not unmeasured)', () => {
  const localAcc = (binding, extra = {}) => ({
    id: 42,
    provider: 'local-llm',
    label: 'Local GPU',
    type: 'local',
    billing_tier: 'local',
    quotas: [],
    installations: [{ tool: 'opencode', accounts: [{ tool_account_id: 42, ...binding }] }],
    ...extra,
  });

  // Multi-account local provider attached via installations stays visible in the ribbon.
  assert.equal(ribbonKeepsAccount(localAcc({ available: true, warm: true, max_slots: 2, available_slots: 2 })), true);

  // Non-local, suspended, or quota-bearing accounts return null.
  assert.equal(bareLocalEntry([{ id: 1, provider: 'anthropic', billing_tier: 'paid', quotas: [] }], 'Claude'), null);
  assert.equal(bareLocalEntry([localAcc({ available: true }, { suspended: true })], 'Local'), null);
  assert.equal(bareLocalEntry([localAcc({ available: true }, { quotas: [{ window: '5h', utilization: 10 }] })], 'Local'), null);

  try {
    setAppLanguage('fr');
    const ready = bareLocalEntry([localAcc({ available: true, warm: true, status: 'ready', max_slots: 2, available_slots: 1 })], 'Local');
    assert.equal(ready.local, true);
    assert.equal(ready.bare, true);
    assert.equal(ready.billingTier, 'local');
    assert.equal(ready.state, 'open');
    assert.equal(ready.summary, 'Prêt · 1/2');

    const cold = bareLocalEntry([localAcc({ available: true, warm: false, status: 'cold', max_slots: 2, available_slots: 2 })], 'Local');
    assert.equal(cold.state, 'warm');
    assert.equal(cold.summary, 'À froid · 0/2');

    const busy = bareLocalEntry([localAcc({ available: true, warm: true, status: 'busy', max_slots: 2, available_slots: 0 })], 'Local');
    assert.equal(busy.state, 'warn');
    assert.equal(busy.summary, 'Occupé · 2/2');

    const offline = bareLocalEntry([localAcc({ available: false, status: 'offline' })], 'Local');
    assert.equal(offline.state, 'stale');
    assert.equal(offline.summary, 'Hors ligne');

    setAppLanguage('en');
    const readyEn = bareLocalEntry([localAcc({ available: true, warm: true, status: 'ready', max_slots: 2, available_slots: 2 })], 'Local');
    assert.equal(readyEn.summary, 'Ready · 0/2');
    const offlineEn = bareLocalEntry([localAcc({ available: false, status: 'offline' })], 'Local');
    assert.equal(offlineEn.summary, 'Offline');

    // Ordered in the Local tier before Free and Paid accounts.
    const ordered = orderProvidersByImportance([
      { provider: 'anthropic', name: 'Claude', billingTier: 'paid', tokens7d: 500_000 },
      { provider: 'opencode', name: 'OpenCode Zen', billingTier: 'free', tokens7d: 50_000 },
      readyEn,
    ]);
    assert.deepEqual(ordered.map((x) => x.provider), ['local-llm', 'opencode', 'anthropic']);
  } finally {
    setAppLanguage('fr');
  }
});

test('Codex rate-limit unavailability code is localized in FR and EN without raw English truncation', () => {
  const CODE = 'no_recent_rate_limit';
  const codexAccount = {
    provider: 'openai',
    quotas: [{ window: '5h', utilization: 15, measured_at: minsAgo(90) }],
    quota_readable: { state: 'no', code: CODE, reason: 'no recent Codex session rate limit reported' },
    machines: [],
  };
  try {
    setAppLanguage('fr');
    assert.equal(shortCause(CODE), DICT.fr['forfaits.cause_codex_no_recent_short']);
    assert.equal(localizeCause(CODE, { short: true }), DICT.fr['forfaits.cause_codex_no_recent_short']);
    assert.equal(localizeCause(CODE), DICT.fr['forfaits.cause_codex_no_recent']);
    assert.ok(!shortCause(CODE).includes('…'), 'short FR label must not be truncated');
    assert.ok(!shortCause(CODE).toLowerCase().includes('no recent codex'), 'must not expose raw English');
    const stFr = blockState([codexAccount], NOW);
    assert.equal(stFr.degrade, true);
    assert.equal(stFr.cause, null, 'inline ribbon chip omits "aucune session récente"');
    // #518 contradicts the old assertion here: no recent session is neutral, so no
    // red failure detail is carried anymore; the neutral lastObserved flag is.
    assert.equal(stFr.causeDetail, null, 'no recent session: no red failure detail (#518)');
    assert.equal(stFr.lastObserved, true);

    setAppLanguage('en');
    assert.equal(shortCause(CODE), DICT.en['forfaits.cause_codex_no_recent_short']);
    assert.equal(localizeCause(CODE, { short: true }), DICT.en['forfaits.cause_codex_no_recent_short']);
    assert.equal(localizeCause(CODE), DICT.en['forfaits.cause_codex_no_recent']);
    assert.ok(!shortCause(CODE).includes('…'), 'short EN label must not be truncated');
    assert.notEqual(DICT.fr['forfaits.cause_codex_no_recent'], DICT.en['forfaits.cause_codex_no_recent']);
    assert.notEqual(DICT.fr['forfaits.cause_codex_no_recent_short'], DICT.en['forfaits.cause_codex_no_recent_short']);
    const stEn = blockState([codexAccount], NOW);
    assert.equal(stEn.degrade, true);
    assert.equal(stEn.cause, null, 'inline ribbon chip omits "no recent session"');
    assert.equal(stEn.causeDetail, null, 'no recent session: no red failure detail (#518)');
    assert.equal(stEn.lastObserved, true);

    // Other structured codes (rate_limited) resolve without parsing prose.
    assert.equal(shortCause('rate_limited'), '429');
    assert.equal(localizeCause(''), null);
  } finally {
    setAppLanguage('fr');
  }
});

test('#518 chain: from an account to the popover neutral line (lastObserved flows through plans.js)', () => {
  // Account with no recent Codex session but a past measure: blockState marks it
  // lastObserved, no error label.
  const codexAccount = {
    provider: 'openai',
    quotas: [{ window: '5h', utilization: 15, measured_at: minsAgo(90) }],
    quota_readable: { state: 'no', code: 'no_recent_rate_limit', reason: 'no recent Codex session rate limit reported' },
    machines: [],
  };
  const st = blockState([codexAccount], NOW);
  assert.equal(st.lastObserved, true);
  assert.equal(st.cause, null);
  assert.equal(st.causeDetail, null);
  // plans.js must carry it into the item (the two lines the PO allowed) — otherwise
  // the popover never sees it.
  const plansSrc = readFileSync(new URL('../../web/js/plans.js', import.meta.url), 'utf8');
  assert.match(plansSrc, /lastObserved \} = blockState\(cs, nowMs\);/, 'plans.js must unpack lastObserved from blockState');
  assert.match(plansSrc, /degrade,\s*\n\s*lastObserved,/, 'plans.js must fill item.lastObserved');
  // and the popover renders the neutral line from item.lastObserved.
  const popSrc = readFileSync(new URL('../../web/js/plans-popover.js', import.meta.url), 'utf8');
  assert.match(popSrc, /item\.lastObserved \? tp\('forfaits\.cause_codex_no_recent_observed_short'\)/);
});

test('plans.js wires ribbonDisplayName, billingTier group tags, live local entry, and localized causeDetail', () => {
  const plans = ['plans.js', 'plans-tiles.js', 'plans-popover.js']
    .map((f) => readFileSync(new URL(`../../web/js/${f}`, import.meta.url), 'utf8')).join('\n');
  assert.match(plans, /import \{[^}]*\bproviderBillingTier\b[^}]*\bribbonDisplayName\b[^}]*\bribbonTierLabel\b[^}]*\bbareLocalEntry\b[^}]*\} from '\.\/plan-metering\.js'/);
  assert.match(plans, /import \{ mergeAccountDetails \} from '\.\/subscription-models-pure\.js'/);
  assert.match(plans, /api\('GET', '\/api\/v3\/ui\/tool-accounts'\)/);
  assert.match(plans, /mergeAccountDetails\(accountsLast, detailAccountsLast\)/);
  assert.match(plans, /function displayName\(c\) \{\s*return ribbonDisplayName\(c, accountsLast \|\| \[\]\);\s*\}/);
  assert.match(plans, /const billingTier = providerBillingTier\(cs\);/);
  assert.match(plans, /ribbonTierLabel\(tier\)/);
  assert.match(plans, /bareLocalEntry\(cs, displayName\(cs\[0\]\), manualOnlyIds\)/);
  // #911: one card for every kind, every kind a button opening the same popover.
  assert.match(plans, /const node = renderCard\(item, expanded, onToggle, folded\);/);
  assert.match(plans, /item\.causeDetail \|\| item\.cause/);
});
