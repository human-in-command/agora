/*
 * Odea — filter-bar-pure.js: the rules of the filter bar shared by the Usage, Documents and
 * Sessions screens (filter-bar.js draws it). Pure, tested by
 * tests/front/filter-bar.test.mjs.
 *
 * A dimension: `{ key, label, of(row) → value | values | null, name(value) → text, inline }`.
 * The state: `{ [key]: [value, …] }`. Within a dimension the values add up (OR); across
 * dimensions they narrow (AND).
 */
// @ts-check

/**
 * A filter dimension: how one facet of a row is read, named and shown.
 * @typedef {object} FilterDimension
 * @property {string} key
 * @property {string} label
 * @property {(row: object) => (string | string[] | null)} of
 * @property {(value: string) => string} name
 * @property {boolean} [inline]
 */

/** The state of the bar: the chosen values of each dimension, keyed by dimension key. */
/** @typedef {Record<string, string[]>} FilterState */

/** The values a row holds in a dimension: none, one, or several. */
function valuesOf(dim, row) {
  const v = dim.of(row);
  return (Array.isArray(v) ? v : [v]).filter((x) => x != null && x !== '');
}

/** The state with one value added or removed. */
/** @param {FilterState|null} state @param {string} key @param {string} value @returns {FilterState} */
export function toggleValue(state, key, value) {
  const held = (state && state[key]) || [];
  const next = held.includes(value) ? held.filter((v) => v !== value) : [...held, value];
  return withValues(state, key, next);
}

/** The state with the values of one dimension replaced (an empty list clears it). */
/** @param {FilterState|null} state @param {string} key @param {string[]|null} [values] @returns {FilterState} */
export function withValues(state, key, values) {
  const out = { ...(state || {}) };
  if (values && values.length) out[key] = [...values];
  else delete out[key];
  return out;
}

/** Does the bar hold any filter? */
/** @param {FilterState|null} state @returns {boolean} */
export function hasFilters(state) {
  return Object.values(state || {}).some((values) => values.length > 0);
}

/** The rows that pass every dimension, `except` left out. */
/** @param {object[]|null} rows @param {FilterDimension[]|null} dims @param {FilterState|null} state @param {string|null} [except] @returns {object[]} */
export function applyFilters(rows, dims, state, except = null) {
  const on = (dims || []).filter((d) => d.key !== except && state && (state[d.key] || []).length);
  if (!on.length) return [...(rows || [])];
  return (rows || []).filter((row) => on.every((d) => valuesOf(d, row).some((v) => state[d.key].includes(v))));
}

/**
 * The options of a dimension, as the other filters leave them: `{ value, label, count,
 * weight, on }`, the heaviest first. A chosen value stays in the list even when nothing
 * matches it any more (count 0): it must remain possible to let go of it.
 */
/** @param {object[]|null} rows @param {FilterDimension[]|null} dims @param {FilterState|null} state @param {string} key @param {(row: object) => number} [weightOf] @returns {{value: string, label: string, count: number, weight: number, on: boolean}[]} */
export function facetOptions(rows, dims, state, key, weightOf = () => 1) {
  const dim = (dims || []).find((d) => d.key === key);
  if (!dim) return [];
  const held = (state && state[key]) || [];
  const byValue = new Map(held.map((v) => [v, { count: 0, weight: 0 }]));
  for (const row of applyFilters(rows, dims, state, key)) {
    for (const value of valuesOf(dim, row)) {
      const entry = byValue.get(value) || { count: 0, weight: 0 };
      entry.count += 1;
      entry.weight += weightOf(row) || 0;
      byValue.set(value, entry);
    }
  }
  return [...byValue.entries()]
    .map(([value, e]) => ({ value, label: dim.name(value), ...e, on: held.includes(value) }))
    .sort((a, b) => b.weight - a.weight || b.count - a.count || String(a.label).localeCompare(String(b.label)));
}

/** Is a dimension worth showing: can one of its options take some of the `total` rows away? */
/** @param {{count: number, on: boolean}[]} options @param {number} total @returns {boolean} */
export function canNarrow(options, total) {
  return options.some((o) => o.on || o.count < total);
}

/** What a closed pill says: its name alone, or its name and its choice ("2" beyond one). */
/** @param {FilterDimension} dim @param {FilterState|null} state @returns {{label: string, choice: string|null}} */
export function pillText(dim, state) {
  const held = (state && state[dim.key]) || [];
  if (!held.length) return { label: dim.label, choice: null };
  return { label: dim.label, choice: held.length === 1 ? dim.name(held[0]) : String(held.length) };
}

const flat = (s) => String(s || '').normalize('NFD').replace(/\p{M}/gu, '').toLowerCase();

/** Does a text hold every word typed, without case nor accents? Nothing typed: yes. */
/** @param {string|null|undefined} text @param {string} query @returns {boolean} */
export function holdsWords(text, query) {
  const words = flat(query).split(/\s+/).filter(Boolean);
  if (!words.length) return true;
  const where = flat(text);
  return words.every((w) => where.includes(w));
}

/** The options whose label holds every word typed. */
/** @param {{label: string}[]} options @param {string} query @returns {{label: string}[]} */
export function searchOptions(options, query) {
  return options.filter((o) => holdsWords(o.label, query));
}

/** Drops the choices no row carries any more (after a Work / Personal switch). */
/** @param {object[]|null} rows @param {FilterDimension[]|null} dims @param {FilterState|null} state @returns {FilterState} */
export function pruneFilters(rows, dims, state) {
  let out = state || {};
  for (const d of dims || []) {
    const held = out[d.key] || [];
    if (!held.length) continue;
    const present = new Set((rows || []).flatMap((row) => valuesOf(d, row)));
    const kept = held.filter((v) => present.has(v));
    if (kept.length !== held.length) out = withValues(out, d.key, kept);
  }
  return out;
}
