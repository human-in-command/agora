/*
 * Agora v2 — the user's interface, context-filter-pure.js:
 * the pure logic of the work / personal context filter (neither DOM nor network).
 *
 * A project (repository) carries explicit context tags: `["work"]`, `["personal"]`, both,
 * or none. Two switches (Work, Personal) in the header decide what is shown:
 *  - both on: everything is shown;
 *  - one on: items tagged for the other side only are hidden; items tagged for both sides,
 *    for the active side, or not tagged at all stay visible;
 *  - never both off: switching the last active one off turns the other one on.
 * The state lives in `localStorage` under `agora.context_filter`.
 *
 * The only import is `currentAppLanguage` for the EN/FR labels.
 */

import { currentAppLanguage } from './i18n-pure.js';

export const STORAGE_KEY = 'agora.context_filter';
export const TAGS = ['work', 'personal'];

const LABELS = {
  en: { work: 'Work', personal: 'Personal', group: 'Context filter',
    tag_group: 'Project context', hint: 'Show work and personal items' },
  fr: { work: 'Pro', personal: 'Perso', group: 'Filtre de contexte',
    tag_group: 'Contexte du projet', hint: 'Afficher le professionnel et le personnel' },
};

/** The labels in the applied language (or the one given). */
export function contextLabels(lang) {
  const l = lang || currentAppLanguage();
  return LABELS[l === 'en' ? 'en' : 'fr'];
}

/** The default state: everything shown. */
export function defaultFilter() {
  return { work: true, personal: true };
}

/** Any stored value becomes a valid state; both off falls back to everything shown. */
export function normalizeFilter(raw) {
  if (!raw || typeof raw !== 'object') return defaultFilter();
  const work = raw.work !== false;
  const personal = raw.personal !== false;
  if (!work && !personal) return defaultFilter();
  return { work, personal };
}

/** Reads the state from a `localStorage`-like object (never throws). */
export function loadFilter(storage) {
  try {
    const text = storage && storage.getItem(STORAGE_KEY);
    return normalizeFilter(text ? JSON.parse(text) : null);
  } catch {
    return defaultFilter();
  }
}

/** Writes the state; returns false when the storage refuses. */
export function saveFilter(storage, filter) {
  try {
    storage.setItem(STORAGE_KEY, JSON.stringify(normalizeFilter(filter)));
    return true;
  } catch {
    return false;
  }
}

/**
 * Flips one switch. Turning the last active switch off turns the other one on instead,
 * so the interface never goes blank.
 */
export function toggleContext(filter, which) {
  const cur = normalizeFilter(filter);
  if (!TAGS.includes(which)) return cur;
  const other = which === 'work' ? 'personal' : 'work';
  if (cur[which]) {
    return cur[other] ? { ...cur, [which]: false } : { [which]: false, [other]: true };
  }
  return { ...cur, [which]: true };
}

/** True when the filter hides something (not both on). */
export function isFiltering(filter) {
  const f = normalizeFilter(filter);
  return !(f.work && f.personal);
}

/** Cleans a tag list: known tags only, deduplicated, sorted. */
export function cleanTags(tags) {
  if (!Array.isArray(tags)) return [];
  return TAGS.filter((t) => tags.includes(t));
}

/**
 * Does an item with these tags stay visible? Untagged and dual-tagged items always do;
 * a single-tagged item shows when its own side is on.
 */
export function matchesContextFilter(tags, filter) {
  const f = normalizeFilter(filter);
  if (f.work && f.personal) return true;
  const t = cleanTags(tags);
  if (t.length === 0 || t.length === TAGS.length) return true;
  return f[t[0]] === true;
}

/** Keeps the items whose tags match; `getTags` reads them (default: `item.context_tags`). */
export function filterByContext(items, filter, getTags = (item) => item && item.context_tags) {
  const list = Array.isArray(items) ? items : [];
  if (!isFiltering(filter)) return list;
  return list.filter((item) => matchesContextFilter(getTags(item), filter));
}

/** The tag list after a click on one tag pill (added when absent, removed when present). */
export function nextTags(tags, which) {
  if (!TAGS.includes(which)) return cleanTags(tags);
  const cur = cleanTags(tags);
  return cleanTags(cur.includes(which) ? cur.filter((t) => t !== which) : [...cur, which]);
}

/** The pills of a project card: one per tag, with its state and label. */
export function tagPills(tags, lang) {
  const cur = cleanTags(tags);
  const labels = contextLabels(lang);
  return TAGS.map((tag) => ({ tag, on: cur.includes(tag), label: labels[tag] }));
}
