// A tool that reports no model-call counter reads "not measured", never zero (#1104).
// The server marks its sessions `requests_measure: 'not_reported'`; no total, average,
// share or fallback metric of the Usage screen counts them as zero calls.
// COMMAND (from repository root):
//   node --test tests/front/usage-calls-not-measured-1104.test.mjs
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { callsReported, summarizeCalls } from '../../web/js/usage-calls-pure.js';
import { computeBillingTierBreakdown } from '../../web/js/usage-billing-pure.js';
import { computeInvestigationKpis, computeTierComparison, rowMetricValue } from '../../web/js/usage-investigation-pure.js';
import { measuredMetric } from '../../web/js/usage-metric-pure.js';
import { translate } from '../../web/js/i18n-pure.js';

const NR = 'not_reported';
const row = (o) => ({ billing_tier: 'free', input: 10, output: 5, tokens: 20, requests: 0, ...o });

test('only the server declaration marks calls as not reported', () => {
  assert.equal(callsReported({ requests: 0 }), true);
  assert.equal(callsReported({ requests: 0, requests_measure: 'measured' }), true);
  assert.equal(callsReported({ requests: 0, requests_measure: NR }), false);
  assert.equal(callsReported(null), false);
});

test('totals and averages count the reporting sessions only', () => {
  const rows = [row({ requests: 4 }), row({ requests: 8 }), row({ requests: 0, requests_measure: NR })];
  assert.deepEqual(summarizeCalls(rows), { calls: 12, reportedRows: 2, unreportedRows: 1, measured: true });
  const rc = computeInvestigationKpis(rows).requestsAndCost;
  assert.equal(rc.requests, 12);
  assert.equal(rc.callSessions, 2);
  assert.equal(rc.avgReqPerSession, 6, 'the unreported session does not dilute the average');
  assert.equal(rc.sessions, 3);
});

test('a slice without any reporting session is not measured', () => {
  const rc = computeInvestigationKpis([row({ requests_measure: NR })]).requestsAndCost;
  assert.equal(rc.callSessions, 0);
  assert.equal(rc.avgReqPerSession, 0);
});

test('the billing breakdown never shares calls with a tier that reports none', () => {
  const out = computeBillingTierBreakdown([
    row({ billing_tier: 'free', requests: 0, requests_measure: NR }),
    row({ billing_tier: 'paid', requests: 10 }),
  ]);
  const by = new Map(out.rows.map((r) => [r.key, r]));
  assert.equal(by.get('free').callsMeasured, false);
  assert.equal(by.get('paid').callsMeasured, true);
  assert.equal(by.get('paid').callShare, 1);
  assert.equal(out.callsLead, false, 'the band bar falls back to tokens: free is not a tier without calls');
  const all = computeBillingTierBreakdown([row({ requests: 3 }), row({ billing_tier: 'paid', requests: 1 })]);
  assert.equal(all.callsLead, true);
});

test('the model-call metric counts an unreported session as nothing to rank', () => {
  assert.equal(rowMetricValue(row({ requests: 9, requests_measure: NR }), 'requests'), 0);
  const tiers = computeTierComparison([
    row({ launch_level: 'advanced', requests: 0, requests_measure: NR }),
  ], 'requests');
  assert.equal(tiers.every((t) => t.callsUnmeasured), true);
  const mixed = computeTierComparison([row({ requests: 6 }), row({ requests: 0, requests_measure: NR })], 'requests');
  assert.equal(mixed[0].callsUnmeasured, false);
  assert.equal(mixed[0].avgPerSession, 6);
});

test('without quota reading the screen shows calls only when a tool reports them', () => {
  assert.equal(measuredMetric([row({ requests: 2 })], 'quota'), 'requests');
  assert.equal(measuredMetric([row({ requests_measure: NR })], 'quota'), 'active');
  assert.equal(measuredMetric([row({ requests_measure: NR }), row({ requests: 1 })], 'quota'), 'requests');
});

test('the label exists in both catalogs and the screen reads the declaration, not a tool name', () => {
  assert.equal(translate('en', 'usage.calls_not_measured'), 'not measured');
  assert.equal(translate('fr', 'usage.calls_not_measured'), 'non mesuré');
  for (const f of ['usage-calls-pure.js', 'usage-billing-pure.js', 'usage-panels.js', 'usage.js']) {
    const src = readFileSync(new URL(`../../web/js/${f}`, import.meta.url), 'utf8');
    assert.doesNotMatch(src, /['"](google|cursor|gemini)['"]/i, f);
  }
});
