// Tests of the dynamic Spaces filter (pure logic, no DOM).
// COMMAND: node --test tests/front/context-filter.test.mjs
import test from 'node:test';
import assert from 'node:assert/strict';
import {
  STORAGE_KEY,
  SPACE_ALL,
  defaultFilter,
  normalizeFilter,
  reconcileFilter,
  loadFilter,
  saveFilter,
  nextFilterFromStorage,
  contextMode,
  filterForMode,
  spaceChoices,
  activeSpaceLabel,
  spacePills,
  nextProjectSpaces,
  projectSpaceLabel,
  contextLabels,
  isFiltering,
  filterAppliesTo,
  unfilteredPath,
  withContextParam,
} from '../../web/js/context-filter-pure.js';

const memory = (init = {}) => {
  const m = { ...init };
  return { getItem: (k) => (k in m ? m[k] : null), setItem: (k, v) => { m[k] = String(v); }, m };
};

const SPACES = [
  { key: 'default', label: 'Défaut', is_default: true, project_count: 1 },
  { key: 'clients', label: 'Clients', is_default: false, project_count: 2 },
  { key: 'work', label: 'Pro', is_default: false, project_count: 3 },
  { key: 'personal', label: 'Perso', is_default: false, project_count: 1 },
];

test('contextMode reads v2 {mode} and migrates v1 {work, personal}; invalid states fall back to all', () => {
  assert.equal(contextMode({ mode: 'all' }), 'all');
  assert.equal(contextMode({ mode: 'clients' }), 'clients');
  assert.equal(contextMode({ mode: 'both' }), 'all');
  assert.equal(contextMode({ work: true, personal: true }), 'all');
  assert.equal(contextMode({ work: true, personal: false }), 'work');
  assert.equal(contextMode({ work: false, personal: true }), 'personal');
  assert.equal(contextMode({ work: false, personal: false }), 'all');
  assert.equal(contextMode(null), 'all');
});

test('filterForMode stores v2 {mode} and round-trips arbitrary space keys', () => {
  assert.deepEqual(filterForMode('all'), { mode: 'all' });
  assert.deepEqual(filterForMode('clients'), { mode: 'clients' });
  assert.deepEqual(filterForMode('123'), { mode: 'all' });
  assert.deepEqual(filterForMode('bad/key'), { mode: 'all' });
  const s = memory();
  saveFilter(s, filterForMode('clients'));
  assert.deepEqual(JSON.parse(s.m[STORAGE_KEY]), { mode: 'clients' });
  assert.equal(contextMode(loadFilter(s)), 'clients');
});

test('spaceChoices builds dynamic menu with All first followed by server spaces', () => {
  const c = spaceChoices({ mode: 'clients' }, SPACES, 'fr');
  assert.deepEqual(c.map((x) => x.mode), ['all', 'default', 'clients', 'work', 'personal']);
  assert.deepEqual(c.map((x) => x.label), ['Tous', 'Défaut', 'Clients', 'Pro', 'Perso']);
  assert.deepEqual(c.map((x) => x.on), [false, false, true, false, false]);
  assert.equal(spaceChoices(defaultFilter(), SPACES, 'en')[0].label, 'All');
  assert.equal(activeSpaceLabel({ mode: 'clients' }, SPACES, 'fr'), 'Clients');
  assert.equal(activeSpaceLabel({ mode: 'all' }, SPACES, 'en'), 'All');
});

test('reconcileFilter falls back to all when stored space is missing from server list', () => {
  assert.deepEqual(reconcileFilter({ mode: 'deleted-space' }, SPACES), {
    changed: true,
    filter: { mode: SPACE_ALL },
  });
  assert.deepEqual(reconcileFilter({ mode: 'clients' }, SPACES), {
    changed: false,
    filter: { mode: 'clients' },
  });
  assert.deepEqual(reconcileFilter({ mode: 'all' }, SPACES), {
    changed: false,
    filter: { mode: 'all' },
  });
});

test('normalizeFilter repairs invalid state', () => {
  assert.deepEqual(normalizeFilter(null), defaultFilter());
  assert.deepEqual(normalizeFilter({ work: false, personal: false }), defaultFilter());
  assert.deepEqual(normalizeFilter({ work: false }), { mode: 'personal' });
  assert.deepEqual(normalizeFilter({ mode: '  Clients  ' }), { mode: 'clients' });
});

test('load and save round-trip under agora.context_filter', () => {
  assert.equal(STORAGE_KEY, 'agora.context_filter');
  const s = memory();
  assert.deepEqual(loadFilter(s), defaultFilter());
  assert.equal(saveFilter(s, { mode: 'work' }), true);
  assert.deepEqual(JSON.parse(s.m[STORAGE_KEY]), { mode: 'work' });
  assert.deepEqual(loadFilter(s), { mode: 'work' });
  assert.deepEqual(loadFilter(memory({ [STORAGE_KEY]: '{bad' })), defaultFilter());
  assert.equal(saveFilter({ setItem() { throw new Error('quota'); } }, defaultFilter()), false);
  assert.deepEqual(loadFilter(null), defaultFilter());
});

test('spacePills and nextProjectSpaces toggle multi-space membership and All', () => {
  const pills = spacePills(['work'], false, SPACES, 'fr');
  assert.deepEqual(pills.map((p) => [p.key, p.on, p.label, p.isAll]), [
    ['default', false, 'Défaut', false],
    ['clients', false, 'Clients', false],
    ['work', true, 'Pro', false],
    ['personal', false, 'Perso', false],
    ['all', false, 'Tous', true],
  ]);

  assert.deepEqual(nextProjectSpaces(['work'], false, 'clients', SPACES), {
    spaces: ['clients', 'work'],
    all_spaces: false,
  });
  assert.deepEqual(nextProjectSpaces(['clients', 'work'], false, 'work', SPACES), {
    spaces: ['clients'],
    all_spaces: false,
  });
  assert.deepEqual(nextProjectSpaces(['work'], false, 'all', SPACES), {
    spaces: [],
    all_spaces: true,
  });
  assert.deepEqual(nextProjectSpaces([], true, 'all', SPACES), {
    spaces: ['default'],
    all_spaces: false,
  });
  assert.deepEqual(nextProjectSpaces([], true, 'clients', SPACES), {
    spaces: ['clients'],
    all_spaces: false,
  });
});

test('projectSpaceLabel resolves labels, All for all_spaces, or null when empty', () => {
  assert.equal(projectSpaceLabel(['work'], false, SPACES, 'fr'), 'Pro');
  assert.equal(projectSpaceLabel(['clients', 'work'], false, SPACES, 'fr'), 'Clients · Pro');
  assert.equal(projectSpaceLabel([], true, SPACES, 'fr'), 'Tous');
  assert.equal(projectSpaceLabel([], true, SPACES, 'en'), 'All');
  assert.equal(projectSpaceLabel([], false, SPACES, 'fr'), null);
  assert.equal(projectSpaceLabel(undefined, false, SPACES, 'fr'), null);
  assert.equal(contextLabels('en').all, 'All');
  assert.equal(contextLabels('fr').all, 'Tous');
});

test('nextFilterFromStorage syncs across tabs on STORAGE_KEY or clear, ignores other keys', () => {
  const s = memory({ [STORAGE_KEY]: JSON.stringify({ mode: 'clients' }) });
  assert.deepEqual(nextFilterFromStorage(defaultFilter(), s, 'agora.theme', SPACES), {
    changed: false,
    filter: defaultFilter(),
  });
  assert.deepEqual(nextFilterFromStorage(defaultFilter(), s, STORAGE_KEY, SPACES), {
    changed: true,
    filter: { mode: 'clients' },
  });
  assert.deepEqual(nextFilterFromStorage({ mode: 'clients' }, s, STORAGE_KEY, SPACES), {
    changed: false,
    filter: { mode: 'clients' },
  });
  const empty = memory();
  assert.deepEqual(nextFilterFromStorage({ mode: 'clients' }, empty, null, SPACES), {
    changed: true,
    filter: defaultFilter(),
  });
});

test('isFiltering reports true for any space key and false for all', () => {
  assert.equal(isFiltering(defaultFilter()), false);
  assert.equal(isFiltering(filterForMode('clients')), true);
});

test('filterAppliesTo: the selector shows only on the screens it filters', () => {
  for (const v of ['pourtoi', 'threads', 'depots', 'documents', 'reseau', 'sessions', 'consommation', 'personnes', 'postes']) {
    assert.equal(filterAppliesTo(v), true, v);
  }
  for (const v of ['usage', 'abonnements', 'admin', '']) {
    assert.equal(filterAppliesTo(v), false, v);
  }
});

test('withContextParam: API reads carry the space key, nothing else changes', () => {
  const clients = filterForMode('clients');
  const personal = filterForMode('personal');
  assert.equal(withContextParam('/api/v3/threads?state=open', clients), '/api/v3/threads?state=open&context=clients');
  assert.equal(withContextParam('/api/v3/ui/documents', personal), '/api/v3/ui/documents?context=personal');
  assert.equal(withContextParam('/api/v3/threads', defaultFilter()), '/api/v3/threads', 'All: no parameter');
  assert.equal(withContextParam('/static/js/app.js', clients), '/static/js/app.js', 'outside the API');
  assert.equal(withContextParam('/api/v3/threads?context=personal', clients), '/api/v3/threads?context=personal',
    'an explicit context is kept');
});

test('unfilteredPath: a state or action read is never filtered, whatever the selector says', () => {
  const clients = filterForMode('clients');
  assert.equal(unfilteredPath('/api/v3/ui/sessions'), '/api/v3/ui/sessions?context=all');
  assert.equal(unfilteredPath('/api/v3/activity?machine=a'), '/api/v3/activity?machine=a&context=all');
  assert.equal(unfilteredPath('/api/v3/activity?context=work'), '/api/v3/activity?context=work');
  assert.equal(withContextParam(unfilteredPath('/api/v3/ui/sessions'), clients), '/api/v3/ui/sessions?context=all');
});

test('the pure module filters no list: the server does (agora#111)', async () => {
  const M = await import('../../web/js/context-filter-pure.js');
  for (const gone of ['matchesContextFilter', 'filterByContext', 'threadVisible', 'filterThreads',
    'filterDocuments', 'hiddenContextNote', 'otherContextMode', 'threadAwaitsHuman']) {
    assert.equal(M[gone], undefined, gone);
  }
});
