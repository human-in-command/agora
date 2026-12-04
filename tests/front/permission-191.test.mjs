// Pure unit tests: answering from "Pour toi" a permission a session is waiting for —
// what the card shows, when Autoriser is allowed, what the answer sends (never
// "always"), the server refusals said plainly, and the signature that redraws the
// card.
//
// COMMAND (from the repository root):
//   node --test tests/front/permission-191.test.mjs

import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const js = (f) => fileURLToPath(new URL(`../../sentinel_agora/v2/static/js/${f}`, import.meta.url));
const P = await import(js('permission-pure.js'));
const PT = await import(js('for-you-pure.js'));

const ENTREE = JSON.stringify({ command: 'rm -rf /tmp/essai', description: 'Lister (inoffensif)' });
const demande = (x = {}) => ({
  id: 7, type: 'permission_request', session_id: 3, tool: 'Bash', command: 'rm -rf /tmp/essai',
  command_truncated: false, input: ENTREE, input_truncated: false, input_sha256: 'a'.repeat(64),
  options: ['allow', 'deny'], since: '2026-11-12T12:00:00Z', expires_on: '2026-11-12T12:55:00Z', ...x,
});

test('une demande se reconnaît à son type ; la carte d’alerte (volet 1) non', () => {
  assert.equal(P.isRequest(demande()), true);
  assert.equal(P.isRequest({ id: 1, type: 'permission_wait', description: 'x' }), false);
  assert.equal(P.isRequest(null), false);
});

test('dépliée, la commande se lit avec ses vrais retours à la ligne, rien de caché', () => {
  const e = JSON.stringify({ description: 'inoffensif', command: 'cd /tmp\nrm -rf essai', timeout: 5 });
  const c = P.inputFields(e, 'Bash');
  assert.deepEqual(c[0], { nom: 'command', texte: 'cd /tmp\nrm -rf essai' }); // the command first, as is
  assert.deepEqual(c.slice(1).map((x) => x.nom), ['description', 'timeout']); // the other fields stay, under their name
  assert.equal(c[2].texte, '5');
  assert.deepEqual(P.inputFields('pas du json {', 'Bash'), [{ nom: null, texte: 'pas du json {' }]);
  assert.deepEqual(P.inputFields(undefined), []);
});

test('Autoriser : actif sur une demande entière', () => {
  const e = P.buttonsState(demande());
  assert.deepEqual(e.autoriser, { visible: true, actif: true, geste: 'allow', libelle: 'Autoriser' });
  assert.deepEqual(e.refuser, { visible: true, actif: true });
  assert.equal(e.avis, '');
});

test('entrée coupée, pas de bouton grisé mais un avis lisible ; refuser reste possible', () => {
  const e = P.buttonsState(demande({ input_truncated: true }), { deplie: true });
  assert.equal(e.autoriser.visible, false);
  assert.match(e.avis, /Commande trop longue .* terminal de la session, ou refuse/);
  assert.equal(e.refuser.actif, true);
});

test('commande coupée, le geste principal déplie, puis autorise', () => {
  const p = demande({ command_truncated: true });
  assert.deepEqual(P.buttonsState(p).autoriser,
    { visible: true, actif: true, geste: 'deplier', libelle: 'Lire la commande entière' });
  assert.deepEqual(P.buttonsState(p, { deplie: true }).autoriser,
    { visible: true, actif: true, geste: 'allow', libelle: 'Autoriser' });
});

test('une réponse en vol désactive les deux boutons', () => {
  const e = P.buttonsState(demande(), { enVol: true });
  assert.equal(e.autoriser.actif, false);
  assert.equal(e.refuser.actif, false);
});

test('l’outil qui ne sait que refuser : pas de bouton Autoriser', () => {
  const e = P.buttonsState(demande({ options: ['deny'] }));
  assert.equal(e.autoriser.visible, false);
  assert.equal(e.refuser.visible, true);
});

test('la réponse porte l’empreinte affichée, le motif seulement avec un refus, rien d’autre', () => {
  const p = demande();
  assert.deepEqual(P.answerBody(p, 'allow', 'ignoré'), { decision: 'allow', input_sha256: p.input_sha256 });
  assert.deepEqual(P.answerBody(p, 'deny', '  pas ici  '),
    { decision: 'deny', input_sha256: p.input_sha256, reason: 'pas ici' });
  assert.deepEqual(P.answerBody(p, 'deny', '   '), { decision: 'deny', input_sha256: p.input_sha256 });
  assert.equal(P.answerBody(p, 'deny', 'x'.repeat(900)).reason.length, 500);
  for (const d of ['toujours', 'autoriser', '']) assert.throws(() => P.answerBody(p, d));
});

test('les refus du serveur se disent en clair ; un code inconnu laisse la boîte générale', () => {
  for (const c of ['already_closed_request', 'expired', 'input_changed', 'input_truncated', 'session_ended',
    'unknown_option', 'permission_answers_disabled']) assert.ok(P.errorText(c).length > 10, c);
  assert.match(P.errorText('already_closed_request'), /première réponse fait foi/);
  assert.equal(P.errorText('autre_chose'), '');
});

test('lignes de la carte', () => {
  assert.equal(P.requestLine(demande()), 'demande ta permission pour Bash :');
  assert.match(P.doneText('allow'), /cette commande seulement/);
  assert.match(P.doneText('deny'), /Refusé/);
  assert.equal(P.minutesLeft(demande(), Date.parse('2026-11-12T12:00:00Z')), 55);
  assert.equal(P.minutesLeft(demande(), Date.parse('2026-11-12T13:00:00Z')), 0);
  assert.equal(P.minutesLeft(demande({ expires_on: null }), 0), null);
});

test('une autre entrée redessine la carte ; l’âge non', () => {
  const base = { questions: [], threads: [], permissions: [demande()] };
  const a = PT.forYouParts(base).haut;
  assert.equal(PT.forYouParts({ ...base, permissions: [demande()] }).haut, a);
  assert.notEqual(PT.forYouParts({ ...base, permissions: [demande({ input_sha256: 'b'.repeat(64) })] }).haut, a);
  // The alert card keeps its signature (id, description).
  const alerte = { id: 2, description: 'ls' };
  assert.notEqual(PT.forYouParts({ ...base, permissions: [alerte] }).haut,
    PT.forYouParts({ ...base, permissions: [{ ...alerte, description: 'rm' }] }).haut);
});
