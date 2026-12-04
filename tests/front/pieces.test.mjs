// Pure unit tests: attachments — what the interface checks before sending (type,
// size), the name of a pasted screenshot, the readable size, the rendering of an
// attachment (preview or download) and the routes. The server remains the judge (type
// read from the content): test_pieces.py. ZIP archives (an Office file is a ZIP),
// presented as an archive.
//
// COMMAND (from the repository root):
//   node tests/front/pieces.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const chemin = fileURLToPath(new URL(
  '../../sentinel_agora/v2/static/js/attachments-pure.js', import.meta.url));
let P;
try { P = await import(chemin); } catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

const MO = 1024 * 1024;

cas('images et PDF admis', () => {
  for (const type of ['image/png', 'image/jpeg', 'image/gif', 'image/webp', 'application/pdf']) {
    assert.equal(P.refusalBeforeSend({ name: 'x', type, size: 10 }), null, type);
  }
});

cas('SVG, HTML, texte, exécutable : admis aussi (le serveur en fait un générique)', () => {
  for (const type of ['image/svg+xml', 'text/html', 'text/plain', 'application/x-msdownload',
    'application/msword', 'application/x-7z-compressed', 'application/gzip']) {
    assert.equal(P.refusalBeforeSend({ name: 'x', type, size: 10 }), null, type);
  }
});

cas('archives ZIP et fichiers Office admis (le serveur lit le contenu)', () => {
  for (const type of ['application/zip', 'application/x-zip-compressed', 'application/x-zip',
    'application/vnd.openxmlformats-officedocument.wordprocessingml.document',
    'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet',
    'application/vnd.openxmlformats-officedocument.presentationml.presentation',
    'application/vnd.ms-excel.sheet.macroEnabled.12',
    'application/vnd.oasis.opendocument.text']) {
    assert.equal(P.refusalBeforeSend({ name: 'x', type, size: 10 }), null, type);
  }
  assert.equal(P.TYPES['application/zip'][0], 'zip');
});

cas('le sélecteur propose tout fichier', () => {
  assert.equal(P.ACCEPT, '');
});

cas('genre d’un fichier en attente : image, PDF, archive (Office compris)', () => {
  assert.equal(P.fileKind({ name: 'a.png', type: 'image/png' }), 'image');
  assert.equal(P.fileKind({ name: 'r.pdf', type: 'application/pdf' }), 'pdf');
  assert.equal(P.fileKind({ name: 's.zip', type: 'application/zip' }), 'archive');
  assert.equal(P.fileKind({ name: 's.zip', type: 'application/x-zip-compressed' }), 'archive');
  assert.equal(P.fileKind({ name: 'r.docx', type:
    'application/vnd.openxmlformats-officedocument.wordprocessingml.document' }), 'archive');
  // Type unknown to the browser: the extension guides the preview, the server decides.
  assert.equal(P.fileKind({ name: 'S.ZIP', type: '' }), 'archive');
  assert.equal(P.fileKind({ name: 'b.xlsx', type: '' }), 'archive');
  assert.equal(P.fileKind({ name: 'scan', type: '' }), 'fichier');
});

cas('type inconnu du navigateur : le serveur tranche', () => {
  assert.equal(P.refusalBeforeSend({ name: 'scan', type: '', size: 10 }), null);
});

cas('taille : vide et au-delà de 100 Mo refusés', () => {
  assert.match(P.refusalBeforeSend({ name: 'x.png', type: 'image/png', size: 0 }), /vide/);
  assert.equal(P.refusalBeforeSend({ name: 'x.png', type: 'image/png', size: 100 * MO }), null);
  assert.match(P.refusalBeforeSend({ name: 'x.png', type: 'image/png', size: 100 * MO + 1 }), /100 Mo/);
});

cas('taille lisible (comme le serveur)', () => {
  assert.equal(P.readableSize(512), '512 o');
  assert.equal(P.readableSize(240 * 1024), '240 Ko');
  assert.equal(P.readableSize(1536), '2 Ko');
  assert.equal(P.readableSize(1.5 * MO), '1,5 Mo');
  assert.equal(P.readableSize(10 * MO), '10 Mo');
});

cas('nom d’une capture collée : horodaté à l’heure de Paris, extension du type', () => {
  const d = new Date('2026-10-08T17:31:05Z'); // 19:31 in Paris (CEST)
  assert.equal(P.pasteName({ name: 'image.png', type: 'image/png' }, d), 'capture-2026-10-08-193105.png');
  assert.equal(P.pasteName({ name: '', type: 'image/jpeg' }, d), 'capture-2026-10-08-193105.jpg');
  // A pasted file that has a real name keeps it.
  assert.equal(P.pasteName({ name: 'schéma.webp', type: 'image/webp' }, d), 'schéma.webp');
});

cas('rendu d’une pièce : aperçu pour une image, téléchargement pour un PDF ou une archive', () => {
  assert.equal(P.rendered({ type: 'application/zip' }), 'archive');
  assert.equal(P.rendered({ type: 'image/png' }), 'image');
  assert.equal(P.rendered({ type: 'image/webp' }), 'image');
  assert.equal(P.rendered({ type: 'application/pdf' }), 'pdf');
  assert.equal(P.rendered({ type: 'image/svg+xml' }), null);
  assert.equal(P.rendered(null), null);
});

cas('routes : dépôt (nom encodé) et lecture', () => {
  assert.equal(P.depositPath(88, 'capture écran.png'),
    '/api/v3/ui/threads/88/attachments?name=capture%20%C3%A9cran.png');
  assert.equal(P.attachmentPath(88, 12), '/api/v3/threads/88/attachments/12');
});

cas('libellé de la pièce : nom, taille, type', () => {
  assert.equal(P.label({ name: 'rapport.pdf', size: 2048, type: 'application/pdf' }),
    'rapport.pdf · 2 Ko · PDF');
  assert.equal(P.label({ name: 'a.png', size: 100, type: 'image/png' }), 'a.png · 100 o · PNG');
  assert.equal(P.label({ name: 'sources.zip', size: 2048, type: 'application/zip' }),
    'sources.zip · 2 Ko · archive ZIP');
  assert.equal(P.label({ name: 'rapport.docx', size: 2048, type: 'application/zip' }),
    'rapport.docx · 2 Ko · archive ZIP');
});

console.log(`${n - echecs}/${n} cas`);
process.exit(echecs ? 1 : 0);
