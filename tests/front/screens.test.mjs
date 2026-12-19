// Pure unit tests and registry consistency checks for web/js/screens-pure.js and
// web/js/screens.js (zero DOM, zero browser globals).
//
// COMMAND (from repository root):
//   node --test tests/front/screens.test.mjs

import assert from 'node:assert/strict';
import { existsSync, readFileSync } from 'node:fs';
import path from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

import {
  DEFAULT_SCREEN,
  SCREENS,
  fastBeatViewIds,
  filteredViewIds,
  formerScreenHeads,
  moreViewIds,
  pollZoneOf,
  routeOfScreen,
  screenById,
  screenByRoute,
  viewForPathHead,
} from '../../web/js/screens-pure.js';
import { DICT } from '../../web/js/i18n-pure.js';

const TEST_DIR = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(TEST_DIR, '..', '..');
const JS_DIR = path.join(REPO_ROOT, 'web', 'js');
const SW_PATH = path.join(REPO_ROOT, 'web', 'pwa', 'sw.js');
const STATIC_GO_PATH = path.join(REPO_ROOT, 'server', 'internal', 'adapters', 'httpapi', 'static.go');

test('screen registry entries have unique ids, routes, and former routes', () => {
  assert.ok(SCREENS.length >= 12, 'expected at least 12 registered screens');
  const ids = new Set();
  const routes = new Set();
  const former = new Set();
  for (const s of SCREENS) {
    assert.ok(s.id && !ids.has(s.id), `duplicate or empty id: ${s.id}`);
    ids.add(s.id);
    assert.ok(!routes.has(s.route), `duplicate route: ${s.route}`);
    routes.add(s.route);
    for (const f of s.formerRoutes) {
      assert.ok(!former.has(f), `duplicate former route: ${f}`);
      former.add(f);
    }
  }
  assert.ok(ids.has(DEFAULT_SCREEN), 'DEFAULT_SCREEN must be registered');
});

test('screen lookup helpers resolve ids, routes, and fallback defaults', () => {
  assert.equal(screenById('pourtoi')?.route, '');
  assert.equal(screenById('depots')?.route, 'projects');
  assert.equal(screenById('unknown'), null);
  assert.equal(screenByRoute('')?.id, 'pourtoi');
  assert.equal(screenByRoute('network')?.id, 'reseau');
  assert.equal(screenByRoute('missing'), null);
  assert.equal(viewForPathHead('machines'), 'postes');
  assert.equal(viewForPathHead('unknown-path'), DEFAULT_SCREEN);
  assert.equal(routeOfScreen('abonnements'), 'subscriptions');
  assert.equal(routeOfScreen('pourtoi'), '');
  assert.equal(routeOfScreen('missing'), '');
});

test('derived policy lists match expected screen rules', () => {
  const former = formerScreenHeads();
  assert.equal(former.fils, 'threads');
  assert.equal(former.pourtoi, '');
  assert.equal(former['for-you'], '');
  assert.equal(former.enrolements, 'machines');
  assert.equal(former.depots, 'projects');
  assert.equal(former.connexions, 'logins');

  assert.deepEqual(
    filteredViewIds(),
    ['pourtoi', 'threads', 'depots', 'documents', 'reseau', 'personnes', 'consommation', 'sessions', 'postes'],
  );
  assert.deepEqual(fastBeatViewIds(), ['postes']);
  assert.deepEqual(moreViewIds(), ['depots', 'reseau', 'personnes', 'consommation', 'abonnements', 'postes']);
  assert.equal(pollZoneOf('threads'), '.thread-side');
  assert.equal(pollZoneOf('pourtoi'), null);
  assert.equal(pollZoneOf('unknown'), null);
});

test('every registered screen module exists, is cached by sw.js, and has a loader in screens.js', () => {
  const swText = readFileSync(SW_PATH, 'utf8');
  const m = swText.match(/const MODULES\s*=\s*\[(.*?)\];/s);
  assert.ok(m, 'web/pwa/sw.js must declare const MODULES = [...]');
  const swModules = new Set([...m[1].matchAll(/'([^']+)'/g)].map((x) => x[1]));
  assert.ok(swModules.has('screens-pure.js'), 'screens-pure.js must be in sw.js MODULES');
  assert.ok(swModules.has('screens.js'), 'screens.js must be in sw.js MODULES');

  const screensJs = readFileSync(path.join(JS_DIR, 'screens.js'), 'utf8');
  const loadersBlock = screensJs.match(/export const SCREEN_LOADERS\s*=\s*\{([\s\S]*?)\n\};/);
  assert.ok(loadersBlock, 'screens.js must export SCREEN_LOADERS');

  for (const s of SCREENS) {
    assert.ok(s.module.startsWith('./') && s.module.endsWith('.js'), `invalid module path: ${s.module}`);
    const file = s.module.slice(2);
    assert.ok(existsSync(path.join(JS_DIR, file)), `missing module on disk: ${file}`);
    assert.ok(swModules.has(file), `screen module missing from sw.js MODULES: ${file}`);
    assert.match(
      loadersBlock[1],
      new RegExp(`\\b${s.id}\\s*:`),
      `SCREEN_LOADERS in screens.js must define loader for ${s.id}`,
    );
  }
});

test('every registered screen title, help, and aria key exists in both FR and EN catalogs', () => {
  for (const s of SCREENS) {
    for (const key of [s.titleKey, s.shortTitleKey, s.helpKey, s.ariaKey]) {
      if (!key) continue;
      assert.ok(Object.hasOwn(DICT.fr, key), `missing FR key ${key} for screen ${s.id}`);
      assert.ok(Object.hasOwn(DICT.en, key), `missing EN key ${key} for screen ${s.id}`);
    }
  }
});

test('every registered screen route and former route is served by Go SPA static.go', () => {
  const staticGo = readFileSync(STATIC_GO_PATH, 'utf8');
  const spaBlock = staticGo.match(/spaRoots\s*:=\s*\[\]string\{([\s\S]*?)\n\t\}/);
  assert.ok(spaBlock, 'static.go must declare spaRoots');
  const spaRoots = new Set([...spaBlock[1].matchAll(/"([^"]+)"/g)].map((x) => x[1]));

  const formerBlock = staticGo.match(/var formerScreens = map\[string\]string\{([\s\S]*?)\n\}/);
  assert.ok(formerBlock, 'static.go must declare formerScreens');
  const goFormer = new Set([...formerBlock[1].matchAll(/"([^"]+)":/g)].map((x) => x[1]));

  for (const s of SCREENS) {
    if (s.route !== '') {
      assert.ok(spaRoots.has(s.route), `route ${s.route} (screen ${s.id}) missing from static.go spaRoots`);
    }
    for (const f of s.formerRoutes) {
      assert.ok(goFormer.has(f), `former route ${f} (screen ${s.id}) missing from static.go formerScreens`);
    }
  }
});
