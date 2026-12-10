/*
 * Agora v2 — the user's interface, network-waves-pure.js:
 * the waves at the foot of a session in the Network view, which tell its level. The rules,
 * without DOM or three.js (`tests/front/network-waves-107.test.mjs`); network-waves.js draws.
 */

import { sessionLevelInfo } from './model-pure.js';

/**
 * Place and rhythm, in scene units and milliseconds. The first wave clears the collar at the
 * foot of the column; the last one stays short of the next column of the island.
 */
export const WAVES = {
  max: 4, first: 15.5, step: 4.6, height: 0.8,
  sway: 0.5,          // how far a wave moves out and back
  beat: 520,          // one radian of the undulation
  lag: 1.15,          // radians between a wave and the next: the swell runs outward
  rest: 0.7,          // strength at rest
  low: 0.6,           // lowest strength of a wave at work: it stays countable
  dimmed: 0.15, unreachable: 0.5,
};

/** The number of waves of a level: none for the first one, four for the last; none unknown. */
export function waveCount(level) {
  const info = sessionLevelInfo(level);
  return info ? Math.min(WAVES.max, Math.max(0, info.rank / 10 - 1)) : 0;
}

/**
 * The strength of the waves of a session, from 0 to 1: full at work (the undulation then
 * lowers each in turn), paler at rest, almost off when unreachable or when another session
 * is hovered. `birth`: the share of its arrival fade already elapsed.
 */
export function waveStrength({ working = false, unreachable = false, dimmed = false, birth = 1 } = {}) {
  const base = dimmed ? WAVES.dimmed : unreachable ? WAVES.unreachable : working ? 1 : WAVES.rest;
  return base * Math.min(1, Math.max(0, birth));
}

/** How far from the foot the waves can reach, stroke included (a polygon stays inside its circle). */
export function waveReach(stroke) {
  return WAVES.first + WAVES.step * (WAVES.max - 1) + WAVES.sway + stroke / 2;
}

/**
 * The drawing of the waves, read from the theme tokens `--scene-wave*`. A missing or absurd
 * value falls back to a plain thin circle.
 */
export function waveDrawing({ color, sides, stroke, dashes, fill }) {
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
