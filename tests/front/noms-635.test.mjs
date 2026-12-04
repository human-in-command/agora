// Pure unit tests: the names. A document is a lone file (a deposited Markdown); a
// review deck is made of blocks, to decide or with more than one block. Only the
// words read change. Neither DOM nor network.
//
// COMMAND (from the repository root):
//   node tests/front/noms-635.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const js = (f) => fileURLToPath(new URL(`../../sentinel_agora/v2/static/js/${f}`, import.meta.url));
const D = await import(js('documents-pure.js'));
const T = await import(js('decks-pure.js'));
const V = await import(js('all-documents-pure.js'));
const P = await import(js('for-you-pure.js'));

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

cas('à trancher, ou plus d’un bloc : un assemblage ; un dépôt Markdown : un document', () => {
  assert.equal(D.readKind({ id: 145, nature: 'decide', block_count: 1 }), 'assemblage');
  assert.equal(D.readKind({ id: 140, nature: 'read', block_count: 6 }), 'assemblage');
  assert.equal(D.readKind({ id: 141, nature: 'read', block_count: 1 }), 'document');
  assert.equal(D.readKind({ id: 9, nature: 'read', block_count: 0 }), 'document');
  // a line of the thread card: `blocks` carries the count
  assert.equal(D.readKind({ genre: 'travail', nature: 'read', blocks: 2 }), 'assemblage');
  assert.equal(D.readKind({ genre: 'travail', nature: 'read', blocks: 1 }), 'document');
  // server from before `nature`: a deck is to decide, a Markdown is read
  assert.equal(D.readKind({ genre: 'travail', blocks: 1 }), 'assemblage');
  assert.equal(D.readKind({ genre: 'texte' }), 'document');
  // an item of the Documents view only has its nature
  assert.equal(D.readKind({ nature: 'decide' }), 'assemblage');
  assert.equal(D.readKind({ nature: 'read' }), 'document');
  assert.equal(D.readKind(null), 'document');
});

cas('les articles suivent le nom, les accords restent (deux masculins)', () => {
  const a = D.wordsOf({ nature: 'decide' });
  const d = D.wordsOf({ nature: 'read', block_count: 1 });
  assert.deepEqual([a.ce, a.Ce, a.le, a.du, a.au, a.Nom], ['cet assemblage', 'Cet assemblage', 'l’assemblage',
    'de l’assemblage', 'à l’assemblage', 'Assemblage']);
  assert.deepEqual([d.ce, d.Ce, d.le, d.du, d.au, d.Nom], ['ce document', 'Ce document', 'le document',
    'du document', 'au document', 'Document']);
});

cas('le signe dit ce qu’on lit dans son infobulle', () => {
  assert.equal(D.documentSign('decide', 2).aide, 'assemblage à trancher, 2 blocs à voir');
  assert.equal(D.documentSign('read').aide, 'document à lire');
  assert.equal(D.documentSign('read', null, null, 'assemblage').aide, 'assemblage à lire');
  assert.equal(D.documentSign('read', null, { seen_at: '2026-10-10T10:00:00Z' }, 'assemblage').aide,
    'assemblage lu, rien de neuf depuis');
  assert.equal(D.lineHelp({ genre: 'travail', titre: 'Vague 2', nature: 'read', blocks: 6 }), 'Vague 2 — assemblage à lire');
  assert.equal(D.lineHelp({ genre: 'travail', titre: 'Plan', nature: 'read', blocks: 1 }), 'Plan — document à lire');
});

cas('les comptes séparent assemblages et documents', () => {
  assert.equal(P.remainderSummary({ assemblages: 1, documents: 2, fils: 3 }),
    '1 assemblage modifié · 2 documents modifiés · 3 fils');
});

cas('la vue Documents marque chaque ligne, le vide nomme les deux', () => {
  const t = V.line({ id: 5, thread_id: 152, title: 'Arbitrage', thread_subject: 'Alien', nature: 'decide', to_review: 5 });
  const l = V.line({ id: 141, thread_id: 140, title: 'Plan', thread_subject: 'Refonte', nature: 'read' });
  assert.equal(t.genre, 'assemblage');
  assert.equal(l.genre, 'document');
  assert.equal(t.aide, 'assemblage à trancher, 5 blocs à voir');
  assert.equal(V.emptyLabel({}), 'Aucun assemblage ni document.');
});

cas('la vue Documents : `blocks` fait d’un dépôt à plusieurs blocs un assemblage', () => {
  const item = { id: 140, thread_id: 140, title: 'Vague 2', thread_subject: 'Refonte', nature: 'read' };
  const vague = V.line({ ...item, blocks: 6 });
  assert.equal(vague.genre, 'assemblage');
  assert.equal(vague.aide, 'assemblage à lire');
  assert.equal(vague.lecture, true);
  assert.equal(V.line({ ...item, blocks: 1 }).genre, 'document');
  assert.equal(V.line({ ...item, blocks: 0 }).genre, 'document');
  // without the field (older server): the nature alone, as today
  assert.equal(V.line(item).genre, 'document');
  assert.equal(V.line({ ...item, blocks: null }).aide, 'document à lire');
  assert.equal(V.line({ ...item, nature: 'decide', blocks: 1 }).genre, 'assemblage');
});

cas('Pour toi : un document de l’API (même item que la vue Documents) suit `blocks`', () => {
  const vague = { id: 140, thread_id: 140, title: 'Vague 2', nature: 'read', blocks: 6 };
  const plan = { id: 141, thread_id: 140, title: 'Plan', nature: 'read', blocks: 1 };
  assert.equal(D.wordsOf(vague).nom, 'assemblage');
  assert.equal(D.wordsOf(plan).nom, 'document');
  // without the field: the nature alone, as today
  const { blocks, ...sans } = vague;
  assert.equal(D.wordsOf(sans).nom, 'document');
});

cas('les refus nomment ce qu’on écrit', () => {
  const e = { status: 409, body: { error: 'document_archived' } };
  assert.equal(D.archivedDocumentMessage(e), 'Ce document est archivé. Restaure-le pour y écrire.');
  assert.equal(D.archivedDocumentMessage(e, D.WORDS.assemblage), 'Cet assemblage est archivé. Restaure-le pour y écrire.');
  assert.equal(T.proposalRefusal(e, D.WORDS.document), 'Ce document est archivé : restaure-le pour l’écrire.');
  assert.equal(T.proposalRefusal({ status: 409, body: { error: 'thread_closed' } }), 'Le fil est fermé : l’assemblage ne s’écrit plus.');
  assert.equal(T.filingRefusal({ status: 409, body: { error: 'document_archived' } }),
    'Cet assemblage est archivé : restaure-le pour le ranger.');
  assert.match(T.depositRefusal(e, 'photo.png'), /cet assemblage est archivé/);
});

console.log(`${n - echecs}/${n} cas`);
process.exit(echecs ? 1 : 0);
