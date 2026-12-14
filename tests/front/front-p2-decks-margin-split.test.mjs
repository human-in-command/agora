// Regression guard for P2 Wave 19a: splitting web/js/decks-margin.js (630 lines) into
// two cohesive <= 600-line modules (decks-margin.js, decks-margin-cards.js) with acyclic
// imports, sw.js parity, zero innerHTML, lazy-route isolation, and mountMargin preserved.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..', '..');

const read = (rel) => readFileSync(path.join(ROOT, rel), 'utf8');
const lineCount = (s) => (s.length === 0 ? 0 : s.split(/\r?\n/).length - (s.endsWith('\n') ? 1 : 0));

const SPLIT_MODULES = [
  'decks-margin.js',
  'decks-margin-cards.js',
];

test('all decks-margin split modules stay at or below the 600-line cap', () => {
  for (const mod of SPLIT_MODULES) {
    const lines = lineCount(read(path.join('web', 'js', mod)));
    assert.ok(lines <= 600, `web/js/${mod} exceeds 600 lines (${lines})`);
  }
});

test('all decks-margin split modules are registered in web/pwa/sw.js', () => {
  const sw = read('web/pwa/sw.js');
  for (const mod of SPLIT_MODULES) {
    assert.ok(sw.includes(`'${mod}'`), `web/pwa/sw.js is missing '${mod}'`);
  }
});

test('decks-margin-cards.js stays a leaf module without importing decks-margin.js', () => {
  const src = read('web/js/decks-margin-cards.js');
  assert.doesNotMatch(src, /from\s+['"]\.\/decks-margin\.js['"]/,
    'decks-margin-cards.js must stay a leaf module');
});

test('decks-margin.js is removed from FROZEN_JS_OVER_CAP in architecture.test.mjs', () => {
  const arch = read('tests/front/architecture.test.mjs');
  const blockStart = arch.indexOf('const FROZEN_JS_OVER_CAP = {');
  const blockEnd = arch.indexOf('};', blockStart);
  assert.ok(blockStart > 0 && blockEnd > blockStart);
  const frozenBlock = arch.slice(blockStart, blockEnd);
  assert.doesNotMatch(frozenBlock, /'decks-margin\.js'\s*:/, 'decks-margin.js must be removed from FROZEN_JS_OVER_CAP');
});

test('decks-margin split modules introduce zero innerHTML/outerHTML/insertAdjacentHTML', () => {
  for (const mod of SPLIT_MODULES) {
    const src = read(path.join('web', 'js', mod));
    assert.doesNotMatch(src, /\.(?:innerHTML|outerHTML|insertAdjacentHTML)\b/,
      `web/js/${mod} must not use raw HTML injection`);
  }
});

test('decks-margin.js preserves its public mountMargin export', () => {
  const src = read('web/js/decks-margin.js');
  assert.match(src, /export\s+function\s+mountMargin\b/,
    'web/js/decks-margin.js must keep public export mountMargin');
});

test('decks-margin-cards.js stays deferred off the static boot graph of app.js', () => {
  const seen = new Set();
  const stack = ['app.js'];
  while (stack.length) {
    const cur = stack.pop();
    if (seen.has(cur)) continue;
    seen.add(cur);
    const src = read(path.join('web', 'js', cur));
    for (const m of src.matchAll(/\b(?:import|export)\s+[^'";]*?\bfrom\s*['"](\.\/[^'"]+\.js)['"]/g)) {
      const next = m[1].slice(2);
      if (!seen.has(next)) stack.push(next);
    }
  }
  assert.equal(seen.has('decks-margin-cards.js'), false,
    'decks-margin-cards.js must stay deferred off app.js static boot graph');
});
