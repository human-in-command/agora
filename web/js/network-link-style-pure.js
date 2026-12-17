// @ts-check
/*
 * Odea v2 — network-link-style-pure.js: the style of a participant line: its kind, its opacity and width in the G5 rendering, the dashes of a member who never wrote. Layer 0.
 *
 * Pure logic: neither DOM nor network.
 */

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
 * The opacity of a participant line in the G5 rendering. What is open always reads, even long
 * silent: at rest a line steps back, it does not vanish. `kind`: `threadLineKind`; `state`:
 * the liveliness of its thread; `member`: a member who never wrote (dashed); `dark`: on a
 * dark ground in Editorial, where the active lines are held back.
 */
export function g5LinkOpacity({ kind, state, member, dark }) {
  if (kind === 'human') return state === 'actif' ? 0.6 : 0.42;
  const full = state === 'actif' ? (dark ? 0.75 : 0.9) : state === 'pause' ? 0.55 : 0.45;
  return member ? full * 0.8 : full;
}

/**
 * The index of a tube cut into dashes: of its sections (`perSection` indices each), `on` are
 * kept, then `off` dropped, over and over.
 */
export function dashedIndex(index, perSection, on, off) {
  return index.filter((_, i) => Math.floor(i / perSection) % (on + off) < on);
}

/**
 * The width of a participant line in the G5 rendering, before the `DA.trait` scale: from a
 * human, 0 (the thin line); otherwise by the liveliness of the thread — active 1.0 (1.5
 * from a working session), else 0.9 (a thinner tube breaks into dashes seen from afar:
 * color and opacity set rest apart) — plus 0.5 when hovered.
 */
export function g5LinkWidth({ kind, active, working, hovered }) {
  if (kind === 'human') return 0;
  const w0 = active ? (working ? 1.5 : 1.0) : 0.9;
  return hovered ? w0 + 0.5 : w0;
}
