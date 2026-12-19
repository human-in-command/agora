/*
 * Odea v2 — the user's interface, network-electrons.js:
 * the electrons of the Network view: what really travels on the session–thread lines (a
 * message written or delivered), read from the activity, scheduled, resolved to a line and
 * drawn. Writes the delivery state of `tracking` (network-tracking.js).
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { $ } from './core.js';
import { ELECTRONS, LIGHT, advance, createDeliveries, electronLook, humanDeliveries, humanParticipations, mustReread, recordDeliveries, recordDeliveryImpact, recordMessages, retain, schedule, startBase, takeBack } from './network-pure.js';
import { REDUCED, loadNetwork, paletteScene, replayCut } from './network.js';
import { gleamTexture } from './network-textures.js';
import { graph } from './network-graph.js';
import { linkShown } from './network-sieve.js';
import { mix } from './network-render-kit.js';
import { nodeWorks } from './network-session-state.js';
import { readActivity } from './activity.js';
import { threadLinks } from './share-pure.js';
import { tracking } from './network-tracking.js';
import { usesVaultArc } from './network-links.js';
import { vault } from './network-style.js';
import { vaultPoint } from './network-g5-pure.js';

// -- electrons ----------------------------------------------
//
// The user's decision: what really happens travels on the session–thread lines, both ways. A
// written message leaves from its author (session or human, in their color) toward the
// thread; a message delivered to a session (its thread receipt advances, `thread_receipts`)
// leaves from the thread toward it, in `--text`; it also goes back to a human taking part in
// the thread. Scheduling (slow trip, offset bursts, waiting for a new line, reread debounce)
// is pure, in network-pure.js; here, line resolution and drawing.

const ELECTRONS_BY_DELIVERY = 5; // a delivery of n messages: n electrons, at most 5

/** Gateway guest agent types accepted across v2/v3 payloads. */
const isGuestAgentType = (t) => t === 'guest' || t === 'invite';

/**
 * a gateway guest is in this thread (their gateway is active): what enters and leaves
 * reaches them: in amber.
 */
function threadWithGuest(tid) {
  return (graph.invites || []).some((x) => x.active && x.thread_id === tid);
}

function codeNode(code) {
  const e = code ? graph.byCode.get(code) : null;
  return e ? e.node : null;
}

/** The key of an event's line, if it can be drawn now. */
function resolveLink(e) {
  const node = e.hum ? (graph.byHum.get(e.hum) || {}).node : codeNode(e.code);
  if (!node) return null;
  const key = `t${e.fil}|${node.id}`;
  const l = graph.links.get(key);
  return l && l.source && l.source.x !== undefined ? key : null;
}

/**
 * A read of `/api/v3/ui/recent`: messages send an electron from their author to the thread,
 * deliveries from the thread to the session. A missing line (session or thread not yet in
 * the graph) rereads the view right away; the electron waits for the new line. `reprise`:
 * cold read (entering the view, returning from a hidden page): it only carries the last
 * seconds, replayed; delivery tracking restarts from there.
 */
export function networkActivity(rawR, resumption) {
  const r = rawR;
  if (!r) return;
  if (resumption || !tracking.livraisons) tracking.livraisons = createDeliveries(startBase(r));
  const events = [];
  const external = []; // sends whose line is already resolved (same scheduling)
  recordMessages(tracking.livraisons, r.items.map((m) => {
    const n = m.session_code ? codeNode(m.session_code) : null;
    return { id: m.id, thread_id: m.thread_id,
      qui: m.session_code ? (n ? n.id : `c:${m.session_code}`) : null };
  }));
  for (const m of r.items) {
    // the message of someone else's agent (shared thread) arrives without a handle: the
    // electron leaves on my liaison's line to that thread.
    if (m.external) {
      for (const key of threadLinks(graph.links.keys(), m.thread_id)) {
        const l = graph.links.get(key);
        if (l && l.source && l.source.x !== undefined) {
          external.push({ lien: key, fil: m.thread_id, sens: 'envoi', invite: threadWithGuest(m.thread_id) });
        }
      }
      continue;
    }
    const inv = isGuestAgentType(m.agent_type) || threadWithGuest(m.thread_id);
    events.push(m.session_code ? { fil: m.thread_id, code: m.session_code, sens: 'envoi', invite: inv }
      : { fil: m.thread_id, hum: m.handle, sens: 'envoi', invite: inv });
  }
  const delivered = recordDeliveries(tracking.livraisons, (r.deliveries || []).map((x) => {
    const n = codeNode(x.session_code);
    return { qui: n ? n.id : `c:${x.session_code}`, thread_id: x.thread_id, upto: x.upto,
      code: x.session_code };
  }));
  const codeOf = new Map((r.deliveries || []).map((x) => {
    const n = codeNode(x.session_code);
    return [n ? n.id : `c:${x.session_code}`, x.session_code];
  }));
  for (const x of delivered) {
    for (let i = 0; i < Math.min(x.n, ELECTRONS_BY_DELIVERY); i++) {
      events.push({ fil: x.thread_id, code: codeOf.get(x.qui), sens: 'livraison', invite: threadWithGuest(x.thread_id) });
    }
  }
  // a message in a thread a human takes part in (human–thread line) also goes back to their
  // node; their own does not come back to them.
  const atTheHumans = humanDeliveries(r.items.map((m) => ({ thread_id: m.thread_id,
    auteur: !m.session_code && !m.external ? m.handle : null })),
  // a guest whose gateway is closed receives nothing any more.
  humanParticipations([...graph.links.values()].filter((l) => !(l.source && l.source.invite
    && !(l.source.humain || {}).active))));
  for (const x of atTheHumans) {
    for (let i = 0; i < Math.min(x.n, ELECTRONS_BY_DELIVERY); i++) {
      events.push({ fil: x.thread_id, hum: x.hum, sens: 'livraison', invite: threadWithGuest(x.thread_id) });
    }
  }
  const now = Date.now();
  const ready = [...external];
  const absents = [];
  for (const e of events) {
    const link = resolveLink(e);
    if (link) ready.push({ ...e, lien: link }); else absents.push(e);
  }
  const beforeIdx = tracking.file.electrons.length;
  schedule(tracking.file, ready, now);
  saveImpacts(beforeIdx, now, resumption);
  if (absents.length) {
    retain(tracking.attente, absents, now);
    if (mustReread(tracking.relecture, true, now)) loadNetwork();
  }
}

/**
 * synchronizes column lighting with the impact of newly scheduled delivery electrons and
 * rereads activity on their arrival.
 */
function saveImpacts(sinceIdx, now, resumption) {
  if (resumption) return;
  let impactNext = null;
  for (let i = sinceIdx; i < tracking.file.electrons.length; i++) {
    const x = tracking.file.electrons[i];
    if (x.sens !== 'livraison' || !x.code) continue;
    const node = codeNode(x.code);
    if (!node || !node.sess) continue;
    recordDeliveryImpact(tracking.allumage, node.id, x.debut, ELECTRONS.dureeMs, {
      dejaAuTravail: nodeWorks(node, now),
    });
    const imp = x.debut + ELECTRONS.dureeMs;
    if (impactNext === null || imp < impactNext) impactNext = imp;
  }
  if (impactNext !== null) {
    setTimeout(() => { if (!document.hidden) readActivity({ delaiMs: 5000 }); },
      Math.max(200, impactNext - now));
  }
}

/** Electrons that were waiting for their line: after each rebuild. */
export function resumeElectrons() {
  const now = Date.now();
  const ready = takeBack(tracking.attente, resolveLink, now);
  if (ready.length) {
    const beforeIdx = tracking.file.electrons.length;
    schedule(tracking.file, ready, now);
    saveImpacts(beforeIdx, now, false);
  }
}

/**
 * Point no. i of the pool (created on demand, added to the scene): an opaque core and its
 * additive glow, the same in both renderings.
 */
function mesh(i) {
  while (tracking.pool.length <= i) {
    const V = graph.V;
    const heart = new V.THREE.Mesh(graph.geo.sph, new V.THREE.MeshBasicMaterial({
      transparent: true, depthWrite: false }));
    const halo = new V.THREE.Sprite(new V.THREE.SpriteMaterial({
      map: gleamTexture(), transparent: true, depthWrite: false, depthTest: false,
      blending: V.THREE.AdditiveBlending }));
    for (const m of [halo, heart]) m.raycast = () => {};   // neither hover nor grab
    halo.renderOrder = 2; heart.renderOrder = 3;
    graph.G.scene().add(halo, heart);
    tracking.pool.push({ coeur: heart, halo });
  }
  return tracking.pool[i];
}

/**
 * Draws the electrons en route: a head and its trail per electron, a light core and its glow
 * (screen px sizes, see LUMIERE), on the session–thread line.
 */
export function drawElectrons(cam, hPx, tanH) {
  const activeOnes = advance(tracking.file, Date.now(), { reduit: REDUCED });
  // electrons say the live; during a replay, they do not pass over a past scene.
  if (replayCut() !== null) activeOnes.length = 0;
  const pv = new graph.V.THREE.Vector3();
  let i = 0;
  for (const x of activeOnes) {
    const l = graph.links.get(x.lien);
    const A = l && l.source, B = l && l.target;
    if (!A || !B || !Number.isFinite(A.x) || !Number.isFinite(B.x) || linkShown(l) < 1) continue;
    const points = [x.p, ...x.trainee];
    points.forEach((p, k) => {
      // same arc as `makeGlow` draws (the library's own curve is straight and may be stale)
      const q = Math.max(0, Math.min(1, p));
      const drawnArc = usesVaultArc(l);
      if (drawnArc) { const v = vaultPoint(A, B, q, vault()); pv.set(v.x, v.y, v.z); }
      else if (l.__curve) pv.copy(l.__curve.getPoint(q));
      else pv.set(A.x + (B.x - A.x) * p, A.y + (B.y - A.y) * p, A.z + (B.z - A.z) * p);
      const pxByUnite = hPx / (Math.max(1, pv.distanceTo(cam.position)) * tanH);
      const asp = electronLook(k, ELECTRONS.trainee);
      const { coeur: heart, halo } = mesh(i++);
      heart.position.copy(pv); halo.position.copy(pv);
      heart.scale.setScalar(Math.max(LIGHT.coeurMinUnite * (asp.coeurPx / LIGHT.coeurPx), asp.coeurPx / pxByUnite));
      halo.scale.setScalar(2 * Math.max(LIGHT.haloMinUnite * (asp.haloPx / LIGHT.haloPx), asp.haloPx / pxByUnite));
      // Halo light, the same for all electrons: white-cyan head and cyan glow, violet trail
      // (on pearl: deep violet head, deep cyan trail, glow in normal blending, more
      // discreet). The author reads on the line, heat on its color.
      const P = paletteScene();
      // what enters and leaves a thread where there is a guest: in amber.
      const key = `${P.version}|${k ? 't' : 'h'}|${x.invite ? 'i' : ''}`;
      if (heart.userData.col !== key) {
        heart.userData.col = key;
        const E = x.invite ? P.invite.electron : P.electron;
        heart.material.color.set(k ? E.trainee : E.tete);
        halo.material.color.set(k ? E.trainee : E.lueur);
        const b = mix(graph.V);
        if (halo.material.blending !== b) { halo.material.blending = b; halo.material.needsUpdate = true; }
      }
      heart.material.opacity = asp.opaciteCoeur;
      halo.material.opacity = asp.opaciteHalo * (P.additif ? 1 : 0.35);
      heart.visible = halo.visible = true;
    });
  }
  for (; i < tracking.pool.length; i++) tracking.pool[i].coeur.visible = tracking.pool[i].halo.visible = false;
}
