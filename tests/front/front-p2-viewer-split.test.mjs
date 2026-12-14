// Regression guard for P2 Wave 16b: splitting web/js/viewer.js (766 lines) into two
// cohesive <= 600-line modules (viewer.js, viewer-deck-pane.js) with acyclic imports,
// sw.js parity, zero innerHTML, and all 4 public exports preserved.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..', '..');

const read = (rel) => readFileSync(path.join(ROOT, rel), 'utf8');
const lineCount = (s) => (s.length === 0 ? 0 : s.split(/\r?\n/).length);

const SPLIT_MODULES = [
  'viewer.js',
  'viewer-deck-pane.js',
];

const PUBLIC_EXPORTS = [
  'divertAnswer',
  'onAnswer',
  'openImage',
  'recordImages',
];

test('all viewer split modules stay at or below the 600-line cap', () => {
  for (const mod of SPLIT_MODULES) {
    const lines = lineCount(read(path.join('web', 'js', mod)));
    assert.ok(lines <= 600, `web/js/${mod} exceeds 600 lines (${lines})`);
  }
});

test('all viewer split modules are registered in web/pwa/sw.js', () => {
  const sw = read('web/pwa/sw.js');
  for (const mod of SPLIT_MODULES) {
    assert.ok(sw.includes(`'${mod}'`), `web/pwa/sw.js is missing '${mod}'`);
  }
});

test('viewer-deck-pane.js stays a leaf module without importing viewer.js', () => {
  const src = read('web/js/viewer-deck-pane.js');
  assert.doesNotMatch(src, /from\s+['"]\.\/viewer\.js['"]/,
    'viewer-deck-pane.js must stay a leaf module');
});

test('viewer.js is removed from FROZEN_JS_OVER_CAP in architecture.test.mjs', () => {
  const arch = read('tests/front/architecture.test.mjs');
  const blockStart = arch.indexOf('const FROZEN_JS_OVER_CAP = {');
  const blockEnd = arch.indexOf('};', blockStart);
  assert.ok(blockStart > 0 && blockEnd > blockStart);
  const frozenBlock = arch.slice(blockStart, blockEnd);
  assert.doesNotMatch(frozenBlock, /'viewer\.js'\s*:/, 'viewer.js must be removed from FROZEN_JS_OVER_CAP');
});

test('viewer split modules introduce zero innerHTML/outerHTML/insertAdjacentHTML', () => {
  for (const mod of SPLIT_MODULES) {
    const src = read(path.join('web', 'js', mod));
    assert.doesNotMatch(src, /\.(?:innerHTML|outerHTML|insertAdjacentHTML)\b/,
      `web/js/${mod} must not use raw HTML injection`);
  }
});

test('viewer.js preserves all 4 public exports', () => {
  const src = read('web/js/viewer.js');
  for (const sym of PUBLIC_EXPORTS) {
    const re = new RegExp(`(?:export\\s+(?:async\\s+)?function\\s+${sym}\\b|export\\s*\\{[^}]*\\b${sym}\\b[^}]*\\})`);
    assert.match(src, re, `web/js/viewer.js must keep public export '${sym}'`);
  }
});
