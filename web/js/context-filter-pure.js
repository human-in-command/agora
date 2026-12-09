/*
 * Agora v2 — the user's interface, context-filter-pure.js:
 * the pure logic of the work / personal context filter (neither DOM nor network).
 *
 * A project (repository) carries explicit context tags: `["work"]`, `["personal"]`, both,
 * or none, set on its card (`tagPills`, `nextTags`). One header selector with three modes:
 * `both` (All), `work` or `personal`. The server filters: `api()` sends the mode with every
 * read (`withContextParam`), and a read giving a state or deciding an action asks for
 * everything (`unfilteredPath`). Nothing here filters a list.
 * The state lives in `localStorage` under `agora.context_filter` as `{work, personal}`
 * (never both false); `contextMode` / `filterForMode` map it to and from a mode.
 *
 * The only import is `currentAppLanguage` for the EN/FR labels.
 */

import { currentAppLanguage } from './i18n-pure.js';

export const STORAGE_KEY = 'agora.context_filter';
export const TAGS = ['work', 'personal'];
/**
 * The screens (router views) the filter acts on; the header selector shows only there, so
 * it never seems to do nothing.
 * `consommation` is the Usage screen (path /usage), `sessions` the Sessions screen,
 * `personnes` the Teams screen (path /teams), `postes` the Machines screen (path /machines).
 */
export const FILTERED_VIEWS = ['pourtoi', 'threads', 'depots', 'documents', 'reseau', 'sessions', 'consommation', 'personnes', 'postes'];

/** Does the filter act on this screen (and so does its selector show)? */
export function filterAppliesTo(view) {
  return FILTERED_VIEWS.includes(view);
}

/**
 * A GET path of the API with the filter's `context` parameter (`work` or `personal`): the
 * server filters its lists (only those it knows how to filter; other routes ignore it).
 * Unchanged when nothing is filtered, outside `/api/v3/`, or when the path already says it.
 */
export function withContextParam(path, filter) {
  if (typeof path !== 'string' || !path.startsWith('/api/v3/')) return path;
  const mode = contextMode(filter);
  if (mode === 'both') return path;
  if (/[?&]context=/.test(path)) return path;
  return path + (path.includes('?') ? '&' : '?') + 'context=' + mode;
}

/**
 * The same read, never filtered: `context=all`, which `withContextParam` leaves alone. For
 * what gives an item's state or decides an action (a thread's participants, a session's
 * menu, the Network sheet): the filter only removes items from lists.
 */
export function unfilteredPath(path) {
  if (typeof path !== 'string' || /[?&]context=/.test(path)) return path;
  return path + (path.includes('?') ? '&' : '?') + 'context=all';
}

/** The selector's modes, in menu order. */
export const MODES = ['both', 'work', 'personal'];

const LABELS = {
  en: { work: 'Work', personal: 'Personal', both: 'All', group: 'Context filter',
    tag_group: 'Project context' },
  fr: { work: 'Pro', personal: 'Perso', both: 'Tous', group: 'Filtre de contexte',
    tag_group: 'Contexte du projet' },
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
 * Resolves a browser `storage` event from another tab: ignores unrelated keys, reloads
 * from `storage` when `key` is null (clear) or `STORAGE_KEY`, and reports whether the
 * active mode changed.
 */
export function nextFilterFromStorage(prevFilter, storage, key) {
  const prev = normalizeFilter(prevFilter);
  if (key != null && key !== STORAGE_KEY) {
    return { changed: false, filter: prev };
  }
  const next = loadFilter(storage);
  return { changed: contextMode(next) !== contextMode(prev), filter: next };
}

/** The selector mode of a state: `'both'`, `'work'` or `'personal'`. */
export function contextMode(filter) {
  const f = normalizeFilter(filter);
  if (f.work && f.personal) return 'both';
  return f.work ? 'work' : 'personal';
}

/** The state of a selector mode; an unknown mode shows everything. */
export function filterForMode(mode) {
  if (mode === 'work') return { work: true, personal: false };
  if (mode === 'personal') return { work: false, personal: true };
  return defaultFilter();
}

/** The selector's menu: one choice per mode, its label and whether it is the current one. */
export function modeChoices(filter, lang) {
  const cur = contextMode(filter);
  const labels = contextLabels(lang);
  return MODES.map((mode) => ({ mode, label: labels[mode], on: mode === cur }));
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
 * The read-only context label of a project (Projects and Machines screens):
 * `Pro`, `Perso` or `Tous` (`Work`, `Personal` or `All` in English); null when untagged.
 */
export function contextTagLabel(tags, lang) {
  const t = cleanTags(tags);
  if (!t.length) return null;
  const labels = contextLabels(lang);
  return labels[t.length === TAGS.length ? 'both' : t[0]];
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

