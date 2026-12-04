// the `modes` field of POST /v2/ui/threads, at the creation of a thread — removed.
// No function builds it any more, and the creation body never carries it. Pure logic
// of machines-pure.js and reading of participant-picker.js — neither DOM nor network.
//
// COMMAND (from the repository root):
//   node tests/front/lancement-604.test.mjs

import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import { fileURLToPath } from 'node:url';

const chemin = fileURLToPath(new URL(
  '../../sentinel_agora/v2/static/js/machines-pure.js', import.meta.url));
const P = await import(chemin);
const CHOIX = readFileSync(fileURLToPath(new URL(
  '../../sentinel_agora/v2/static/js/participant-picker.js', import.meta.url)), 'utf8');

test('plus de modesCreation', () => {
  assert.equal('modesCreation' in P, false);
});

test('la création d’un fil ne pose jamais `modes`', () => {
  assert.equal(/corps\.modes\b/.test(CHOIX), false);
  assert.equal(/\bmodes:\s*\{/.test(CHOIX), false);
  assert.equal(/\bmode:/.test(CHOIX), false);
});
