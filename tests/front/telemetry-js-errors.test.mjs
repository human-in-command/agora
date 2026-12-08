import assert from 'node:assert/strict';
import test from 'node:test';

import {
  JS_ERROR_MAX_MESSAGE_LEN,
  JS_ERROR_MAX_PER_MINUTE,
  JS_ERROR_WINDOW_MS,
  createFrontCollector,
  extractRejectionMessage,
  sanitizeErrorFilename,
  sanitizeErrorText,
} from '../../web/js/telemetry-pure.js';

test('sanitizeErrorText bounds length and redacts tokens and credentials', () => {
  const longMsg = 'x'.repeat(700);
  const clipped = sanitizeErrorText(longMsg);
  assert.equal(clipped.length, JS_ERROR_MAX_MESSAGE_LEN);

  const leaky = 'Failed fetch https://user:pass@example.com/api?token=secret123&foo=bar Bearer abc.def.ghi token=xyz987 api_key:k1234';
  const clean = sanitizeErrorText(leaky);
  assert.ok(!clean.includes('secret123'), `query token leaked: ${clean}`);
  assert.ok(!clean.includes('user:pass'), `url credentials leaked: ${clean}`);
  assert.ok(!clean.includes('abc.def.ghi'), `bearer token leaked: ${clean}`);
  assert.ok(!clean.includes('xyz987'), `token kv leaked: ${clean}`);
  assert.ok(!clean.includes('k1234'), `api_key leaked: ${clean}`);
  assert.ok(clean.includes('https://example.com/api'));
  assert.ok(clean.includes('Bearer [redacted]'));
});

test('sanitizeErrorFilename strips origin credentials, query strings, and hashes', () => {
  assert.equal(
    sanitizeErrorFilename('https://user:pass@agora.example/static/js/app.js?token=abc#L12'),
    '/static/js/app.js',
  );
  assert.equal(
    sanitizeErrorFilename('/static/js/thread.js?v=42'),
    '/static/js/thread.js',
  );
});

test('extractRejectionMessage handles Error, string, object, and nullish reasons', () => {
  assert.equal(
    extractRejectionMessage(new TypeError('Cannot read properties of null')),
    'TypeError: Cannot read properties of null',
  );
  assert.equal(extractRejectionMessage('boom token=secret'), 'boom token=[redacted]');
  assert.equal(extractRejectionMessage(null), 'Unhandled promise rejection');
});

test('createFrontCollector records, deduplicates, and rate-limits JS errors', () => {
  let clock = 1_700_000_000_000;
  const c = createFrontCollector({ nowMs: () => clock });

  // First js_error is captured with sanitized fields.
  const first = c.recordJSError({
    kind: 'js_error',
    message: 'ReferenceError: x is not defined at https://h/a?token=secret',
    filename: 'https://h/static/js/thread.js?v=9',
    lineno: 120,
    colno: 14,
    view: 'threads/5',
  });
  assert.ok(first);
  assert.equal(first.kind, 'js_error');
  assert.equal(first.genre, 'js_error');
  assert.equal(first.filename, '/static/js/thread.js');
  assert.equal(first.lineno, 120);
  assert.equal(first.colno, 14);
  assert.ok(!first.detail.includes('secret'));

  // Exact duplicate within 60s window is dropped.
  const dup = c.recordJSError({
    kind: 'js_error',
    message: 'ReferenceError: x is not defined at https://h/a?token=secret',
    filename: 'https://h/static/js/thread.js?v=9',
    lineno: 120,
    colno: 14,
    view: 'threads/5',
  });
  assert.equal(dup, null);

  // Fill up to JS_ERROR_MAX_PER_MINUTE (10 total in this 60s window).
  for (let i = 1; i < JS_ERROR_MAX_PER_MINUTE; i++) {
    const ev = c.recordJSError({
      kind: i % 2 === 0 ? 'js_error' : 'js_unhandled_rejection',
      message: `distinct error #${i}`,
      view: 'for-you',
    });
    assert.ok(ev, `expected error #${i} to be recorded`);
  }

  // 11th distinct error in the same minute is rate-limited.
  const limited = c.recordJSError({
    kind: 'js_error',
    message: 'distinct error #11',
    view: 'for-you',
  });
  assert.equal(limited, null);
  assert.equal(c.bilanLocal().jsErrorsTotal, JS_ERROR_MAX_PER_MINUTE);

  // Advancing past the 60s window resets the budget and deduplication cache.
  clock += JS_ERROR_WINDOW_MS + 1;
  const afterWindow = c.recordJSError({
    kind: 'js_error',
    message: 'ReferenceError: x is not defined at https://h/a?token=secret',
    filename: 'https://h/static/js/thread.js?v=9',
    lineno: 120,
    colno: 14,
    view: 'threads/5',
  });
  assert.ok(afterWindow);
  assert.equal(c.bilanLocal().jsErrorsTotal, JS_ERROR_MAX_PER_MINUTE + 1);

  const batch = c.prendreLotAEnvoyer(25);
  assert.equal(batch.length, JS_ERROR_MAX_PER_MINUTE + 1);

  c.reinitialiserLocal();
  assert.equal(c.bilanLocal().jsErrorsTotal, 0);
});
