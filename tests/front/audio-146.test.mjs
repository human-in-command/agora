// Pure unit tests: attached audio is recognized and played in the thread. Accepted
// types and their extensions, rendering of an audio attachment (player, no preview
// requested from the server), kind of a pending file (browser announcement or
// extension, never for an ADTS .aac), labels of the line and the carrier, route of
// the playback token. The server remains the judge of the type on the bytes:
// test_audio_146.py.
//
// COMMAND (from the repository root):
//   node tests/front/audio-146.test.mjs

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

cas('l’audio a ses types et ses extensions', () => {
  assert.deepEqual(P.TYPES['audio/mpeg'], ['mp3']);
  assert.deepEqual(P.TYPES['audio/wav'], ['wav']);
  assert.deepEqual(P.TYPES['audio/mp4'], ['m4a', 'm4b']);
  assert.deepEqual(P.TYPES['audio/ogg'], ['ogg', 'oga', 'opus']);
  assert.deepEqual(P.TYPES['audio/flac'], ['flac']);
});

cas('le rendu d’une pièce audio : un lecteur, pas d’aperçu', () => {
  for (const type of ['audio/mpeg', 'audio/wav', 'audio/mp4', 'audio/ogg', 'audio/flac']) {
    assert.equal(P.rendered({ type }), 'audio', type);
    assert.equal(P.lineKind({ type }), 'audio', type);
    assert.equal(P.hasPreview({ type }), false, `${type} : aucun aperçu à demander`);
  }
  assert.equal(P.hasPreview({ type: 'application/pdf' }), true);
  assert.equal(P.rendered({ type: P.GENERIC }), 'fichier');
});

cas('le genre d’un fichier en attente d’envoi', () => {
  assert.equal(P.fileKind({ name: 'voix.mp3', type: 'audio/mpeg' }), 'audio');
  assert.equal(P.fileKind({ name: 'voix.mp3', type: '' }), 'audio');
  assert.equal(P.fileKind({ name: 'enregistrement.m4a', type: 'audio/mp4' }), 'audio');
  assert.equal(P.fileKind({ name: 'son.opus', type: '' }), 'audio');
  assert.equal(P.fileKind({ name: 'piste.FLAC', type: '' }), 'audio');
  assert.equal(P.fileKind({ name: 'son.wav', type: 'audio/x-wav' }), 'audio');
  // The server does not recognize a bare ADTS: no player promised.
  assert.equal(P.fileKind({ name: 'son.aac', type: '' }), 'fichier');
  // a .txt is text, read in the thread.
  assert.equal(P.fileKind({ name: 'note.txt', type: '' }), 'texte');
});

cas('le type court d’un audio', () => {
  assert.equal(P.brief('audio/mpeg'), 'audio MP3');
  assert.equal(P.brief('audio/mp4'), 'audio M4A');
  assert.equal(P.brief('audio/ogg'), 'audio OGG');
  assert.equal(P.brief('application/pdf'), 'PDF');
  assert.equal(P.brief('audio/x-aac'), 'audio/x-aac');
});

cas('le libellé d’une pièce audio', () => {
  assert.equal(P.label({ name: 'voix.mp3', size: 503_085, type: 'audio/mpeg' }),
    'voix.mp3 · 491 Ko · audio MP3');
});

cas('la ligne du fil dit « audio »', () => {
  assert.equal(P.lineHead([{ type: 'audio/mpeg' }]), '1 audio');
  assert.equal(P.lineHead([{ type: 'audio/mpeg' }, { type: 'audio/ogg' }]), '2 audios');
  assert.equal(P.lineLabel([{ name: 'a.mp3', type: 'audio/mpeg' },
    { name: 'b.opus', type: 'audio/ogg' }]), '2 audios : a.mp3, b.opus');
});

cas('le porteur lu dit « Audio : … »', () => {
  const texte = '1 pièce jointe : voix.mp3 (491 Ko, audio/mpeg) — `agora piece 906 834`';
  assert.equal(P.readCarrier(texte).type, 'audio/mpeg');
  assert.equal(P.carrierSummary(texte), 'Audio : voix.mp3 (491 Ko)');
  assert.equal(P.carrierSummary('1 pièce jointe : p.png (1 Ko, image/png) — `agora piece 1 1`'),
    'Image : p.png (1 Ko)');
  assert.equal(P.carrierSummary('1 pièce jointe : clip.mp4 (3,2 Mo, video/mp4) — `agora piece 894 7`'),
    'Vidéo : clip.mp4 (3,2 Mo)');
});

cas('la route du jeton de lecture est la même que la vidéo', () => {
  assert.equal(P.tokenPath(906, 834), '/api/v3/threads/906/attachments/834/token');
  assert.equal(P.attachmentPath(906, 834), '/api/v3/threads/906/attachments/834');
});

cas('un audio joint se groupe comme les autres pièces', () => {
  const m = (id, type) => ({ id, kind: 'message', attachment: { id, type, name: 'v.mp3', size: 10 },
    thread_id: 1, created_at: '2026-11-03T18:00:00Z', author: { handle: 'a', session_id: 1 } });
  assert.equal(P.singleAttachment(m(1, 'audio/mpeg')), true);
  assert.equal(P.continuationOf(m(1, 'audio/mpeg'), m(2, 'audio/ogg')), true);
});

console.log(`${n - echecs}/${n} cas`);
process.exit(echecs ? 1 : 0);
