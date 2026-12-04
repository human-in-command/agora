// Pure unit tests: name of the Markdown file downloaded from the title of a document
// (download-pure.js — neither DOM nor network).
//
// COMMAND (from the repository root):
//   node --test tests/front/telechargement.test.mjs

import test from 'node:test';
import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const chemin = fileURLToPath(new URL(
  '../../sentinel_agora/v2/static/js/download-pure.js', import.meta.url));
const { markdownFileName } = await import(chemin);

test('titre simple : espaces en tirets, extension .md', () => {
  assert.equal(markdownFileName('Plan de reprise', 5), 'Plan-de-reprise.md');
});

test('accents conservés, caractères de chemin et de contrôle retirés', () => {
  assert.equal(markdownFileName('Bilan été: a/b\\c*?"<>|\n', 5), 'Bilan-été-a-b-c.md');
});

test('titre vide ou sans caractère sûr : repli sur document-<id>', () => {
  assert.equal(markdownFileName('', 42), 'document-42.md');
  assert.equal(markdownFileName('///', 42), 'document-42.md');
  assert.equal(markdownFileName(null, 42), 'document-42.md');
});

test('longueur bornée à 80 caractères avant .md, sans tiret final', () => {
  const n = markdownFileName('mot '.repeat(60), 1);
  assert.ok(n.endsWith('.md'));
  assert.ok(n.length <= 83);
  assert.ok(!n.endsWith('-.md'));
});

test('point initial écarté (pas de fichier caché), .md existant non doublé', () => {
  assert.equal(markdownFileName('..secret', 1), 'secret.md');
  assert.equal(markdownFileName('notes.md', 1), 'notes.md');
});
