// Pure unit tests: documents, step 1 — display fixed without touching the model. A
// single vocabulary on screen (document, image, file); review decks counted with the
// documents; the "Document … déposé" line finds its document; the agents' line
// (`agora piece …`) is no longer shown to the human; an excerpt of For You reads
// without ** nor `; the viewer opened from a document only browses its images, titled
// with the caption. The single card of the rail and the layer of the thread replace
// the cards per type and the full-screen view (tests/front/docs-fil-598.test.mjs).
//
// COMMAND (from the repository root):
//   node tests/front/documents-584.test.mjs

import test from 'node:test';
import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const js = (f) => fileURLToPath(new URL(`../../sentinel_agora/v2/static/js/${f}`, import.meta.url));
const D = await import(js('documents-pure.js'));
const P = await import(js('attachments-pure.js'));
const PT = await import(js('for-you-pure.js'));
const T = await import(js('decks-pure.js'));
const V = await import(js('viewer-pure.js'));

const doc = (id, created_at, title = `doc ${id}`) => ({ id, title, created_at, author: { name: 'a' } });
const pj = (id, created_at, type = 'image/png', nom = `p${id}.png`) => ({
  id, nom, type, taille: 2048, created_at, message_id: id + 1000, author: { name: 'h' } });
const trv = (id, modified_at, title = `travail ${id}`) => ({ id, title, created_at: '2026-10-01T10:00:00Z',
  modified_at, block_count: 9, owner: { name: 'agent' } });

// -- vocabulary --------------------------------------------------------------------------

test('lexique : un document de travail se dit « à trancher », un Markdown « à lire »', () => {
  assert.equal(D.sign({ genre: 'travail' }), 'à trancher');
  assert.equal(D.sign({ genre: 'texte' }), 'à lire');
  assert.equal(D.lineAccount({ genre: 'travail', blocks: 9 }, 2), '9 blocs · 2 remarques');
  assert.equal(D.lineAccount({ genre: 'travail', blocks: 1 }, 0), '1 bloc · 0 remarque');
  assert.equal(D.lineAccount({ genre: 'texte' }, 0), '0 remarque');
});

test('lexique : ni « pièce » ni « dépôt » pour une image ou un fichier', () => {
  assert.equal(D.deleteLabel({ genre: 'image' }), 'Supprimer l’image');
  assert.equal(D.deleteLabel({ genre: 'pdf' }), 'Supprimer le fichier');
  assert.equal(D.deleteLabel({ genre: 'texte' }), 'Supprimer le document');
  assert.doesNotMatch(D.deletionQuestion({ genre: 'zip', titre: 'a.zip' }), /pièce/);
  assert.match(D.deletionQuestion({ genre: 'image', titre: 'a.png' }), /cette image « a\.png »/);
  for (const [, l] of T.filtersOf()) assert.doesNotMatch(l, /[Cc]apture/);
  assert.equal(T.filtersOf().find(([c]) => c === 'captures')[1], 'Fichiers');
  assert.doesNotMatch(P.refusalBeforeSend({ name: 'gros.png', type: 'image/png', size: 101 * 1024 * 1024 }), /pièce|capture/);
});

// -- review decks counted ------------------------------------------------------------------

test('fusion : les documents de travail entrent dans la carte, date de modification', () => {
  const l = D.merge([doc(1, '2026-10-09T10:00:00Z')], [pj(2, '2026-10-09T11:00:00Z')],
    [trv(3, '2026-10-09T12:00:00Z')]);
  // attachments have their own line, at the bottom of the card.
  assert.deepEqual(l.map((x) => x.cle), ['t3', 'd1']);
  const t = l[0];
  assert.equal(t.genre, 'travail');
  assert.equal(t.titre, 'travail 3');
  assert.equal(t.blocks, 9);
  // without decks, nothing changes
  assert.equal(D.merge([doc(1, 'a')], null).length, 1);
});

test('la carte du rail et le saut du téléphone comptent les documents, jamais les images', () => {
  const l = D.merge([], [pj(1, '2026-10-09T11:00:00Z'), pj(2, '2026-10-09T11:01:00Z')],
    [trv(5, '2026-10-09T09:00:00Z')]);
  const c = D.documentsCard(l);
  assert.equal(c.compte, 1);
  assert.deepEqual(c.montrees.map((x) => x.cle), ['t5']);
  assert.equal(D.jumpLabel(1, 2, 1), 'Documents · 1');
  assert.equal(D.jumpLabel(0, 56), 'Fichiers (56)');
  assert.equal(D.filesLabel(56), '56 fichiers échangés dans le fil');
});

// -- the "Document … déposé" line ------------------------------------------------------------

const ligne = (data, created_at = '2026-10-09T21:00:00Z') => ({ id: 9405, kind: 'system', event: 'document',
  event_data: data, created_at, content: 'Document « X » déposé par agent' });

test('ligne de dépôt : reconnue, mais ni l’ouverture d’un document de travail ni une suppression', () => {
  assert.equal(D.isDepositLine(ligne({ par: 'agent', qui: 'a', titre: 'X' })), true);
  assert.equal(D.isDepositLine(ligne({ titre: 'X', travail: true })), false);
  assert.equal(D.isDepositLine(ligne({ titre: 'X', supprime: true })), false);
  assert.equal(D.isDepositLine({ kind: 'agent', event: 'document', event_data: { titre: 'X' } }), false);
  assert.equal(D.isDepositLine(null), false);
});

test('ligne de dépôt : son document par le titre et l’heure ; un numéro porté l’emporte', () => {
  const docs = [
    { id: 70, title: 'X', created_at: '2026-10-08T10:00:00Z' },
    { id: 72, title: 'X', created_at: '2026-10-09T21:00:00Z' },
    { id: 75, title: 'X', created_at: '2026-10-09T23:00:00Z' },
    { id: 71, title: 'Y', created_at: '2026-10-09T21:00:00Z' },
  ];
  assert.equal(D.depositDocument(ligne({ titre: 'X' }), docs), 72);
  // different time: the last one with the same title deposited before the line
  assert.equal(D.depositDocument(ligne({ titre: 'X' }, '2026-10-09T22:00:00Z'), docs), 72);
  assert.equal(D.depositDocument(ligne({ titre: 'X', document: 75 }), docs), 75);
  assert.equal(D.depositDocument(ligne({ titre: 'Z' }), docs), null);
  assert.equal(D.depositDocument(ligne({ titre: 'X' }, '2026-10-01T00:00:00Z'), docs), null);
});

// -- the agents' line -----------------------------------------------------------------------

const PORTEUR = '1 pièce jointe : P1-accueil.png (277 Ko, image/png) — `agora piece 140 79`';

test('message porteur : la ligne des agents se reconnaît et se retire', () => {
  assert.deepEqual(P.readCarrier(PORTEUR), { nom: 'P1-accueil.png', taille: '277 Ko', type: 'image/png', fil: 140, piece: 79 });
  assert.deepEqual(P.readCarrier('1 pièce jointe : a (b).zip (archive ZIP, 1,5 Mo, application/zip) — `agora piece 3 4`'),
    { nom: 'a (b).zip', taille: '1,5 Mo', type: 'application/zip', fil: 3, piece: 4 });
  assert.equal(P.readCarrier('bonjour'), null);
  assert.equal(P.noCarrierText(PORTEUR), '');
  assert.equal(P.noCarrierText(`${PORTEUR}\n\nVoici la maquette.`), 'Voici la maquette.');
  assert.equal(P.noCarrierText('rien à voir'), 'rien à voir');
});

test('message porteur : son résumé lisible, image ou fichier', () => {
  assert.equal(P.carrierSummary(PORTEUR), 'Image : P1-accueil.png (277 Ko)');
  assert.equal(P.carrierSummary('1 pièce jointe : r.pdf (2 Ko, application/pdf) — `agora piece 1 2`'), 'Fichier : r.pdf (2 Ko)');
  // cut by the limit of an excerpt: the name stays, the command goes
  assert.equal(P.carrierSummary('1 pièce jointe : un-nom-tres-long.png (277 Ko, image/png) — `agora pi'),
    'Image : un-nom-tres-long.png (277 Ko)');
  assert.equal(P.carrierSummary('autre chose'), null);
});

// -- For You ---------------------------------------------------------------------------------

test('extrait de Pour toi : ni ** ni ` ni ligne des agents', () => {
  assert.equal(PT.readableExcerpt('**En ligne ce soir**, un `rechargement` suffit'), 'En ligne ce soir, un rechargement suffit');
  assert.equal(PT.readableExcerpt('**Premier essai** : la session est bien **déclarée** (session 226'),
    'Premier essai : la session est bien déclarée (session 226');
  // cut in the middle of a bold: the orphan mark goes too
  assert.equal(PT.readableExcerpt('Voici **la suite cou'), 'Voici la suite cou');
  assert.equal(PT.readableExcerpt('## Titre\n- un\n- deux'), 'Titre · un · deux');
  assert.equal(PT.readableExcerpt('voir [le ticket](https://exemple.invalid/x) et *ça*'), 'voir le ticket et ça');
  assert.equal(PT.readableExcerpt('snake_case_reste'), 'snake_case_reste');
  assert.equal(PT.readableExcerpt(PORTEUR), 'Image : P1-accueil.png (277 Ko)');
  assert.equal(PT.readableExcerpt(''), '');
  assert.equal(PT.readableExcerpt(null), '');
});

// -- viewer opened from a document ----------------------------------------------------------

const bloc = (id, extra = {}) => ({ id, type: 'attachment', archived: false, caption: `légende ${id}`, created_at: 't', author: { name: 'a' },
  attachment: { id: id + 100, name: `f${id}.png`, type: 'image/png', size: 1, deleted: false }, ...extra });

test('visionneuse d’un document : ses images seulement, dans l’ordre, titrées à la légende', () => {
  const blocs = [bloc(1), { id: 2, type: 'text', content: 'x' }, bloc(3, { caption: null }),
    bloc(4, { attachment: { id: 104, name: 'r.pdf', type: 'application/pdf' } }),
    bloc(5, { attachment: { id: 105, name: 'f5.png', type: 'image/png', deleted: true } }), bloc(6, { attachment: { id: 101, name: 'f1.png', type: 'image/png' } })];
  const imgs = T.documentImages(blocs);
  assert.deepEqual(imgs.map((x) => [x.bloc, x.id]), [[1, 101], [3, 103], [6, 101]]);
  assert.equal(V.imageTitle(imgs[0]), 'légende 1');
  assert.equal(V.imageTitle(imgs[1]), 'f3.png');
  // the same image filed twice: we start from the clicked block, not from the first
  assert.equal(T.imageRank(imgs, 6), 2);
  assert.equal(T.imageRank(imgs, 99), 0);
  assert.equal(V.counter(T.imageRank(imgs, 6), imgs.length), '3 / 3');
});
