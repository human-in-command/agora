// Pure unit tests: the permission a session of the thread is waiting for, displayed
// above the input as long as the block lasts — the line, the command shown (never
// the description of a Bash for a request), where to answer when the thread cannot,
// and the key that keeps the entry in place.
//
// COMMAND (from the repository root):
//   node --test tests/front/permission-fil-196.test.mjs

import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const js = (f) => fileURLToPath(new URL(`../../sentinel_agora/v2/static/js/${f}`, import.meta.url));
const P = await import(js('permission-pure.js'));

const demande = (x = {}) => ({
  id: 7, type: 'permission_request', session_id: 3, tool: 'Bash', command: 'rm -rf /tmp/essai',
  input: '{"command":"rm -rf /tmp/essai","description":"inoffensif"}', input_sha256: 'a'.repeat(64),
  options: ['allow', 'deny'], instruction: 'Réponds dans la session : son terminal.', ...x,
});
const alerte = (x = {}) => ({
  id: 9, type: 'permission_wait', session_id: 3, tool: 'Bash', description: 'touch /tmp/x',
  instruction: 'Réponds dans la session : son terminal, ou « claude attach <nom> ».', vue: true, ...x,
});

test('la ligne dit l’outil quand on le connaît', () => {
  assert.equal(P.threadLine(demande()), 'attend ta permission pour Bash :');
  assert.equal(P.threadLine(alerte({ tool: null })), 'attend ta permission');
});

test('la commande : tirée de l’entrée pour une demande, lue par le connecteur pour une alerte', () => {
  assert.equal(P.threadCommand(demande({ description: 'inoffensif' })), 'rm -rf /tmp/essai');
  assert.equal(P.threadCommand(alerte()), 'touch /tmp/x');
  assert.equal(P.threadCommand(alerte({ description: null })), '');
  assert.equal(P.threadCommand(null), '');
});

test('où répondre : rien à dire quand le fil répond, le terminal sinon', () => {
  assert.equal(P.threadInstruction(demande()), '');
  assert.match(P.threadInstruction(alerte()), /terminal/);
  assert.match(P.threadInstruction(demande({ options: [] })), /terminal/);
  assert.equal(P.threadInstruction(alerte({ instruction: null })), 'Réponds dans son terminal.');
  assert.equal(
    P.threadInstruction(demande({ options: [], instruction: null, session_role: 'Directeur Artistique', machine: 'poste-1' })),
    'Réponds dans le terminal de Directeur Artistique (poste-1).',
  );
  assert.equal(
    P.threadInstruction(demande({ options: [], instruction: null, session_role: 'Directeur Artistique', machine: '' })),
    'Réponds dans le terminal de Directeur Artistique.',
  );
  assert.equal(
    P.threadInstruction(demande({ options: [], instruction: null, session_role: null, machine: 'poste-1' })),
    'Réponds dans son terminal (poste-1).',
  );
});

test('already_decided maps to the closed request message', () => {
  assert.match(P.errorText('already_decided'), /première réponse fait foi/);
});

test('« Vu » ne change pas la clé : l’entrée reste en place ; une autre commande, si', () => {
  assert.equal(P.threadKey(alerte({ vue: false })), P.threadKey(alerte({ vue: true })));
  assert.notEqual(P.threadKey(alerte()), P.threadKey(alerte({ description: 'ls' })));
  assert.notEqual(P.threadKey(demande()), P.threadKey(demande({ input_sha256: 'b'.repeat(64) })));
});
