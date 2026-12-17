// @ts-check
/*
 * Odea v2 — network-resumption-pure.js: the resumption of the view: the read cursors and the seconds replayed on entry, the debounce of the graph reread, the electrons held until their line exists, and the reread gate shared with the other views (change-pure.js). It reads the electrons: layer 1.
 *
 * Pure logic: neither DOM nor network.
 */

import { ELECTRONS } from './network-electrons-pure.js';

// -- view resumption -------------------------------------------------------------
//
// The read cursors (`after`, `delivered_after`) are global: while Network is not displayed, or
// the page hidden, they stay frozen, and the first read returned the whole backlog, played
// at once as a burst. On entering and returning, only the last `RESUME_S` seconds are asked
// (`since_s`, server side); older backlog is not animated (the last 10 minutes counters
// account for it).

export const RESUME_S = 5;           // seconds replayed on entry / return
export const MAX_SILENCE_MS = 10000;  // longer without a successful read: resumption

export function createReading() { return { apres: null, livreLe: null, derniere: null }; }

/**
 * The parameters of the next read of `/api/v3/ui/recent`. `reprise`: cold read (never read, or
 * silence longer than `MAX_SILENCE_MS`), which returns only the resumption window and resets
 * delivery tracking.
 */
export function prepareReading(state, now) {
  if (state.derniere !== null && now - state.derniere > MAX_SILENCE_MS) {
    state.apres = null; state.livreLe = null;
  }
  if (state.apres === null) return { params: [`since_s=${RESUME_S}`], reprise: true };
  const params = [`after=${state.apres}`];
  if (state.livreLe) params.push(`delivered_after=${encodeURIComponent(state.livreLe)}`);
  return { params, reprise: false };
}

/** Keeps a successful read. */
export function recordReading(state, r, now) {
  state.apres = r.last_id;
  if (r.delivered_at) state.livreLe = r.delivered_at;
  state.derniere = now;
}

/**
 * The starting point of delivery tracking after a resumption: just before the first replayed
 * message (nothing earlier counts), else the last.
 */
export function startBase(r) {
  return r.items.length ? r.items[0].id - 1 : r.last_id;
}

/**
 * The debounce of the graph reread: a message whose line is missing (`manque`) rereads right
 * away, then not before `relectureMs`.
 */
export function createReread() { return { derniere: null }; }

export function mustReread(state, isMissing, now) {
  if (!isMissing) return false;
  if (state.derniere !== null && now - state.derniere < ELECTRONS.relectureMs) return false;
  state.derniere = now;
  return true;
}

// The reread gate (`rereadDecision`, `createRereadGate`) lives in change-pure.js: the Network
// view (agora#72), "For You", the thread list and the activity bar (agora#94) share it.
export { REREAD_MIN_GAP_MS, REREAD_BUSY_RETRY_MS, rereadDecision } from './change-pure.js';

/**
 * Electrons whose line does not exist yet: held until it appears, at most `attenteTraitMs`.
 */
export function createWaiter() { return { items: [] }; }

export function retain(waiting, eventList, now) {
  for (const e of eventList) waiting.items.push({ e, expire: now + ELECTRONS.attenteTraitMs });
}

/**
 * Those whose line resolves now (`resoudre(e)` returns its key, or null), returned with
 * `lien` set; removed from waiting with the expired.
 */
export function takeBack(waiting, resolve, now) {
  const ready = [];
  waiting.items = waiting.items.filter((x) => {
    if (now > x.expire) return false;
    const link = resolve(x.e);
    if (link) { ready.push({ ...x.e, lien: link }); return false; }
    return true;
  });
  return ready;
}
