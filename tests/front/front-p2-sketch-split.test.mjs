// Regression guard for P2 Wave 17a: splitting web/js/sketch.js (783 lines) into two
// cohesive <= 600-line modules (sketch.js, sketch-render.js) with acyclic imports,
// sw.js parity, zero innerHTML, and public export preserved.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..', '..');

const read = (rel) => readFileSync(path.join(ROOT, rel), 'utf8');
const lineCount = (s) => (s.length === 0 ? 0 : s.split(/\r?\n/).length);

const SPLIT_MODULES = [
  'sketch.js',
  'sketch-render.js',
];

test('all sketch split modules stay at or below the 600-line cap', () => {
  for (const mod of SPLIT_MODULES) {
    const lines = lineCount(read(path.join('web', 'js', mod)));
    assert.ok(lines <= 600, `web/js/${mod} exceeds 600 lines (${lines})`);
  }
});

test('all sketch split modules are registered in web/pwa/sw.js', () => {
  const sw = read('web/pwa/sw.js');
  for (const mod of SPLIT_MODULES) {
    assert.ok(sw.includes(`'${mod}'`), `web/pwa/sw.js is missing '${mod}'`);
  }
});

test('sketch-render.js stays a leaf module without importing sketch.js', () => {
  const src = read('web/js/sketch-render.js');
  assert.doesNotMatch(src, /from\s+['"]\.\/sketch\.js['"]/,
    'sketch-render.js must stay a leaf module');
});

test('sketch.js is removed from FROZEN_JS_OVER_CAP in architecture.test.mjs', () => {
  const arch = read('tests/front/architecture.test.mjs');
  const blockStart = arch.indexOf('const FROZEN_JS_OVER_CAP = {');
  const blockEnd = arch.indexOf('};', blockStart);
  assert.ok(blockStart > 0 && blockEnd > blockStart);
  const frozenBlock = arch.slice(blockStart, blockEnd);
  assert.doesNotMatch(frozenBlock, /'sketch\.js'\s*:/, 'sketch.js must be removed from FROZEN_JS_OVER_CAP');
});

test('sketch split modules introduce zero innerHTML/outerHTML/insertAdjacentHTML', () => {
  for (const mod of SPLIT_MODULES) {
    const src = read(path.join('web', 'js', mod));
    assert.doesNotMatch(src, /\.(?:innerHTML|outerHTML|insertAdjacentHTML)\b/,
      `web/js/${mod} must not use raw HTML injection`);
  }
});

test('sketch.js preserves public export sketchZone', () => {
  const src = read('web/js/sketch.js');
  assert.match(src, /export\s+function\s+sketchZone\b/);
});
