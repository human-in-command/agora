/*
 * Odea v2 — the user's interface, one-to-one-thread-pure.js:
 * the 1-1 thread between liaisons: opened when an announcement is taken, hidden from the
 * rest of the team (`team_visibility: participants`), visible to both owners (rule 12). Also
 * the pure logic of the open thread (chronological order, scrolling, initials).
 *
 * Pure logic, no imports (neither DOM nor network): unit tests in
 * tests/front/fil-1a1.test.mjs. Rendering lives in thread.js and thread-list.js.
 */

// @ts-check

import { tn, tp } from './i18n-pure.js';
import { initials } from './formats-pure.js';
export { initials };

/**
 * @typedef {object} ThreadSummary
 * @property {string|number} [id]
 * @property {string} [kind]
 * @property {string} [scope]
 * @property {string} [team_visibility]
 * @property {string|number} [refers_to]
 * @property {string[]} [visible_to]
 * @property {boolean} [sous]
 * @property {{name?: string}|null} [team]
 *
 * @typedef {object} ThreadGuest
 * @property {string} [state]
 * @property {string} [name]
 * @property {string} [history]
 *
 * @typedef {object} GuestsHeader
 * @property {string} texte
 * @property {string} title
 * @property {number} entres
 */

/**
 * A team thread hidden from the rest of the team?
 * @param {ThreadSummary|null|undefined} t
 * @returns {boolean}
 */
export function isHidden(t) {
  return !!t && t.scope === 'team' && t.team_visibility === 'participants';
}

/**
 * The list, each 1-1 thread placed right after the thread of its announcement (`refers_to`)
 * and marked `sous`; a 1-1 whose announcement is not in the list stays in place. Copies: the
 * received objects do not move.
 * @param {ThreadSummary[]} items
 * @returns {ThreadSummary[]}
 */
export function fileUnderAnnouncement(items) {
  const ids = new Set(items.map((t) => t.id));
  /** @type {Map<string|number, ThreadSummary[]>} */
  const children = new Map();
  for (const t of items) {
    if (isHidden(t) && t.refers_to != null && t.refers_to !== t.id && ids.has(t.refers_to)) {
      if (!children.has(t.refers_to)) children.set(t.refers_to, []);
      children.get(t.refers_to).push({ ...t, sous: true });
    }
  }
  const filedOnes = new Set([...children.values()].flat().map((t) => t.id));
  const out = [];
  for (const t of items) {
    if (filedOnes.has(t.id)) continue;
    out.push(t);
    out.push(...(children.get(t.id) || []));
  }
  return out;
}

/**
 * "Visible de : Essai, l'utilisateur" for a hidden thread; null otherwise.
 * @param {ThreadSummary|null|undefined} t
 * @returns {string|null}
 */
export function visibilityLine(t) {
  if (!isHidden(t)) return null;
  const who = t.visible_to || [];
  return tp('f1a1.visible_to', { qui: who.length ? who.join(', ') : tp('f1a1.nobody') });
}

/**
 * The label of the action: "Ouvrir à <équipe>".
 * @param {ThreadSummary|null|undefined} t
 * @returns {string}
 */
export function openLabel(t) {
  const name = t.team && t.team.name;
  return name ? tp('f1a1.open_to_named', { nom: name }) : tp('f1a1.open_to_team');
}

// -- the open thread, message first
// -------------------------------------------------------------

/**
 * Pages read from newest to oldest (each from oldest to newest), put back into a single
 * chronological thread.
 * @param {Array<{items?: Array<object>}|null>} pages
 * @returns {object[]}
 */
export function chronological(pages) {
  return pages.slice().reverse().flatMap((p) => (p && p.items) || []);
}

/**
 * Is the thread window at the bottom (within `marge` px)? An arriving message only scrolls
 * for whoever was already reading the end.
 * @param {number} top
 * @param {number} visible
 * @param {number} total
 * @param {number} [margin]
 * @returns {boolean}
 */
export function atBottom(top, visible, total, margin = 80) {
  return total - (top + visible) <= margin;
}

/**
 * The position to take up again after adding older messages above: what was being read stays
 * in sight.
 * @param {number} top
 * @param {number} totalBefore
 * @param {number} totalAfter
 * @returns {number}
 */
export function topAfterAppend(top, totalBefore, totalAfter) {
  return top + Math.max(0, totalAfter - totalBefore);
}

/**
 * The initials of a name, for an author's badge: two letters at most, of its first two words
 * ("Expert UX UI Odea" → "EU"), or the first two of a single word ("nexus" → "NE").
 */
/**
 * "2 nouveaux messages": the marker of what arrived while reading higher up.
 * @param {number|string} n
 * @returns {string}
 */
export function newOnesLabel(n) {
  const k = Number(n) || 0;
  return tn('f1a1.new_msgs', k);
}

/**
 * The guests by code of the thread, in the header: "1 invité", "2 invités" (entered), "+ 1
 * code en attente"; null without a guest. `title`: their names and what they read.
 * @param {Array<ThreadGuest|null>|null|undefined} guests
 * @returns {GuestsHeader|null}
 */
export function guestsLabel(guests) {
  const l = Array.isArray(guests) ? guests : [];
  const entered = l.filter((i) => i && i.state === 'active');
  const pending = l.filter((i) => i && i.state === 'to_activate');
  if (!entered.length && !pending.length) return null;
  const shares = [];
  if (entered.length) shares.push(tn('ppl.guests', entered.length));
  if (pending.length) shares.push(tn('ppl.codes', pending.length));
  const visible = [...entered, ...pending];
  const titleText = visible.map((i) => `${i.name} — ${tp(i.state === 'active' ? 'ppl.guest_in' : 'presence.code_unused')}, `
    + tp(i.history === 'all' || i.history === 'tout' ? 'ppl.guest_all' : 'ppl.guest_since')).join('\n');
  return { texte: shares.join(' · '), title: titleText, entres: entered.length };
}

/**
 * "1 participant", "3 participants": the link in the thread header.
 * @param {number|string} n
 * @returns {string}
 */
export function whoLabel(n) {
  const k = Number(n) || 0;
  return tn('f1a1.participants', k);
}

/**
 * Separates real business decisions (`kind === 'decision'`) from the thread life-cycle
 * events (`close`, `reopen`, `rename`, `mandate`) that belong to the log in
 * "Détails & historique".
 * @param {Array<ThreadSummary|null>|null|undefined} items
 * @returns {{decisions: ThreadSummary[], historique: ThreadSummary[]}}
 */
export function splitThreadDecisions(items) {
  const decisions = [];
  const historyList = [];
  for (const d of items || []) {
    if (!d) continue;
    if (d.kind === 'decision') decisions.push(d);
    else historyList.push(d);
  }
  return { decisions, historique: historyList };
}
