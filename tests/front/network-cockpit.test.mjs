// Pure unit tests: Network view collapsible cockpit state and handle summary
// (network-cockpit-pure.js), plus static wiring checks (sw.js, index.html, CSS guardrails).
//
// COMMAND (from the repository root):
//   node --test tests/front/network-cockpit.test.mjs

import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { sceneSource } from './network-scene-source.mjs';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const STATIC = fileURLToPath(new URL('../../web/', import.meta.url));
const C = await import(STATIC + 'js/network-cockpit-pure.js');

test('createCockpitState always starts collapsed while normalizing stored tab', () => {
  assert.deepEqual(C.createCockpitState(), { open: false, tab: 'layers' });
  assert.deepEqual(C.createCockpitState('shared'), { open: false, tab: 'shared' });
  assert.deepEqual(C.createCockpitState('unknown'), { open: false, tab: 'layers' });
});

test('toggleCockpit, selectCockpitTab and collapseCockpit transition cleanly', () => {
  const s0 = C.createCockpitState('layers');
  const s1 = C.toggleCockpit(s0);
  assert.deepEqual(s1, { open: true, tab: 'layers' });

  const s2 = C.selectCockpitTab(s1, 'shared');
  assert.deepEqual(s2, { open: true, tab: 'shared' });

  const s3 = C.collapseCockpit(s2);
  assert.deepEqual(s3, { open: false, tab: 'shared' });

  const s4 = C.toggleCockpit(s3);
  assert.deepEqual(s4, { open: true, tab: 'shared' });

  // Selecting an invalid tab falls back to layers and opens
  assert.deepEqual(C.selectCockpitTab(s3, 'bogus'), { open: true, tab: 'layers' });
});

test('activeLayerFilterCount counts only layers changed from defaults', () => {
  assert.equal(C.activeLayerFilterCount(null), 0);
  assert.equal(C.activeLayerFilterCount({
    projects: true, teams: true, organization: true, sharedOnly: false,
  }), 0);
  assert.equal(C.activeLayerFilterCount({
    projects: false, teams: true, organization: true, sharedOnly: false,
  }), 1);
  assert.equal(C.activeLayerFilterCount({
    projects: false, teams: false, organization: true, sharedOnly: true,
  }), 3);
});

test('cockpitHandleSummary sanitizes counts and tracks filtered layers', () => {
  assert.deepEqual(
    C.cockpitHandleSummary({ projects: true, teams: false, organization: true, sharedOnly: false }, 3),
    { sharedCount: 3, filteredLayers: 1 },
  );
  assert.deepEqual(C.cockpitHandleSummary(null, -2), { sharedCount: 0, filteredLayers: 0 });
  assert.deepEqual(C.cockpitHandleSummary(null, NaN), { sharedCount: 0, filteredLayers: 0 });
});

test('readCockpitTab and writeCockpitTab persist tab safely without throwing', () => {
  assert.equal(C.readCockpitTab(null), 'layers');
  assert.equal(C.writeCockpitTab(null, 'shared'), false);

  const store = new Map();
  const mock = {
    getItem: (k) => (store.has(k) ? store.get(k) : null),
    setItem: (k, v) => store.set(k, v),
  };
  assert.equal(C.writeCockpitTab(mock, 'shared'), true);
  assert.equal(C.readCockpitTab(mock), 'shared');
  assert.equal(C.writeCockpitTab(mock, 'invalid'), true);
  assert.equal(C.readCockpitTab(mock), 'layers');

  const broken = {
    getItem: () => { throw new Error('denied'); },
    setItem: () => { throw new Error('denied'); },
  };
  assert.equal(C.readCockpitTab(broken), 'layers');
  assert.equal(C.writeCockpitTab(broken, 'shared'), false);
});

test('cockpit assets are registered in sw.js, index.html, and comply with theme rules', () => {
  const sw = readFileSync(STATIC + 'pwa/sw.js', 'utf8');
  assert.ok(sw.includes("'network-cockpit-pure.js'"), 'sw.js must precache network-cockpit-pure.js');

  const html = readFileSync(STATIC + 'index.html', 'utf8');
  assert.ok(html.includes('/static/css/network-cockpit.css'), 'index.html must link network-cockpit.css');

  const css = readFileSync(STATIC + 'css/network-cockpit.css', 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
  assert.equal(/clip-path\s*:/.test(css), false, 'network-cockpit.css must not use clip-path');
  assert.equal(/#[0-9a-fA-F]{3,8}\b|\b(?:rgba?|hsla?)\(\s*[\d.]/.test(css), false,
    'network-cockpit.css must not hardcode colors');

  const sceneJs = sceneSource();   // the 1:1 dialog is cut out of network-scene.js
  const netJs = readFileSync(STATIC + 'js/network.js', 'utf8');
  assert.ok(sceneJs.includes('odea:network-one2one'), 'the Network scene must signal when 1:1 thread dialog opens');
  assert.ok(netJs.includes('odea:network-one2one'), 'network.js must collapse the right dock when 1:1 opens');
});
