// Pure unit tests: attached text is recognized and read in the thread, escaped. Types
// and rendering (reader, no preview requested from the server), kind of a pending file
// (browser announcement or extension — a .html goes through: it will be read as text,
// never rendered as a page), the Markdown choice from the name (a rendering, never a
// type), labels of the line and the carrier. The server remains the judge of the type
// on the bytes: test_texte_146.py.
//
// COMMAND (from the repository root):
//   node tests/front/texte-146.test.mjs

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

cas('le texte a son type, sans extension ajoutée', () => {
  assert.deepEqual(P.TYPES['text/plain'], []);
});

cas('le rendu d’une pièce texte : lue, pas d’aperçu', () => {
  assert.equal(P.rendered({ type: 'text/plain' }), 'texte');
  assert.equal(P.lineKind({ type: 'text/plain' }), 'texte');
  assert.equal(P.hasPreview({ type: 'text/plain' }), false);
  assert.equal(P.hasPreview({ type: 'application/pdf' }), true);
  assert.equal(P.rendered({ type: P.GENERIC }), 'fichier');
});

cas('le genre d’un fichier en attente d’envoi', () => {
  assert.equal(P.fileKind({ name: 'notes.md', type: 'text/markdown' }), 'texte');
  assert.equal(P.fileKind({ name: 'cap.mjs', type: 'text/javascript' }), 'texte');
  assert.equal(P.fileKind({ name: 'page.html', type: 'text/html' }), 'texte');
  assert.equal(P.fileKind({ name: 'notes.md', type: '' }), 'texte');
  assert.equal(P.fileKind({ name: 'variante.patch', type: '' }), 'texte');
  // A Makefile without a dot: the chip promises nothing, the server will read the bytes.
  assert.equal(P.fileKind({ name: 'Makefile', type: '' }), 'fichier');
  // A binary: no reading promised.
  assert.equal(P.fileKind({ name: 'divers.bin', type: '' }), 'fichier');
});

cas('estMarkdown : le nom choisit un rendu, jamais un type', () => {
  assert.equal(P.isMarkdown('notes.md'), true);
  assert.equal(P.isMarkdown('NOTES.MARKDOWN'), true);
  assert.equal(P.isMarkdown('cap.mjs'), false);
  assert.equal(P.isMarkdown('notesmd'), false);
  assert.equal(P.isMarkdown(''), false);
});

cas('le type court et le libellé', () => {
  assert.equal(P.brief('text/plain'), 'texte');
  assert.equal(P.label({ name: 'notes.md', size: 27_232, type: 'text/plain' }),
    'notes.md · 27 Ko · texte');
});

cas('la ligne du fil dit « texte »', () => {
  assert.equal(P.lineHead([{ type: 'text/plain' }]), '1 texte');
  assert.equal(P.lineHead([{ type: 'text/plain' }, { type: 'text/plain' }]), '2 textes');
  assert.equal(P.lineLabel([{ name: 'a.md', type: 'text/plain' },
    { name: 'b.py', type: 'text/plain' }]), '2 textes : a.md, b.py');
});

cas('le porteur lu dit « Texte : … »', () => {
  const texte = '1 pièce jointe : notes.md (27 Ko, text/plain) — `agora piece 906 209`';
  assert.equal(P.readCarrier(texte).type, 'text/plain');
  assert.equal(P.carrierSummary(texte), 'Texte : notes.md (27 Ko)');
  assert.equal(P.carrierSummary('1 pièce jointe : p.png (1 Ko, image/png) — `agora piece 1 1`'),
    'Image : p.png (1 Ko)');
});

cas('un texte joint se groupe comme les autres pièces', () => {
  const m = (id) => ({ id, kind: 'message', attachment: { id, type: 'text/plain', name: 'n.md', size: 10 },
    thread_id: 1, created_at: '2026-11-03T20:00:00Z', author: { handle: 'a', session_id: 1 } });
  assert.equal(P.singleAttachment(m(1)), true);
  assert.equal(P.continuationOf(m(1), m(2)), true);
});

console.log(`${n - echecs}/${n} cas`);
process.exit(echecs ? 1 : 0);
