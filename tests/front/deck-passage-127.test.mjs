// Pure unit tests (#127): commenting a selected passage in the single deck view — the
// offsets of a selection in the rendered text, the anchor sent with the remark, and the
// passages highlighted in a block card.
//
// COMMAND (from the repository root):
//   node --test tests/front/deck-passage-127.test.mjs

import test from 'node:test';
import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const T = await import(fileURLToPath(new URL('../../web/js/decks-pure.js', import.meta.url)));

test('selection offsets: from its first touched node to its last', () => {
  // "Hello " (0..6) + "brave " (6..12) + "world" (12..17); "lo brave wor" is selected
  const nodes = [
    { debut: 0, longueur: 6, touche: true, depart: 3, fin: null },
    { debut: 6, longueur: 6, touche: true, depart: null, fin: null },
    { debut: 12, longueur: 5, touche: true, depart: null, fin: 3 },
  ];
  assert.deepEqual(T.selectionOffsets(nodes), { debut: 3, fin: 15 });
  // inside a single node
  assert.deepEqual(T.selectionOffsets([{ debut: 6, longueur: 6, touche: true, depart: 1, fin: 4 }]), { debut: 7, fin: 10 });
  // untouched nodes are skipped
  assert.deepEqual(T.selectionOffsets([{ debut: 0, longueur: 6, touche: false }, { debut: 6, longueur: 6, touche: true, depart: 0, fin: 6 }]), { debut: 6, fin: 12 });
});

test('selection offsets: an empty or collapsed selection gives nothing', () => {
  assert.equal(T.selectionOffsets([]), null);
  assert.equal(T.selectionOffsets(null), null);
  assert.equal(T.selectionOffsets([{ debut: 4, longueur: 6, touche: true, depart: 2, fin: 2 }]), null);
});

test('the remark body carries the anchor of the selected passage', () => {
  const text = 'The deadline is three days. We could extend it to five.';
  const d = text.indexOf('three days');
  const a = T.anchorOf(text, d, d + 'three days'.length);
  const body = T.remarkBody('Too short.', a, { silent: true, auto_resume: true });
  assert.equal(body.body, 'Too short.');
  assert.equal(body.anchor.quote, 'three days');
  assert.ok(body.anchor.before.endsWith('deadline is '));
  assert.ok(body.anchor.after.startsWith('. We could'));
  assert.equal(body.silent, true);
  assert.equal(body.auto_resume, true);
  // a whole-block remark keeps no anchor
  assert.equal('anchor' in T.remarkBody('Global.', null), false);
});

test('passage marks: open anchored remarks found in the text, sorted', () => {
  const text = 'Alpha beta gamma. Delta epsilon zeta.';
  const remarks = [
    { id: 2, anchor: { quote: 'epsilon', before: 'Delta ', after: ' zeta' } },
    { id: 1, anchor: { quote: 'beta', before: 'Alpha ', after: ' gamma' } },
    { id: 3, anchor: null },
    { id: 4, anchor: { quote: 'gamma', before: '', after: '' }, resolved_at: '2026-12-09T10:00:00Z' },
    { id: 5, anchor: { quote: 'not in the text', before: '', after: '' } },
  ];
  const marks = T.passageMarks(text, remarks);
  assert.deepEqual(marks.map((m) => text.slice(m.debut, m.fin)), ['beta', 'epsilon']);
  assert.deepEqual(marks.map((m) => m.ids), [[1], [2]]);
});

test('passage marks: overlapping passages merge with their remarks', () => {
  const text = 'One two three four five.';
  const marks = T.passageMarks(text, [
    { id: 7, anchor: { quote: 'two three', before: 'One ', after: ' four' } },
    { id: 8, anchor: { quote: 'three four', before: 'two ', after: ' five' } },
    { id: 9, anchor: { quote: 'two three', before: 'One ', after: ' four' } },
  ]);
  assert.equal(marks.length, 1);
  assert.equal(text.slice(marks[0].debut, marks[0].fin), 'two three four');
  assert.deepEqual(marks[0].ids.sort(), [7, 8, 9]);
});

test('passage marks: spaces rendered differently still match', () => {
  const text = 'A  line\nbroken here.';
  const marks = T.passageMarks(text, [{ id: 1, anchor: { quote: 'line broken', before: 'A ', after: ' here' } }]);
  assert.equal(marks.length, 1);
  assert.equal(text.slice(marks[0].debut, marks[0].fin), 'line\nbroken');
});

test('node slice: the part of a text node a passage covers', () => {
  assert.deepEqual(T.nodeSlice(10, 5, 12, 20), { de: 2, a: 5 });
  assert.deepEqual(T.nodeSlice(10, 5, 0, 12), { de: 0, a: 2 });
  assert.deepEqual(T.nodeSlice(10, 5, 11, 13), { de: 1, a: 3 });
  assert.equal(T.nodeSlice(10, 5, 15, 20), null);
  assert.equal(T.nodeSlice(10, 5, 0, 10), null);
});
