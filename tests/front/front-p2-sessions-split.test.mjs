// Regression guard for P2 Wave 8b: splitting web/js/sessions.js (989 lines) into
// cohesive <= 600-line modules (sessions.js, sessions-shared.js, sessions-cards.js,
// sessions-tables.js) with acyclic imports, sw.js parity, preserved loadSessions export,
// and removal from FROZEN_JS_OVER_CAP.
// COMMAND: node --test tests/front/front-p2-sessions-split.test.mjs
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';

const ROOT = fileURLToPath(new URL('../..', import.meta.url));
const WEB = join(ROOT, 'web');
const JS_CAP = 600;

const SPLIT_MODULES = [
  'sessions.js',
  'sessions-shared.js',
  'sessions-cards.js',
  'sessions-tables.js',
];

function lineCount(text) {
  return text.replace(/\r?\n$/, '').split(/\r?\n/).length;
}

function readJs(name) {
  return readFileSync(join(WEB, 'js', name), 'utf8');
}

const SW_JS = readFileSync(join(WEB, 'pwa/sw.js'), 'utf8');
const ARCH_TEST = readFileSync(join(ROOT, 'tests/front/architecture.test.mjs'), 'utf8');

test('all sessions split modules stay at or below the 600-line cap', () => {
  for (const name of SPLIT_MODULES) {
    const lines = lineCount(readJs(name));
    assert.ok(
      lines <= JS_CAP,
      `web/js/${name} has ${lines} lines, exceeding the ${JS_CAP}-line cap`,
    );
  }
});

test('all sessions split modules are registered in sw.js MODULES', () => {
  for (const name of SPLIT_MODULES) {
    assert.match(
      SW_JS,
      new RegExp(`'${name.replace('.', '\\.')}'`),
      `web/pwa/sw.js must register ${name}`,
    );
  }
});

test('sessions.js preserves its public loadSessions export', () => {
  assert.match(readJs('sessions.js'), /export\s+async\s+function\s+loadSessions\b/);
});

test('module dependency graph is acyclic: leaf modules never import sessions.js or each other', () => {
  const shared = readJs('sessions-shared.js');
  const cards = readJs('sessions-cards.js');
  const tables = readJs('sessions-tables.js');
  assert.doesNotMatch(shared, /from\s+['"]\.\/sessions(?:-cards|-tables)?\.js['"]/);
  assert.doesNotMatch(cards, /from\s+['"]\.\/sessions(?:-tables)?\.js['"]/);
  assert.doesNotMatch(tables, /from\s+['"]\.\/sessions(?:-cards)?\.js['"]/);
});

test('sessions.js is removed from FROZEN_JS_OVER_CAP in architecture.test.mjs', () => {
  const frozenBlock = ARCH_TEST.slice(
    ARCH_TEST.indexOf('const FROZEN_JS_OVER_CAP = {'),
    ARCH_TEST.indexOf('};', ARCH_TEST.indexOf('const FROZEN_JS_OVER_CAP = {')),
  );
  assert.doesNotMatch(frozenBlock, /'sessions\.js'\s*:/, 'sessions.js must be removed from FROZEN_JS_OVER_CAP');
});

test('none of the sessions split modules use innerHTML-family sinks', () => {
  for (const name of SPLIT_MODULES) {
    assert.doesNotMatch(
      readJs(name),
      /\.(?:innerHTML|outerHTML|insertAdjacentHTML)\b/,
      `web/js/${name} must not use innerHTML-family sinks`,
    );
  }
});
