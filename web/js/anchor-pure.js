/*
 * Agora v2 — anchor-pure.js: the deep link to a message of a thread, the address
 * `/threads/<N>#m<id>`, set on each item of the "Documents" panel (later: "in reply to", "For
 * You"). The thread opens on that message: pages are loaded up to it, then it scrolls into
 * view and is highlighted for a moment; if it cannot be found, the thread opens normally and
 * a discreet line says so. Pure logic, tested by tests/front/ancre.test.mjs: neither DOM nor
 * network.
 */

// The same guard as `all()` (core.js) and the remark reads: lists are paginated ten pages
// at most. A thread longer than 10 pages of 50 reports its message as not found rather than
// chaining requests.
export const PAGES_MAX = 10;

/**
 * The id of the message targeted by a `#m<id>` fragment; null for any other fragment (empty,
 * the invitation, an old screen path).
 */
export function anchorFromHash(hash) {
  const m = /^#m(\d+)$/.exec(String(hash || ''));
  return m ? Number(m[1]) : null;
}

/**
 * The verdict on a page read while looking for the anchor. The page arrives as the route
 * returns its messages under `before`: `items` from oldest to newest, `has_more` says
 * whether some remain. Returns:
 *  - 'trouve': the anchor is in this page, `message` carries it;
 *  - 'fin': nowhere: the page covers or passes it (non-existent id), the thread is exhausted
 *    (`has_more` false, empty page) or the guard is reached;
 *  - 'plus': read the previous page, `cursor` carries the oldest id read.
 */
export function anchorStep(page, anchor, readOnes) {
  const items = (page && page.items) || [];
  const message = items.find((x) => x.id === anchor);
  if (message) return { verdict: 'trouve', message };
  if (!items.length || readOnes >= PAGES_MAX) return { verdict: 'fin' };
  const old = items.reduce((a, b) => (a.id < b.id ? a : b));
  // Any anchor from the oldest message read onwards is already covered: in the page read
  // (non-existent id, a deleted row keeps its own) or above the most recent of the thread.
  if (anchor >= old.id || !page.has_more) return { verdict: 'fin' };
  return { verdict: 'plus', cursor: old.id };
}
