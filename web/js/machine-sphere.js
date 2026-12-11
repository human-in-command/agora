/*
 * Agora v2 — the user's interface, machine-sphere.js:
 * a machine drawn as an armillary sphere, kin to the mark of Agora, at the head of its column
 * of the Machines screen: the machine in the middle, one dot per open session around it, lit
 * while its agent works (the rings then turn, slowly). Off, the sphere goes dark; its access
 * cut, its ring is broken. The colors are those of the theme (css/machines.css); where the
 * dots go is computed in machine-sphere-pure.js.
 *
 * Native ES module, no build tool.
 */

import { dotSize, RINGS, sphereRings, turnPhase } from './machine-sphere-pure.js';

const NS = 'http://www.w3.org/2000/svg';
const R = 70;

function draw(name, attrs, ...children) {
  const el = document.createElementNS(NS, name);
  for (const [k, v] of Object.entries(attrs)) {
    // The CSP ignores a style attribute; what goes through the CSSOM gets through.
    if (k === 'style') for (const [name, value] of Object.entries(v)) el.style.setProperty(name, value);
    else el.setAttribute(k, String(v));
  }
  el.append(...children);
  return el;
}
const circle = (r, cssClass, at = {}) => draw('circle', { r: r.toFixed(1), class: cssClass, ...at });
const path = (d, cssClass, more = {}) => draw('path', { d, class: cssClass, ...more });
const fade = (kind, id, at, from, to) => draw(kind, { id, ...at }, draw('stop', { offset: 0, class: from }), draw('stop', { offset: 1, class: to }));
const DOWN = { x1: 0, y1: 0, x2: 0, y2: 1 };

// The graduations inside the ring, one path.
const TICKS = Array.from({ length: 72 }, (_, i) => {
  const a = (i * Math.PI) / 36;
  const at = (r) => `${(r * Math.cos(a)).toFixed(1)} ${(r * Math.sin(a)).toFixed(1)}`;
  return `M${at(R - 3.5)}L${at(R - (i % 6 ? 6.1 : 8.5))}`;
}).join('');
const at = (a) => `${(R * Math.cos(a)).toFixed(1)} ${(R * Math.sin(a)).toFixed(1)}`;
const BROKEN = `M${at(-0.35)}A${R} ${R} 0 1 0 ${at(0.45)}M86 -14a${R} ${R} 0 0 1 -4 44`;

/**
 * The sphere of a machine. `id`: the machine's; `health`: 'live', 'cut', or off whatever
 * else; `sessions` and `busy(session)`: what its dots say.
 */
export function machineSphere(id, health, sessions, busy) {
  const state = health === 'live' || health === 'cut' ? health : 'away';
  const ref = (k) => `mb-orb-${k}-${id}`;
  const rings = state === 'live' ? sphereRings(sessions, busy) : [];
  const n = rings.reduce((s, r) => s + r.dots.length, 0);
  const size = dotSize(n);
  const now = Date.now();
  const turning = rings.some((r) => r.dots.some((d) => d.busy));
  const dots = rings.map((r) => draw('g', { class: 'mb-orb-turn', style: { '--turn': `${r.turn}s`, '--steps': String(r.turn * 4), '--phase': `${turnPhase(r.turn, now).toFixed(2)}s` } },
    ...r.dots.flatMap((d) => {
      const xy = { cx: d.x.toFixed(1), cy: d.y.toFixed(1) };
      return d.busy ? [circle(size * 2.4, 'mb-orb-glow', xy), circle(size * 1.12, 'mb-orb-on', xy)] : [circle(size, 'mb-orb-off', xy)];
    })));
  return draw('svg', { class: `mb-orb ${state}${turning ? ' turning' : ''}`, viewBox: '-104 -80 208 168', preserveAspectRatio: 'xMidYMax meet', 'aria-hidden': 'true' },
    draw('defs', {}, fade('linearGradient', ref('rim'), DOWN, 'mb-s-hi', 'mb-s-lo'), fade('linearGradient', ref('base'), DOWN, 'mb-s-b1', 'mb-s-b2'),
      fade('linearGradient', ref('disc'), DOWN, 'mb-s-d1', 'mb-s-d2'), fade('radialGradient', ref('halo'), {}, 'mb-s-h1', 'mb-s-h0')),
    state === 'live' ? draw('ellipse', { cy: 4, rx: 150, ry: 84, fill: `url(#${ref('halo')})` }) : '',
    path('M-8 70h16l3 10h-22z', '', { fill: `url(#${ref('base')})` }),
    path('M-36 86q4-6 12-6h48q8 0 12 6z', 'mb-orb-rim thin', { fill: `url(#${ref('base')})`, stroke: `url(#${ref('rim')})` }),
    path('M-88 24A92 27 -15 0 1 88 -24', 'mb-orb-belt back'),
    circle(R, 'mb-orb-disc', { fill: state === 'live' ? `url(#${ref('disc')})` : 'none' }),
    ...RINGS.slice(state === 'cut' ? 1 : 0).map((r) => circle(r, 'mb-orb-path')),
    path(TICKS, 'mb-orb-tick'), ...dots,
    state === 'cut' ? path(BROKEN, 'mb-orb-rim') : circle(R, 'mb-orb-rim', { stroke: `url(#${ref('rim')})` }),
    ...(state === 'live' ? [circle(19, '', { fill: `url(#${ref('halo')})` }), circle(6.5, 'mb-orb-on')] : state === 'away' ? [circle(6.5, 'mb-orb-dark')] : []),
    path('M-88 24A92 27 -15 0 0 88 -24', 'mb-orb-belt', { stroke: `url(#${ref('rim')})` }));
}
