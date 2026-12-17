/*
 * Odea v2 — the user's interface, change-pure.js:
 * after an action, the page follows (the user reported that leaving threads did not refresh
 * the page and they had to reload). A single mechanism: `api()` (core.js), after a
 * successful call that changes a state, emits the "odea:change" event with the SCOPE of the
 * action, read here from the route; each view listens to it and rereads itself if
 * `affectedViews` names it. An action no longer calls the refreshes of other views itself.
 *
 * Scope: `{fils, pourtoi, sessions, reseau, fil}`. `fils`: the arrangement of the thread
 * column (mark, participation, state, subject, goal, activity); `pourtoi`: "For You" and its
 * badge; `sessions`: the state or name of a session; `reseau`: the Network view; `fil`: the
 * number of the thread touched, "*" (the open thread, whichever it is: the route does not
 * say), or null.
 *
 * Pure logic, no imports (neither DOM nor network): unit tests in
 * tests/front/changement.test.mjs.
 */

// @ts-check

/**
 * The scope of a successful call: which views it may make stale. `fil` is the thread
 * number touched, "*" (the open thread, whichever it is) or null.
 * @typedef {object} ChangeScope
 * @property {boolean} fils
 * @property {boolean} pourtoi
 * @property {boolean} sessions
 * @property {boolean} reseau
 * @property {number|string|null} fil
 * @property {boolean} [stream]
 */

/**
 * A partial scope, completed by `scope()` with the "nothing" defaults.
 * @typedef {object} PartialScope
 * @property {boolean} [fils]
 * @property {boolean} [pourtoi]
 * @property {boolean} [sessions]
 * @property {boolean} [reseau]
 * @property {number|string} [fil]
 * @property {boolean} [stream]
 */

/**
 * The body of a call, as far as `actionScope` reads it (the write carries its thread).
 * @typedef {object} ChangeBody
 * @property {number} [thread_id]
 */

/**
 * The reading context of `affectedViews`.
 * @typedef {object} AffectedContext
 * @property {string} [vue]
 * @property {number|null} [filOuvert]
 * @property {number|null} [docFil]
 */

/**
 * The state of the reread gate at one instant.
 * @typedef {object} RereadState
 * @property {number|null} last
 * @property {number} now
 * @property {boolean} inFlight
 * @property {number} [minGapMs]
 */

/**
 * What `createRereadGate` injects: the read, the gap, and the clock/timer.
 * @typedef {object} RereadGateOptions
 * @property {() => Promise<void>|void} run
 * @property {number} [minGapMs]
 * @property {() => number} [now]
 * @property {(fn: () => void, ms: number) => unknown} [setTimer]
 */

/** @type {ChangeScope} */
const RIEN = { fils: false, pourtoi: false, sessions: false, reseau: false, fil: null };
/** @param {PartialScope} x @returns {ChangeScope} */
const scope = (x) => ({ ...RIEN, ...x });

/**
 * The table of actions: method (or "*"), route pattern, scope. `fil: 1`: the number captured
 * by the pattern. The first matching line wins. Screens that reread themselves and touch no
 * other view (People, machines, connectors, layouts, presets) are not listed.
 */
/** @type {Array.<[string, RegExp, PartialScope]>} */
const ACTIONS = [
  // The mark of a thread: arrangement only.
  ['*', /^\/api\/v3\/ui\/threads\/(\d+)\/pin$/, { fils: true, pourtoi: true }],
  // Participation and life of the thread.
  ['POST', /^\/api\/v3\/ui\/threads\/(\d+)\/(?:leave|join)$/, { fils: true, pourtoi: true, fil: 1 }],
  ['POST', /^\/api\/v3\/admin\/threads\/(\d+)\/(?:close|reopen|rename|goal(?:\/confirm)?)$/,
    { fils: true, pourtoi: true, fil: 1 }],
  // The access of a thread (Libre / Sur invitation): the pill in the list and the one on the
  // page follow.
  ['PUT', /^\/api\/v3\/ui\/threads\/(\d+)\/access$/, { fils: true, fil: 1 }],
  ['POST', /^\/api\/v3\/ui\/threads\/(\d+)\/launch$/,
    { fils: true, pourtoi: true, sessions: true, reseau: true, fil: 1 }],
  // Inviting, adding, removing: an entry request may fall (For You).
  ['POST', /^\/api\/v3\/ui\/threads\/(\d+)\/participants(?:\/removal)?$/,
    { fils: true, pourtoi: true, reseau: true, fil: 1 }],
  ['POST', /^\/api\/v3\/ui\/threads\/(\d+)\/open-to-team$/, { fils: true, fil: 1 }],
  // Removing a scheduled wake-up: its line arrives in the thread, the sheet loses the card;
  // the thread column follows (the thread may become cold again).
  ['DELETE', /^\/api\/v3\/ui\/threads\/(\d+)\/wakeups\/\d+$/, { fils: true, fil: 1 }],
  // Scheduling a wake-up from the sheet: its creation line arrives in the thread, the card
  // lists it.
  ['POST', /^\/api\/v3\/ui\/threads\/(\d+)\/wakeups$/, { fils: true, fil: 1 }],
  ['POST', /^\/api\/v3\/ui\/threads$/, { fils: true, pourtoi: true, reseau: true }],
  // "For You": entry requests, compaction, questions.
  ['POST', /^\/api\/v3\/ui\/join-requests\/\d+\/(?:dismiss|reject)$/, { pourtoi: true }],
  ['POST', /^\/api\/v3\/ui\/actions\/\d+\/close$/, { pourtoi: true }],
  ['POST', /^\/api\/v3\/ui\/(?:answer|question\/[^/]+\/close)$/, { pourtoi: true, fil: '*' }],
  // Enrollment: the decision removes the alert from "For You".
  ['POST', /^\/api\/v3\/admin\/enrollments\/[^/]+\/(?:approve|deny)$/, { pourtoi: true }],
  // Documents and review decks (new contract): the human's list, remarks, proposals, blocks
  // and the documents themselves are reread by the screens; only what writes in the thread or
  // changes the list of threads is listed.
  ['DELETE', /^\/api\/v3\/ui\/threads\/(\d+)\/documents\/\d+$/,
    { fils: true, pourtoi: true, fil: 1 }],
  ['POST', /^\/api\/v3\/ui\/threads\/(\d+)\/(?:documents|decks)\/\d+\/(?:archive|restore)$/,
    { fil: 1 }],
  // Messages: the thread comes from the body (write) or from the route (delete).
  ['POST', /^\/api\/v3\/ui\/message$/, { fils: true, pourtoi: true, fil: 'corps' }],
  ['DELETE', /^\/api\/v3\/threads\/(\d+)\/messages\/\d+$/, { pourtoi: true, fil: 1 }],
  // Attaching a file: its carrier message arrives in the thread.
  ['POST', /^\/api\/v3\/ui\/threads\/(\d+)\/attachments$/, { fils: true, pourtoi: true, fil: 1 }],
  // Deleting a document or an attachment: the thread line (or the erased carrier message)
  // arrives, the Documents list loses the row.
  ['DELETE', /^\/api\/v3\/ui\/threads\/(\d+)\/attachments\/\d+$/,
    { fils: true, pourtoi: true, fil: 1 }],
  // A secret entrusted writes its masked message in the thread.
  ['POST', /^\/api\/v3\/ui\/threads\/(\d+)\/secrets$/, { fils: true, pourtoi: true, fil: 1 }],
  // Revealing or destroying an agent-to-human secret refreshes the thread.
  ['POST', /^\/api\/v3\/ui\/threads\/(\d+)\/secrets\/\d+\/reveal$/, { fil: 1 }],
  ['DELETE', /^\/api\/v3\/ui\/threads\/(\d+)\/secrets\/\d+$/, { fil: 1 }],
  ['POST', /^\/api\/v3\/ui\/requests\/\d+\/(?:take|release)$/, { fil: '*' }],
  // Sessions: end (one or several), rename, hand off.
  ['POST', /^\/api\/v3\/ui\/sessions\/(?:\d+\/)?(?:terminate|role|handoffs)$/,
    { pourtoi: true, sessions: true, reseau: true, fil: '*' }],
  // An abandoned handoff, read in "For You".
  ['POST', /^\/api\/v3\/ui\/handoffs\/\d+\/seen$/, { pourtoi: true, sessions: true }],
  ['PUT', /^\/api\/v3\/ui\/network\/color$/, { reseau: true }],
];

/**
 * The scope of a successful call, or null if it changes nothing a view shows (read, or
 * screen that rereads itself).
 */
/** @param {string|null|undefined} methodName @param {string|null|undefined} filePath @param {ChangeBody|null|undefined} body @returns {ChangeScope|null} */
export function actionScope(methodName, filePath, body) {
  const m = String(methodName || 'GET').toUpperCase();
  if (m === 'GET' || m === 'HEAD') return null;
  const route = String(filePath || '').split('?')[0];
  for (const [meth, reason, x] of ACTIONS) {
    if (meth !== '*' && meth !== m) continue;
    const r = reason.exec(route);
    if (!r) continue;
    let thread = x.fil === undefined ? null : x.fil;
    if (thread === 1) thread = Number(r[1]);
    else if (thread === 'corps') thread = body && Number.isInteger(body.thread_id) ? body.thread_id : '*';
    return scope({ ...x, fil: thread });
  }
  return null;
}

/**
 * Two scopes in one (actions close together: adding several participants, a batch of
 * sessions). Two different threads: "*".
 */
/** @param {ChangeScope|null|undefined} a @param {ChangeScope|null|undefined} b @returns {ChangeScope|null} */
export function mergeScopes(a, b) {
  if (!a) return b ? scope(b) : null;
  if (!b) return scope(a);
  const thread = a.fil === null ? b.fil : b.fil === null || b.fil === a.fil ? a.fil : '*';
  return { fils: a.fils || b.fils, pourtoi: a.pourtoi || b.pourtoi,
    sessions: a.sessions || b.sessions, reseau: a.reseau || b.reseau, fil: thread,
    // `stream`: the signal comes from the `ui/events` stream only (no action of the user in it)
    ...(a.stream && b.stream ? { stream: true } : {}) };
}

/**
 * The views to reread for a scope, according to the screen: `vue` (the displayed view, keys
 * of app.js), `filOuvert` (the thread of #fils/<id>), `docFil` (the thread of the open
 * document: its former page, or the layer of its thread). "For You" is always reread: its
 * badge lives in the tab, on every screen. A hidden view is not reread: going to it rereads
 * it. Returns a Set of 'pourtoi', 'liste', 'fil', 'sessions', 'reseau', 'document'.
 */
/** @param {ChangeScope|null|undefined} p @param {AffectedContext} [ctx] @returns {Set<string>} */
export function affectedViews(p, { vue: view, filOuvert: openThread = null, docFil: threadDoc = null } = {}) {
  const v = new Set();
  if (!p) return v;
  if (p.pourtoi) v.add('pourtoi');
  const keyStroke = (id) => p.fil !== null && id !== null && (p.fil === '*' || p.fil === id);
  if (view === 'threads') {
    if (p.fils) v.add('liste');
    if (keyStroke(openThread)) v.add('fil');
  }
  if (view === 'sessions' && p.sessions) v.add('sessions');
  if (view === 'consommation' && p.sessions) v.add('consommation');
  if (view === 'reseau' && (p.reseau || p.sessions)) v.add('reseau');
  // The open document lives in the layer of its thread: when it is open (threads view,
  // docFil set by app.js), an action that touches the thread rereads its remarks.
  if ((view === 'document' || view === 'threads') && keyStroke(threadDoc)) v.add('document');
  return v;
}

/**
 * The refresh of a view after a change signal (`odea:change`, fed by the
 * `ui/events` stream): at most one read in flight, and at least `minGapMs` between the starts
 * of two reads. During a burst of session activity this turns one read per event into one
 * read every few seconds, still showing the latest state.
 * `last`: start of the previous read (null: none yet); `inFlight`: a read has not returned.
 * Returns `{ run: true }` to read now, else `{ run: false, delayMs }`: ask again after it.
 */
export const REREAD_MIN_GAP_MS = 5000;
export const REREAD_BUSY_RETRY_MS = 500;

/** @param {RereadState} input @returns {{run: boolean, delayMs: number}} */
export function rereadDecision({ last, now, inFlight, minGapMs = REREAD_MIN_GAP_MS }) {
  const gapLeft = last === null || last === undefined ? 0 : Math.max(0, last + minGapMs - now);
  if (inFlight) return { run: false, delayMs: Math.max(gapLeft, REREAD_BUSY_RETRY_MS) };
  if (gapLeft > 0) return { run: false, delayMs: gapLeft };
  return { run: true, delayMs: 0 };
}


/**
 * A gate for the rereads a view does after `odea:change`. `request(scope)`: a user's own
 * action (no `scope.stream`) reads at once; the stream's signals go through `rereadDecision`
 * (one read in flight, at least `minGapMs` between starts, one read waiting its turn, which
 * fetches the latest state). `run()` returns the promise of the read.
 */
/** @param {RereadGateOptions} input @returns {{request: (s: ChangeScope|null|undefined) => Promise<void>|undefined}} */
export function createRereadGate({ run, minGapMs = REREAD_MIN_GAP_MS, now = () => Date.now(),
  setTimer = (fn, ms) => setTimeout(fn, ms) }) {
  let last = null;
  let inFlight = false;
  let waiting = false;
  async function start() {
    last = now();
    inFlight = true;
    try { await run(); } finally { inFlight = false; }
  }
  function request(scope) {
    if (!(scope && scope.stream)) return start();
    const d = rereadDecision({ last, now: now(), inFlight, minGapMs });
    if (d.run) return start();
    if (waiting) return undefined;
    waiting = true;
    setTimer(() => { waiting = false; request(scope); }, d.delayMs);
    return undefined;
  }
  return { request };
}
