/*
 * Odea v2 — mounting-pure.js: mounting a big thread in slices. Rendering 50 messages at once
 * (Markdown, KaTeX, tables) froze the main thread up to 1.2 s at opening: first the end of
 * the thread is rendered, which is visible, then the rest above, frame after frame. Pure
 * logic: rendering and clock are injected; the DOM is in messages.js. Tests:
 * tests/front/montage-358.test.mjs.
 */

// @ts-check

/**
 * @typedef {object} SliceOptions
 * @property {number} budgetMs
 * @property {number} min
 * @property {number} max
 *
 * @typedef {object} MountSlice
 * @property {unknown[]} elements
 * @property {number} debut
 */

/**
 * A slice stops at `budgetMs` (never before `min` elements, never after `max`).
 * @type {SliceOptions}
 */
export const SLICE = { budgetMs: 12, min: 2, max: 12 };
/**
 * All at once: a thread that opens on a targeted message, or reread mid-reading, needs its
 * whole height.
 * @type {SliceOptions}
 */
export const EVERYTHING = { budgetMs: Infinity, min: Infinity, max: Infinity };

/**
 * The slice preceding index `fin`: the elements `rendre(i)`, from the most recent (`fin -
 * 1`) going back up, returned in thread order. `debut`: where the next slice resumes (0:
 * everything is rendered).
 * @param {number} end
 * @param {(i: number) => unknown} render
 * @param {() => number} now
 * @param {SliceOptions} [options]
 * @returns {MountSlice}
 */
export function slice(end, render, now, { budgetMs: timeBudgetMs, min, max } = SLICE) {
  const t0 = now();
  /** @type {unknown[]} */
  const elementList = [];
  let i = end;
  while (i > 0 && elementList.length < max
      && (elementList.length < min || now() - t0 < timeBudgetMs)) {
    i -= 1;
    elementList.push(render(i));
  }
  elementList.reverse();
  return { elements: elementList, debut: i };
}
