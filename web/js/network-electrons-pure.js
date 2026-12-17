// @ts-check
/*
 * Odea v2 — network-electrons-pure.js: the electrons that carry the messages between the lines: their look, the queue that spaces them, their advance, and the causal synchronization that lights a column only when the connector really confirms the model is working. Layer 0.
 *
 * Pure logic: neither DOM nor network.
 */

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
