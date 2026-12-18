/*
 * Odea v2 — the user's interface, network-sieve.js:
 * the quick filters of the Network view, as the scene reads them: the current filter result
 * (`sieve`, owner), who is shown, which links pass, hiding an object. The frame-by-frame
 * application stays in the scene.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */



// -- the quick filters -------------------------------------------------
//
// "Working", "Background job", "Scheduled" (network-filter.js): what does not match fades out in place.
// The layout and the camera do not know about it: nothing moves.
export const sieve = {
  memory: new Map(),   // session shown -> its last match (`heldSessions`)
  seated: new Map(),   // the same, for the sessions shown for a wake-up
  armed: new Map(),    // and for the threads with a wake-up
  kept: null,          // ids drawn; null: everything
  shown: new Map(),    // id -> 0..1, what is hidden or fading
  repos: new Map(),    // repository -> 0..1, its most visible session
  decks: null,         // repository -> sessions matching, the number of its plate
  decksSig: 'all',
  chosen: null,
  t: 0,
};

/** How visible a node is under the filter, 0 to 1. */
export function shownOf(id) { return sieve.shown.has(id) ? sieve.shown.get(id) : (passes(id) ? 1 : 0); }

/** False for what the filter hides: no label, no hover, no click. */
export function passes(id) { return !sieve.kept || sieve.kept.has(id); }

export function linkShown(l) {
  if (!sieve.kept && !sieve.shown.size) return 1;
  return Math.min(shownOf(l.source.id), shownOf(l.target.id));
}

/**
 * Takes an object out of what the camera and the pointer see. Not `visible`: the rays of the
 * pointer ignore it, and a hidden ball would still catch the hover of what is behind.
 */
export function veil(obj, hidden) {
  obj.traverse((o) => { o.layers.mask = hidden ? 0 : 1; });
}
