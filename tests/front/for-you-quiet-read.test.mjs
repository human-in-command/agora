// New-question notifications of "For you": a quiet read (first read, or the first one after a
// Work / Personal filter change) marks questions seen without notifying (agora#111).
// COMMAND: node --test tests/front/for-you-quiet-read.test.mjs
import test from 'node:test';
import assert from 'node:assert/strict';
import { newQuestionsToNotify } from '../../web/js/for-you-pure.js';

const q = (id) => ({ request_id: id });

test('newQuestionsToNotify: only never-seen questions, none on a quiet read', () => {
  const seen = new Set();
  assert.deepEqual(newQuestionsToNotify([q(1), q(2)], seen, true), [], 'first read: quiet');
  assert.deepEqual([...seen], [1, 2]);
  assert.deepEqual(newQuestionsToNotify([q(1), q(2), q(3)], seen, false).map((x) => x.request_id), [3]);
  // A filter change brings the other context's questions at once: the quiet read marks them.
  assert.deepEqual(newQuestionsToNotify([q(1), q(4), q(5)], seen, true), []);
  assert.deepEqual(newQuestionsToNotify([q(4), q(5), q(6)], seen, false).map((x) => x.request_id), [6]);
  assert.deepEqual(newQuestionsToNotify(null, seen, false), []);
});
