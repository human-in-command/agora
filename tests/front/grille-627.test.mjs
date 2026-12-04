// Pure unit tests (mockup "grid"): the grid of a document to decide — the view kept
// by the browser, the G key, the arrows that follow the rows (a section opens a
// row), the preview of a text block, the "Trancher les N à voir" action of the
// phone.
//
// COMMAND (from the repository root):
//   node --test tests/front/grille-627.test.mjs

import test from 'node:test';
import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const T = await import(fileURLToPath(new URL('../../sentinel_agora/v2/static/js/decks-pure.js', import.meta.url)));

const memoire = () => {
  const m = new Map();
  return { getItem: (k) => (m.has(k) ? m.get(k) : null), setItem: (k, v) => m.set(k, String(v)) };
};

test('la vue se garde : liste par défaut, grille une fois choisie, un stockage refusé ne casse rien', () => {
  const s = memoire();
  assert.equal(T.keptView(s), 'liste');
  T.keepView(s, 'grille');
  assert.equal(T.keptView(s), 'grille');
  T.keepView(s, 'n_importe');
  assert.equal(T.keptView(s), 'liste');
  assert.equal(T.keptView(null), 'liste');
  const casse = { getItem() { throw new Error('refusé'); }, setItem() { throw new Error('refusé'); } };
  assert.equal(T.keptView(casse), 'liste');
  assert.doesNotThrow(() => T.keepView(casse, 'grille'));
});

test('la touche G bascule ; les autres raccourcis ne changent pas', () => {
  assert.deepEqual(T.keyStroke('g'), { vue: true });
  assert.deepEqual(T.keyStroke('G'), { vue: true });
  assert.deepEqual(T.keyStroke('j'), { aller: 1 });
  assert.equal(T.gridColumns('bureau'), 3);
  assert.equal(T.gridColumns('mobile'), 2);
});

test('les flèches suivent les rangées de la grille ; une section ouvre une nouvelle rangée', () => {
  // section A: 1 2 3 / 4 5; section B: 6 7
  const g = [[1, 2, 3, 4, 5], [6, 7]];
  assert.equal(T.gridNeighbor(g, 1, 'ArrowRight', 3), 2);
  assert.equal(T.gridNeighbor(g, 3, 'ArrowRight', 3), 4);
  assert.equal(T.gridNeighbor(g, 5, 'ArrowRight', 3), 6);
  assert.equal(T.gridNeighbor(g, 7, 'ArrowRight', 3), null);
  assert.equal(T.gridNeighbor(g, 1, 'ArrowLeft', 3), null);
  assert.equal(T.gridNeighbor(g, 2, 'ArrowDown', 3), 5);
  // the row below is shorter: the last thumbnail
  assert.equal(T.gridNeighbor(g, 3, 'ArrowDown', 3), 5);
  assert.equal(T.gridNeighbor(g, 5, 'ArrowDown', 3), 7);
  assert.equal(T.gridNeighbor(g, 7, 'ArrowUp', 3), 5);
  assert.equal(T.gridNeighbor(g, 6, 'ArrowUp', 3), 4);
  assert.equal(T.gridNeighbor(g, 1, 'ArrowUp', 3), null);
  assert.equal(T.gridNeighbor(g, 7, 'ArrowDown', 3), null);
  // an absent id leads to the first thumbnail; an empty grid, to nothing
  assert.equal(T.gridNeighbor(g, 99, 'ArrowDown', 3), 1);
  assert.equal(T.gridNeighbor([], 1, 'ArrowDown', 3), null);
  assert.equal(T.gridNeighbor(g, 1, 'Enter', 3), null);
});

test('l’aperçu d’un bloc texte : son titre, puis le début de son texte sans Markdown', () => {
  const b = { id: 1, type: 'text', content: '## Contexte\n\nMesure **2026-10-09** sur `Alien`.\n\n| A | B |\n|---|---|\n| x | y |\n' };
  const a = T.textPreview(b);
  assert.equal(a.titre, 'Contexte');
  assert.equal(a.extrait, 'Mesure 2026-10-09 sur Alien. A B x y');
  const long = T.textPreview({ id: 2, type: 'text', content: 'Sans titre ' + 'mot '.repeat(200) });
  assert.equal(long.titre, null);
  assert.ok(long.extrait.length <= T.PREVIEW_MAX + 1);
  assert.ok(long.extrait.endsWith('…'));
  assert.deepEqual(T.textPreview({ id: 3, type: 'text', content: '' }), { titre: null, extrait: '' });
});

test('« Trancher les N à voir » : le geste du pied de la grille, au téléphone', () => {
  assert.equal(T.decideRestLabel(2), 'Trancher les 2 à voir');
  assert.equal(T.decideRestLabel(1), 'Trancher le bloc à voir');
  assert.equal(T.decideRestLabel(0), 'Revoir en cartes');
});
