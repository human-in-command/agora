/*
 * Agora — filter-bar-pure.js: the rules of the filter bar shared by the Usage, Documents and
 * Sessions screens (filter-bar.js draws it). Pure, tested by
 * tests/front/filter-bar.test.mjs.
 *
 * A dimension: `{ key, label, of(row) → value | null, name(value) → text, inline }`.
 * The state: `{ [key]: [value, …] }`. Within a dimension the values add up (OR); across
 * dimensions they narrow (AND).
 */

/** The state with one value added or removed. */
export function toggleValue(state, key, value) {
  const held = (state && state[key]) || [];
  const next = held.includes(value) ? held.filter((v) => v !== value) : [...held, value];
  return withValues(state, key, next);
}

/** The state with the values of one dimension replaced (an empty list clears it). */
export function withValues(state, key, values) {
  const out = { ...(state || {}) };
  if (values && values.length) out[key] = [...values];
  else delete out[key];
  return out;
}

/** Does the bar hold any filter? */
export function hasFilters(state) {
  return Object.values(state || {}).some((values) => values.length > 0);
}

/** The rows that pass every dimension, `except` left out. */
export function applyFilters(rows, dims, state, except = null) {
  const on = (dims || []).filter((d) => d.key !== except && state && (state[d.key] || []).length);
  if (!on.length) return [...(rows || [])];
  return (rows || []).filter((row) => on.every((d) => state[d.key].includes(d.of(row))));
}

/**
 * The options of a dimension, as the other filters leave them: `{ value, label, count,
 * weight, on }`, the heaviest first. A chosen value stays in the list even when nothing
 * matches it any more (count 0): it must remain possible to let go of it.
 */
export function facetOptions(rows, dims, state, key, weightOf = () => 1) {
  const dim = (dims || []).find((d) => d.key === key);
  if (!dim) return [];
  const held = (state && state[key]) || [];
  const byValue = new Map(held.map((v) => [v, { count: 0, weight: 0 }]));
  for (const row of applyFilters(rows, dims, state, key)) {
    const value = dim.of(row);
    if (value == null || value === '') continue;
    const entry = byValue.get(value) || { count: 0, weight: 0 };
    entry.count += 1;
    entry.weight += weightOf(row) || 0;
    byValue.set(value, entry);
  }
  return [...byValue.entries()]
    .map(([value, e]) => ({ value, label: dim.name(value), ...e, on: held.includes(value) }))
    .sort((a, b) => b.weight - a.weight || b.count - a.count || String(a.label).localeCompare(String(b.label)));
}

/** What a closed pill says: its name alone, or its name and its choice ("2" beyond one). */
export function pillText(dim, state) {
  const held = (state && state[dim.key]) || [];
  if (!held.length) return { label: dim.label, choice: null };
  return { label: dim.label, choice: held.length === 1 ? dim.name(held[0]) : String(held.length) };
}

/** The options whose label holds every word typed, without case nor accents. */
export function searchOptions(options, query) {
  const flat = (s) => String(s || '').normalize('NFD').replace(/\p{M}/gu, '').toLowerCase();
  const words = flat(query).split(/\s+/).filter(Boolean);
  return words.length ? options.filter((o) => words.every((w) => flat(o.label).includes(w))) : options;
}

/** Drops the choices no row carries any more (after a Work / Personal switch). */
export function pruneFilters(rows, dims, state) {
  let out = state || {};
  for (const d of dims || []) {
    const held = out[d.key] || [];
    if (!held.length) continue;
    const present = new Set((rows || []).map((row) => d.of(row)));
    const kept = held.filter((v) => present.has(v));
    if (kept.length !== held.length) out = withValues(out, d.key, kept);
  }
  return out;
}
