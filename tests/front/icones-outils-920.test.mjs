// GH #920: every connectable tool (a provider runs it) has a mark of its own in every
// screen that draws one: the icon sheet (outils.js: `icone` + ICONES), the Network view in
// both renderings (network-icons.js) and the badge beside a participant
// (participants-gauge.js) — all redrawn from the Subscriptions mark (tool-icons.js).
// COMMAND: node --test tests/front/icones-outils-920.test.mjs
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const STATIC = fileURLToPath(new URL('../../web/', import.meta.url));
const { OUTILS, ICONES } = await import(STATIC + 'js/outils.js');
const { DRAWN_ICONS } = await import(STATIC + 'js/network-icons.js');
const { toolOf } = await import(STATIC + 'js/network-pure.js');

// participants-gauge.js and tool-icons.js touch the DOM: their tables are read as text.
const table = (file, opening) => {
  const src = readFileSync(STATIC + file, 'utf8');
  const from = src.indexOf(opening);
  return src.slice(from, src.indexOf('\n};', from));
};
const strokes = table('js/participants-gauge.js', 'const TOOL_STROKES = {');
const marks = table('js/tool-icons.js', 'const DRAWINGS = {');
const hasOwn = (block, key) => new RegExp(`(?:^|\\n)\\s*'${key}'\\s*:|(?:^|\\n)\\s*${key}\\s*:`).test(block);

test('every connectable tool has a drawing of its own in the three places', () => {
  const connectable = Object.entries(OUTILS).filter(([, f]) => f.fournisseur);
  assert.ok(connectable.length >= 9, 'the connectable tools are all in the sheet');
  for (const [id, f] of connectable) {
    assert.ok(f.icone, `${id} has an icon`);
    assert.notEqual(f.icone, 'autre', `${id} falls back to the neutral icon`);
    assert.ok(Object.hasOwn(ICONES, f.icone), `${id}: ${f.icone} is not in ICONES`);
    assert.ok(DRAWN_ICONS.includes(f.icone), `${id}: ${f.icone} is not drawn in the Network view`);
    assert.ok(hasOwn(strokes, f.icone), `${id}: ${f.icone} is not drawn beside a participant`);
    assert.ok(hasOwn(marks, id), `${id} has no mark on the Subscriptions screen`);
  }
});

test('OpenCode, Mistral Vibe and Grok draw their own icon (#920)', () => {
  assert.deepEqual([toolOf('opencode'), toolOf('vibe'), toolOf('grok')], ['opencode', 'vibe', 'grok']);
  assert.deepEqual([OUTILS.opencode.icone, OUTILS.vibe.icone, OUTILS.grok.icone],
    ['opencode', 'vibe', 'grok']);
});
