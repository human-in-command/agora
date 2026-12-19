// The short periods of the Usage screen (#961).
import test from 'node:test';
import assert from 'node:assert/strict';
import { USAGE_PRESETS, buildUsageApiQuery } from '../../web/js/usage-investigation-pure.js';
import { measuredMetric } from '../../web/js/usage-metric-pure.js';

test('the last 15 minutes, hour and 5 hours come before the day', () => {
  assert.deepEqual(USAGE_PRESETS.slice(0, 4), ['15m', '1h', '5h', '24h']);
  for (const w of ['15m', '1h', '5h']) assert.equal(buildUsageApiQuery({ preset: w }), `/api/v3/ui/usage?window=${w}`);
});

test('a period without any quota reading shows the model calls, not zeros', () => {
  assert.equal(measuredMetric([{ quota_share_pct: null }, {}], 'quota'), 'requests');
  assert.equal(measuredMetric([{ quota_share_pct: null }, { quota_share_pct: 0.4 }], 'quota'), 'quota');
  assert.equal(measuredMetric([{ quota_share_pct: 0 }], 'quota'), 'quota');
  assert.equal(measuredMetric([], 'quota'), 'quota');
  assert.equal(measuredMetric([{}], 'requests'), 'requests');
});
