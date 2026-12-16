// Presence of a human teammate (online / recent / offline) and their links to shared
// threads, in words and numbers. Without DOM.

// @ts-check

/**
 * The presence of a human teammate, as served.
 * @typedef {object} HumanPresence
 * @property {string} [state]
 * @property {boolean} [online]
 * @property {number} [since_s]
 * @property {string} [last_seen_at]
 */

/**
 * The sober presence line: the state word and its text.
 * @typedef {object} HumanPresenceLine
 * @property {string} etat
 * @property {string} texte
 */

/**
 * One overview thread with its human participants, for `humanThreadIdsByUser`.
 * @typedef {object} OverviewThread
 * @property {number} [id]
 * @property {Array.<{user_id?: number|string}>} [human_participants]
 */

/**
 * Options of the last-message line: show the "no message" wording when there is none.
 * @typedef {object} LastMessageOptions
 * @property {boolean} [includeEmpty]
 */

import { tp } from './i18n-pure.js';

/** @param {number|string|null|undefined} s @returns {string} */
const compactDuration = (s) => {
  const sec = Math.max(0, Number(s) || 0);
  const m = Math.floor(sec / 60);
  if (m < 1) return tp('presence.moins_min');
  if (m < 60) return `${m} min`;
  const h = Math.floor(m / 60);
  if (h < 24) return `${h} h`;
  return tp('hp.days', { n: Math.floor(h / 24) });
};

/** {etat, texte}: the sober presence line of a human teammate; null without presence data. */
/** @param {HumanPresence|null|undefined} presence @returns {HumanPresenceLine|null} */
export function humanPresenceLine(presence) {
  if (!presence || !presence.state) return null;
  if (presence.state === 'online') return { etat: 'online', texte: tp('hp.online') };
  if (presence.state === 'recent') {
    return { etat: 'recent', texte: tp('hp.recent', { duree: compactDuration(presence.since_s) }) };
  }
  return { etat: 'offline', texte: presence.last_seen_at ? tp('hp.offline') : tp('hp.never') };
}

/**
 * Formats a teammate's latest message age ("Last message 12 min ago" / "No message yet").
 * Returns null when no message exists and `includeEmpty` is false.
 */
/** @param {string|null|undefined} lastMessageAt @param {number|null|undefined} lastMessageSinceS @param {LastMessageOptions} [opts] @returns {string|null} */
export function humanLastMessageText(lastMessageAt, lastMessageSinceS, { includeEmpty = false } = {}) {
  let sinceS = null;
  if (lastMessageSinceS != null && Number.isFinite(Number(lastMessageSinceS))) {
    sinceS = Number(lastMessageSinceS);
  } else if (lastMessageAt) {
    const ms = Date.parse(lastMessageAt);
    if (Number.isFinite(ms)) sinceS = Math.max(0, (Date.now() - ms) / 1000);
  }
  if (sinceS != null) return tp('hp.last_msg', { duree: compactDuration(sinceS) });
  return includeEmpty ? tp('hp.no_msg') : null;
}

/**
 * Combined sober status line for a human teammate: presence + last message
 * (e.g. "Online · Last message 12 min ago").
 */
/** @param {HumanPresence|null|undefined} presence @param {string|null|undefined} lastMessageAt @param {number|null|undefined} lastMessageSinceS @param {LastMessageOptions} [opts] @returns {HumanPresenceLine|null} */
export function humanDetailLine(presence, lastMessageAt, lastMessageSinceS, { includeEmpty = false } = {}) {
  const pres = humanPresenceLine(presence);
  const msg = humanLastMessageText(lastMessageAt, lastMessageSinceS, { includeEmpty });
  const texte = [pres && pres.texte, msg].filter(Boolean).join(' · ');
  if (!texte) return null;
  return { etat: (pres && pres.etat) || 'offline', texte };
}

/** True when the presence says the human is online right now. */
/** @param {HumanPresence|null|undefined} presence @returns {boolean} */
export function isHumanOnline(presence) {
  return Boolean(presence && (presence.online === true || presence.state === 'online'));
}

/** Gentle pulse of the gold halo of an online teammate; 0 when not online. */
/** @param {HumanPresence|null|undefined} presence @param {number} [t] @returns {number} */
export function presenceHaloOpacity(presence, t = 0) {
  if (!isHumanOnline(presence)) return 0;
  return 0.16 + 0.06 * Math.sin((Number(t) || 0) * 1.6);
}

/**
 * Map user id -> Set of thread ids the user joined or wrote in, from the overview threads'
 * `human_participants`. Works without any agent or machine of that user.
 */
/** @param {OverviewThread[]|null|undefined} threads @returns {Map<number|string, Set<number>>} */
export function humanThreadIdsByUser(threads) {
  const out = new Map();
  for (const t of threads || []) {
    if (!t || t.id == null) continue;
    for (const p of t.human_participants || []) {
      if (!p || p.user_id == null) continue;
      if (!out.has(p.user_id)) out.set(p.user_id, new Set());
      out.get(p.user_id).add(t.id);
    }
  }
  return out;
}
