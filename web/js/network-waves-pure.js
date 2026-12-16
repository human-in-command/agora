/*
 * Odea v2 — the user's interface, network-waves-pure.js:
 * the waves at the foot of a session in the Network view, which tell its level. The rules,
 * without DOM or three.js (`tests/front/network-waves-107.test.mjs`); network-waves.js draws.
 */

// @ts-check

import { sessionLevelInfo } from './model-pure.js';

/**
 * @typedef {object} WaveStrengthState
 * @property {boolean} [working]
 * @property {boolean} [unreachable]
 * @property {boolean} [dimmed]
 * @property {number} [birth]
 *
 * @typedef {object} WaveDrawingInput
 * @property {string} [color]
 * @property {number} [sides]
 * @property {number} [stroke]
 * @property {[number, number]|number[]|null} [dashes]
 * @property {number} [fill]
 *
 * @typedef {object} WaveDrawing
 * @property {string} [color]
 * @property {number} sides
 * @property {number} stroke
 * @property {number} dashes
 * @property {number} share
 * @property {number} fill
 */

/**
 * Place and rhythm, in scene units and milliseconds. The first wave clears the collar at the
 * foot of the column; the last one stays short of the next column of the island.
 */
export const WAVES = {
  max: 4, first: 15.5, step: 4.6, height: 0.8,
  rest: 0.5,          // strength at rest
  low: 0.65,          // at work, between two crests: countable, and already brighter than at rest
  dimmed: 0.15, unreachable: 0.38,
  // At work, a crest of light leaves the foot and runs outward; each wave it passes lights
  // up, thickens, moves out, then settles. One crest per beat: a swell, never a blink.
  beat: 1800,         // from one crest to the next
  foot: 7.5,          // where the crest leaves from: the edge of the column
  speed: 0.0135,      // units per millisecond
  rise: 3, fall: 8,   // the crest reaches a wave over `rise` units and leaves it over `fall`
  push: 1.2,          // how far it pushes a wave out
  swell: 0.8,         // how much thicker it makes it
  glow: 0.5, trail: 5,    // the light on the ground behind it, and how far it lingers
};

/** Where a session stands in its beat, from 0 to 1, so that the waves of a scene do not all beat as one.
 * @param {string|number} id
 * @returns {number}
 */
export function wavePhase(id) {
  let h = 0;
  for (const c of String(id)) h = (h * 31 + c.codePointAt(0)) >>> 0;
  return (h % 997) / 997;
}

/**
 * The number of waves of a level: none for the first one, four for the last; none unknown.
 * @param {number|string|{rank?: number, key?: string, role?: string, level?: unknown, requested_level?: unknown}|null} level
 * @returns {number}
 */
export function waveCount(level) {
  const info = sessionLevelInfo(level);
  return info ? Math.min(WAVES.max, Math.max(0, info.rank / 10 - 1)) : 0;
}

/**
 * The strength of the waves of a session, from 0 to 1: full at work (under its passing
 * crest, `low` between two), paler at rest, almost off when unreachable or when another session
 * is hovered. `birth`: the share of its arrival fade already elapsed.
 * @param {WaveStrengthState} [state]
 * @returns {number}
 */
export function waveStrength({ working = false, unreachable = false, dimmed = false, birth = 1 } = {}) {
  const base = dimmed ? WAVES.dimmed : unreachable ? WAVES.unreachable : working ? 1 : WAVES.rest;
  return base * Math.min(1, Math.max(0, birth));
}

/**
 * How far from the foot the waves can reach, stroke included (a polygon stays inside its circle).
 * @param {number} stroke
 * @returns {number}
 */
export function waveReach(stroke) {
  return WAVES.first + WAVES.step * (WAVES.max - 1) + WAVES.push + (stroke / 2) * (1 + WAVES.swell);
}

/**
 * The drawing of the waves, read from the theme tokens `--scene-wave*`. A missing or absurd
 * value falls back to a plain thin circle.
 * @param {WaveDrawingInput} input
 * @returns {WaveDrawing}
 */
export function waveDrawing({ color, sides, stroke, dashes, fill }) {
  /** @param {number|undefined} x @param {number} min @param {number} max @param {number} d @returns {number} */
  const num = (x, min, max, d) => (Number.isFinite(x) ? Math.min(max, Math.max(min, x)) : d);
  const n = Math.round(num(sides, 0, 12, 0));
  const [count = 0, share = 1] = dashes || [];
  return {
    color,
    sides: n < 3 ? 0 : n,
    stroke: num(stroke, 0.4, 2.4, 1.1),
    dashes: Math.round(num(count, 0, 96, 0)),
    share: num(share, 0.3, 1, 1),
    fill: num(fill, 0, 0.6, 0),
  };
}
