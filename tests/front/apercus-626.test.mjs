// Pure unit tests: the preview of an attachment (`GET …/apercu`) and its
// thumbnails; a PDF as pages, an archive as a list per folder; the page of a
// document to read as an image mosaic and file pairs. Without a preview (older
// server, "indisponible"): the card.
//
// COMMAND (from the repository root):
//   node --test tests/front/apercus-626.test.mjs

import test from 'node:test';
import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const P = await import(fileURLToPath(new URL('../../sentinel_agora/v2/static/js/attachments-pure.js', import.meta.url)));
const T = await import(fileURLToPath(new URL('../../sentinel_agora/v2/static/js/decks-pure.js', import.meta.url)));

test('les routes : l’aperçu, la vignette s/m/l, la page d’un PDF (en /api/v3, jamais /v2)', () => {
  assert.equal(P.previewPath(124, 5), '/api/v3/threads/124/attachments/5/preview');
  assert.equal(P.thumbnailPath(140, 46, 'm'), '/api/v3/threads/140/attachments/46/thumbnail?size=m');
  assert.equal(P.thumbnailPath(140, 46, 'l', 1), '/api/v3/threads/140/attachments/46/thumbnail?size=l');
  assert.equal(P.thumbnailPath(140, 7, 'l', 3), '/api/v3/threads/140/attachments/7/thumbnail?size=l&page=3');
});

test('un aperçu se montre prêt et complet ; sinon la fiche d’aujourd’hui', () => {
  assert.equal(P.showablePreview({ state: 'ready', pdf: { pages: 6 } }), true);
  assert.equal(P.showablePreview({ state: 'ready', pdf: { pages: 0 } }), false);
  assert.equal(P.showablePreview({ state: 'ready', zip: { entries: 1, list: [] } }), true);
  assert.equal(P.showablePreview({ state: 'ready', zip: { office: true } }), false);
  assert.equal(P.showablePreview({ state: 'unavailable', raison: 'illisible' }), false);
  assert.equal(P.showablePreview({ state: 'ready', image: { largeur: 780, hauteur: 1688 } }), true);
  assert.equal(P.showablePreview(null), false);
});

test('un PDF : son nombre de pages', () => {
  assert.equal(P.pagesLabel(1), '1 page');
  assert.equal(P.pagesLabel(6), '6 pages');
});

const ZIP = { entries: 7, taille_decompressee: 9000, truncated: false, list: [
  { name: 'salon/', size: 0, directory: true },
  { name: 'salon/iperf-1900.json', size: 145408 },
  { name: 'salon/mesures/iperf-2000.json', size: 142336, encrypted: true },
  { name: 'bureau/a.json', size: 10 },
  { name: 'chambre/', size: 0, directory: true },
  { name: 'LISEZMOI.txt', size: 2048 },
  { name: '../hors.txt', size: 3, suspect_path: true },
] };

test('une archive : ses fichiers comptés sans les dossiers, résumée en une ligne', () => {
  assert.equal(P.fileCount(ZIP), 5);
  assert.equal(P.zipSummary(ZIP, 319488), '5 fichiers · 312 Ko');
  assert.equal(P.zipSummary({ entries: 1, list: [{ name: 'a', size: 1 }] }), '1 fichier');
  // truncated: the count announced by the server, "plus de"
  assert.equal(P.fileCount({ entries: 5000, truncated: true, list: [{ name: 'a' }] }), 5000);
  assert.match(P.zipSummary({ entries: 5000, truncated: true, list: [] }, 1024), /^plus de 5000 fichiers · 1 Ko$/);
});

test('la liste d’une archive par dossier de premier niveau, la racine à la suite, les alertes dites', () => {
  const a = P.zipTree(ZIP.list);
  assert.deepEqual(a.dossiers.map((d) => [d.nom, d.n]), [['salon/', 2], ['bureau/', 1], ['chambre/', 0], ['../', 1]]);
  assert.deepEqual(a.dossiers[0].fichiers.map((f) => f.nom), ['iperf-1900.json', 'mesures/iperf-2000.json']);
  assert.deepEqual(a.racine.map((f) => f.nom), ['LISEZMOI.txt']);
  assert.deepEqual(P.entryMarks(a.dossiers[0].fichiers[1]), ['chiffré']);
  assert.deepEqual(P.entryMarks(a.dossiers[3].fichiers[0]), ['chemin suspect']);
  assert.deepEqual(P.entryMarks(a.racine[0]), []);
  assert.equal(P.filesLabel(0), 'vide');
  assert.equal(P.filesLabel(8), '8 fichiers');
  assert.deepEqual(P.zipTree([]), { dossiers: [], racine: [] });
});

const piece = (id, type, extra = {}) => ({ id, type: 'attachment', version: 1, archived: false, remarks: [],
  attachment: { id: id + 100, type, name: `f${id}` }, ...extra });
const texte = (id) => ({ id, type: 'text', content: `Bloc ${id}`, version: 1, archived: false, remarks: [] });

test('le genre d’aperçu d’un bloc : image, fichier (PDF, archive), rien sinon', () => {
  assert.equal(T.attachmentKind(piece(1, 'image/png')), 'image');
  assert.equal(T.attachmentKind(piece(1, 'application/pdf')), 'fichier');
  assert.equal(T.attachmentKind(piece(1, 'application/zip')), 'fichier');
  assert.equal(T.attachmentKind(piece(1, 'image/png', { archived: true })), null);
  assert.equal(T.attachmentKind({ ...piece(1, 'image/png'), attachment: { id: 2, type: 'image/png', deleted: true } }), null);
  assert.equal(T.attachmentKind(texte(1)), null);
});

test('la page à lire : images voisines en mosaïque de 3 au plus, fichiers voisins par deux', () => {
  const blocs = [texte(1), piece(2, 'image/png'), piece(3, 'image/jpeg'), piece(4, 'image/png'), piece(5, 'image/png'),
    piece(6, 'application/pdf'), piece(7, 'application/zip'), piece(8, 'application/pdf'), texte(9), piece(10, 'image/png')];
  const g = T.readingGroups(blocs);
  assert.deepEqual(g.map((x) => [x.genre, x.blocs.map((b) => b.id)]), [
    [null, [1]], ['image', [2, 3, 4]], [null, [5]], ['fichier', [6, 7]], [null, [8]], [null, [9]], [null, [10]]]);
  // an archived image cuts the mosaic
  assert.deepEqual(T.readingGroups([piece(1, 'image/png'), piece(2, 'image/png', { archived: true }), piece(3, 'image/png')])
    .map((x) => x.genre), [null, null, null]);
  assert.deepEqual(T.readingGroups([]), []);
});

test('la clé d’un rendu gardé : la légende compte pour une carte de fichier, pas pour une image', () => {
  const pdf = piece(1, 'application/pdf', { caption: 'Le rapport' });
  assert.notEqual(T.attachmentKey(pdf), T.attachmentKey({ ...pdf, caption: 'Autre' }));
  assert.equal(T.attachmentKey(pdf), T.attachmentKey({ ...pdf, status: 'kept', version: 2 }));
  const img = piece(2, 'image/png', { caption: 'Une' });
  assert.equal(T.attachmentKey(img), T.attachmentKey({ ...img, caption: 'Deux' }));
});
