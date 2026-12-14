// Regression guard for P2 Wave 12a: splitting web/js/network.js (1,831 lines) into
// five cohesive <= 600-line modules (network.js, network-palette.js, network-timeline.js,
// network-monitor.js, network-panels.js) with acyclic sub-module imports, sw.js parity,
// preserved public exports, lazy-route isolation, and removal from FROZEN_JS_OVER_CAP.
// COMMAND: node --test tests/front/front-p2-network-split.test.mjs
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';

const ROOT = fileURLToPath(new URL('../..', import.meta.url));
const WEB = join(ROOT, 'web');
const JS_CAP = 600;

const SPLIT_MODULES = [
  'network.js',
  'network-palette.js',
  'network-timeline.js',
  'network-monitor.js',
  'network-panels.js',
];

const PUBLIC_EXPORTS = [
  'agentColor', 'repoSlot', 'repoColor', 'STATE_THREAD', 'sceneWindow', 'colorsThread',
  'fmtNum', 'HALO_K', 'hlRow', 'threadLiveliness', 'colorsHuman', 'openGuest', 'LINK_OP',
  'loadNetwork', 'forgetPalette', 'paletteScene', 'dataClean', 'windowCleanH',
  'openOvSheet', 'openOvSessionSheet', 'doOpenDrawer', 'getNetworkLayers', 'periodLabel',
  'REDUCED', 'renderNetwork', 'SLOT_COLORS', 'colorTemp', 'temperature',
  'temperatureSerie', 'replayCut', 'threadDiamond',
];

function lineCount(text) {
  return text.replace(/\r?\n$/, '').split(/\r?\n/).length;
}

function readJs(name) {
  return readFileSync(join(WEB, 'js', name), 'utf8');
}

const SW_JS = readFileSync(join(WEB, 'pwa/sw.js'), 'utf8');
const ARCH_TEST = readFileSync(join(ROOT, 'tests/front/architecture.test.mjs'), 'utf8');

test('all network split modules stay at or below the 600-line cap', () => {
  for (const name of SPLIT_MODULES) {
    const lines = lineCount(readJs(name));
    assert.ok(
      lines <= JS_CAP,
      `web/js/${name} has ${lines} lines, exceeding the ${JS_CAP}-line cap`,
    );
  }
});

test('all network split modules are registered in sw.js MODULES', () => {
  for (const name of SPLIT_MODULES) {
    assert.match(
      SW_JS,
      new RegExp(`'${name.replace('.', '\\.')}'`),
      `web/pwa/sw.js must register ${name}`,
    );
  }
});

test('network.js preserves all 31 public exports', () => {
  const src = readJs('network.js');
  for (const sym of PUBLIC_EXPORTS) {
    const exported = new RegExp(`export\\s+(?:async\\s+)?(?:function|const|let)\\s+${sym}\\b`).test(src)
      || new RegExp(`export\\s*\\{[^}]*\\b${sym}\\b[^}]*\\}`).test(src);
    assert.ok(exported, `web/js/network.js must preserve export ${sym}`);
  }
});

test('sub-module dependency graph is acyclic: sub-modules never import network.js or network-scene.js', () => {
  for (const name of ['network-palette.js', 'network-timeline.js', 'network-monitor.js', 'network-panels.js']) {
    const src = readJs(name);
    assert.doesNotMatch(
      src,
      /from\s+['"]\.\/network(?:-scene)?\.js['"]/,
      `${name} must never import network.js or network-scene.js`,
    );
  }
  assert.doesNotMatch(
    readJs('network-palette.js'),
    /from\s+['"]\.\/network-(?:timeline|monitor|panels)\.js['"]/,
  );
  assert.doesNotMatch(
    readJs('network-timeline.js'),
    /from\s+['"]\.\/network-(?:monitor|panels)\.js['"]/,
  );
  assert.doesNotMatch(readJs('network-monitor.js'), /from\s+['"]\.\/network-panels\.js['"]/);
  assert.doesNotMatch(readJs('network-panels.js'), /from\s+['"]\.\/network-monitor\.js['"]/);
});

test('network.js is removed from FROZEN_JS_OVER_CAP in architecture.test.mjs', () => {
  const frozenBlock = ARCH_TEST.slice(
    ARCH_TEST.indexOf('const FROZEN_JS_OVER_CAP = {'),
    ARCH_TEST.indexOf('};', ARCH_TEST.indexOf('const FROZEN_JS_OVER_CAP = {')),
  );
  assert.doesNotMatch(frozenBlock, /'network\.js'\s*:/, 'network.js must be removed from FROZEN_JS_OVER_CAP');
});

test('none of the network split modules use innerHTML-family sinks', () => {
  for (const name of SPLIT_MODULES) {
    assert.doesNotMatch(
      readJs(name),
      /\.(?:innerHTML|outerHTML|insertAdjacentHTML)\b/,
      `web/js/${name} must not use innerHTML-family sinks`,
    );
  }
});
