// Regression guard for P2 Wave 10a: splitting web/js/plans.js (1,172 lines) into
// four cohesive <= 600-line modules (plans.js, plans-shared.js, plans-tiles.js,
// plans-popover.js) with acyclic imports, sw.js parity, preserved refreshPlans and
// startPlans exports, and removal from FROZEN_JS_OVER_CAP.
// COMMAND: node --test tests/front/front-p2-plans-split.test.mjs
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';

const ROOT = fileURLToPath(new URL('../..', import.meta.url));
const WEB = join(ROOT, 'web');
const JS_CAP = 600;

const SPLIT_MODULES = [
  'plans.js',
  'plans-shared.js',
  'plans-tiles.js',
  'plans-popover.js',
];

function lineCount(text) {
  return text.replace(/\r?\n$/, '').split(/\r?\n/).length;
}

function readJs(name) {
  return readFileSync(join(WEB, 'js', name), 'utf8');
}

const SW_JS = readFileSync(join(WEB, 'pwa/sw.js'), 'utf8');
const ARCH_TEST = readFileSync(join(ROOT, 'tests/front/architecture.test.mjs'), 'utf8');

test('all plans split modules stay at or below the 600-line cap', () => {
  for (const name of SPLIT_MODULES) {
    const lines = lineCount(readJs(name));
    assert.ok(
      lines <= JS_CAP,
      `web/js/${name} has ${lines} lines, exceeding the ${JS_CAP}-line cap`,
    );
  }
});

test('all plans split modules are registered in sw.js MODULES', () => {
  for (const name of SPLIT_MODULES) {
    assert.match(
      SW_JS,
      new RegExp(`'${name.replace('.', '\\.')}'`),
      `web/pwa/sw.js must register ${name}`,
    );
  }
});

test('plans.js preserves its public refreshPlans and startPlans exports', () => {
  const src = readJs('plans.js');
  assert.match(src, /export\s+function\s+refreshPlans\b/);
  assert.match(src, /export\s+function\s+startPlans\b/);
});

test('module dependency graph is acyclic: sub-modules never import plans.js or siblings', () => {
  const shared = readJs('plans-shared.js');
  assert.doesNotMatch(shared, /from\s+['"]\.\/plans(?:-(?:tiles|popover))?\.js['"]/);
  for (const name of ['plans-tiles.js', 'plans-popover.js']) {
    const src = readJs(name);
    assert.doesNotMatch(
      src,
      /from\s+['"]\.\/plans(?:-(?:tiles|popover))?\.js['"]/,
      `${name} must only import plans-shared.js`,
    );
  }
});

test('plans.js is removed from FROZEN_JS_OVER_CAP in architecture.test.mjs', () => {
  const frozenBlock = ARCH_TEST.slice(
    ARCH_TEST.indexOf('const FROZEN_JS_OVER_CAP = {'),
    ARCH_TEST.indexOf('};', ARCH_TEST.indexOf('const FROZEN_JS_OVER_CAP = {')),
  );
  assert.doesNotMatch(frozenBlock, /'plans\.js'\s*:/, 'plans.js must be removed from FROZEN_JS_OVER_CAP');
});

test('none of the plans split modules use innerHTML-family sinks', () => {
  for (const name of SPLIT_MODULES) {
    assert.doesNotMatch(
      readJs(name),
      /\.(?:innerHTML|outerHTML|insertAdjacentHTML)\b/,
      `web/js/${name} must not use innerHTML-family sinks`,
    );
  }
});
