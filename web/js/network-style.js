/*
 * Odea v2 — the user's interface, network-style.js:
 * Art direction for the Network view: active 3D style proxy (`DA`), 2D canvas painters for
 * sprites/islands/plates/sky, and delegation of Three.js 3D unit & island builders to
 * `network-style-3d.js`.
 */

import { icosaSign } from './network-icons.js';
import { BANDS } from './network-bands-pure.js';
import { normalizeFloor, normalizeStyle3d, DEFAULT_FLOOR, DEFAULT_STYLE_3D } from './theme-pure.js';
import { buildIsland, buildUnite, vaultRotation } from './network-style-3d.js';

export { vaultRotation };

const TRACKS = {
  // G: "Split Sidereal & Vaults" (default): shaft split by a luminous core, faceted threads,
  // halo vaults.
  g: { nom: 'Sidéral Fendu & Voûtes', base: 'a', unite: 'fendu', gardeFut: true, voute: 0.22, aura: { k: 3.4, op: 0.22 },
    sol: 'polaire', solY: 0, trait: 1, bordIle: [1.4, 0.8], disqueIle: [0.15, 0.085], gravureIle: [0.85, 0.5],
    fut: [0.5, 0.1], futRepos: 0.2, socle: 2.5, grille: [12, 8, 0.11], etoiles: 0, vignette: 0.42 },
  // I: "Holographic Tactical Table": stacked leaves, luminous perimeter, double arcs.
  i: { nom: 'Table Tactique Holographique', base: 'b', unite: 'feuillets', ile: 'barriere', voute: 0.26, aura: { jumeau: 0.13, op: 0.6 },
    sol: 'polaire', solY: 0, trait: 0.8, bordIle: [1.2, 0.7], disqueIle: [0.22, 0.12], gravureIle: [0.9, 0.55],
    fut: [1, 0.3], futRepos: 0.2, socle: 2.6, grille: [24, 10, 0.17], etoiles: 0, vignette: 0.6 },
  // J: "Prism & Rays": chiselled crystal prism, thin translucent islands and straight taut
  // beams (no vault).
  j: { nom: 'Prisme & Rayons', base: 'a', unite: 'prisme', gardeFut: true, voute: 0, aura: { k: 2.8, op: 0.2 },
    sol: 'points', solY: 0, trait: 0.9, bordIle: [1.5, 0.85], disqueIle: [0.12, 0.065], gravureIle: [0.85, 0.45],
    fut: [0.45, 0.08], futRepos: 0.18, socle: 2.4, grille: [12, 6, 0.08], etoiles: 0, vignette: 0.42 },
};

/** The active 3D style (`g`, `i`, `j`), read live on `<html data-style3d>`. */
export function currentTrack() {
  try { return normalizeStyle3d(document.documentElement.dataset.style3d); }
  catch (e) { return DEFAULT_STYLE_3D; }
}

export function sceneCurrentFloor() {
  try { return normalizeFloor(document.documentElement.dataset.sol); }
  catch (e) { return DEFAULT_FLOOR; }
}

export const DA = new Proxy({}, {
  get(_, prop) {
    const p = currentTrack();
    if (prop === 'px') return 256;
    if (prop === 'piste') return p;
    if (prop === 'sol') return sceneCurrentFloor();
    return TRACKS[p][prop];
  },
  has(_, prop) {
    return prop === 'px' || prop === 'piste' || prop in TRACKS[currentTrack()];
  },
  ownKeys() {
    return ['px', 'piste', ...Object.keys(TRACKS[currentTrack()])];
  },
  getOwnPropertyDescriptor(_, prop) {
    const p = currentTrack();
    if (prop === 'px' || prop === 'piste' || prop in TRACKS[p]) {
      return { enumerable: true, configurable: true, value: prop === 'px' ? 512 : prop === 'piste' ? p : TRACKS[p][prop] };
    }
    return undefined;
  },
});

const stroke = () => TRACKS[currentTrack()].base;
const TAU = Math.PI * 2;
const hexa = (m, R, i) => [m + R * Math.cos(i * Math.PI / 3 + Math.PI / 6), m + R * Math.sin(i * Math.PI / 3 + Math.PI / 6)];

function polygon(g, m, R) {
  g.beginPath();
  for (let i = 0; i < 6; i++) g.lineTo(...hexa(m, R, i));
  g.closePath();
}

function index(g, m, n, r0, r1, lw, big = 0, r2 = r0, lw2 = lw, alpha2 = 1) {
  const a0 = g.globalAlpha;
  for (let i = 0; i < n; i++) {
    const a = i / n * TAU - Math.PI / 2, strong = big && i % big === 0;
    g.globalAlpha = strong ? alpha2 : a0;
    g.lineWidth = strong ? lw2 : lw;
    g.beginPath();
    g.moveTo(m + (strong ? r2 : r0) * Math.cos(a), m + (strong ? r2 : r0) * Math.sin(a));
    g.lineTo(m + r1 * Math.cos(a), m + r1 * Math.sin(a));
    g.stroke();
  }
  g.globalAlpha = a0;
}

function sign(g, tool, m, k) {
  g.save();
  g.translate(m, m); g.scale(k, k); g.translate(-m, -m);
  g.strokeStyle = '#ffffff'; g.fillStyle = '#ffffff'; g.lineCap = 'round'; g.lineJoin = 'round';
  icosaSign(g, tool, m);
  g.restore();
}

// -- the head of a session -------------------------------------------------------------

export function drawHead(g, m) {
  const tr = stroke();
  g.lineJoin = 'round'; g.lineCap = 'round'; g.strokeStyle = '#ffffff';
  if (tr === 'a') {
    polygon(g, m, 58); g.fillStyle = 'rgba(0,0,0,0.93)'; g.fill();
    for (let i = 0; i < 6; i++) {
      g.beginPath(); g.moveTo(m, m); g.lineTo(...hexa(m, 46, i)); g.lineTo(...hexa(m, 46, i + 1)); g.closePath();
      g.fillStyle = `rgba(255,255,255,${i % 2 ? 0.05 : 0.13})`; g.fill();
    }
    const d = g.createRadialGradient(m, m, 0, m, m, 46);
    d.addColorStop(0, 'rgba(255,255,255,0.22)'); d.addColorStop(1, 'rgba(255,255,255,0)');
    polygon(g, m, 46); g.fillStyle = d; g.fill();
    g.globalAlpha = 0.6; g.lineWidth = 1; polygon(g, m, 46); g.stroke();
    g.globalAlpha = 0.45; g.lineWidth = 0.9;
    for (let i = 0; i < 6; i++) { g.beginPath(); g.moveTo(...hexa(m, 58, i)); g.lineTo(...hexa(m, 46, i)); g.stroke(); }
    g.globalAlpha = 1; g.lineWidth = 3; polygon(g, m, 58); g.stroke();
  } else if (tr === 'b') {
    polygon(g, m, 58); g.fillStyle = 'rgba(0,0,0,0.96)'; g.fill();
    const d = g.createRadialGradient(m, m, 0, m, m, 40);
    d.addColorStop(0, 'rgba(255,255,255,0.2)'); d.addColorStop(0.6, 'rgba(255,255,255,0.04)'); d.addColorStop(1, 'rgba(255,255,255,0)');
    g.beginPath(); g.arc(m, m, 40, 0, TAU); g.fillStyle = d; g.fill();
    g.globalAlpha = 0.75; g.lineWidth = 1; g.beginPath(); g.arc(m, m, 41, 0, TAU); g.stroke();
    g.globalAlpha = 0.5; index(g, m, 60, 44, 46.5, 0.7, 5, 43, 1.5, 1);
    g.globalAlpha = 1; g.lineWidth = 1.8; polygon(g, m, 58); g.stroke();
    g.globalAlpha = 0.35; g.lineWidth = 0.8; polygon(g, m, 53.5); g.stroke();
  } else {
    polygon(g, m, 50); g.fillStyle = 'rgba(0,0,0,0.93)'; g.fill();
    const d = g.createRadialGradient(m, m, 0, m, m, 50);
    d.addColorStop(0, 'rgba(255,255,255,0.16)'); d.addColorStop(1, 'rgba(255,255,255,0.02)');
    polygon(g, m, 50); g.fillStyle = d; g.fill();
    g.globalAlpha = 0.5; g.lineWidth = 0.9; g.setLineDash([2, 3.5]); polygon(g, m, 40); g.stroke(); g.setLineDash([]);
    g.globalAlpha = 1; g.lineWidth = 2.4; polygon(g, m, 50); g.stroke();
    g.lineWidth = 2;
    for (let i = 0; i < 6; i++) {
      const [x, y] = hexa(m, 61, i), [xa, ya] = hexa(m, 61, i - 1), [xb, yb] = hexa(m, 61, i + 1);
      g.beginPath(); g.moveTo(x + (xa - x) * 0.2, y + (ya - y) * 0.2); g.lineTo(x, y); g.lineTo(x + (xb - x) * 0.2, y + (yb - y) * 0.2); g.stroke();
    }
  }
  g.globalAlpha = 1;
}

export function drawBurst(g, tool, m) {
  const tr = stroke();
  g.lineJoin = 'round'; g.lineCap = 'round'; g.strokeStyle = '#ffffff'; g.fillStyle = '#ffffff';
  if (tr === 'a') {
    const d = g.createLinearGradient(m - 50, m - 50, m + 40, m + 10);
    d.addColorStop(0, 'rgba(255,255,255,0.95)'); d.addColorStop(1, 'rgba(255,255,255,0)');
    g.strokeStyle = d; g.lineWidth = 1.4;
    g.beginPath(); g.moveTo(...hexa(m, 58, 2)); g.lineTo(...hexa(m, 58, 3)); g.lineTo(...hexa(m, 58, 4)); g.lineTo(...hexa(m, 58, 5)); g.stroke();
    g.globalAlpha = 0.9;
    for (let i = 0; i < 6; i++) { g.beginPath(); g.arc(...hexa(m, 58, i), 1.7, 0, TAU); g.fill(); }
    g.globalAlpha = 1;
    sign(g, tool, m, 1.35);
  } else if (tr === 'b') {
    const d = g.createRadialGradient(m, m, 0, m, m, 30);
    d.addColorStop(0, 'rgba(255,255,255,0.3)'); d.addColorStop(1, 'rgba(255,255,255,0)');
    g.fillStyle = d; g.beginPath(); g.arc(m, m, 30, 0, TAU); g.fill();
    g.fillStyle = '#ffffff';
    g.beginPath(); g.moveTo(m, m - 50); g.lineTo(m - 3, m - 56); g.lineTo(m + 3, m - 56); g.closePath(); g.fill();
    sign(g, tool, m, 1.2);
  } else {
    g.lineWidth = 1.2; g.globalAlpha = 0.85;
    for (const a of [0, 1, 2, 3]) {
      const c = Math.cos(a * Math.PI / 2), s = Math.sin(a * Math.PI / 2);
      g.beginPath(); g.moveTo(m + 44 * c, m + 44 * s); g.lineTo(m + 50 * c, m + 50 * s); g.stroke();
    }
    g.globalAlpha = 1;
    sign(g, tool, m, 1.25);
  }
}

// -- the account ring ---------------------------------------------------------------------

export function drawRing(g, m, arc) {
  const tr = stroke();
  g.strokeStyle = '#ffffff'; g.fillStyle = '#ffffff'; g.lineCap = 'round';
  const trace = () => {
    if (tr === 'b') { g.globalAlpha = 0.3; index(g, m, 60, 55, 59, 0.8, 5, 52.5, 1.4, 0.55); }
    else if (tr === 'c') { g.globalAlpha = 0.28; g.lineWidth = 1.1; g.setLineDash([1.5, 4.57]); g.beginPath(); g.arc(m, m, 58, 0, TAU); g.stroke(); g.setLineDash([]); }
    else { g.globalAlpha = 0.16; g.lineWidth = 1.4; g.beginPath(); g.arc(m, m, 58, 0, TAU); g.stroke(); }
    g.globalAlpha = 1;
  };
  if (arc === 'points') {
    g.globalAlpha = 0.22; g.lineWidth = 0.8; g.beginPath(); g.arc(m, m, 57, 0, TAU); g.stroke(); g.globalAlpha = 1;
    for (let i = 0; i < 12; i++) {
      const a = (i * Math.PI) / 6, x = m + 57 * Math.cos(a), y = m + 57 * Math.sin(a);
      g.beginPath();
      if (tr === 'b') { g.moveTo(x, y - 3.6); g.lineTo(x + 3.6, y); g.lineTo(x, y + 3.6); g.lineTo(x - 3.6, y); g.closePath(); }
      else g.arc(x, y, 3, 0, TAU);
      g.fill();
    }
  } else if (arc) {
    trace();
    g.lineCap = 'butt';
    const head = -Math.PI / 2, trails = Math.PI * 0.95, step = 40, lw = tr === 'b' ? 4.2 : 5.6;
    for (let i = 0; i < step; i++) {
      const f = 1 - i / step;
      g.globalAlpha = f ** 1.6; g.lineWidth = 1 + (lw - 1) * f;
      g.beginPath(); g.arc(m, m, 57, head - (trails * (i + 1.15)) / step, head - (trails * i) / step); g.stroke();
    }
    g.globalAlpha = 1;
    if (tr === 'c') {
      g.beginPath(); g.moveTo(m, m - 50); g.lineTo(m - 4.5, m - 62); g.lineTo(m + 4.5, m - 62); g.closePath(); g.fill();
    } else { g.beginPath(); g.arc(m, m - 57, lw * 0.62, 0, TAU); g.fill(); }
  } else if (tr === 'b') {
    g.globalAlpha = 0.85; index(g, m, 60, 55.5, 59, 0.8, 5, 52.5, 1.5, 1);
    g.globalAlpha = 0.45; g.lineWidth = 0.7; g.beginPath(); g.arc(m, m, 61, 0, TAU); g.stroke();
  } else if (tr === 'c') {
    g.lineWidth = 1.8; g.lineCap = 'butt';
    for (let q = 0; q < 4; q++) { g.beginPath(); g.arc(m, m, 57, q * Math.PI / 2 + 0.14, (q + 1) * Math.PI / 2 - 0.14); g.stroke(); }
    g.globalAlpha = 0.9; index(g, m, 4, 54, 62, 1.4);
    g.globalAlpha = 0.4; index(g, m, 36, 59.5, 62, 0.7);
  } else {
    g.lineWidth = 2.4; g.beginPath(); g.arc(m, m, 56, 0, TAU); g.stroke();
    g.globalAlpha = 0.4; g.lineWidth = 0.8; g.beginPath(); g.arc(m, m, 61, 0, TAU); g.stroke();
  }
  g.globalAlpha = 1;
}

// -- the name bands of a session -----------------------------------------------------------

/**
 * The plate of a band, traced on its canvas: `points` in head units (y upward), the
 * canvas covering `[yMin, yMax]` vertically and the plate horizontally centered.
 */
function tracePlate(g, points, yMax, W) {
  const p = BANDS.PXU;
  g.beginPath();
  points.forEach(([x, y], i) => {
    const cy = (yMax - y) * p;
    if (i === 0) g.moveTo(W / 2 + x * p, cy); else g.lineTo(W / 2 + x * p, cy);
  });
  g.closePath();
}

/**
 * The lintel of a session: the plate resting on the roof of its head, matter of the
 * former machine pill (theme ground, vivid stroke), the subscription name in its tint.
 */
export function drawLintel(g, W, H, profile, name, tint, ground, vivid) {
  tracePlate(g, profile.points, profile.yMax, W);
  g.fillStyle = ground; g.fill();
  g.lineJoin = 'round'; g.lineWidth = 3; g.strokeStyle = vivid; g.stroke();
  g.fillStyle = tint;
  g.font = '700 84px "Geist Mono", "IBM Plex Mono", monospace';
  g.textAlign = 'center'; g.textBaseline = 'middle';
  g.fillText(name, W / 2, (profile.yMax - profile.textY) * BANDS.PXU);
}

/**
 * The plinth of a session: the plate its head stands on, wider than the head, the
 * machine name in the vivid ink of the theme.
 */
export function drawPlinth(g, W, H, profile, name, ground, vivid) {
  tracePlate(g, profile.points, profile.yMax, W);
  g.fillStyle = ground; g.fill();
  g.lineJoin = 'round'; g.lineWidth = 3; g.strokeStyle = vivid; g.stroke();
  g.fillStyle = vivid;
  g.font = '700 84px "Geist Mono", "IBM Plex Mono", monospace';
  g.textAlign = 'center'; g.textBaseline = 'middle';
  g.fillText(name, W / 2, (profile.yMax - profile.textY) * BANDS.PXU);
}

/**
 * The band seen from afar, where the names no longer read: a white rounded bar the
 * sprite colors (the tint of the subscription above, the vivid ink below).
 */
export function drawBandBar(g, W, H) {
  const p = BANDS.PXU;
  g.fillStyle = '#ffffff';
  if (g.roundRect) g.roundRect(2 * p, 2 * p, W - 4 * p, H - 4 * p, (H - 4 * p) / 2);
  else g.rect(2 * p, 2 * p, W - 4 * p, H - 4 * p);
  g.fill();
}

// -- the crystal of a thread -----------------------------------------------------------

export function drawCrystal(g, m) {
  const p = currentTrack();
  const h = 60, w = 48;
  const diamond = (k) => { g.beginPath(); g.moveTo(m, m - h * k); g.lineTo(m + w * k, m); g.lineTo(m, m + h * k); g.lineTo(m - w * k, m); g.closePath(); };
  g.lineJoin = 'round'; g.lineCap = 'round'; g.strokeStyle = '#ffffff';
  if (p === 'i') {
    const k = 0.62;
    g.beginPath(); g.moveTo(m, m - 62); g.lineTo(m + w * k, m); g.lineTo(m, m + 62); g.lineTo(m - w * k, m); g.closePath();
    g.fillStyle = 'rgba(255,255,255,0.14)'; g.fill(); g.lineWidth = 2.2; g.stroke();
    g.globalAlpha = 0.6; g.lineWidth = 1;
    g.beginPath(); g.moveTo(m, m - 62); g.lineTo(m, m + 62); g.moveTo(m - w * k, m); g.lineTo(m + w * k, m); g.stroke();
    g.globalAlpha = 1; g.lineWidth = 2; g.beginPath(); g.ellipse(m, m, 58, 13, 0, 0, TAU); g.stroke();
    g.globalAlpha = 0.45; g.lineWidth = 0.9; g.beginPath(); g.ellipse(m, m, 46, 9, 0, 0, TAU); g.stroke();
    g.globalAlpha = 1;
    return;
  }
  if (p === 'j') {
    const d = g.createRadialGradient(m, m, 0, m, m, 34);
    d.addColorStop(0, 'rgba(255,255,255,1)'); d.addColorStop(0.35, 'rgba(255,255,255,0.75)'); d.addColorStop(1, 'rgba(255,255,255,0)');
    g.fillStyle = d; g.beginPath(); g.arc(m, m, 34, 0, TAU); g.fill();
    g.lineWidth = 2.4;
    for (const a of [0, Math.PI / 3, -Math.PI / 3]) { g.save(); g.translate(m, m); g.rotate(a); g.beginPath(); g.ellipse(0, 0, 60, 20, 0, 0, TAU); g.stroke(); g.restore(); }
    g.globalAlpha = 0.5; g.lineWidth = 1; g.beginPath(); g.arc(m, m, 61, 0, TAU); g.stroke(); g.globalAlpha = 1;
    return;
  }
  const face = (ax, ay, bx, by, a) => { g.beginPath(); g.moveTo(m, m); g.lineTo(ax, ay); g.lineTo(bx, by); g.closePath(); g.fillStyle = `rgba(255,255,255,${a})`; g.fill(); };
  face(m, m - h, m - w, m, 0.3); face(m, m - h, m + w, m, 0.14); face(m, m + h, m - w, m, 0.1); face(m, m + h, m + w, m, 0.04);
  g.globalAlpha = 0.7; g.lineWidth = 1;
  g.beginPath(); g.moveTo(m, m - h); g.lineTo(m, m + h); g.moveTo(m - w, m); g.lineTo(m + w, m); g.stroke();
  g.globalAlpha = 1; g.lineWidth = 2.8; g.lineJoin = 'miter'; diamond(1); g.stroke();
  g.fillStyle = '#ffffff'; g.beginPath();
  const k = 0.2;
  g.moveTo(m, m - 63); g.lineTo(m + w * k, m - h * k); g.lineTo(m + 63, m); g.lineTo(m + w * k, m + h * k);
  g.lineTo(m, m + 63); g.lineTo(m - w * k, m + h * k); g.lineTo(m - 63, m); g.lineTo(m - w * k, m - h * k); g.closePath();
  g.globalAlpha = 0.9; g.fill(); g.globalAlpha = 1;
}

// -- the human ----------------------------------------------------------------------------

export function drawDisk(g, m) {
  const d = g.createRadialGradient(m - 10, m - 12, 4, m, m, 56);
  d.addColorStop(0, 'rgba(255,255,255,1)'); d.addColorStop(0.7, 'rgba(255,255,255,0.92)'); d.addColorStop(1, 'rgba(255,255,255,0.7)');
  g.fillStyle = d; g.beginPath(); g.arc(m, m, 54, 0, TAU); g.fill();
  g.strokeStyle = '#ffffff'; g.lineWidth = 1.6; g.beginPath(); g.arc(m, m, 55, 0, TAU); g.stroke();
}

export function drawRingHuman(g, m) {
  const tr = stroke();
  g.strokeStyle = '#ffffff'; g.lineCap = 'round';
  if (tr === 'b') {
    g.globalAlpha = 0.9; index(g, m, 60, 55, 59.5, 1, 5, 51.5, 1.8, 1);
    g.globalAlpha = 0.4; g.lineWidth = 0.8; g.beginPath(); g.arc(m, m, 47, 0, TAU); g.stroke();
  } else if (tr === 'c') {
    g.lineWidth = 2.2; g.lineCap = 'butt';
    for (let q = 0; q < 4; q++) { g.beginPath(); g.arc(m, m, 56, q * Math.PI / 2 + 0.22, (q + 1) * Math.PI / 2 - 0.22); g.stroke(); }
    g.globalAlpha = 0.9; index(g, m, 4, 51, 62, 1.6);
    g.globalAlpha = 0.4; g.lineWidth = 0.8; g.setLineDash([1.5, 4]); g.beginPath(); g.arc(m, m, 47, 0, TAU); g.stroke(); g.setLineDash([]);
  } else {
    g.lineWidth = 2.6; g.setLineDash([2.5, 7.66]); g.beginPath(); g.arc(m, m, 58, 0, TAU); g.stroke(); g.setLineDash([]);
    g.globalAlpha = 0.45; g.lineWidth = 0.9; g.beginPath(); g.arc(m, m, 49, 0, TAU); g.stroke();
  }
  g.globalAlpha = 1;
}

// -- the base of a column -----------------------------------------------------------------

export function drawBase(g, m) {
  const tr = stroke();
  g.strokeStyle = '#ffffff';
  const d = g.createRadialGradient(m, m, 10, m, m, 62);
  d.addColorStop(0, 'rgba(255,255,255,0.3)'); d.addColorStop(1, 'rgba(255,255,255,0)');
  g.fillStyle = d; g.beginPath(); g.arc(m, m, 62, 0, TAU); g.fill();
  if (tr === 'b') {
    g.lineWidth = 1.2; g.beginPath(); g.arc(m, m, 44, 0, TAU); g.stroke();
    g.globalAlpha = 0.7; index(g, m, 24, 47, 52, 1, 6, 47, 2, 1);
    g.globalAlpha = 0.35; g.lineWidth = 0.7; g.beginPath(); g.arc(m, m, 58, 0, TAU); g.stroke();
  } else if (tr === 'c') {
    g.lineWidth = 1.4; g.setLineDash([3, 4.07]); g.beginPath(); g.arc(m, m, 45, 0, TAU); g.stroke(); g.setLineDash([]);
    g.lineWidth = 2; g.lineCap = 'butt';
    for (let q = 0; q < 4; q++) { g.beginPath(); g.arc(m, m, 57, q * Math.PI / 2 - 0.22, q * Math.PI / 2 + 0.22); g.stroke(); }
  } else {
    g.lineWidth = 2.2; g.beginPath(); g.arc(m, m, 41, 0, TAU); g.stroke();
    g.globalAlpha = 0.45; g.lineWidth = 0.9; g.beginPath(); g.arc(m, m, 55, 0, TAU); g.stroke();
  }
  g.globalAlpha = 1;
}

export function drawFut(g, W, H) {
  const [top, bottom] = DA.fut;
  const d = g.createLinearGradient(0, 0, 0, H);
  d.addColorStop(0, `rgba(255,255,255,${top})`);
  d.addColorStop(0.35, `rgba(255,255,255,${bottom + (top - bottom) * 0.5})`);
  d.addColorStop(1, `rgba(255,255,255,${bottom})`);
  g.fillStyle = d; g.fillRect(0, 0, W, H);
}

// -- the islands & plates -----------------------------------------------------------------

export function drawGlass(g, S) {
  const c = S / 2;
  const d = g.createRadialGradient(c, c, 0, c, c, c);
  d.addColorStop(0, 'rgba(255,255,255,0.3)'); d.addColorStop(0.72, 'rgba(255,255,255,0.55)');
  d.addColorStop(0.95, 'rgba(255,255,255,1)'); d.addColorStop(1, 'rgba(255,255,255,1)');
  g.fillStyle = d; g.beginPath(); g.arc(c, c, c, 0, TAU); g.fill();
}

export function drawEngraving(g, S) {
  const p = currentTrack();
  const c = S / 2, u = c;
  g.strokeStyle = '#ffffff'; g.fillStyle = '#ffffff'; g.lineCap = 'butt';
  const circle = (r, lw, a, dashes) => {
    g.globalAlpha = a; g.lineWidth = lw; g.setLineDash(dashes || []);
    g.beginPath(); g.arc(c, c, r * u, 0, TAU); g.stroke(); g.setLineDash([]);
  };
  const strokes = (n, r0, r1, lw, a, skips) => {
    g.globalAlpha = a; g.lineWidth = lw;
    for (let i = 0; i < n; i++) {
      if (skips && i % skips === 0) continue;
      const t = i / n * TAU;
      g.beginPath(); g.moveTo(c + r0 * u * Math.cos(t), c + r0 * u * Math.sin(t)); g.lineTo(c + r1 * u * Math.cos(t), c + r1 * u * Math.sin(t)); g.stroke();
    }
  };
  if (p === 'i') {
    circle(0.94, S / 420, 0.9);
    strokes(120, 0.9, 0.93, S / 900, 0.6, 5);
    strokes(24, 0.86, 0.93, S / 500, 0.9);
    for (const r of [0.72, 0.5, 0.28]) circle(r, S / 800, 0.45, [S / 160, S / 120]);
    g.globalAlpha = 0.25; g.lineWidth = S / 900;
    g.beginPath(); g.moveTo(c - u * 0.86, c); g.lineTo(c + u * 0.86, c); g.moveTo(c, c - u * 0.86); g.lineTo(c, c + u * 0.86); g.stroke();
  } else if (p === 'j') {
    strokes(12, 0.26, 0.97, S / 260, 0.9);
    circle(0.97, S / 300, 1); circle(0.62, S / 500, 0.7); circle(0.26, S / 300, 0.9);
    strokes(48, 0.88, 0.94, S / 700, 0.6, 4);
    g.globalAlpha = 0.5; g.lineWidth = S / 140; g.lineCap = 'butt';
    for (let i = 0; i < 12; i++) { const t0 = (i + 0.3) / 12 * TAU, t1 = (i + 0.7) / 12 * TAU; g.beginPath(); g.arc(c, c, 0.78 * u, t0, t1); g.stroke(); }
  } else {
    circle(0.925, S / 512, 0.6);
    strokes(72, 0.945, 0.965, S / 640, 0.5, 6);
    strokes(12, 0.935, 0.975, S / 340, 0.95);
    circle(0.86, S / 900, 0.3, [S / 256, S / 128]);
  }
  g.globalAlpha = 1;
}

export function drawFramePlate(g, W, H, px, col, background, light) {
  const p = currentTrack();
  if (p === 'i' || p === 'j') {
    const e = px / 24, k = px * 0.3;
    const cut = (q) => { g.beginPath(); g.moveTo(e + q, e); g.lineTo(W - e, e); g.lineTo(W - e, H - e - q); g.lineTo(W - e - q, H - e); g.lineTo(e, H - e); g.lineTo(e, e + q); g.closePath(); };
    if (p === 'j') {
      cut(k); g.globalAlpha = 0.94; g.fillStyle = background; g.fill();
      g.save(); cut(k); g.clip(); g.globalAlpha = 0.22; g.fillStyle = col; g.fillRect(0, H * 0.55, W, H); g.restore();
      g.globalAlpha = 1; g.lineWidth = e * 2.6; g.strokeStyle = col; g.lineJoin = 'miter'; cut(k); g.stroke();
    } else {
      g.globalAlpha = light ? 0.85 : 0.5; g.fillStyle = background; g.fillRect(e, e, W - 2 * e, H - 2 * e);
      g.globalAlpha = 0.28; g.fillStyle = col; g.fillRect(e, H * 0.4, W - 2 * e, H * 0.6 - e);
      g.globalAlpha = 1; g.strokeStyle = col; g.lineWidth = e * 1.8;
      for (const [x, y, sx, sy] of [[e, e, 1, 1], [W - e, e, -1, 1], [e, H - e, 1, -1], [W - e, H - e, -1, -1]]) {
        g.beginPath(); g.moveTo(x + sx * k, y); g.lineTo(x, y); g.lineTo(x, y + sy * k); g.stroke();
      }
      g.lineWidth = e * 2.4; g.beginPath(); g.moveTo(e + k, H - e); g.lineTo(W - e - k, H - e); g.stroke();
    }
    g.globalAlpha = 1;
    return;
  }
  const r = px * 0.2, b = px / 24;
  const filePath = (e) => { g.beginPath(); if (g.roundRect) g.roundRect(e, e, W - 2 * e, H - 2 * e, r); else g.rect(e, e, W - 2 * e, H - 2 * e); };
  filePath(b); g.globalAlpha = light ? 0.9 : 0.86; g.fillStyle = background; g.fill();
  g.save(); filePath(b); g.clip(); g.globalAlpha = 0.14; g.fillStyle = col; g.fillRect(0, H * 0.35, W, H);
  g.globalCompositeOperation = 'source-over'; g.restore();
  g.globalAlpha = 0.9; g.lineWidth = b * 1.5; g.strokeStyle = col; filePath(b); g.stroke();
  g.globalAlpha = 1;
}

// -- the scene background -----------------------------------------------------------------

export function drawSky(g, W, H, tint) {
  const p = currentTrack();
  let s = 20261;
  const random = () => { s = (s * 16807) % 2147483647; return s / 2147483647; };
  g.fillStyle = tint;
  for (let i = 0; i < DA.etoiles; i++) {
    const x = random() * W, y = random() * H, f = random();
    g.globalAlpha = 0.12 + 0.5 * f ** 3;
    g.beginPath(); g.arc(x, y, 0.35 + 0.75 * f ** 4, 0, TAU); g.fill();
  }
  g.globalAlpha = 1;
  if (stroke() === 'c') {
    g.strokeStyle = tint; g.globalAlpha = 0.035; g.lineWidth = 1;
    const step = W / 16;
    g.beginPath();
    for (let x = step / 2; x < W; x += step) { g.moveTo(x, 0); g.lineTo(x, H); }
    for (let y = step / 2; y < H; y += step) { g.moveTo(0, y); g.lineTo(W, y); }
    g.stroke(); g.globalAlpha = 1;
  }
  if (p === 'i') {
    const n = g.createRadialGradient(W / 2, H * 0.62, 0, W / 2, H * 0.62, W * 0.55);
    n.addColorStop(0, 'rgba(60,200,255,0.16)'); n.addColorStop(0.5, 'rgba(40,140,255,0.05)'); n.addColorStop(1, 'rgba(40,140,255,0)');
    g.fillStyle = n; g.fillRect(0, 0, W, H);
  }
  if (p === 'j') {
    const n = g.createLinearGradient(0, H * 0.45, 0, H);
    n.addColorStop(0, 'rgba(232,148,90,0)'); n.addColorStop(1, 'rgba(232,148,90,0.055)');
    g.fillStyle = n; g.fillRect(0, 0, W, H);
  }
  const v = g.createRadialGradient(W / 2, H * 0.55, Math.min(W, H) * 0.35, W / 2, H * 0.55, Math.hypot(W, H) * 0.62);
  v.addColorStop(0, 'rgba(0,0,0,0)'); v.addColorStop(1, `rgba(0,0,0,${DA.vignette})`);
  g.fillStyle = v; g.fillRect(0, 0, W, H);
}

// -- 3D geometry delegation & gradients ---------------------------------------------------

export function vault() { return DA.voute || 0; }

export function makeUnite(T, r, col, tex, additive = true) {
  return buildUnite(T, r, col, tex, DA.unite, additive);
}

export function makeIsland(T, island, col, tex, additive = true) {
  return buildIsland(T, island, col, tex, DA, additive);
}

export function drawSlice(g, W, H) {
  const d = g.createLinearGradient(0, 0, 0, H);
  d.addColorStop(0, 'rgba(255,255,255,1)'); d.addColorStop(0.12, 'rgba(255,255,255,0.6)'); d.addColorStop(1, 'rgba(255,255,255,0.08)');
  g.fillStyle = d; g.fillRect(0, 0, W, H);
}

export function drawHaloSlot(g, W, H) {
  const d = g.createLinearGradient(0, 0, W, 0);
  d.addColorStop(0, 'rgba(255,255,255,0)'); d.addColorStop(0.5, 'rgba(255,255,255,1)'); d.addColorStop(1, 'rgba(255,255,255,0)');
  g.fillStyle = d; g.fillRect(0, 0, W, H);
}

export function drawCrown(g, m) {
  let s = 7919;
  const random = () => { s = (s * 16807) % 2147483647; return s / 2147483647; };
  g.strokeStyle = '#ffffff'; g.lineCap = 'round'; g.lineJoin = 'round';
  for (let i = 0; i < 9; i++) {
    const a = i / 9 * TAU + random() * 0.3;
    g.lineWidth = 0.9 + random() * 1.3; g.globalAlpha = 0.55 + random() * 0.45;
    g.beginPath();
    for (let k = 0; k <= 5; k++) {
      const r = 24 + k * 7.4, d = (random() - 0.5) * 0.34;
      g.lineTo(m + r * Math.cos(a + d), m + r * Math.sin(a + d));
    }
    g.stroke();
  }
  g.globalAlpha = 1;
}
