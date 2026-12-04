// Pure unit test: the `---` separator line of the Markdown rendering. The bug: `---`
// was displayed as is in a document.
//
// COMMAND (from the repository root):
//   node tests/front/separateur.test.mjs
//
// estSeparateur lives in markdown-pure.js (pure, without DOM).

import { fileURLToPath } from 'node:url';

const { isSeparator } = await import(fileURLToPath(new URL(
  '../../sentinel_agora/v2/static/js/markdown-pure.js', import.meta.url)));

const oui = ['---', '***', '___', '----------', '- - -', '* * *', '_ _ _', '   ---', '---  '];
const non = ['--', '**', '-- -x', '    ---', '---x', '-*-', '- texte', '**gras**',
  '|---|---|', '---|---', ':---', 'a ---', ''];
let echecs = 0;
for (const l of oui) if (!isSeparator(l)) { echecs++; console.error(`ÉCHEC : « ${l} » devrait être un séparateur`); }
for (const l of non) if (isSeparator(l)) { echecs++; console.error(`ÉCHEC : « ${l} » ne devrait pas être un séparateur`); }
console.log(echecs ? `ROUGE — ${echecs} échec(s)` : `VERT — ${oui.length + non.length} cas`);
process.exit(echecs ? 1 : 0);
