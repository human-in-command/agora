/*
 * Agora v2 — quote-pure.js: replying by quoting a passage of a message. No imports,
 * neither DOM nor network: the selection becomes a passage, the passage a Markdown quote (`>
 * …`) at the top of the sent message, so the agent reads it.
 */

// Same rule as remarks on a document (decks-pure.shorten): beyond 1,000 characters, the
// beginning and the end.
export const CITATION_MAX = 1000;
export const CUT = ' […] ';
const BOUT = 450;

/**
 * The selected passage, clean: trailing spaces removed, three or more line breaks reduced to
 * a paragraph, edges trimmed; shortened to "beginning […] end" if too long. Empty string if
 * nothing but spaces.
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
 */
export function asQuote(crossing) {
  const p = passageOf(crossing);
  if (!p) return '';
  return p.split('\n').map((l) => (l ? `> ${l}` : '>')).join('\n');
}

/** The message sent: the quote, an empty line, then the text. */
export function withQuote(crossing, text) {
  const c = asQuote(crossing);
  const t = String(text || '');
  return c ? `${c}\n\n${t}` : t;
}

/**
 * The excerpt shown above the input: one line, `n` characters at most, without the common
 * Markdown marks (a whole message, quoted from the phone palette, arrives as source).
 */
export function excerpt(crossing, n = 140) {
  const t = passageOf(crossing).replace(/^\s*(?:>\s?|#{1,6}\s+|[-*+]\s+)/gm, '')
    .replace(/\*\*|__|`/g, '').replace(/\s+/g, ' ').trim();
  return t.length <= n ? t : `${t.slice(0, n - 1).trimEnd()}…`;
}
