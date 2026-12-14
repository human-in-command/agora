// Regression guard for P2 Wave 7b: splitting web/js/machines.js (1,147 lines) into
// cohesive <= 600-line modules (machines.js, machines-inventory.js, machines-cells.js)
// with acyclic imports, sw.js parity, preserved public exports, and ratchet removal.
// COMMAND: node --test tests/front/front-p2-machines-split.test.mjs
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';

const ROOT = fileURLToPath(new URL('../..', import.meta.url));
const WEB = join(ROOT, 'web');
const JS_CAP = 600;

const SPLIT_MODULES = [
  'machines.js',
  'machines-inventory.js',
  'machines-cells.js',
];

function lineCount(text) {
  return text.replace(/\r?\n$/, '').split(/\r?\n/).length;
}

function readJs(name) {
  return readFileSync(join(WEB, 'js', name), 'utf8');
}

const SW_JS = readFileSync(join(WEB, 'pwa/sw.js'), 'utf8');
const ARCH_TEST = readFileSync(join(ROOT, 'tests/front/architecture.test.mjs'), 'utf8');

test('all machines split modules stay at or below the 600-line cap', () => {
  for (const name of SPLIT_MODULES) {
    const lines = lineCount(readJs(name));
    assert.ok(
      lines <= JS_CAP,
      `web/js/${name} has ${lines} lines, exceeding the ${JS_CAP}-line cap`,
    );
  }
});

test('all machines split modules are registered in sw.js MODULES', () => {
  for (const name of SPLIT_MODULES) {
    assert.match(
      SW_JS,
      new RegExp(`'${name.replace('.', '\\.')}'`),
      `web/pwa/sw.js must register ${name}`,
    );
  }
});

test('machines.js preserves all public exports for app.js, repositories.js, and subscriptions.js', () => {
  const src = readJs('machines.js');
  assert.match(src, /export\s*\{[^}]*\baction\b[^}]*\}/, 'machines.js must export action');
  assert.match(src, /export\s*\{[^}]*\brepoLine\b[^}]*\}/, 'machines.js must export repoLine');
  assert.match(src, /export\s*\{[^}]*\bsectionIgnores\b[^}]*\}/, 'machines.js must export sectionIgnores');
  assert.match(src, /export\s*\{[^}]*\btagConnector\b[^}]*\}/, 'machines.js must export tagConnector');
  assert.match(src, /export\s+function\s+askMachines\b/, 'machines.js must export askMachines');
  assert.match(src, /export\s+async\s+function\s+loadMachineScreen\b/, 'machines.js must export loadMachineScreen');
});

test('module dependency graph is acyclic: leaf modules never import machines.js', () => {
  const inv = readJs('machines-inventory.js');
  const cells = readJs('machines-cells.js');
  assert.doesNotMatch(inv, /from\s+['"]\.\/machines(?:-cells)?\.js['"]/, 'machines-inventory.js must not import machines.js or machines-cells.js');
  assert.doesNotMatch(cells, /from\s+['"]\.\/machines\.js['"]/, 'machines-cells.js must not import machines.js');
});

test('machines.js is removed from FROZEN_JS_OVER_CAP in architecture.test.mjs', () => {
  const frozenBlock = ARCH_TEST.slice(
    ARCH_TEST.indexOf('const FROZEN_JS_OVER_CAP = {'),
    ARCH_TEST.indexOf('};', ARCH_TEST.indexOf('const FROZEN_JS_OVER_CAP = {')),
  );
  assert.doesNotMatch(frozenBlock, /'machines\.js'\s*:/, 'machines.js must be removed from FROZEN_JS_OVER_CAP');
});

test('none of the machines split modules use innerHTML-family sinks', () => {
  for (const name of SPLIT_MODULES) {
    assert.doesNotMatch(
      readJs(name),
      /\.(?:innerHTML|outerHTML|insertAdjacentHTML)\b/,
      `web/js/${name} must not use innerHTML-family sinks`,
    );
  }
});
