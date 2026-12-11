/*
 * Agora v2 — the user's interface, machine-sphere-pure.js:
 * where the dots of a machine's sphere go (machine-sphere.js): one dot per open session, on
 * four rings around the machine, lit while its agent works.
 *
 * Pure logic (neither DOM nor network): unit tests in tests/front/machine-sphere.test.mjs.
 */

/** The radius of each ring, from the center. */
export const RINGS = [19, 32, 45, 57];
/** The most dots a sphere carries; beyond, those at work are kept first. */
export const MOST_DOTS = 160;
// Up to this many, the dots are larger and share one ring.
const FEW = 10;
const FEW_RING = 2;
// How long a turn of each ring takes, in seconds: the outer, the slower.
const TURNS = [120, 180, 240, 320];
const GOLDEN = 0.6180339887498949;

/** How many of `n` dots each ring takes, in proportion to its length. */
export function ringShares(n) {
  if (n <= FEW) return RINGS.map((_, i) => (i === FEW_RING ? n : 0));
  const total = RINGS.reduce((a, r) => a + r, 0);
  const shares = RINGS.map((r) => Math.floor((n * r) / total));
  for (let i = RINGS.length - 1, left = n - shares.reduce((a, x) => a + x, 0); left > 0; i -= 1, left -= 1) shares[i] += 1;
  return shares;
}

/** The radius of a dot among `n`. */
export const dotSize = (n) => (n <= FEW ? 4.6 : n <= 30 ? 3.3 : 2.5);

/**
 * The dots of a machine, ring by ring: for each ring `{radius, turn, dots}`, each dot
 * `{x, y, busy}` around the center. `busy(session)`: its agent works. A session keeps its
 * place from one reading to the next as long as the sessions are the same, and those at work
 * are spread over the sphere rather than side by side.
 */
export function sphereRings(sessions, busy) {
  const all = [...(sessions || [])].sort((a, b) => a.session_id - b.session_id);
  const kept = all.length <= MOST_DOTS ? all : [...all.filter(busy), ...all.filter((s) => !busy(s))].slice(0, MOST_DOTS);
  const order = kept.map((_, i) => i).sort((a, b) => ((a * GOLDEN) % 1) - ((b * GOLDEN) % 1));
  const shares = ringShares(kept.length);
  let k = 0;
  return RINGS.map((radius, ring) => ({ radius, turn: TURNS[ring],
    dots: Array.from({ length: shares[ring] }, (_, i) => {
      const angle = -Math.PI / 2 + 0.5 * ring + (i * 2 * Math.PI) / shares[ring];
      const s = kept[order[k]];
      k += 1;
      return { x: radius * Math.cos(angle), y: radius * Math.sin(angle), busy: !!busy(s) };
    }) })).filter((r) => r.dots.length);
}

/** Where a ring stands in its turn (seconds), so that drawing it again does not move it. */
export const turnPhase = (turn, now) => -((now / 1000) % turn);
