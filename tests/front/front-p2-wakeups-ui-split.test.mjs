// Regression guard for P2 Wave 19b: splitting web/js/wakeups-ui.js (618 lines) into
// two cohesive <= 600-line modules (wakeups-ui.js, wakeups-ui-sections.js) with acyclic
// imports, sw.js parity, zero innerHTML, and formWakeup preserved.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..', '..');

const read = (rel) => readFileSync(path.join(ROOT, rel), 'utf8');
const lineCount = (s) => (s.length === 0 ? 0 : s.split(/\r?\n/).length - (s.endsWith('\n') ? 1 : 0));

const SPLIT_MODULES = [
  'wakeups-ui.js',
  'wakeups-ui-sections.js',
];

test('all wakeups-ui split modules stay at or below the 600-line cap', () => {
  for (const mod of SPLIT_MODULES) {
    const lines = lineCount(read(path.join('web', 'js', mod)));
    assert.ok(lines <= 600, `web/js/${mod} exceeds 600 lines (${lines})`);
  }
});

test('all wakeups-ui split modules are registered in web/pwa/sw.js', () => {
  const sw = read('web/pwa/sw.js');
  for (const mod of SPLIT_MODULES) {
    assert.ok(sw.includes(`'${mod}'`), `web/pwa/sw.js is missing '${mod}'`);
  }
});

test('wakeups-ui-sections.js stays a leaf module without importing wakeups-ui.js', () => {
  const src = read('web/js/wakeups-ui-sections.js');
  assert.doesNotMatch(src, /from\s+['"]\.\/wakeups-ui\.js['"]/,
    'wakeups-ui-sections.js must stay a leaf module');
});

test('wakeups-ui.js is removed from FROZEN_JS_OVER_CAP in architecture.test.mjs', () => {
  const arch = read('tests/front/architecture.test.mjs');
  const blockStart = arch.indexOf('const FROZEN_JS_OVER_CAP = {');
  const blockEnd = arch.indexOf('};', blockStart);
  assert.ok(blockStart > 0 && blockEnd > blockStart);
  const frozenBlock = arch.slice(blockStart, blockEnd);
  assert.doesNotMatch(frozenBlock, /'wakeups-ui\.js'\s*:/, 'wakeups-ui.js must be removed from FROZEN_JS_OVER_CAP');
});

test('wakeups-ui split modules introduce zero innerHTML/outerHTML/insertAdjacentHTML', () => {
  for (const mod of SPLIT_MODULES) {
    const src = read(path.join('web', 'js', mod));
    assert.doesNotMatch(src, /\.(?:innerHTML|outerHTML|insertAdjacentHTML)\b/,
      `web/js/${mod} must not use raw HTML injection`);
  }
});

test('wakeups-ui.js preserves its public formWakeup export and imports tn for bound pluralization', () => {
  const src = read('web/js/wakeups-ui.js');
  assert.match(src, /export\s+function\s+formWakeup\b/,
    'web/js/wakeups-ui.js must keep public export formWakeup');
  assert.match(src, /import\s*\{[^}]*\btn\b[^}]*\}\s*from\s*['"]\.\/i18n-pure\.js['"]/,
    'web/js/wakeups-ui.js must import tn from i18n-pure.js');
});
