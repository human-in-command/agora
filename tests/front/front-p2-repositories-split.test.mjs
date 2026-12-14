// Regression guard for P2 Wave 9b: splitting web/js/repositories.js (1,886 lines)
// into six cohesive <= 600-line modules (repositories.js, repositories-shared.js,
// repositories-catalog.js, repositories-cards.js, repositories-governance.js,
// repositories-forms.js) with acyclic imports, sw.js parity, preserved exports,
// and removal from FROZEN_JS_OVER_CAP.
// COMMAND: node --test tests/front/front-p2-repositories-split.test.mjs
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';

const ROOT = fileURLToPath(new URL('../..', import.meta.url));
const WEB = join(ROOT, 'web');
const JS_CAP = 600;

const SPLIT_MODULES = [
  'repositories.js',
  'repositories-shared.js',
  'repositories-catalog.js',
  'repositories-cards.js',
  'repositories-governance.js',
  'repositories-forms.js',
];

function lineCount(text) {
  return text.replace(/\r?\n$/, '').split(/\r?\n/).length;
}

function readJs(name) {
  return readFileSync(join(WEB, 'js', name), 'utf8');
}

const SW_JS = readFileSync(join(WEB, 'pwa/sw.js'), 'utf8');
const ARCH_TEST = readFileSync(join(ROOT, 'tests/front/architecture.test.mjs'), 'utf8');

test('all repositories split modules stay at or below the 600-line cap', () => {
  for (const name of SPLIT_MODULES) {
    const lines = lineCount(readJs(name));
    assert.ok(
      lines <= JS_CAP,
      `web/js/${name} has ${lines} lines, exceeding the ${JS_CAP}-line cap`,
    );
  }
});

test('all repositories split modules are registered in sw.js MODULES', () => {
  for (const name of SPLIT_MODULES) {
    assert.match(
      SW_JS,
      new RegExp(`'${name.replace('.', '\\.')}'`),
      `web/pwa/sw.js must register ${name}`,
    );
  }
});

test('repositories.js preserves its public askProject and loadRepositories exports', () => {
  const src = readJs('repositories.js');
  assert.match(src, /export\s+function\s+askProject\b/);
  assert.match(src, /export\s+async\s+function\s+loadRepositories\b/);
});

test('module dependency graph is acyclic: sub-modules never import repositories.js or siblings', () => {
  const shared = readJs('repositories-shared.js');
  assert.doesNotMatch(shared, /from\s+['"]\.\/repositories(?:-(?:catalog|cards|governance|forms))?\.js['"]/);
  for (const name of ['repositories-catalog.js', 'repositories-cards.js', 'repositories-governance.js', 'repositories-forms.js']) {
    const src = readJs(name);
    assert.doesNotMatch(
      src,
      /from\s+['"]\.\/repositories(?:-(?:catalog|cards|governance|forms))?\.js['"]/,
      `${name} must only import repositories-shared.js and repositories-pure.js`,
    );
  }
});

test('repositories.js is removed from FROZEN_JS_OVER_CAP in architecture.test.mjs', () => {
  const frozenBlock = ARCH_TEST.slice(
    ARCH_TEST.indexOf('const FROZEN_JS_OVER_CAP = {'),
    ARCH_TEST.indexOf('};', ARCH_TEST.indexOf('const FROZEN_JS_OVER_CAP = {')),
  );
  assert.doesNotMatch(frozenBlock, /'repositories\.js'\s*:/, 'repositories.js must be removed from FROZEN_JS_OVER_CAP');
});

test('none of the repositories split modules use innerHTML-family sinks', () => {
  for (const name of SPLIT_MODULES) {
    assert.doesNotMatch(
      readJs(name),
      /\.(?:innerHTML|outerHTML|insertAdjacentHTML)\b/,
      `web/js/${name} must not use innerHTML-family sinks`,
    );
  }
});
