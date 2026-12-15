// Pure DOM-free tests for Consumption active vs cache-read cost split,
// cache-rewrite / 1h expiration signal, and provider/level drill-down (#473).
// COMMAND: node --test tests/front/usage-active-cost-drilldown-473.test.mjs

import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import * as P from '../../web/js/usage-pure.js';
import { applyFilters, toggleValue } from '../../web/js/filter-bar-pure.js';
import { setAppLanguage, translate } from '../../web/js/i18n-pure.js';

const M = 1e6;

test('apiPriceSplit separates active spend from cache-read spend and keeps unpriced models null', () => {
  // claude-opus-5-5: [4, 20, 8, 0.20] $ per million (input, output, cache_write, cache_read)
  const s = {
    model: 'claude-opus-5-5',
    input: M,
    output: 0.5 * M,
    cache_write: M,
    cache_read: 10 * M,
  };
  const split = P.apiPriceSplit(s);
  assert.ok(split);
  // active = 4 + 10 + 8 = 22 $, cacheRead = 2 $, total = 24 $
  assert.ok(Math.abs(split.activeUsd - 22) < 1e-9);
  assert.ok(Math.abs(split.cacheReadUsd - 2) < 1e-9);
  assert.ok(Math.abs(split.totalUsd - 24) < 1e-9);
  assert.ok(Math.abs(split.totalUsd - P.apiPrice(s)) < 1e-9);
  assert.ok(Math.abs(split.activeShare - 22 / 24) < 1e-9);
  assert.ok(Math.abs(split.cacheReadShare - 2 / 24) < 1e-9);

  // Priced model with zero tokens yields 0 cost and null shares (no NaN).
  const zero = P.apiPriceSplit({ model: 'claude-opus-5-5', input: 0, output: 0, cache_write: 0, cache_read: 0 });
  assert.deepEqual(zero, {
    totalUsd: 0,
    activeUsd: 0,
    cacheReadUsd: 0,
    activeShare: null,
    cacheReadShare: null,
  });

  // Unpriced models stay null (never forced to $0).
  assert.equal(P.apiPriceSplit({ model: 'unknown-model-x', input: M, cache_read: M }), null);
  assert.equal(P.apiPriceSplit({ model: 'openrouter/free', input: M }), null);
  assert.equal(P.apiPriceSplit(null), null);
});

test('priceSummary aggregates activeUsd/cacheReadUsd and shares without breaking partial/unpriced handling', () => {
  const summary = P.priceSummary([
    // claude-opus-5-5: active = 4 + 8 = 12 $, cacheRead = 4 $, total = 16 $
    { model: 'claude-opus-5-5', input: M, output: 0, cache_write: M, cache_read: 20 * M },
    // Unpriced model: must stay unpriced and mark summary partial.
    { model: 'unknown-local-model', input: 3 * M, cache_read: M },
  ]);

  assert.ok(Math.abs(summary.usd - 16) < 1e-9);
  assert.ok(Math.abs(summary.activeUsd - 12) < 1e-9);
  assert.ok(Math.abs(summary.cacheReadUsd - 4) < 1e-9);
  assert.ok(Math.abs(summary.activeShare - 0.75) < 1e-9);
  assert.ok(Math.abs(summary.cacheReadShare - 0.25) < 1e-9);
  assert.equal(summary.partial, true);
  assert.deepEqual(summary.sansPrix, { jetons: 4 * M, modeles: ['unknown-local-model'] });

  // All-unpriced and empty sets keep null shares.
  const unpricedOnly = P.priceSummary([{ model: 'unknown-local-model', input: M }]);
  assert.equal(unpricedOnly.usd, 0);
  assert.equal(unpricedOnly.activeUsd, 0);
  assert.equal(unpricedOnly.cacheReadUsd, 0);
  assert.equal(unpricedOnly.activeShare, null);
  assert.equal(unpricedOnly.cacheReadShare, null);
  assert.equal(unpricedOnly.jetonsPrices, 0);

  const empty = P.priceSummary([]);
  assert.equal(empty.activeShare, null);
  assert.equal(empty.cacheReadShare, null);
});

test('cacheRewriteSignal flags heavy cache rewrites and ignores low-volume or normal-ratio noise', () => {
  // Ratio mode: cache_write >= 100k AND ratio >= 2x -> flagged.
  const heavy = P.cacheRewriteSignal({
    input: 5_000,
    output: 5_000,
    cache_read: 400_000,
    cache_write: 250_000,
    context_used: 100_000,
  });
  assert.ok(heavy);
  assert.equal(heavy.flagged, true);
  assert.equal(heavy.mode, 'ratio');
  assert.equal(heavy.cacheWrite, 250_000);
  assert.equal(heavy.contextUsed, 100_000);
  assert.ok(Math.abs(heavy.ratio - 2.5) < 1e-9);

  // Guard 1: high ratio but below 100k token floor -> ignored.
  assert.equal(P.cacheRewriteSignal({
    cache_write: 80_000,
    cache_read: 50_000,
    context_used: 10_000,
  }), null);

  // Guard 2: above 100k floor but ratio < 2x (single warm write) -> ignored.
  assert.equal(P.cacheRewriteSignal({
    cache_write: 180_000,
    cache_read: 500_000,
    context_used: 120_000,
  }), null);

  // Fallback mode (no context_used): >= 400k AND >= 20% share -> flagged.
  const fallbackHit = P.cacheRewriteSignal({
    input: 10_000,
    output: 10_000,
    cache_read: 980_000,
    cache_write: 500_000,
    context_used: null,
  });
  assert.ok(fallbackHit);
  assert.equal(fallbackHit.flagged, true);
  assert.equal(fallbackHit.mode, 'fallback');
  assert.equal(fallbackHit.ratio, null);
  assert.ok(Math.abs(fallbackHit.share - 500_000 / 1_500_000) < 1e-9);

  // Fallback guard 1: single cold-start (~200k) without context_used -> ignored.
  assert.equal(P.cacheRewriteSignal({
    cache_write: 200_000,
    cache_read: 0,
    context_used: null,
  }), null);

  // Fallback guard 2: large session with small cache_write share (< 20%) -> ignored.
  assert.equal(P.cacheRewriteSignal({
    cache_write: 500_000,
    cache_read: 20_000_000,
    context_used: null,
  }), null);

  // Cumulative context: a lifetime counter is never a divisor; a heavy rewrite is caught
  // by the absolute floor even when cache reads dilute the share far below 20%.
  const cumulative = P.cacheRewriteSignal({
    cache_write: 8_000_000,
    cache_read: 97_000_000,
    context_used: 30_000_000,
    context_nature: 'cumulative',
  });
  assert.ok(cumulative);
  assert.equal(cumulative.mode, 'fallback');
  assert.equal(cumulative.contextUsed, null);
  assert.equal(cumulative.ratio, null);

  // Cumulative context with a strong share still flags through the share guard.
  const cumulativeShare = P.cacheRewriteSignal({
    cache_write: 500_000,
    cache_read: 900_000,
    context_used: 1_500_000,
    context_nature: 'cumulative',
  });
  assert.ok(cumulativeShare);
  assert.equal(cumulativeShare.mode, 'fallback');

  // Cumulative context with low cache_write stays quiet.
  assert.equal(P.cacheRewriteSignal({
    cache_write: 200_000,
    cache_read: 100_000,
    context_used: 5_000_000,
    context_nature: 'cumulative',
  }), null);

  // countCacheRewrites sums only flagged sessions.
  const summary = P.countCacheRewrites([
    { cache_write: 250_000, cache_read: 400_000, context_used: 100_000 },
    { cache_write: 80_000, cache_read: 50_000, context_used: 10_000 },
    { cache_write: 500_000, cache_read: 900_000, context_used: null },
  ]);
  assert.deepEqual(summary, { count: 2, cacheWrite: 750_000 });
});

test('cacheRewriteBadge formats localized FR and EN labels and tooltips', () => {
  const ratioSig = P.cacheRewriteSignal({
    cache_write: 250_000,
    cache_read: 400_000,
    context_used: 100_000,
  });
  const frRatio = P.cacheRewriteBadge(ratioSig, 'fr');
  const enRatio = P.cacheRewriteBadge(ratioSig, 'en');
  assert.equal(frRatio.label, 'réécrit ×2,5');
  assert.equal(enRatio.label, 'rewrite ×2.5');
  assert.match(frRatio.tip, /250 k/);
  assert.match(frRatio.tip, /100 k/);
  assert.match(enRatio.tip, /250 k/);
  assert.match(enRatio.tip, /100 k/);

  const fbSig = P.cacheRewriteSignal({
    cache_write: 500_000,
    cache_read: 500_000,
    context_used: null,
  });
  const frFb = P.cacheRewriteBadge(fbSig, 'fr');
  const enFb = P.cacheRewriteBadge(fbSig, 'en');
  assert.equal(frFb.label, 'réécrit 50 %');
  assert.equal(enFb.label, 'rewrite 50%');
  assert.match(frFb.tip, /500 k/);
  assert.match(enFb.tip, /500 k/);

  assert.equal(P.cacheRewriteBadge(null, 'en'), null);
});

test('drilldownDims exposes thread and session when provider or level filter is active', () => {
  const dims = [
    { key: 'session', of: (s) => s.id },
    { key: 'thread', of: (s) => s.thread_id },
    { key: 'agent', of: (s) => s.agent },
    { key: 'level', of: P.sessionLaunchLevel },
    { key: 'provider', of: (s) => s.provider },
  ];

  // Single session in a single thread: without filter, nothing splits.
  const single = [
    { id: 10, thread_id: 42, thread_subject: 'Release prep', agent: 'a1', level: 'expert', provider: 'anthropic', tokens: 1000 },
  ];
  assert.deepEqual(P.drilldownDims(single, dims, {}), []);
  // With provider filter active, thread and session become directly selectable.
  assert.deepEqual(
    P.drilldownDims(single, dims, { provider: 'anthropic' }).map((d) => d.key),
    ['session', 'thread'],
  );
  // With launch level filter active, thread and session become directly selectable too.
  assert.deepEqual(
    P.drilldownDims(single, dims, { level: ['expert'] }).map((d) => d.key),
    ['session', 'thread'],
  );
  // If no row has a thread_id, only session is kept.
  const noThread = [{ id: 11, thread_id: null, agent: 'a1', level: 'expert', provider: 'anthropic', tokens: 500 }];
  assert.deepEqual(
    P.drilldownDims(noThread, dims, { provider: 'anthropic' }).map((d) => d.key),
    ['session'],
  );

  // Thread click-to-filter narrows sessions to the chosen thread.
  const multi = [
    ...single,
    { id: 12, thread_id: 99, thread_subject: 'Other thread', agent: 'a2', level: 'expert', provider: 'anthropic', tokens: 800 },
  ];
  const state = toggleValue({}, 'thread', 42);
  const kept = applyFilters(multi, dims, state);
  assert.deepEqual(kept.map((s) => s.id), [10]);
});

test('FR/EN i18n keys for #473 localize cleanly and differ between languages', () => {
  const keys = [
    'usage.thread',
    'usage.drilldown_label',
    'usage.cost_active',
    'usage.cost_active_tip',
    'usage.cost_cache_read',
    'usage.cost_cache_read_tip',
    'usage.cost_split_inline',
    'usage.cache_rewrite_badge_ratio',
    'usage.cache_rewrite_badge_fallback',
    'usage.cache_rewrite_tip_ratio',
    'usage.cache_rewrite_tip_fallback',
    'usage.cache_rewrite_count_one',
    'usage.cache_rewrite_count_many',
    'usage.cache_rewrite_count_tip',
  ];
  const vars = {
    active: '$10',
    active_pct: '80%',
    cache: '$2.50',
    cache_pct: '20%',
    mult: '2.5',
    pct: '50%',
    write: '500 k',
    ctx: '200 k',
    n: 2,
  };
  try {
    for (const k of keys) {
      const fr = translate('fr', k, vars);
      const en = translate('en', k, vars);
      assert.notEqual(fr, k, `missing FR key: ${k}`);
      assert.notEqual(en, k, `missing EN key: ${k}`);
      assert.notEqual(fr, en, `FR/EN identical for ${k}`);
    }
  } finally {
    setAppLanguage('fr');
  }
});

test('usage.js and usage.css wire active cost split, cache-rewrite badge, and thread drill-down', () => {
  const js = readFileSync(new URL('../../web/js/usage.js', import.meta.url), 'utf8');
  assert.match(js, /key:\s*'thread',\s*label:\s*tr\('usage\.thread'\)/);
  assert.match(js, /drilldownDims\(/);
  assert.match(js, /apiPriceSplit\(/);
  assert.match(js, /cacheRewriteBadge\(cacheRewriteSignal\(s\)\)/);
  assert.match(js, /countCacheRewrites\(/);

  const css = readFileSync(new URL('../../web/css/usage.css', import.meta.url), 'utf8');
  assert.match(css, /\.co-rewrite-badge,\s*\.co-rewrite-count/);
  assert.match(css, /\.co-drill-btn/);
  // Zero hardcoded hex colors in usage.css (all colors must use CSS tokens).
  assert.equal(/#[0-9a-f]{3,8}\b/i.test(css), false, 'hardcoded hex color found in usage.css');
});

test('requests KPI pill names the non-cache cost share and explains it on hover', () => {
  assert.equal(translate('fr', 'usage.kpi_req_active_badge', { pct: '50 %' }), 'coût hors cache 50 %');
  assert.match(translate('fr', 'usage.kpi_req_active_tip'), /jetons actifs.*relectures de cache/);
  assert.equal(translate('en', 'usage.kpi_req_active_badge', { pct: '50%' }), 'non-cache cost 50%');
  assert.match(translate('en', 'usage.kpi_req_active_tip'), /active tokens.*cache reads/);
  const src = readFileSync(new URL('../../web/js/usage-panels.js', import.meta.url), 'utf8');
  assert.match(src, /title: tr\('usage\.kpi_req_active_tip'\),\s*text: tp\('usage\.kpi_req_active_badge'/);
});
