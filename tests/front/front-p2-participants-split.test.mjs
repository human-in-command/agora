// Regression guard for P2 Wave 15b: splitting web/js/participants.js (799 lines) into
// three cohesive <= 600-line modules (participants.js, participants-gauge.js,
// participants-actions.js) with acyclic imports, sw.js parity, zero innerHTML, and all
// 10 public exports preserved.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..', '..');

const read = (rel) => readFileSync(path.join(ROOT, rel), 'utf8');
const lineCount = (s) => (s.length === 0 ? 0 : s.split(/\r?\n/).length);

const SPLIT_MODULES = [
  'participants.js',
  'participants-gauge.js',
  'participants-actions.js',
];

const PUBLIC_EXPORTS = [
  'GAUGE_THRESHOLD',
  'gauge',
  'measureAge',
  'measuresText',
  'openNewThread',
  'orphelinesEndPropose',
  'peopleCard',
  'readListening',
  'updateGuestsOfThread',
  'updateMarksListening',
];

test('all participants split modules stay at or below the 600-line cap', () => {
  for (const mod of SPLIT_MODULES) {
    const lines = lineCount(read(path.join('web', 'js', mod)));
    assert.ok(lines <= 600, `web/js/${mod} exceeds 600 lines (${lines})`);
  }
});

test('all participants split modules are registered in web/pwa/sw.js', () => {
  const sw = read('web/pwa/sw.js');
  for (const mod of SPLIT_MODULES) {
    assert.ok(sw.includes(`'${mod}'`), `web/pwa/sw.js is missing '${mod}'`);
  }
});

test('participants sub-modules stay leaf modules without importing participants.js or each other', () => {
  for (const mod of ['participants-gauge.js', 'participants-actions.js']) {
    const src = read(path.join('web', 'js', mod));
    assert.doesNotMatch(src, /from\s+['"]\.\/participants(?:-[a-z]+)?\.js['"]/,
      `web/js/${mod} must not import participants.js or a sibling`);
  }
});

test('participants.js is removed from FROZEN_JS_OVER_CAP in architecture.test.mjs', () => {
  const arch = read('tests/front/architecture.test.mjs');
  const blockStart = arch.indexOf('const FROZEN_JS_OVER_CAP = {');
  const blockEnd = arch.indexOf('};', blockStart);
  assert.ok(blockStart > 0 && blockEnd > blockStart);
  const frozenBlock = arch.slice(blockStart, blockEnd);
  assert.doesNotMatch(frozenBlock, /'participants\.js'\s*:/, 'participants.js must be removed from FROZEN_JS_OVER_CAP');
});

test('participants split modules introduce zero innerHTML/outerHTML/insertAdjacentHTML', () => {
  for (const mod of SPLIT_MODULES) {
    const src = read(path.join('web', 'js', mod));
    assert.doesNotMatch(src, /\.(?:innerHTML|outerHTML|insertAdjacentHTML)\b/,
      `web/js/${mod} must not use raw HTML injection`);
  }
});

test('participants.js preserves all 10 public exports', () => {
  const src = read('web/js/participants.js');
  for (const sym of PUBLIC_EXPORTS) {
    const re = new RegExp(`(?:export\\s+(?:async\\s+)?function\\s+${sym}\\b|export\\s*\\{[^}]*\\b${sym}\\b[^}]*\\})`);
    assert.match(src, re, `web/js/participants.js must keep public export '${sym}'`);
  }
});
