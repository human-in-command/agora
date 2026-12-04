// Pure unit tests: attached video is recognized and played in the thread. Accepted
// types and their extensions, rendering of a video attachment (player, dimension
// preview for the real ratio), kind of a pending file (browser announcement or
// extension, never for a .mkv), labels of the line and the carrier, route of the
// playback token. The server remains the judge of the type on the bytes:
// test_video_143.py.
//
// COMMAND (from the repository root):
//   node tests/front/video-143.test.mjs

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

cas('la vidéo a ses types et ses extensions', () => {
  assert.deepEqual(P.TYPES['video/mp4'], ['mp4', 'm4v', 'mov']);
  assert.deepEqual(P.TYPES['video/webm'], ['webm']);
});

cas('le rendu d’une pièce vidéo : un lecteur, son aperçu (dimensions)', () => {
  for (const type of ['video/mp4', 'video/webm']) {
    assert.equal(P.rendered({ type }), 'video', type);
    assert.equal(P.lineKind({ type }), 'video', type);
    // the server returns dimensions and duration, for the real ratio.
    assert.equal(P.hasPreview({ type }), true, `${type} : un aperçu à demander`);
  }
  assert.equal(P.hasPreview({ type: 'application/pdf' }), true);
  assert.equal(P.rendered({ type: P.GENERIC }), 'fichier');
});

cas('le genre d’un fichier en attente d’envoi', () => {
  assert.equal(P.fileKind({ name: 'clip.mp4', type: 'video/mp4' }), 'video');
  assert.equal(P.fileKind({ name: 'film.mov', type: 'video/quicktime' }), 'video');
  assert.equal(P.fileKind({ name: 'film.webm', type: 'video/webm' }), 'video');
  assert.equal(P.fileKind({ name: 'extrait.mp4', type: '' }), 'video');
  assert.equal(P.fileKind({ name: 'video.M4V', type: '' }), 'video');
  // The server does not recognize a Matroska: no player promised.
  assert.equal(P.fileKind({ name: 'film.mkv', type: 'video/x-matroska' }), 'fichier');
  assert.equal(P.fileKind({ name: 'film.mkv', type: '' }), 'fichier');
  // a .txt is text, read in the thread.
  assert.equal(P.fileKind({ name: 'note.txt', type: '' }), 'texte');
});

cas('le type court d’une vidéo', () => {
  assert.equal(P.brief('video/mp4'), 'vidéo MP4');
  assert.equal(P.brief('video/webm'), 'vidéo WebM');
  assert.equal(P.brief('application/pdf'), 'PDF');
  assert.equal(P.brief('video/x-matroska'), 'video/x-matroska');
});

cas('le libellé d’une pièce vidéo', () => {
  assert.equal(P.label({ name: 'clip.mp4', size: 3_400_000, type: 'video/mp4' }),
    'clip.mp4 · 3,2 Mo · vidéo MP4');
});

cas('la ligne du fil dit « vidéo »', () => {
  assert.equal(P.lineHead([{ type: 'video/mp4' }]), '1 vidéo');
  assert.equal(P.lineHead([{ type: 'video/mp4' }, { type: 'video/webm' }]), '2 vidéos');
  assert.equal(P.lineLabel([{ name: 'a.mp4', type: 'video/mp4' },
    { name: 'b.webm', type: 'video/webm' }]), '2 vidéos : a.mp4, b.webm');
});

cas('le porteur lu dit « Vidéo : … »', () => {
  const texte = '1 pièce jointe : clip.mp4 (3,2 Mo, video/mp4) — `agora piece 894 7`';
  assert.equal(P.readCarrier(texte).type, 'video/mp4');
  assert.equal(P.carrierSummary(texte), 'Vidéo : clip.mp4 (3,2 Mo)');
  assert.equal(P.carrierSummary('1 pièce jointe : p.png (1 Ko, image/png) — `agora piece 1 1`'),
    'Image : p.png (1 Ko)');
});

cas('la route du jeton de lecture', () => {
  assert.equal(P.tokenPath(894, 7), '/api/v3/threads/894/attachments/7/token');
  assert.equal(P.attachmentPath(894, 7), '/api/v3/threads/894/attachments/7');
});

cas('une vidéo jointe se groupe comme les autres pièces', () => {
  const m = (id, type) => ({ id, kind: 'message', attachment: { id, type, name: 'v.mp4', size: 10 },
    thread_id: 1, created_at: '2026-11-03T17:00:00Z', author: { handle: 'a', session_id: 1 } });
  assert.equal(P.singleAttachment(m(1, 'video/mp4')), true);
  assert.equal(P.continuationOf(m(1, 'video/mp4'), m(2, 'video/mp4')), true);
});

console.log(`${n - echecs}/${n} cas`);
process.exit(echecs ? 1 : 0);
