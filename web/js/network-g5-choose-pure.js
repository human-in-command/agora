// @ts-check
/*
 * Odea v2 — network-g5-choose-pure.js: `layoutG5`, the entry point of the G5 layout. With no memory yet, the crown around the human is tried in several ways (the two best orders of `packAround`, then the disc around the human) and the layout whose lines — human → thread, thread → session — cross the least on screen is kept. It reads the layout and the crossings: layer 6.
 *
 * Pure logic: neither DOM nor network.
 */

import { countCrossings, hiddenNames } from './network-g5-crossings-pure.js';
import { layoutG5Once } from './network-g5-layout-pure.js';
import { G5 } from './network-g5-measures-pure.js';

/**
 * The G5 layout (see `layoutG5Once` for its input and output). With no memory yet and at
 * least two repositories, the two best orders and the disc are laid out and the one whose lines cross the least on
 * screen is kept; on a tie the first, an order, wins. With a memory the islands stay where they
 * are: one run. `settings.around` forces one crown (an order number, `'best'`, `'second'` or `'disc'`).
 */
export function layoutG5(entry, settings = G5) {
  const mem = settings.memoire;
  const cold = !(mem && mem.iles && mem.sessions && mem.iles.size > 0);
  const repos = new Set((entry.sessions || []).map((s) => s.repo || '')).size;
  if (!cold || settings.around !== undefined || repos < 2) return layoutG5Once(entry, settings);
  let best = null, bestCount = Infinity;
  for (const around of ['best', 'second', 'disc']) {
    const out = layoutG5Once(entry, { ...settings, around });
    // a hidden name is worse than any crossing
    const count = countCrossings(entry, out, settings.elevation ?? G5.elevation) + 1000 * hiddenNames(out, { ...G5, ...settings });
    if (count < bestCount) { best = out; bestCount = count; }
    if (out.iles.length < 2) break;
  }
  return best;
}
