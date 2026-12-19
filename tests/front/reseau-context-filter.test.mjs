// Unit tests for the Work / Personal context filter on the Network view: the G5 ghost-island
// regression (network-g5-pure.js) and the wiring in network-scene.js / network.js (the
// server filters the data, agora#111).
// Neither DOM nor server.
//
// COMMAND (from the repository root):
//   node --test tests/front/reseau-context-filter.test.mjs

import assert from 'node:assert/strict';
import test from 'node:test';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

const STATIC = fileURLToPath(new URL('../../web/', import.meta.url));
const G5 = await import(STATIC + 'js/network-g5-pure.js');
const SCENE = readFileSync(STATIC + 'js/network-scene.js', 'utf8');
const CURVES = readFileSync(STATIC + 'js/network-curves.js', 'utf8');   // the card curve reads live here
const VIEW = readFileSync(STATIC + 'js/network.js', 'utf8');

test('G5 regression: resetting memory on context filter switch leaves zero ghost islands', () => {
  const now = 1_700_000_000_000;
  const bothLayout = G5.layoutG5({
    sessions: [
      { id: 's:w1', code: 'w1', repo: 'work-repo', travaille: false, pct: 30 },
      { id: 's:p1', code: 'p1', repo: 'personal-repo', travaille: false, pct: 40 },
    ],
    fils: [],
    humains: [{ id: 'h:op@agora' }],
  }, { format: 16 / 9, now });
  assert.deepEqual(bothLayout.iles.map((i) => i.repo).sort(), ['personal-repo', 'work-repo']);

  // Keeping organic memory turns removed repos into ghost islands (expected for natural departures).
  const withMemory = G5.layoutG5({
    sessions: [{ id: 's:w1', code: 'w1', repo: 'work-repo', travaille: false, pct: 30 }],
    fils: [],
    humains: [{ id: 'h:op@agora' }],
  }, { format: 16 / 9, memoire: bothLayout.memoire, now: now + 1000 });
  assert.equal(withMemory.iles.some((i) => i.repo === 'personal-repo' && i.n === 0), true,
    'organic decay keeps a ghost island when memory is preserved');

  // Clearing memory on a context filter switch removes filtered islands immediately.
  const afterFilterSwitch = G5.layoutG5({
    sessions: [{ id: 's:w1', code: 'w1', repo: 'work-repo', travaille: false, pct: 30 }],
    fils: [],
    humains: [{ id: 'h:op@agora' }],
  }, { format: 16 / 9, memoire: null, now: now + 1000 });
  assert.deepEqual(afterFilterSwitch.iles.map((i) => i.repo), ['work-repo']);
  assert.equal(afterFilterSwitch.iles.every((i) => i.n > 0 && i.fade === undefined), true);
});

test('scene resets G5 memory and reframes on a context switch; the data come filtered', () => {
  // The change is taken from the mode each read was filtered under, so a replay of the
  // previous read before the reread does not consume it.
  assert.match(SCENE, /const ctxMode = overviewModes\.has\(rawOv\) \? overviewModes\.get\(rawOv\) : graph\.contextMode;/);
  assert.match(VIEW, /noteOverviewMode\(ov, mode\);/);
  assert.match(SCENE, /const contextChanged = graph\.contextMode !== undefined && graph\.contextMode !== ctxMode;/);
  assert.match(SCENE, /if \(graph\.updating\) return;/);
  assert.match(SCENE, /if \(applyReset\) \{\s*\n\s*graph\.g5Memory = null;\s*\n\s*graph\.ilesSig = null;\s*\n\s*graph\.ilesStyle = null;\s*\n\s*clearTimeout\(graph\.decayT\);\s*\n\s*\}\s*\n[\s\S]*?if \(rendered\(\)\.g5\) setG5\(\);/);
  assert.match(SCENE, /if \(contextChanged && !graph\.dragging && graph\.nodes\.size\) frameView\(true, 400\);/);
  // The Work / Personal filter applies on the server (agora#111): no client-side filtering.
  assert.doesNotMatch(SCENE, /contextFilterOverview|filterRecentByContext/);
});

test('view rereads the Network screen on a context filter change, and filters nothing itself', () => {
  assert.match(VIEW, /addEventListener\('odea:context-filter', \(\) => \{\s*\n\s*if \(current === 'reseau'\) loadNetwork\(\);/);
  assert.doesNotMatch(VIEW, /contextFilterOverview|contextFilterPulseLines|hiddenContextNote|context_hidden/);
});

test('the token strip stays under a filter, drawn only from a read made under the current mode', () => {
  assert.doesNotMatch(VIEW, /isFiltering/);
  assert.match(VIEW, /return `\$\{windowCleanH\}\|\$\{contextMode\(currentContextFilter\(\)\)\}`;/);
  assert.match(VIEW, /readTokensValue\.cle === tokensKey\(\) \? readTokensValue : null;/);
  // The session cards' own curves are not a list: never filtered.
  assert.equal((SCENE + CURVES).match(/unfilteredPath\(`\/api\/v3\/activity\/history/g).length, 2);
});
