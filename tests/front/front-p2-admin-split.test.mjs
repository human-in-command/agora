// Regression guard for P2 Wave 18b: splitting web/js/admin.js (646 lines) into two
// cohesive <= 600-line modules (admin.js, admin-logins.js) with acyclic imports,
// sw.js parity, zero innerHTML, and all 7 remaining public exports preserved
// (enrollDesk left with #1039-5: one block to plug a machine, the connect panel).
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..', '..');

const read = (rel) => readFileSync(path.join(ROOT, rel), 'utf8');
const lineCount = (s) => (s.length === 0 ? 0 : s.split(/\r?\n/).length);

const SPLIT_MODULES = [
  'admin.js',
  'admin-logins.js',
];

const PUBLIC_EXPORTS = [
  'enrollCard',
  'freshAnnouncement',
  'loadLogins',
  'machineAdmin',
  'readAdminMachines',
  'readEnrollments',
  'removedBlock',
];

test('all admin split modules stay at or below the 600-line cap', () => {
  for (const mod of SPLIT_MODULES) {
    const lines = lineCount(read(path.join('web', 'js', mod)));
    assert.ok(lines <= 600, `web/js/${mod} exceeds 600 lines (${lines})`);
  }
});

test('all admin split modules are registered in web/pwa/sw.js', () => {
  const sw = read('web/pwa/sw.js');
  for (const mod of SPLIT_MODULES) {
    assert.ok(sw.includes(`'${mod}'`), `web/pwa/sw.js is missing '${mod}'`);
  }
});

test('admin-logins.js stays a leaf module without importing admin.js', () => {
  const src = read('web/js/admin-logins.js');
  assert.doesNotMatch(src, /from\s+['"]\.\/admin\.js['"]/,
    'admin-logins.js must stay a leaf module');
});

test('admin.js is removed from FROZEN_JS_OVER_CAP in architecture.test.mjs', () => {
  const arch = read('tests/front/architecture.test.mjs');
  const blockStart = arch.indexOf('const FROZEN_JS_OVER_CAP = {');
  const blockEnd = arch.indexOf('};', blockStart);
  assert.ok(blockStart > 0 && blockEnd > blockStart);
  const frozenBlock = arch.slice(blockStart, blockEnd);
  assert.doesNotMatch(frozenBlock, /'admin\.js'\s*:/, 'admin.js must be removed from FROZEN_JS_OVER_CAP');
});

test('admin split modules introduce zero innerHTML/outerHTML/insertAdjacentHTML', () => {
  for (const mod of SPLIT_MODULES) {
    const src = read(path.join('web', 'js', mod));
    assert.doesNotMatch(src, /\.(?:innerHTML|outerHTML|insertAdjacentHTML)\b/,
      `web/js/${mod} must not use raw HTML injection`);
  }
});

test('admin.js preserves all 7 public exports', () => {
  const src = read('web/js/admin.js');
  for (const sym of PUBLIC_EXPORTS) {
    const re = new RegExp(`(?:export\\s+(?:async\\s+)?function\\s+${sym}\\b|export\\s*\\{[^}]*\\b${sym}\\b[^}]*\\})`);
    assert.match(src, re, `web/js/admin.js must keep public export '${sym}'`);
  }
});
