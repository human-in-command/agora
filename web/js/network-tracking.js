/*
 * Odea v2 — the user's interface, network-tracking.js:
 * the state of the electrons of the Network view: delivery log, queue, causal ignition (which
 * column lights up), reread debounce, waiting list, pool of drawn points. One object; owner of
 * each field = the electrons module (writes) and the session-works helpers (read the ignition).
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { createIgnition, createQueue, createReread, createWaiter } from './network-pure.js';

export const tracking = {
  livraisons: null,          // creerLivraisons: null before the first read
  file: createQueue(),
  allumage: createIgnition(), // causal synchronization electron -> column
  relecture: createReread(),
  attente: createWaiter(),
  pool: [],                  // reused points (head and trail): { coeur, halo }
};
