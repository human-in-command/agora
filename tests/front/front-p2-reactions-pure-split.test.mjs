// Regression guard for P2 Wave 23b: splitting web/js/reactions-pure.js (650 lines)
// into two cohesive <= 600-line DOM-free pure modules (reactions-pure.js,
// reactions-catalog-pure.js) with acyclic imports, sw.js parity, and all exports preserved.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..', '..');

const read = (rel) => readFileSync(path.join(ROOT, rel), 'utf8');
const lineCount = (s) => (s.length === 0 ? 0 : s.split(/\r?\n/).length - (s.endsWith('\n') ? 1 : 0));

const SPLIT_MODULES = [
  'reactions-pure.js',
  'reactions-catalog-pure.js',
];

const CATALOG_EXPORTS = [
  'SET',
  'LABELS',
  'QUICK_SET',
  'CATEGORIES_EMOJIS',
  'ALL_LABELS',
];

test('all reactions-pure split modules stay at or below the 600-line cap', () => {
  for (const mod of SPLIT_MODULES) {
    const lines = lineCount(read(path.join('web', 'js', mod)));
    assert.ok(lines <= 600, `web/js/${mod} exceeds 600 lines (${lines})`);
  }
});

test('all reactions-pure split modules are registered in web/pwa/sw.js', () => {
  const sw = read('web/pwa/sw.js');
  for (const mod of SPLIT_MODULES) {
    assert.ok(sw.includes(`'${mod}'`), `web/pwa/sw.js is missing '${mod}'`);
  }
});

test('reactions-catalog-pure.js stays a zero-import leaf pure module', () => {
  const src = read('web/js/reactions-catalog-pure.js');
  assert.doesNotMatch(src, /\bimport\s+/,
    'reactions-catalog-pure.js must have zero imports');
});

test('reactions-pure.js is removed from FROZEN_JS_OVER_CAP in architecture.test.mjs', () => {
  const arch = read('tests/front/architecture.test.mjs');
  const blockStart = arch.indexOf('const FROZEN_JS_OVER_CAP = {');
  const blockEnd = arch.indexOf('};', blockStart);
  assert.ok(blockStart > 0 && blockEnd > blockStart);
  const frozenBlock = arch.slice(blockStart, blockEnd);
  assert.doesNotMatch(frozenBlock, /'reactions-pure\.js'\s*:/,
    'reactions-pure.js must be removed from FROZEN_JS_OVER_CAP');
});

test('reactions-pure.js re-exports all 5 catalog symbols from reactions-catalog-pure.js', async () => {
  const R = await import('../../web/js/reactions-pure.js');
  const C = await import('../../web/js/reactions-catalog-pure.js');
  for (const sym of CATALOG_EXPORTS) {
    assert.equal(R[sym], C[sym], `reactions-pure.js must re-export '${sym}' identically`);
  }
});
