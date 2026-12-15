// Pure unit tests: the deep link to a message of a thread — `/threads/<N>#m<id>` —
// reading the fragment, the address set on an attachment, and the page-by-page
// verdict of the anchor search (anchor-pure.js; the fragment ignored by
// cheminDuHash of paths-pure.js — neither DOM nor network).
//
// COMMAND (from the repository root):
//   node tests/front/ancre.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const dossier = '../../web/js/';
let A; let C;
try {
  A = await import(fileURLToPath(new URL(dossier + 'anchor-pure.js', import.meta.url)));
  C = await import(fileURLToPath(new URL(dossier + 'paths-pure.js', import.meta.url)));
} catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

cas('le fragment #m<id> rend l\u2019id du message ; tout autre fragment, null', () => {
  assert.equal(A.anchorFromHash('#m4567'), 4567);
  assert.equal(A.anchorFromHash('#m1'), 1);
  assert.equal(A.anchorFromHash('#m0'), 0);
  for (const h of [null, '', undefined, '#', '#invitation=abc', '#invitation', '#threads/118',
    '#mx', '#m4567x', '#m-4', '#M4567', '#m4567 ']) {
    assert.equal(A.anchorFromHash(h), null, JSON.stringify(h));
  }
});

cas('l\u2019ancre n\u2019est pas un ancien chemin : cheminDuHash l\u2019ignore', () => {
  assert.equal(C.pathFromHash('#m4567'), null);
  assert.equal(C.pathFromHash('#threads/118'), '/threads/118');
  assert.equal(C.pathFromHash('#invitation=abc'), null);
});

// The search (etapeAncre) reads pages as the route returns them under `before`:
// items from oldest to newest, has_more following.
const page = (ids, hasMore = true) => ({ items: ids.map((id) => ({ id })), has_more: hasMore });

cas('l\u2019ancre dans la page : trouvé, le message porté', () => {
  const p = page([100, 110, 120]);
  const e = A.anchorStep(p, 110, 1);
  assert.equal(e.verdict, 'trouve');
  assert.equal(e.message.id, 110);
});

cas('l\u2019ancre recouverte mais absente : fin (id inexistant)', () => {
  assert.equal(A.anchorStep(page([100, 110, 120]), 105, 1).verdict, 'fin');
  assert.equal(A.anchorStep(page([100, 110, 120]), 119, 1).verdict, 'fin');
});

cas('l\u2019ancre plus récente que le fil : fin', () => {
  assert.equal(A.anchorStep(page([100, 110, 120]), 300, 1).verdict, 'fin');
});

cas('l\u2019ancre plus vieille que la page : plus, cursor au plus vieil id', () => {
  const e = A.anchorStep(page([200, 210, 220]), 150, 1);
  assert.equal(e.verdict, 'plus');
  assert.equal(e.cursor, 200);
});

cas('fin de fil (has_more faux) : fin, même ancre plus vieille', () => {
  assert.equal(A.anchorStep(page([200, 210, 220], false), 150, 1).verdict, 'fin');
});

cas('page vide : fin', () => {
  assert.equal(A.anchorStep(page([]), 150, 1).verdict, 'fin');
  assert.equal(A.anchorStep(null, 150, 1).verdict, 'fin');
});

cas('la garde de pages s\u2019arrête : fin à PAGES_MAX pages lues', () => {
  assert.equal(A.anchorStep(page([500]), 150, A.PAGES_MAX - 1).verdict, 'plus');
  assert.equal(A.anchorStep(page([500]), 150, A.PAGES_MAX).verdict, 'fin');
});

cas('les ids en désordre n\u2019abusent pas le verdict (min/max recalculés)', () => {
  const p = { items: [{ id: 220 }, { id: 200 }, { id: 210 }], has_more: true };
  const e = A.anchorStep(p, 150, 1);
  assert.equal(e.verdict, 'plus');
  assert.equal(e.cursor, 200);
  assert.equal(A.anchorStep(p, 205, 1).verdict, 'fin');
});

cas('sameThreadAnchorAction: scroll if in DOM, load_earlier if older and hasMore, missing otherwise', () => {
  assert.equal(A.sameThreadAnchorAction({ inDom: true, anchor: 110, oldestLoadedId: 150, hasMore: true }), 'scroll');
  assert.equal(A.sameThreadAnchorAction({ inDom: false, anchor: 110, oldestLoadedId: 150, hasMore: true }), 'load_earlier');
  assert.equal(A.sameThreadAnchorAction({ inDom: false, anchor: 110, oldestLoadedId: 150, hasMore: false }), 'missing');
  assert.equal(A.sameThreadAnchorAction({ inDom: false, anchor: 160, oldestLoadedId: 150, hasMore: true }), 'missing');
  assert.equal(A.sameThreadAnchorAction({ inDom: false, anchor: 110, oldestLoadedId: 0, hasMore: true }), 'missing');
});

cas('isSameThreadPath: only the open thread itself, without a fragment', () => {
  assert.equal(A.isSameThreadPath('/threads/42', '/threads/42'), true);
  assert.equal(A.isSameThreadPath('/threads/42#m5', '/threads/42'), false);
  assert.equal(A.isSameThreadPath('/threads/42', '/threads/42#m5'), false);
  assert.equal(A.isSameThreadPath('/threads/42', '/threads/43'), false);
  assert.equal(A.isSameThreadPath('/threads/42/doc/t1', '/threads/42/doc/t1'), false);
  assert.equal(A.isSameThreadPath('/threads/42', '/threads/42/doc/t1'), false);
  assert.equal(A.isSameThreadPath('/', '/'), false);
  assert.equal(A.isSameThreadPath('/threads/42', null), false);
});

cas('shouldRenavigateSamePath: true only for same path with a #m<id> fragment', () => {
  assert.equal(A.shouldRenavigateSamePath('/threads/42#m110', '/threads/42#m110'), true);
  assert.equal(A.shouldRenavigateSamePath('/threads/42', '/threads/42'), false);
  assert.equal(A.shouldRenavigateSamePath('/threads/42#other', '/threads/42#other'), false);
  assert.equal(A.shouldRenavigateSamePath('/threads/42#m1', '/threads/42#m2'), false);
});

cas('oldestThreadMessageId: minimum id for the given thread', () => {
  const msgs = [
    { id: 300, thread_id: 42 },
    { id: 100, thread_id: 99 },
    { id: 210, thread_id: 42 },
    { id: 250, thread_id: 42 },
  ];
  assert.equal(A.oldestThreadMessageId(msgs, 42), 210);
  assert.equal(A.oldestThreadMessageId(msgs, 999), 0);
  assert.equal(A.oldestThreadMessageId([], 42), 0);
});

console.log(`${n - echecs}/${n} essais OK`);
process.exit(echecs ? 1 : 0);
