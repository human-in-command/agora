/*
 * Odea v2 — anchor-pure.js: the deep link to a message of a thread, the address
 * `/threads/<N>#m<id>`, set on each item of the "Documents" panel (later: "in reply to", "For
 * You"). The thread opens on that message: pages are loaded up to it, then it scrolls into
 * view and is highlighted for a moment; if it cannot be found, the thread opens normally and
 * a discreet line says so. Pure logic, tested by tests/front/ancre.test.mjs: neither DOM nor
 * network.
 */

// @ts-check

/**
 * A message row as the pages of a thread serve it: the fields the anchor walk reads.
 * @typedef {object} AnchorMessage
 * @property {number} [id]
 * @property {number} [thread_id]
 */

/**
 * A page of the thread route: `items` oldest to newest, `has_more` when more remain.
 * @typedef {object} AnchorPage
 * @property {AnchorMessage[]} [items]
 * @property {boolean} [has_more]
 */

/**
 * The verdict on a page read while looking for the anchor.
 * @typedef {{verdict: 'trouve', message: AnchorMessage}|{verdict: 'fin'}|{verdict: 'plus', cursor: number}} AnchorStep
 */

/**
 * What jumping to an anchor inside an already-open thread needs to know.
 * @typedef {object} SameThreadAnchor
 * @property {boolean} inDom
 * @property {number} anchor
 * @property {number} oldestLoadedId
 * @property {boolean} hasMore
 */

// The same guard as `all()` (core.js) and the remark reads: lists are paginated ten pages
// at most. A thread longer than 10 pages of 50 reports its message as not found rather than
// chaining requests.
export const PAGES_MAX = 10;

/**
 * The id of the message targeted by a `#m<id>` fragment; null for any other fragment (empty,
 * the invitation, an old screen path).
 */
/** @param {string|null|undefined} hash @returns {number|null} */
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
/** @param {AnchorPage|null|undefined} page @param {number} anchor @param {number} readOnes @returns {AnchorStep} */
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

/**
 * Decides what to do when jumping to `anchor` inside an already-open thread:
 *  - 'scroll': the message element is already mounted in the DOM;
 *  - 'load_earlier': the anchor is older than `oldestLoadedId` and earlier pages exist;
 *  - 'missing': not in the DOM and cannot be reached by loading earlier pages.
 */
/** @param {SameThreadAnchor} input @returns {string} */
export function sameThreadAnchorAction({ inDom, anchor, oldestLoadedId, hasMore }) {
  if (inDom) return 'scroll';
  if (hasMore && oldestLoadedId > 0 && anchor < oldestLoadedId) return 'load_earlier';
  return 'missing';
}

/**
 * Whether navigating to `targetPath` when already at `currentPath` should re-trigger
 * routing (re-clicking a `#m<id>` anchor after scrolling away).
 */
/** @param {string|null|undefined} currentPath @param {string|null|undefined} targetPath @returns {boolean} */
export function shouldRenavigateSamePath(currentPath, targetPath) {
  if (currentPath !== targetPath || typeof targetPath !== 'string') return false;
  const hashIdx = targetPath.indexOf('#');
  return hashIdx >= 0 && anchorFromHash(targetPath.slice(hashIdx)) !== null;
}

/**
 * Whether a click on `targetPath` while already at `currentPath` leads to the open thread
 * itself, with no fragment: a `[[thread:N]]` written in thread N. Navigating there changes
 * nothing, so the thread reveals its latest message instead (each click).
 */
/** @param {string|null|undefined} currentPath @param {string|null|undefined} targetPath @returns {boolean} */
export function isSameThreadPath(currentPath, targetPath) {
  if (typeof targetPath !== 'string' || currentPath !== targetPath) return false;
  return /^\/threads\/\d+$/.test(targetPath);
}

/** Smallest loaded message id belonging to `threadId`, or 0 if none. */
/** @param {AnchorMessage[]|null|undefined} messages @param {number} threadId @returns {number} */
export function oldestThreadMessageId(messages, threadId) {
  let min = 0;
  for (const m of messages || []) {
    if (!m || m.thread_id !== threadId) continue;
    const id = Number(m.id);
    if (id > 0 && (min === 0 || id < min)) min = id;
  }
  return min;
}
