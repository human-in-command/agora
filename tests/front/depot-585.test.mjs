// Pure unit tests: a file deposited directly into a review deck — its route, what is
// refused before sending, the server refusals said plainly, the progress of a
// multi-file upload, the grouped line of the thread ("X a ajouté N fichiers à « T »")
// and the refusal to delete a file filed in a document.
//
// COMMAND (from the repository root):
//   node --test tests/front/depot-585.test.mjs

import test from 'node:test';
import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const js = (nom) => fileURLToPath(new URL(`../../sentinel_agora/v2/static/js/${nom}`, import.meta.url));
const T = await import(js('decks-pure.js'));
const D = await import(js('documents-pure.js'));

const erreur = (status, body) => ({ status, body });

test('la route : nom encodé, légende repliée, absente quand vide', () => {
  assert.equal(T.fileDepositPath(143, 4, 'plan v2.png', ''),
    '/api/v3/ui/threads/143/decks/4/files?name=plan%20v2.png');
  assert.equal(T.fileDepositPath(143, 4, 'a.png', '  Vue   de face \n'),
    '/api/v3/ui/threads/143/decks/4/files?name=a.png&caption=Vue%20de%20face');
});

test('avant l’envoi : type, taille, vide ; un fichier admis passe', () => {
  assert.equal(T.refusalBeforeDeposit({ name: 'a.png', type: 'image/png', size: 10 }), null);
  assert.equal(T.refusalBeforeDeposit({ name: 'devis.docx', type: '', size: 10 }), null); // the server decides
  // every type is sent; the server makes a generic file of it.
  assert.equal(T.refusalBeforeDeposit({ name: 'film.mp4', type: 'video/mp4', size: 10 }), null);
  assert.match(T.refusalBeforeDeposit({ name: 'gros.png', type: 'image/png', size: 101 * 1024 * 1024 }),
    /^gros\.png fait 101 Mo : un fichier est limité à 100 Mo/);
  assert.equal(T.refusalBeforeDeposit({ name: 'v.png', type: 'image/png', size: 0 }), 'v.png est vide : rien à ajouter.');
});

test('les refus du serveur, en clair, par fichier', () => {
  // An older server still refused the type.
  assert.match(T.depositRefusal(erreur(415, { error: 'type_refuse' }), 'x.bin'), /^x\.bin : ce type de fichier n’est pas accepté/);
  assert.match(T.depositRefusal(erreur(413, { error: 'attachment_too_large' }), 'g.png', 120 * 1024 * 1024), /g\.png fait 120 Mo/);
  assert.match(T.depositRefusal(erreur(413, { error: 'attachment_too_large' }), 'g.png'), /g\.png est trop gros/);
  // a size under the known ceiling is not said (it would contradict the refusal)
  assert.match(T.depositRefusal(erreur(413, { error: 'attachment_too_large' }), 'g.png', 200 * 1024), /^g\.png est trop gros : un fichier est limité à 100 Mo/);
  assert.equal(T.depositRefusal(erreur(422, { error: 'empty_attachment' }), 'v.png'), 'v.png est vide : rien à ajouter.');
  assert.match(T.depositRefusal(erreur(422, { error: 'invalid_field', fields: [{ name: 'caption' }] }), 'a.png'),
    /la légende est trop longue \(500 caractères au plus\)/);
  assert.match(T.depositRefusal(erreur(422, { error: 'invalid_field', fields: [{ name: 'name' }] }), 'a.png'), /son nom n’est pas accepté/);
  assert.match(T.depositRefusal(erreur(404, { error: 'not_found' }), 'a.png'), /introuvable ou inaccessible/);
  assert.match(T.depositRefusal(erreur(409, { error: 'thread_closed' }), 'a.png'), /le fil est fermé/);
  assert.match(T.depositRefusal(erreur(0, { error: 'reseau' }), 'a.png'), /Agora ne répond pas/);
  assert.match(T.depositRefusal(erreur(422, { error: 'secret_refuse' }), 'a.png'), /ressemble à un secret/);
  // an unexpected refusal keeps the server's reason
  assert.equal(T.depositRefusal(erreur(500, { error: 'x', why: 'Panne.' }), 'a.png'), 'a.png n’a pas été ajouté : Panne.');
});

test('la progression : à ajouter, en cours, fini, avec refus', () => {
  const l = (...etats) => etats.map((e, i) => ({ etat: e, nom: `f${i}.png` }));
  assert.equal(T.progression(l('attente', 'attente', 'attente')).texte, '3 fichiers à ajouter');
  assert.equal(T.progression(l('ok', 'envoi', 'attente')).texte, '1 / 3 envoyé — envoi de f1.png…');
  assert.equal(T.progression(l('ok', 'ok', 'envoi')).texte, '2 / 3 envoyés — envoi de f2.png…');
  const fini = T.progression(l('ok', 'ok', 'ok'));
  assert.equal(fini.texte, '3 fichiers ajoutés à l’assemblage');
  assert.equal(fini.fini, true);
  assert.equal(T.progression(l('ok')).texte, '1 fichier ajouté à l’assemblage');
  assert.equal(T.progression(l('ok', 'refus', 'ok')).texte, '2 fichiers ajoutés à l’assemblage, 1 refusé');
  assert.equal(T.progression(l('refus', 'refus')).texte, 'Aucun fichier ajouté, 2 refusés');
  assert.equal(T.progression(l('ok', 'attente')).texte, '1 / 2 envoyé · 1 fichier à ajouter');
  // a refusal before sending does not enter "n / N envoyés"
  const avant = [{ etat: 'refus', avant: true, nom: 'v.mp4' }, { etat: 'attente', nom: 'a.png' }];
  assert.equal(T.progression(avant).texte, '1 fichier à ajouter · 1 refusé');
  assert.equal(T.progression([avant[0]]).texte, '1 fichier refusé');
  assert.equal(T.progression([avant[0]]).fini, false);
  assert.equal(T.progression([avant[0], { etat: 'ok', nom: 'a.png' }]).texte, '1 fichier ajouté à l’assemblage, 1 refusé');
  assert.equal(T.addLabel(1), 'Ajouter le fichier à l’assemblage');
  assert.equal(T.addLabel(3), 'Ajouter 3 fichiers à l’assemblage');
});

const ligne = (data, extra = {}) => ({ id: 9536, thread_id: 143, kind: 'system', event: 'document',
  content: 'texte du serveur', created_at: '2026-10-09T21:36:00Z', event_data: data, ...extra });

test('la ligne regroupée : reconnue, cliquable vers le document de travail', () => {
  const m = ligne({ par: 'agent', qui: 'expert-agora#k3', titre: 'Maquettes', document: 1, fichiers: 2,
    blocs: [76, 77], dernier: '2026-10-09T21:36:30Z' });
  assert.equal(T.isFilesLine(m), true);
  assert.equal(T.isDeckLine(m), true); // leads to the document, like its opening
  assert.equal(D.isDepositLine(m), false); // not a deposited Markdown document
  assert.equal(T.lineDocument(m, []), 1);
  // the opening and the deposit of a document are not this line
  assert.equal(T.isFilesLine(ligne({ travail: true, titre: 'Maquettes', qui: 'x', document: 1 })), false);
  assert.equal(D.isDepositLine(ligne({ titre: 'Notes', qui: 'x' })), true);
});

test('les lignes regroupées encore extensibles se relisent', () => {
  const t0 = Date.parse('2026-10-09T21:40:00Z');
  const recente = ligne({ titre: 'M', qui: 'x', document: 1, fichiers: 2, blocs: [1, 2], dernier: '2026-10-09T21:38:00Z' });
  const vieille = ligne({ titre: 'M', qui: 'x', document: 1, fichiers: 1, blocs: [3], dernier: '2026-10-09T21:20:00Z' }, { id: 9000 });
  const autre = ligne({ travail: true, titre: 'M', qui: 'x', document: 1 }, { id: 9001, created_at: '2026-10-09T21:39:00Z' });
  assert.deepEqual(T.linesToReread([recente, vieille, autre], t0), [9536]);
});

test('un fichier rangé dans un document ne se supprime pas ; le 409 se dit en clair', () => {
  assert.equal(D.deletable({ genre: 'image', id: 80, message_id: null }), false);
  assert.equal(D.deletable({ genre: 'pdf', id: 81 }), false);
  assert.equal(D.deletable({ genre: 'image', id: 82, message_id: 9400 }), true);
  assert.equal(D.deletable({ genre: 'texte', id: 3 }), true);
  const e = erreur(409, { error: 'document_attachment' });
  assert.equal(D.deletionRefusal(e, 'Maquettes'), 'Ce fichier appartient à l’assemblage « Maquettes » : archiver son bloc dans l’assemblage.');
  assert.match(D.deletionRefusal(e), /appartient à un assemblage/);
  assert.equal(D.deletionRefusal(erreur(409, { error: 'autre' })), null);
});
