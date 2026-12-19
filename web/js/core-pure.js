// @ts-check
/*
 * Odea v2 — the user's interface, core-pure.js:
 * the network mechanics of `call()` on a weak network. Merging: an identical GET (same path)
 * already in flight returns the same promise, so after an action, which sends up to 16 reads
 * of which several are the same, each leaves only once; a poll skips its tick if the
 * previous one has not returned; the read of a poll gives up after 20 s (a missed tick,
 * never the resume banner, which is reserved for 502/503 and a plain network error,
 * reconnect-pure.js). Revalidation: the last response of a GET is kept in memory (a Map
 * path → {etag, data}, bounded) and conditions the next read (`If-None-Match`); a 304
 * returns the memorized data, so the server no longer sends back an identical body every 5
 * s, the view recognizes the same object by its signature and does not redraw.
 *
 * Pure logic, no imports: `fetch`, recognizing unavailability and waiting for resumption are
 * injected, since Odea's DOM does not exist here. Unit tests in
 * tests/front/lot-e-60.test.mjs and lot-c-60.test.mjs.
 */

/**
 * The timeout of a poll read: beyond it, the request is aborted (AbortController) and counts
 * as a missed tick: the next one starts again, instead of trailing behind a connection that
 * no longer answers.
 */
import { tp } from './i18n-pure.js';
import { formatDateTime } from './formats-pure.js';
import { pollZoneOf } from './screens-pure.js';

export const POLL_DELAY_MS = 20000;

/**
 * The bound of the GET memory: the last 200 paths. The live polls of a session fit
 * comfortably, dead paths (a thread poll whose `after` has advanced) leave by the oldest.
 */
export const MEMORY_MAX = 200;

// -- the server clock
// --------------------------------------------------------------------------
//
// Ages are displayed with the server clock, not the phone's (which can drift by several
// seconds). Each Odea response carries the origin's `Date` header (a 200 as well as a 304),
// and `call()` reads the time from it at each response (`recordServerClock`, wired by
// core.js): the offset updates even when the read is served from memory. This replaced the
// `now` of the pulse and of the Network view: it changed at each read, so no 304 was
// possible.

export const clock = { decalageMs: 0 };

/**
 * Reads the server time from the `Date` header of a response (null: no header, the known
 * offset stays).
 */
export function recordServerClock(atHead) {
  const srv = atHead ? Date.parse(atHead) : NaN;
  if (Number.isFinite(srv)) clock.decalageMs = srv - Date.now();
}

/** The server clock, corrected by the offset read from responses. */
export function now() { return Date.now() + clock.decalageMs; }

/**
 * The guard of a poll (the timers of app.js, `suivreFil` of thread.js): `passer(corps)` runs
 * the body only if the previous one has returned; otherwise it returns null: the tick is
 * skipped, and when the network stalls, requests no longer pile up. The guard lifts when the
 * body returns, successful or not.
 */
export function createGuard() {
  let inFlight = false;
  return {
    get enVol() { return inFlight; },
    passer(body) {
      if (inFlight) return null;
      inFlight = true;
      let p;
      try { p = Promise.resolve(body()); }
      catch (e) { inFlight = false; throw e; }
      return p.then((r) => { inFlight = false; return r; },
                    (e) => { inFlight = false; throw e; });
    },
  };
}

/**
 * Two reads of one tick, together: they leave in parallel and the guard waits for both: the
 * one failing alone does not hold the other, and nothing leaves as an unread rejection.
 * Returns both outcomes (Promise.allSettled).
 */
export function set(a, b) {
  return async () => Promise.allSettled([a(), b()]);
}

/**
 * The timeout error (`delai_poll`): a missed tick, which views keep quiet (no error box nor
 * banner, the displayed data stays).
 */
export function missedTick(e) {
  return !!(e && e.body && e.body.error === 'delai_poll');
}

/**
 * Does a field count as "touched": the test of `busy` (app.js), which holds back the poll of
 * a view where the user is acting. The old `value !== defaultValue` took as touched fields
 * that nobody had touched: a checkbox without a `value` attribute (the DOM returns `.value`
 * "on", `defaultValue` stays "": the session boxes), and a field filled by code when it sets
 * its reference (the wake-up form, `remettre()`, wakeups-ui.js). A box is judged by its
 * checked state; a field, by its value against the reference set with it. Pure, tested
 * without DOM.
 */
export function touchedField(i) {
  if (i.type === 'checkbox' || i.type === 'radio') return i.checked !== i.defaultChecked;
  return i.value !== i.defaultValue;
}

/**
 * Builds `call` (core.js): reading a response, and merging identical GETs. Three outcomes
 * of a read: the response; Odea unavailable: a read waits for resumption and replays, an
 * action fails, says whether it was sent, and is never replayed; poll timeout exceeded: the
 * `delai_poll` error, without banner: `attendreReprise` is not called, the next tick will
 * start again.
 */
export function createReader(tools) {
  const { fetch, indisponible: unavailable, echecGeste: actionFailure, attendreReprise: awaitResume, ApiError, noterDate: recordDate, noterAppel: recordCall } = tools;
  const inFlight = new Map(); // the GETs in flight, by path
  const memory = new Map(); // the last response of GETs, path -> {etag, data}

  /**
   * Keeps the last 200 response of a GET; beyond MEMORY_MAX paths, the oldest leaves. In
   * memory only: nothing on disk.
   */
  function remember(path, etag, data) {
    memory.delete(path);
    memory.set(path, { etag, data });
    while (memory.size > MEMORY_MAX) {
      memory.delete(memory.keys().next().value);
    }
  }

  async function read(method, path, body, opts) {
    const t0 = (typeof performance !== 'undefined' && performance.now) ? performance.now() : Date.now();
    const nowPerf = () => ((typeof performance !== 'undefined' && performance.now) ? performance.now() : Date.now()) - t0;
    const query = { method, credentials: 'same-origin', cache: 'no-store',
                      headers: { 'X-Odea-Interface': '1' } };
    // The read is conditioned on the memorized response. A 304 returns this data as is, the
    // SAME object as at the previous tick: views that compare a signature do not redraw,
    // which is intended.
    const retained = (method === 'GET' && body === undefined) ? memory.get(path) : null;
    if (retained && retained.etag) query.headers['If-None-Match'] = retained.etag;
    if (body !== undefined) {
      query.headers['Content-Type'] = 'application/json';
      query.body = JSON.stringify(body);
    }
    let control = null;
    let timerHandle = null;
    if (opts && opts.delaiMs) {
      control = new AbortController();
      query.signal = control.signal;
      timerHandle = setTimeout(() => control.abort(), opts.delaiMs);
    }
    let res = null;
    let data = null;
    let serverTiming = null;
    try {
      try { res = await fetch(path, query); } catch (e) {
        if (control && e && e.name === 'AbortError') {
          if (recordCall) recordCall({ method, path, status: 0, dureeMs: nowPerf(), delaiPoll: true });
          throw new ApiError(0, { error: 'delai_poll', why: tp('net.timeout_why'),
            what_to_do: 'Le prochain battement relira.' });
        }
        res = null;
      }
      if (res && res.headers && typeof res.headers.get === 'function') {
        serverTiming = res.headers.get('server-timing');
      }
      if (res && res.status === 304 && retained) data = retained.data;
      else if (res) { try { data = await res.json(); } catch (e) { data = null; } }
      // The server time is read from the response, 200 as well as 304.
      if (res && recordDate && res.headers && typeof res.headers.get === 'function') {
        recordDate(res.headers.get('date'));
      }
    } finally {
      clearTimeout(timerHandle);
    }
    const status = res ? res.status : 0;
    const durationMs = nowPerf();
    if (recordCall) {
      recordCall({
        method, path, status, dureeMs: durationMs,
        cache304: status === 304 && !!retained,
        delaiPoll: false,
        serverTimingBrut: serverTiming,
      });
    }
    if (status === 304 && retained) return data; // before "!res.ok": a 304 is not an error
    if (unavailable(status, data)) {
      // Odea is restarting (or not answering). A read waits for resumption and replays: the
      // view keeps its content, without an error box. An action fails, says whether it was
      // sent, and is never replayed.
      const resumption = awaitResume(status);
      if (method === 'GET') { await resumption; return read(method, path, body, opts); }
      throw new ApiError(status, actionFailure(status));
    }
    if (!res.ok) throw new ApiError(res.status, data);
    if (method === 'GET' && body === undefined && data !== null) {
      remember(path, res.headers.get('etag'), data);
    }
    return data;
  }

  /**
   * call(): an identical GET (same path, same timeout) already in flight returns the same
   * promise, as does a resumption read during an outage: callers await the same one, a
   * single one replays. The read is also conditioned on the memorized response:
   * If-None-Match, and a 304 returns the data kept in memory. The timeout is part of the
   * merge key: a poll read (with a timeout) does not merge into a GET without one, which
   * could not receive `delai_poll`. Other methods (POST…) are never merged: an action leaves
   * every time. `opts`: `{delaiMs}` sets a poll timeout on the read.
   */
  return function call(method, path, body, opts) {
    if (method === 'GET' && body === undefined) {
      const key = path + '\n' + ((opts && opts.delaiMs) || 0);
      const already = inFlight.get(key);
      if (already) return already;
      const p = read(method, path, body, opts);
      inFlight.set(key, p);
      const fate = () => { if (inFlight.get(key) === p) inFlight.delete(key); };
      p.then(fate, fate);
      return p;
    }
    return read(method, path, body, opts);
  };
}

/**
 * The zone a view poll protects. The "Threads" poll only rereads the list column: the
 * composer of the open thread (focus, draft) must not stop it, otherwise a new thread does
 * not appear while one is writing or has not reloaded. Other views: the view.
 */
export function pollZone(view) {
  return pollZoneOf(view);
}

/**
 * Monotonic obsolescence counter for loading a target (`loadThread` on a quick change A ->
 * B, A -> B -> A, or a concurrent reload of the same thread). `nouveau(cible)` emits a
 * predicate `estPerime(courante)` true as soon as a more recent load has started or
 * `courante !== cible`. Pure, tested without DOM.
 */
export function createRaceTokens() {
  let seq = 0;
  return {
    get seq() { return seq; },
    nouveau(target) {
      const mySeq = ++seq;
      const toTarget = arguments.length > 0;
      return (currentItem) => mySeq !== seq || (toTarget && currentItem !== target);
    },
  };
}

// -- Paris date and time without eliding the day
// ----------------------------------------------

/**
 * Always Paris date + time (even the same day), according to the active language, for
 * documents and decks not yet decided.
 */
export function parisDateTime(iso) {
  if (!iso) return '—';
  const d = new Date(String(iso).replace(/(\.\d{3})\d+/, '$1'));
  if (isNaN(d.getTime())) return '—';
  return formatDateTime(d);
}


// -- blocked delivery
// -------------------------------------------------------------------------

/**
 * "delivery blocked: <reason>" when the view of a session carries `delivery_blocked` (a
 * guard of the connector refuses to deliver to it: what one writes to it does not get in),
 * otherwise null.
 */
export function blockedText(s) {
  const b = s && s.delivery_blocked;
  return b && b.reason ? tp('net.delivery_blocked', { raison: b.reason }) : null;
}

/**
 * The organization the People screen opens without a choice: the one where the role gives
 * the most (owner, then admin, then member, then guest), the first of the list at equal
 * role. null without an organization.
 */
export function defaultOrganization(orgs) {
  const rank = { owner: 3, admin: 2, member: 1, guest: 0 };
  let better = null;
  for (const o of orgs || []) {
    if (!better || (rank[o.my_role] ?? -1) > (rank[better.my_role] ?? -1)) better = o;
  }
  return better;
}

/**
 * Formats an API error for display in the web UI, translating known structured
 * server error codes (such as 409 `session_ended`) into localized FR/EN copy so
 * raw English CLI hints (e.g. `odea pulse`) are never shown to the human.
 */
export function formatApiError(e, fallbackWhy) {
  const b = (e && e.body) || {};
  const rawWhy = typeof b.why === 'string' ? b.why.trim() : '';
  const rawHint = typeof b.what_to_do === 'string' ? b.what_to_do.trim() : '';
  if (b.error === 'session_waking') {
    return { why: tp('core.err_session_waking_why'), whatToDo: tp('core.err_session_waking_hint') };
  }
  const isSessionEnded = b.error === 'session_ended'
    || (e && e.status === 409 && /^Session .+ has ended\.?$/i.test(rawWhy));
  if (isSessionEnded) {
    const liveMatch = rawHint.match(/^Live sessions of this agent:\s*(.+?)\.?$/i);
    const whatToDo = liveMatch
      ? tp('core.err_session_ended_live', { sessions: liveMatch[1].trim() })
      : tp('core.err_session_ended_hint');
    return { why: tp('core.err_session_ended_why'), whatToDo };
  }
  return {
    why: rawWhy || (e && e.message) || fallbackWhy || tp('core.error_dot'),
    whatToDo: rawHint,
  };
}
