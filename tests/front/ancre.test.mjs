// Pure unit tests: the deep link to a message of a thread — `/threads/<N>#m<id>` —
// reading the fragment, the address set on an attachment, and the page-by-page
// verdict of the anchor search (anchor-pure.js; the fragment ignored by
// cheminDuHash of paths-pure.js — neither DOM nor network).
//
// COMMAND (from the repository root):
//   node tests/front/ancre.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const dossier = '../../sentinel_agora/v2/static/js/';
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

console.log(`${n - echecs}/${n} essais OK`);
process.exit(echecs ? 1 : 0);
