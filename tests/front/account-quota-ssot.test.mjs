import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';

import {
  canonicalAccountName,
  filterOrphanAccounts,
  isLocalAccount,
  quotaGaugeClass,
  quotaLevelTier,
  QUOTA_LEVEL_THRESHOLDS,
  QUOTA_RELIABILITY_KEYS,
  QUOTA_WINDOW_KEYS,
} from '../../web/js/account-quota-pure.js';
import { accountFilling } from '../../web/js/levels-panel-pure.js';
import { isManualOnlyProvider, blockState } from '../../web/js/plan-metering.js';
import { DICT } from '../../web/js/i18n-pure.js';

test('service worker caches the shared account and quota module', () => {
  const sw = readFileSync(new URL('../../web/pwa/sw.js', import.meta.url), 'utf8');
  assert.match(sw, /'account-quota-pure\.js'/);
});

test('local account detection and canonical names are shared', () => {
  assert.equal(isLocalAccount({ type: 'local' }), true);
  assert.equal(isLocalAccount({ billing_tier: 'local' }), true);
  assert.equal(isLocalAccount({ provider: 'openai' }), false);
  assert.equal(canonicalAccountName({ type: 'local', label: 'Local server' }), 'Local server');
  assert.equal(canonicalAccountName({ type: 'local', provider_label: 'Local OpenAI', provider: 'openai' }), 'Local OpenAI');
  assert.equal(canonicalAccountName({ provider: 'openrouter', label: 'OpenRouter Free' }), 'OpenRouter');
  assert.equal(canonicalAccountName({ provider: 'opencode' }), 'OpenCode Zen');
  assert.equal(canonicalAccountName({ provider: 'anthropic' }), 'Claude');
  assert.equal(canonicalAccountName({ provider: 'zai' }), 'GLM');
  assert.equal(canonicalAccountName({ provider: 'google', label: 'Google AI Ultra' }), 'Google');
  assert.equal(canonicalAccountName({ provider: 'custom', label: 'Custom Plan' }), 'Custom Plan');
  assert.equal(canonicalAccountName({ provider: 'xai', label: 'Primary' }, [
    { provider: 'xai', label: 'Primary' }, { provider: 'xai', label: 'Backup' },
  ]), 'xAI · Primary');
});

test('orphan filtering treats machine and installation bindings alike', () => {
  const orphan = { id: 1, provider: 'xai', machines: [], installations: [] };
  const viaMachine = { id: 2, provider: 'xai', machines: [{ id: 'm' }], installations: [] };
  assert.deepEqual(filterOrphanAccounts([orphan, viaMachine]), [viaMachine]);
  const viaInstallation = { id: 3, provider: 'xai', machines: [], installations: [{ id: 'i' }] };
  assert.deepEqual(filterOrphanAccounts([orphan, viaInstallation]), [viaInstallation]);
  assert.deepEqual(filterOrphanAccounts([orphan]), [orphan]);
});

test('quota tiers use the single 70 and 85 percent thresholds', () => {
  assert.deepEqual({ ...QUOTA_LEVEL_THRESHOLDS }, { orange: 70, darkOrange: 85 });
  assert.deepEqual([69.9, 70, 84.9, 85, 100].map(quotaLevelTier), ['bas', 'moyen', 'moyen', 'haut', 'haut']);
  assert.deepEqual([69.9, 70, 84.9, 85, 100].map(quotaGaugeClass), ['bas', 'moyen', 'moyen', 'haut', 'haut']);
});

test('all shared window and reliability keys exist in both catalogs', () => {
  for (const key of [...Object.values(QUOTA_WINDOW_KEYS), ...Object.values(QUOTA_RELIABILITY_KEYS)]) {
    assert.ok(Object.hasOwn(DICT.fr, key), `missing French translation: ${key}`);
    assert.ok(Object.hasOwn(DICT.en, key), `missing English translation: ${key}`);
  }
});

test('a fresh Codex no-recent reading remains current; a stale one degrades', () => {
  const now = Date.parse('2026-10-07T18:40:00Z');
  const accountAt = (minutes) => ({
    provider: 'openai',
    quotas: [{ window: '5h', utilization: 15, measured_at: new Date(now - minutes * 60000).toISOString() }],
    quota_readable: { state: 'no', code: 'no_recent_rate_limit', reason: 'no recent Codex session rate limit reported' },
    machines: [],
  });
  assert.equal(blockState([accountAt(5)], now).degrade, false);
  assert.equal(blockState([accountAt(90)], now).degrade, true);
});

test('multi-account ribbon and filling lookups use account IDs', () => {
  assert.equal(isManualOnlyProvider([{ id: 21, provider: 'xai', manual_only: false }], new Set([21])), true);
  assert.equal(isManualOnlyProvider([{ id: 22, provider: 'xai', manual_only: false }], new Set([21])), false);
  const view = { accounts: [
    { id: 21, provider: 'xai', filling: 31, trend_24h: 2, history: [10, 31] },
    { id: 22, provider: 'xai', filling: 82, trend_24h: -4, history: [90, 82] },
  ] };
  assert.deepEqual(accountFilling(view, 21), { filling: 31, trend: '↗ +2', history: [10, 31] });
  assert.deepEqual(accountFilling(view, 22), { filling: 82, trend: '↘ −4', history: [90, 82] });
});
