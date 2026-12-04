// Pure unit tests: the documents of a thread — the single list of documents
// (Markdown and review decks) from newest to oldest, the "Documents" card of the
// rail, deleting a deposit. Exchanged files are no longer card lines (the bottom
// line and the layer grid carry them, tests/front/docs-fil-598.test.mjs).
//
// COMMAND (from the repository root):
//   node tests/front/documents.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const chemin = fileURLToPath(new URL(
  '../../sentinel_agora/v2/static/js/documents-pure.js', import.meta.url));
let D;
try { D = await import(chemin); } catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

const doc = (id, created_at, title = `doc ${id}`) => ({ id, title, created_at, author: { name: 'a' } });
const pj = (id, created_at, type, nom = `p${id}`, taille = 100) => ({
  id, nom, type, taille, created_at, message_id: id + 1000, author: { name: 'clara' } });
const trv = (id, modified_at, title = `travail ${id}`) => ({ id, title, created_at: '2026-10-01T10:00:00Z',
  modified_at, block_count: 4, owner: { name: 'agent' } });

cas('le genre d’une pièce vient de son type', () => {
  assert.equal(D.attachmentKind('image/png'), 'image');
  assert.equal(D.attachmentKind('image/jpeg'), 'image');
  assert.equal(D.attachmentKind('image/webp'), 'image');
  assert.equal(D.attachmentKind('application/pdf'), 'pdf');
  assert.equal(D.attachmentKind('application/zip'), 'zip');
  assert.equal(D.attachmentKind('text/html'), null);
  assert.equal(D.attachmentKind(undefined), null);
});

cas('fusion : une seule liste, du plus récent au plus ancien', () => {
  const l = D.merge(
    [doc(1, '2026-10-01T10:00:00Z'), doc(2, '2026-10-05T10:00:00Z')],
    [pj(7, '2026-10-03T10:00:00Z', 'image/png'), pj(8, '2026-10-09T10:00:00Z', 'application/zip')]);
  // attachments are no longer card lines.
  assert.deepEqual(l.map((x) => x.cle), ['d2', 'd1']);
});

cas('fusion : documents et documents de travail mêlés, à date égale l’id le plus grand', () => {
  const t = '2026-10-05T10:00:00Z';
  const l = D.merge([doc(3, t), doc(5, t)], null, [trv(5, t), trv(9, '2026-10-04T10:00:00Z')]);
  assert.deepEqual(l.map((x) => x.cle), ['d5', 't5', 'd3', 't9']);
});

cas('fusion : listes vides ou absentes, les champs utiles de chaque ligne', () => {
  assert.deepEqual(D.merge([], null), []);
  const [x, d] = D.merge([doc(2, '2026-10-01T10:00:00Z', 'Rapport')], null, [trv(3, '2026-10-02T10:00:00Z')]);
  assert.equal(d.titre, 'Rapport');
  assert.equal(d.taille, undefined);
  assert.equal(x.genre, 'travail');
  assert.equal(x.blocks, 4);
  assert.deepEqual(x.auteur, { name: 'agent' }); // the deck is dated and signed by its owner
});

// -- deleting a deposit (confirmation, interface route) ------------------------------------

cas('suppression : la route de l’interface selon le genre', () => {
  assert.equal(D.deletionPath(88, 'texte', 41), '/api/v3/ui/threads/88/documents/41');
  for (const g of ['image', 'pdf', 'zip']) {
    assert.equal(D.deletionPath(88, g, 13), '/api/v3/ui/threads/88/attachments/13');
  }
});

cas('suppression : la question dit quoi et que c’est définitif', () => {
  const q = D.deletionQuestion({ genre: 'texte', titre: 'Plan' });
  assert.match(q, /« Plan »/);
  assert.match(q, /document/);
  assert.match(q, /définitiv|irréversible/i);
  const p = D.deletionQuestion({ genre: 'pdf', titre: 'devis.pdf' });
  assert.match(p, /fichier/); // no longer "pièce jointe"
  assert.match(p, /« devis\.pdf »/);
});

cas('suppression : libellé de réussite et du bouton', () => {
  assert.equal(D.deleteLabel({ genre: 'texte' }), 'Supprimer le document');
  assert.equal(D.deleteLabel({ genre: 'zip' }), 'Supprimer le fichier');
});

// -- the "Documents" card of the rail ------------------------------------------------------

cas('la carte : les documents du fil, 5 plus récents et « + N autres » — le détail vit dans docs-fil-598.test.mjs', () => {
  const lignes = D.merge(
    [1, 2, 3, 4, 5, 6].map((i) => doc(i, `2026-10-0${i}T10:00:00Z`)), null, [trv(7, '2026-10-07T10:00:00Z')]);
  const c = D.documentsCard(lignes);
  assert.equal(c.compte, 7);
  assert.deepEqual(c.montrees.map((x) => x.cle), ['t7', 'd6', 'd5', 'd4', 'd3']);
  assert.equal(c.autres, 2);
});

console.log(`${n - echecs}/${n} cas`);
process.exit(echecs ? 1 : 0);
