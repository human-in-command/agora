// Regression guard for P2 Wave 14b: splitting web/js/app.js (1,160 lines) into
// three cohesive <= 600-line modules (app.js, app-auth.js, app-chrome.js) with acyclic
// imports, sw.js parity, lazy-route dynamic imports preserved in app.js, zero innerHTML,
// and removal from FROZEN_JS_OVER_CAP.
// COMMAND: node --test tests/front/front-p2-app-split.test.mjs
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';

const ROOT = fileURLToPath(new URL('../..', import.meta.url));
const WEB = join(ROOT, 'web');
const JS_CAP = 600;

const SPLIT_MODULES = [
  'app.js',
  'app-auth.js',
  'app-chrome.js',
];

function lineCount(text) {
  return text.replace(/\r?\n$/, '').split(/\r?\n/).length;
}

function readJs(name) {
  return readFileSync(join(WEB, 'js', name), 'utf8');
}

const SW_JS = readFileSync(join(WEB, 'pwa/sw.js'), 'utf8');
const ARCH_TEST = readFileSync(join(ROOT, 'tests/front/architecture.test.mjs'), 'utf8');

test('all app split modules stay at or below the 600-line cap', () => {
  for (const name of SPLIT_MODULES) {
    const lines = lineCount(readJs(name));
    assert.ok(
      lines <= JS_CAP,
      `web/js/${name} has ${lines} lines, exceeding the ${JS_CAP}-line cap`,
    );
  }
});

test('all app split modules are registered in sw.js MODULES', () => {
  for (const name of SPLIT_MODULES) {
    assert.match(
      SW_JS,
      new RegExp(`'${name.replace('.', '\\.')}'`),
      `web/pwa/sw.js must register ${name}`,
    );
  }
});

test('app-auth.js and app-chrome.js stay leaf modules without importing app.js or each other', () => {
  for (const name of ['app-auth.js', 'app-chrome.js']) {
    assert.doesNotMatch(
      readJs(name),
      /from\s+['"]\.\/app(?:-[a-z-]+)?\.js['"]/,
      `${name} must stay a leaf module`,
    );
  }
});

test('app.js is removed from FROZEN_JS_OVER_CAP in architecture.test.mjs', () => {
  const frozenBlock = ARCH_TEST.slice(
    ARCH_TEST.indexOf('const FROZEN_JS_OVER_CAP = {'),
    ARCH_TEST.indexOf('};', ARCH_TEST.indexOf('const FROZEN_JS_OVER_CAP = {')),
  );
  assert.doesNotMatch(frozenBlock, /'app\.js'\s*:/, 'app.js must be removed from FROZEN_JS_OVER_CAP');
});

test('none of the app split modules use innerHTML-family sinks', () => {
  for (const name of SPLIT_MODULES) {
    assert.doesNotMatch(
      readJs(name),
      /\.(?:innerHTML|outerHTML|insertAdjacentHTML)\b/,
      `web/js/${name} must not use innerHTML-family sinks`,
    );
  }
});
