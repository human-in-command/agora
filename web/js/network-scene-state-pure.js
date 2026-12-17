// @ts-check
/*
 * Odea v2 — network-scene-state-pure.js: the state of the scene's rebuild: what the last framing saw, whether it must be redone, the swipe that moves the replay, and the self-suspending animation loop. It reads nothing of the other network modules: layer 0.
 *
 * Pure logic: neither DOM nor network.
 */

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
