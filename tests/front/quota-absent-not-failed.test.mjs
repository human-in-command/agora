import test from 'node:test';
import assert from 'node:assert/strict';

import { machineReadFailed } from '../../web/js/machines-pure.js';
import { QUOTA_ABSENT_CODES, isNoRecentRateLimit, quotaAbsentCode } from '../../web/js/plan-metering.js';

test('an account with no quota to read is not reported as failed', () => {
  for (const code of ['no_endpoint', 'no_recent_rate_limit', 'unmeasured']) {
    assert.equal(machineReadFailed({ error: 'no quota', error_code: code }), false, code);
  }
  assert.equal(machineReadFailed({}), false);
});

test('one shared "absent, not failed" set, no third list (#518)', () => {
  assert.deepEqual([...QUOTA_ABSENT_CODES].sort(), ['no_endpoint', 'no_recent_rate_limit', 'unmeasured']);
  for (const code of ['no_endpoint', 'no_recent_rate_limit', 'unmeasured', ' NO_RECENT_RATE_LIMIT ']) {
    assert.equal(quotaAbsentCode(code), true, code);
  }
  for (const code of ['read_failed', 'auth_failed', 'rate_limited', null, '']) {
    assert.equal(quotaAbsentCode(code), false, String(code));
  }
  assert.equal(isNoRecentRateLimit('no_recent_rate_limit'), true);
  assert.equal(isNoRecentRateLimit(' NO_recent_RATE_limit '), true);
  assert.equal(isNoRecentRateLimit('unmeasured'), false);
  assert.equal(isNoRecentRateLimit(null), false);
});

test('a real read failure is still reported', () => {
  assert.equal(machineReadFailed({ error_code: 'read_failed' }), true);
  assert.equal(machineReadFailed({ error_code: 'auth_failed' }), true);
  assert.equal(machineReadFailed({ error: 'unreadable' }), true);
});
