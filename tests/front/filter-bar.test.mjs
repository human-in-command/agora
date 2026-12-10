// The rules of the shared filter bar (filter-bar-pure.js).
// COMMAND: node --test tests/front/filter-bar.test.mjs
import test from 'node:test';
import assert from 'node:assert/strict';
import { applyFilters, canNarrow, facetOptions, hasFilters, holdsWords, pillText, pruneFilters, searchOptions, toggleValue,
  withValues } from '../../web/js/filter-bar-pure.js';

const DIMS = [
  { key: 'provider', label: 'Provider', of: (r) => r.p, name: (v) => v.toUpperCase() },
  { key: 'model', label: 'Model', of: (r) => r.m, name: String },
];
const ROWS = [
  { p: 'google', m: 'neon', n: 1 },
  { p: 'google', m: 'argon', n: 50 },
  { p: 'zai', m: 'glm', n: 7 },
  { p: 'zai', m: null, n: 3 },
];
const ids = (rows) => rows.map((r) => r.n);

test('values of one filter add up, filters narrow each other', () => {
  assert.deepEqual(ids(applyFilters(ROWS, DIMS, {})), [1, 50, 7, 3]);
  assert.deepEqual(ids(applyFilters(ROWS, DIMS, { model: ['neon', 'glm'] })), [1, 7]);
  assert.deepEqual(ids(applyFilters(ROWS, DIMS, { model: ['neon', 'glm'], provider: ['zai'] })), [7]);
});

test('toggling a value twice leaves no trace', () => {
  const on = toggleValue({}, 'provider', 'zai');
  assert.deepEqual(on, { provider: ['zai'] });
  assert.ok(hasFilters(on));
  const off = toggleValue(on, 'provider', 'zai');
  assert.deepEqual(off, {});
  assert.ok(!hasFilters(off));
  assert.deepEqual(withValues(on, 'provider', []), {});
});

test('the options follow the other filters, not their own, heaviest first', () => {
  const options = facetOptions(ROWS, DIMS, { provider: ['google'], model: ['neon'] }, 'model', (r) => r.n);
  assert.deepEqual(options.map((o) => [o.value, o.weight, o.on]), [['argon', 50, false], ['neon', 1, true]]);
});

test('a chosen value stays in its list when nothing matches it any more', () => {
  const options = facetOptions(ROWS, DIMS, { provider: ['zai'], model: ['neon'] }, 'model');
  assert.deepEqual(options.find((o) => o.value === 'neon'), { value: 'neon', label: 'neon', count: 0, weight: 0, on: true });
});

test('a closed pill says its name, its only choice, or how many', () => {
  assert.deepEqual(pillText(DIMS[0], {}), { label: 'Provider', choice: null });
  assert.deepEqual(pillText(DIMS[0], { provider: ['zai'] }), { label: 'Provider', choice: 'ZAI' });
  assert.deepEqual(pillText(DIMS[0], { provider: ['zai', 'google'] }), { label: 'Provider', choice: '2' });
});

test('the search ignores case and accents', () => {
  const options = [{ label: 'Écran réseau' }, { label: 'Documents' }];
  assert.deepEqual(searchOptions(options, 'reseau ECR'), [options[0]]);
  assert.equal(searchOptions(options, '  ').length, 2);
});

test('a row can hold several values of a dimension', () => {
  const dims = [{ key: 'kind', label: 'Kind', of: (r) => r.k, name: String }];
  const rows = [{ n: 1, k: ['image', 'text'] }, { n: 2, k: ['text'] }, { n: 3, k: [] }];
  assert.deepEqual(ids(applyFilters(rows, dims, { kind: ['image'] })), [1]);
  assert.deepEqual(ids(applyFilters(rows, dims, { kind: ['image', 'text'] })), [1, 2]);
  assert.deepEqual(facetOptions(rows, dims, {}, 'kind').map((o) => [o.value, o.count]), [['text', 2], ['image', 1]]);
  assert.deepEqual(pruneFilters(rows, dims, { kind: ['image', 'file'] }), { kind: ['image'] });
});

test('a dimension that takes no row away is not worth showing', () => {
  assert.equal(canNarrow([{ count: 3, on: false }], 3), false);
  assert.equal(canNarrow([{ count: 2, on: false }], 3), true);
  assert.equal(canNarrow([{ count: 3, on: true }], 3), true);
  assert.equal(canNarrow([], 3), false);
});

test('words are found in any order, all of them, and nothing typed holds everywhere', () => {
  assert.ok(holdsWords('Écran réseau', 'RESEAU écr'));
  assert.ok(!holdsWords('Écran réseau', 'réseau usage'));
  assert.ok(holdsWords('', '  '));
});
