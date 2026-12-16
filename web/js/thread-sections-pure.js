/*
 * Odea v2 — the user's interface, thread-sections-pure.js:
 * arranging threads into sections (the user reported that the list did not show the main
 * threads they had to manage). The thread column (thread-list.js) and the list of "For You"
 * (for-you.js) classify with the same function. The thread marks (Pinned, Waiting with a
 * note, Background), one per thread and per user, file the thread in their section.
 *
 * Pure logic, no imports (neither DOM nor network): unit tests in
 * tests/front/fils-sections.test.mjs.
 */

// @ts-check

import { tp } from './i18n-pure.js';

/**
 * @typedef {object} SectionThread
 * @property {string} [state]
 * @property {string} [scope]
 * @property {string} [last_activity_at]
 * @property {number} [last_message_id]
 * @property {(number|null)} [last_visible_message_id]
 * @property {boolean} [last_message_silent]
 * @property {string} [last_message_author]
 * @property {boolean} [pinned]
 * @property {({kind?: string}|null)} [mark]
 *
 * @typedef {object} ThreadSection
 * @property {string} cle
 * @property {string} titre
 * @property {boolean} replieParDefaut
 *
 * @typedef {object} ThreadMark
 * @property {string} kind
 * @property {string} geste
 * @property {string} section
 * @property {string} aide
 *
 * @typedef {object} BrandItem
 * @property {string} kind
 * @property {string} geste
 * @property {string} section
 * @property {string} aide
 * @property {boolean} coche
 *
 * @typedef {object} ClassifiedSection
 * @property {string} cle
 * @property {string} titre
 * @property {boolean} replieParDefaut
 * @property {Array<{id?: (string|number), key?: string}>} [items]
 * @property {number} [nonLus]
 *
 * @typedef {object} ClassifyOptions
 * @property {number} maintenantMs
 * @property {((t: SectionThread) => boolean)} participe
 * @property {((t: SectionThread) => boolean)} [nonLu]
 */

/** Beyond this, an open thread without activity is "quiet" (strict bound). */
export const QUIET_MS = 24 * 3600 * 1000;

/**
 * The sections, in their display order. A section folded by default stays so until the user
 * unfolds it (`isFolded`).
 */
export const SECTIONS = [
  { cle: 'epingles', get titre() { return tp('sec.pinned'); }, replieParDefaut: false },
  { cle: 'miens', get titre() { return tp('sec.mine'); }, replieParDefaut: false },
  // A thread of my team where I am not yet: open and visible, with "join", never folded
  // under "Between agents".
  { cle: 'equipe', get titre() { return tp('sec.team_join'); }, replieParDefaut: false },
  { cle: 'attente', get titre() { return tp('sec.waiting'); }, replieParDefaut: true },
  { cle: 'fond', get titre() { return tp('sec.background'); }, replieParDefaut: true },
  { cle: 'calmes', get titre() { return tp('sec.quiet'); }, replieParDefaut: true },
  { cle: 'clos', get titre() { return tp('sec.closed'); }, replieParDefaut: false },
  // Last of the list, calm or not: a quiet thread between agents stays here.
  { cle: 'agents', get titre() { return tp('sec.agents'); }, replieParDefaut: true },
];

// The thread list serves the mark as stored (kinds `epingle`, `attente`, `fond`, date
// `depuis`), "For You" in the contract words (`pin`, `waiting`, `background`, `since`).
/** @type {Record<string, string>} */
const WIRE_KINDS = { pin: 'epingle', waiting: 'attente', background: 'fond' };

/**
 * An open thread without activity for more than 24 h? A missing or unreadable date does not
 * make a thread quiet.
 */
export function isQuiet(t, nowMs) {
  if (!t || t.state !== 'open') return false;
  const ms = Date.parse(t.last_activity_at || '');
  return Number.isFinite(ms) && nowMs - ms > QUIET_MS;
}

/** Unread: the last message of the thread is beyond the last seen. */
export function isUnread(lastId, seenUpTo) {
  return !!lastId && lastId > (seenUpTo || 0);
}

/**
 * "new". `last_visible_message_id` is compared to the seen one when the thread carries it
 * (even null: nothing visible). Otherwise the last message, as before. The last visible
 * message of the human `moi` (handle) is not news, only when we know it: the author is
 * carried, and the last line is not silent (otherwise the author does not describe the
 * visible message). A missing field keeps the previous comparison.
 */
export function isNew(thread, seen, moi) {
  if (!thread || typeof thread !== 'object') return isUnread(thread, seen);
  if (!Object.prototype.hasOwnProperty.call(thread, 'last_visible_message_id')) {
    return isUnread(thread.last_message_id, seen);
  }
  if (moi && !thread.last_message_silent && thread.last_message_author && thread.last_message_author === moi) return false;
  return isUnread(thread.last_visible_message_id, seen);
}

/**
 * Writing in a thread counts as reading up to that message: the seen marker advances, never
 * backwards. A missing or unreadable id changes nothing.
 */
export function seenAfterReading(seen, messageId) {
  const id = Number(messageId);
  const before = Number(seen) || 0;
  if (!Number.isFinite(id) || id <= 0) return before;
  return id > before ? id : before;
}

/**
 * The marks of a thread, in the order of the pushpin menu. `section`: the key of SECTIONS
 * where the mark files the thread.
 */
export const MARKS = [
  { kind: 'epingle', get geste() { return tp('sec.mark_pin'); }, section: 'epingles',
    get aide() { return tp('sec.mark_pin_help'); } },
  { kind: 'attente', get geste() { return tp('sec.mark_wait'); }, section: 'attente',
    get aide() { return tp('sec.mark_wait_help'); } },
  { kind: 'fond', get geste() { return tp('sec.mark_bg'); }, section: 'fond',
    get aide() { return tp('sec.mark_bg_help'); } },
];

/** The note of a waiting mark: 120 characters at most (server bound). */
export const NOTE_MAX = 120;

/**
 * The mark of a thread (`epingle`, `attente`, `fond`) or null. The mark of the view wins;
 * without it, the boolean `pinned` means "Pinned". An unknown type does not mark.
 */
export function brandOf(t) {
  const mark = t && t.mark;
  const k = mark && (WIRE_KINDS[mark.kind] || mark.kind);
  if (k) return MARKS.some((m) => m.kind === k) ? k : null;
  return t && t.pinned ? 'epingle' : null;
}

/**
 * The entries of the pushpin menu: the three marks, the set one checked. Clicking it removes
 * it (a toggle; no separate removal entry, since the user wanted to click again, not another
 * option).
 */
export function brandItems(currentOne) {
  return MARKS.map((m) => (m.kind === currentOne
    ? { ...m, coche: true, aide: tp('sec.mark_remove') }
    : { ...m, coche: false }));
}

/**
 * The action of a click on a menu entry: the checked entry removes the mark (toggling a
 * checked menuitemradio is intended: the natural reflex, what is set is removed by touching
 * it), another sets its own (`null` removes; "Waiting…" first opens the note field,
 * interface side).
 */
export function clickGesture(it) {
  return it.coche ? null : it.kind;
}

/**
 * Since when the mark has been set, in full days: "depuis aujourd’hui", "depuis 3 j".
 * Nothing if the date is missing or unreadable.
 */
export function sinceDays(since, nowMs) {
  // The server returns microseconds: some browsers only read 3 digits.
  const ms = Date.parse(String(since || '').replace(/(\.\d{3})\d+/, '$1'));
  if (!Number.isFinite(ms)) return '';
  const j = Math.floor((nowMs - ms) / (24 * 3600 * 1000));
  return j >= 1 ? tp('sec.since_days', { n: j }) : tp('sec.since_today');
}

/**
 * The section of a thread: marked first, in the section of its mark (whatever its state or
 * freshness: never Quiet nor Between agents), then closed, between agents (quiet or not), quiet, own,
 * team to join.
 */
function sectionOf(t, nowMs, takesPart) {
  const k = brandOf(t);
  if (k) return MARKS.find((m) => m.kind === k).section;
  if (t.state !== 'open') return 'clos';
  const mine = takesPart(t);
  const betweenAgents = !mine && t.scope !== 'team';
  if (betweenAgents) return 'agents';
  if (isQuiet(t, nowMs)) return 'calmes';
  if (mine) return 'miens';
  return 'equipe';
}

/**
 * The non-empty sections, in the order of SECTIONS; each section keeps the order received
 * and counts its threads with unread messages (`nonLus`). `participe(t)`: is the user in the
 * thread; `nonLu(t)`: does the thread have unread messages (none by default). Nothing is
 * modified.
 * @param {SectionThread[]} items
 * @param {ClassifyOptions} options
 * @returns {ClassifiedSection[]}
 */
export function classifyThreads(items, { maintenantMs: nowMs, participe: takesPart, nonLu: unread = () => false }) {
  const par = new Map(SECTIONS.map((s) => [s.cle, []]));
  for (const t of items) par.get(sectionOf(t, nowMs, takesPart)).push(t);
  return SECTIONS.filter((s) => par.get(s.cle).length).map((s) => ({
    ...s, items: par.get(s.cle), nonLus: par.get(s.cle).filter((t) => unread(t)).length,
  }));
}

/**
 * Folded? The saved preference (`prefs[cle]`, boolean) wins, otherwise the section default.
 */
export function isFolded(section, preferences) {
  const v = preferences && preferences[section.cle];
  return typeof v === 'boolean' ? v : section.replieParDefaut;
}
