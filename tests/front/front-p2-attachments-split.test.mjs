// Regression guard for P2 Wave 10b: splitting web/js/attachments.js (1,162 lines) into
// four cohesive <= 600-line modules (attachments.js, attachments-media.js,
// attachments-cards.js, attachments-composer.js) with acyclic imports, sw.js parity,
// preserved public exports, and removal from FROZEN_JS_OVER_CAP.
// COMMAND: node --test tests/front/front-p2-attachments-split.test.mjs
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';

const ROOT = fileURLToPath(new URL('../..', import.meta.url));
const WEB = join(ROOT, 'web');
const JS_CAP = 600;

const SPLIT_MODULES = [
  'attachments.js',
  'attachments-media.js',
  'attachments-cards.js',
  'attachments-composer.js',
];

const PUBLIC_EXPORTS = [
  'icon', 'pinIcon', 'download', 'videoReader', 'audioReader', 'TEXT_MAX',
  'wireMarkdown', 'textReader', 'zoneVideo', 'attachmentEl', 'lineEl',
  'readPreference', 'displayGroup', 'enlargeImage', 'imageFrame',
  'readPreview', 'thumbnail', 'readPdf', 'fileCard', 'attachmentsZone',
  'filesAttach', 'forbidOpeningFile', 'wireRepo',
];

function lineCount(text) {
  return text.replace(/\r?\n$/, '').split(/\r?\n/).length;
}

function readJs(name) {
  return readFileSync(join(WEB, 'js', name), 'utf8');
}

const SW_JS = readFileSync(join(WEB, 'pwa/sw.js'), 'utf8');
const ARCH_TEST = readFileSync(join(ROOT, 'tests/front/architecture.test.mjs'), 'utf8');

test('all attachments split modules stay at or below the 600-line cap', () => {
  for (const name of SPLIT_MODULES) {
    const lines = lineCount(readJs(name));
    assert.ok(
      lines <= JS_CAP,
      `web/js/${name} has ${lines} lines, exceeding the ${JS_CAP}-line cap`,
    );
  }
});

test('all attachments split modules are registered in sw.js MODULES', () => {
  for (const name of SPLIT_MODULES) {
    assert.match(
      SW_JS,
      new RegExp(`'${name.replace('.', '\\.')}'`),
      `web/pwa/sw.js must register ${name}`,
    );
  }
});

test('attachments.js preserves all 23 public exports', () => {
  const src = readJs('attachments.js');
  for (const sym of PUBLIC_EXPORTS) {
    const exported = new RegExp(`export\\s+(?:async\\s+)?(?:function|const)\\s+${sym}\\b`).test(src)
      || new RegExp(`export\\s*\\{[^}]*\\b${sym}\\b[^}]*\\}`).test(src);
    assert.ok(exported, `web/js/attachments.js must preserve export ${sym}`);
  }
});

test('module dependency graph is acyclic: sub-modules never import attachments.js or siblings', () => {
  const media = readJs('attachments-media.js');
  assert.doesNotMatch(media, /from\s+['"]\.\/attachments(?:-(?:cards|composer))?\.js['"]/);
  for (const name of ['attachments-cards.js', 'attachments-composer.js']) {
    const src = readJs(name);
    assert.doesNotMatch(
      src,
      /from\s+['"]\.\/attachments(?:-(?:cards|composer))?\.js['"]/,
      `${name} must only import attachments-media.js and attachments-pure.js`,
    );
  }
});

test('attachments.js is removed from FROZEN_JS_OVER_CAP in architecture.test.mjs', () => {
  const frozenBlock = ARCH_TEST.slice(
    ARCH_TEST.indexOf('const FROZEN_JS_OVER_CAP = {'),
    ARCH_TEST.indexOf('};', ARCH_TEST.indexOf('const FROZEN_JS_OVER_CAP = {')),
  );
  assert.doesNotMatch(frozenBlock, /'attachments\.js'\s*:/, 'attachments.js must be removed from FROZEN_JS_OVER_CAP');
});

test('none of the attachments split modules use innerHTML-family sinks', () => {
  for (const name of SPLIT_MODULES) {
    assert.doesNotMatch(
      readJs(name),
      /\.(?:innerHTML|outerHTML|insertAdjacentHTML)\b/,
      `web/js/${name} must not use innerHTML-family sinks`,
    );
  }
});
