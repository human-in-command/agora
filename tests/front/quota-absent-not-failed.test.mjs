import test from 'node:test';
import assert from 'node:assert/strict';

import { machineReadFailed } from '../../web/js/machines-pure.js';
import { QUOTA_ABSENT_CODES, isNoRecentRateLimit } from '../../web/js/plan-metering.js';

test('an account with no quota to read is not reported as failed', () => {
  for (const code of ['no_endpoint', 'no_recent_rate_limit', 'unmeasured']) {
    assert.equal(machineReadFailed({ error: 'no quota', error_code: code }), false, code);
  }
  assert.equal(machineReadFailed({}), false);
});


test('a real read failure is still reported', () => {
  assert.equal(machineReadFailed({ error_code: 'read_failed' }), true);
  assert.equal(machineReadFailed({ error_code: 'auth_failed' }), true);
  assert.equal(machineReadFailed({ error: 'unreadable' }), true);
});
