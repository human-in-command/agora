// Tests of the Work / Personal context filter (pure logic, no DOM).
// COMMAND: node --test tests/front/context-filter.test.mjs
import test from 'node:test';
import assert from 'node:assert/strict';
import {
  STORAGE_KEY, defaultFilter, normalizeFilter, loadFilter, saveFilter, toggleContext,
  matchesContextFilter, filterByContext, nextTags, tagPills, contextLabels, cleanTags, isFiltering,
} from '../../web/js/context-filter-pure.js';

const memory = (init = {}) => {
  const m = { ...init };
  return { getItem: (k) => (k in m ? m[k] : null), setItem: (k, v) => { m[k] = String(v); }, m };
};

test('default: both on, shows everything', () => {
  assert.deepEqual(defaultFilter(), { work: true, personal: true });
  for (const tags of [[], ['work'], ['personal'], ['work', 'personal']]) {
    assert.equal(matchesContextFilter(tags, defaultFilter()), true);
  }
  assert.equal(isFiltering(defaultFilter()), false);
});

test('work only hides personal-only items, keeps work, dual and untagged', () => {
  const f = { work: true, personal: false };
  assert.equal(matchesContextFilter(['personal'], f), false);
  assert.equal(matchesContextFilter(['work'], f), true);
  assert.equal(matchesContextFilter(['work', 'personal'], f), true);
  assert.equal(matchesContextFilter([], f), true);
  assert.equal(matchesContextFilter(undefined, f), true);
});

test('personal only hides work-only items, keeps personal, dual and untagged', () => {
  const f = { work: false, personal: true };
  assert.equal(matchesContextFilter(['work'], f), false);
  assert.equal(matchesContextFilter(['personal'], f), true);
  assert.equal(matchesContextFilter(['personal', 'work'], f), true);
  assert.equal(matchesContextFilter([], f), true);
});

test('toggle never leaves both off', () => {
  let f = toggleContext(defaultFilter(), 'work');
  assert.deepEqual(f, { work: false, personal: true });
  f = toggleContext(f, 'personal');
  assert.deepEqual(f, { work: true, personal: false });
  f = toggleContext(f, 'work');
  assert.deepEqual(f, { work: false, personal: true });
  f = toggleContext(f, 'work');
  assert.deepEqual(f, { work: true, personal: true });
  assert.deepEqual(toggleContext(f, 'other'), f);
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

test('filterByContext on lists', () => {
  const items = [{ id: 1, context_tags: ['work'] }, { id: 2, context_tags: ['personal'] },
    { id: 3, context_tags: ['personal', 'work'] }, { id: 4, context_tags: [] }, { id: 5 }];
  assert.equal(filterByContext(items, defaultFilter()).length, 5);
  assert.deepEqual(filterByContext(items, { work: true, personal: false }).map((i) => i.id), [1, 3, 4, 5]);
  assert.deepEqual(filterByContext(items, { work: false, personal: true }).map((i) => i.id), [2, 3, 4, 5]);
  assert.deepEqual(filterByContext(null, { work: true, personal: false }), []);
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
