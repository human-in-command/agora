// Tests of the Work / Personal context filter (pure logic, no DOM).
// COMMAND: node --test tests/front/context-filter.test.mjs
import test from 'node:test';
import assert from 'node:assert/strict';
import {
  STORAGE_KEY, defaultFilter, normalizeFilter, loadFilter, saveFilter, nextFilterFromStorage, contextMode, filterForMode, modeChoices, MODES, contextTagLabel,
  nextTags, tagPills, contextLabels, cleanTags, isFiltering,
  filterAppliesTo,
  unfilteredPath, withContextParam,
} from '../../web/js/context-filter-pure.js';

const memory = (init = {}) => {
  const m = { ...init };
  return { getItem: (k) => (k in m ? m[k] : null), setItem: (k, v) => { m[k] = String(v); }, m };
};

test('contextMode reads the three modes; invalid states fall back to both', () => {
  assert.equal(contextMode({ work: true, personal: true }), 'both');
  assert.equal(contextMode({ work: true, personal: false }), 'work');
  assert.equal(contextMode({ work: false, personal: true }), 'personal');
  assert.equal(contextMode({ work: false, personal: false }), 'both');
  assert.equal(contextMode(null), 'both');
});

test('filterForMode keeps the stored {work, personal} format and round-trips', () => {
  assert.deepEqual(filterForMode('both'), { work: true, personal: true });
  assert.deepEqual(filterForMode('work'), { work: true, personal: false });
  assert.deepEqual(filterForMode('personal'), { work: false, personal: true });
  assert.deepEqual(filterForMode('other'), defaultFilter());
  for (const m of MODES) assert.equal(contextMode(filterForMode(m)), m);
  const s = memory();
  saveFilter(s, filterForMode('personal'));
  assert.equal(contextMode(loadFilter(s)), 'personal');
});

test('modeChoices: three exclusive choices in menu order, current one marked', () => {
  const c = modeChoices({ work: true, personal: false }, 'fr');
  assert.deepEqual(c.map((x) => x.mode), ['both', 'work', 'personal']);
  assert.deepEqual(c.map((x) => x.label), ['Tous', 'Pro', 'Perso']);
  assert.deepEqual(c.map((x) => x.on), [false, true, false]);
  assert.deepEqual(modeChoices(defaultFilter(), 'en').map((x) => x.label), ['All', 'Work', 'Personal']);
});

test('normalizeFilter repairs invalid state', () => {
  assert.deepEqual(normalizeFilter(null), defaultFilter());
  assert.deepEqual(normalizeFilter({ work: false, personal: false }), defaultFilter());
  assert.deepEqual(normalizeFilter({ work: false }), { work: false, personal: true });
});

test('load and save round-trip under agora.context_filter', () => {
  assert.equal(STORAGE_KEY, 'agora.context_filter');
  const s = memory();
  assert.deepEqual(loadFilter(s), defaultFilter());
  assert.equal(saveFilter(s, { work: true, personal: false }), true);
  assert.deepEqual(JSON.parse(s.m[STORAGE_KEY]), { work: true, personal: false });
  assert.deepEqual(loadFilter(s), { work: true, personal: false });
  assert.deepEqual(loadFilter(memory({ [STORAGE_KEY]: '{bad' })), defaultFilter());
  assert.equal(saveFilter({ setItem() { throw new Error('quota'); } }, defaultFilter()), false);
  assert.deepEqual(loadFilter(null), defaultFilter());
});

test('nextTags toggles one tag, sorted and deduplicated', () => {
  assert.deepEqual(nextTags([], 'work'), ['work']);
  assert.deepEqual(nextTags(['work'], 'personal'), ['work', 'personal']);
  assert.deepEqual(nextTags(['work', 'personal'], 'work'), ['personal']);
  assert.deepEqual(nextTags(['work'], 'work'), []);
  assert.deepEqual(nextTags(['work'], 'bogus'), ['work']);
  assert.deepEqual(cleanTags(['x', 'personal', 'personal']), ['personal']);
});

test('labels: Pro / Perso in French, Work / Personal in English', () => {
  assert.deepEqual(tagPills(['work'], 'fr').map((p) => [p.tag, p.on, p.label]),
    [['work', true, 'Pro'], ['personal', false, 'Perso']]);
  assert.deepEqual(tagPills([], 'en').map((p) => p.label), ['Work', 'Personal']);
  assert.equal(contextLabels('en').work, 'Work');
  assert.equal(contextLabels('fr').personal, 'Perso');
});

test('nextFilterFromStorage syncs across tabs on STORAGE_KEY or clear, ignores other keys', () => {
  const s = memory({ [STORAGE_KEY]: JSON.stringify({ work: true, personal: false }) });
  assert.deepEqual(nextFilterFromStorage(defaultFilter(), s, 'agora.theme'), {
    changed: false,
    filter: defaultFilter(),
  });
  assert.deepEqual(nextFilterFromStorage(defaultFilter(), s, STORAGE_KEY), {
    changed: true,
    filter: { work: true, personal: false },
  });
  assert.deepEqual(nextFilterFromStorage({ work: true, personal: false }, s, STORAGE_KEY), {
    changed: false,
    filter: { work: true, personal: false },
  });
  const empty = memory();
  assert.deepEqual(nextFilterFromStorage({ work: true, personal: false }, empty, null), {
    changed: true,
    filter: defaultFilter(),
  });
});

test('contextTagLabel: Pro, Perso, Tous (Work, Personal, All), or nothing when untagged', () => {
  assert.equal(contextTagLabel(['work'], 'fr'), 'Pro');
  assert.equal(contextTagLabel(['personal'], 'fr'), 'Perso');
  assert.equal(contextTagLabel(['personal', 'work'], 'fr'), 'Tous');
  assert.equal(contextTagLabel(['work', 'personal'], 'en'), 'All');
  assert.equal(contextTagLabel([], 'fr'), null);
  assert.equal(contextTagLabel(undefined, 'fr'), null);
  assert.equal(contextTagLabel(['other'], 'fr'), null);
});

test('filterAppliesTo: the selector shows only on the screens it filters', () => {
  for (const v of ['pourtoi', 'threads', 'depots', 'documents', 'reseau', 'sessions', 'consommation', 'personnes', 'postes']) {
    assert.equal(filterAppliesTo(v), true, v);
  }
  for (const v of ['usage', 'abonnements', 'admin', '']) {
    assert.equal(filterAppliesTo(v), false, v);
  }
});

test('withContextParam: API reads carry the filter, nothing else changes', () => {
  const work = filterForMode('work');
  const personal = filterForMode('personal');
  assert.equal(withContextParam('/api/v3/threads?state=open', work), '/api/v3/threads?state=open&context=work');
  assert.equal(withContextParam('/api/v3/ui/documents', personal), '/api/v3/ui/documents?context=personal');
  assert.equal(withContextParam('/api/v3/threads', defaultFilter()), '/api/v3/threads', 'All: no parameter');
  assert.equal(withContextParam('/static/js/app.js', work), '/static/js/app.js', 'outside the API');
  assert.equal(withContextParam('/api/v3/threads?context=personal', work), '/api/v3/threads?context=personal',
    'an explicit context is kept');
});

test('unfilteredPath: a state or action read is never filtered, whatever the selector says', () => {
  const work = filterForMode('work');
  assert.equal(unfilteredPath('/api/v3/ui/sessions'), '/api/v3/ui/sessions?context=all');
  assert.equal(unfilteredPath('/api/v3/activity?machine=a'), '/api/v3/activity?machine=a&context=all');
  assert.equal(unfilteredPath('/api/v3/activity?context=work'), '/api/v3/activity?context=work');
  // `api()` then leaves it alone under a filter.
  assert.equal(withContextParam(unfilteredPath('/api/v3/ui/sessions'), work), '/api/v3/ui/sessions?context=all');
});

test('the pure module filters no list: the server does (agora#111)', async () => {
  const M = await import('../../web/js/context-filter-pure.js');
  for (const gone of ['matchesContextFilter', 'filterByContext', 'threadVisible', 'filterThreads',
    'filterDocuments', 'hiddenContextNote', 'otherContextMode', 'threadAwaitsHuman']) {
    assert.equal(M[gone], undefined, gone);
  }
});
