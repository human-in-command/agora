// Network view, pure logic: neither DOM nor network, no imports other than the tool sheet
// (outils.js, data only), tested alone (tests/front/reseau-pur.test.mjs).

import { tn, tp } from './i18n-pure.js';
import { isFiltering, matchesContextFilter, threadVisible } from './context-filter-pure.js';
import { initials as baseInitials, parisDayKey, parisParts } from './formats-pure.js';
import { ICONES as ICONS, OUTILS as TOOLS } from './outils.js';

/**
 * The state of the graph rebuild: the signature of links/nodes built, that of the node ids
 * at the last framing, and a period change left without reframing.
 */
export function rebuildState() {
  return { sig: undefined, nodesSig: undefined, periodEnAttente: false };
}

/**
 * Should the graph be rebuilt, and reframed? A drag in progress defers the rebuild (objects
 * recreated mid-gesture would break its completion): in that case the node signature and
 * period change are NOT consumed, so the following rebuild finds them and reframes. Returns
 * a new state (the received one is not modified).
 */
export function decide(state, { signature: fingerprint, nodesSig, glissement: swipe, framed, periodChanged }) {
  const period = !!(state.periodEnAttente || periodChanged);
  if (fingerprint !== state.sig && !swipe) {
    return {
      etat: { sig: fingerprint, nodesSig, periodEnAttente: false },
      reconstruire: true,
      recadrer: !!framed && (period || nodesSig !== state.nodesSig),
      periode: period,
    };
  }
  return {
    etat: { sig: state.sig, nodesSig: state.nodesSig,
            periodEnAttente: swipe && fingerprint !== state.sig ? period : false },
    reconstruire: false,
    recadrer: false,
    periode: false,
  };
}

/**
 * Tracking a node drag. `debut()` at each movement (pushes back the guard delay), `fin()` at
 * the end of the gesture, on pointerup/pointercancel/blur; if no end arrives, the guard
 * triggers it. `surFin` is called each time it returns to false: the deferred rebuild
 * happens right away.
 */
export function createSwipe({ garde: guard, minuterie: timer, surFin: onEnd }) {
  let isActive = false;
  let t = null;
  const end = () => {
    if (!isActive) return;
    isActive = false;
    timer.clearTimeout(t);
    t = null;
    if (onEnd) onEnd();
  };
  return {
    actif: () => isActive,
    debut() {
      isActive = true;
      timer.clearTimeout(t);
      t = timer.setTimeout(end, guard);
    },
    fin: end,
  };
}

// -- the discreet arrival ------------------------------------------------------------
//
// The user's request: when an element arrives, move only it. Measured before: a new session
// moved the 169 nodes of the scene, 124 px on average, and was born in the center, crossing
// to its place. Now already placed nodes stay pinned during relaxation; only new ones move,
// and the session or human end of a new line, seeded near their neighbors at bounded speed.
// A departure moves nobody.

/**
 * `rayon`: the seed distance from its neighbors (a link is 40); `vitesseMax`: the speed of a
 * node settling, in scene units per step (before friction): no jump, no crossing of the
 * scene.
 */
export const ARRIVAL = { rayon: 18, vitesseMax: 2.5 };
const GOLDEN_ANGLE = 2.399963229728653;

const done3 = (n) => !!n && Number.isFinite(n.x) && Number.isFinite(n.y) && Number.isFinite(n.z);

/**
 * What moves on a rebuild that is neither opening nor period change, and where new ones are
 * born. `noeuds`: `[{id, x, y, z, epingle, fil, depot}]` (`epingle`: hand placed or filed,
 * never moves; `fil`: a diamond; `depot`: that of a session, or null); `liens`: `[{a, b,
 * cle}]` (ids of both ends); `connus`: ids of the previous rebuild; `liensConnus`: its link
 * keys; `enCours`: ids still settling (they stay mobile). Mobile: new nodes (or without
 * position), the non-thread end of a new line between two placed nodes, those `enCours`;
 * never a pinned one. Seed of a new one: the barycenter of its already placed neighbors;
 * without placed neighbor, that of the placed sessions of its repository; else that of its
 * seeded neighbors, step by step; as a last resort the graph center. Each pushed `rayon` out
 * from the graph. Returns `{mobiles: Set, positions: Map(id -> {x, y, z})}`; nothing is
 * modified.
 */
export function arrivalPlan(nodeList, links, { connus: knownList, liensConnus: knownLinks = new Set(), enCours: inProgress = new Set(),
  rayon: radius = ARRIVAL.rayon } = {}) {
  const byId = new Map(nodeList.map((n) => [n.id, n]));
  const place = new Map(); // id -> {x, y, z}: placed, then seeded
  for (const n of nodeList) if (knownList && knownList.has(n.id) && done3(n)) place.set(n.id, { x: n.x, y: n.y, z: n.z });
  const movable = new Set();
  const newOnes = nodeList.filter((n) => !place.has(n.id)).map((n) => n.id);
  for (const id of newOnes) movable.add(id);
  for (const id of inProgress) if (byId.has(id) && !byId.get(id).epingle) movable.add(id);
  const neighbors = new Map(nodeList.map((n) => [n.id, []]));
  for (const l of links) {
    if (!neighbors.has(l.a) || !neighbors.has(l.b)) continue;
    neighbors.get(l.a).push(l.b);
    neighbors.get(l.b).push(l.a);
    if (knownLinks.has(l.cle) || !place.has(l.a) || !place.has(l.b)) continue;
    // a new line between two placed ones: move the end that is not a thread
    for (const id of [l.a, l.b]) {
      const n = byId.get(id);
      if (!n.fil && !n.epingle) movable.add(id);
    }
  }
  const positions = new Map();
  if (!place.size) return { mobiles: movable, positions }; // nothing placed: the full spread
  let cx = 0, cy = 0, cz = 0;
  for (const q of place.values()) { cx += q.x; cy += q.y; cz += q.z; }
  cx /= place.size; cy /= place.size; cz /= place.size;
  const seenOnes = new Map(); // rounded barycenter -> number of seeds already there
  const seed = (id, pts) => {
    let bx = 0, by = 0, bz = 0;
    for (const q of pts) { bx += q.x; by += q.y; bz += q.z; }
    bx /= pts.length; by /= pts.length; bz /= pts.length;
    const key = `${Math.round(bx)}|${Math.round(by)}`;
    const k = seenOnes.get(key) || 0;
    seenOnes.set(key, k + 1);
    let a = Math.atan2(by - cy, bx - cx);
    if (Math.hypot(bx - cx, by - cy) < 1e-6) a = 0;
    a += k * GOLDEN_ANGLE; // several seeded at the same spot: each its own direction
    const q = { x: bx + Math.cos(a) * radius, y: by + Math.sin(a) * radius, z: bz };
    positions.set(id, q);
    place.set(id, q);
  };
  // 1. near its already placed neighbors; 2. else near the placed sessions of its
  //    repository; 3. then, step by step, near seeded neighbors; as a last resort a single
  //    one at the center, and step by step resumes.
  const setOnes = new Set(place.keys());
  const neighborsIn = (id, ens) => neighbors.get(id).filter((v) => ens.has(v)).map((v) => place.get(v));
  const brothers = (id) => {
    const d = byId.get(id).depot;
    return d ? nodeList.filter((m) => m.depot === d && setOnes.has(m.id)).map((m) => place.get(m.id)) : [];
  };
  let remainder = [];
  for (const id of newOnes) {
    const pts = neighborsIn(id, setOnes);
    if (pts.length) seed(id, pts); else remainder.push(id);
  }
  remainder = remainder.filter((id) => {
    const pts = brothers(id);
    if (pts.length) { seed(id, pts); return false; }
    return true;
  });
  while (remainder.length) {
    const next = [];
    for (const id of remainder) {
      const pts = neighborsIn(id, place);
      if (pts.length) seed(id, pts); else next.push(id);
    }
    if (next.length === remainder.length) seed(next.shift(), [{ x: cx, y: cy, z: cz }]);
    remainder = next;
  }
  return { mobiles: movable, positions };
}

/**
 * Bounds the speed of a settling node: returns the factor to apply to `(vx, vy, vz)`, 1
 * under `max`.
 */
export function arrivalBrake(vx, vy, vz, max = ARRIVAL.vitesseMax) {
  const v = Math.hypot(vx, vy, vz);
  return v > max ? max / v : 1;
}

/** The ids present in `actuels` and unknown to `anciens` (a Set). */
export function newIds(oldOnes, currentOnes) {
  const out = new Set();
  for (const id of currentOnes) if (!oldOnes.has(id)) out.add(id);
  return out;
}

/**
 * Is at least one point out of frame? `points`: normalized screen coordinates ([-1, 1]
 * within frame; z > 1 = behind the camera). `marge` tightens the frame. Non-finite points
 * are ignored.
 */
export function outOfFrame(points, margin = 0) {
  const lim = 1 - margin;
  for (const p of points) {
    if (!Number.isFinite(p.x) || !Number.isFinite(p.y)) continue;
    if (Math.abs(p.x) > lim || Math.abs(p.y) > lim || p.z > 1) return true;
  }
  return false;
}

// -- the electrons ---------------------------------------------------------------------
//
// The user's decision: electrons travel on the session–thread lines, both ways: from the
// session to the thread when it sends, from the thread to the session when a message is
// delivered to it. "If I watch and a message left in the last three seconds, I see it": each
// electron makes a slow trip (dureeMs), a burst leaves as offset electrons (ecartMs) on the
// same line and direction. What follows is the scheduling; the scene only draws.

export const ELECTRONS = {
  dureeMs: 3200,        // one trip: visible at least ~3 s
  ecartMs: 650,         // between two electrons of one line, same direction
  attenteMaxMs: 15000,  // a burst does not spread beyond this
  parLienMax: 24,       // electrons en route or waiting per line and direction
  trainee: 4,           // trail points behind the electron
  pasTrainee: 0.035,    // their spacing, as a fraction of the trip
  memoire: 400,         // messages kept per thread (to count deliveries)
  relectureMs: 4000,    // debounce of the graph reread
  attenteTraitMs: 25000, // an electron waits for its line at most this long
};

/**
 * The light of electrons (the user wanted much more luminous). Everything is set here;
 * duration and scheduling are in ELECTRONS. Sizes in screen pixels (radii), opacities 0 to
 * 1.
 */
export const LIGHT = {
  coeurPx: 4,            // radius of the head core (before: 3, then 6; −1/3 at the user's
                         // request)
  coeurMinUnite: 1.75,   // core floor, in scene units (before: 1.6)
  coeurBlanc: 0.7,       // share of --text mixed into the core color (0: pure color)
  coeurOpacite: 1,       // opacity of the head core (before: 0.95)
  traineeCoeur: 0.9,     // core opacity at the first trail point (before: 0.44)
  traineeFondu: 0.6,     // share of that opacity lost by the tail
  traineeRetrait: 0.13,  // radius lost per trail point (before: 0.16)
  haloPx: 20,            // radius of the additive head glow (30 −1/3 at the user's request)
  haloMinUnite: 3.3,     // glow floor, in scene units
  haloOpacite: 0.95,     // intensity of the head glow
  haloTrainee: 0.7,      // glow intensity at the first trail point
  haloRetrait: 0.17,     // glow radius lost per trail point
  haloCoeur: 0.55,       // the heart of the glow gradient: share of the radius at full
                         // intensity
};

/** The look of point `k` (0: the head, 1..n: the trail, n = `trainee`). */
export function electronLook(k, trail) {
  const L = LIGHT;
  if (!k) return { coeurPx: L.coeurPx, opaciteCoeur: L.coeurOpacite, haloPx: L.haloPx, opaciteHalo: L.haloOpacite };
  const f = k / (trail + 1);
  return {
    coeurPx: L.coeurPx * (1 - L.traineeRetrait * k),
    opaciteCoeur: L.traineeCoeur * (1 - L.traineeFondu * f),
    haloPx: L.haloPx * (1 - L.haloRetrait * k),
    opaciteHalo: L.haloTrainee * (1 - f),
  };
}

/**
 * Tracking of deliveries: `base`, the last message known when the view opened (nothing
 * earlier is replayed); `credit`, per session and thread, the last message already counted
 * delivered; `msgs`, messages seen per thread ({id, qui}: `qui` identifies the author as
 * delivery identifies the session (the node), or null for a human).
 */
export function createDeliveries(base) {
  return { base, credit: new Map(), msgs: new Map() };
}

/** Keeps the arrived messages (`{id, thread_id, qui}`), bounded per thread. */
export function recordMessages(state, messageList) {
  for (const m of messageList) {
    let l = state.msgs.get(m.thread_id);
    if (!l) { l = []; state.msgs.set(m.thread_id, l); }
    l.push({ id: m.id, qui: m.qui });
    if (l.length > ELECTRONS.memoire) l.splice(0, l.length - ELECTRONS.memoire);
  }
}

/**
 * The deliveries (`{qui, thread_id, upto}`: the session's receipt in the thread advanced to
 * `upto`) that bring at least one message from another since the previous receipt: `[{qui,
 * thread_id, n}]`. A reread or late receipt returns nothing.
 */
export function recordDeliveries(state, deliveries) {
  const out = [];
  for (const x of deliveries) {
    const key = `${x.qui}|${x.thread_id}`;
    const before = state.credit.has(key) ? state.credit.get(key) : state.base;
    if (!(x.upto > before)) continue;
    state.credit.set(key, x.upto);
    const n = (state.msgs.get(x.thread_id) || [])
      .filter((m) => m.id > before && m.id <= x.upto && m.qui !== x.qui).length;
    if (n > 0) out.push({ qui: x.qui, thread_id: x.thread_id, n });
  }
  return out;
}

// A message arrived in a thread where a human takes part also goes back up to their node. A
// human has no thread receipt: the arrival of the message counts as delivery. They take part
// when the graph carries a line between them and the thread (they wrote there over the
// period, or are a mute member); their own message does not come back to them.

/**
 * The threads of each human, read from the graph lines (`__hum`, `__tid`): Map handle -> Set
 * of thread_id.
 */
export function humanParticipations(links) {
  const out = new Map();
  for (const l of links) {
    if (!l || !l.__hum || l.__tid == null) continue;
    if (!out.has(l.__hum)) out.set(l.__hum, new Set());
    out.get(l.__hum).add(l.__tid);
  }
  return out;
}

/**
 * The deliveries to humans (`{thread_id, auteur}`: `auteur`, the handle of the human who
 * wrote, else null): `[{hum, thread_id, n}]`, n messages of others than them in a thread
 * they take part in.
 */
export function humanDeliveries(messageList, participationList) {
  const account = new Map();
  for (const m of messageList) {
    for (const [hum, threads] of participationList) {
      if (!threads.has(m.thread_id) || m.auteur === hum) continue;
      const key = `${hum}|${m.thread_id}`;
      const x = account.get(key);
      if (x) x.n += 1; else account.set(key, { hum, thread_id: m.thread_id, n: 1 });
    }
  }
  return [...account.values()];
}

/**
 * The electron queue: `electrons` ({lien, sens, debut, ...}), and per line and direction the
 * start of the last scheduled.
 */
export function createQueue() {
  return { electrons: [], dernier: new Map() };
}

/**
 * Schedules an electron per event (`{lien, sens: 'envoi'|'livraison', fil?, ...}`: the rest
 * is kept as is): it leaves at `now`, or `ecartMs` after the previous of the same line and
 * direction, without exceeding `attenteMaxMs`; beyond `parLienMax` en route, the event
 * drops.
 *
 *  Two stages. Within a single call, a delivery of a thread that also has a send there only
 *  leaves when the first of those sends reaches the thread (its start + `dureeMs`); the
 *  maximum wait then counts from that arrival. A delivery without a send of its thread in
 *  the call leaves as before. Returns the queue.
 */
export function schedule(file, eventList, now) {
  const arrival = new Map(); // thread -> arrival of the first scheduled send
  const place = (e, floorValue) => {
    const key = `${e.lien}|${e.sens}`;
    const underway = file.electrons.filter((x) => x.lien === e.lien && x.sens === e.sens).length;
    if (underway >= ELECTRONS.parLienMax) return null;
    const previousEntry = file.dernier.has(key) ? file.dernier.get(key) + ELECTRONS.ecartMs : floorValue;
    const start = Math.min(Math.max(floorValue, previousEntry), floorValue + ELECTRONS.attenteMaxMs);
    file.dernier.set(key, start);
    const x = { ...e, debut: start };
    file.electrons.push(x);
    return x;
  };
  // sends first, then deliveries (distinct keys: direction included)
  const deliveries = [];
  for (const e of eventList) {
    if (e.sens === 'livraison') { deliveries.push(e); continue; }
    const x = place(e, now);
    if (x && e.fil != null) {
      const a = x.debut + ELECTRONS.dureeMs;
      if (!arrival.has(e.fil) || a < arrival.get(e.fil)) arrival.set(e.fil, a);
    }
  }
  for (const e of deliveries) place(e, e.fil != null && arrival.has(e.fil) ? arrival.get(e.fil) : now);
  return file;
}

const soften = (x) => (x < 0.5 ? 2 * x * x : 1 - 2 * (1 - x) * (1 - x));

/**
 * The electrons visible at `now`, and removal of finished trips. `p`: the position on the
 * line, 0 session side (source), 1 thread side (target): a send goes 0 to 1, a delivery 1 to
 * 0; `trainee`: the points behind it. In reduced motion: still in the middle, without trail.
 */
export function advance(file, now, { reduit: reduced = false } = {}) {
  file.electrons = file.electrons.filter((x) => now < x.debut + ELECTRONS.dureeMs);
  const out = [];
  for (const x of file.electrons) {
    if (now < x.debut) continue;
    const t = (now - x.debut) / ELECTRONS.dureeMs;
    const pos = (u) => { const q = soften(Math.max(0, Math.min(1, u))); return x.sens === 'livraison' ? 1 - q : q; };
    out.push({ ...x, p: reduced ? 0.5 : pos(t),
      trainee: reduced ? [] : Array.from({ length: ELECTRONS.trainee },
        (_, k) => pos(t - (k + 1) * ELECTRONS.pasTrainee)) });
  }
  return out;
}

// -- causal synchronization electron -> real lighting of a column ------------------
//
// Strict ground-truth rule: a column only lights up if the connector really confirms the
// model is working (`workingServer === true`; never optimistic lighting: if credit is
// gone or the turn does not start, the column must stay off). Only visual effect: if the
// server already knows the turn started while the delivery electron is still in flight to a
// session that was at rest, we wait for the electron to touch the column so as not to light
// it before the message arrives.

export const IMPACT_LEAD_MS = 220;

export function createIgnition() { return new Map(); }

export function recordDeliveryImpact(ignition, nodeId, departureMs, durationMs = ELECTRONS.dureeMs,
  { dejaAuTravail: alreadyWorking = false } = {}) {
  if (!nodeId || alreadyWorking) return;
  const retained = departureMs + durationMs - IMPACT_LEAD_MS;
  const previous = ignition.get(nodeId);
  ignition.set(nodeId, { retenuJusqua: previous ? Math.min(previous.retenuJusqua, retained) : retained });
}

export function workingSynced(ignition, nodeId, workingServer, nowMs) {
  if (!workingServer) {
    const e = nodeId ? ignition.get(nodeId) : null;
    if (e && nowMs >= e.retenuJusqua) ignition.delete(nodeId);
    return false;
  }
  const e = nodeId ? ignition.get(nodeId) : null;
  if (!e) return true;
  if (nowMs < e.retenuJusqua) return false;
  ignition.delete(nodeId);
  return true;
}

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

// -- the time strip ---------------------------------------------------------------
//
// Mockup chosen by the user: the graph alone, with a replayable strip at the bottom. The
// period gives a series per slice for each thread (`window.threads[].series`) and each line
// (`threads[].sessions[].series`, `threads[].humans[].series`): replay shows, at a past
// slice, the heat and state of threads, the heat of lines and the volume of each until then.
// Without a series per line (older server), only threads are replayed.

/** Do the lines carry their series? Otherwise replay is limited to threads. */
export function replayByStroke(threadList) {
  return (threadList || []).some((t) => (t.sessions || []).some((p) => Array.isArray(p.series))
    || (t.humans || []).some((p) => Array.isArray(p.series)));
}

/** The period messages per slice: the sum of thread series. */
export function histogram(threadList, buckets) {
  const out = new Array(Math.max(0, buckets | 0)).fill(0);
  for (const t of threadList || []) {
    (t.series || []).forEach((n, i) => { if (i < out.length) out[i] += n || 0; });
  }
  return out;
}

/**
 * The messages of a series up to slice `coupe` included (0: the series had not spoken yet at
 * that slice).
 */
export function volumeUpTo(series, cut) {
  let n = 0;
  for (let i = 0; i <= Math.min(cut, (series || []).length - 1); i++) n += series[i] || 0;
  return n;
}

/**
 * The level of a strip bar: 0 empty, then 1 to 3 by share of the maximum (above 45%, 75%),
 * as the mockup.
 */
export function barLevel(n, max) {
  if (!n || !max) return 0;
  const v = n / max;
  return v > 0.75 ? 3 : v > 0.45 ? 2 : 1;
}

/**
 * The replayed slice, bounded to the period; null (live) out of bounds or on the last slice,
 * which is now.
 */
export function cutBound(cut, buckets) {
  if (cut === null || cut === undefined || !Number.isFinite(cut) || buckets < 1) return null;
  const c = Math.max(0, Math.min(buckets - 1, Math.round(cut)));
  return c >= buckets - 1 ? null : c;
}

/** The slice under a point of the strip: `x` from 0 (start) to 1 (now). */
export function cutOfPoint(x, buckets) {
  if (buckets < 1 || !Number.isFinite(x)) return 0;
  return Math.max(0, Math.min(buckets - 1, Math.floor(Math.max(0, Math.min(1, x)) * buckets)));
}

/** The start of a slice, in ms (`sinceMilliseconds`: the start of the period). */
export function sliceStart(sinceMilliseconds, bucketMin, i) {
  return sinceMilliseconds + i * bucketMin * 60000;
}

// -- the start of the window --------------------------------------------------------
//
// The Network view slices are aligned on a fixed GRID: period start = now rounded down to
// the slice, minus the duration, to within one slice, that of the current one: the last,
// partial, contains now. The server does not return `since` for these periods (it would
// change at each slice change); the client recomputes it with the same rounding, on its
// corrected clock. Paris-day periods (30 days, since forever, anchored at midnight) keep
// their server `since`: it only moves on day change.

/**
 * The start of period `w`, in ms: the server's if there, else the grid: `nowStampMs` rounded to
 * `bucket_min`, minus the duration minus the current slice. Neither: NaN, the period is
 * unreadable.
 */
export function sinceWindow(w, nowStampMs) {
  // Some browsers only read 3 fraction digits (noyau.parse): the server's microseconds are
  // trimmed.
  const d = w && w.since ? Date.parse(String(w.since).replace(/(\.\d{3})\d+/, '$1')) : NaN;
  if (Number.isFinite(d)) return d;
  if (!w || !(w.bucket_min > 0) || !(w.buckets > 0)) return NaN;
  const pas = w.bucket_min * 60000;
  return Math.floor(nowStampMs / pas) * pas - (w.buckets - 1) * pas;
}

/**
 * The grid of live heat: the last 2 hours in 5 min slices, on the same fixed grid,
 * recomputed client side.
 */
export const RECENT_SLICES = 24;
export const RECENT_BUCKET_MIN = 5;

/** The start of the recent grid, in ms. */
export function sinceRecent(nowStampMs) {
  const pas = RECENT_BUCKET_MIN * 60000;
  return Math.floor(nowStampMs / pas) * pas - (RECENT_SLICES - 1) * pas;
}

// -- tokens under the strip --------------------------------------------------------
//
// Under the axis, mirroring messages: the tokens produced (output) by all sessions, per
// period slice. The measure comes from `/api/v3/activity/history`, which keeps only 7 days
// and does not cut beyond 60 min: a step dividing the slice is asked, then regrouped here.

export const HISTORY_MAX_MIN = 7 * 24 * 60;
export const HISTORY_STEP_MAX = 60;

/** The largest step (≤ 60 min) that divides the strip slice. */
export function historyStep(bucketMin) {
  const b = Math.max(1, bucketMin | 0);
  for (let p = Math.min(HISTORY_STEP_MAX, b); p > 1; p--) if (b % p === 0) return p;
  return 1;
}

/**
 * The history request for a period (`w`: `ov.window`, `nowMs`: the server instant):
 * `{since, step, tronquee}`, `tronquee` when the period exceeds what the measure keeps. Null
 * without readable period.
 */
export function queryTokens(w, nowMs) {
  if (!w || !(w.buckets > 0) || !(w.bucket_min > 0)) return null;
  const since = sinceWindow(w, nowMs);
  if (!Number.isFinite(since) || !Number.isFinite(nowMs)) return null;
  const periodMinutes = w.bucket_min >= 1440
    ? Math.ceil((nowMs - since) / 60000)
    : w.buckets * w.bucket_min;
  return {
    since: Math.max(1, Math.min(HISTORY_MAX_MIN, periodMinutes)),
    step: w.bucket_min >= 1440 ? HISTORY_STEP_MAX : historyStep(w.bucket_min),
    tronquee: periodMinutes > HISTORY_MAX_MIN,
  };
}

/** The Paris day number of an instant (days since 1970). */
export function parisDay(ms) {
  const [a, m, j] = parisDayKey(new Date(ms)).split('-').map(Number);
  return Math.round(Date.UTC(a, m - 1, j) / 86400000);
}

/**
 * Tokens produced per strip slice: the sum of the `output` of all sessions. A history slice
 * counts at its middle (the two reads do not have exactly the same "now"); 1440 min slices
 * are Paris days, like those of messages. `nowMs`: the server instant, for sliced periods
 * whose `since` is recomputed.
 */
export function tokensBySlice(hist, w, nowMs) {
  const n = Math.max(0, (w && w.buckets) | 0);
  const out = new Array(n).fill(0);
  const since = w ? sinceWindow(w, nowMs) : NaN;
  if (!n || !hist || !Number.isFinite(since)) return out;
  const halfStep = Math.max(1, hist.step_min | 0) * 30000;
  const parisTime = w.bucket_min >= 1440;
  const day0 = parisTime ? parisDay(since) : 0;
  for (const s of hist.sessions || []) {
    for (const t of s.slices || []) {
      const v = t.output || 0;
      const start = Date.parse(t.start);
      if (!v || !Number.isFinite(start)) continue;
      const middle = start + halfStep;
      const i = parisTime ? parisDay(middle) - day0
        : Math.floor((middle - since) / (w.bucket_min * 60000));
      if (i < 0) continue;
      out[Math.min(n - 1, i)] += v;
    }
  }
  return out;
}

/**
 * The token line of the strip title (`total`: already formatted, empty without tokens).
 */
export function tokensTitle(total, truncated) {
  if (!total) return '';
  return tp(truncated ? 'net.tokens_tip_trunc' : 'net.tokens_tip', { total });
}

/**
 * The reading step, in ms: the whole period in ~6 s, without going below 120 ms or above 350
 * ms per slice.
 */
export function readingStep(buckets) {
  return Math.max(120, Math.min(350, Math.round(6000 / Math.max(1, buckets))));
}

/**
 * The half-life of replayed heat: that of live (`tauMin`) at 3 h; over a longer period, at
 * least one slice, otherwise every thread would be cold between two 4 h slices.
 */
export function replayTau(bucketMin, tauMin) {
  return Math.max(tauMin, bucketMin);
}

/**
 * The heat of a series at slice `coupe` (0 cold, 1 burning): its messages up to this slice,
 * weighted by their age in slices. Same curve as live heat (`1 - exp(-sum / 2.5)`).
 */
export function heatAt(series, cut, bucketMin, tauMin) {
  if (!series || cut === null || cut === undefined) return 0;
  const tau = replayTau(bucketMin, tauMin);
  let sum = 0;
  for (let i = 0; i <= Math.min(cut, series.length - 1); i++) {
    if (series[i]) sum += series[i] * Math.exp(-((cut - i) * bucketMin) / tau);
  }
  return 1 - Math.exp(-sum / 2.5);
}

// -- the activity monitor ------------------------------------------------------------
//
// Mockup chosen by the user: below 900 px, an activity monitor replaces the 3D scene. It
// reads the same period: the series per line (`threads[].sessions[].series`,
// `threads[].humains[].series`), the `recents` counters, the `last3` of threads.

/**
 * The messages of a session (`{code}`) or a human (`{handle}`) per slice: the sum of its
 * line series. null if none of its lines carries a series (nothing to draw).
 */
export function actorSeries(threadList, buckets, who) {
  const out = new Array(Math.max(0, buckets | 0)).fill(0);
  let seen = false;
  for (const t of threadList || []) {
    for (const p of strokesOf(t, who)) {
      if (!Array.isArray(p.series)) continue;
      seen = true;
      p.series.forEach((n, i) => { if (i < out.length) out[i] += n || 0; });
    }
  }
  return seen ? out : null;
}

function strokesOf(t, who) {
  if (who.code) return (t.sessions || []).filter((p) => p.code === who.code);
  return (t.humans || []).filter((p) => p.handle === who.handle);
}

/**
 * The thread it writes in: the most recent messages, then over the period; null if it wrote
 * nowhere.
 */
export function mainThread(threadList, who) {
  let best = null;
  let key = null;
  for (const t of threadList || []) {
    for (const p of strokesOf(t, who)) {
      const c = [p.recent || 0, p.messages || 0];
      if (!key || c[0] > key[0] || (c[0] === key[0] && c[1] > key[1])) { best = t; key = c; }
    }
  }
  return best;
}

/** The index of the last slice that spoke, -1 otherwise. */
export function lastSlice(series) {
  for (let i = (series || []).length - 1; i >= 0; i--) if (series[i]) return i;
  return -1;
}

/**
 * The order of "Who is working": who wrote in the last minutes (most first), then who is
 * mid-turn, then the last slice they spoke, then the period volume.
 */
export function actorOrder(a, b) {
  return (b.recents || 0) - (a.recents || 0)
    || (b.occupe ? 1 : 0) - (a.occupe ? 1 : 0)
    || (b.derniere ?? -1) - (a.derniere ?? -1)
    || (b.messages || 0) - (a.messages || 0);
}

/**
 * "Where it heats up": threads from hottest to coldest (`heatOf`), then by recent
 * messages and volume. Returns a copy.
 */
export function classifyThreads(threadList, heatOf) {
  return (threadList || []).map((t) => ({ t, c: heatOf(t) || 0 }))
    .sort((x, y) => (y.c - x.c) || ((y.t.recent || 0) - (x.t.recent || 0))
      || ((y.t.messages || 0) - (x.t.messages || 0)))
    .map((x) => x.t);
}

/**
 * The notch of a heat (0 cold to 4 burning): the step of the `--scene-chaleur-0..4` ramp.
 */
export function heatLevel(T) {
  if (!Number.isFinite(T)) return 0;
  return Math.round(Math.max(0, Math.min(1, T)) * 4);
}

const moment = (iso) => Date.parse(String(iso || '').replace(/(\.\d{3})\d+/, '$1')) || 0;

/**
 * "Live": the last messages of all threads (their `last3`), most recent first, at most `n`:
 * `[{m, fil}]`.
 */
export function live(threadList, n) {
  const seenOnes = new Set();
  const out = [];
  for (const thread of threadList || []) {
    for (const m of thread.last3 || []) {
      if (seenOnes.has(m.id)) continue;
      seenOnes.add(m.id);
      out.push({ m, fil: thread, le: moment(m.created_at) });
    }
  }
  return out.sort((a, b) => b.le - a.le).slice(0, Math.max(0, n)).map(({ m, fil: thread }) => ({ m, fil: thread }));
}

const STOP_WORDS = new Set(['de', 'du', 'des', 'la', 'le', 'les', 'l', 'd', 'et', 'à', 'au', 'aux']);

/**
 * The initials of a name (the ring of "Who is working"): the first letter of the first two
 * words that count; a single word gives its first two letters.
 */
export function initials(name) {
  return baseInitials(name, { stopWords: STOP_WORDS });
}

/** A short age, in seconds: "< 1 min", "4 min", "2 h", "3 j". */
export function shortAge(s) {
  if (s === null || s === undefined || !Number.isFinite(s)) return '';
  if (s < 60) return '< 1 min';
  if (s < 3600) return `${Math.round(s / 60)} min`;
  if (s < 86400) return `${Math.round(s / 3600)} h`;
  return tp('net.age_days', { n: Math.round(s / 86400) });
}

const rounded = (x) => Math.round(x * 10) / 10;

/**
 * The pulse path of a series (SVG `d`), at the scale `max` common to rows: from the base
 * (`hauteur - 1`) to the top (0); '' without slice.
 */
export function pulsePath(series, max, width, height) {
  const s = series || [];
  if (!s.length) return '';
  const pts = s.length === 1 ? [s[0], s[0]] : s;
  const base = height - 1;
  return pts.map((v, i) => {
    const x = rounded((i * width) / (pts.length - 1));
    const y = rounded(max > 0 ? base * (1 - Math.min(1, (v || 0) / max)) : base);
    return `${i ? 'L' : 'M'}${x} ${y}`;
  }).join(' ');
}

/**
 * The slices marked under the histogram: the start, a third and two thirds of the period
 * (the end says "now").
 */
export function axisMarkers(buckets) {
  if (buckets < 1) return [];
  if (buckets < 3) return [0];
  return [0, Math.round(buckets / 3), Math.round((2 * buckets) / 3)];
}

// -- the liveliness of a thread ------------------------------------------------------
//
// The diamond followed the age of the last message, the lines the heat: two clocks, and a
// thread (67 messages in the hour) was "paused" 16 min after its last message while its
// lines were at the hottest. Now a single measure, liveliness V from 0 to 1, the stronger of
// recency and heat, both on the server clock. Its thresholds make the state (active, paused,
// off); the diamond (fill, sparkle) and line color follow it.

/**
 * The liveliness thresholds: active from `actif`, paused from `pause`, off below.
 */
export const LIVELINESS = { actif: 0.66, pause: 0.2 };

/**
 * The recency of a thread, from 1 (last message right now) to 0 (at `pauseMinimum`, and beyond):
 * piecewise linear, anchored on the two server thresholds: it passes the "active" threshold
 * at `activeMin`, so that a thread with a single message stays active as long as before (the
 * "recents" window and the diamond of the thread list), then goes straight down to 0 at
 * `pauseMinimum`. Alone, it pauses at `activeMin` and turns off around three quarters of
 * `pauseMinimum` (45 min on 10/60): heat keeps alive a thread that talked a lot. `ageMin` null:
 * never spoke, 0.
 */
export function recency(ageMinutes, activeMin = 10, pauseMinimum = 60) {
  if (ageMinutes === null || ageMinutes === undefined || !Number.isFinite(ageMinutes)) return 0;
  const a = Math.max(0, ageMinutes);
  if (a >= pauseMinimum) return 0;
  if (a <= activeMin) return 1 - (1 - LIVELINESS.actif) * (a / activeMin);
  return LIVELINESS.actif * (pauseMinimum - a) / (pauseMinimum - activeMin);
}

/**
 * The age (minutes) at which recency alone falls to the threshold `seuil`: what the legend
 * shows for a thread that said a single message.
 */
export function tierAge(threshold, activeMin = 10, pauseMinimum = 60) {
  if (threshold >= LIVELINESS.actif) return activeMin * (1 - threshold) / (1 - LIVELINESS.actif);
  return pauseMinimum - (threshold / LIVELINESS.actif) * (pauseMinimum - activeMin);
}

/** Liveliness: the stronger of recency and heat, bounded to [0, 1]. */
export function liveliness(rec, heat) {
  const v = Math.max(rec || 0, heat || 0);
  return Number.isFinite(v) ? Math.max(0, Math.min(1, v)) : 0;
}

/** The state of a thread, a threshold of its liveliness. */
export function livelinessState(V) {
  return V >= LIVELINESS.actif ? 'actif' : V >= LIVELINESS.pause ? 'pause' : 'eteint';
}

/**
 * The recency of a thread at slice `coupe` of the replay, to within a slice (like `etatA`):
 * the age of its last spoken slice until then.
 */
export function recencyAt(series, cut, bucketMin, activeMin = 10, pauseMinimum = 60) {
  if (!series || cut === null || cut === undefined) return 0;
  for (let i = Math.min(cut, series.length - 1); i >= 0; i--) {
    if (series[i]) return recency((cut - i) * bucketMin, activeMin, pauseMinimum);
  }
  return 0;
}

/**
 * The color of a line: live, the liveliness of its thread; in replay, a line carrying its
 * series keeps its own heat, capped by the liveliness of its thread (`propre` null: it has
 * none, takes the thread's).
 */
export function strokeTint(Vthread, own) {
  const v = Vthread || 0;
  return own === null || own === undefined ? v : Math.min(own, v);
}

/**
 * The dress of the diamond according to its liveliness: its state (the threshold, which
 * gives color and target radius), the sparkle of its edges (`opE`, from 0.7 to 1) and its
 * fill (`opF`, from 0 to 0.16; none once off). Same bounds as before at both ends,
 * continuous between.
 */
export function threadDressing(V) {
  const v = liveliness(V, 0);
  const state = livelinessState(v);
  return { etat: state, opE: 0.7 + 0.3 * v, opF: state === 'eteint' ? 0 : 0.16 * v };
}

// -- long periods -------------------------------------------------------------------
//
// The study (docs/etude-reseau-periodes-longues.md): over 30 days and "since forever", the
// separation of repository envelopes made the simulation diverge (C1); over 7 days, 438
// unreadable nodes (C2), all lines cold (C4), 88% of balls at the floor (C3). The remedies
// are here, pure; the scene only applies them. 3 h and 24 h do not change: the reduction
// only applies to long periods.

/** 7 days, 30 days and "since forever" (`window.h`: 168, 720, 0). */
export function longPeriod(w) {
  return !!w && (w.h === 0 || w.h >= 168);
}

/**
 * The separation of repository envelopes, bounded (C1): `k` per unit of overlap and alpha as
 * before, overlap counted at most `plafond` (like the pull of `organiser`), the total push
 * of a repository capped likewise, and cut beyond `maxDepots` or from 7 days.
 */
export const REPOS_SEPARATION = { k: 2.5, ecart: 36, plafond: 30, maxDepots: 8 };

/** Is the force applied? `h`: the period (window_h). */
export function separationOn(repoCount, h) {
  return repoCount <= REPOS_SEPARATION.maxDepots && !longPeriod({ h });
}

/**
 * Pushes apart overlapping envelopes: `groupes`, `[{cx, cy, cz, r, noeuds: [{vx, vy, vz}]}]`
 * (center and radius already computed). Each pair steps back along the axis of centers; the
 * smaller repository steps back more (weight 2·nb/(na+nb): two equal repositories as
 * before). Adds to speeds; returns nothing. `vue`: the camera viewing direction, unit
 * vector. Circles are drawn facing it: two repositories separated in depth still overlap on
 * screen. With `vue`, the gap is measured and pushed in the screen plane (the component
 * along the view is removed).
 */
export function separateRepos(groups, alpha, view = null) {
  const S = REPOS_SEPARATION;
  const dv = groups.map(() => [0, 0, 0]);
  for (let i = 0; i < groups.length; i++) {
    for (let j = i + 1; j < groups.length; j++) {
      const a = groups[i], b = groups[j];
      let dx = a.cx - b.cx, dy = a.cy - b.cy, dz = a.cz - b.cz;
      if (view) {
        const p = dx * view.x + dy * view.y + dz * view.z;
        dx -= p * view.x; dy -= p * view.y; dz -= p * view.z;
        // exactly one behind the other: a fixed side of the screen
        if (Math.hypot(dx, dy, dz) < 1e-6) { dx = view.y || 1; dy = -view.x; dz = 0; }
      }
      const d = Math.hypot(dx, dy, dz) || 1;
      const rec = a.r + b.r + S.ecart - d;
      if (!(rec > 0)) continue;
      const f = Math.min(rec, S.plafond) * S.k * alpha / d;
      const notAvailable = a.noeuds.length || 1, count = b.noeuds.length || 1;
      const wa = (2 * count) / (notAvailable + count), wb = (2 * notAvailable) / (notAvailable + count);
      dv[i][0] += dx * f * wa; dv[i][1] += dy * f * wa; dv[i][2] += dz * f * wa;
      dv[j][0] -= dx * f * wb; dv[j][1] -= dy * f * wb; dv[j][2] -= dz * f * wb;
    }
  }
  const max = S.plafond * S.k * alpha;
  groups.forEach((g, i) => {
    let [x, y, z] = dv[i];
    const nrm = Math.hypot(x, y, z);
    if (!nrm) return;
    if (nrm > max) { x *= max / nrm; y *= max / nrm; z *= max / nrm; }
    for (const n of g.noeuds) { n.vx += x; n.vy += y; n.vz += z; }
  });
}

// -- ended sessions -----------------------------------------------------------------
//
// The user said that if they stopped sessions, they should not be shown, which also means
// their threads are closed. Live, an ended session and its lines leave the scene; in replay,
// it stays as long as it lived at the replayed instant. Unreachable ones stay.

/**
 * Did an ended session live during `tranche` (`{debutMs, finMs}`)? Without dates (older
 * server), keep it, as before.
 */
function aliveDuring(s, { debutMs: startMs, finMs: endMs }) {
  const start = moment(s.started_at), end = moment(s.ended_at);
  if (!end) return true;
  return end > startMs && (!start || start < endMs);
}

/**
 * The window without its ended sessions: live (`tranche` null), all of them; in replay,
 * those that did not live during the replayed slice (`{debutMs, finMs}`). Their lines leave
 * with them (`threads[].sessions`, `members`); a thread losing all its visible participants
 * (neither session nor human, author or member) leaves too. `reduit` is not set: the
 * long-period reduction (`shrinkWindow`) comes after, and only sees ended ones alive at
 * the replayed instant. `w` is not modified.
 */
export function withoutTerminated(w, slice = null) {
  if (!w) return w;
  const sessions = w.sessions || [];
  const hidden = (s) => s.state === 'ended' && (!slice || !aliveDuring(s, slice));
  const parts = new Set(sessions.filter(hidden).map((s) => s.code));
  if (!parts.size) return w;
  const threads = [];
  for (const t of w.threads || []) {
    const ts = (t.sessions || []).filter((p) => !parts.has(p.code));
    const members = (t.members || []).filter((c) => !parts.has(c));
    const lost = ts.length < (t.sessions || []).length || members.length < (t.members || []).length;
    if (lost && !ts.length && !members.length && !(t.humans || []).length && !(t.human_members || []).length) continue;
    threads.push(lost ? { ...t, sessions: ts, members: members } : t);
  }
  const guards = new Set(threads.map((t) => t.id));
  const humans = (w.humans || []).map((x) => ({ ...x,
    threads: (x.threads || []).filter((p) => guards.has(p.thread_id)) }));
  return { ...w, sessions: sessions.filter((s) => !parts.has(s.code)), threads: threads, humans: humans };
}

/**
 * The window without its closed threads (the user wanted explicitly closed threads no longer
 * shown). Live (`tranche` null) only: a closed thread, mute or not, is no longer drawn; in
 * replay, it stays: it was open at the replayed instant, or history would lose its threads.
 * A session holding only closed threads (participant or member, at least one thread and all
 * closed) leaves with them, unless it is working (`travaillent`: the set of its codes); a
 * session without a thread over the period stays, as before. Humans stay: only their lines
 * to departed threads go. `w` is not modified; without a closed thread, it comes back as is.
 */
export function withoutClosedThreads(w, workingOnes = new Set(), slice = null) {
  if (!w || slice) return w;
  const closed = (t) => t.state !== 'open';
  const wires = w.threads || [];
  if (!wires.some(closed)) return w;
  const openOnes = new Set(), closedOnes = new Set();   // session codes, according to the thread holding
                                                     // them
  for (const t of wires) {
    const target = closed(t) ? closedOnes : openOnes;
    for (const p of t.sessions || []) target.add(p.code);
    for (const c of t.members || []) target.add(c);
  }
  const parts = new Set([...closedOnes].filter((c) => !openOnes.has(c) && !workingOnes.has(c)));
  const threads = [];
  for (const t of wires) {
    if (closed(t)) continue;
    const ts = (t.sessions || []).filter((p) => !parts.has(p.code));
    const members = (t.members || []).filter((c) => !parts.has(c));
    const lost = ts.length < (t.sessions || []).length || members.length < (t.members || []).length;
    threads.push(lost ? { ...t, sessions: ts, members: members } : t);
  }
  const guards = new Set(threads.map((t) => t.id));
  const humans = (w.humans || []).map((x) => ({ ...x,
    threads: (x.threads || []).filter((p) => guards.has(p.thread_id)) }));
  return { ...w, sessions: (w.sessions || []).filter((s) => !parts.has(s.code)), threads: threads, humans: humans };
}

/**
 * The entries of `thread.sessions` that should have a line drawn to the thread.
 * Live (`isReplay` false): only current participants (`member !== false`, so a session
 * that left via `agora leave` or ended has no line, while legacy fixtures without
 * `member` stay linked). In replay (`isReplay` true): all historical speakers stay linked.
 */
export function drawnThreadSessions(thread, isReplay = false) {
  const raw = (thread && thread.sessions) || [];
  if (isReplay) return raw;
  return raw.filter((p) => p && p.member !== false);
}

/**
 * Number of drawn threads linked to `session` in the current scene (`threads`).
 * Falls back to `(session.threads || []).length` when `threads` is absent.
 * Live (`isReplay` false): excludes threads the session has left (`member === false`);
 * replay (`isReplay` true): counts historical speakers too.
 */
export function drawnSessionThreadCount(session, threads, isReplay = false) {
  if (!session) return 0;
  if (!Array.isArray(threads)) return (session.threads || []).length;
  const code = session.code;
  if (!code) return 0;
  let count = 0;
  for (const t of threads) {
    if (!t) continue;
    if (drawnThreadSessions(t, isReplay).some((p) => p.code === code)
      || (t.members || []).includes(code)) {
      count += 1;
    }
  }
  return count;
}

/**
 * Slice `coupe` of the period in instants (ms): `{debutMs, finMs}`; null live. The period
 * start: the server `since` (30 days and "since forever", anchored at midnight); without it
 * (grids no longer return it), the grid recomputed at `nowStampMs` (the replay of ended ones had
 * gone out on these periods).
 */
export function replaySlice(w, cut, nowStampMs = NaN) {
  if (!w || cut === null || cut === undefined) return null;
  const since = w.since ? moment(w.since) : sinceWindow(w, nowStampMs);
  if (!Number.isFinite(since) || !since || !w.bucket_min) return null;
  const startMs = since + cut * w.bucket_min * MIN_MS;
  return { debutMs: startMs, finMs: startMs + w.bucket_min * MIN_MS };
}

/**
 * The sessions of a list (the Sessions drawer, "Who is working"; the user said "yes,
 * everywhere"): by default without ended ones, unreachable ones stay; in replay (`tranche`),
 * those alive at the replayed slice stay (the scene rule); `tout` (the "show ended" filter)
 * returns them all. Returns `{sessions, cachees}`: those to show, and how many the filter
 * would bring back (its count N). `w` is not modified.
 */
export function listedSessions(w, slice = null, everyOne = false) {
  const allOnes = (w && w.sessions) || [];
  if (everyOne) return { sessions: allOnes, cachees: 0 };
  const aliveOne = (s) => s.state !== 'ended' || (slice ? aliveDuring(s, slice) : false);
  if (allOnes.every(aliveOne)) return { sessions: allOnes, cachees: 0 };
  const sessions = allOnes.filter(aliveOne);
  return { sessions, cachees: allOnes.length - sessions.length };
}

/**
 * Aggregation of long periods (C2): `maxFils`, the threads kept by volume; those where a
 * live session spoke and those that spoke in the last minutes are added.
 */
export const AGGREGATION = { maxFils: 40 };

/**
 * The window the scene draws. 3 h and 24 h: `w` itself. 7 days and more: ended sessions of
 * one repository (at least two) become one ball "N ended" (`agrege: {n, codes}`, their lines
 * added up), live ones stay one by one; threads are limited (`AGREGATION`); an ended one
 * with no line left leaves the scene; a human keeps their lines to drawn threads. `reduit`
 * says what is drawn. Counters (`counts`) and other fields stay the server's. `w` is not
 * modified.
 */
export function shrinkWindow(w, { maxFils: maxThreads = AGGREGATION.maxFils } = {}) {
  if (!longPeriod(w)) return w;
  const sessions = w.sessions || [];
  const threadList = w.threads || [];
  const liveCodes = new Set(sessions.filter((s) => s.state !== 'ended').map((s) => s.code));
  const byRepo = new Map();
  for (const s of sessions) {
    if (s.state !== 'ended') continue;
    const k = s.repo || '';
    if (!byRepo.has(k)) byRepo.set(k, []);
    byRepo.get(k).push(s);
  }
  const toward = new Map();     // code of an ended one -> code of its ball
  const balls = [];
  for (const [k, list] of byRepo) {
    if (list.length < 2) continue;
    const p = list[0];
    const brief = k ? (String(k).split('/').filter(Boolean).pop() || k) : '';
    const code = `terminees:${k || 'aucun'}`;
    const name = `${tp('net.agg_ended', { n: list.length })}${brief ? ` · ${brief}` : ''}`;
    const handoff = [];
    for (const s of list) { toward.set(s.code, code); handoff.push(s.code, ...(s.handoff_codes || [])); }
    balls.push({
      session_id: null, code, chain: code, role: name, name: name,
      agent_handle: `terminees@${k || 'aucun'}`, agent_name: tp('ss.filter_ended'), agent_type: p.agent_type,
      repo: p.repo, color_slot: p.color_slot, color_hex: p.color_hex ?? null, liaisons: [], state: 'ended',
      presence: null, presence_note: null, metrics: null, model: null, warning: null,
      wake_mode: null, last_pulse_at: null, waiting_until: null, last_seen_at: null, push_paused_at: null,
      messages: list.reduce((a, s) => a + (s.messages || 0), 0),
      recent: list.reduce((a, s) => a + (s.recent || 0), 0),
      threads: [], handed_off: 0, handoff_codes: handoff,
      agrege: { n: list.length, codes: list.map((s) => s.code) },
    });
  }
  const guard = new Set(threadList.slice().sort((a, b) => (b.messages || 0) - (a.messages || 0))
    .slice(0, Math.max(0, maxThreads)).map((t) => t.id));
  for (const t of threadList) {
    if ((t.recent || 0) > 0 || (t.sessions || []).some((p) => liveCodes.has(p.code))) guard.add(t.id);
  }
  const threads = [];
  for (const t of threadList) {
    if (!guard.has(t.id)) continue;
    const par = new Map();
    for (const p of t.sessions || []) {
      const c = toward.get(p.code);
      if (!c) { par.set(p.code, p); continue; }
      let q = par.get(c);
      if (!q) { q = { code: c, messages: 0, recent: 0, series: null }; par.set(c, q); }
      q.messages += p.messages || 0;
      q.recent += p.recent || 0;
      if (typeof p.member === 'boolean') {
        q.member = q.member === true || p.member;
      }
      if (Array.isArray(p.series)) {
        if (!q.series) q.series = new Array(p.series.length).fill(0);
        p.series.forEach((v, i) => { q.series[i] = (q.series[i] || 0) + (v || 0); });
      }
    }
    const members = [...new Set((t.members || []).map((c) => toward.get(c) || c))].filter((c) => !par.has(c));
    threads.push({ ...t, sessions: [...par.values()], members: members });
  }
  const linked = new Set();
  for (const t of threads) {
    for (const p of t.sessions) linked.add(p.code);
    for (const c of t.members) linked.add(c);
  }
  for (const b of balls) {
    b.threads = threads.map((t) => {
      const p = t.sessions.find((x) => x.code === b.code);
      return p ? { thread_id: t.id, messages: p.messages } : null;
    }).filter(Boolean).sort((x, y) => (y.messages - x.messages) || (x.thread_id - y.thread_id));
  }
  const keptOnes = sessions.filter((s) => s.state !== 'ended' || (!toward.has(s.code) && linked.has(s.code)));
  const aggregated = balls.filter((b) => linked.has(b.code));
  const humans = (w.humans || []).map((x) => ({ ...x,
    threads: (x.threads || []).filter((p) => guard.has(p.thread_id)) }));
  return {
    ...w, sessions: [...keptOnes, ...aggregated], threads: threads, humans: humans,
    // guests, like humans
    guests: (w.guests || []).map((x) => ({ ...x,
      threads: (x.threads || []).filter((p) => guard.has(p.thread_id)) })),
    reduit: { fils: threads.length, filsTotal: (w.counts && w.counts.threads) ?? threadList.length,
      sessions: keptOnes.length + aggregated.length, sessionsTotal: sessions.length, agregees: aggregated.length },
  };
}

// Live heat (C4). Over 3 h (5 min slices), the usual formula: each slice counts at its
// middle. Beyond, the middle of a 4 h or one-day slice says nothing about "now" (7 days: all
// cold; 30 days: before noon, all burning). There, recent messages (`recents`, the last
// `recentsMin` minutes) count at the earliest at recentsMin/2, the last message
// (`derniereMs`) at its time, and the rest at the middle of what had elapsed of its slice
// before them: one thread has over 24 h, 7 days and 30 days the heat it has over 3 h.
export const FINE_HEAT_MIN = 5;
const MIN_MS = 60000;

/** Midnight (Paris time) of the day of instant `ms`. */
export function parisDayStart(ms) {
  const p = parisParts(new Date(ms));
  const h = Number(p.hour), m = Number(p.minute), s = Number(p.second);
  return ms - (((h * 60) + m) * 60 + s) * 1000 - (ms % 1000);
}

/**
 * The bounds [start, end] of slice `i`, the end brought back to now; in Paris days, the last
 * slice is today (to within an hour at time changes).
 */
function sliceBounds(w, i, sinceMilliseconds, nowMs) {
  const b = w.bucket_min * MIN_MS;
  const start = w.bucket_min >= 1440
    ? parisDayStart(nowMs) - (w.buckets - 1 - i) * 1440 * MIN_MS
    : sinceMilliseconds + i * b;
  return [start, Math.min(start + b, nowMs)];
}

/**
 * The live heat of a series (0 cold, 1 burning) at `nowMs` (server clock), same curve as
 * always (`1 - exp(-sum / 2.5)`, constant `tauMin`). Beyond 3 h: `recente` (`{since,
 * bucket_min, series}`, the thread messages of the last 2 hours in 5 min slices, served by
 * the server) counts as over 3 h, the rest of the period at the middle of what had elapsed
 * of its slice before it. Without it (older server): `instants`, times (ms) of the last
 * known messages (its `last3`), else `derniereMs` (its `last_activity_at`), at their time;
 * `recents`, its messages of the last `recentsMin` minutes, at the middle of their window.
 */
/**
 * A timestamp in ms: already ms (recomputed client side), or the server's ISO string
 * (microseconds included).
 */
const enMs = (x) => (typeof x === 'number' ? x
  : Date.parse(String(x || '').replace(/(\.\d{3})\d+/, '$1')));

export function liveHeat(series, w, nowMs, tauMin,
  { recents: recentOnes = 0, recentsMin: recentMin = 10, derniereMs: lastMs = null, instants: moments = null, recente: recentOne = null } = {}) {
  if (!series || !w || !w.bucket_min) return 0;
  // `since` of sliced periods is recomputed from the grid (the server no longer returns it);
  // the last, partial slice contains now (the negative age of its middle is bounded to 0
  // below).
  const since = sinceWindow(w, nowMs);
  if (!Number.isFinite(since) || !Number.isFinite(nowMs)) return 0;
  const age = (t) => Math.max(0, (nowMs - t) / MIN_MS);
  const inMiddle = (s, start, stepMin) => {
    let x = 0;
    s.forEach((n, i) => { if (n) x += n * Math.exp(-age(start + (i + 0.5) * stepMin * MIN_MS) / tauMin); });
    return x;
  };
  if (w.bucket_min <= FINE_HEAT_MIN) return 1 - Math.exp(-inMiddle(series, since, w.bucket_min) / 2.5);
  const total = series.reduce((a, v) => a + (v || 0), 0);
  const rSince = recentOne && Array.isArray(recentOne.series) && recentOne.bucket_min > 0
    ? enMs(recentOne.since) : NaN;
  if (Number.isFinite(rSince)) {
    const n = recentOne.series.reduce((a, v) => a + (v || 0), 0);
    const sum = inMiddle(recentOne.series, rSince, recentOne.bucket_min)
      + periodLeft(series, w, since, nowMs, Math.min(n, total), rSince, age, tauMin);
    return 1 - Math.exp(-sum / 2.5);
  }
  let sum = 0;
  const knownList = (moments && moments.length ? moments : [lastMs])
    .filter((t) => Number.isFinite(t) && t <= nowMs && t >= since)
    .sort((a, b) => b - a).slice(0, total);
  const recentCount = Math.min(Math.max(0, Math.floor(recentOnes) || 0), total);
  for (const t of knownList) sum += Math.exp(-age(t) / tauMin);
  // recents beyond the dated messages: between the start of the recent window and the oldest
  // dated one
  const undated = Math.max(0, recentCount - knownList.length);
  const oldest = knownList.length ? knownList[knownList.length - 1] : nowMs;
  if (undated) sum += undated * Math.exp(-age((nowMs - recentMin * MIN_MS + oldest) / 2) / tauMin);
  const bound = undated ? nowMs - recentMin * MIN_MS : oldest;
  sum += periodLeft(series, w, since, nowMs, knownList.length + undated, bound, age, tauMin);
  return 1 - Math.exp(-sum / 2.5);
}

/**
 * The period messages not already counted (`alreadyCounted`, the most recent, removed from the
 * last slices): each at the middle of what had elapsed of its slice before `borne` (the
 * oldest already counted).
 */
function periodLeft(series, w, since, nowMs, alreadyCounted, bound, age, tauMin) {
  let sum = 0;
  let remaining = alreadyCounted;
  for (let i = series.length - 1; i >= 0; i--) {
    let n = series[i] || 0;
    if (!n) continue;
    const k = Math.min(n, remaining);
    n -= k; remaining -= k;
    if (!n) continue;
    const [start, end] = sliceBounds(w, i, since, nowMs);
    const top = Math.max(start, Math.min(end, bound));
    sum += n * Math.exp(-age((start + top) / 2) / tauMin);
  }
  return sum;
}

/**
 * The size scale (C3): the largest volume of sessions and threads. The human no longer
 * counts (they write in all threads: over 7 days they set the scale, and 88% of sessions
 * fell to the floor), nor does a "N ended" ball; their size is capped at this scale.
 */
export function sizeScale({ sessions = [], threads: threadList = [] } = {}) {
  let m = 1;
  for (const s of sessions) if (!s.agrege) m = Math.max(m, s.messages || 0);
  for (const t of threadList) m = Math.max(m, t.messages || 0);
  return m;
}

/**
 * The share of a volume on the scale, 0 to 1: square root (3 h, 24 h, as before), logarithm
 * on long periods.
 */
export function relativeSize(v, nmax, log) {
  const m = nmax > 0 ? nmax : 1;
  const x = Math.max(0, v || 0);
  return Math.min(1, log ? Math.log1p(x) / Math.log1p(m) : Math.sqrt(x / m));
}

/**
 * The armed wake-up of a thread (`next_wakeup` with its time set): what the scene shows —
 * the clock and time in its label, its line in the hover tooltip, and the boosted
 * placement of that label when labels are de-overlapped. Null when the thread has none, or
 * its time is unset.
 */
export function armedWakeup(t) {
  const pr = t && t.next_wakeup;
  return pr && pr.at ? pr : null;
}

/**
 * The placement priority of a G5 label, lowest first: the guarded (a human, the hovered
 * node), working sessions, active threads, then armed wake-ups, other threads, and sessions
 * at rest. An armed wake-up must not lose its label to an idle thread: its clock and time
 * read before them.
 */
export function labelRankG5({ guard = false, working = false, active = false, armed = false,
  thread = false } = {}) {
  return guard ? 0 : working ? 1 : active ? 2 : armed ? 3 : thread ? 4 : 5;
}

/**
 * Labels always shown on a long period: humans, what lives (`vivant`), and the `max` largest
 * (`poids`); others on hover. `noeuds`: `[{id, humain, vivant, poids}]`. Returns a Set of
 * ids.
 */
export function permanentTags(nodeList, max = 25) {
  const out = new Set();
  const remainder = [];
  for (const n of nodeList) {
    if (n.humain || n.vivant) out.add(n.id);
    else remainder.push(n);
  }
  remainder.sort((a, b) => (b.poids || 0) - (a.poids || 0)).slice(0, Math.max(0, max)).forEach((n) => out.add(n.id));
  return out;
}

/**
 * The name of a repository above its envelope: on a long period, only from 3 nodes.
 */
export function visibleRepoName(nodeCount, long) {
  return !long || nodeCount >= 3;
}

/**
 * The strip series: the server total series (`window.series`, all threads of the period) if
 * it has the right length; else the sum of the series of served threads (older server).
 */
export function timelineSeries(w) {
  if (!w) return [];
  if (Array.isArray(w.series) && w.series.length === w.buckets) return w.series.slice();
  return histogram(w.threads, w.buckets);
}

/**
 * The counter of the period threads, "21 open · 39 closed" (the scene does not draw closed
 * ones). `total`: threads that spoke; `ouverts`: those still open; `dessines`: those of the
 * scene, said in addition when open ones are missing (long period, threads whose sessions
 * have all ended).
 */
export function openClosedText(total, openList, drawn) {
  const closedList = Math.max(0, total - openList);
  const chunkList = [tn('net.open', openList)];
  if (closedList) chunkList.push(tn('net.closed', closedList));
  if (drawn < openList) chunkList.push(tn('net.drawn', drawn));
  return chunkList.join(' · ');
}

/**
 * "52 drawn" when the scene shows fewer threads than the period has; '' otherwise.
 */
export function drawnText(total, drawn) {
  if (!(drawn < total)) return '';
  return tn('net.drawn', drawn);
}

// -- The "Reframe" button -------------------------------------------------------
// The user said "Reframe shrinks the view". The old framing took the worst of the four
// edges, nodes alone plus a fixed margin: labels did not count, depth pushed the camera
// back. Redone: the on-screen box of the real content (each node at its drawn size, each
// label that would be read, each repository name) fills `CADRAGE.vise` of the useful zone
// (the panel minus the bars on it) in its limiting dimension, and is centered on this zone.

export const FRAMING = { vise: 0.88, passes: 10 };

/**
 * The on-screen box of the content: `elements` `[{x, y, r, w, h, etiquette, prioritaire,
 * d}]` in px (`x`, `y` the projected node center, `r` its drawn radius; `w`, `h` its label
 * size, anchored bottom-center 6 px above the node; `etiquette` true if it shows at this
 * framing; `prioritaire` a human's label; `d` the distance to camera). Like the scene
 * (`resolveEtiquettes`), labels are reframed within the panel `l` × `h`, then the human and
 * the closest pass first and mask those they overlap. A read label counts in the box at its
 * raw place (without the edge stop). `noms` `[{x, y, w, h}]`: repository names, anchored
 * bottom-center at the top of their envelope, never masked (the scene makes them move down),
 * they always count, brought as close as possible to the content (see below). Returns `{x0,
 * x1, y0, y1, lues}`; null with nothing to frame.
 */
export function framingBox(elementList, l, h, names = []) {
  const els = (elementList || []).filter((e) => e && Number.isFinite(e.x) && Number.isFinite(e.y));
  const nms = (names || []).filter((e) => e && Number.isFinite(e.x) && Number.isFinite(e.y) && e.w > 0 && e.h > 0);
  if (!els.length && !nms.length) return null;
  let x0 = Infinity, x1 = -Infinity, y0 = Infinity, y1 = -Infinity;
  for (const e of els) {
    const r = Math.max(0, e.r || 0);
    x0 = Math.min(x0, e.x - r); x1 = Math.max(x1, e.x + r);
    y0 = Math.min(y0, e.y - r); y1 = Math.max(y1, e.y + r);
  }
  const margin = 4;
  const order = els.filter((e) => e.etiquette && e.w > 0 && e.h > 0)
    .sort((a, b) => ((b.prioritaire ? 1 : 0) - (a.prioritaire ? 1 : 0)) || ((a.d || 0) - (b.d || 0)));
  const placed = [];
  let readOnes = 0;
  for (const e of order) {
    const yb = e.y - Math.max(0, e.r || 0) - 6;
    const cx = e.w + margin * 2 > l ? l / 2 : Math.min(Math.max(e.x, e.w / 2 + margin), l - e.w / 2 - margin);
    const cy = Math.min(Math.max(yb, e.h + margin), h - margin);
    const bx = { g: cx - e.w / 2, d: cx + e.w / 2, h: cy - e.h, b: cy };
    const keyStroke = placed.some((q) => !(bx.d < q.g || bx.g > q.d || bx.b < q.h || bx.h > q.b));
    if (keyStroke && !e.prioritaire) continue;
    placed.push(bx);
    readOnes += 1;
    x0 = Math.min(x0, e.x - e.w / 2); x1 = Math.max(x1, e.x + e.w / 2); y0 = Math.min(y0, yb - e.h);
  }
  // Repository names, after: the top of the envelope of a scattered repository (sessions in
  // the four corners, the ring around everything) is far above the content; counted there,
  // it would push the camera back for a name. So a name counts at most stuck above the
  // content (the scene keeps it in the useful zone, `majEnveloppes`).
  const content = Number.isFinite(y0);
  for (const e of nms) {
    const yb = content ? Math.min(Math.max(e.y, y0), y1) : e.y;
    const xc = content ? Math.min(Math.max(e.x, x0), x1) : e.x;
    x0 = Math.min(x0, xc - e.w / 2); x1 = Math.max(x1, xc + e.w / 2);
    y0 = Math.min(y0, yb - e.h); y1 = Math.max(y1, yb);
  }
  return { x0, x1, y0, y1, lues: readOnes };
}

/**
 * What the bars laid on the scene (tools, period, strip, counters) take from the panel `l` ×
 * `h`: `rects` `[{x0, y0, x1, y1}]` in panel px. A bar of the top half trims it from the
 * top, one of the bottom half from the bottom; those not touching it, or empty, do not
 * count. Returns `{haut, bas}` (px).
 */
export function zoneMargins(rectList, l, h) {
  let top = 0, bottom = 0;
  for (const q of rectList || []) {
    if (!q || !(q.x1 > q.x0 && q.y1 > q.y0)) continue;
    if (q.x1 <= 0 || q.x0 >= l || q.y1 <= 0 || q.y0 >= h) continue;
    if ((q.y0 + q.y1) / 2 < h / 2) top = Math.max(top, Math.min(h, q.y1));
    else bottom = Math.max(bottom, h - Math.max(0, q.y0));
  }
  return { haut: top, bas: bottom };
}

/**
 * What must change so that `boite` (px) fills `vise` of the useful zone in its limiting
 * dimension, centered on it: the zone is the panel `l` × `h` minus `marges` `{haut, bas}`
 * (the bars on it, `zoneMargins`; they never leave it less than a third of its height).
 * Returns `echelle` (> 1: the box is too big, step back by that much) and `dx`, `dy`, the
 * offset (px) of its center to that of the zone.
 */
export function framingCorrection(box, l, h, targeted = FRAMING.vise, margins = null) {
  if (!box || !(l > 0 && h > 0)) return { echelle: 1, dx: 0, dy: 0 };
  let top = Math.max(0, (margins && margins.haut) || 0), bottom = Math.max(0, (margins && margins.bas) || 0);
  if (h - top - bottom < h / 3) { const k = (h * 2 / 3) / (top + bottom); top *= k; bottom *= k; }
  const hz = h - top - bottom;
  const lb = Math.max(1, box.x1 - box.x0), hb = Math.max(1, box.y1 - box.y0);
  return { echelle: Math.max(lb / (l * targeted), hb / (hz * targeted)),
    dx: (box.x0 + box.x1) / 2 - l / 2, dy: (box.y0 + box.y1) / 2 - (top + hz / 2) };
}

// -- the identity of a session in the scene ---------------------------------------
//
// The user wants to recognize at a glance a session's tool, account and machine. The icon
// says the tool, the ring the paying account, the letter the machine. A working session has
// its card.

/**
 * The tool of a session, as the icon draws it: `claude` (Claude Code), `cursor` (Cursor),
 * `zcode` (ZCode), `codex` (Codex), or `autre`: the `icone` of the tool sheet.
 */
export function toolOf(agentKind) {
  const f = Object.hasOwn(TOOLS, agentKind) ? TOOLS[agentKind] : null;
  return (f && f.icone) || 'autre';
}

/**
 * The account running a session, from its tool and model: `claude` (Claude subscription),
 * `glm` (GLM Coding Plan: ZCode, or a GLM model), `groupe` (Cursor, team account), `openai`
 * (Codex: ChatGPT account or API key), `google` (Gemini: Google AI Ultra subscription),
 * `autre`.
 */
export function accountOf(agentKind, model) {
  if (/^glm/i.test(String(model || ''))) return 'glm';
  const f = Object.hasOwn(TOOLS, agentKind) ? TOOLS[agentKind] : null;
  return (f && f.compte) || ICONS[toolOf(agentKind)].compte;
}

/** The machine of a session: the part after the last `@` of its handle. */
export function machineOf(handle) {
  const s = String(handle || '');
  const i = s.lastIndexOf('@');
  return i >= 0 && i < s.length - 1 ? s.slice(i + 1) : '';
}

// -- the "Islands" rendering ------------------------------------------------
//
// Mockup validated by the user: a fixed view next to the graph: one island per machine,
// sized by its number of sessions, repositories as clusters inside; a "Humans" band above;
// each thread in the middle of the sessions and humans speaking in it (even linking two
// islands).

export const ISLETS = { hauteur: 440, bande: 64, ecart: 18, marge: 26, titre: 30, air: 14 };

/**
 * The island layout, in world units, centered on 0, y upward. `sessions` [{id, machine,
 * depot, r}], `humains` [{id, r}], `fils` [{id, r, membres: [ids]}], `format` = width /
 * height of the panel. Returns `{positions: Map id -> {x, y}, cadres: [{type, nom, n, x0,
 * y0, x1, y1}]}` (type `machine` or `humains`). Deterministic: same input, same view.
 */
export function layoutIslets({ sessions = [], humains: humans = [], fils: threads = [] }, format = 2) {
  const C = ISLETS;
  const H = C.hauteur, W = Math.max(H, H * (Number.isFinite(format) && format > 0 ? format : 2));
  const top = H / 2, left = -W / 2;
  const positions = new Map(), frames = [];
  let yIlots = top;
  if (humans.length) {
    const b = { type: 'humains', nom: tp('net.humans_title'), n: humans.length,
      x0: left, x1: left + W, y1: top, y0: top - C.bande };
    frames.push(b);
    humans.forEach((x, i) => positions.set(x.id, {
      x: (b.x0 + b.x1) / 2 + (i - (humans.length - 1) / 2) * 90, y: (b.y0 + b.y1) / 2 - 4 }));
    yIlots = b.y0 - C.ecart;
  }
  const bottom = -top;
  const byMachine = new Map();
  for (const s of sessions) {
    const m = s.machine || '?';
    if (!byMachine.has(m)) byMachine.set(m, []);
    byMachine.get(m).push(s);
  }
  const machineList = [...byMachine.entries()].sort((a, b) => b[1].length - a[1].length || (a[0] < b[0] ? -1 : 1));
  const total = sessions.length || 1;
  const boxes = [];
  if (machineList.length === 1) boxes.push([left, bottom, left + W, yIlots]);
  else if (machineList.length > 1) {
    const part = Math.min(0.72, Math.max(0.5, machineList[0][1].length / total));
    const xs = left + W * part;
    boxes.push([left, bottom, xs - C.ecart / 2, yIlots]);
    const remainder = machineList.slice(1), nLeft = remainder.reduce((a, [, l]) => a + l.length, 0) || 1;
    const hDispo = yIlots - bottom - C.ecart * (remainder.length - 1);
    let y = yIlots;
    for (const [, l] of remainder) {
      const h = hDispo * Math.max(1 / (remainder.length * 2), l.length / nLeft);
      boxes.push([xs + C.ecart / 2, Math.max(bottom, y - h), left + W, y]);
      y -= h + C.ecart;
    }
  }
  machineList.forEach(([name, ss], k) => {
    const [x0, y0, x1, y1] = boxes[k];
    frames.push({ type: 'machine', nom: name, n: ss.length, x0, y0, x1, y1 });
    const byRepo = new Map();
    for (const s of ss) {
      const d = s.depot || 'aucun';
      if (!byRepo.has(d)) byRepo.set(d, []);
      byRepo.get(d).push(s);
    }
    const groups = [...byRepo.entries()].sort((a, b) => b[1].length - a[1].length || (a[0] < b[0] ? -1 : 1));
    const w = x1 - x0 - 2 * C.marge, h = y1 - y0 - C.marge - C.titre;
    const cols = Math.max(1, Math.min(groups.length, Math.round(Math.sqrt(groups.length * w / Math.max(1, h)))));
    const rowList = Math.ceil(groups.length / cols);
    const cw = w / cols, ch = h / rowList;
    groups.forEach(([, l], i) => {
      const cx = x0 + C.marge + (i % cols + 0.5) * cw;
      const cy = y1 - C.titre - (Math.floor(i / cols) + 0.5) * ch;
      const rr = l.length > 1 ? Math.min(cw, ch) * 0.26 : 0;
      l.slice().sort((a, b) => (a.id < b.id ? -1 : 1)).forEach((s, j) => {
        const a = -Math.PI / 2 + (j * 2 * Math.PI) / l.length;
        positions.set(s.id, { x: cx + rr * Math.cos(a), y: cy + rr * Math.sin(a) });
      });
    });
  });
  // Threads: in the middle of those speaking in them, slightly offset, then pushed away from
  // what is already placed (only threads move).
  const radius = new Map([...sessions, ...humans, ...threads].map((x) => [x.id, x.r || 6]));
  const fixed = [...positions.entries()].map(([id, p]) => ({ ...p, r: radius.get(id) || 6 }));
  const freeOnes = [];
  threads.forEach((f, i) => {
    const ps = (f.membres || []).map((m) => positions.get(m)).filter(Boolean);
    const p = ps.length
      ? { x: ps.reduce((a, q) => a + q.x, 0) / ps.length + 18, y: ps.reduce((a, q) => a + q.y, 0) / ps.length - 22 }
      : { x: left + W * (0.1 + 0.8 * ((i * 0.618) % 1)), y: yIlots - C.titre };
    freeOnes.push({ id: f.id, x: p.x, y: p.y, r: f.r || 6 });
  });
  for (let pas = 0; pas < 80; pas++) {
    for (const f of freeOnes) {
      for (const o of [...fixed, ...freeOnes]) {
        if (o === f) continue;
        const dx = f.x - o.x, dy = f.y - o.y, d = Math.hypot(dx, dy) || 0.01, min = f.r + o.r + C.air;
        if (d < min) {
          const k = (min - d) * (o.id === undefined || !freeOnes.includes(o) ? 1 : 0.5);
          f.x += (dx / d) * k; f.y += (dy / d) * k;
        }
      }
      f.x = Math.min(left + W - f.r, Math.max(left + f.r, f.x));
      f.y = Math.min(top - f.r, Math.max(bottom + f.r, f.y));
    }
  }
  for (const f of freeOnes) positions.set(f.id, { x: f.x, y: f.y });
  return { positions, cadres: frames };
}

// -- the mist follows the camera pull-back -------------------------------------
//
// With many agents, the user zooms out to see everything, and the scene veils. The mist
// (FogExp2) masks an object by 1 - exp(-(density × distance)²): at fixed density, moving the
// camera back drowns the whole graph: 24% veil at the usual distance (480), 93% at 1,500.
// Beyond the reference distance, density drops proportionally: the center keeps the veil of
// the usual distance, depth stays readable. Below it, nothing changes.

export const FOG_DISTANCE_REF = 480;

/** The mist density for a camera at `recul` from its target. */
export function fogDensity(base, distance) {
  if (!(base > 0)) return 0;
  return distance > FOG_DISTANCE_REF ? base * FOG_DISTANCE_REF / distance : base;
}

// -- the token curve of a card -----------------------------------------------
//
// The card of a working session shows real data, the curve of the tokens it produces, not an
// animation (the user's feedback).

export const TOKENS_CURVE = { minutes: 60, pas: 5 };

/**
 * The series of tokens produced per session, `n` slices of `step_min` from `start`, from GET
 * /api/v3/activity/history: Map session id -> [output of each slice] (0 for an omitted, empty
 * slice).
 */
export function tokenSeries(hist, n = TOKENS_CURVE.minutes / TOKENS_CURVE.pas) {
  const out = new Map();
  if (!hist || !Array.isArray(hist.sessions)) return out;
  const t0 = Date.parse(hist.start), stepMs = (hist.step_min || TOKENS_CURVE.pas) * 60000;
  for (const s of hist.sessions) {
    const seriesEntry = new Array(n).fill(0);
    for (const t of s.slices || []) {
      const i = Math.floor((Date.parse(t.start) - t0) / stepMs);
      if (i >= 0 && i < n && Number.isFinite(t.output)) seriesEntry[i] += t.output;
    }
    out.set(s.id, seriesEntry);
  }
  return out;
}

/**
 * the long window of a card at rest: 24 h in 30 min slices (48 points, the same
 * `tokenSeries`), read only when a session produced nothing over the last hour.
 */
export const DAY_CURVE = { minutes: 1440, pas: 30 };

/**
 * The last known activity of a series: `{total, ageMin}` (tokens of the whole series and
 * minutes elapsed since the end of the last producing slice), or null if the series is
 * empty. `debutMs`: series start, `stepMin`: slice width.
 */
export function lastActivity(seriesEntry, startMs, stepMin, nowMs) {
  if (!Array.isArray(seriesEntry) || !Number.isFinite(startMs)) return null;
  let latest = -1, total = 0;
  seriesEntry.forEach((v, i) => { if (v > 0) { latest = i; total += v; } });
  if (latest < 0) return null;
  const end = startMs + (latest + 1) * stepMin * 60000;
  return { total, ageMin: Math.max(0, Math.round((nowMs - end) / 60000)) };
}

/**
 * the "facts" line of the open card of a session (what the tooltip said): "12 messages over
 * 3 h (4 in 10 min) · 2 threads", then the double-click action except for an ended session.
 * `periode` and `recentsMin` are already written by the caller.
 */
export function sessionFactsText(s, period, recentMin, drawnThreads = null) {
  const nf = drawnThreads != null ? drawnThreads : (s.threads || []).length;
  return tp('net.msgs_on_period', { msgs: tn('net.n_msgs', s.messages || 0), periode: period })
    + (s.recent ? ` (${tp('net.n_in_min', { n: s.recent, min: recentMin })})` : '')
    + ` · ${tn('net.n_threads', nf)}`
    + (s.state === 'ended' ? '' : tp('net.dblclick_thread'));
}

/**
 * The path of a curve in a box `l` × `h`: `{ligne, aire, fin}` (SVG paths and last point),
 * scale on the series maximum; null without series or all zero.
 */
export function curvePath(seriesEntry, l, h) {
  if (!seriesEntry || seriesEntry.length < 2) return null;
  const max = Math.max(...seriesEntry);
  if (!(max > 0)) return null;
  const pts = seriesEntry.map((v, i) => [+(i * l / (seriesEntry.length - 1)).toFixed(1), +(h - 1 - (h - 2) * v / max).toFixed(1)]);
  const line = 'M' + pts.map((p) => p.join(',')).join('L');
  return { ligne: line, aire: `${line}L${l},${h}L0,${h}Z`, fin: pts[pts.length - 1] };
}

/**
 * The place of each node in the tree walked from humans (breadth first), for forces that
 * follow the hierarchy and not only the direct neighbor. Returns id -> { prof, poids, parent
 * }: depth (0 for a human), weight, the number of nodes of its subtree (itself included),
 * and the id of its parent in the tree (null for a root). A component without a human starts
 * from its most linked node, at depth 1. `liens`: { source, target } as objects or ids.
 */
export function sceneHierarchy(nodeList, links) {
  const id = (x) => (x && typeof x === 'object' ? x.id : x);
  const neighbors = new Map(nodeList.map((n) => [n.id, []]));
  for (const l of links) {
    const a = id(l.source), b = id(l.target);
    if (!neighbors.has(a) || !neighbors.has(b) || a === b) continue;
    neighbors.get(a).push(b); neighbors.get(b).push(a);
  }
  const prof = new Map(), parent = new Map(), order = [];
  const browse = (roots, p0) => {
    const file = [];
    for (const r of roots) { prof.set(r, p0); parent.set(r, null); file.push(r); }
    for (let i = 0; i < file.length; i++) {
      const u = file[i]; order.push(u);
      for (const v of neighbors.get(u)) {
        if (prof.has(v)) continue;
        prof.set(v, prof.get(u) + 1); parent.set(v, u); file.push(v);
      }
    }
  };
  browse(nodeList.filter((n) => n.humain).map((n) => n.id), 0);
  const remainingOnes = () => nodeList.filter((n) => !prof.has(n.id));
  for (let remainder = remainingOnes(); remainder.length; remainder = remainingOnes()) {
    const r = remainder.reduce((m, n) => (neighbors.get(n.id).length > neighbors.get(m.id).length ? n : m));
    browse([r.id], 1);
  }
  const weight = new Map(nodeList.map((n) => [n.id, 1]));
  const stems = new Map(nodeList.map((n) => [n.id, 0]));
  for (let i = order.length - 1; i >= 0; i--) {
    const u = order[i], paAt = parent.get(u);
    if (paAt != null) {
      weight.set(paAt, weight.get(paAt) + weight.get(u));
      stems.set(paAt, stems.get(paAt) + 1); stems.set(u, stems.get(u) + 1);
    }
  }
  // `transverses`, its neighbors outside the tree (a thread linking it to another branch)
  return new Map(nodeList.map((n) => [n.id, { prof: prof.get(n.id), poids: weight.get(n.id), parent: parent.get(n.id),
    transverses: new Set(neighbors.get(n.id)).size - stems.get(n.id) }]));
}

/**
 * the mass of a node in the tree, from the weight of its subtree: 1 for a leaf, + 0.35 per
 * doubling of descendants.
 */
export function treeMass(h) {
  return 1 + 0.35 * Math.log2(h && h.poids > 0 ? h.poids : 1);
}

/**
 * is the link a stem of the tree (parent <-> child)? Other links (a thread joining two
 * branches) keep an ordinary spring.
 */
export function treeLink(hier, l) {
  const id = (x) => (x && typeof x === 'object' ? x.id : x);
  const a = id(l.source), b = id(l.target);
  const ha = hier && hier.get(a), hb = hier && hier.get(b);
  return !!((ha && ha.parent === b) || (hb && hb.parent === a));
}

/**
 * The user asked to picture a tree with its leaves and how they spread, and a global
 * gravitational model: the tree's own forces, the user as the sun at the center. The stem to
 * the parent is the link spring, at full force; here:
 * - sisters (children of one parent) repel strongly, each according to the other's mass
 *   (`treeMass`): the branch opens as a fan;
 * - the grandparent repels its grandchild: the branch continues outward instead of folding
 *   back. A node astride several branches (links outside the tree) is not a tip: the push is
 *   divided by 1 + its `transverses`, it stays between its branches.
 * The rest only repels weakly, at short range (the scene charge). In 1/d like the d3 charge
 * (speed += dx · force · alpha / d²). d3 force: `initialize(nodes)` rereads the tree
 * (`readYesterday()`, id -> { poids, parent, transverses }).
 */
// the user said "go lower down": sisters repel half as much.
export const TREE = { soeurFil: 150, soeurSession: 75, aieul: 1600 };
export function treeStrength(readYesterday, r = TREE) {
  let siblingGroups = [], ancestors = [];
  const place = (n) => Number.isFinite(n.x) && Number.isFinite(n.y);
  const push = (a, b, ka, kb) => {
    const dx = b.x - a.x, dy = b.y - a.y, dz = (b.z || 0) - (a.z || 0);
    const d2 = Math.max(dx * dx + dy * dy + dz * dz, 1);
    const fa = ka / d2, fb = kb / d2;
    a.vx -= dx * fa; a.vy -= dy * fa; a.vz = (a.vz || 0) - dz * fa;
    b.vx += dx * fb; b.vy += dy * fb; b.vz = (b.vz || 0) + dz * fb;
  };
  const force = (alpha) => {
    for (const f of siblingGroups) {
      for (let i = 0; i < f.length; i++) {
        const a = f[i]; if (!place(a.n)) continue;
        for (let j = i + 1; j < f.length; j++) {
          const b = f[j]; if (!place(b.n)) continue;
          push(a.n, b.n, b.k * alpha, a.k * alpha);
        }
      }
    }
    for (const [n, g, k] of ancestors) if (place(n) && place(g)) push(n, g, k * alpha, 0);
  };
  force.initialize = (nodeList) => {
    const hier = readYesterday() || new Map();
    const byId = new Map(nodeList.map((n) => [n.id, n]));
    const children = new Map();
    ancestors = [];
    for (const n of nodeList) {
      const h = hier.get(n.id);
      if (!h || h.parent == null || !byId.has(h.parent)) continue;
      if (!children.has(h.parent)) children.set(h.parent, []);
      children.get(h.parent).push({ n, k: (n.fil ? r.soeurFil : r.soeurSession) * treeMass(h) });
      const hp = hier.get(h.parent);
      if (hp && hp.parent != null && byId.has(hp.parent)) {
        ancestors.push([n, byId.get(hp.parent), r.aieul / (1 + (h.transverses || 0))]);
      }
    }
    siblingGroups = [...children.values()].filter((f) => f.length > 1);
  };
  return force;
}

/**
 * self-suspending `requestAnimationFrame` loop outside the `/reseau` view or when the tab is
 * hidden (0 Hz at rest instead of 60–120 Hz idle). `reveiller()` restarts idempotently as
 * soon as `doitTourner()` is true; `arreter()` immediately cancels the scheduled frame.
 * Pure, tested without DOM.
 */
export function createSceneLoop({ planifier: schedule, annuler: cancel, horlogeMs: clockMs, doitTourner: mustRun, pas }) {
  let id = 0;
  let lastT = 0;
  function tick(t) {
    id = 0;
    if (!mustRun()) return;
    const dt = Math.min(100, Math.max(0, t - lastT));
    lastT = t;
    pas(t, dt);
    if (mustRun() && id === 0) id = schedule(tick) || 1;
  }
  return {
    get active() { return id !== 0; },
    reveiller() {
      if (id !== 0 || !mustRun()) return false;
      lastT = clockMs();
      id = schedule(tick) || 1;
      return true;
    },
    arreter() {
      if (id === 0) return;
      if (cancel) cancel(id);
      id = 0;
    },
  };
}

/**
 * The Work / Personal context filter on the Network scene: which sessions and threads stay.
 * The islands follow, since they are drawn from the sessions of each project. Hidden: the
 * sessions of a project tagged for the other side only and the threads whose derived
 * `context_tags` say the same (including waiting or blocked ones). An untagged or dual-tagged
 * project or thread always stays. The human at the center is not a session: never touched.
 * Returns the kept lists, in order, and how many of each the filter hides.
 */
export function contextFilterWindow(sessions, threads, filter) {
  const ss = Array.isArray(sessions) ? sessions : [];
  const ts = Array.isArray(threads) ? threads : [];
  if (!isFiltering(filter)) return { sessions: ss, threads: ts, hidden: { sessions: 0, threads: 0 } };
  const keptSessions = ss.filter((s) => s && matchesContextFilter(s.context_tags, filter));
  const keptThreads = ts.filter((t) => threadVisible(t, filter));
  return { sessions: keptSessions, threads: keptThreads,
    hidden: { sessions: ss.length - keptSessions.length, threads: ts.length - keptThreads.length } };
}

function hiddenWindowSets(rawWindow, keptSessions, keptThreads) {
  const rawSessions = (rawWindow && rawWindow.sessions) || [];
  const rawThreads = (rawWindow && rawWindow.threads) || [];
  const keptCodes = new Set();
  for (const s of keptSessions || []) {
    if (s && s.code) keptCodes.add(s.code);
    for (const c of (s && s.handoff_codes) || []) if (c) keptCodes.add(c);
  }
  const hiddenCodes = new Set();
  for (const s of rawSessions) {
    if (!s) continue;
    if (s.code && !keptCodes.has(s.code)) hiddenCodes.add(s.code);
    for (const c of s.handoff_codes || []) if (c && !keptCodes.has(c)) hiddenCodes.add(c);
  }
  const keptThreadIds = new Set((keptThreads || []).map((t) => t.id));
  const hiddenThreadIds = new Set();
  for (const t of rawThreads) {
    if (t && !keptThreadIds.has(t.id)) hiddenThreadIds.add(t.id);
  }
  return { keptCodes, hiddenCodes, keptThreadIds, hiddenThreadIds };
}

function collectHiddenTeamContext(ov, filter) {
  const hiddenTeamIds = new Set();
  const teamTagsById = new Map();
  if (!ov || !isFiltering(filter)) return { hiddenTeamIds, teamTagsById };

  const noteTeam = (team) => {
    if (!team || team.id == null) return;
    if (Array.isArray(team.context_tags)) {
      if (!teamTagsById.has(team.id) || team.context_tags.length > 0) {
        teamTagsById.set(team.id, team.context_tags);
      }
      if (!matchesContextFilter(team.context_tags, filter)) {
        hiddenTeamIds.add(team.id);
      }
    }
  };

  for (const team of ov.teams || []) noteTeam(team);
  if (ov.sharing && Array.isArray(ov.sharing.teams)) {
    for (const team of ov.sharing.teams) noteTeam(team);
  }
  for (const l of ov.liaisons || []) {
    if (l && l.team) noteTeam(l.team);
  }
  const win = ov.window;
  if (win) {
    for (const t of win.threads || []) {
      const sh = t && (t.sharing || t.partage);
      if (sh && sh.team) noteTeam(sh.team);
    }
    for (const s of win.sessions || []) {
      for (const l of (s && s.liaisons) || []) noteTeam(l);
    }
  }
  return { hiddenTeamIds, teamTagsById };
}

/**
 * Applies the Work / Personal context filter to an overview `window` object (`ov.window`):
 * - filters `sessions` and `threads` (`contextFilterWindow`, taking team context tags into
 *   account and dropping foreign sessions whose teams and threads are all hidden),
 * - prunes hidden session codes from kept threads (`sessions`, `members`),
 * - prunes hidden thread ids and hidden team liaisons from kept sessions,
 * - prunes hidden thread ids from humans (`threads`, `messages`, `recent`),
 * - drops code gateway `guests` whose thread left,
 * - recomputes `counts` (`listening`, `busy`, `paused`, `silent`, `humans`, `guests`,
 *   `threads`, `messages`) and `series` (`histogram` of kept threads) so counters, panels,
 *   the time strip and the phone monitor stay consistent with the 3D scene.
 * Returns `w` untouched when both sides are shown (`!isFiltering(filter)`). Never mutates `w`.
 */
export function contextFilterOverviewWindow(w, filter, teamCtx = null) {
  if (!w || !isFiltering(filter)) return w;
  const { hiddenTeamIds, teamTagsById } = teamCtx || collectHiddenTeamContext({ window: w }, filter);
  const rawSessions = Array.isArray(w.sessions) ? w.sessions : [];
  const rawThreads = Array.isArray(w.threads) ? w.threads : [];

  const effectiveThreads = teamTagsById.size
    ? rawThreads.map((t) => {
      if (!t) return t;
      const sh = t.sharing || t.partage;
      const tid = t.team_id ?? (sh && sh.team && sh.team.id) ?? null;
      const teamTags = tid != null ? teamTagsById.get(tid) : null;
      return teamTags && teamTags.length > 0 ? { ...t, context_tags: teamTags } : t;
    })
    : rawThreads;

  const ctx = contextFilterWindow(rawSessions, effectiveThreads, filter);
  const keptEffectiveIds = new Set(ctx.threads.map((t) => t.id));
  const keptRawThreads = rawThreads.filter((t) => t && keptEffectiveIds.has(t.id));

  const threadIdsByCode = new Map();
  const addCodeThread = (code, tid) => {
    if (!code || tid == null) return;
    let set = threadIdsByCode.get(code);
    if (!set) { set = new Set(); threadIdsByCode.set(code, set); }
    set.add(tid);
  };
  for (const t of rawThreads) {
    if (!t) continue;
    for (const p of t.sessions || []) {
      if (p && p.code) addCodeThread(p.code, t.id);
    }
    for (const code of t.members || []) addCodeThread(code, t.id);
  }

  const keptRawSessions = ctx.sessions.filter((s) => {
    if (!s || s.is_mine !== false) return true;
    const rawLiaisons = Array.isArray(s.liaisons) ? s.liaisons : [];
    const keptLiaisons = rawLiaisons.filter((l) =>
      l && !hiddenTeamIds.has(l.id) && matchesContextFilter(l.context_tags, filter));
    const sessThreads = new Set();
    for (const p of s.threads || []) if (p && p.thread_id != null) sessThreads.add(p.thread_id);
    if (s.code && threadIdsByCode.has(s.code)) {
      for (const tid of threadIdsByCode.get(s.code)) sessThreads.add(tid);
    }
    for (const hc of s.handoff_codes || []) {
      if (hc && threadIdsByCode.has(hc)) {
        for (const tid of threadIdsByCode.get(hc)) sessThreads.add(tid);
      }
    }
    if (rawLiaisons.length === 0 && sessThreads.size === 0) return true;
    if (keptLiaisons.length > 0) return true;
    for (const tid of sessThreads) if (keptEffectiveIds.has(tid)) return true;
    return false;
  });

  const { hiddenCodes, keptThreadIds } = hiddenWindowSets(w, keptRawSessions, keptRawThreads);

  const sessions = keptRawSessions.map((s) => {
    const rawThs = Array.isArray(s.threads) ? s.threads : null;
    const ths = rawThs ? rawThs.filter((p) => p && keptThreadIds.has(p.thread_id)) : null;
    const rawLiaisons = Array.isArray(s.liaisons) ? s.liaisons : null;
    const liaisons = rawLiaisons
      ? rawLiaisons.filter((l) => l && !hiddenTeamIds.has(l.id) && matchesContextFilter(l.context_tags, filter))
      : null;
    const thChanged = rawThs && ths.length !== rawThs.length;
    const lChanged = rawLiaisons && liaisons.length !== rawLiaisons.length;
    if (!thChanged && !lChanged) return s;
    const copy = { ...s };
    if (thChanged) copy.threads = ths;
    if (lChanged) copy.liaisons = liaisons;
    return copy;
  });

  const threads = keptRawThreads.map((t) => {
    const rawTs = Array.isArray(t.sessions) ? t.sessions : [];
    const rawMem = Array.isArray(t.members) ? t.members : [];
    const ts = hiddenCodes.size ? rawTs.filter((p) => p && !hiddenCodes.has(p.code)) : rawTs;
    const mem = hiddenCodes.size ? rawMem.filter((c) => !hiddenCodes.has(c)) : rawMem;
    if (ts.length === rawTs.length && mem.length === rawMem.length) return t;
    return { ...t, sessions: ts, members: mem };
  });

  const humanRecentByHandle = new Map();
  for (const t of threads) {
    for (const hx of t.humans || []) {
      if (hx && hx.handle) {
        humanRecentByHandle.set(hx.handle, (humanRecentByHandle.get(hx.handle) || 0) + (hx.recent || 0));
      }
    }
  }

  const humans = (Array.isArray(w.humans) ? w.humans : []).map((x) => {
    if (!x || !Array.isArray(x.threads)) return x;
    const ths = x.threads.filter((p) => p && keptThreadIds.has(p.thread_id));
    if (ths.length === x.threads.length) return x;
    const msgs = ths.reduce((sum, p) => sum + (p.messages || 0), 0);
    const recent = x.handle && humanRecentByHandle.has(x.handle)
      ? humanRecentByHandle.get(x.handle)
      : (msgs > 0 ? Math.min(x.recent || 0, msgs) : 0);
    return { ...x, threads: ths, messages: msgs, recent };
  });

  const guests = (Array.isArray(w.guests) ? w.guests : []).filter((g) => {
    if (!g) return false;
    if (g.thread_id != null) return keptThreadIds.has(g.thread_id);
    if (Array.isArray(g.threads) && g.threads.length > 0) {
      return g.threads.some((p) => p && keptThreadIds.has(p.thread_id));
    }
    return true;
  });

  let listening = 0, busy = 0, paused = 0, silent = 0;
  for (const s of sessions) {
    if (s.ended_at || s.state === 'ended') continue;
    if (s.push_paused_at || s.state === 'paused') paused += 1;
    else if (s.state === 'busy' || s.state === 'working') busy += 1;
    else if (s.state === 'listening') listening += 1;
    else if (s.state === 'unreachable' || s.state === 'silent') silent += 1;
  }
  const messages = threads.reduce((sum, t) => sum + (t.messages || 0), 0);
  const counts = {
    ...(w.counts || {}),
    messages,
    threads: threads.length,
    listening,
    busy,
    paused,
    silent,
    humans: humans.length,
    guests: guests.length,
  };
  const series = w.buckets > 0 ? histogram(threads, w.buckets) : (Array.isArray(w.series) ? [] : w.series);

  return {
    ...w,
    sessions,
    threads,
    humans,
    guests,
    counts,
    series,
    context_hidden: {
      sessions: rawSessions.length - keptRawSessions.length,
      threads: rawThreads.length - keptRawThreads.length,
    },
  };
}

/**
 * Applies the Work / Personal context filter to an entire `/api/v3/ui/overview` payload:
 * filters `window` (`contextFilterOverviewWindow`), drops teams labelled for the other
 * context, drops hidden liaison sessions and hidden shared threads from `liaisons`, `teams`,
 * `organizations` and `sharing`, and recomputes `sharing.active`. Returns `ov` untouched
 * when both sides are shown. Never mutates `ov`.
 */
export function contextFilterOverview(ov, filter) {
  if (!ov || !isFiltering(filter)) return ov;
  const teamCtx = collectHiddenTeamContext(ov, filter);
  const { hiddenTeamIds } = teamCtx;
  const rawW = ov.window;
  const win = rawW ? contextFilterOverviewWindow(rawW, filter, teamCtx) : rawW;
  const { hiddenCodes, hiddenThreadIds } = hiddenWindowSets(
    rawW, (win && win.sessions) || [], (win && win.threads) || [],
  );

  const teamVisible = (team) => {
    if (!team) return false;
    if (team.id != null && hiddenTeamIds.has(team.id)) return false;
    return matchesContextFilter(team.context_tags, filter);
  };

  const liaisons = Array.isArray(ov.liaisons)
    ? ov.liaisons.filter((l) => {
      if (!l) return false;
      if (l.team && !teamVisible(l.team)) return false;
      if (l.session_code && hiddenCodes.has(l.session_code)) return false;
      return true;
    })
    : ov.liaisons;

  const isOpen = (st) => !st || st === 'open' || st === 'ouvert';
  const filterTeams = (list) => {
    if (!Array.isArray(list)) return list;
    const out = [];
    for (const team of list) {
      if (!teamVisible(team)) continue;
      const rawAgents = Array.isArray(team.agents) ? team.agents : [];
      const rawShared = Array.isArray(team.shared_threads) ? team.shared_threads : [];
      const agents = rawAgents.filter((a) => a && !(a.session_code && hiddenCodes.has(a.session_code)));
      const shared = rawShared.filter((th) => th && !hiddenThreadIds.has(th.id));
      const hadActivity = rawAgents.length > 0 || rawShared.length > 0;
      const hasActivity = agents.length > 0 || shared.length > 0;
      if (hadActivity && !hasActivity) continue;
      out.push(agents.length === rawAgents.length && shared.length === rawShared.length
        ? team : { ...team, agents, shared_threads: shared });
    }
    return out;
  };

  const teams = filterTeams(ov.teams);
  const keptOrgIds = new Set();
  for (const t of Array.isArray(teams) ? teams : []) {
    if (t && t.organization_id != null) keptOrgIds.add(t.organization_id);
  }
  for (const l of Array.isArray(liaisons) ? liaisons : []) {
    if (l && l.team && l.team.organization_id != null) keptOrgIds.add(l.team.organization_id);
  }
  const filterOrgs = (list) => {
    if (!Array.isArray(list)) return list;
    const noTeams = Array.isArray(teams) && teams.length === 0;
    const noLiaisons = !Array.isArray(liaisons) || liaisons.length === 0;
    if (noTeams && noLiaisons) return [];
    if (keptOrgIds.size > 0) return list.filter((o) => o && keptOrgIds.has(o.id));
    return list;
  };
  const organizations = filterOrgs(ov.organizations);

  let sharing = ov.sharing;
  if (sharing && typeof sharing === 'object') {
    const sTeams = Array.isArray(sharing.teams) ? filterTeams(sharing.teams) : sharing.teams;
    const sOrgs = Array.isArray(sharing.organizations) ? filterOrgs(sharing.organizations) : sharing.organizations;
    const anyTeamActivity = Array.isArray(teams) && teams.some((t) =>
      (Array.isArray(t.agents) && t.agents.length > 0)
      || (Array.isArray(t.shared_threads) && t.shared_threads.some((th) => isOpen(th && th.state))));
    const anyWindowShared = ((win && win.threads) || []).some((t) =>
      t && isOpen(t.state) && (t.sharing || t.partage || t.team_id != null));
    const active = (Array.isArray(liaisons) && liaisons.length > 0) || anyTeamActivity || anyWindowShared;
    sharing = { ...sharing, active, teams: sTeams, organizations: sOrgs };
  }

  return { ...ov, window: win, liaisons, teams, organizations, sharing };
}

/**
 * Drops `/api/v3/ui/recent` messages and deliveries belonging to threads known as hidden
 * under `filter` in `rawOverview`. Filters on `thread_id` only so a hidden session writing
 * in a visible (e.g. untagged or dual-context) thread never loses its electron or delivery
 * update; unknown thread ids stay so brand-new visible threads still reread.
 */
export function filterRecentByContext(recent, rawOverview, filter) {
  if (!recent || !rawOverview || !rawOverview.window || !isFiltering(filter)) return recent;
  const rawW = rawOverview.window;
  const filtOv = contextFilterOverview(rawOverview, filter);
  const filtW = filtOv && filtOv.window;
  const { hiddenThreadIds } = hiddenWindowSets(rawW, (filtW && filtW.sessions) || [], (filtW && filtW.threads) || []);
  if (!hiddenThreadIds.size) return recent;
  const keep = (x) => x && !hiddenThreadIds.has(x.thread_id);
  return {
    ...recent,
    items: Array.isArray(recent.items) ? recent.items.filter(keep) : recent.items,
    deliveries: Array.isArray(recent.deliveries) ? recent.deliveries.filter(keep) : recent.deliveries,
  };
}

/**
 * Filters `/api/v3/pulse` rows (`{a, s}`) for the Network watch drawer so it shows the same
 * sessions as the scene: any session kept by `contextFilterOverview` (including one kept
 * because an awaited thread needs the human) stays even when its own `context_tags` belong
 * to the other side; otherwise `s.context_tags` is checked when served, falling back to
 * dropping sessions known as hidden in `rawOverview.window`.
 */
export function contextFilterPulseLines(lines, rawOverview, filter) {
  const list = Array.isArray(lines) ? lines : [];
  if (!isFiltering(filter)) return list;
  const rawW = rawOverview && rawOverview.window;
  const rawSessions = (rawW && rawW.sessions) || [];
  const filtOv = rawW ? contextFilterOverview(rawOverview, filter) : null;
  const keptSessions = (filtOv && filtOv.window && filtOv.window.sessions) || [];
  const keptThreads = (filtOv && filtOv.window && filtOv.window.threads) || [];
  const keptIds = new Set(keptSessions.map((s) => s.session_id).filter((id) => id != null));
  const { keptCodes, hiddenCodes } = hiddenWindowSets(rawW, keptSessions, keptThreads);
  const hiddenIds = new Set();
  for (const s of rawSessions) {
    if (s && s.session_id != null && !keptIds.has(s.session_id)) hiddenIds.add(s.session_id);
  }
  return list.filter((row) => {
    const s = row && row.s;
    if (!s) return false;
    if ((s.session_id != null && keptIds.has(s.session_id)) || (s.code && keptCodes.has(s.code))) {
      return true;
    }
    if (Array.isArray(s.context_tags)) {
      return matchesContextFilter(s.context_tags, filter);
    }
    if (s.session_id != null && hiddenIds.has(s.session_id)) return false;
    if (s.code && hiddenCodes.has(s.code)) return false;
    return true;
  });
}

/**
 * The kind of a line between two scene nodes, for its style: `'human'` from a human to a
 * thread (a thin line in their colour, no halo), `'agent'` from any other participant to a
 * thread — a session, and a guest too: a code gateway guest writes in its thread like an
 * agent, its line follows the same activity rule; its status shows by its "INVITÉ" badge,
 * not by a weaker line — else null (not a participant line).
 */
export function threadLineKind(a, b) {
  if (!a || !b || typeof a !== 'object' || typeof b !== 'object') return null;
  const thread = a.fil ? a : b.fil ? b : null;
  const other = thread === a ? b : a;
  if (!thread || other.fil) return null;
  return other.humain && !other.invite ? 'human' : 'agent';
}

/**
 * The width of a participant line in the G5 rendering, before the `DA.trait` scale: from a
 * human, 0 (the thin line); otherwise by the liveliness of the thread — active 1.0 (1.5
 * from a working session), warm (`heat >= 0.3`) 0.5, else 0.3 — plus 0.5 when hovered.
 */
export function g5LinkWidth({ kind, active, working, heat, hovered }) {
  if (kind === 'human') return 0;
  const w0 = active ? (working ? 1.5 : 1.0) : heat >= 0.3 ? 0.5 : 0.3;
  return hovered ? w0 + 0.5 : w0;
}
