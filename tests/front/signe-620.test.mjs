// Pure unit tests: the sign of a document says what remains — "à trancher · N",
// "tranché", "à lire" — according to `nature` and `a_voir`; without `a_voir` (older
// server), the former sign. The thread card, the Documents view and the document
// screen all go through `signeDocument`.
//
// COMMAND (from the repository root):
//   node tests/front/signe-620.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const js = (f) => fileURLToPath(new URL(`../../sentinel_agora/v2/static/js/${f}`, import.meta.url));
let D; let T; let P;
try {
  D = await import(js('documents-pure.js'));
  T = await import(js('all-documents-pure.js'));
  P = await import(js('decks-pure.js'));
} catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

cas('à trancher : le reste à voir après le point médian', () => {
  assert.deepEqual(D.documentSign('decide', 3),
    { libelle: 'à trancher · 3', classe: 'trancher', aide: 'assemblage à trancher, 3 blocs à voir' });
  assert.equal(D.documentSign('decide', 1).aide, 'assemblage à trancher, 1 bloc à voir');
});

cas('plus rien à voir : « tranché », sa classe à lui', () => {
  assert.deepEqual(D.documentSign('decide', 0),
    { libelle: 'tranché', classe: 'tranche', aide: 'assemblage tranché, plus rien à voir' });
});

cas('sans a_voir (serveur d’avant) ou valeur douteuse : « à trancher » comme aujourd’hui', () => {
  for (const x of [undefined, null, '', '2', -1, 1.5, NaN]) {
    assert.deepEqual(D.documentSign('decide', x),
      { libelle: 'à trancher', classe: 'trancher', aide: 'assemblage à trancher, bloc par bloc' }, String(x));
  }
});

cas('à lire : « à lire », même avec a_voir', () => {
  for (const x of [undefined, 0, 4]) {
    assert.deepEqual(D.documentSign('read', x), { libelle: 'à lire', classe: 'lire', aide: 'document à lire' });
  }
});

const RIEN = { added: 0, modified: 0, remarks: 0, replies: 0 };

cas('à lire, ouvert et rien de neuf depuis : « lu »', () => {
  assert.deepEqual(D.documentSign('read', 0, { seen_at: '2026-10-10T09:55:42Z', news: RIEN }),
    { libelle: 'lu', classe: 'lu', aide: 'document lu, rien de neuf depuis' });
  assert.equal(D.documentSign('read', 0, { seen_at: '2026-10-10T09:55:42Z' }).libelle, 'lu');
});

cas('à lire, jamais ouvert, du neuf depuis, ou inconnu : « à lire »', () => {
  for (const vu of [undefined, null, {}, { seen_at: null, news: RIEN },
    { seen_at: '2026-10-10T09:55:42Z', news: { ...RIEN, added: 1 } }]) {
    assert.equal(D.documentSign('read', 0, vu).libelle, 'à lire', JSON.stringify(vu));
  }
});

cas('« lu » ne vaut que pour un document à lire', () => {
  assert.equal(D.documentSign('decide', 2, { seen_at: '2026-10-10T09:55:42Z', news: RIEN }).libelle, 'à trancher · 2');
});

cas('carte du fil : une ligne vue sans nouveauté est « lue »', () => {
  const l = { cle: 't141', titre: 't', genre: 'travail', nature: 'read', to_review: 0 };
  assert.equal(D.sign(l), 'à lire');
  assert.equal(D.sign({ ...l, seen_at: '2026-10-10T09:55:42Z' }), 'lu');
  assert.equal(D.signClass({ ...l, seen_at: '2026-10-10T09:55:42Z' }), 'lu');
});

cas('vue Documents : vu_le et nouveautes de l’item', () => {
  const it = { id: 141, thread_id: 140, title: 'x', nature: 'read', to_review: 0, activity_at: '2026-10-10T07:04:00Z' };
  assert.equal(T.line({ ...it, seen_at: '2026-10-10T09:55:42Z', news: RIEN }).signe, 'lu');
  assert.equal(T.line({ ...it, seen_at: null, news: RIEN }).signe, 'à lire');
  assert.equal(T.line({ ...it, seen_at: '2026-10-10T09:55:42Z', news: { ...RIEN, remarks: 2 } }).signe, 'à lire');
});

cas('« J’ai fini » : le libellé et l’infobulle demandés', () => {
  assert.equal(D.DONE_LABEL, 'J’ai fini');
  assert.equal(D.HELP_DONE, 'Le ranger dans les archivés : il ne s’affiche plus dans le fil');
});

cas('carte du fil : la ligne porte a_voir, le signe et la classe le suivent', () => {
  const [l] = D.merge([], null, [{ id: 138, title: 't', nature: 'decide', to_review: 0, block_count: 3,
    created_at: '2026-10-10T08:00:00Z', owner: {} }]);
  assert.equal(l.to_review, 0);
  assert.equal(D.sign(l), 'tranché');
  assert.equal(D.signClass(l), 'tranche');
  assert.equal(D.sign({ ...l, to_review: 2 }), 'à trancher · 2');
  const [ancien] = D.merge([], null, [{ id: 3, title: 't', created_at: '2026-10-10T08:00:00Z' }]);
  assert.equal('to_review' in ancien, false);
  assert.equal(D.sign(ancien), 'à trancher');
});

cas('vue Documents : la ligne d’un item suit a_voir', () => {
  const it = { id: 7, thread_id: 140, title: 'x', nature: 'decide', activity_at: '2026-10-10T07:04:00Z' };
  const t = T.line({ ...it, to_review: 0 });
  assert.equal(t.signe, 'tranché');
  assert.equal(t.classe, 'tranche');
  assert.equal(t.aide, 'assemblage tranché, plus rien à voir');
  assert.equal(t.lecture, false);
  assert.equal(T.line({ ...it, to_review: 5 }).signe, 'à trancher · 5');
  assert.equal(T.line(it).signe, 'à trancher');
  assert.equal(T.line({ ...it, nature: 'read', to_review: 1 }).signe, 'à lire');
});

cas('écran du document : le reste se recompte des blocs, en-têtes et remarques humaines comprises', () => {
  const humain = { author: { agent_type: 'human' } };
  const blocs = [
    { id: 1, type: 'text', content: '## Section\ncourt', status: 'to_review' },
    { id: 2, type: 'text', content: 'à voir', status: 'to_review' },
    { id: 3, type: 'text', content: 'commenté', status: 'to_review', remarks: [humain] },
    { id: 4, type: 'text', content: 'kept', status: 'kept' },
    { id: 5, type: 'text', content: 'archivé', status: 'to_review', archived: true },
  ];
  assert.equal(P.leftToReview({ nature: 'decide', to_review: 9 }, blocs), 1);
  assert.equal(P.leftToReview({ nature: 'decide', to_review: 1 }, blocs.filter((b) => b.id !== 2)), 0);
  assert.equal(P.leftToReview({ nature: 'decide' }, blocs), null, 'serveur d’avant : on ne devine pas');
  assert.equal(P.leftToReview(null, blocs), null);
});

console.log(`${n - echecs}/${n} cas`);
process.exit(echecs ? 1 : 0);
