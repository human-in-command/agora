// replying by quoting a passage (quote-pure.js).
// COMMAND (from the repository root): node --test tests/front/citation-279.test.mjs
import test from 'node:test';
import assert from 'node:assert/strict';
import { passageOf, asQuote, withQuote, excerpt, CUT } from '../../sentinel_agora/v2/static/js/quote-pure.js';

test('citation Markdown, paragraphes gardés', () => {
  assert.equal(asQuote('  un\ndeux  \n\n\n\ntrois '), '> un\n> deux\n>\n> trois');
  assert.equal(withQuote('le passage', 'ma réponse'), '> le passage\n\nma réponse');
  assert.equal(withQuote('   ', 'seul'), 'seul');
});

test('long passage : début et fin, comme les remarques', () => {
  const long = 'a'.repeat(600) + 'b'.repeat(600);
  const p = passageOf(long);
  assert.ok(p.includes(CUT));
  assert.ok(p.startsWith('a'.repeat(450)) && p.endsWith('b'.repeat(450)));
  assert.equal(passageOf('x'.repeat(1000)).length, 1000);
});

test('extrait sur une ligne', () => {
  assert.equal(excerpt('un\ndeux'), 'un deux');
  assert.equal(excerpt('## Titre\n**Piste 4/4.** le `code`\n- point'), 'Titre Piste 4/4. le code point');
  assert.equal(excerpt('x'.repeat(200), 10), 'x'.repeat(9) + '…');
});
