// @ts-check
/*
 * Odea v2 — network-liveliness-pure.js: the liveliness of a thread: one measure V from 0 to 1, the stronger of recency and heat, its thresholds, the dressing of the diamond and the tint of its lines. It reads nothing: layer 0.
 *
 * Pure logic: neither DOM nor network.
 */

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
