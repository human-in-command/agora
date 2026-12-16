// @ts-check
/*
 * Odea v2 — the user's interface, context-filter-pure.js:
 * the pure logic of the dynamic spaces filter (neither DOM nor network).
 *
 * A project (repository) belongs to a set of user-defined spaces (`spaces: [keys]`)
 * or is available in all spaces (`all_spaces: true`), set on its card (`spacePills`,
 * `nextProjectSpaces`). One header selector shows `all` (All) plus one entry per
 * server space (`spaceChoices`). The server filters: `api()` sends the selected space
 * key with every read (`withContextParam`), and a read giving a state or deciding an
 * action asks for everything (`unfilteredPath`). Nothing here filters a list.
 *
 * The active selection lives in `localStorage` under `odea.context_filter` as v2
 * `{mode: 'all' | '<key>'}` (migrated transparently from v1 `{work, personal}`).
 * When the stored key is absent from the server's spaces list, `reconcileFilter`
 * falls back to `'all'` so no screen ever sends a stale key.
 *
 * The only import is `currentAppLanguage` for the EN/FR fixed labels.
 */

import { currentAppLanguage } from './i18n-pure.js';

export const STORAGE_KEY = 'odea.context_filter';
export const SPACE_ALL = 'all';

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
 * A GET path of the API with the filter's `context` parameter (a space key): the
 * server filters its lists (only those it knows how to filter; other routes ignore it).
 * Unchanged when nothing is filtered (`all`), outside `/api/v3/`, or when the path already says it.
 */
export function withContextParam(path, filter) {
  if (typeof path !== 'string' || !path.startsWith('/api/v3/')) return path;
  const mode = contextMode(filter);
  if (mode === SPACE_ALL) return path;
  if (/[?&]context=/.test(path)) return path;
  return path + (path.includes('?') ? '&' : '?') + 'context=' + encodeURIComponent(mode);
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

const LABELS = {
  en: { all: 'All', group: 'Space filter', tag_group: 'Project spaces', spaces_tag: 'Spaces' },
  fr: { all: 'Tous', group: 'Filtre d’espace', tag_group: 'Espaces du projet', spaces_tag: 'Espaces' },
};

/** The fixed labels in the applied language (or the one given). */
export function contextLabels(lang) {
  const l = lang || currentAppLanguage();
  return LABELS[l === 'en' ? 'en' : 'fr'];
}

/** The default state: everything shown. */
export function defaultFilter() {
  return { mode: SPACE_ALL };
}

function cleanModeKey(raw) {
  if (typeof raw !== 'string') return SPACE_ALL;
  const k = raw.trim().toLowerCase();
  if (!k || k === SPACE_ALL || k === 'both') return SPACE_ALL;
  if (!/^[a-z0-9]+(?:-[a-z0-9]+)*$/.test(k) || /^[0-9]+$/.test(k) || k.length > 40) return SPACE_ALL;
  return k;
}

/**
 * Normalizes any stored filter into v2 `{mode: 'all' | '<key>'}`, migrating v1
 * `{work, personal}` transparently. Invalid values fall back to `{mode: 'all'}`.
 */
export function normalizeFilter(raw) {
  if (!raw || typeof raw !== 'object') return defaultFilter();
  if (typeof raw.mode === 'string') {
    return { mode: cleanModeKey(raw.mode) };
  }
  if ('work' in raw || 'personal' in raw) {
    const work = raw.work !== false;
    const personal = raw.personal !== false;
    if (work && !personal) return { mode: 'work' };
    if (!work && personal) return { mode: 'personal' };
    return defaultFilter();
  }
  return defaultFilter();
}

/**
 * Reconciles the stored filter against the user's server spaces list: if the
 * active space key does not exist (deleted or unmigrated), falls back to `'all'`.
 */
export function reconcileFilter(filter, spaces) {
  const cur = normalizeFilter(filter);
  if (cur.mode === SPACE_ALL) return { changed: false, filter: cur };
  if (!Array.isArray(spaces) || spaces.length === 0) return { changed: false, filter: cur };
  const exists = spaces.some((s) => s && s.key === cur.mode);
  if (!exists) return { changed: true, filter: defaultFilter() };
  return { changed: false, filter: cur };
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

/** Writes the v2 state; returns false when the storage refuses. */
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
 * from `storage` when `key` is null (clear) or `STORAGE_KEY`, reconciles against `spaces`
 * when provided, and reports whether the active mode changed.
 */
export function nextFilterFromStorage(prevFilter, storage, key, spaces) {
  const prev = normalizeFilter(prevFilter);
  if (key != null && key !== STORAGE_KEY) {
    return { changed: false, filter: prev };
  }
  let next = loadFilter(storage);
  if (Array.isArray(spaces) && spaces.length > 0) {
    next = reconcileFilter(next, spaces).filter;
  }
  return { changed: contextMode(next) !== contextMode(prev), filter: next };
}

/** The active space mode: `'all'` or a space key. */
export function contextMode(filter) {
  return normalizeFilter(filter).mode;
}

/** The state for a space mode; an invalid mode shows everything (`'all'`). */
export function filterForMode(mode) {
  return { mode: cleanModeKey(mode) };
}

/** True when the filter hides something (not `'all'`). */
export function isFiltering(filter) {
  return contextMode(filter) !== SPACE_ALL;
}

/**
 * The spaces a selector or pill row may offer: the server list without the unused
 * default space (`is_default` with `project_count === 0` — a missing count is never
 * read as unused, so fixtures may omit it), unless the space is kept (`keepKeys`:
 * the project carries it, or it is the active filter mode). The default is never
 * hidden when it is the only space, nor when no other (non-default) space exists.
 */
export function visibleSpaces(spaces, keepKeys = []) {
  const list = Array.isArray(spaces) ? spaces : [];
  const keep = new Set(Array.isArray(keepKeys) ? keepKeys : []);
  const hasOtherSpace = list.some((s) => s && typeof s.key === 'string' && s.is_default !== true);
  if (!hasOtherSpace) return [...list];
  return list.filter((s) => !(s && s.is_default === true && s.project_count === 0 && !keep.has(s.key)));
}

/**
 * The selector's dynamic menu: `'all'` ("Tous" / "All") followed by one entry
 * per server space, with `on` marking the active choice.
 */
export function spaceChoices(filter, spaces, lang) {
  const cur = contextMode(filter);
  const labels = contextLabels(lang);
  const list = visibleSpaces(spaces, cur !== SPACE_ALL ? [cur] : []);
  return [
    { mode: SPACE_ALL, label: labels.all, on: cur === SPACE_ALL },
    ...list.filter((s) => s && typeof s.key === 'string' && s.key !== SPACE_ALL).map((s) => ({
      mode: s.key,
      label: s.label || s.key,
      on: cur === s.key,
    })),
  ];
}

/** Display label of the active mode in the header pill. */
export function activeSpaceLabel(filter, spaces, lang) {
  const mode = contextMode(filter);
  const labels = contextLabels(lang);
  if (mode === SPACE_ALL) return labels.all;
  const list = Array.isArray(spaces) ? spaces : [];
  const found = list.find((s) => s && s.key === mode);
  return found ? (found.label || found.key) : mode;
}

/**
 * The space pills of a project card or creation form: one pill per server space
 * plus a trailing "All" ("Tous") pill toggling `all_spaces`.
 */
export function spacePills(projectSpaces, allSpaces, spaces, lang) {
  const labels = contextLabels(lang);
  const list = visibleSpaces(spaces, Array.isArray(projectSpaces) ? projectSpaces : []);
  const selected = new Set(Array.isArray(projectSpaces) ? projectSpaces : []);
  const isAll = allSpaces === true;
  return [
    ...list.filter((s) => s && typeof s.key === 'string' && s.key !== SPACE_ALL).map((s) => ({
      key: s.key,
      label: s.label || s.key,
      on: !isAll && selected.has(s.key),
      isAll: false,
    })),
    { key: SPACE_ALL, label: labels.all, on: isAll, isAll: true },
  ];
}

/**
 * Computes the next `{spaces, all_spaces}` payload after clicking a project space
 * pill (`clickedKey` is a space key or `'all'`).
 */
export function nextProjectSpaces(projectSpaces, allSpaces, clickedKey, spaces) {
  const list = Array.isArray(spaces) ? spaces : [];
  const validKeys = new Set(list.filter((s) => s && typeof s.key === 'string' && s.key !== SPACE_ALL).map((s) => s.key));
  const defaultSpace = list.find((s) => s && s.is_default);
  const cur = Array.isArray(projectSpaces) ? projectSpaces.filter((k) => validKeys.has(k)) : [];

  if (clickedKey === SPACE_ALL) {
    if (allSpaces === true) {
      // Turning "All" off lands on the default space — unless it is unused, then on
      // the first visible non-default space.
      if (defaultSpace && defaultSpace.project_count === 0) {
        const fallback = visibleSpaces(list, cur).find((s) => s && typeof s.key === 'string' && s.key !== SPACE_ALL && s.is_default !== true);
        if (fallback) return { spaces: [fallback.key], all_spaces: false };
      }
      return { spaces: defaultSpace ? [defaultSpace.key] : [], all_spaces: false };
    }
    return { spaces: [], all_spaces: true };
  }
  if (!validKeys.has(clickedKey)) {
    return { spaces: [...new Set(cur)].sort(), all_spaces: allSpaces === true };
  }
  const base = allSpaces === true ? [] : cur;
  const next = base.includes(clickedKey)
    ? base.filter((k) => k !== clickedKey)
    : [...base, clickedKey];
  return { spaces: [...new Set(next)].sort(), all_spaces: false };
}

/**
 * Read-only badge label of a project (Projects and Machines screens):
 * "Tous" / "All" when `all_spaces` is true, resolved space labels joined by ` · `
 * otherwise, or null when the project carries no space.
 */
export function projectSpaceLabel(projectSpaces, allSpaces, spaces, lang) {
  const labels = contextLabels(lang);
  if (allSpaces === true) return labels.all;
  const keys = Array.isArray(projectSpaces) ? projectSpaces.filter((k) => typeof k === 'string' && k.trim() !== '') : [];
  if (!keys.length) return null;
  const byKey = new Map((Array.isArray(spaces) ? spaces : []).filter((s) => s && s.key).map((s) => [s.key, s.label || s.key]));
  return keys.map((k) => byKey.get(k) || k).join(' · ');
}

/**
 * Stable fingerprint of the loaded spaces catalog (keys + labels), used to detect
 * late initial loads or renames without re-fetching lists from the server.
 */
export function spacesCatalogSig(spaces) {
  if (!Array.isArray(spaces) || !spaces.length) return '';
  return spaces
    .filter((s) => s && typeof s.key === 'string' && s.key !== '')
    .map((s) => `${s.key}:${s.label || s.key}`)
    .join('|');
}

/**
 * Display descriptor for an item's space badge on a given UI surface:
 * - `'thread-head'`: open thread meta bar — shows resolved labels or "Tous"/"All" (`isAll: true`).
 * - `'thread-list'`: left thread list — shows resolved labels, hides `all_spaces` to avoid noise.
 * - `'for-you'`: For You scoped cards — shows resolved labels or "Tous"/"All" (`isAll: true`).
 * Returns `{ label, isAll, tooltip }` or `null` when nothing should be displayed.
 */
export function spaceBadgeView(item, surface, spaces, lang) {
  if (!item || typeof item !== 'object') return null;
  const allSpaces = item.all_spaces === true;
  if (allSpaces && surface === 'thread-list') return null;
  const label = projectSpaceLabel(item.spaces, allSpaces, spaces, lang);
  if (!label) return null;
  const labels = contextLabels(lang);
  return {
    label,
    isAll: allSpaces,
    tooltip: `${labels.spaces_tag} · ${label}`,
  };
}
