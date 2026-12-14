// Regression guard for P2 Wave 14a: splitting web/js/documents.js (839 lines) into
// two cohesive <= 600-line modules (documents.js, documents-remarks.js) with acyclic
// imports, sw.js parity, preserved public exports, lazy documents-screen dynamic import,
// zero innerHTML, and removal from FROZEN_JS_OVER_CAP.
// COMMAND: node --test tests/front/front-p2-documents-split.test.mjs
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';

const ROOT = fileURLToPath(new URL('../..', import.meta.url));
const WEB = join(ROOT, 'web');
const JS_CAP = 600;

const SPLIT_MODULES = [
  'documents.js',
  'documents-remarks.js',
];

const PUBLIC_EXPORTS = [
  'setAffordanceScroll', 'readWorksRail', 'loadDocuments', 'suppression',
  'recordVisitDocument', 'recordStateDocument', 'recordPinDocument',
  'setDocuments', 'loadViewDocsThread', 'downloadMarkdown',
  'composeRemark', 'loadRemarks', 'refreshRemarks',
];

function lineCount(text) {
  return text.replace(/\r?\n$/, '').split(/\r?\n/).length;
}

function readJs(name) {
  return readFileSync(join(WEB, 'js', name), 'utf8');
}

const SW_JS = readFileSync(join(WEB, 'pwa/sw.js'), 'utf8');
const ARCH_TEST = readFileSync(join(ROOT, 'tests/front/architecture.test.mjs'), 'utf8');

test('all documents split modules stay at or below the 600-line cap', () => {
  for (const name of SPLIT_MODULES) {
    const lines = lineCount(readJs(name));
    assert.ok(
      lines <= JS_CAP,
      `web/js/${name} has ${lines} lines, exceeding the ${JS_CAP}-line cap`,
    );
  }
});

test('all documents split modules are registered in sw.js MODULES', () => {
  for (const name of SPLIT_MODULES) {
    assert.match(
      SW_JS,
      new RegExp(`'${name.replace('.', '\\.')}'`),
      `web/pwa/sw.js must register ${name}`,
    );
  }
});

test('documents.js preserves all 13 public exports', () => {
  const src = readJs('documents.js');
  for (const sym of PUBLIC_EXPORTS) {
    const exported = new RegExp(`export\\s+(?:async\\s+)?(?:function|const|let)\\s+${sym}\\b`).test(src)
      || new RegExp(`export\\s*\\{[^}]*\\b${sym}\\b[^}]*\\}`).test(src);
    assert.ok(exported, `web/js/documents.js must preserve export ${sym}`);
  }
});

test('documents-remarks.js stays a leaf module without importing documents.js or documents-screen.js', () => {
  const src = readJs('documents-remarks.js');
  assert.doesNotMatch(src, /from\s+['"]\.\/documents(?:-screen)?\.js['"]/);
});

test('documents.js is removed from FROZEN_JS_OVER_CAP in architecture.test.mjs', () => {
  const frozenBlock = ARCH_TEST.slice(
    ARCH_TEST.indexOf('const FROZEN_JS_OVER_CAP = {'),
    ARCH_TEST.indexOf('};', ARCH_TEST.indexOf('const FROZEN_JS_OVER_CAP = {')),
  );
  assert.doesNotMatch(frozenBlock, /'documents\.js'\s*:/, 'documents.js must be removed from FROZEN_JS_OVER_CAP');
});

test('none of the documents split modules use innerHTML-family sinks', () => {
  for (const name of SPLIT_MODULES) {
    assert.doesNotMatch(
      readJs(name),
      /\.(?:innerHTML|outerHTML|insertAdjacentHTML)\b/,
      `web/js/${name} must not use innerHTML-family sinks`,
    );
  }
});
