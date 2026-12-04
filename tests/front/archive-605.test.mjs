// Pure unit tests: archiving a whole document. The card hides archived ones, the
// system line is not a deposit, the 409 `document_archive` is said plainly.
// Neither DOM nor network.
//
// COMMAND (from the repository root):
//   node tests/front/archive-605.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const js = (f) => fileURLToPath(new URL(`../../sentinel_agora/v2/static/js/${f}`, import.meta.url));
const D = await import(js('documents-pure.js'));
const T = await import(js('decks-pure.js'));

const doc = (id, extra = {}) => ({ id, title: `doc ${id}`, created_at: '2026-10-01T10:00:00Z',
  author: { name: 'a' }, ...extra });
const trv = (id, extra = {}) => ({ id, title: `travail ${id}`, created_at: '2026-10-01T10:00:00Z',
  modified_at: '2026-10-02T10:00:00Z', block_count: 3, owner: { name: 'agent' }, ...extra });
const ligne = (data) => ({ kind: 'system', event: 'document', event_data: data, content: 'brut' });

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

cas('le bandeau et la route', () => {
  assert.equal(D.archiveBannerLabel('Clara', '10/10 02:14'), 'Archivé par Clara, le 10/10 02:14');
  assert.equal(D.archiveBannerLabel(null, '—'), 'Archivé par quelqu’un, le —');
  assert.equal(D.archivePath(88, 'texte', 41, 'archive'), '/api/v3/ui/threads/88/documents/41/archive');
  assert.equal(D.archivePath(140, 'travail', 6, 'restore'), '/api/v3/ui/threads/140/decks/6/restore');
});

cas('la ligne d’archive n’est pas un dépôt', () => {
  const md = ligne({ archive_doc: 'archiver', titre: 'Notes', qui: 'Clara', document: 41 });
  const tr = ligne({ archive_doc: 'restaurer', titre: 'Plan', qui: 'Expert', document: 6, travail: true });
  assert.equal(D.isArchiveLine(md), true);
  assert.equal(D.isArchiveLine(tr), true);
  assert.equal(D.isDepositLine(md), false);
  assert.equal(T.isDeckLine(tr), false);
  assert.equal(D.isDepositLine(ligne({ titre: 'Notes', qui: 'Clara' })), true);
  assert.equal(T.isDeckLine(ligne({ titre: 'Plan', travail: true, qui: 'Expert' })), true);
  assert.equal(D.isArchiveLine(ligne({ titre: 'Notes', archive_doc: 'autre' })), false);
});

cas('le 409 document_archive se dit en clair, un autre refus non', () => {
  const e = { status: 409, body: { error: 'document_archived' } };
  assert.equal(D.archivedDocumentMessage(e), 'Ce document est archivé. Restaure-le pour y écrire.');
  assert.equal(D.archivedDocumentMessage({ status: 409, body: { error: 'thread_closed' } }), null);
  assert.equal(D.archivedDocumentMessage({ status: 404, body: { error: 'document_archived' } }), null);
  assert.match(T.depositRefusal(e, 'photo.png'), /archivé/);
  assert.match(T.depositRefusal(e, 'photo.png'), /Restaure/);
});

console.log(`${n - echecs}/${n} cas`);
process.exit(echecs ? 1 : 0);
