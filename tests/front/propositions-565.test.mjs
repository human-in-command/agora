// Pure unit tests: the proposals on a block — the human's correction (it applies right
// away), an agent's proposal read as a diff then accepted or refused, the history
// that says which version came from a proposal; without a v65 server (neither
// `propositions_ouvertes` nor routes), no proposal action.
//
// COMMAND (from the repository root):
//   node --test tests/front/propositions-565.test.mjs

import test from 'node:test';
import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const T = await import(fileURLToPath(new URL('../../web/js/decks-pure.js', import.meta.url)));

const texte = (id, content, extra = {}) => ({ id, type: 'text', content, status: 'to_review', version: 3, archived: false,
  remarks: [], open_proposals: [], ...extra });
const piece = (id, caption, extra = {}) => ({ id, type: 'attachment', content: null, caption, attachment: { id: 9, name: 'a.png' },
  status: 'to_review', version: 2, archived: false, remarks: [], open_proposals: [], ...extra });

test('un serveur v65 se reconnaît au bloc qui porte `propositions_ouvertes`', () => {
  assert.equal(T.proposable(texte(1, 'x')), true);
  const avant = texte(1, 'x');
  delete avant.open_proposals;
  assert.equal(T.proposable(avant), false);
  assert.deepEqual(T.openOnesOf(avant), []);
  assert.deepEqual(T.openOnesOf(texte(1, 'x', { open_proposals: [15, 'x', 16] })), [15, 16]);
  assert.equal(T.proposable(null), false);
});

test('le compte des propositions d’un document : un entier du serveur, 0 sinon', () => {
  assert.equal(T.documentProposals({ open_proposals: 2 }), 2);
  assert.equal(T.documentProposals({}), 0);
  assert.equal(T.documentProposals(null), 0);
  assert.equal(T.proposalsLabel(1), '1 proposition');
  assert.equal(T.proposalsLabel(3), '3 propositions');
});

test('les routes : celles de l’interface pour écrire, en /api/v3, jamais /v2', () => {
  assert.equal(T.correctPath(140, 412), '/api/v3/ui/threads/140/blocks/412/proposals');
  assert.equal(T.proposalPath(140, 15), '/api/v3/threads/140/proposals/15');
  assert.equal(T.decidePath(140, 15, 'accept'), '/api/v3/ui/threads/140/proposals/15/accept');
  assert.equal(T.decidePath(140, 15, 'reject'), '/api/v3/ui/threads/140/proposals/15/reject');
  assert.equal(T.versionsPath(140, 412), '/api/v3/threads/140/blocks/412/versions');
});

test('ce qui se corrige : le texte d’un bloc ou d’une section, la légende d’une pièce', () => {
  assert.equal(T.correctedField(texte(1, 'x')), 'content');
  assert.equal(T.correctedField({ type: 'section', content: 'T' }), 'content');
  assert.equal(T.correctedField(piece(2, 'L')), 'caption');
  assert.equal(T.isCaptionCorrection(piece(2, 'L')), true);
  assert.equal(T.isCaptionCorrection(texte(1, 'x')), false);
  assert.equal(T.isCaptionCorrection({ type: 'section', content: 'T' }), false);
  assert.equal(T.textToCorrect(piece(2, null)), '');
  assert.equal(T.textToCorrect(texte(1, '## T\nCorps')), '## T\nCorps');
});

test('le corps d’une correction : la version lue, le seul champ changé, le motif s’il est dit', () => {
  const b = texte(412, 'Un texte\n');
  assert.deepEqual(T.correctionBody(b, 'Un texte corrigé\n', '  coquille '),
    { corps: { version: 3, content: 'Un texte corrigé\n', reason: 'coquille' } });
  assert.deepEqual(T.correctionBody(b, 'Autre\r\nligne', ''), { corps: { version: 3, content: 'Autre\nligne' } });
  assert.deepEqual(T.correctionBody(piece(5, 'Avant'), ' Après ', ''), { corps: { version: 2, caption: 'Après' } });
  // an empty caption erases it (the server allows it)
  assert.deepEqual(T.correctionBody(piece(5, 'Avant'), '  ', ''), { corps: { version: 2, caption: '' } });
});

test('une correction refusée d’avance : rien de changé, texte vide, trop long, motif trop long', () => {
  const b = texte(1, 'Pareil');
  assert.match(T.correctionBody(b, ' Pareil \n', '').erreur, /Rien n’a changé/);
  assert.match(T.correctionBody(b, '   ', '').erreur, /vide/);
  assert.match(T.correctionBody(b, 'x'.repeat(T.CONTENT_MAX + 1), '').erreur, /100000/);
  assert.match(T.correctionBody(piece(2, 'a'), 'b'.repeat(T.CAPTION_MAX + 1), '').erreur, /500/);
  assert.match(T.correctionBody(b, 'Autre', 'm'.repeat(T.REASON_MAX + 1)).erreur, /motif/);
  // a section keeps its bounds: title of 200, description of 400
  const s = { id: 3, type: 'section', content: 'Titre', version: 1 };
  assert.match(T.correctionBody(s, 't'.repeat(201), '').erreur, /titre/);
  assert.match(T.correctionBody(s, `Titre\n${'d'.repeat(401)}`, '').erreur, /description/);
  assert.ok(T.correctionBody(s, '## Nouveau titre\nUne description', '').corps);
});

test('le diff unifié en lignes lisibles : ajouts, retraits, contexte, sauts entre morceaux', () => {
  const diff = '--- bloc #412 v3\n+++ proposition #15\n@@ -1,3 +1,3 @@\n Avant\n-Ancien\n+Nouveau\n+Ajout\n'
    + '@@ -10,2 +11,2 @@\n Loin\n-Fin\n \n';
  const l = T.diffLines(diff);
  assert.deepEqual(l.map((x) => x.genre), ['contexte', 'retrait', 'ajout', 'ajout', 'saut', 'contexte', 'retrait', 'contexte']);
  assert.deepEqual(l.slice(0, 4).map((x) => x.texte), ['Avant', 'Ancien', 'Nouveau', 'Ajout']);
  assert.equal(l[7].texte, '');
  assert.deepEqual(T.diffSummary(l), { ajouts: 2, retraits: 2 });
  assert.deepEqual(T.diffLines(''), []);
  assert.deepEqual(T.diffLines(null), []);
  assert.deepEqual(T.diffLines('\\ No newline at end of file\n'), []);
});

test('une ligne remplacée : le retrait avant l’ajout, même si le diff les donne dans l’autre ordre', () => {
  const l = T.diffLines('@@ -1,4 +1,4 @@\n Avant\n+Nouveau\n+Autre\n-Ancien\n Milieu\n+Seul\n-Vieux\n-Vieux 2\n Fin\n');
  assert.deepEqual(l.map((x) => `${x.genre[0]}${x.texte}`),
    ['cAvant', 'rAncien', 'aNouveau', 'aAutre', 'cMilieu', 'rVieux', 'rVieux 2', 'aSeul', 'cFin']);
  const s = T.diffLines('@@ -1 +1 @@\n+Un\n@@ -9 +9 @@\n-Deux\n');
  assert.deepEqual(s.map((x) => x.genre), ['ajout', 'saut', 'retrait']);
});

test('une proposition lue : ce qu’elle propose, dit en clair', () => {
  const nommer = (a) => a && a.name;
  const p = { id: 15, block: 412, operation: 'edit', author: { name: 'Nexus' }, reason: 'coquille', state: 'open',
    stale: false, base_version: 3, block_version: 3 };
  assert.equal(T.proposalTitle(p, nommer), 'Nexus propose une modification');
  assert.equal(T.proposalTitle({ ...p, operation: 'archive' }, nommer), 'Nexus propose d’archiver ce bloc');
  assert.equal(T.proposalTitle({ ...p, author: null }, nommer), 'Quelqu’un propose une modification');
  assert.equal(T.staleNotice(p), null);
  assert.match(T.staleNotice({ ...p, stale: true, block_version: 5 }), /version 3.*version 5/);
  assert.equal(T.decidableItem(p), true);
  assert.equal(T.decidableItem({ ...p, state: 'accepted' }), false);
});

test('les refus d’une correction ou d’une décision, en clair', () => {
  const e = (status, body) => ({ status, body });
  assert.match(T.proposalRefusal(e(0, null)), /Odea ne répond pas/);
  assert.match(T.proposalRefusal(e(422, { error: 'secret_refuse' })), /secret/);
  assert.match(T.proposalRefusal(e(409, { error: 'proposal_closed', state: 'rejected' })), /déjà refusée/);
  assert.match(T.proposalRefusal(e(409, { error: 'proposal_closed', state: 'accepted' })), /déjà acceptée/);
  assert.match(T.proposalRefusal(e(409, { error: 'thread_closed' })), /fermé/);
  assert.match(T.proposalRefusal(e(409, { error: 'document_archived' })), /archivé/);
  assert.match(T.proposalRefusal(e(409, { error: 'block_archived' })), /archivé/);
  assert.match(T.proposalRefusal(e(404, { error: 'not_found' })), /ne sait pas encore/);
  assert.match(T.proposalRefusal(e(405, {})), /ne sait pas encore/);
  assert.equal(T.proposalRefusal(e(422, { error: 'invalid_field', why: 'contenu : trop long' })), 'contenu : trop long');
});

test('l’état courant d’un refus « périmé » : version_perimee (correction) ou proposition_perimee (décision)', () => {
  const bloc = { id: 412, version: 5, content: 'Le texte actuel' };
  assert.deepEqual(T.staleState({ status: 409, body: { error: 'stale_version', block: bloc, current_version: 5 } }),
    { bloc, version: 5 });
  assert.deepEqual(T.staleState({ status: 409, body: { error: 'proposal_stale', block: bloc, current_version: 5, base_version: 3 } }),
    { bloc, version: 5 });
  assert.equal(T.staleState({ status: 409, body: { error: 'proposal_closed' } }), null);
  assert.equal(T.staleState({ status: 409, body: { error: 'stale_version' } }), null);
  assert.equal(T.staleState(null), null);
});

test('l’historique : chaque version dit son geste, et celle issue d’une proposition le dit', () => {
  const nommer = (a) => a && a.name;
  const v = (version, operation, extra = {}) => ({ version, operation, by: { name: 'Emma' }, at: '2026-10-10T09:00:00Z', proposal: null,
    status: 'to_review', archived: false, ...extra });
  assert.equal(T.versionLine(v(1, 'add'), nommer).quoi, 'Ajouté par Emma');
  assert.equal(T.versionLine(v(2, 'edit'), nommer).quoi, 'Modifié par Emma');
  assert.equal(T.versionLine(v(2, 'edit'), nommer).proposition, null);
  const p = T.versionLine(v(3, 'edit', { proposal: 15 }), nommer);
  assert.equal(p.quoi, 'Modifié par Emma');
  assert.equal(p.proposition, 'issue de la proposition #15');
  assert.equal(T.versionLine(v(4, 'archive', { proposal: 16 }), nommer).quoi, 'Archivé par Emma');
  assert.equal(T.versionLine(v(5, 'status', { status: 'kept' }), nommer, T.DEFAULT_CHOICE).quoi, 'Garder par Emma');
  assert.equal(T.versionLine(v(6, 'status', { status: 'to_review' }), nommer).quoi, 'Remis à voir par Emma');
  assert.equal(T.versionLine(v(7, 'move'), nommer).quoi, 'Déplacé par Emma');
  assert.equal(T.versionLine(v(8, 'restore'), nommer).quoi, 'Restauré par Emma');
  assert.equal(T.versionLine(v(9, 'inconnu'), nommer).quoi, 'inconnu par Emma');
  // the most recent first
  assert.deepEqual(T.recentVersions([v(1, 'add'), v(3, 'status'), v(2, 'edit')]).map((x) => x.version), [3, 2, 1]);
});
