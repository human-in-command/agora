// Wave 5b P2: documents-screen.js split (829 L -> 2 cohesive <= 600-line modules)
// and removal of documents-screen.js from FROZEN_JS_OVER_CAP.
// Pure static verification (zero DOM, zero server, zero external deps).
//
// COMMAND (from the repository root):
//   node --test tests/front/front-p2-documents-screen-split.test.mjs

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
  'documents-screen.js',
  'documents-screen-views.js',
];

const JS_CAP = 600;

function lineCount(text) {
  if (!text) return 0;
  return text.replace(/\r?\n$/, '').split(/\r?\n/).length;
}

test('both documents-screen modules stay at or under the 600-line cap', () => {
  for (const mod of SPLIT_MODULES) {
    const full = path.join(JS_DIR, mod);
    assert.ok(fs.existsSync(full), `missing web/js/${mod}`);
    const n = lineCount(fs.readFileSync(full, 'utf8'));
    assert.ok(n <= JS_CAP, `web/js/${mod} counts ${n} lines (> ${JS_CAP} cap)`);
  }
});

test('both modules are registered in web/pwa/sw.js MODULES', () => {
  const m = SW_SRC.match(/const MODULES\s*=\s*\[([\s\S]*?)\];/);
  assert.ok(m, 'MODULES array must be present in web/pwa/sw.js');
  const registered = new Set([...m[1].matchAll(/'([^']+)'/g)].map((x) => x[1]));
  for (const mod of SPLIT_MODULES) {
    assert.ok(registered.has(mod), `web/pwa/sw.js MODULES missing '${mod}'`);
  }
});

test('public API, wiring, and acyclic dependency direction hold', () => {
  const screenSrc = fs.readFileSync(path.join(JS_DIR, 'documents-screen.js'), 'utf8');
  const viewsSrc = fs.readFileSync(path.join(JS_DIR, 'documents-screen-views.js'), 'utf8');

  assert.match(screenSrc, /export function openDocumentsScreen\(/);
  assert.match(screenSrc, /export function updateLayerDocument\(/);
  assert.match(screenSrc, /from '\.\/documents-screen-views\.js'/);
  assert.match(viewsSrc, /export async function mountMarkdown\(/);
  assert.match(viewsSrc, /export async function mountFiles\(/);
  assert.doesNotMatch(
    viewsSrc,
    /from '\.\/documents-screen\.js'/,
    'documents-screen-views.js must not import documents-screen.js (no cycle)',
  );
});

test('documents-screen.js is removed from FROZEN_JS_OVER_CAP and neither module uses innerHTML-family', () => {
  const frozenBlock = ARCH_SRC.match(/const FROZEN_JS_OVER_CAP\s*=\s*\{([\s\S]*?)\};/);
  assert.ok(frozenBlock, 'FROZEN_JS_OVER_CAP must be present in architecture.test.mjs');
  assert.doesNotMatch(
    frozenBlock[1],
    /'documents-screen\.js'/,
    'documents-screen.js must be removed from FROZEN_JS_OVER_CAP once split <= 600 lines',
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
