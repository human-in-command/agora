// Wave 6b P2: people.js split (1160 L -> 3 cohesive <= 600-line modules)
// and removal of people.js from FROZEN_JS_OVER_CAP.
// Pure static verification (zero DOM, zero server, zero external deps).
//
// COMMAND (from the repository root):
//   node --test tests/front/front-p2-people-split.test.mjs

import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..');
const JS_DIR = path.join(ROOT, 'web/js');
const SW_SRC = fs.readFileSync(path.join(ROOT, 'web/pwa/sw.js'), 'utf8');
const ARCH_SRC = fs.readFileSync(path.join(ROOT, 'tests/front/architecture.test.mjs'), 'utf8');

const SPLIT_MODULES = [
  'people.js',
  'people-members.js',
  'people-ui.js',
];

const JS_CAP = 600;

function lineCount(text) {
  if (!text) return 0;
  return text.replace(/\r?\n$/, '').split(/\r?\n/).length;
}

test('all three people modules stay at or under the 600-line cap', () => {
  for (const mod of SPLIT_MODULES) {
    const full = path.join(JS_DIR, mod);
    assert.ok(fs.existsSync(full), `missing web/js/${mod}`);
    const n = lineCount(fs.readFileSync(full, 'utf8'));
    assert.ok(n <= JS_CAP, `web/js/${mod} counts ${n} lines (> ${JS_CAP} cap)`);
  }
});

test('all three people modules are registered in web/pwa/sw.js MODULES', () => {
  const m = SW_SRC.match(/const MODULES\s*=\s*\[([\s\S]*?)\];/);
  assert.ok(m, 'MODULES array must be present in web/pwa/sw.js');
  const registered = new Set([...m[1].matchAll(/'([^']+)'/g)].map((x) => x[1]));
  for (const mod of SPLIT_MODULES) {
    assert.ok(registered.has(mod), `web/pwa/sw.js MODULES missing '${mod}'`);
  }
});

test('public API, wiring, and acyclic dependency direction hold', () => {
  const peopleSrc = fs.readFileSync(path.join(JS_DIR, 'people.js'), 'utf8');
  const membersSrc = fs.readFileSync(path.join(JS_DIR, 'people-members.js'), 'utf8');
  const uiSrc = fs.readFileSync(path.join(JS_DIR, 'people-ui.js'), 'utf8');

  assert.match(peopleSrc, /export async function loadPeople\(/);
  assert.match(peopleSrc, /export \{ linkCode, openInvitation \}/);
  assert.match(peopleSrc, /from '\.\/people-members\.js'/);
  assert.match(peopleSrc, /from '\.\/people-ui\.js'/);
  assert.match(membersSrc, /from '\.\/people-ui\.js'/);
  assert.doesNotMatch(membersSrc, /from '\.\/people\.js'/, 'people-members.js must not import people.js');
  assert.doesNotMatch(uiSrc, /from '\.\/people(?:-members)?\.js'/, 'people-ui.js must not import people.js or people-members.js');
});

test('people.js is removed from FROZEN_JS_OVER_CAP and none of the split modules use innerHTML-family', () => {
  const frozenBlock = ARCH_SRC.match(/const FROZEN_JS_OVER_CAP\s*=\s*\{([\s\S]*?)\};/);
  assert.ok(frozenBlock, 'FROZEN_JS_OVER_CAP must be present in architecture.test.mjs');
  assert.doesNotMatch(
    frozenBlock[1],
    /'people\.js'/,
    'people.js must be removed from FROZEN_JS_OVER_CAP once split <= 600 lines',
  );
  for (const mod of SPLIT_MODULES) {
    const src = fs.readFileSync(path.join(JS_DIR, mod), 'utf8');
    assert.doesNotMatch(
      src,
      /\.(innerHTML|outerHTML|insertAdjacentHTML)\b/,
      `web/js/${mod} must not use innerHTML-family`,
    );
  }
});
