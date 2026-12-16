/*
 * Odea v2 — quote-pure.js: replying by quoting a passage of a message. No imports,
 * neither DOM nor network: the selection becomes a passage, the passage a Markdown quote (`>
 * …`) at the top of the sent message, so the agent reads it.
 */

// @ts-check

// Same rule as remarks on a document (decks-pure.shorten): beyond 1,000 characters, the
// beginning and the end.
export const CITATION_MAX = 1000;
export const CUT = ' […] ';
const BOUT = 450;

/**
 * Message zones whose selected text can be quoted in a reply: the rendered body, and the
 * summary text a long message shows while folded into its summary card.
 */
export const QUOTABLE_SELECTOR = '.msg-body, .msg-flip-summary-text';

/**
 * @typedef {object} QuotableMessage
 * @property {number} [id]
 * @property {boolean} [_local]
 * @property {string} [kind]
 * @property {boolean} [deleted]
 * @property {boolean} [hidden]
 * @property {string} [removed_at]
 * @property {string} [content]
 * @property {{handle?: string, agent_type?: string, session_code?: string}|null} [author]
 *
 * @typedef {object} QuickReplyBannerState
 * @property {number} message_id
 * @property {string} author
 * @property {string} preview
 */

/**
 * The selected passage, clean: trailing spaces removed, three or more line breaks reduced to
 * a paragraph, edges trimmed; shortened to "beginning […] end" if too long. Empty string if
 * nothing but spaces.
 * @param {string|null|undefined} selected
 * @returns {string}
 */
export function passageOf(selected) {
  const t = String(selected || '').replace(/\r\n?/g, '\n').replace(/[ \t ]+\n/g, '\n')
    .replace(/\n{3,}/g, '\n\n').trim();
  if (t.length <= CITATION_MAX) return t;
  return t.slice(0, BOUT).trimEnd() + CUT + t.slice(-BOUT).trimStart();
}

/**
 * The passage as a Markdown quote: each line prefixed with `> `, a lone `>` line between
 * paragraphs.
 * @param {string|null|undefined} crossing
 * @returns {string}
 */
export function asQuote(crossing) {
  const p = passageOf(crossing);
  if (!p) return '';
  return p.split('\n').map((l) => (l ? `> ${l}` : '>')).join('\n');
}

/**
 * The message sent: the quote, an empty line, then the text.
 * @param {string|null|undefined} crossing
 * @param {string|null|undefined} text
 * @returns {string}
 */
export function withQuote(crossing, text) {
  const c = asQuote(crossing);
  const t = String(text || '');
  return c ? `${c}\n\n${t}` : t;
}

/**
 * The excerpt shown above the input: one line, `n` characters at most, without the common
 * Markdown marks (a whole message, quoted from the phone palette, arrives as source).
 * @param {string|null|undefined} crossing
 * @param {number} [n]
 * @returns {string}
 */
export function excerpt(crossing, n = 140) {
  const t = passageOf(crossing).replace(/^\s*(?:>\s?|#{1,6}\s+|[-*+]\s+)/gm, '')
    .replace(/\*\*|__|`/g, '').replace(/\s+/g, ' ').trim();
  return t.length <= n ? t : `${t.slice(0, n - 1).trimEnd()}…`;
}

const NON_AGENT_TYPES = new Set(['human', 'humain', 'guest', 'invite']);

/**
 * Whether a message can show the one-click Reply action: only non-human agent messages
 * in open threads where the human participates (never system lines, tombstones, hidden
 * messages, withdrawn requests, or local-first placeholders).
 * @param {QuotableMessage|null|undefined} m
 * @param {{participating?: boolean, open?: boolean}} [flags]
 * @returns {boolean}
 */
export function canQuickReply(m, { participating = false, open = false } = {}) {
  if (!participating || !open || !m || m._local || m.id == null) return false;
  if (m.kind === 'system' || m.deleted || m.hidden || m.removed_at) return false;
  const author = m.author;
  if (!author || !author.handle) return false;
  if (NON_AGENT_TYPES.has(author.agent_type)) return false;
  return true;
}

/**
 * Picks the "To:" selector value for a quick reply to `author`:
 * 1. The exact session address (`handle#code`) if present in `availableValues`,
 * 2. Otherwise the whole-agent handle (`handle`) if present in `availableValues`,
 * 3. Otherwise empty string (all participants).
 * @param {{handle?: string, session_code?: string}|null|undefined} author
 * @param {Iterable<string>|null|undefined} availableValues
 * @returns {string}
 */
export function resolveReplyTarget(author, availableValues) {
  const handle = author && author.handle ? String(author.handle).trim() : '';
  if (!handle) return '';
  const values = new Set(availableValues || []);
  const code = author && author.session_code ? String(author.session_code).trim() : '';
  if (code) {
    const sessionTarget = `${handle}#${code}`;
    if (values.has(sessionTarget)) return sessionTarget;
  }
  if (values.has(handle)) return handle;
  return '';
}

/**
 * Builds the composer reply-banner state for a direct (unquoted) reply to a message.
 * @param {QuotableMessage|null|undefined} m
 * @param {string|null|undefined} authorLabel
 * @returns {QuickReplyBannerState|null}
 */
export function quickReplyState(m, authorLabel) {
  if (!m || m.id == null) return null;
  const preview = excerpt(m.content || '', 120);
  return {
    message_id: m.id,
    author: authorLabel || (m.author && m.author.handle) || '',
    preview,
  };
}
