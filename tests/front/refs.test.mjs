// Pure unit tests: clickable references to Agora objects (refs-pure.js).
// Neither DOM nor network.
//
// COMMAND (from the repository root):
//   node --test tests/front/refs.test.mjs

import test from 'node:test';
import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const R = await import(fileURLToPath(new URL('../../web/js/refs-pure.js', import.meta.url)));

const refs = (s) => R.splitRefs(s).filter((x) => x.ref).map((x) => [x.ref.kind, x.ref.id]);
const joined = (s) => R.splitRefs(s).map((x) => x.text).join('');

test('explicit syntax links each kind', () => {
  assert.deepEqual(refs('see [[thread:635]], [[msg:150705]], [[doc:12]] and [[card:150910]]'),
    [['thread', 635], ['msg', 150705], ['doc', 12], ['card', 150910]]);
});

test('explicit syntax: label, default text, case', () => {
  const [seg] = R.splitRefs('[[msg:5|the launch]]');
  assert.equal(seg.text, 'the launch');
  assert.equal(seg.ref.path, '/go/msg/5');
  assert.equal(R.splitRefs('[[MSG:7]]')[0].text, 'msg 7');
});

test('plain forms are linked', () => {
  assert.deepEqual(refs('msg 5913, message #12, fil 635, thread #9, Thread 400, doc #7'),
    [['msg', 5913], ['msg', 12], ['thread', 635], ['thread', 9], ['thread', 400], ['doc', 7]]);
  assert.equal(refs('fil 635')[0][0], 'thread');
});

test('lookalikes stay text', () => {
  for (const s of ['PR #77', 'agora#79', 'doc 7', 'msg 12abc', 'msgs 12', 'thread_id 5', 'x.msg 3',
    'https://h/thread 4', 'a/fil 3', 'msg', 'msg #', 'msg 5 min', 'msg 5min', 'thread 1/2', 'thread 4', 'message 2 of 3', 'error message 404', 'fil 3 on Monday', 'msg 50%', '[[msg:abc]]', '[[msg:0]]', 'msg 0', '[[bogus:3]]']) {
    assert.deepEqual(refs(s), [], s);
  }
});

test('text is preserved around references', () => {
  assert.equal(joined('a msg 5913, then fil 635.'), 'a msg 5913, then fil 635.');
  const segs = R.splitRefs('a msg 5913.');
  assert.equal(segs.length, 3);
  assert.equal(segs[2].text, '.');
  assert.deepEqual(R.splitRefs('nothing'), [{ text: 'nothing' }]);
  assert.deepEqual(R.splitRefs(''), [{ text: '' }]);
});

test('paths: threads direct, others resolved on click, card as message', () => {
  assert.equal(R.refPath('thread', 3), '/threads/3');
  assert.equal(R.refPath('msg', 3), '/go/msg/3');
  assert.equal(R.refPath('card', 3), '/go/msg/3');
  assert.equal(R.refPath('doc', 3), '/go/doc/3');
});

test('go paths parse; anything else is null', () => {
  assert.deepEqual(R.parseGoPath('/go/msg/150705'), { kind: 'msg', id: 150705 });
  assert.deepEqual(R.parseGoPath('/go/doc/4/'), { kind: 'doc', id: 4 });
  for (const p of ['/go', '/go/x/1', '/go/msg/', '/go/msg/a', '/threads/1', '', null]) {
    assert.equal(R.parseGoPath(p), null, String(p));
  }
});

test('resolution targets', () => {
  assert.equal(R.resolvedPath('msg', 9, 4), '/threads/4#m9');
  assert.equal(R.resolvedPath('doc', 9, 4), '/threads/4/doc/d9');
  assert.equal(R.resolvePath('msg', 9), '/api/v3/ui/messages/9/thread');
  assert.equal(R.resolvePath('doc', 9), '/api/v3/ui/documents/9');
});
