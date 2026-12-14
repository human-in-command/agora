// Regression guard for P2 Wave 22b: splitting web/js/sessions-pure.js (607 lines)
// into two cohesive <= 600-line DOM-free pure modules (sessions-pure.js,
// sessions-gauges-pure.js) with acyclic imports, sw.js parity, and all exports preserved.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..', '..');

const read = (rel) => readFileSync(path.join(ROOT, rel), 'utf8');
const lineCount = (s) => (s.length === 0 ? 0 : s.split(/\r?\n/).length - (s.endsWith('\n') ? 1 : 0));

const SPLIT_MODULES = [
  'sessions-pure.js',
  'sessions-gauges-pure.js',
];

const GAUGE_EXPORTS = [
  'GAUGE_THRESHOLD',
  'ALERT_THRESHOLD',
  'ringLevel',
  'maxText',
  'measureState',
  'contextText',
  'contextTitle',
  'workGauge',
  'contextGauge',
  'contextTooLarge',
];

test('all sessions-pure split modules stay at or below the 600-line cap', () => {
  for (const mod of SPLIT_MODULES) {
    const lines = lineCount(read(path.join('web', 'js', mod)));
    assert.ok(lines <= 600, `web/js/${mod} exceeds 600 lines (${lines})`);
  }
});

test('all sessions-pure split modules are registered in web/pwa/sw.js', () => {
  const sw = read('web/pwa/sw.js');
  for (const mod of SPLIT_MODULES) {
    assert.ok(sw.includes(`'${mod}'`), `web/pwa/sw.js is missing '${mod}'`);
  }
});

test('sessions-gauges-pure.js stays a leaf pure module without importing sessions-pure.js', () => {
  const src = read('web/js/sessions-gauges-pure.js');
  assert.doesNotMatch(src, /from\s+['"]\.\/sessions-pure\.js['"]/,
    'sessions-gauges-pure.js must stay a leaf module');
});

test('sessions-pure.js is removed from FROZEN_JS_OVER_CAP in architecture.test.mjs', () => {
  const arch = read('tests/front/architecture.test.mjs');
  const blockStart = arch.indexOf('const FROZEN_JS_OVER_CAP = {');
  const blockEnd = arch.indexOf('};', blockStart);
  assert.ok(blockStart > 0 && blockEnd > blockStart);
  const frozenBlock = arch.slice(blockStart, blockEnd);
  assert.doesNotMatch(frozenBlock, /'sessions-pure\.js'\s*:/,
    'sessions-pure.js must be removed from FROZEN_JS_OVER_CAP');
});

test('sessions-pure.js re-exports all 10 gauge/context symbols from sessions-gauges-pure.js', async () => {
  const S = await import('../../web/js/sessions-pure.js');
  const G = await import('../../web/js/sessions-gauges-pure.js');
  for (const sym of GAUGE_EXPORTS) {
    assert.equal(S[sym], G[sym], `sessions-pure.js must re-export '${sym}' identically`);
  }
});
