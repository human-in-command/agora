// Regression guard for P2 Wave 15a: splitting web/js/core.js (847 lines) into three
// cohesive <= 600-line modules (core.js, core-dom.js, core-ident.js) with acyclic
// imports, sw.js parity, zero innerHTML, and all public exports preserved.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..', '..');

const read = (rel) => readFileSync(path.join(ROOT, rel), 'utf8');
const lineCount = (s) => (s.length === 0 ? 0 : s.split(/\r?\n/).length);

const SPLIT_MODULES = [
  'core.js',
  'core-dom.js',
  'core-ident.js',
];

const PUBLIC_EXPORTS = [
  '$', '$$', 'DECISION_KIND', 'ENROLL_STATE', 'HUMAN_TYPE', 'ORDER_STATE',
  'PL_SESSION_STATE', 'SESSION_STATE', 'THREAD_STATE', 'TIER', 'afterAction',
  'ageS', 'ago', 'agoView', 'all', 'api', 'appendAll', 'byRepo', 'call', 'clear',
  'clearTints', 'copyButton', 'copyNotice', 'copyText', 'doSessionName',
  'editorialSlotColors', 'errorBox', 'fmtHM', 'fmtHMS', 'h', 'hasRepo',
  'humanAgent', 'ident', 'identText', 'ifText', 'inResumption', 'lifeAgeS',
  'machineLabel', 'modelBadge', 'modelLabel', 'navigate', 'now', 'parse', 'plural',
  'readFile', 'recordServerClock', 'reopenApi', 'repoHead', 'sendFile',
  'sessionAddress', 'sessionNameEl', 'sessionState', 'sessionStyle', 'signal',
  'span', 'statePill', 'statePoint', 'svgIcon', 'tag', 'textPresence',
  'timeDateWhen', 'toolLabel', 'toolName', 'viewText', 'when',
];

test('all core split modules stay at or below the 600-line cap', () => {
  for (const mod of SPLIT_MODULES) {
    const lines = lineCount(read(path.join('web', 'js', mod)));
    assert.ok(lines <= 600, `web/js/${mod} exceeds 600 lines (${lines})`);
  }
});

test('all core split modules are registered in web/pwa/sw.js', () => {
  const sw = read('web/pwa/sw.js');
  for (const mod of SPLIT_MODULES) {
    assert.ok(sw.includes(`'${mod}'`), `web/pwa/sw.js is missing '${mod}'`);
  }
});

test('core-dom.js and core-ident.js form a strict DAG without importing core.js', () => {
  const domSrc = read('web/js/core-dom.js');
  const identSrc = read('web/js/core-ident.js');
  assert.doesNotMatch(domSrc, /from\s+['"]\.\/core(?:-ident)?\.js['"]/,
    'core-dom.js must stay a leaf module');
  assert.doesNotMatch(identSrc, /from\s+['"]\.\/core\.js['"]/,
    'core-ident.js must not import core.js');
});

test('core.js is removed from FROZEN_JS_OVER_CAP in architecture.test.mjs', () => {
  const arch = read('tests/front/architecture.test.mjs');
  const blockStart = arch.indexOf('const FROZEN_JS_OVER_CAP = {');
  const blockEnd = arch.indexOf('};', blockStart);
  assert.ok(blockStart > 0 && blockEnd > blockStart);
  const frozenBlock = arch.slice(blockStart, blockEnd);
  assert.doesNotMatch(frozenBlock, /'core\.js'\s*:/, 'core.js must be removed from FROZEN_JS_OVER_CAP');
});

test('core split modules introduce zero innerHTML/outerHTML/insertAdjacentHTML', () => {
  for (const mod of SPLIT_MODULES) {
    const src = read(path.join('web', 'js', mod));
    assert.doesNotMatch(src, /\.(?:innerHTML|outerHTML|insertAdjacentHTML)\b/,
      `web/js/${mod} must not use raw HTML injection`);
  }
});

test('core.js preserves all public exports in bare Node without DOM', async () => {
  const Core = await import(new URL('../../web/js/core.js', import.meta.url));
  for (const sym of PUBLIC_EXPORTS) {
    assert.ok(sym in Core, `web/js/core.js is missing public export '${sym}'`);
  }
});
