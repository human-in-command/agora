/*
 * Odea v2 — the user's interface, reactions-pure.js:
 * emoji reactions on a message. The palette, the "who reacted" text, the gesture of a click
 * on a pill, what can receive a reaction, the path of the action and the pills to redraw at
 * the thread heartbeat.
 *
 * The server returns, per message, its pills: `{emoji, libelle, count, mine, who: [{nom,
 * moi}]}` (domain/reactions.py), in palette order.
 *
 * Pure logic, no imports (neither DOM nor network): unit tests in
 * tests/front/reactions-680.test.mjs. Rendering: reactions.js.
 */

// @ts-check

import { tp } from './i18n-pure.js';
import {
  SET, LABELS, QUICK_SET, CATEGORIES_EMOJIS, ALL_LABELS, LABEL_KEYS, CATEGORY_KEYS,
} from './reactions-catalog-pure.js';

export { SET, LABELS, QUICK_SET, CATEGORIES_EMOJIS, ALL_LABELS };

/**
 * Type contracts for emoji reactions.
 */
/**
 * @typedef {object} ReactionPill
 * @property {string} emoji
 * @property {string} [libelle]
 * @property {string} [label]
 * @property {number} count
 * @property {boolean} mine
 * @property {Array<{name: string, me?: boolean}>} who
 *
 * @typedef {object} ReactableMessage
 * @property {boolean} [_local]
 * @property {(string|number|null)} [thread_id]
 * @property {unknown} [author]
 * @property {string} [kind]
 * @property {boolean} [deleted]
 * @property {boolean} [hidden]
 *
 * @typedef {object} FilteredEmojiCategory
 * @property {string} id
 * @property {string} titre
 * @property {Array<[string, string, string]>} items
 *
 * @typedef {object} PaletteRect
 * @property {number} top
 * @property {number} bottom
 * @property {number} left
 * @property {number} right
 *
 * @typedef {object} PaletteSize
 * @property {number} width
 * @property {number} height
 */

/** Label of an emoji in the active language.
 * @param {string} emoji
 * @param {string | null | undefined} fallbackFold
 * @returns {string}
 */
export function emojiLabel(emoji, fallbackFold) {
  if (fallbackFold && LABEL_KEYS[fallbackFold]) return tp(LABEL_KEYS[fallbackFold]);
  const fr = ALL_LABELS[emoji];
  if (fr && LABEL_KEYS[fr]) return tp(LABEL_KEYS[fr]);
  return fallbackFold || fr || emoji;
}


/**
 * Checks on the client side that a string is a single Unicode emoji (to also allow pasting
 * or typing any emoji of the system keyboard in the picker's search bar).
 */
export function isSingleEmojiClient(s) {
  if (typeof s !== 'string') return false;
  const t = s.trim();
  if (!t || t.length > 16) return false;
  if (typeof Intl !== 'undefined' && Intl.Segmenter) {
    const segs = [...new Intl.Segmenter('fr', { granularity: 'grapheme' }).segment(t)];
    if (segs.length !== 1) return false;
  }
  return /\p{Extended_Pictographic}/u.test(t);
}

/** @param {string | null | undefined} s
 * @returns {string}
 */
function normalizeEmojiSearch(s) {
  return String(s || '')
    .normalize('NFKD')
    .replace(/[\u0300-\u036f]/g, '')
    .toLowerCase()
    .trim();
}

/**
 * Filters emoji categories by French keyword (or returns all categories if the query is
 * empty). If the user pastes or types any Unicode emoji directly (even outside the
 * catalogue), it is offered first so that one can react with 100% of Unicode! Pure.
 * @param {string | null | undefined} query
 * @returns {FilteredEmojiCategory[]}
 */
export function filterEmojis(query) {
  const raw = String(query || '').trim();
  const translateCategory = (cat, items) => ({
    id: cat.id,
    titre: CATEGORY_KEYS[cat.id] ? tp(CATEGORY_KEYS[cat.id]) : cat.titre,
    items: items.map(([e, lib, keys]) => [e, emojiLabel(e, lib), keys]),
  });
  if (!raw) return CATEGORIES_EMOJIS.map((c) => translateCategory(c, c.items));
  const q = normalizeEmojiSearch(raw);
  const words = q.split(/\s+/).filter(Boolean);
  const out = [];
  for (const cat of CATEGORIES_EMOJIS) {
    const items = cat.items.filter(([e, lib, keys]) => {
      const tr = emojiLabel(e, lib);
      const hay = normalizeEmojiSearch(`${e} ${lib} ${tr} ${keys || ''}`);
      return words.every((m) => hay.includes(m));
    });
    if (items.length) out.push(translateCategory(cat, items));
  }
  const already = out.some((c) => c.items.some(([e]) => e === raw));
  if (!already && isSingleEmojiClient(raw)) {
    out.unshift({
      id: 'direct',
      titre: tp('rx.cat_direct'),
      items: [[raw, emojiLabel(raw, raw), '']],
    });
  }
  return out;
}

/**
 * Inserts `ajout` into `texte` at the selection `[debut, fin]` and returns `{ valeur,
 * curseur }`. Pure.
 * @param {string} text
 * @param {number} start
 * @param {number} end
 * @param {string} addition
 * @returns {{valeur: string; curseur: number}}
 */
export function insertAtCursor(text, start, end, addition) {
  const s = String(text || '');
  const a = String(addition || '');
  const d = Number.isFinite(start) ? Math.max(0, Math.min(s.length, start)) : s.length;
  const f = Number.isFinite(end) ? Math.max(d, Math.min(s.length, end)) : d;
  const value = s.slice(0, d) + a + s.slice(f);
  return { valeur: value, curseur: d + a.length };
}

/** Who reacted, readable: "You" for oneself, in order of setting. */
export function whoText(p) {
  const names = ((p && p.who) || []).map((w, i) => (w.me ? tp(i ? 'rx.you_low' : 'rx.you_cap') : w.name));
  if (names.length < 2) return names[0] || '';
  return `${names.slice(0, -1).join(', ')} ${tp('rx.and')} ${names[names.length - 1]}`;
}

/** The tooltip of a pill: who, the label, what a click does. */
export function bubble(p) {
  return { qui: whoText(p), libelle: emojiLabel(p.emoji, p.label),
    aide: tp(p.mine ? 'rx.click_remove' : 'rx.click_add') };
}

/** The accessible name of a pill (screen reader, `aria-label`). */
export function tagLabel(p) {
  const b = bubble(p);
  return `${b.libelle}, ${p.count} : ${b.qui}. ${b.aide}`;
}

/** A click on `emoji`: "remove" if one set it, else "set". */
export function action(pills, emoji) {
  const p = (pills || []).find((x) => x.emoji === emoji);
  return p && p.mine ? 'retirer' : 'poser';
}

/** The emojis one set oneself (marked in the palette). */
export function setOnes(pills) {
  return (pills || []).filter((p) => p.mine).map((p) => p.emoji);
}

/**
 * A message that receives a reaction: from an author (not an Odea line nor a local-first
 * send not yet persisted), of a known thread, neither erased nor hidden.
 */
export function canReact(m) {
  return !!(m && !m._local && m.thread_id != null && m.author && m.kind !== 'system'
    && !m.deleted && !m.hidden);
}

/** The route of the action: PUT sets, DELETE removes. */
export function reactionPath(tid, mid, emoji) {
  return `/api/v3/ui/threads/${tid}/messages/${mid}/reactions/${encodeURIComponent(emoji)}`;
}

/** The fingerprint of a message's pills: what, if it changes, is redrawn. */
export function fingerprint(pills) {
  return (pills || []).map((p) => `${p.emoji}${p.count}${p.mine ? '*' : ''}:${
    (p.who || []).map((w) => w.name).join(',')}`).join('|');
}

/**
 * At the thread heartbeat: `affiches` (id -> signature of the messages on screen), `carte`
 * (id -> pills, the whole thread, returned by the server). Returns the ids, increasing,
 * whose pills change (absent from the map: empty).
 * @param {Map<number, string>} displayed
 * @param {Record<number, ReactionPill[] | undefined> | null | undefined} card
 * @returns {number[]}
 */
export function toRedraw(displayed, card) {
  const out = [];
  for (const [id, sig] of displayed) {
    if (fingerprint((card || {})[id]) !== sig) out.push(id);
  }
  return out.sort((a, b) => a - b);
}

/**
 * Computes fixed viewport coordinates (`top`, `left`, `placement`) for the emoji
 * reaction palette popover anchored to a trigger button. Places the popover below
 * the trigger when space permits, flips it above when near the bottom viewport
 * edge, and clamps both axes inside the viewport with `padding`. Pure.
 * @param {PaletteRect} anchorRect
 * @param {PaletteSize} paletteSize
 * @param {PaletteSize} viewport
 * @param {{gap?: number; padding?: number; align?: string}} [opts]
 * @returns {{top: number; left: number; placement: string}}
 */
export function computePalettePosition(
  anchorRect,
  paletteSize,
  viewport,
  { gap = 6, padding = 8, align = 'right' } = {},
) {
  const width = Math.max(0, Number(paletteSize && paletteSize.width) || 0);
  const height = Math.max(0, Number(paletteSize && paletteSize.height) || 0);
  const vw = Math.max(0, Number(viewport && viewport.width) || 0);
  const vh = Math.max(0, Number(viewport && viewport.height) || 0);
  const aTop = Number(anchorRect && anchorRect.top) || 0;
  const aBottom = Number(anchorRect && anchorRect.bottom) || 0;
  const aLeft = Number(anchorRect && anchorRect.left) || 0;
  const aRight = Number(anchorRect && anchorRect.right) || 0;

  const preferredLeft = align === 'left' ? aLeft : aRight - width;
  const maxLeft = Math.max(padding, vw - width - padding);
  const left = Math.max(padding, Math.min(preferredLeft, maxLeft));

  const belowTop = aBottom + gap;
  const aboveTop = aTop - gap - height;
  const spaceBelow = vh - padding - belowTop;
  const spaceAbove = (aTop - gap) - padding;
  const maxTop = Math.max(padding, vh - height - padding);

  let top;
  let placement;
  if (belowTop + height <= vh - padding) {
    top = Math.max(padding, belowTop);
    placement = 'below';
  } else if (aboveTop >= padding || spaceAbove > spaceBelow) {
    top = Math.max(padding, Math.min(aboveTop, maxTop));
    placement = 'above';
  } else {
    top = Math.max(padding, Math.min(belowTop, maxTop));
    placement = 'below';
  }

  return { top, left, placement };
}
