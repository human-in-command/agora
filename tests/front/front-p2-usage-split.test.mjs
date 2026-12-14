// Regression guard for P2 Wave 17b: splitting web/js/usage.js (703 lines) into two
// cohesive <= 600-line modules (usage.js, usage-panels.js) with acyclic imports,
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
  'usage.js',
  'usage-panels.js',
];

test('all usage split modules stay at or below the 600-line cap', () => {
  for (const mod of SPLIT_MODULES) {
    const lines = lineCount(read(path.join('web', 'js', mod)));
    assert.ok(lines <= 600, `web/js/${mod} exceeds 600 lines (${lines})`);
  }
});

test('all usage split modules are registered in web/pwa/sw.js', () => {
  const sw = read('web/pwa/sw.js');
  for (const mod of SPLIT_MODULES) {
    assert.ok(sw.includes(`'${mod}'`), `web/pwa/sw.js is missing '${mod}'`);
  }
});

test('usage-panels.js stays a leaf module without importing usage.js', () => {
  const src = read('web/js/usage-panels.js');
  assert.doesNotMatch(src, /from\s+['"]\.\/usage\.js['"]/,
    'usage-panels.js must stay a leaf module');
});

test('usage.js is removed from FROZEN_JS_OVER_CAP in architecture.test.mjs', () => {
  const arch = read('tests/front/architecture.test.mjs');
  const blockStart = arch.indexOf('const FROZEN_JS_OVER_CAP = {');
  const blockEnd = arch.indexOf('};', blockStart);
  assert.ok(blockStart > 0 && blockEnd > blockStart);
  const frozenBlock = arch.slice(blockStart, blockEnd);
  assert.doesNotMatch(frozenBlock, /'usage\.js'\s*:/, 'usage.js must be removed from FROZEN_JS_OVER_CAP');
});

test('usage split modules introduce zero innerHTML/outerHTML/insertAdjacentHTML', () => {
  for (const mod of SPLIT_MODULES) {
    const src = read(path.join('web', 'js', mod));
    assert.doesNotMatch(src, /\.(?:innerHTML|outerHTML|insertAdjacentHTML)\b/,
      `web/js/${mod} must not use raw HTML injection`);
  }
});

test('usage.js preserves public export loadUsage', () => {
  const src = read('web/js/usage.js');
  assert.match(src, /export\s+async\s+function\s+loadUsage\b/);
});
