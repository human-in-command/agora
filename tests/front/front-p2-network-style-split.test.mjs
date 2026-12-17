// Regression guard for P2 Wave 18a: splitting web/js/network-style.js (763 lines) into
// two cohesive <= 600-line modules (network-style.js, network-style-3d.js) with acyclic
// imports, sw.js parity, zero innerHTML, and all 25 public exports preserved.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..', '..');

const read = (rel) => readFileSync(path.join(ROOT, rel), 'utf8');
const lineCount = (s) => (s.length === 0 ? 0 : s.split(/\r?\n/).length);

const SPLIT_MODULES = [
  'network-style.js',
  'network-style-3d.js',
];

const PUBLIC_EXPORTS = [
  'DA',
  'currentTrack',
  'drawBase',
  'drawBandBar',
  'drawBurst',
  'drawCrown',
  'drawCrystal',
  'drawDisk',
  'drawEngraving',
  'drawFramePlate',
  'drawFut',
  'drawGlass',
  'drawHaloSlot',
  'drawHead',
  'drawLinter',
  'drawPlinth',
  'drawRing',
  'drawRingHuman',
  'drawSky',
  'drawSlice',
  'makeIsland',
  'makeUnite',
  'sceneCurrentFloor',
  'vault',
  'vaultRotation',
];

test('all network-style split modules stay at or below the 600-line cap', () => {
  for (const mod of SPLIT_MODULES) {
    const lines = lineCount(read(path.join('web', 'js', mod)));
    assert.ok(lines <= 600, `web/js/${mod} exceeds 600 lines (${lines})`);
  }
});

test('all network-style split modules are registered in web/pwa/sw.js', () => {
  const sw = read('web/pwa/sw.js');
  for (const mod of SPLIT_MODULES) {
    assert.ok(sw.includes(`'${mod}'`), `web/pwa/sw.js is missing '${mod}'`);
  }
});

test('network-style-3d.js stays a leaf module without importing network-style.js', () => {
  const src = read('web/js/network-style-3d.js');
  assert.doesNotMatch(src, /from\s+['"]\.\/network-style\.js['"]/,
    'network-style-3d.js must stay a leaf module');
});

test('network-style.js is removed from FROZEN_JS_OVER_CAP in architecture.test.mjs', () => {
  const arch = read('tests/front/architecture.test.mjs');
  const blockStart = arch.indexOf('const FROZEN_JS_OVER_CAP = {');
  const blockEnd = arch.indexOf('};', blockStart);
  assert.ok(blockStart > 0 && blockEnd > blockStart);
  const frozenBlock = arch.slice(blockStart, blockEnd);
  assert.doesNotMatch(frozenBlock, /'network-style\.js'\s*:/, 'network-style.js must be removed from FROZEN_JS_OVER_CAP');
});

test('network-style split modules introduce zero innerHTML/outerHTML/insertAdjacentHTML', () => {
  for (const mod of SPLIT_MODULES) {
    const src = read(path.join('web', 'js', mod));
    assert.doesNotMatch(src, /\.(?:innerHTML|outerHTML|insertAdjacentHTML)\b/,
      `web/js/${mod} must not use raw HTML injection`);
  }
});

test('network-style.js preserves all 25 public exports in bare Node without DOM', async () => {
  const NS = await import(new URL('../../web/js/network-style.js', import.meta.url));
  for (const sym of PUBLIC_EXPORTS) {
    assert.ok(sym in NS, `web/js/network-style.js is missing public export '${sym}'`);
  }
});
