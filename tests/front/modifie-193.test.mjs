// Pure unit tests: what a new version of a block changed, sentence by sentence — the
// reference version, the splitting into sentences, the comparison (additions,
// changes, removals) and the passage of a remark carried into the new text.
//
// COMMAND (from the repository root):
//   node --test tests/front/modifie-193.test.mjs

import test from 'node:test';
import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const T = await import(fileURLToPath(new URL('../../sentinel_agora/v2/static/js/decks-pure.js', import.meta.url)));

const texte = (t, sauts = []) => ({ texte: t, sauts });
const marquees = (cmp, t) => cmp.marques.map((m) => [t.slice(m.debut, m.fin), m.genre]);

test('la référence : la plus ancienne ancre non résolue, sinon la dernière version au texte différent', () => {
  const b = { id: 7, type: 'text', version: 4, content: 'C' };
  const r = (id, v, extra = {}) => ({ id, block: 7, anchor: { quote: 'x' }, anchor_version: v, ...extra });
  assert.equal(T.referenceVersion(b, [r(1, 3), r(2, 2), { id: 3, block: 8, anchor: { quote: 'y' }, anchor_version: 1 }]), 2);
  // a resolved remark no longer counts; nor does a remark without an anchor
  assert.equal(T.referenceVersion(b, [r(1, 3), r(2, 1, { resolved_at: '2026-11-13' }), { id: 4, block: 7 }]), 3);
  // all anchors on the current version: nothing to show
  assert.equal(T.referenceVersion(b, [r(1, 4)]), null);
  // without a remark: the history is needed, then the last version with a different
  // text (a move does not count)
  assert.equal(T.referenceVersion(b, []), 'precedente');
  const vs = [{ version: 1, content: 'A' }, { version: 2, content: 'B' }, { version: 3, content: 'C' }, { version: 4, content: 'C' }];
  assert.equal(T.referenceVersion(b, [], vs), 2);
  assert.equal(T.referenceVersion(b, [], [{ version: 1, content: 'C' }, { version: 4, content: 'C' }]), null);
  // a block at v1, an attachment: never
  assert.equal(T.referenceVersion({ ...b, version: 1 }, [r(1, 1)]), null);
  assert.equal(T.referenceVersion({ ...b, type: 'attachment' }, [r(1, 1)]), null);
});

test('les phrases : ponctuation finale suivie d’une espace, début d’élément de bloc', () => {
  const t = 'Titre Un. Deux ? « Trois ! » Fin de ligne sans point Z.ai reste entier.';
  const sauts = [0, 6];
  const ps = T.sentences(t, sauts).map((p) => t.slice(p.debut, p.fin));
  assert.deepEqual(ps, ['Titre', 'Un.', 'Deux ?', '« Trois ! »', 'Fin de ligne sans point Z.ai reste entier.']);
  // a bit without letter or digit is not a sentence
  assert.deepEqual(T.sentences('— . Oui.').map((p) => p.t), ['Oui.']);
  // spaces do not count when comparing
  assert.equal(T.sentences('a   b.')[0].t, 'ab.');
});

test('comparer : une phrase changée, une ajoutée, une retirée', () => {
  const avant = 'Un. Deux. Trois. Quatre.';
  const apres = 'Un. Deux bis. Trois. Quatre. Cinq.';
  const c = T.compare(texte(avant), texte(apres));
  assert.deepEqual(marquees(c, apres), [['Deux bis.', 'change'], ['Cinq.', 'ajout']]);
  assert.deepEqual(c.retraits, []);
  const c2 = T.compare(texte(avant), texte('Un. Trois. Quatre.'));
  assert.deepEqual(c2.marques, []);
  assert.deepEqual(c2.retraits, [{ pos: 3, n: 1, textes: ['Deux.'] }]);
});

test('comparer : deux phrases remplacées par une, la pastille dit la retirée en trop', () => {
  const avant = 'A. B. C. D.';
  const apres = 'A. Bc nouvelle. D.';
  const c = T.compare(texte(avant), texte(apres));
  assert.deepEqual(marquees(c, apres), [['Bc nouvelle.', 'change']]);
  assert.equal(c.retraits.length, 1);
  assert.equal(apres.slice(0, c.retraits[0].pos), 'A. Bc nouvelle.');
  assert.equal(c.retraits[0].n, 1);
  // removed at the head: the dot at the start of the text
  const c3 = T.compare(texte('A. B.'), texte('B.'));
  assert.deepEqual(c3.retraits, [{ pos: 0, n: 1, textes: ['A.'] }]);
});

test('comparer : un texte identique (aux espaces près) ne marque rien', () => {
  const c = T.compare(texte('Un.  Deux.'), texte('Un. Deux.'));
  assert.deepEqual(c.marques, []);
  assert.deepEqual(c.retraits, []);
});

test('comparer : les éléments de bloc coupent les phrases (une ligne de liste ajoutée)', () => {
  const avant = 'Problèmes : un ; deux ;';
  const apres = 'Problèmes : un ; deux ; Geste retenu : le rapport';
  const sa = [0, 12, 17];
  const sb = [0, 12, 17, 24];
  const c = T.compare(texte(avant, sa), texte(apres, sb));
  assert.deepEqual(marquees(c, apres), [['Geste retenu : le rapport', 'ajout']]);
});

test('porter : le passage d’une remarque retrouvé dans le nouveau texte, et ce qu’il était', () => {
  const avant = 'Intro. G1 dit ceci. Conséquence ancienne. Fin du G1. Après.';
  const apres = 'Intro. G1 dit ceci. Conséquence nouvelle, plus longue. Fin du G1. Après.';
  const c = T.compare(texte(avant), texte(apres));
  const d = avant.indexOf('G1 dit');
  const f = avant.indexOf(' Après');
  const p = T.carry(c, d, f);
  assert.equal(apres.slice(p.debut, p.fin), 'G1 dit ceci. Conséquence nouvelle, plus longue. Fin du G1.');
  assert.deepEqual(p.avant.map((k) => avant.slice(c.A[k].debut, c.A[k].fin)), ['Conséquence ancienne.']);
  // a passage entirely removed: nowhere
  const c2 = T.compare(texte('A. B. C.'), texte('A. C.'));
  const q = T.carry(c2, 3, 5);
  assert.equal(q.debut, null);
  assert.deepEqual(q.avant, [1]);
  // outside the text: null
  assert.equal(T.carry(c2, 50, 60), null);
});

test('les libellés', () => {
  assert.equal(T.modifiedInLabel(2), 'Passage modifié en v2');
  assert.equal(T.withdrawalLabel(1), '− 1 phrase retirée');
  assert.equal(T.withdrawalLabel(3), '− 3 phrases retirées');
});

test('texteDeSegments dit où commence chaque élément de bloc', () => {
  const m = T.segmentsText([{ t: 'Titre', saut: true }, { t: 'Un ', saut: true }, { t: 'mot', saut: false }, { t: 'a', saut: true }]);
  assert.deepEqual(m.sauts, [0, 6, 13]);
});

// a fresh input that started with a yellow sentence was erased by the yellow (its
// card went to the top of the margin, out of view).
test('la saisie neuve garde son surlignage sur le jaune : elle coupe le jaune à ses bords et en prend la clé', () => {
  const jaune = [{ debut: 10, fin: 30 }];
  // starts right at the beginning of the yellow sentence and goes beyond it
  let r = T.splitYellow([{ debut: 10, fin: 40, cle: 'neuve' }], jaune);
  assert.deepEqual(r.jaunes, [{ debut: 10, fin: 30, cle: 'neuve' }]);
  assert.deepEqual(r.morceaux, [[[30, 40]]]);
  // entirely within the yellow sentence: the yellow is cut around it
  r = T.splitYellow([{ debut: 15, fin: 20, cle: 'neuve' }], jaune);
  assert.deepEqual(r.jaunes, [{ debut: 10, fin: 15, cle: null }, { debut: 15, fin: 20, cle: 'neuve' }, { debut: 20, fin: 30, cle: null }]);
  assert.deepEqual(r.morceaux, [[]]);
  // straddling: from unchanged text into the yellow
  r = T.splitYellow([{ debut: 5, fin: 18, cle: 'neuve' }], jaune);
  assert.deepEqual(r.jaunes, [{ debut: 10, fin: 18, cle: 'neuve' }, { debut: 18, fin: 30, cle: null }]);
  assert.deepEqual(r.morceaux, [[[5, 10]]]);
});

test('un passage commenté sur le jaune : comme avant (la phrase jaune prend sa clé) ; la saisie neuve l’emporte sur lui', () => {
  const jaune = [{ debut: 10, fin: 30 }];
  let r = T.splitYellow([{ debut: 0, fin: 20, cle: 'p1' }], jaune);
  assert.deepEqual(r.jaunes, [{ debut: 10, fin: 30, cle: 'p1' }]);
  assert.deepEqual(r.morceaux, [[[0, 10]]]);
  r = T.splitYellow([{ debut: 0, fin: 20, cle: 'p1' }, { debut: 12, fin: 16, cle: 'neuve' }], jaune);
  assert.deepEqual(r.jaunes, [{ debut: 10, fin: 12, cle: 'p1' }, { debut: 12, fin: 16, cle: 'neuve' }, { debut: 16, fin: 30, cle: 'p1' }]);
});
