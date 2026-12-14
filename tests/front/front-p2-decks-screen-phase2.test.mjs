// Regression guard for P2 Wave 23a: decks-screen.js Phase 2 extraction of
// decks-screen-card-passages.js, decks-screen-grid.js, and decks-screen-mobile.js
// (all <= 600 lines, acyclic, sw.js registered, lazy-route isolated, zero innerHTML,
// and FROZEN_JS_OVER_CAP['decks-screen.js'] ratcheted down from 4043 to <= 3456).
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..', '..');

const read = (rel) => readFileSync(path.join(ROOT, rel), 'utf8');
const lineCount = (s) => (s.length === 0 ? 0 : s.split(/\r?\n/).length - (s.endsWith('\n') ? 1 : 0));

const EXTRACTED = [
  'decks-screen-card-passages.js',
  'decks-screen-grid.js',
  'decks-screen-mobile.js',
];

test('all decks-screen phase 2 extracted modules stay at or below the 600-line cap', () => {
  for (const mod of EXTRACTED) {
    const lines = lineCount(read(path.join('web', 'js', mod)));
    assert.ok(lines <= 600, `web/js/${mod} exceeds 600 lines (${lines})`);
  }
  const mainLines = lineCount(read('web/js/decks-screen.js'));
  assert.ok(mainLines <= 3456, `web/js/decks-screen.js exceeds phase 2 ratchet (${mainLines} > 3456)`);
});

test('all decks-screen phase 2 modules are registered in web/pwa/sw.js', () => {
  const sw = read('web/pwa/sw.js');
  for (const mod of EXTRACTED) {
    assert.ok(sw.includes(`'${mod}'`), `web/pwa/sw.js is missing '${mod}'`);
  }
});

test('decks-screen phase 2 extracted modules stay acyclic (no back-import to decks-screen.js)', () => {
  for (const mod of EXTRACTED) {
    const src = read(path.join('web', 'js', mod));
    assert.doesNotMatch(src, /from\s+['"]\.\/decks-screen\.js['"]/,
      `${mod} must not import decks-screen.js`);
  }
  const shared = read('web/js/decks-screen-shared.js');
  assert.doesNotMatch(shared, /from\s+['"]\.\/decks-screen-(?:card-passages|grid|mobile)\.js['"]/,
    'decks-screen-shared.js must stay a leaf module');
});

test('FROZEN_JS_OVER_CAP ratchets decks-screen.js at or below 3456 (or removes it)', () => {
  const arch = read('tests/front/architecture.test.mjs');
  const m = arch.match(/'decks-screen\.js'\s*:\s*(\d+)/);
  if (m) {
    assert.ok(Number(m[1]) <= 3456, `FROZEN_JS_OVER_CAP['decks-screen.js'] must be <= 3456 (got ${m[1]})`);
  }
});

test('decks-screen phase 2 modules introduce zero innerHTML/outerHTML/insertAdjacentHTML', () => {
  for (const mod of EXTRACTED) {
    const src = read(path.join('web', 'js', mod));
    assert.doesNotMatch(src, /\.(?:innerHTML|outerHTML|insertAdjacentHTML)\b/,
      `web/js/${mod} must not use raw HTML injection`);
  }
});

test('decks-screen phase 2 modules stay deferred off the static boot graph of app.js', () => {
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
  for (const mod of EXTRACTED) {
    assert.equal(seen.has(mod), false, `${mod} must stay deferred off app.js static boot graph`);
  }
});
