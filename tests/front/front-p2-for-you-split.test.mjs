// Regression guard for P2 Wave 11b: splitting web/js/for-you.js (2,874 lines) into
// six cohesive <= 600-line modules (for-you.js, for-you-shared.js, for-you-questions.js,
// for-you-stack.js, for-you-ops.js, for-you-governance.js) with acyclic imports, sw.js
// parity, preserved public exports, and removal from FROZEN_JS_OVER_CAP.
// COMMAND: node --test tests/front/front-p2-for-you-split.test.mjs
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';

const ROOT = fileURLToPath(new URL('../..', import.meta.url));
const WEB = join(ROOT, 'web');
const JS_CAP = 600;

const SPLIT_MODULES = [
  'for-you.js',
  'for-you-shared.js',
  'for-you-questions.js',
  'for-you-stack.js',
  'for-you-ops.js',
  'for-you-governance.js',
];

const PUBLIC_EXPORTS = [
  'ptData', 'ptDone', 'ptPost', 'PROGRESS_CHECK', 'ptQuestion',
  'sessionsSilent', 'forgetForYou', 'armNotification', 'refreshForYou',
];

function lineCount(text) {
  return text.replace(/\r?\n$/, '').split(/\r?\n/).length;
}

function readJs(name) {
  return readFileSync(join(WEB, 'js', name), 'utf8');
}

const SW_JS = readFileSync(join(WEB, 'pwa/sw.js'), 'utf8');
const ARCH_TEST = readFileSync(join(ROOT, 'tests/front/architecture.test.mjs'), 'utf8');

test('all for-you split modules stay at or below the 600-line cap', () => {
  for (const name of SPLIT_MODULES) {
    const lines = lineCount(readJs(name));
    assert.ok(
      lines <= JS_CAP,
      `web/js/${name} has ${lines} lines, exceeding the ${JS_CAP}-line cap`,
    );
  }
});

test('all for-you split modules are registered in sw.js MODULES', () => {
  for (const name of SPLIT_MODULES) {
    assert.match(
      SW_JS,
      new RegExp(`'${name.replace('.', '\\.')}'`),
      `web/pwa/sw.js must register ${name}`,
    );
  }
});

test('for-you.js preserves all 9 public exports', () => {
  const src = readJs('for-you.js');
  for (const sym of PUBLIC_EXPORTS) {
    const exported = new RegExp(`export\\s+(?:async\\s+)?(?:function|const|let)\\s+${sym}\\b`).test(src)
      || new RegExp(`export\\s*\\{[^}]*\\b${sym}\\b[^}]*\\}`).test(src);
    assert.ok(exported, `web/js/for-you.js must preserve export ${sym}`);
  }
});

test('module dependency graph is acyclic: sub-modules never import for-you.js or siblings', () => {
  const shared = readJs('for-you-shared.js');
  assert.doesNotMatch(shared, /from\s+['"]\.\/for-you(?:-(?:questions|stack|ops|governance))?\.js['"]/);
  for (const name of ['for-you-questions.js', 'for-you-stack.js', 'for-you-ops.js', 'for-you-governance.js']) {
    const src = readJs(name);
    assert.doesNotMatch(
      src,
      /from\s+['"]\.\/for-you(?:-(?:questions|stack|ops|governance))?\.js['"]/,
      `${name} must only import for-you-shared.js and for-you-pure.js`,
    );
  }
});

test('for-you.js is removed from FROZEN_JS_OVER_CAP in architecture.test.mjs', () => {
  const frozenBlock = ARCH_TEST.slice(
    ARCH_TEST.indexOf('const FROZEN_JS_OVER_CAP = {'),
    ARCH_TEST.indexOf('};', ARCH_TEST.indexOf('const FROZEN_JS_OVER_CAP = {')),
  );
  assert.doesNotMatch(frozenBlock, /'for-you\.js'\s*:/, 'for-you.js must be removed from FROZEN_JS_OVER_CAP');
});

test('none of the for-you split modules use innerHTML-family sinks', () => {
  for (const name of SPLIT_MODULES) {
    assert.doesNotMatch(
      readJs(name),
      /\.(?:innerHTML|outerHTML|insertAdjacentHTML)\b/,
      `web/js/${name} must not use innerHTML-family sinks`,
    );
  }
});
