// Pure unit tests of the unified Document (v1 → vN):
// - Page mode / Board mode (1, 2, 3 col.) / Grid
// - Direct remark under a card (silent + auto_reprise)
// - Label of the silent pass
// - vN badges, "Chez les agents" filter and grouping without loss of numbered copies

import test from 'node:test';
import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const T = await import(fileURLToPath(new URL(
  '../../sentinel_agora/v2/static/js/decks-pure.js', import.meta.url)));
const D = await import(fileURLToPath(new URL(
  '../../sentinel_agora/v2/static/js/all-documents-pure.js', import.meta.url)));

const texte = (id, content, extra = {}) => ({
  id, type: 'text', content, status: 'to_review', version: 1, archived: false, remarks: [], ...extra,
});
const piece = (id, extra = {}) => ({
  id, type: 'attachment', content: null, attachment: { id: 100 + id, name: `p${id}.png`, type: 'image/png' },
  caption: `option ${id}`, status: 'to_review', version: 1, archived: false, remarks: [], ...extra,
});
const section = (id, titre) => ({
  id, type: 'section', content: titre, status: 'to_review', version: 1, archived: false, remarks: [],
});

test('modeAffichageDocument : défaut par nature et bascule libre Page / Planche / Grille', () => {
  assert.equal(T.documentDisplayMode(true, 'liste', null), 'page');
  assert.equal(T.documentDisplayMode(true, 'liste', 'planche'), 'planche');
  assert.equal(T.documentDisplayMode(true, 'grille', 'grille'), 'page'); // a to-read doc has no grid
  assert.equal(T.documentDisplayMode(false, 'liste', null), 'planche');
  assert.equal(T.documentDisplayMode(false, 'grille', null), 'grille');
  assert.equal(T.documentDisplayMode(false, 'liste', 'page'), 'page');
});

test('versionMaxDocument : plus haute version des blocs vivants', () => {
  assert.equal(T.maxDocumentVersion([]), 1);
  assert.equal(T.maxDocumentVersion([
    texte(1, 'Intro', { version: 2 }),
    texte(2, 'Corps', { version: 5 }),
    texte(3, 'Vieille section', { version: 9, archived: true }),
  ]), 5);
});

test('rangees(blocs, colonnes) : 1 colonne par défaut, 2 ou 3 cartes côte à côte en Planche multi', () => {
  const blocs = [
    piece(1), piece(2), texte(3, 'Variante C'), section(4, 'Suite'), texte(5, 'Variante D'), texte(6, 'Variante E'),
  ];
  assert.deepEqual(T.rows(blocs).map((r) => r.map((b) => b.id)), [[1], [2], [3], [4], [5], [6]]);
  assert.deepEqual(T.rows(blocs, 2).map((r) => r.map((b) => b.id)), [[1, 2], [3], [4], [5, 6]]);
  assert.deepEqual(T.rows(blocs, 3).map((r) => r.map((b) => b.id)), [[1, 2, 3], [4], [5, 6]]);
});

test('colonnesPlancheGardees : défaut intelligent selon le nombre de cartes et persistance', () => {
  const mem = new Map();
  const st = { getItem: (k) => mem.get(k) ?? null, setItem: (k, v) => mem.set(k, v) };
  assert.equal(T.keptBoardColumns(st, [piece(1)]), 1);
  assert.equal(T.keptBoardColumns(st, [piece(1), piece(2)]), 2);
  assert.equal(T.keptBoardColumns(st, [piece(1), piece(2), piece(3)]), 3);
  T.keepBoardColumns(st, 2);
  assert.equal(T.keptBoardColumns(st, [piece(1), piece(2), piece(3)]), 2);
});

test('corpsRemarque et libellePasse : passe silencieuse et auto_resume', () => {
  assert.deepEqual(T.remarkBody('Trop sombre', null, { silent: true, auto_resume: true }), {
    body: 'Trop sombre', silent: true, auto_resume: true,
  });
  assert.equal(T.pastLabel(0, 0), '');
  assert.equal(T.pastLabel(2, 1), 'Passe : 2 choix · 1 note');
});

test('all-documents-pure : filtre reprise, signeLigne chez les agents, regroupement sans perte des copies v1..vN', () => {
  const items = [
    { id: 103, thread_id: 25, title: 'Chapitre 3 — v3', nature: 'read', state: 'filed', resuming: true, version_max: 2 },
    { id: 102, thread_id: 25, title: 'Chapitre 3 — v2', nature: 'read', state: 'filed', resuming: false, version_max: 1 },
    { id: 101, thread_id: 25, title: 'Chapitre 3 — v1', nature: 'read', state: 'filed', resuming: false, version_max: 1 },
    { id: 200, thread_id: 25, title: 'Charte graphique', nature: 'decide', state: 'open', to_review: 3, resuming: false, version_max: 1 },
  ];
  assert.deepEqual(D.filterBy(items, { forme: 'reprise' }).map((d) => d.id), [103]);
  assert.deepEqual(D.lineSign(items[0]), {
    libelle: 'chez les agents', classe: 'reprise', aide: 'document en reprise chez l’agent',
  });
  assert.equal(D.line(items[0]).versionMax, 2);

  const groupes = D.regroupCopiedVersions(items);
  assert.equal(groupes.length, 2);
  assert.equal(groupes[0].principal.id, 103);
  assert.deepEqual(groupes[0].precedents.map((x) => x.id), [102, 101]);
  assert.equal(groupes[1].principal.id, 200);
  assert.deepEqual(groupes[1].precedents, []);
});
