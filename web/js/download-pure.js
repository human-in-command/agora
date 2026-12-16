/*
 * Odea v2 — download-pure.js: the name of the Markdown file of a document. No imports,
 * neither DOM nor network: testable by node alone (tests/front/telechargement.test.mjs).
 */

// @ts-check

const LENGTH_MAX = 80;

/**
 * `.md` file name taken from the title: letters, digits, `_`, `-`, `.` (accents kept), the
 * rest becomes a hyphen; bounded to 80 characters; `document-<id>.md` if nothing safe
 * remains.
 */
/** @param {string|null|undefined} title @param {number|string} id @returns {string} */
export function markdownFileName(title, id) {
  let base = String(title == null ? '' : title)
    .normalize('NFC')
    .replace(/\.md$/i, '')
    .replace(/[^\p{L}\p{N}_.\- ]+/gu, ' ')
    .trim()
    .replace(/\s+/g, '-')
    .replace(/-{2,}/g, '-')
    .replace(/^[.-]+/, '')
    .slice(0, LENGTH_MAX)
    .replace(/[.-]+$/, '');
  if (!base) base = `document-${id}`;
  return `${base}.md`;
}
