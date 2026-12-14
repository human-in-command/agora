// Tests for issue #62: user-defined spaces selector, inline manager, and project pills.
// COMMAND: node --test tests/front/espaces-62.test.mjs
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import {
  STORAGE_KEY,
  SPACE_ALL,
  loadFilter,
  normalizeFilter,
  reconcileFilter,
  spaceChoices,
  spacePills,
  nextProjectSpaces,
  projectSpaceLabel,
  withContextParam,
} from '../../web/js/context-filter-pure.js';

const REPOS_JS = [
  readFileSync(new URL('../../web/js/repositories.js', import.meta.url), 'utf8'),
  readFileSync(new URL('../../web/js/repositories-catalog.js', import.meta.url), 'utf8'),
].join('\n');
const FILTER_JS = readFileSync(new URL('../../web/js/context-filter.js', import.meta.url), 'utf8');
const MACHINES_JS = [
  readFileSync(new URL('../../web/js/machines.js', import.meta.url), 'utf8'),
  readFileSync(new URL('../../web/js/machines-inventory.js', import.meta.url), 'utf8'),
].join('\n');

const SPACES = [
  { key: 'default', label: 'Défaut', is_default: true, project_count: 1 },
  { key: 'clients-pro', label: 'Clients Pro', is_default: false, project_count: 2 },
  { key: 'labo', label: 'Labo', is_default: false, project_count: 0 },
];

test('v1 localStorage {work, personal} migrates cleanly to v2 {mode} and falls back when space is absent', () => {
  const mkStorage = (obj) => ({
    getItem: (k) => (k === STORAGE_KEY ? JSON.stringify(obj) : null),
  });
  const workFilter = loadFilter(mkStorage({ work: true, personal: false }));
  assert.deepEqual(workFilter, { mode: 'work' });
  // When user has no "work" space on server, reconcileFilter falls back to 'all' (never triggers 422).
  assert.deepEqual(reconcileFilter(workFilter, SPACES), {
    changed: true,
    filter: { mode: SPACE_ALL },
  });
  assert.deepEqual(normalizeFilter({ work: true, personal: true }), { mode: SPACE_ALL });
  assert.deepEqual(normalizeFilter({ work: false, personal: true }), { mode: 'personal' });
});

test('header selector builds dynamic menu and transmits space key in context param', () => {
  const choices = spaceChoices({ mode: 'clients-pro' }, SPACES, 'fr');
  assert.deepEqual(choices, [
    { mode: 'all', label: 'Tous', on: false },
    { mode: 'default', label: 'Défaut', on: false },
    { mode: 'clients-pro', label: 'Clients Pro', on: true },
    { mode: 'labo', label: 'Labo', on: false },
  ]);
  assert.equal(withContextParam('/api/v3/ui/projects', { mode: 'clients-pro' }), '/api/v3/ui/projects?context=clients-pro');
  assert.equal(withContextParam('/api/v3/ui/projects', { mode: 'all' }), '/api/v3/ui/projects');
});

test('project pills support multi-space union, All toggle, and resolved badge labels', () => {
  const pillsAll = spacePills([], true, SPACES, 'fr');
  assert.equal(pillsAll.find((p) => p.isAll).on, true);
  assert.equal(pillsAll.filter((p) => !p.isAll).every((p) => !p.on), true);

  // Turning All off falls back to default space.
  assert.deepEqual(nextProjectSpaces([], true, 'all', SPACES), {
    spaces: ['default'],
    all_spaces: false,
  });
  // Clicking a specific space while All is on selects that space and clears all_spaces.
  assert.deepEqual(nextProjectSpaces([], true, 'labo', SPACES), {
    spaces: ['labo'],
    all_spaces: false,
  });
  // Badge labels resolve space labels or "Tous" / "All".
  assert.equal(projectSpaceLabel(['clients-pro', 'labo'], false, SPACES, 'fr'), 'Clients Pro · Labo');
  assert.equal(projectSpaceLabel([], true, SPACES, 'fr'), 'Tous');
  assert.equal(projectSpaceLabel([], true, SPACES, 'en'), 'All');
});

test('Projects screen wires inline spaces manager, 409 space_in_use confirmation banner, and zero window.confirm', () => {
  assert.match(REPOS_JS, /\/api\/v3\/ui\/spaces/);
  assert.match(REPOS_JS, /\/api\/v3\/ui\/projects\/\$\{repo\.id\}\/spaces/);
  assert.doesNotMatch(REPOS_JS, /\/context-tags/);
  assert.match(REPOS_JS, /space_in_use/);
  assert.match(REPOS_JS, /\?confirm=true/);
  assert.match(REPOS_JS, /rp-banner rp-tone-bad/);
  assert.doesNotMatch(REPOS_JS, /window\.confirm|confirm\(/);
});

test('Projects manager awaits the selector refresh before reloading, so a deleted active space never reaches the API', () => {
  assert.match(REPOS_JS, /import \{ refreshSpaces \} from '\.\/context-filter\.js';/);
  assert.match(REPOS_JS, /const reloadAfterSpacesChange = async \(\) => \{\s*await refreshSpaces\(\);\s*await loadRepositories\(\);\s*\};/);
  // One refresh per mutation: the selector is the only subscriber to agora:spaces-changed.
  assert.doesNotMatch(REPOS_JS, /agora:spaces-changed/);
});

test('header selector reloads on agora:spaces-changed and Machines screen resolves project space badges', () => {
  assert.match(FILTER_JS, /agora:spaces-changed/);
  assert.match(FILTER_JS, /unfilteredPath\('\/api\/v3\/ui\/spaces'\)/);
  assert.match(FILTER_JS, /reconcileFilter/);
  assert.match(MACHINES_JS, /projectSpaceLabel/);
  assert.match(MACHINES_JS, /currentSpaces/);
});
