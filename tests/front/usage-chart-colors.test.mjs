// Pure tests: which series of the Consumption chart get a color.
// COMMAND: node --test tests/front/usage-chart-colors.test.mjs

import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import { keysByMetric } from '../../web/js/usage-metric-pure.js';

test('the biggest first under the metric shown; what it does not measure gets no color', () => {
  const rows = [
    { provider: 'a', tokens: 10, quota_share_pct: 40 },
    { provider: 'b', tokens: 900, quota_share_pct: null },
    { provider: 'a', tokens: 5, quota_share_pct: 1 },
    { provider: 'c', tokens: 100, quota_share_pct: 50 },
    { provider: '', tokens: 5000, quota_share_pct: 90 },
  ];
  const of = (s) => s.provider;
  assert.deepEqual(keysByMetric(rows, of, 'raw'), ['b', 'c', 'a']);
  assert.deepEqual(keysByMetric(rows, of, 'quota'), ['c', 'a']);
  assert.deepEqual(keysByMetric(rows, of, 'sessions'), ['a', 'b', 'c']);
  assert.deepEqual(keysByMetric(null, of), []);
});

test('the areas take the color of their series: a stop without a rule is painted black', () => {
  const css = readFileSync(new URL('../../web/css/usage.css', import.meta.url), 'utf8');
  assert.match(css, /\.ch-stop\s*\{[^}]*stop-color:\s*var\(--cs\)/);
});
