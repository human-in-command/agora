// Pure unit tests: reconnectPaintKey — the cut-off tool card is redrawn only on a real change.
import test from 'node:test';
import assert from 'node:assert/strict';

const { reconnectPaintKey } = await import(new URL('../../web/js/for-you-pure.js', import.meta.url));

test('the same flow reread gives the same key', () => {
  const a = { id: 'r1', step: 'link', url: 'https://x.test/a', awaiting_code: true };
  assert.equal(reconnectPaintKey(a, false, null), reconnectPaintKey({ ...a }, false, null));
});

test('a step, a sending state or an error changes the key', () => {
  const a = { id: 'r1', step: 'link', awaiting_code: true };
  const base = reconnectPaintKey(a, false, null);
  assert.notEqual(base, reconnectPaintKey({ ...a, step: 'verification' }, false, null));
  assert.notEqual(base, reconnectPaintKey(a, true, null));
  assert.notEqual(base, reconnectPaintKey(a, false, { status: 500 }));
  assert.notEqual(base, reconnectPaintKey(null, false, null));
});
