// Pure unit tests: what the "Copier" button of a code block and "Copier le texte"
// of a message copy (markdown-pure.js). Neither DOM, nor server, nor browser.
//
// COMMAND (from the repository root):
//   node --test tests/front/

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

let M;
try {
  M = await import(fileURLToPath(new URL('../../sentinel_agora/v2/static/js/markdown-pure.js', import.meta.url)));
} catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

cas('un bloc de code se copie tel quel, espaces et lignes vides compris', () => {
  assert.equal(M.closingContent(['  Wi-Fi : a$b`c', '', 'fin  ']), '  Wi-Fi : a$b`c\n\nfin  ');
});
cas('le dernier saut de ligne seul tombe', () => {
  assert.equal(M.closingContent(['x', '']), 'x');
  assert.equal(M.closingContent([]), '');
});
cas('le texte d’un message : la source Markdown, rien pour un secret ou un vide', () => {
  assert.equal(M.textToCopy({}, '**gras**\n```\ncode\n```'), '**gras**\n```\ncode\n```');
  assert.equal(M.textToCopy({ secret: { id: 1 } }, 'masqué'), '');
  assert.equal(M.textToCopy({ deleted: true }, 'x'), '');
  assert.equal(M.textToCopy({}, '  \n'), '');
  assert.equal(M.textToCopy({}, null), '');
});

console.log(`${n - echecs}/${n} cas passent`);
if (echecs) process.exit(1);
