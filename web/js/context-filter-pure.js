/*
 * Agora v2 — the user's interface, context-filter-pure.js:
 * the pure logic of the work / personal context filter (neither DOM nor network).
 *
 * A project (repository) carries explicit context tags: `["work"]`, `["personal"]`, both,
 * or none. One header selector with three modes decides what is shown:
 *  - `both` (All): everything is shown;
 *  - `work` or `personal`: items tagged for the other side only are hidden; items tagged
 *    for both sides, for the active side, or not tagged at all stay visible.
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

/** The selector's modes, in menu order. */
export const MODES = ['both', 'work', 'personal'];

const LABELS = {
  en: { work: 'Work', personal: 'Personal', both: 'All', group: 'Context filter',
    tag_group: 'Project context', team_tag_group: 'Team context' },
  fr: { work: 'Pro', personal: 'Perso', both: 'Tous', group: 'Filtre de contexte',
    tag_group: 'Contexte du projet', team_tag_group: 'Contexte de l’équipe' },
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

/** The hidden context mode when filtering (`'personal'` in `'work'` mode, `'work'` in `'personal'` mode, null when `'both'`). */
export function otherContextMode(filter) {
  const mode = contextMode(filter);
  if (mode === 'work') return 'personal';
  if (mode === 'personal') return 'work';
  return null;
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

/**
 * The read-only context label of a project or team (Projects, Teams and Machines screens):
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

/**
 * Is the human awaited in this thread? An open request or question addressed to them
 * (`awaits_me`) or a wake-up they set (`my_wakeup`): the context filter never hides it.
 */
export function threadAwaitsHuman(thread) {
  return !!(thread && (thread.awaits_me || thread.my_wakeup));
}

/**
 * Does a thread stay visible under the filter? Its `context_tags` are derived by the server
 * from its team or the projects its sessions worked in (none, or an untagged one: no tag,
 * always shown). Only the thread currently open on screen (`openThreadId`) stays highlighted
 * in the sidebar; threads of the other context are hidden even when awaiting the human.
 */
export function threadVisible(thread, filter, openThreadId) {
  if (!thread) return false;
  if (!isFiltering(filter)) return true;
  const id = thread.id != null ? thread.id : thread.thread_id;
  if (openThreadId != null && String(id) === String(openThreadId)) return true;
  return matchesContextFilter(thread.context_tags, filter);
}

/**
 * Splits a thread list under the filter: `shown` keeps the order, `hidden` counts the
 * others, so the interface can say how many threads the filter hides (never silently).
 */
export function filterThreads(threads, filter, openThreadId) {
  const list = Array.isArray(threads) ? threads : [];
  if (!isFiltering(filter)) return { shown: list, hidden: 0 };
  const shown = list.filter((t) => threadVisible(t, filter, openThreadId));
  return { shown, hidden: list.length - shown.length };
}

/**
 * Splits the Documents screen's list under the filter. A document carries the
 * `context_tags` of its thread (derived by the server); documents of the other context are
 * hidden even when awaiting review (`to_review > 0`), while untagged and dual-tagged items
 * stay visible. `hidden` counts the hidden ones.
 */
export function filterDocuments(items, filter) {
  const list = Array.isArray(items) ? items : [];
  if (!isFiltering(filter)) return { shown: list, hidden: 0 };
  const shown = list.filter((d) => d && matchesContextFilter(d.context_tags, filter));
  return { shown, hidden: list.length - shown.length };
}

/**
 * The count line suffix for threads or documents the filter hides: "· 3 masqués (filtre
 * Pro)", or "· au moins 3 masqués (filtre Pro)" when the list is paginated (`partial: true`);
 * empty when nothing is hidden. `tn` is the agreeing-count translator (injected, to stay pure).
 */
export function hiddenContextNote(hidden, filter, tn, lang, { partial = false } = {}) {
  if (!hidden) return '';
  const key = partial ? 'threads.context_hidden_at_least' : 'threads.context_hidden';
  return ' · ' + tn(key, hidden, { mode: contextLabels(lang)[contextMode(filter)] });
}

/**
 * Does the human need to see this session whatever the filter? An open session that waits
 * for them (a permission, an answer: `waits`, the state known from the connector), whose
 * delivery is blocked, or that is unreachable (the error states of the Sessions and Machines
 * screens). An ended or paused session needs nothing; payloads without a live `state` field
 * (such as `/api/v3/activity`) rely on `waits` and `delivery_blocked`.
 */
export function sessionNeedsHuman(session, waits) {
  if (!session || session.ended_at) return false;
  if (waits) return true;
  if (session.delivery_blocked) return true;
  if (session.paused || session.push_paused_at) return false;
  if (session.state == null) return false;
  return session.state !== 'listening' && session.state !== 'busy';
}

/**
 * Splits the Sessions screen's list under the filter. A session carries the `context_tags`
 * of its project (derived by the server; no project or an untagged one: no tag, always
 * shown); sessions of the other context are hidden even when waiting, blocked or
 * unreachable. `hidden` counts the hidden ones.
 */
export function filterSessions(sessions, filter) {
  const list = Array.isArray(sessions) ? sessions : [];
  if (!isFiltering(filter)) return { shown: list, hidden: 0 };
  const shown = list.filter((s) => s && matchesContextFilter(s.context_tags, filter));
  return { shown, hidden: list.length - shown.length };
}
