// Regression guard for P2 Wave 16a: splitting web/js/session-actions.js (789 lines)
// into three cohesive <= 600-line modules (session-actions.js, session-actions-core.js,
// session-actions-strips.js) with acyclic imports, sw.js parity, zero innerHTML, and all
// 24 public exports preserved.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..', '..');

const read = (rel) => readFileSync(path.join(ROOT, rel), 'utf8');
const lineCount = (s) => (s.length === 0 ? 0 : s.split(/\r?\n/).length);

const SPLIT_MODULES = [
  'session-actions.js',
  'session-actions-core.js',
  'session-actions-strips.js',
];

const PUBLIC_EXPORTS = [
  'batchHandoffStrip',
  'closeMenu',
  'doOpenMenu',
  'effortStrip',
  'endEffect',
  'endText',
  'forgetSessions',
  'handoffNoteStrip',
  'handoffStrip',
  'humanItems',
  'menuButton',
  'menuIsOpen',
  'openThreadWith',
  'openThreads',
  'orphelinesStrip',
  'readScreenSessions',
  'readSessions',
  'renameStrip',
  'sessionItems',
  'strip',
  'terminateSessions',
  'terminateStrip',
  'threadAAddStrip',
  'threadSessionItems',
];

test('all session-actions split modules stay at or below the 600-line cap', () => {
  for (const mod of SPLIT_MODULES) {
    const lines = lineCount(read(path.join('web', 'js', mod)));
    assert.ok(lines <= 600, `web/js/${mod} exceeds 600 lines (${lines})`);
  }
});

test('all session-actions split modules are registered in web/pwa/sw.js', () => {
  const sw = read('web/pwa/sw.js');
  for (const mod of SPLIT_MODULES) {
    assert.ok(sw.includes(`'${mod}'`), `web/pwa/sw.js is missing '${mod}'`);
  }
});

test('session-actions sub-modules form a strict DAG without importing session-actions.js', () => {
  const coreSrc = read('web/js/session-actions-core.js');
  const stripsSrc = read('web/js/session-actions-strips.js');
  assert.doesNotMatch(coreSrc, /from\s+['"]\.\/session-actions(?:-strips)?\.js['"]/,
    'session-actions-core.js must stay a leaf module');
  assert.doesNotMatch(stripsSrc, /from\s+['"]\.\/session-actions\.js['"]/,
    'session-actions-strips.js must not import session-actions.js');
});

test('session-actions.js is removed from FROZEN_JS_OVER_CAP in architecture.test.mjs', () => {
  const arch = read('tests/front/architecture.test.mjs');
  const blockStart = arch.indexOf('const FROZEN_JS_OVER_CAP = {');
  const blockEnd = arch.indexOf('};', blockStart);
  assert.ok(blockStart > 0 && blockEnd > blockStart);
  const frozenBlock = arch.slice(blockStart, blockEnd);
  assert.doesNotMatch(frozenBlock, /'session-actions\.js'\s*:/, 'session-actions.js must be removed from FROZEN_JS_OVER_CAP');
});

test('session-actions split modules introduce zero innerHTML/outerHTML/insertAdjacentHTML', () => {
  for (const mod of SPLIT_MODULES) {
    const src = read(path.join('web', 'js', mod));
    assert.doesNotMatch(src, /\.(?:innerHTML|outerHTML|insertAdjacentHTML)\b/,
      `web/js/${mod} must not use raw HTML injection`);
  }
});

test('session-actions.js preserves all 24 public exports', () => {
  const src = read('web/js/session-actions.js');
  for (const sym of PUBLIC_EXPORTS) {
    const re = new RegExp(`(?:export\\s+(?:async\\s+)?function\\s+${sym}\\b|export\\s*\\{[^}]*\\b${sym}\\b[^}]*\\})`);
    assert.match(src, re, `web/js/session-actions.js must keep public export '${sym}'`);
  }
});
