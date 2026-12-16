/*
 * Odea v2 — the user's interface, shortcuts-pure.js: the shortcut row above the writing
 * area of a thread: the user's presets, "+". Pure logic (neither DOM nor network), tested
 * by node tests/front/raccourcis.test.mjs. Drawing and sending live in thread.js and
 * presets-ui.js.
 */

// @ts-check

/**
 * @typedef {object} ShortcutPreset
 * @property {string|number} [id]
 * @property {string} [title]
 * @property {string} [content]
 * @property {string} [place]
 *
 * @typedef {object} ShortcutRow
 * @property {string} type
 * @property {string|number} [id]
 * @property {string} libelle
 * @property {string} [contenu]
 *
 * @typedef {object} PresetBus
 * @property {(f: (items: ShortcutPreset[]) => void) => (() => void)} abonner
 * @property {(items: ShortcutPreset[]) => void} emettre
 *
 * @typedef {object} ShortcutMessageAuthor
 * @property {string} [agent_type]
 * @property {string} [name]
 * @property {string} [handle]
 *
 * @typedef {object} LocalMessageInput
 * @property {string|number} [localKey]
 * @property {string|number} [threadId]
 * @property {string} [content]
 * @property {ShortcutMessageAuthor} [author]
 * @property {number|string|null} [replyTo]
 * @property {string} [nowIso]
 *
 * @typedef {object} LocalMessage
 * @property {string} id
 * @property {boolean} _local
 * @property {string} _etatLocal
 * @property {string|number} thread_id
 * @property {string} kind
 * @property {string} content
 * @property {ShortcutMessageAuthor} author
 * @property {string} created_at
 * @property {number|string|null} reply_to
 *
 * @typedef {object} PollPageMessage
 * @property {number} id
 *
 * @typedef {object} PollClassification
 * @property {PollPageMessage[]} aAjouter
 * @property {PollPageMessage[]} aMettreAJour
 * @property {number} apres
 */

export const PROGRESS_CHECK = 'Où ça en est ?';

/** Where a preset has its button. Without a known setting: the thread. */
export const PLACES = ['thread', 'for_you', 'both'];
/** @param {ShortcutPreset|null|undefined} p @returns {string} */
export function placeOf(p) { return p && PLACES.includes(p.place) ? p.place : 'thread'; }

/**
 * The presets that have a button at this place (`'thread'` or `'for_you'`), in the order
 * received; title trimmed, those without a title or content are ignored.
 * @param {unknown} presets
 * @param {string} ou
 * @returns {ShortcutRow[]}
 */
export function placePresets(presets, ou) {
  const buttons = [];
  for (const p of Array.isArray(presets) ? presets : []) {
    if (!p || typeof p !== 'object' || ![ou, 'both'].includes(placeOf(p))) continue;
    const label = String(p.title == null ? '' : p.title).trim();
    const content = String(p.content == null ? '' : p.content);
    if (!label || !content.trim()) continue;
    buttons.push({ type: 'preset', id: p.id, libelle: label, contenu: content });
  }
  return buttons;
}

/**
 * The shortcuts of the thread, in display order: the presets set on the thread or both
 * (`placePresets`), then "+". A user with no presets sees zero shortcuts until they create
 * their own. A sending shortcut carries `contenu`, what leaves.
 * @param {unknown} presets
 * @returns {ShortcutRow[]}
 */
export function shortcutRow(presets) {
  const row = [...placePresets(presets, 'thread')];
  row.push({ type: 'plus', libelle: '+' });
  return row;
}

/**
 * Fingerprint of a row: redraw it only if it changed.
 * @param {ShortcutRow[]} row
 * @returns {string}
 */
export function rowSignature(row) {
  return JSON.stringify(row.map((r) => [r.type, r.id == null ? null : r.id, r.libelle, r.contenu || '']));
}

/** A shortcut leaves without touching the writing area: the draft stays.
 * @returns {boolean}
 */
export function clearDraftAfter() { return false; }

/**
 * The "To" of the shortcut: that of the composer (empty: all participants).
 * @param {string|null|undefined} value
 * @returns {string}
 */
export function shortcutFor(value) { return value || ''; }

/**
 * Presets change (creation, editing, deletion): all places showing them update without
 * reload. A failing subscriber does not block the others.
 * @returns {PresetBus}
 */
export function presetBus() {
  /** @type {Set<(items: ShortcutPreset[]) => void>} */
  const subscribers = new Set();
  return {
    abonner(f) { subscribers.add(f); return () => { subscribers.delete(f); }; },
    emettre(items) {
      for (const f of [...subscribers]) { try { f(items); } catch (e) { /* one subscriber does not block the others */ } }
    },
  };
}

// -- local-first sending of messages in a thread -----------------------------------------

/**
 * Builds the optimistic message object displayed in `0 ms` as soon as Send is clicked,
 * before even the network response of `POST /api/v3/ui/message`. Pure.
 * @param {LocalMessageInput} [input]
 * @returns {LocalMessage}
 */
export function createLocalMessage({
  localKey: localKeyName,
  threadId,
  content,
  author,
  replyTo = null,
  nowIso = '',
} = {}) {
  return {
    id: String(localKeyName || 'local-0'),
    _local: true,
    _etatLocal: 'envoi',
    thread_id: threadId,
    kind: 'message',
    content: String(content || ''),
    author: author || { agent_type: 'human', name: 'Moi', handle: 'moi@agora' },
    created_at: nowIso || new Date().toISOString(),
    reply_to: replyTo != null ? replyTo : null,
  };
}

/**
 * Plans the integration without duplicates of a page `pageItems` coming from the `suivreFil`
 * poll against messages already displayed in the DOM (`idsDejaAffiches`). Returns `{
 * aAjouter, aMettreAJour, apres }`:
 *  - a message already on screen (e.g. reconciled local-first just after the `POST`) goes
 *    into `aMettreAJour` and is **never** added twice nor counted as news;
 *  - a real new message goes into `aAjouter`;
 *  - `apres` advances to the highest server `id` received in the page. Pure.
 * @param {{pageItems?: PollPageMessage[], apres?: number, idsDejaAffiches?: Set<number>|number[]}} [input]
 * @returns {PollClassification}
 */
export function classifyPollMessages({
  pageItems = [],
  apres: after = 0,
  idsDejaAffiches: alreadyShownIds = new Set(),
} = {}) {
  const knownList = alreadyShownIds instanceof Set ? alreadyShownIds : new Set(alreadyShownIds || []);
  const toAdd = [];
  const toUpdate = [];
  let cursor = Number(after || 0);
  for (const m of pageItems || []) {
    if (!m || typeof m.id !== 'number') continue;
    if (m.id > cursor) cursor = m.id;
    if (knownList.has(m.id)) {
      toUpdate.push(m);
    } else if (m.id > (after || 0)) {
      toAdd.push(m);
      knownList.add(m.id);
    }
  }
  return { aAjouter: toAdd, aMettreAJour: toUpdate, apres: cursor };
}
