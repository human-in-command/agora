// Wave 4b Lot 1: route-level dynamic import() keeps heavy secondary screens out of the
// static boot graph of web/js/app.js while preserving zero-bundler literal specifiers and
// architecture.test.mjs size caps.
//
// COMMAND (from repository root):
//   node --test tests/front/front-p2-lazy-routes.test.mjs

import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const TEST_DIR = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(TEST_DIR, '..', '..');
const JS_DIR = path.join(REPO_ROOT, 'web', 'js');

function readJs(name) {
  return readFileSync(path.join(JS_DIR, name), 'utf8');
}

function lineCount(content) {
  if (content === '') return 0;
  return content.split(/\r?\n/).length - (content.endsWith('\n') ? 1 : 0);
}

function stripComments(src) {
  return src.replace(/\/\*[\s\S]*?\*\//g, '').replace(/(^|[^:])\/\/.*$/gm, '$1');
}

function staticImports(name) {
  const cleaned = stripComments(readJs(name));
  const out = [];
  const patterns = [
    /\bimport\s+(?:[^'";]*?\s+from\s*)?['"](\.\/[^'"]+\.js)['"]/g,
    /\bexport\s+[^'";]*?\bfrom\s*['"](\.\/[^'"]+\.js)['"]/g,
  ];
  for (const re of patterns) {
    let m;
    while ((m = re.exec(cleaned)) !== null) out.push(m[1].slice(2));
  }
  return [...new Set(out)];
}

function dynamicImports(name) {
  const cleaned = stripComments(readJs(name));
  const out = [];
  const re = /\bimport\s*\(\s*['"](\.\/[^'"]+\.js)['"]\s*\)/g;
  let m;
  while ((m = re.exec(cleaned)) !== null) out.push(m[1].slice(2));
  return [...new Set(out)];
}

function staticReachable(entry) {
  const seen = new Set();
  const stack = [entry];
  while (stack.length) {
    const cur = stack.pop();
    if (seen.has(cur)) continue;
    seen.add(cur);
    for (const next of staticImports(cur)) {
      if (!seen.has(next)) stack.push(next);
    }
  }
  return seen;
}

const DEFERRED_SCREENS = [
  'network.js',
  'network-scene.js',
  'network-g5-pure.js',
  'network-style.js',
  'documents-screen.js',
  'decks-screen.js',
  'decks-margin.js',
  'repositories.js',
  'people.js',
  'people-pure.js',
  'usage.js',
  'usage-pure.js',
  'sessions.js',
  'all-documents.js',
  'admin-console.js',
  'admin-console-pure.js',
];

test('heavy secondary screens are absent from the static boot graph of app.js', () => {
  const boot = staticReachable('app.js');
  for (const mod of DEFERRED_SCREENS) {
    assert.equal(boot.has(mod), false, `${mod} must stay deferred off the static boot graph of app.js`);
  }
});

test('app.js and documents.js reference every lazy entry point via literal dynamic import()', () => {
  const appDyn = new Set([...dynamicImports('app.js'), ...dynamicImports('screens.js')]);
  for (const mod of [
    'network.js',
    'network-scene.js',
    'network-pure.js',
    'documents-screen.js',
    'all-documents.js',
    'admin.js',
    'admin-console.js',
    'repositories.js',
    'sessions.js',
    'usage.js',
    'people.js',
  ]) {
    assert.ok(appDyn.has(mod), `app.js/screens.js must lazy-load ./${mod} with a literal dynamic import()`);
  }
  const docsDyn = new Set(dynamicImports('documents.js'));
  assert.ok(docsDyn.has('documents-screen.js'), 'documents.js must lazy-load ./documents-screen.js');
  assert.equal(staticImports('documents.js').includes('documents-screen.js'), false);
  assert.equal(staticImports('thread-list.js').includes('network.js'), false);
});

test('modified entry modules respect frozen size caps from architecture.test.mjs', () => {
  assert.ok(lineCount(readJs('app.js')) <= 1164, `app.js exceeded 1164 lines (${lineCount(readJs('app.js'))})`);
  assert.ok(lineCount(readJs('thread-list.js')) <= 600, `thread-list.js exceeded 600 lines (${lineCount(readJs('thread-list.js'))})`);
  assert.ok(lineCount(readJs('documents.js')) <= 839, `documents.js exceeded 839 lines (${lineCount(readJs('documents.js'))})`);
});
