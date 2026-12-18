// Model calls on the Usage screen: the billing tier breakdown leads each tile with the
// number of model calls per tier (tokens below, every figure stack tooltipped and carrying
// a short visible label), the metric selector keeps quota first with model calls second,
// the chart defaults to quota and falls back to model calls when no quota reading exists,
// the "active tokens" label reads "tokens outside cache" in both catalogs, and the
// requests KPI vocabulary aligns with the "model calls" metric name.
// COMMAND (from repository root):
//   node --test tests/front/usage-model-calls.test.mjs

import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';

import { USAGE_BILLING_SLOTS, computeBillingTierBreakdown, sessionBillingTier } from '../../web/js/usage-billing-pure.js';
import { USAGE_METRICS, usageMetricBars } from '../../web/js/usage-investigation-pure.js';
import { measuredMetric } from '../../web/js/usage-metric-pure.js';
import { translate } from '../../web/js/i18n-pure.js';

const read = (rel) => readFileSync(new URL(`../../${rel}`, import.meta.url), 'utf8');

test('the billing tier breakdown leads each tier with its model calls, tokens below', () => {
  const rows = [
    { billing_tier: 'free', input: 100, output: 50, tokens: 300, requests: 3 },
    { billing_tier: 'free', input: 10, output: 5, tokens: 30, requests: 7 },
    { billing_tier: 'paid', input: 400, output: 100, tokens: 700, requests: 10 },
  ];
  const out = computeBillingTierBreakdown(rows);
  assert.equal(out.totalCalls, 20);
  const by = new Map(out.rows.map((r) => [r.key, r]));
  // Model calls lead: free made 50 % of the calls although it dominates the tokens.
  assert.equal(by.get('free').calls, 10);
  assert.equal(by.get('free').callShare, 0.5);
  assert.equal(by.get('paid').calls, 10);
  assert.equal(by.get('paid').callShare, 0.5);
  // Token figures stay aggregated below the calls.
  assert.equal(by.get('free').activeTokens, 165);
  assert.equal(by.get('free').tokens, 330);
  assert.equal(by.get('paid').activeTokens, 500);
  assert.ok(Math.abs(out.rows.reduce((a, r) => a + r.callShare, 0) - 1) < 1e-12);
});

test('the metric selector keeps quota first, model calls second, and defaults to quota', () => {
  assert.deepEqual(USAGE_METRICS, ['quota', 'requests', 'active', 'sessions', 'raw']);
  assert.equal(translate('en', 'usage.metric_requests'), 'Model calls');
  assert.equal(translate('fr', 'usage.metric_requests'), 'Appels modèle');
  assert.equal(translate('en', 'usage.chart_title_requests'), 'Model call pace');
  assert.equal(translate('fr', 'usage.chart_title_requests'), 'Rythme des appels modèle');
  const js = read('web/js/usage.js');
  assert.match(js, /storedMetric : 'quota'/, 'the chart must default to the quota metric');
});

test('the token rate chart falls back to model calls when quota is unmeasured', () => {
  assert.equal(measuredMetric([{ quota_share_pct: null }, {}], 'quota'), 'requests');
  assert.equal(measuredMetric([{ quota_share_pct: 0.4 }], 'quota'), 'quota');
  assert.equal(measuredMetric([{}], 'requests'), 'requests');
});

test('the token rate chart draws a calls view by billing tier', () => {
  const usage = { bar_count: 2, step_s: 60, since: '2026-12-18T00:00:00Z' };
  const rows = [
    { id: 1, billing_tier: 'free', requests: 10, bars: [[0, 100, 0, 0, 0], [1, 300, 0, 0, 0]] },
    { id: 2, billing_tier: 'paid', requests: 30, bars: [[0, 200, 0, 0, 0]] },
    { id: 3, billing_tier: 'local', requests: 0, bars: [[0, 50, 0, 0, 0]] },
  ];
  const slots = new Map(Object.entries(USAGE_BILLING_SLOTS));
  const bars = usageMetricBars(usage, rows, sessionBillingTier, slots, 'requests');
  assert.equal(bars.length, 2);
  const sumKey = (key) => bars.reduce((a, b) => a + (b.parts.find((p) => p.key === key)?.value || 0), 0);
  assert.ok(Math.abs(sumKey('free') - 10) < 1e-9);
  assert.ok(Math.abs(sumKey('paid') - 30) < 1e-9);
  assert.equal(sumKey('local'), 0, 'a tier without calls draws no layer');
  // The split drill-down offers the billing tier for this calls view.
  const controls = read('web/js/usage-controls.js');
  assert.match(controls, /'billing_tier', 'provider', 'account'/);
});

test('the billing band wires the calls figure, the call-share bar, and visible figure labels', () => {
  const panels = read('web/js/usage-panels.js');
  assert.match(panels, /co-bill-calls/);
  assert.match(panels, /r\.callShare/);
  assert.match(panels, /breakdown\.totalCalls > 0 \? r\.callShare/);
  // Each figure stack names what it measures via a tooltip reusing the metric catalog keys.
  assert.match(panels, /co-bill-calls', title: tr\('usage\.metric_requests'\)/);
  assert.match(panels, /co-bill-tok', title: tr\('usage\.metric_active'\)/);
  assert.match(panels, /co-bill-sess', title: tr\('usage\.metric_sessions'\)/);
  // Each figure stack also carries a short visible label next to its number (no tooltip-only
  // label: touch screens have no hover), inside the existing stacks, no extra grid column.
  assert.match(panels, /co-bill-numrow/);
  assert.match(panels, /co-bill-lbl', text: tr\('usage\.bill_lbl_calls'\)/);
  assert.match(panels, /co-bill-lbl', text: tr\('usage\.bill_lbl_tok'\)/);
  assert.match(panels, /co-bill-lbl', text: tr\('usage\.bill_lbl_sess'\)/);
  const css = read('web/css/usage-table.css');
  assert.match(css, /\.co-bill-figs/);
  assert.match(css, /\.co-bill-calls/);
  assert.match(css, /\.co-bill-numrow/);
  assert.match(css, /\.co-bill-lbl/);
  assert.match(css, /grid-template-columns: minmax\(0, 1fr\) auto auto/);
  // The short labels exist in both catalogs.
  assert.equal(translate('en', 'usage.bill_lbl_calls'), 'calls');
  assert.equal(translate('fr', 'usage.bill_lbl_calls'), 'appels');
  assert.equal(translate('en', 'usage.bill_lbl_tok'), 'tokens');
  assert.equal(translate('fr', 'usage.bill_lbl_tok'), 'jetons');
  assert.equal(translate('en', 'usage.bill_lbl_sess'), 'sess.');
  assert.equal(translate('fr', 'usage.bill_lbl_sess'), 'sess.');
});

test('the active tokens label reads tokens outside cache in both catalogs, tooltip included', () => {
  assert.equal(translate('en', 'usage.metric_active'), 'Tokens outside cache');
  assert.equal(translate('fr', 'usage.metric_active'), 'Hors cache');
  assert.equal(translate('en', 'usage.kpi_active_title'), 'Tokens outside cache (in + out)');
  assert.equal(translate('fr', 'usage.kpi_active_title'), 'Hors cache (in + out)');
  assert.equal(translate('en', 'usage.chart_title_active'), 'Outside-cache token pace');
  assert.equal(translate('fr', 'usage.chart_title_active'), 'Rythme de jetons hors cache');
  assert.match(translate('en', 'usage.kpi_req_active_tip'), /tokens outside cache/);
  assert.match(translate('fr', 'usage.kpi_req_active_tip'), /hors cache/);
  assert.match(translate('en', 'usage.billing_sub'), /model calls/);
  assert.match(translate('fr', 'usage.billing_sub'), /appels modèle/);
});

test('the requests KPI vocabulary aligns with the model calls metric name', () => {
  assert.equal(translate('en', 'usage.kpi_req_title'), 'Model calls · API equiv.');
  assert.equal(translate('fr', 'usage.kpi_req_title'), 'Appels modèle · Équiv. API');
  assert.match(translate('en', 'usage.kpi_req_sub', { sessions: '3 sessions', avg: '2.0' }), /calls\/sess\./);
  assert.match(translate('fr', 'usage.kpi_req_sub', { sessions: '3 sessions', avg: '2,0' }), /appel\/sess\./);
  assert.doesNotMatch(translate('en', 'usage.kpi_req_title'), /[Rr]equests/);
  assert.doesNotMatch(translate('fr', 'usage.kpi_req_title'), /[Rr]equêtes/);
  assert.doesNotMatch(translate('en', 'usage.kpi_req_sub', { sessions: 'x', avg: 'y' }), /req\/sess/);
  assert.doesNotMatch(translate('fr', 'usage.kpi_req_sub', { sessions: 'x', avg: 'y' }), /req\/sess/);
});
