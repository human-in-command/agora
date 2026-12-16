/*
 * Odea v2 — documents-screen-pure.js: the single layer of a thread's document. Opening a
 * document, an image or the list of the thread's files replaces the center and the rail: a
 * single layer, its own address (/threads/<id>/doc/t5 for a review deck, /threads/<id>/doc/d73 for
 * Markdown, /threads/<id>/files), and the breadcrumb "← thread › document" leads back to the
 * thread. This module: the address and the reference of the layer, the address of each of
 * its entries, and the count of the remarks of each document. Neither DOM nor network:
 * testable by node alone (tests/front/docs-fil-598.test.mjs).
 *
 * The server serves the page for any screen path (fallback of app.py,
 * chemins.est_chemin_ecran): /threads/<id>/doc/… works on direct reload, with no route to add.
 */

// @ts-check

/**
 * An openable layer reference: 't<n>' (review deck), 'd<n>' (Markdown document), 'docs' (all
 * documents of the thread) or 'files' (the files exchanged in the thread).
 */
/** @param {string|null|undefined} ref @returns {boolean} */
export function validRef(ref) {
  return ref === 'files' || ref === 'docs' || /^(t|d)\d+$/.test(String(ref || ''));
}

/** The address of the layer: /threads/<id>/doc/<ref>, /threads/<id>/docs or /threads/<id>/files. */
/** @param {number|string} tid @param {string} ref @returns {string} */
export function layerPath(tid, ref) {
  if (ref === 'files') return `/threads/${tid}/files`;
  if (ref === 'docs') return `/threads/${tid}/docs`;
  return `/threads/${tid}/doc/${ref}`;
}

/**
 * The reference carried by a screen path (segments of pathParts):
 * ['threads','140','doc','t5'] → 't5'; ['threads','140','files'] → 'files';
 * ['threads','140','docs'] → 'docs'.
 */
/** @param {string[]|null|undefined} shares @returns {string|null} */
export function refFromPath(shares) {
  if (!Array.isArray(shares) || shares[0] !== 'threads' || !/^\d+$/.test(shares[1] || '')) return null;
  if (shares.length === 3 && (shares[2] === 'files' || shares[2] === 'docs')) return shares[2];
  if (shares.length === 4 && shares[2] === 'doc' && /^(t|d)\d+$/.test(shares[3])) return shares[3];
  return null;
}

/**
 * The return address: the thread, at its scroll position (the thread stays mounted under the
 * layer).
 */
/** @param {number|string} tid @returns {string} */
export function threadPath(tid) { return `/threads/${tid}`; }
