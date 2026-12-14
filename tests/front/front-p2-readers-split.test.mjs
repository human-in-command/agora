// Regression guard for P2 Wave 11a: splitting web/js/readers.js (1,266 lines) into
// four cohesive <= 600-line modules (readers.js, readers-shared.js, readers-office.js,
// readers-text-archives.js) with acyclic imports, sw.js parity, preserved public exports,
// and removal from FROZEN_JS_OVER_CAP.
// COMMAND: node --test tests/front/front-p2-readers-split.test.mjs
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';

const ROOT = fileURLToPath(new URL('../..', import.meta.url));
const WEB = join(ROOT, 'web');
const JS_CAP = 600;

const SPLIT_MODULES = [
  'readers.js',
  'readers-shared.js',
  'readers-office.js',
  'readers-text-archives.js',
];

function lineCount(text) {
  return text.replace(/\r?\n$/, '').split(/\r?\n/).length;
}

function readJs(name) {
  return readFileSync(join(WEB, 'js', name), 'utf8');
}

const SW_JS = readFileSync(join(WEB, 'pwa/sw.js'), 'utf8');
const ARCH_TEST = readFileSync(join(ROOT, 'tests/front/architecture.test.mjs'), 'utf8');

test('all readers split modules stay at or below the 600-line cap', () => {
  for (const name of SPLIT_MODULES) {
    const lines = lineCount(readJs(name));
    assert.ok(
      lines <= JS_CAP,
      `web/js/${name} has ${lines} lines, exceeding the ${JS_CAP}-line cap`,
    );
  }
});

test('all readers split modules are registered in sw.js MODULES', () => {
  for (const name of SPLIT_MODULES) {
    assert.match(
      SW_JS,
      new RegExp(`'${name.replace('.', '\\.')}'`),
      `web/pwa/sw.js must register ${name}`,
    );
  }
});

test('readers.js preserves its public wireMarkdownReader, inlineReaderCard and openReaderAttachment exports', () => {
  const src = readJs('readers.js');
  assert.match(src, /export\s*\{[^}]*\bwireMarkdownReader\b[^}]*\}/);
  assert.match(src, /export\s+function\s+inlineReaderCard\b/);
  assert.match(src, /export\s+async\s+function\s+openReaderAttachment\b/);
});

test('module dependency graph is acyclic: sub-modules never import readers.js or siblings', () => {
  const shared = readJs('readers-shared.js');
  assert.doesNotMatch(shared, /from\s+['"]\.\/readers(?:-(?:office|text-archives))?\.js['"]/);
  for (const name of ['readers-office.js', 'readers-text-archives.js']) {
    const src = readJs(name);
    assert.doesNotMatch(
      src,
      /from\s+['"]\.\/readers(?:-(?:office|text-archives))?\.js['"]/,
      `${name} must only import readers-shared.js and readers-pure.js`,
    );
  }
});

test('readers.js is removed from FROZEN_JS_OVER_CAP in architecture.test.mjs', () => {
  const frozenBlock = ARCH_TEST.slice(
    ARCH_TEST.indexOf('const FROZEN_JS_OVER_CAP = {'),
    ARCH_TEST.indexOf('};', ARCH_TEST.indexOf('const FROZEN_JS_OVER_CAP = {')),
  );
  assert.doesNotMatch(frozenBlock, /'readers\.js'\s*:/, 'readers.js must be removed from FROZEN_JS_OVER_CAP');
});

test('none of the readers split modules use innerHTML-family sinks', () => {
  for (const name of SPLIT_MODULES) {
    assert.doesNotMatch(
      readJs(name),
      /\.(?:innerHTML|outerHTML|insertAdjacentHTML)\b/,
      `web/js/${name} must not use innerHTML-family sinks`,
    );
  }
});
