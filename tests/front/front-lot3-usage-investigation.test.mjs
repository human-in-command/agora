// Unit and regression tests for the /usage investigation mode redesign (#657):
// - Extended presets (24h/7d/30d/90d/quota/all) + custom [from, to] queries
// - Explicit metric modes (quota, active, sessions, requests, raw) & metric-aware bars
// - Structured anomaly detection (0 msg, high context, cache rewrite) with zero prose regex
// - Filtered 5-card KPIs, tier comparison & unit-cost insight, 3-segment breakdown bars
// - Compact top provider ribbon with Google primary-pool isolation & live unmetered free usage
// - Guardrails: line caps, sw.js & index.html parity, acyclic graph, zero innerHTML,
//   zero emojis, token-only WCAG CSS (never color: var(--chart-*)), FR/EN i18n parity.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

import {
  HIGH_CONTEXT_RATIO,
  isHighContextSession,
  TIER_SLOTS,
  USAGE_METRICS,
  USAGE_PRESETS,
  buildUsageApiQuery,
  buildUsageProviderRibbon,
  computeInvestigationKpis,
  computeQuotaWindowRange,
  computeTierComparison,
  formatMetricValue,
  isAnomalySession,
  rowMetricValue,
  sessionActiveTokens,
  sessionAnomalies,
  sessionStatusTags,
  tierInsight,
  tokenSplitBars,
  usageAxisTicks,
  usageMetricBars,
} from '../../web/js/usage-investigation-pure.js';
import { DICT, setAppLanguage } from '../../web/js/i18n-pure.js';

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..', '..');
const read = (rel) => readFileSync(path.join(ROOT, rel), 'utf8');
const lineCount = (s) => (s.length === 0 ? 0 : s.split(/\r?\n/).length - (s.endsWith('\n') ? 1 : 0));

function stripCssComments(src) {
  let out = '';
  let i = 0;
  while (i < src.length) {
    const start = src.indexOf('/*', i);
    if (start < 0) { out += src.slice(i); break; }
    out += src.slice(i, start);
    const end = src.indexOf('*/', start + 2);
    if (end < 0) break;
    i = end + 2;
  }
  return out;
}

const NOW = Date.parse('2026-12-14T10:00:00Z');

test('buildUsageApiQuery and computeQuotaWindowRange handle presets, quota window, and custom ranges', () => {
  assert.deepEqual(USAGE_PRESETS, ['15m', '1h', '5h', '24h', '7d', '30d', '90d', 'quota', 'all']);
  assert.deepEqual(USAGE_METRICS, ['quota', 'active', 'sessions', 'requests', 'raw']);
  assert.equal(buildUsageApiQuery({ preset: '30d' }), '/api/v3/ui/usage?window=30d');
  assert.equal(buildUsageApiQuery({ preset: '90d' }), '/api/v3/ui/usage?window=90d');
  assert.equal(buildUsageApiQuery({ preset: 'all' }), '/api/v3/ui/usage?window=all');
  assert.equal(
    buildUsageApiQuery({ preset: 'custom', customFrom: '2026-12-13T10:00:00Z', customTo: '2026-12-14T10:00:00Z' }),
    '/api/v3/ui/usage?from=2026-12-13T10%3A00%3A00Z&to=2026-12-14T10%3A00%3A00Z',
  );

  const accounts = [{
    id: 1,
    provider: 'google',
    quotas: [
      { scope: 'gemini', window: 'week', utilization: 31, resets_at: '2026-12-18T10:00:00Z', measured_at: '2026-12-14T09:55:00Z' },
      { scope: 'claude-gpt', window: 'week', utilization: 100, resets_at: '2026-12-15T10:00:00Z', measured_at: '2026-12-14T09:55:00Z' },
    ],
  }];
  const qRange = computeQuotaWindowRange(accounts, 'google', NOW);
  assert.equal(qRange.from, '2026-12-11T10:00:00.000Z');
  assert.equal(qRange.to, '2026-12-14T10:00:00.000Z');
  const qUrl = buildUsageApiQuery({ preset: 'quota', accounts, chosenProvider: 'google', nowMs: NOW });
  assert.match(qUrl, /^\/api\/v3\/ui\/usage\?from=2026-12-11/);
});

test('sessionAnomalies and sessionStatusTags detect 0 msg, high context, and cache rewrites deterministically', () => {
  const runaway = {
    id: 101, open: true, messages_total: 0, requests: 468, tokens: 430_000_000,
    input: 14_800_000, output: 1_900_000, cache_read: 412_000_000, cache_write: 1_300_000,
    context_used: 482_000, context_max: 500_000,
  };
  const anoms = sessionAnomalies(runaway);
  assert.equal(isAnomalySession(runaway), true);
  assert.deepEqual(anoms.map((a) => a.kind), ['zero_msg', 'high_ctx', 'cache_rewrite']);
  const tags = sessionStatusTags(runaway);
  assert.ok(tags.includes('open') && tags.includes('anomaly') && tags.includes('zero_msg') && tags.includes('high_ctx'));

  const healthy = {
    id: 102, open: false, messages_total: 6, requests: 18, tokens: 2_000_000,
    input: 120_000, output: 30_000, cache_read: 1_850_000, cache_write: 0,
    context_used: 95_000,
  };
  assert.equal(isAnomalySession(healthy), false);
  assert.deepEqual(sessionStatusTags(healthy), ['ended']);

  // A cumulative counter is a token total, never a context peak.
  const cumulative = { ...healthy, context_used: 1_000_000, context_nature: 'cumulative' };
  assert.equal(sessionAnomalies(cumulative).some((a) => a.kind === 'high_ctx'), false);
});

test('isHighContextSession scales with the context window and never fires without one (#1039)', () => {
  assert.equal(HIGH_CONTEXT_RATIO, 0.75);
  // Known 1M window: 400k is normal, 750k fires.
  assert.equal(isHighContextSession({ context_used: 400_000, context_max: 1_000_000 }), false);
  assert.equal(isHighContextSession({ context_used: 750_000, context_max: 1_000_000 }), true);
  // Known 200k window: 150k fires.
  assert.equal(isHighContextSession({ context_used: 150_000, context_max: 200_000 }), true);
  assert.equal(isHighContextSession({ context_used: 100_000, context_max: 200_000 }), false);
  // No known window: nothing to measure against, never a fixed threshold.
  assert.equal(isHighContextSession({ context_used: 299_999 }), false);
  assert.equal(isHighContextSession({ context_used: 900_000 }), false);
  assert.equal(isHighContextSession({ context_used: 900_000, context_max: 0 }), false);
  // Cumulative nature and missing session never fire.
  assert.equal(isHighContextSession({ context_used: 900_000, context_max: 1_000_000, context_nature: 'cumulative' }), false);
  assert.equal(isHighContextSession(null), false);
});

test('computeInvestigationKpis, computeTierComparison, tierInsight, and usageMetricBars reflect filtered rows across all metrics', () => {
  const rows = [
    {
      id: 1, provider: 'google', level: 'expert', open: true,
      input: 10_000_000, output: 2_000_000, cache_read: 200_000_000, cache_write: 0,
      tokens: 212_000_000, requests: 200, context_used: 450_000, context_max: 500_000, messages_total: 0,
      quota_share_pct: 18.0, model: 'gemini-4-neon-xhigh',
      bars: [[0, 6_000_000, 1_000_000, 100_000_000, 0], [1, 4_000_000, 1_000_000, 100_000_000, 0]],
    },
    {
      id: 2, provider: 'google', level: 'standard', open: false,
      input: 1_000_000, output: 200_000, cache_read: 18_800_000, cache_write: 0,
      tokens: 20_000_000, requests: 20, context_used: 90_000, messages_total: 5,
      quota_share_pct: 2.0, model: 'gemini-4-neon-medium',
      bars: [[1, 1_000_000, 200_000, 18_800_000, 0]],
    },
    {
      id: 3, provider: 'google', level: 'standard', open: false,
      input: 1_000_000, output: 200_000, cache_read: 18_800_000, cache_write: 0,
      tokens: 20_000_000, requests: 20, context_used: 80_000, messages_total: 4,
      quota_share_pct: 2.0, model: 'gemini-4-neon-medium',
      bars: [[2, 1_000_000, 200_000, 18_800_000, 0]],
    },
  ];
  const deltas = { google: { provider: 'google', scope: 'gemini', window: 'week', delta_pct: 22, uncertainty_pct: 20 } };

  const kpis = computeInvestigationKpis(rows, deltas, 'google');
  assert.equal(kpis.quota.hasMeasured, true);
  assert.equal(kpis.quota.sumPct, 22);
  assert.equal(kpis.quota.uncertaintyPct, 20);
  assert.equal(kpis.active.total, 14_400_000);
  assert.equal(sessionActiveTokens(rows[0]), 12_000_000);
  assert.equal(kpis.requestsAndCost.requests, 240);
  assert.equal(kpis.anomalies.count, 1);
  assert.equal(kpis.anomalies.zeroMsgCount, 1);
  assert.equal(kpis.anomalies.highCtxCount, 1);
  assert.equal(kpis.anomalies.quotaShareSum, 18);

  const tiers = computeTierComparison(rows, 'quota', 'en');
  assert.deepEqual(tiers.map((t) => [t.key, t.sessions, t.slot]), [
    ['expert', 1, TIER_SLOTS.expert],
    ['standard', 2, TIER_SLOTS.standard],
  ]);
  const insightEn = tierInsight(tiers, 'quota', 'en');
  assert.match(insightEn, /Expert/);
  assert.match(insightEn, /Standard/);

  const usageMeta = { since: '2026-12-14T07:00:00Z', step_s: 3600, bar_count: 3 };
  const slots = new Map(Object.entries(TIER_SLOTS));
  const qBars = usageMetricBars(usageMeta, rows, (s) => s.level, slots, 'quota');
  const qSum = qBars.reduce((a, b) => a + b.total, 0);
  assert.ok(Math.abs(qSum - 22) < 1e-6, `quota bar sum expected 22, got ${qSum}`);
  const actBars = usageMetricBars(usageMeta, rows, (s) => s.level, slots, 'active');
  assert.equal(actBars.reduce((a, b) => a + b.total, 0), 14_400_000);
  const sessBars = usageMetricBars(usageMeta, rows, (s) => s.level, slots, 'sessions');
  assert.deepEqual(sessBars.map((b) => b.total), [1, 2, 1]);
  assert.equal(rowMetricValue(rows[0], 'requests'), 200);
  assert.ok(formatMetricValue(18, 'quota', 'en').includes('18'));

  const ticks30d = usageAxisTicks(NOW - 30 * 24 * 3600e3, NOW);
  assert.ok(ticks30d.length >= 4 && ticks30d.every((t) => t.mode === 'day'));

  const split = tokenSplitBars(rows[0]);
  assert.equal(split.inPct + split.outPct + split.cachePct, 100);
});

test('buildUsageProviderRibbon isolates Google primary pool from saturated secondary pool and surfaces free 24h usage', () => {
  const quotas = {
    accounts: [
      {
        id: 1, provider: 'google', billing_tier: 'paid',
        machines: [{ machine: 'host-a', tools: ['gemini'], state: 'confirmed' }],
        quotas: [
          { scope: 'gemini', window: 'week', utilization: 31, measured_at: '2026-12-14T09:55:00Z' },
          { scope: 'claude-gpt', window: 'week', utilization: 100, measured_at: '2026-12-14T09:55:00Z' },
        ],
      },
      {
        id: 2, provider: 'opencode', billing_tier: 'free',
        machines: [{ machine: 'host-a', tools: ['opencode'], state: 'confirmed' }],
        quotas: [],
        usage_24h: { tokens: 308_000_000, requests: 32, sessions: 4 },
        retry_at: '2026-12-14T10:12:00Z',
      },
    ],
  };
  const ribbon = buildUsageProviderRibbon(quotas, [], NOW);
  const google = ribbon.ordered.find((e) => e.provider === 'google');
  const opencode = ribbon.ordered.find((e) => e.provider === 'opencode');
  assert.equal(google.pct, 31);
  assert.equal(google.state, 'open');
  assert.match(google.secondaryNote, /100 %/);
  assert.equal(opencode.unmeasured, true);
  assert.equal(opencode.usage24h.requests, 32);
  assert.equal(opencode.retry.active, true);
});

test('buildUsageProviderRibbon honors an explicit primary_scope over a first-ranked account-wide pool', () => {
  const quotas = {
    accounts: [
      {
        id: 3, provider: 'google', billing_tier: 'paid', primary_scope: 'gemini',
        machines: [{ machine: 'host-b', tools: ['gemini'], state: 'confirmed' }],
        quotas: [
          // Account-wide pool ranks first in canonical scope order and is saturated:
          // without the explicit primary_scope it would wrongly drive the tile.
          { scope: '', window: 'week', utilization: 100, measured_at: '2026-12-14T09:55:00Z' },
          { scope: 'gemini', window: 'week', utilization: 31, measured_at: '2026-12-14T09:55:00Z' },
        ],
      },
    ],
  };
  const ribbon = buildUsageProviderRibbon(quotas, [], NOW);
  const google = ribbon.ordered.find((e) => e.provider === 'google');
  assert.equal(google.pct, 31);
  assert.equal(google.state, 'open');
  assert.ok(google.primaryScope, 'the explicit primary_scope pool must label the tile');
  // The account-wide secondary pool has no name: it never produces a secondary note.
  assert.equal(google.secondaryNote, null);
});

test('Lot 3 modules pass line caps, sw.js/index.html parity, zero innerHTML, zero emoji, and WCAG token-only CSS', () => {
  const jsMods = ['usage.js', 'usage-controls.js', 'usage-panels.js', 'usage-investigation-pure.js'];
  const sw = read('web/pwa/sw.js');
  const emojiRe = /[\u{1F300}-\u{1FAFF}\u26A0\u26A1\u2728]/u;
  for (const mod of jsMods) {
    const src = read(path.join('web', 'js', mod));
    assert.ok(lineCount(src) <= 600, `web/js/${mod} exceeds 600 lines (${lineCount(src)})`);
    assert.ok(sw.includes(`'${mod}'`), `web/pwa/sw.js missing '${mod}'`);
    assert.doesNotMatch(src, /\.(?:innerHTML|outerHTML|insertAdjacentHTML)\b/, `${mod} must not inject raw HTML`);
    assert.equal(emojiRe.test(src), false, `${mod} must not contain off-theme emojis`);
  }
  assert.doesNotMatch(read('web/js/usage-controls.js'), /from\s+['"]\.\/usage\.js['"]/);
  assert.doesNotMatch(read('web/js/usage-panels.js'), /from\s+['"]\.\/usage\.js['"]/);
  assert.doesNotMatch(read('web/js/usage-investigation-pure.js'), /from\s+['"]\.\/usage(?:-panels)?\.js['"]/);

  const html = read('web/index.html');
  const noHardcodedColor = /#[0-9a-f]{3,8}\b|\b(?:rgba?|hsla?)\(\s*[\d.]/i;
  const noChartTextColor = /(?<![\w-])color\s*:\s*var\(--chart-/;
  for (const css of ['usage.css', 'usage-table.css']) {
    const src = read(path.join('web', 'css', css));
    assert.ok(lineCount(src) <= 500, `web/css/${css} exceeds 500 lines (${lineCount(src)})`);
    assert.ok(html.includes(`/static/css/${css}`), `web/index.html missing ${css}`);
    const cleaned = stripCssComments(src);
    assert.doesNotMatch(cleaned, noHardcodedColor, `web/css/${css} must use theme tokens only`);
    assert.doesNotMatch(cleaned, noChartTextColor, `web/css/${css} must never use --chart-* as text color`);
    assert.equal(emojiRe.test(src), false, `web/css/${css} must not contain emojis`);
  }

  for (const key of [
    'usage.win_30d', 'usage.win_90d', 'usage.win_quota', 'usage.win_all',
    'usage.metric_quota', 'usage.metric_active', 'usage.view_anomalies', 'usage.facets_label',
    'usage.kpi_quota_title', 'usage.kpi_anom_title', 'usage.tiers_title', 'usage.table_title',
    'usage.sig_zero_msg', 'usage.sig_high_ctx',
  ]) {
    assert.ok(DICT.fr[key], `missing FR key ${key}`);
    assert.ok(DICT.en[key], `missing EN key ${key}`);
    assert.equal(emojiRe.test(DICT.fr[key]), false, `FR key ${key} contains emoji`);
    assert.equal(emojiRe.test(DICT.en[key]), false, `EN key ${key} contains emoji`);
  }
  setAppLanguage('fr');
});
