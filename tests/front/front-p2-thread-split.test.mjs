// Regression guard for P2 Wave 13b: splitting web/js/thread.js (2,600 lines) into
// five cohesive <= 600-line modules (thread.js, thread-prefs.js, thread-rail.js,
// thread-panels.js, thread-composer.js) with acyclic imports, sw.js parity, preserved
// public exports, zero innerHTML, and removal from FROZEN_JS_OVER_CAP.
// COMMAND: node --test tests/front/front-p2-thread-split.test.mjs
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';

const ROOT = fileURLToPath(new URL('../..', import.meta.url));
const WEB = join(ROOT, 'web');
const JS_CAP = 600;

const SPLIT_MODULES = [
  'thread.js',
  'thread-prefs.js',
  'thread-rail.js',
  'thread-panels.js',
  'thread-composer.js',
  'thread-live.js',
];

const PUBLIC_EXPORTS = [
  'accessPill', 'scopePill', 'threadWithoutAgent', 'iTakePart',
  'jumpToMessage', 'loadThread', 'threadDraft', 'keepThread',
  'markRead', 'tracked', 'isTracking', 'setHuman', 'newPill',
  'unreadThread', 'foldedSection', 'sectionHeader', 'waitingLine',
  'pin', 'followThread', 'prepareAnswerImage',
];

function lineCount(text) {
  return text.replace(/\r?\n$/, '').split(/\r?\n/).length;
}

function readJs(name) {
  return readFileSync(join(WEB, 'js', name), 'utf8');
}

const SW_JS = readFileSync(join(WEB, 'pwa/sw.js'), 'utf8');
const ARCH_TEST = readFileSync(join(ROOT, 'tests/front/architecture.test.mjs'), 'utf8');

test('all thread split modules stay at or below the 600-line cap', () => {
  for (const name of SPLIT_MODULES) {
    const lines = lineCount(readJs(name));
    assert.ok(
      lines <= JS_CAP,
      `web/js/${name} has ${lines} lines, exceeding the ${JS_CAP}-line cap`,
    );
  }
});

test('all thread split modules are registered in sw.js MODULES', () => {
  for (const name of SPLIT_MODULES) {
    assert.match(
      SW_JS,
      new RegExp(`'${name.replace('.', '\\.')}'`),
      `web/pwa/sw.js must register ${name}`,
    );
  }
});

test('thread.js preserves all 20 public exports', () => {
  const src = readJs('thread.js');
  for (const sym of PUBLIC_EXPORTS) {
    const exported = new RegExp(`export\\s+(?:async\\s+)?(?:function|const|let)\\s+${sym}\\b`).test(src)
      || new RegExp(`export\\s*\\{[^}]*\\b${sym}\\b[^}]*\\}`).test(src);
    assert.ok(exported, `web/js/thread.js must preserve export ${sym}`);
  }
});

test('sub-module dependency graph is strictly acyclic', () => {
  for (const name of ['thread-prefs.js', 'thread-rail.js', 'thread-panels.js', 'thread-composer.js', 'thread-live.js']) {
    assert.doesNotMatch(
      readJs(name),
      /from\s+['"]\.\/thread\.js['"]/,
      `${name} must never import thread.js`,
    );
  }
  assert.doesNotMatch(
    readJs('thread-prefs.js'),
    /from\s+['"]\.\/thread-(?:rail|panels|composer|live)\.js['"]/,
  );
  assert.doesNotMatch(
    readJs('thread-rail.js'),
    /from\s+['"]\.\/thread-(?:panels|composer|live)\.js['"]/,
  );
  assert.doesNotMatch(
    readJs('thread-panels.js'),
    /from\s+['"]\.\/thread-(?:composer|live)\.js['"]/,
  );
  assert.doesNotMatch(
    readJs('thread-composer.js'),
    /from\s+['"]\.\/thread-(?:rail|panels|live)\.js['"]/,
  );
  assert.doesNotMatch(
    readJs('thread-live.js'),
    /from\s+['"]\.\/thread-(?:panels|composer)\.js['"]/,
  );
});

test('thread.js is removed from FROZEN_JS_OVER_CAP in architecture.test.mjs', () => {
  const frozenBlock = ARCH_TEST.slice(
    ARCH_TEST.indexOf('const FROZEN_JS_OVER_CAP = {'),
    ARCH_TEST.indexOf('};', ARCH_TEST.indexOf('const FROZEN_JS_OVER_CAP = {')),
  );
  assert.doesNotMatch(frozenBlock, /'thread\.js'\s*:/, 'thread.js must be removed from FROZEN_JS_OVER_CAP');
});

test('none of the thread split modules use innerHTML-family sinks', () => {
  for (const name of SPLIT_MODULES) {
    assert.doesNotMatch(
      readJs(name),
      /\.(?:innerHTML|outerHTML|insertAdjacentHTML)\b/,
      `web/js/${name} must not use innerHTML-family sinks`,
    );
  }
});
