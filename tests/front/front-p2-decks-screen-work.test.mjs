// Regression guard for #1218: the document screen lifecycle (state, guards, DOM skeleton,
// reading events, session start) lives in decks-screen-work.js; decks-screen.js only wires.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..', '..');
const read = (rel) => readFileSync(path.join(ROOT, rel), 'utf8');
const lineCount = (s) => s.split(/\r?\n/).length - (s.endsWith('\n') ? 1 : 0);

const WORK = 'web/js/decks-screen-work.js';
const EXPORTS = ['createWorkState', 'createWorkGuards', 'buildWorkDom', 'bindReadingEvents', 'startWorkSession'];

test('decks-screen-work.js stays under the 600-line cap and exports the lifecycle helpers', () => {
  const src = read(WORK);
  assert.ok(lineCount(src) <= 600, `${WORK} exceeds 600 lines`);
  for (const name of EXPORTS) assert.match(src, new RegExp(`export function ${name}\\(`), `${name} must be exported`);
});

test('decks-screen.js imports the helpers and no longer defines them', () => {
  const main = read('web/js/decks-screen.js');
  for (const name of EXPORTS) {
    assert.match(main, new RegExp(`\\b${name}\\b[^;]*from './decks-screen-work\\.js'`), `${name} must be imported`);
    assert.doesNotMatch(main, new RegExp(`function ${name}\\(`), `${name} must not be redefined`);
  }
});

test('decks-screen.js has cleared its typecheck ceiling', () => {
  assert.doesNotMatch(read('web/js/decks-screen.js'), /typecheck-ceiling/);
  assert.doesNotMatch(read(WORK), /typecheck-ceiling/);
});

test('decks-screen-work.js is registered, acyclic, innerHTML-free and off the boot graph', () => {
  assert.ok(read('web/pwa/sw.js').includes("'decks-screen-work.js'"), 'sw.js must register it');
  assert.ok(read('tests/front/tsconfig.screens.json').includes('web/js/decks-screen-work.js'), 'tsconfig.screens.json must list it');
  const src = read(WORK);
  assert.doesNotMatch(src, /from\s+['"]\.\/decks-screen\.js['"]/);
  assert.doesNotMatch(src, /\.(?:innerHTML|outerHTML|insertAdjacentHTML)\b/);
  assert.doesNotMatch(read('web/js/app.js'), /decks-screen-work/);
});
