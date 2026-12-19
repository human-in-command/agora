// The Network scene is cut into modules (lot B5); network-scene.js stays the facade the app
// loads lazily. What app.js and network.js read from it must stay exported there.
//
// COMMAND: node --test tests/front/network-scene-facade.test.mjs
import assert from 'node:assert/strict';
import test from 'node:test';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

const JS = fileURLToPath(new URL('../../web/js/', import.meta.url));
const read = (f) => readFileSync(JS + f, 'utf8');

function exportedNames(src) {
  const names = new Set();
  for (const m of src.matchAll(/^export\s+(?:async\s+)?(?:function\*?|const|let|class)\s+([\w$]+)/gm)) names.add(m[1]);
  for (const m of src.matchAll(/^export\s*\{([^}]*)\}/gm)) {
    for (const x of m[1].split(',')) { const n = x.trim().split(/\s+as\s+/).pop(); if (n) names.add(n); }
  }
  return names;
}

test('network-scene.js exports what app.js/screens.js read from the lazily loaded scene', () => {
  const app = read('app.js') + '\n' + read('screens.js');
  const used = new Set();
  for (const m of app.matchAll(/\bsceneMod\.([A-Za-z_$][\w$]*)/g)) used.add(m[1]);
  // `m` is the scene module inside the lazy loader callbacks
  for (const m of app.matchAll(/loadSceneMod\(\)\.then\(\(m\)[^\n]*/g)) {
    for (const x of m[0].matchAll(/\bm\.([A-Za-z_$][\w$]*)\(/g)) used.add(x[1]);
  }
  assert.ok(used.size >= 4, 'the scan found the scene members screens.js reads');
  const have = exportedNames(read('network-scene.js'));
  for (const n of used) assert.ok(have.has(n), `network-scene.js must export ${n} (read by screens.js)`);
});

test('network-scene.js exports what network.js imports from it', () => {
  const net = read('network.js');
  const m = net.match(/import\s*\{([^}]*)\}\s*from\s*'\.\/network-scene\.js'/);
  assert.ok(m, 'network.js imports from network-scene.js');
  const have = exportedNames(read('network-scene.js'));
  for (const x of m[1].split(',')) {
    const n = x.trim().split(/\s+as\s+/)[0];
    if (n) assert.ok(have.has(n), `network-scene.js must export ${n} (read by network.js)`);
  }
});
