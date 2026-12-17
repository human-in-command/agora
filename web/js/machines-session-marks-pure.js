// @ts-check
/*
 * Odea v2 — machines-session-marks-pure.js: the marks of a session: the level of its gauge and its initials. It reads nothing: layer 0.
 *
 * Pure logic: neither DOM nor network.
 */

// -- the marks of a session
// ----------------------------------------------------------------------
//
// Its ring: initials, context as an arc, at the level of its context.

/**
 * The level of a gauge: `bas`, `moyen`, `haut` (thresholds of the context gauge, `{moyen,
 * haut}`), `inconnue` without a measure.
 */
export function gaugeLevel(pct, thresholds) {
  if (pct == null || !Number.isFinite(Number(pct))) return 'inconnue';
  const p = Number(pct);
  return p >= thresholds.haut ? 'haut' : p >= thresholds.moyen ? 'moyen' : 'bas';
}

/**
 * Two letters for a session's ring: the initials of its first two words ("Expert UX UI" →
 * "EU", "Lot 617" → "L6"), or the first two letters of a single word ("cupuk" → "CU").
 */
export function sessionInitials(name) {
  const words = String(name || '').split(/[^\p{L}\p{N}]+/u).filter(Boolean);
  if (!words.length) return '?';
  const t = words.length > 1 ? words[0][0] + words[1][0] : words[0].slice(0, 2);
  return t.toLocaleUpperCase('fr');
}
