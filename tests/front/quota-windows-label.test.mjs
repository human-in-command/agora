import test from 'node:test';
import assert from 'node:assert/strict';

import { formatMetricValue } from '../../web/js/usage-investigation-pure.js';

test('a quota share summed over several windows reads as windows', () => {
  assert.equal(formatMetricValue(240, 'quota', 'en'), '2.4 windows');
  assert.equal(formatMetricValue(240, 'quota', 'fr'), '2,4 fenêtres');
  assert.ok(formatMetricValue(100, 'quota', 'en').includes('100'));
  assert.equal(formatMetricValue(104, 'quota', 'en'), '1 window');
  assert.equal(formatMetricValue(104, 'quota', 'fr'), '1 fenêtre');
});
