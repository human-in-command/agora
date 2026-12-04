// Pure unit tests: a document to read is read as a page; the "Dans ce document"
// table of contents lights up the block being read while scrolling, and the author
// is said once, at the head.
//
// COMMAND (from the repository root):
//   node --test tests/front/lecture-625.test.mjs

import test from 'node:test';
import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const chemin = fileURLToPath(new URL(
  '../../sentinel_agora/v2/static/js/decks-pure.js', import.meta.url));
const T = await import(chemin);

const page = [{ id: 1, haut: -400 }, { id: 2, haut: -40 }, { id: 3, haut: 120 }, { id: 4, haut: 600 }];

test('le bloc lu est le dernier dont le haut a passé la ligne de lecture', () => {
  assert.equal(T.readBlock(page, 160, false), 3);
  assert.equal(T.readBlock(page, 100, false), 2);
});

test('avant le premier bloc (en-tête du document), le premier est lu', () => {
  assert.equal(T.readBlock([{ id: 7, haut: 60 }, { id: 8, haut: 400 }], 30, false), 7);
});

test('au bout du défilement, le dernier bloc est lu même s’il n’atteint pas la ligne', () => {
  assert.equal(T.readBlock(page, 160, true), 4);
});

test('une page sans bloc ne lit rien', () => {
  assert.equal(T.readBlock([], 160, false), null);
  assert.equal(T.readBlock([], 160, true), null);
});

test('le sommaire nomme un bloc à lire par son titre, même suivi d’un texte court', () => {
  assert.equal(T.readingTitle({ type: 'text', content: '## Pour toi (611)\nAujourd’hui, tout sur une page.' }), 'Pour toi (611)');
  assert.equal(T.readingTitle({ type: 'text', content: '\n# Vague **2**\n\nUn bloc par écran.' }), 'Vague 2');
  assert.equal(T.readingTitle({ type: 'text', content: 'Pas de titre ici.' }), null);
  assert.equal(T.readingTitle({ type: 'attachment', content: '' }), null);
});

test('la ligne de lecture : un tiers de la zone, 160 px au plus', () => {
  assert.equal(T.readingLine(300), 90);
  assert.equal(T.readingLine(800), 160);
  assert.equal(T.readingLine(0), 0);
  assert.equal(T.readingLine(800, 0, 2000), 160);
});

test('sur le dernier écran, la ligne descend jusqu’au bas de la zone', () => {
  // a long page: nothing moves before the last screen
  assert.equal(T.readingLine(800, 1200, 2000), 160);
  assert.equal(T.readingLine(800, 1600, 2000), 320);
  assert.equal(T.readingLine(800, 2000, 2000), 800);
  // a short page (277 px to scroll): the line follows the whole scroll
  assert.equal(T.readingLine(800, 0, 277), 160);
  assert.equal(T.readingLine(800, 277, 277), 800);
});

test('une page courte : les blocs du milieu s’allument à leur tour', () => {
  const tops = [78, 185, 342, 499, 656, 824]; // at zero scroll, 800 px area, 277 px to scroll
  const lus = [0, 70, 140, 210, 277].map((d) => T.readBlock(tops.map((t, i) => ({ id: i + 1, haut: t - d })),
    T.readingLine(800, d, 277), d >= 277));
  assert.deepEqual(lus, [1, 2, 3, 5, 6]);
});

test('l’en-tête dit l’auteur, la date et le nombre de blocs, une fois', () => {
  assert.equal(T.readingMeta('Expert UX UI Agora', '10/10 à 11:45', 6), 'Expert UX UI Agora · 10/10 à 11:45 · 6 blocs');
  assert.equal(T.readingMeta('Clara', '11:45', 1), 'Clara · 11:45 · 1 bloc');
  assert.equal(T.readingMeta('', '', 0), '');
  assert.equal(T.readingMeta('Clara', '', 2), 'Clara · 2 blocs');
});
