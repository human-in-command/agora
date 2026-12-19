// @ts-check
/*
 * Odea v2 — the user's interface, message-length-pure.js:
 * the one cap of a human message and the pure rules around it.
 *
 * The server is the judge: `shared/apiv3/bounds.go` (`MessageMaxLen`, 32,000) is the single
 * server definition, enforced by `domain.ValidateMessageContent` after `TrimSpace`, counting
 * UTF-8 runes. The front end cannot import Go, and no API response carries the bound today,
 * so this module is its single front-end definition. A refusal reads the bound back from the
 * server (`messageLimitFromError`) when the server reports one, so a server-side change is
 * picked up without a new copy.
 *
 * Counting: the server counts runes after trimming; `Array.from` counts code points, so an
 * emoji is one character on both sides (a UTF-16 `.length` would count it twice).
 */

import { formatInteger } from './formats-pure.js';
import { tp } from './i18n-pure.js';

/** The cap of a human message: `apiv3.MessageMaxLen` (`shared/apiv3/bounds.go`). */
export const MESSAGE_MAX = 32000;

const UPPER_BOUND = /(?:between\s+1\s+and\s+|at most\s+|more than\s+|over\s+)(\d[\d ]*)\s+characters?/i;

/**
 * The number of characters the server counts: the trimmed content in code points. Leading
 * and trailing blanks are not counted, the server trims before its bound.
 * @param {string|null|undefined} value
 * @returns {number}
 */
export function messageLength(value) {
  return Array.from(String(value ?? '').trim()).length;
}

/**
 * Whether `value` is over the cap, with the localized refusal naming both numbers. `key`
 * picks the catalogue entry (`saisie.too_long` in the composer, `pt.msg_too_long` in a
 * question reply).
 * @param {string|null|undefined} value
 * @param {number} [max]
 * @param {string} [key]
 * @returns {{ length: number, max: number, tooLong: boolean, text: string }}
 */
export function messageTooLong(value, max = MESSAGE_MAX, key = 'saisie.too_long') {
  const length = messageLength(value);
  if (length <= max) return { length, max, tooLong: false, text: '' };
  // `saisie.too_long` reads {n}, `pt.msg_too_long` reads {len}: both are filled, formatted.
  return {
    length,
    max,
    tooLong: true,
    text: tp(key, {
      n: formatInteger(length), len: formatInteger(length), max: formatInteger(max),
    }),
  };
}

/**
 * The cap the server reports in a too-long refusal, read from the `content` field problem or
 * the `why`; null when the error is not a content-length refusal (so a caller keeps its
 * own message).
 * @param {{ body?: any } | null | undefined} e
 * @returns {number|null}
 */
export function messageLimitFromError(e) {
  const body = (e && e.body) || {};
  const fields = Array.isArray(body.fields) ? body.fields : [];
  for (const f of fields) {
    if (!f || f.name !== 'content') continue;
    const m = UPPER_BOUND.exec(String(f.problem || ''));
    if (m) return Number(m[1].replace(/\s/g, ''));
  }
  const m = UPPER_BOUND.exec(String(body.why || ''));
  return m ? Number(m[1].replace(/\s/g, '')) : null;
}

/**
 * The localized refusal for a server error that says the content is over the server's cap,
 * or null when the error is not one (or the value fits). The caller keeps the text and shows
 * this instead of a generic failure.
 * @param {{ body?: any } | null | undefined} e
 * @param {string|null|undefined} value
 * @param {string} [key]
 * @returns {string|null}
 */
export function messageLimitErrorText(e, value, key = 'saisie.too_long') {
  const max = messageLimitFromError(e);
  if (max == null) return null;
  const length = messageLength(value);
  if (length <= max) return null;
  // `saisie.too_long` reads {n}, `pt.msg_too_long` reads {len}: both are filled, formatted.
  return tp(key, {
    n: formatInteger(length), len: formatInteger(length), max: formatInteger(max),
  });
}
