// Pure unit tests: the parsing of the Markdown blocks of messages (markdown-pure.js:
// no import, neither DOM nor network) — multi-line "> " quotes, list item text cut
// by hand, and the neighboring cases that already worked (rejoined paragraphs, nested
// lists, tables, headings, separators).
//
// COMMAND (from the repository root):
//   node tests/front/markdown.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const dossier = '../../sentinel_agora/v2/static/js/';
let M;
try {
  M = await import(fileURLToPath(new URL(dossier + 'markdown-pure.js', import.meta.url)));
} catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}
const A = (texte) => M.parseBlocks(texte.split('\n'));
const p = (text) => ({ type: 'para', text });

// -- quotes -------------------------------------------------------------

cas('citation d’une ligne', () => {
  assert.deepEqual(A('> bonjour'), [{ type: 'quote', children: [p('bonjour')] }]);
});

cas('citation sur plusieurs lignes : une seule citation, un seul paragraphe, sans « > »', () => {
  assert.deepEqual(A('> première ligne\n> deuxième ligne\n> troisième'),
    [{ type: 'quote', children: [p('première ligne deuxième ligne troisième')] }]);
});

cas('« > » sans espace et indentation jusqu’à trois espaces', () => {
  assert.deepEqual(A('>collé\n   > indenté'),
    [{ type: 'quote', children: [p('collé indenté')] }]);
});

cas('ligne « > » vide : sépare deux paragraphes de la citation', () => {
  assert.deepEqual(A('> un\n>\n> deux'),
    [{ type: 'quote', children: [p('un'), p('deux')] }]);
});

cas('citation imbriquée « > > »', () => {
  assert.deepEqual(A('> externe\n> > interne\n> > suite'),
    [{ type: 'quote', children: [p('externe'), { type: 'quote', children: [p('interne suite')] }] }]);
});

cas('citation contenant une liste, un titre', () => {
  assert.deepEqual(A('> ## Titre\n> - a\n> - b'),
    [{ type: 'quote', children: [
      { type: 'heading', level: 2, text: 'Titre' },
      { type: 'list', ordered: false, start: 1, items: [
        { text: 'a', children: [] }, { text: 'b', children: [] }] }] }]);
});

cas('suite paresseuse : une ligne sans « > » après une ligne de citation la prolonge', () => {
  assert.deepEqual(A('> début\nsuite'), [{ type: 'quote', children: [p('début suite')] }]);
});

cas('ligne vide : la citation se ferme, le paragraphe suivant est à part', () => {
  assert.deepEqual(A('> cité\n\nnormal'), [{ type: 'quote', children: [p('cité')] }, p('normal')]);
});

cas('un titre, un séparateur ou une puce après une citation la ferment', () => {
  assert.deepEqual(A('> cité\n# T'), [{ type: 'quote', children: [p('cité')] }, { type: 'heading', level: 1, text: 'T' }]);
  assert.deepEqual(A('> cité\n---'), [{ type: 'quote', children: [p('cité')] }, { type: 'hr' }]);
  assert.deepEqual(A('> cité\n- puce'),
    [{ type: 'quote', children: [p('cité')] },
      { type: 'list', ordered: false, start: 1, items: [{ text: 'puce', children: [] }] }]);
});

cas('paragraphe puis citation sans ligne vide : le paragraphe est interrompu', () => {
  assert.deepEqual(A('avant\n> cité'), [p('avant'), { type: 'quote', children: [p('cité')] }]);
});

cas('« > » en milieu de ligne n’est pas une citation', () => {
  assert.deepEqual(A('a > b'), [p('a > b')]);
});

// -- lists --------------------------------------------------------------

cas('liste à puces simple', () => {
  assert.deepEqual(A('- a\n- b\n* c'),
    [{ type: 'list', ordered: false, start: 1, items: [
      { text: 'a', children: [] }, { text: 'b', children: [] }, { text: 'c', children: [] }] }]);
});

cas('liste numérotée qui ne part pas de 1 garde son départ', () => {
  assert.deepEqual(A('3. a\n4. b'),
    [{ type: 'list', ordered: true, start: 3, items: [
      { text: 'a', children: [] }, { text: 'b', children: [] }] }]);
});

cas('texte d’un item coupé à la ligne suivante : un seul item', () => {
  assert.deepEqual(A('1. premier élément qui\ncontinue ici\n2. deuxième'),
    [{ type: 'list', ordered: true, start: 1, items: [
      { text: 'premier élément qui continue ici', children: [] },
      { text: 'deuxième', children: [] }] }]);
});

cas('suite indentée d’un item, puce comme numéro', () => {
  assert.deepEqual(A('- une puce\n  qui continue\n  encore\n- autre'),
    [{ type: 'list', ordered: false, start: 1, items: [
      { text: 'une puce qui continue encore', children: [] }, { text: 'autre', children: [] }] }]);
});

cas('suite après une sous-liste : prolonge le dernier item', () => {
  assert.deepEqual(A('- a\n  - b\n  suite de b'),
    [{ type: 'list', ordered: false, start: 1, items: [
      { text: 'a', children: [{ type: 'list', ordered: false, start: 1, items: [
        { text: 'b suite de b', children: [] }] }] }] }]);
});

cas('listes imbriquées par l’indentation', () => {
  assert.deepEqual(A('- a\n  - b\n- c'),
    [{ type: 'list', ordered: false, start: 1, items: [
      { text: 'a', children: [{ type: 'list', ordered: false, start: 1, items: [
        { text: 'b', children: [] }] }] },
      { text: 'c', children: [] }] }]);
});

cas('puces puis numéros au même niveau : deux listes sœurs', () => {
  const r = A('- a\n1. b');
  assert.equal(r.length, 2);
  assert.equal(r[0].ordered, false);
  assert.equal(r[1].ordered, true);
});

cas('une liste survit à une ligne vide entre deux items', () => {
  assert.deepEqual(A('- a\n\n- b'),
    [{ type: 'list', ordered: false, start: 1, items: [
      { text: 'a', children: [] }, { text: 'b', children: [] }] }]);
});

cas('ligne vide puis texte non-item : la liste se ferme, paragraphe à part', () => {
  assert.deepEqual(A('- a\n\ntexte'),
    [{ type: 'list', ordered: false, start: 1, items: [{ text: 'a', children: [] }] }, p('texte')]);
});

cas('un titre, un séparateur, une citation ou un tableau interrompent l’item', () => {
  assert.deepEqual(A('- a\n## T').map((b) => b.type), ['list', 'heading']);
  assert.deepEqual(A('- a\n---').map((b) => b.type), ['list', 'hr']);
  assert.deepEqual(A('- a\n> q').map((b) => b.type), ['list', 'quote']);
  assert.deepEqual(A('- a\n| x | y |\n|---|---|\n| 1 | 2 |').map((b) => b.type), ['list', 'table']);
});

cas('`**gras**` en tête de ligne après un item : suite, pas une puce', () => {
  assert.deepEqual(A('- a\n**gras** suite'),
    [{ type: 'list', ordered: false, start: 1, items: [{ text: 'a **gras** suite', children: [] }] }]);
});

// -- paragraphs, headings, separators, tables ---------------------------

cas('lignes d’un paragraphe recousues en une', () => {
  assert.deepEqual(A('une ligne\nla suite\n\nautre'), [p('une ligne la suite'), p('autre')]);
});

cas('titres 1 à 3 ; #35 et #### n’en sont pas', () => {
  assert.deepEqual(A('# a\n## b\n### c'), [
    { type: 'heading', level: 1, text: 'a' }, { type: 'heading', level: 2, text: 'b' },
    { type: 'heading', level: 3, text: 'c' }]);
  assert.deepEqual(A('#35'), [p('#35')]);
  assert.deepEqual(A('#### x'), [p('#### x')]);
});

cas('séparateurs --- *** ___ et « * * * » (pas une puce)', () => {
  for (const s of ['---', '***', '___', '* * *', '- - -']) assert.deepEqual(A(s), [{ type: 'hr' }], s);
});

cas('tableau GFM : en-tête, alignements, lignes ; sépare du paragraphe suivant', () => {
  assert.deepEqual(A('| a | b |\n|:--|--:|\n| 1 | 2 |\n\nfin'), [
    { type: 'table', head: ['a', 'b'], aligns: ['l', 'r'], rows: [['1', '2']] }, p('fin')]);
});

cas('cellule avec \\| protégé', () => {
  const t = A('| a |\n|---|\n| x\\|y |')[0];
  assert.deepEqual(t.rows, [['x|y']]);
});

cas('texte vide et lignes vides : rien', () => {
  assert.deepEqual(A(''), []);
  assert.deepEqual(A('\n\n'), []);
});

console.log(`${n - echecs}/${n} cas`);
if (echecs) process.exit(1);
