// Regression guard for P2 Wave 12b: splitting web/js/messages.js (2,503 lines) into
// six cohesive <= 600-line modules (messages.js, messages-markdown.js, messages-events.js,
// messages-actions.js, messages-card.js, messages-stream.js) with acyclic star-DAG imports,
// sw.js parity, preserved public exports, zero innerHTML in sub-modules, and removal from
// FROZEN_JS_OVER_CAP.
// COMMAND: node --test tests/front/front-p2-messages-split.test.mjs
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';

const ROOT = fileURLToPath(new URL('../..', import.meta.url));
const WEB = join(ROOT, 'web');
const JS_CAP = 600;

const SPLIT_MODULES = [
  'messages.js',
  'messages-markdown.js',
  'messages-events.js',
  'messages-actions.js',
  'messages-card.js',
  'messages-stream.js',
];

const SUB_MODULES = SPLIT_MODULES.slice(1);

const PUBLIC_EXPORTS = [
  'msgsById', 'rememberRefs', 'rememberMessagePageRefs', 'clearMsgsById',
  'refreshPillsDocuments', 'viewHidden', 'hiddenParam', 'recordParticipation',
  'loadMessages', 'elementsOf', 'addMessage', 'authorName', 'announcementOf',
  'withdrawnOf', 'stateAnnouncement', 'deliveryEl', 'previewDepartureEl',
  'messageEl', 'menuPoints', 'eraseWindow', 'renderText', 'renderInline',
  'renderMaths', 'renderMermaid', 'adjustScale', 'refNodes', 'refPlainText',
];

function lineCount(text) {
  return text.replace(/\r?\n$/, '').split(/\r?\n/).length;
}

function readJs(name) {
  return readFileSync(join(WEB, 'js', name), 'utf8');
}

const SW_JS = readFileSync(join(WEB, 'pwa/sw.js'), 'utf8');
const ARCH_TEST = readFileSync(join(ROOT, 'tests/front/architecture.test.mjs'), 'utf8');

test('all messages split modules stay at or below the 600-line cap', () => {
  for (const name of SPLIT_MODULES) {
    const lines = lineCount(readJs(name));
    assert.ok(
      lines <= JS_CAP,
      `web/js/${name} has ${lines} lines, exceeding the ${JS_CAP}-line cap`,
    );
  }
});

test('all messages split modules are registered in sw.js MODULES', () => {
  for (const name of SPLIT_MODULES) {
    assert.match(
      SW_JS,
      new RegExp(`'${name.replace('.', '\\.')}'`),
      `web/pwa/sw.js must register ${name}`,
    );
  }
});

test('messages.js preserves all 27 public exports', () => {
  const src = readJs('messages.js');
  for (const sym of PUBLIC_EXPORTS) {
    const exported = new RegExp(`export\\s+(?:async\\s+)?(?:function|const|let)\\s+${sym}\\b`).test(src)
      || new RegExp(`export\\s+(?:const\\s+)?\\{[^}]*\\b${sym}\\b[^}]*\\}`).test(src);
    assert.ok(exported, `web/js/messages.js must preserve export ${sym}`);
  }
});

test('sub-module dependency graph is a strictly acyclic star DAG', () => {
  for (const name of SUB_MODULES) {
    const src = readJs(name);
    assert.doesNotMatch(
      src,
      /from\s+['"]\.\/messages(?:-[a-z-]+)?\.js['"]/,
      `${name} must stay a leaf module with zero imports from messages*.js`,
    );
  }
});

test('messages.js is removed from FROZEN_JS_OVER_CAP in architecture.test.mjs', () => {
  const frozenBlock = ARCH_TEST.slice(
    ARCH_TEST.indexOf('const FROZEN_JS_OVER_CAP = {'),
    ARCH_TEST.indexOf('};', ARCH_TEST.indexOf('const FROZEN_JS_OVER_CAP = {')),
  );
  assert.doesNotMatch(frozenBlock, /'messages\.js'\s*:/, 'messages.js must be removed from FROZEN_JS_OVER_CAP');
});

test('no extracted messages sub-module uses innerHTML-family sinks and messages.js stays <= 2', () => {
  for (const name of SUB_MODULES) {
    assert.doesNotMatch(
      readJs(name),
      /\.(?:innerHTML|outerHTML|insertAdjacentHTML)\b/,
      `web/js/${name} must not use innerHTML-family sinks`,
    );
  }
  const count = [...readJs('messages.js').matchAll(/\.(?:innerHTML|outerHTML|insertAdjacentHTML)\b/g)].length;
  assert.ok(count <= 2, `web/js/messages.js has ${count} innerHTML-family sinks, exceeding frozen cap 2`);
});
