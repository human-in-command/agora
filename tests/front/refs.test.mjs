// Pure unit tests: clickable references to Agora objects (refs-pure.js).
// Neither DOM nor network.
//
// COMMAND (from the repository root):
//   node --test tests/front/refs.test.mjs

import test from 'node:test';
import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const R = await import(fileURLToPath(new URL('../../web/js/refs-pure.js', import.meta.url)));
const I = await import(fileURLToPath(new URL('../../web/js/i18n-pure.js', import.meta.url)));

const NOW = new Date(2026, 11, 8, 21, 30, 0);
const SAME_DAY = new Date(2026, 11, 8, 14, 5, 0).toISOString();
const OTHER_DAY = new Date(2026, 11, 5, 9, 7, 0).toISOString();

const RAW_REFS = {
  threads: {
    400: { title: 'Thread 400 subject' },
    635: { title: 'Agora links: titles and full thread-scoped addresses' },
    9: { title: 'Short thread' },
  },
  messages: {
    12: { thread_id: 635, thread_title: 'Agora links: titles and full thread-scoped addresses', author: 'agora-claude', created_at: SAME_DAY },
    5913: { thread_id: 635, thread_title: 'Agora links: titles and full thread-scoped addresses', author: 'operator', created_at: OTHER_DAY },
    150705: { thread_id: 635, thread_title: 'Agora links: titles and full thread-scoped addresses', author: 'agora-claude', created_at: SAME_DAY },
    150910: { thread_id: 635, thread_title: 'Agora links: titles and full thread-scoped addresses', author: 'agora-gemini', created_at: SAME_DAY },
  },
  documents: {
    7: { thread_id: 635, thread_title: 'Agora links: titles and full thread-scoped addresses', title: 'Architecture v2' },
    12: { thread_id: 635, thread_title: 'Agora links: titles and full thread-scoped addresses', title: 'Link specification' },
  },
  decks: {
    1729: { thread_id: 635, thread_title: 'Agora links: titles and full thread-scoped addresses', title: 'Unified spec' },
    '635/1729': { thread_id: 635, thread_title: 'Agora links: titles and full thread-scoped addresses', title: 'Unified spec' },
    '400/1729': { thread_id: 400, thread_title: 'Thread 400 subject', title: 'Unified spec' },
  },
};

function checkedStore(texts = []) {
  const s = R.createRefsStore();
  R.mergeRefs(s, RAW_REFS, texts);
  return s;
}

const refs = (s, store = RAW_REFS) => R.splitRefs(s, store, NOW).filter((x) => x.ref).map((x) => [x.ref.kind, x.ref.id, x.ref.path]);

test('explicit full-address syntax resolves with type-prefixed FR labels and direct paths', () => {
  I.setAppLanguage('fr');
  const segs = R.splitRefs('see [[thread:635]], [[msg:635/150705]], [[doc:635/12]] and [[card:635/150910]]', RAW_REFS, NOW);
  const linked = segs.filter((x) => x.ref);
  assert.equal(linked.length, 4);

  assert.equal(linked[0].text, 'fil « Agora links: titles and full thread-scoped addresses »');
  assert.equal(linked[0].ref.path, '/threads/635');
  assert.equal(linked[0].ref.title, 'fil « Agora links: titles and full thread-scoped addresses »');

  assert.equal(linked[1].text, 'message de agora-claude, 14:05 dans « Agora links: titles and full thread-sco… »');
  assert.equal(linked[1].ref.path, '/threads/635#m150705');
  assert.equal(linked[1].ref.title, 'message de agora-claude, 14:05 dans « Agora links: titles and full thread-scoped addresses »');

  assert.equal(linked[2].text, 'document « Link specification » dans « Agora links: titles and full thread… »');
  assert.equal(linked[2].ref.path, '/threads/635/doc/d12');
  assert.equal(linked[2].ref.title, 'document « Link specification » dans « Agora links: titles and full thread-scoped addresses »');

  assert.equal(linked[3].text, 'carte de agora-gemini dans « Agora links: titles and full thread-sco… »');
  assert.equal(linked[3].ref.path, '/threads/635#m150910');
  assert.equal(linked[3].ref.title, 'carte de agora-gemini dans « Agora links: titles and full thread-scoped addresses »');
});

test('type-prefixed labels localize cleanly in EN', () => {
  I.setAppLanguage('en');
  try {
    const segs = R.splitRefs('see [[thread:635]], [[msg:635/150705]], [[doc:635/12]] and [[card:635/150910]]', RAW_REFS, NOW);
    const linked = segs.filter((x) => x.ref);
    assert.equal(linked.length, 4);
    assert.equal(linked[0].text, 'thread “Agora links: titles and full thread-scoped addresses”');
    assert.equal(linked[1].text, 'message from agora-claude at 14:05 in “Agora links: titles and full thread-sco…”');
    assert.equal(linked[2].text, 'document “Link specification” in “Agora links: titles and full thread…”');
    assert.equal(linked[3].text, 'card from agora-gemini in “Agora links: titles and full thread-sco…”');
  } finally {
    I.setAppLanguage('fr');
  }
});

test('unified decks resolve with /doc/t<id> across origin and attached threads', () => {
  I.setAppLanguage('fr');
  const [origin] = R.splitRefs('[[doc:635/1729]]', RAW_REFS, NOW);
  assert.equal(origin.text, 'document « Unified spec » dans « Agora links: titles and full thread… »');
  assert.equal(origin.ref.path, '/threads/635/doc/t1729');

  const [attached] = R.splitRefs('[[doc:400/1729]]', RAW_REFS, NOW);
  assert.equal(attached.text, 'document « Unified spec » dans « Thread 400 subject »');
  assert.equal(attached.ref.path, '/threads/400/doc/t1729');

  // Unattached thread 9 -> mismatch stays plain text.
  const mismatch = R.splitRefs('see [[doc:9/1729]] here', RAW_REFS, NOW);
  assert.deepEqual(mismatch, [{ text: 'see [[doc:9/1729]] here' }]);
});

test('explicit syntax: custom label, legacy bare form, case-insensitive', () => {
  I.setAppLanguage('fr');
  const [seg] = R.splitRefs('[[msg:635/150705|the launch]]', RAW_REFS, NOW);
  assert.equal(seg.text, 'the launch');
  assert.equal(seg.ref.path, '/threads/635#m150705');
  assert.equal(seg.ref.title, 'message de agora-claude, 14:05 dans « Agora links: titles and full thread-scoped addresses »');

  // Legacy bare explicit form still resolves for history.
  const [legacy] = R.splitRefs('[[MSG:150705]]', RAW_REFS, NOW);
  assert.equal(legacy.text, 'message de agora-claude, 14:05 dans « Agora links: titles and full thread-sco… »');
  assert.equal(legacy.ref.path, '/threads/635#m150705');
});

test('thread mismatch or server-checked missing references stay plain text', () => {
  // Thread 400 exists, message 150705 exists in thread 635 -> mismatch stays plain text.
  const mismatchMsg = R.splitRefs('see [[msg:400/150705]] here', RAW_REFS, NOW);
  assert.deepEqual(mismatchMsg, [{ text: 'see [[msg:400/150705]] here' }]);

  const mismatchDoc = R.splitRefs('see [[doc:400/12]] here', RAW_REFS, NOW);
  assert.deepEqual(mismatchDoc, [{ text: 'see [[doc:400/12]] here' }]);

  // Checked by the server and not returned (unknown or invisible) -> plain text even with custom label.
  const line1 = 'see [[msg:635/999|secret]]';
  const line2 = 'see [[thread:999]] and msg 999';
  const store = checkedStore([line1, line2]);
  assert.deepEqual(R.splitRefs(line1, store, NOW), [{ text: line1 }]);
  assert.deepEqual(R.splitRefs(line2, store, NOW), [{ text: line2 }]);
});

test('unchecked references fall back to clickable titleless links (unenriched screens)', () => {
  // Without a store or on an unenriched screen (never passed to mergeRefs checkedTexts),
  // well-formed references stay clickable links without title, verified on click via /go/.
  const segs = R.splitRefs('see [[thread:635]], [[msg:635/150705]], [[msg:635/150705|launch]] and msg 5913');
  const linked = segs.filter((x) => x.ref);
  assert.equal(linked.length, 4);
  assert.deepEqual(linked.map((x) => [x.text, x.ref.path]), [
    ['thread 635', '/threads/635'],
    ['msg 635/150705', '/go/msg/150705'],
    ['launch', '/go/msg/150705'],
    ['msg 5913', '/go/msg/5913'],
  ]);
});

test('plain forms are resolved with the same labels', () => {
  assert.deepEqual(refs('msg 5913, message #12, fil 635, thread #9, Thread 400, doc #7'), [
    ['msg', 5913, '/threads/635#m5913'],
    ['msg', 12, '/threads/635#m12'],
    ['thread', 635, '/threads/635'],
    ['thread', 9, '/threads/9'],
    ['thread', 400, '/threads/400'],
    ['doc', 7, '/threads/635/doc/d7'],
  ]);

  // Message from another day includes DD/MM HH:MM.
  const [otherDay] = R.splitRefs('msg 5913', RAW_REFS, NOW);
  assert.equal(otherDay.text, 'message de operator, 05/12 09:07 dans « Agora links: titles and full thread-sco… »');
});

test('lookalikes and malformed refs stay plain text', () => {
  for (const s of ['PR #77', 'agora#79', 'doc 7', 'msg 12abc', 'msgs 12', 'thread_id 5', 'x.msg 3',
    'https://h/thread 400', 'a/fil 635', 'msg', 'msg #', 'msg 5 min', 'msg 5min', 'thread 1/2',
    'thread 4', 'message 2 of 3', 'error message 404', 'fil 635 on Monday', 'msg 50%',
    '[[thread:635/1]]', '[[msg:abc]]', '[[msg:0]]', '[[msg:635/0]]', 'msg 0', '[[bogus:635]]']) {
    assert.deepEqual(refs(s), [], s);
  }
});

test('text is preserved around references', () => {
  const text = 'a msg 5913, then fil 999.';
  const store = checkedStore([text]);
  const segs = R.splitRefs(text, store, NOW);
  assert.equal(segs.length, 3);
  assert.equal(segs[0].text, 'a ');
  assert.equal(segs[1].ref.id, 5913);
  assert.equal(segs[2].text, ', then fil 999.');
  assert.deepEqual(R.splitRefs('nothing', store, NOW), [{ text: 'nothing' }]);
  assert.deepEqual(R.splitRefs('', store, NOW), [{ text: '' }]);
});

test('createRefsStore and mergeRefs merge incrementally and override missing once resolved', () => {
  const store = R.createRefsStore();
  R.mergeRefs(store, null, ['[[thread:635]]']);
  assert.deepEqual(R.splitRefs('[[thread:635]]', store, NOW), [{ text: '[[thread:635]]' }]);
  R.mergeRefs(store, { threads: { '635': { title: 'A' } } });
  R.mergeRefs(store, { messages: { '12': { thread_id: 635, thread_title: 'A', author: 'bot', created_at: SAME_DAY } } });
  R.mergeRefs(store, { decks: { '635/1729': { thread_id: 635, thread_title: 'A', title: 'Deck' } } });
  assert.equal(R.splitRefs('[[thread:635]]', store, NOW)[0].text, 'fil « A »');
  assert.equal(R.splitRefs('[[msg:635/12]]', store, NOW)[0].text, 'message de bot, 14:05 dans « A »');
  assert.equal(R.splitRefs('[[doc:635/1729]]', store, NOW)[0].text, 'document « Deck » dans « A »');
  assert.equal(R.splitRefs('[[doc:635/1729]]', store, NOW)[0].ref.path, '/threads/635/doc/t1729');
});

test('renderRefText expands resolved references to readable plain text for aria-label and tooltips', () => {
  I.setAppLanguage('fr');
  assert.equal(
    R.renderRefText('Valider [[doc:400/1729]] ?', RAW_REFS, NOW),
    'Valider document « Unified spec » dans « Thread 400 subject » ?',
  );
  assert.equal(
    R.formatRefLabel('msg', { id: 1, threadTitle: 'Fil', time: '21:54' }),
    'message (21:54) dans « Fil »',
  );
  assert.equal(
    R.formatRefLabel('msg', { id: 1, time: '21:54' }),
    'message (21:54)',
  );
  I.setAppLanguage('en');
  try {
    assert.equal(
      R.formatRefLabel('msg', { id: 1, threadTitle: 'Thread', time: '21:54' }),
      'message (21:54) in “Thread”',
    );
  } finally {
    I.setAppLanguage('fr');
  }
});

test('paths and go paths remain intact', () => {
  assert.equal(R.refPath('thread', 3), '/threads/3');
  assert.equal(R.refPath('msg', 3, 10), '/threads/10#m3');
  assert.equal(R.refPath('doc', 3, 10), '/threads/10/doc/t3');
  assert.equal(R.refPath('msg', 3), '/go/msg/3');
  assert.equal(R.refPath('card', 3), '/go/msg/3');
  assert.equal(R.refPath('doc', 3), '/go/doc/3');

  assert.deepEqual(R.parseGoPath('/go/msg/150705'), { kind: 'msg', id: 150705 });
  assert.deepEqual(R.parseGoPath('/go/doc/4/'), { kind: 'doc', id: 4 });
  for (const p of ['/go', '/go/x/1', '/go/msg/', '/go/msg/a', '/threads/1', '', null]) {
    assert.equal(R.parseGoPath(p), null, String(p));
  }
  assert.equal(R.resolvedPath('msg', 9, 4), '/threads/4#m9');
  assert.equal(R.resolvedPath('doc', 9, 4), '/threads/4/doc/t9');
  assert.equal(R.resolvedPath('deck', 9, 4), '/threads/4/doc/t9');
  assert.equal(R.resolvedPath('legacy_doc', 9, 4), '/threads/4/doc/d9');
  assert.equal(R.resolvePath('msg', 9), '/api/v3/ui/messages/9/thread');
  assert.equal(R.resolvePath('doc', 9), '/api/v3/ui/decks/9/thread');
});
