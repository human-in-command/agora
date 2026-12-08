/*
 * Agora v2 — the user's interface, network-style.js:
 * the drawing of the units of the Network view, 2026 art direction. Nothing here decides
 * what the scene shows: neither data, places, sizes nor states, only the stroke and geometry
 * of each unit (session head, account ring, machine pill, thread crystal, human, column base
 * and shaft, island, plate, background). `network-scene.js` builds the textures and objects;
 * it comes here for how to paint them according to the active 3D style
 * (`document.documentElement.dataset.style3d`).
 *
 * All 2D drawings are in white in a 128-unit frame (center `m` = 64): the real canvas is
 * finer (`DA.px`), the sprite tints the white.
 *
 * Three chosen 3D styles: `g` (Split Sidereal & Vaults, default), `i` (Holographic Tactical
 * Table) and `j` (High-Voltage Forge). `DA` is a dynamic Proxy: any change of
 * `dataset.style3d` takes effect live.
 */

import { icosaSign } from './network-icons.js';
import { normalizeFloor, normalizeStyle3d, DEFAULT_FLOOR, DEFAULT_STYLE_3D } from './theme-pure.js';

const TRACKS = {
  // G: "Split Sidereal & Vaults" (default): shaft split by a luminous core, faceted threads,
  // halo vaults.
  g: { nom: 'Sidéral Fendu & Voûtes', base: 'a', unite: 'fendu', gardeFut: true, voute: 0.22, aura: { k: 3.4, op: 0.22 },
    sol: 'polaire', solY: 0, trait: 1, bordIle: [1.4, 0.8], disqueIle: [0.15, 0.085], gravureIle: [0.85, 0.5],
    fut: [0.5, 0.1], futRepos: 0.1, socle: 2.5, grille: [12, 8, 0.11], etoiles: 0, vignette: 0.42 },
  // I: "Holographic Tactical Table": stacked leaves, luminous perimeter, double arcs.
  i: { nom: 'Table Tactique Holographique', base: 'b', unite: 'feuillets', ile: 'barriere', voute: 0.26, aura: { jumeau: 0.13, op: 0.6 },
    sol: 'polaire', solY: 0, trait: 0.8, bordIle: [1.2, 0.7], disqueIle: [0.22, 0.12], gravureIle: [0.9, 0.55],
    fut: [1, 0.3], futRepos: 0.1, socle: 2.6, grille: [24, 10, 0.17], etoiles: 0, vignette: 0.6 },
  // J: "Prism & Rays": chiselled crystal prism, thin translucent islands and straight taut
  // beams (no vault).
  j: { nom: 'Prisme & Rayons', base: 'a', unite: 'prisme', gardeFut: true, voute: 0, aura: { k: 2.8, op: 0.2 },
    sol: 'points', solY: 0, trait: 0.9, bordIle: [1.5, 0.85], disqueIle: [0.12, 0.065], gravureIle: [0.85, 0.45],
    fut: [0.45, 0.08], futRepos: 0.08, socle: 2.4, grille: [12, 6, 0.08], etoiles: 0, vignette: 0.42 },
};

/** The active 3D style (`g`, `i`, `j`), read live on `<html data-style3d>`. */
export function currentTrack() {
  try { return normalizeStyle3d(document.documentElement.dataset.style3d); }
  catch (e) { return DEFAULT_STYLE_3D; }
}

/**
 * The dynamic settings of the active style: `px` (fineness of icon canvases), `piste`,
 * `trait` (share of link thickness), edge, disc and engraving of islands ([working, at
 * rest]), shaft gradient ([top, bottom]), base (in column radii), ground grid ([rays,
 * circles, opacity]).
 */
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

/**
 * Indexes around a circle: `n` strokes from r0 to r1; one in `gros` is longer (up to r2) and
 * thicker.
 */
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
//
// Two layers: the body (tinted by the repository) and the sparkle (white: the tool sign and
// reflections). The body keeps an almost opaque background: a line reaching it stops at the
// outline, as before.

export function drawHead(g, m) {
  const tr = stroke();
  g.lineJoin = 'round'; g.lineCap = 'round'; g.strokeStyle = '#ffffff';
  if (tr === 'a') {
    polygon(g, m, 58); g.fillStyle = 'rgba(0,0,0,0.93)'; g.fill();
    // facets: six triangles towards the center, one in two lighter
    for (let i = 0; i < 6; i++) {
      g.beginPath(); g.moveTo(m, m); g.lineTo(...hexa(m, 46, i)); g.lineTo(...hexa(m, 46, i + 1)); g.closePath();
      g.fillStyle = `rgba(255,255,255,${i % 2 ? 0.05 : 0.13})`; g.fill();
    }
    const d = g.createRadialGradient(m, m, 0, m, m, 46);
    d.addColorStop(0, 'rgba(255,255,255,0.22)'); d.addColorStop(1, 'rgba(255,255,255,0)');
    polygon(g, m, 46); g.fillStyle = d; g.fill();
    g.globalAlpha = 0.6; g.lineWidth = 1; polygon(g, m, 46); g.stroke();
    g.globalAlpha = 0.45; g.lineWidth = 0.9;   // the bevel: each vertex joins the inner hexagon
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
    // the markers: a bracket at each vertex, off the hexagon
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
    // the reflection: the two top edges, faded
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
    g.beginPath(); g.moveTo(m, m - 50); g.lineTo(m - 3, m - 56); g.lineTo(m + 3, m - 56); g.closePath(); g.fill();   // the noon index
    sign(g, tool, m, 1.2);
  } else {
    g.lineWidth = 1.2; g.globalAlpha = 0.85;
    for (const a of [0, 1, 2, 3]) {   // the four cardinals
      const c = Math.cos(a * Math.PI / 2), s = Math.sin(a * Math.PI / 2);
      g.beginPath(); g.moveTo(m + 44 * c, m + 44 * s); g.lineTo(m + 50 * c, m + 50 * s); g.stroke();
    }
    g.globalAlpha = 1;
    sign(g, tool, m, 1.25);
  }
}

// -- the account ring ---------------------------------------------------------------------

/**
 * `arc`: false (at rest), true (working: a comet that the scene spins), `'points'` (a
 * background job).
 */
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
    // the comet: a full head, a tail that thins and fades
    // (the scene spins it clockwise)
    trace();
    g.lineCap = 'butt';
    const head = -Math.PI / 2, trails = Math.PI * 0.95, step = 40, lw = tr === 'b' ? 4.2 : 5.6;
    for (let i = 0; i < step; i++) {
      const f = 1 - i / step;
      g.globalAlpha = f ** 1.6; g.lineWidth = 1 + (lw - 1) * f;
      g.beginPath(); g.arc(m, m, 57, head - (trails * (i + 1.15)) / step, head - (trails * i) / step); g.stroke();
    }
    g.globalAlpha = 1;
    if (tr === 'c') {   // the cursor: a triangle pointing to the center
      g.beginPath(); g.moveTo(m, m - 50); g.lineTo(m - 4.5, m - 62); g.lineTo(m + 4.5, m - 62); g.closePath(); g.fill();
    } else { g.beginPath(); g.arc(m, m - 57, lw * 0.62, 0, TAU); g.fill(); }
  } else if (tr === 'b') {
    g.globalAlpha = 0.85; index(g, m, 60, 55.5, 59, 0.8, 5, 52.5, 1.5, 1);
    g.globalAlpha = 0.45; g.lineWidth = 0.7; g.beginPath(); g.arc(m, m, 61, 0, TAU); g.stroke();
  } else if (tr === 'c') {
    // four quarters open at the cardinals, a marker in each opening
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

// -- the machine pill ---------------------------------------------------------------------

export function drawMachine(g, m, letter, background, vivid) {
  const tr = stroke();
  g.fillStyle = background; g.strokeStyle = vivid;
  g.beginPath(); g.arc(m, m, 54, 0, TAU); g.globalAlpha = 0.96; g.fill();
  g.globalAlpha = 1; g.lineWidth = tr === 'b' ? 2.4 : 3.6; g.stroke();
  g.globalAlpha = 0.35; g.lineWidth = 1.2; g.beginPath(); g.arc(m, m, 46.5, 0, TAU); g.stroke();
  if (tr === 'b') { g.globalAlpha = 0.7; index(g, m, 12, 48, 51.5, 1.4); }
  if (tr === 'c') { g.globalAlpha = 0.9; index(g, m, 4, 54, 62, 2.4); }
  g.globalAlpha = 1; g.fillStyle = vivid;
  g.font = '600 60px "Geist Mono", "IBM Plex Mono", monospace';
  g.textAlign = 'center'; g.textBaseline = 'middle';
  g.fillText(letter, m, m + 4);
}

// -- the crystal of a thread -----------------------------------------------------------

export function drawCrystal(g, m) {
  const p = currentTrack();
  const h = 60, w = 48;
  const diamond = (k) => { g.beginPath(); g.moveTo(m, m - h * k); g.lineTo(m + w * k, m); g.lineTo(m, m + h * k); g.lineTo(m - w * k, m); g.closePath(); };
  g.lineJoin = 'round'; g.lineCap = 'round'; g.strokeStyle = '#ffffff';
  if (p === 'i') {
    // I: a beacon: slender double pyramid, equatorial ring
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
    // J: a Tesla core: burning heart, three crossed rings
    const d = g.createRadialGradient(m, m, 0, m, m, 34);
    d.addColorStop(0, 'rgba(255,255,255,1)'); d.addColorStop(0.35, 'rgba(255,255,255,0.75)'); d.addColorStop(1, 'rgba(255,255,255,0)');
    g.fillStyle = d; g.beginPath(); g.arc(m, m, 34, 0, TAU); g.fill();
    g.lineWidth = 2.4;
    for (const a of [0, Math.PI / 3, -Math.PI / 3]) { g.save(); g.translate(m, m); g.rotate(a); g.beginPath(); g.ellipse(0, 0, 60, 20, 0, 0, TAU); g.stroke(); g.restore(); }
    g.globalAlpha = 0.5; g.lineWidth = 1; g.beginPath(); g.arc(m, m, 61, 0, TAU); g.stroke(); g.globalAlpha = 1;
    return;
  }
  // G: a nervous polyhedron: faceted diamond, crossed by a four-point sharp star
  const face = (ax, ay, bx, by, a) => { g.beginPath(); g.moveTo(m, m); g.lineTo(ax, ay); g.lineTo(bx, by); g.closePath(); g.fillStyle = `rgba(255,255,255,${a})`; g.fill(); };
  face(m, m - h, m - w, m, 0.3); face(m, m - h, m + w, m, 0.14); face(m, m + h, m - w, m, 0.1); face(m, m + h, m + w, m, 0.04);
  g.globalAlpha = 0.7; g.lineWidth = 1;
  g.beginPath(); g.moveTo(m, m - h); g.lineTo(m, m + h); g.moveTo(m - w, m); g.lineTo(m + w, m); g.stroke();
  g.globalAlpha = 1; g.lineWidth = 2.8; g.lineJoin = 'miter'; diamond(1); g.stroke();
  g.fillStyle = '#ffffff'; g.beginPath();   // the star: four thin points beyond the edges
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

/** The ring on the ground at the foot of the shaft (tinted by the repository). */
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

/**
 * The shaft gradient: full at the head, fading to the ground (4 × 256 canvas, top of canvas
 * = top of column).
 */
export function drawFut(g, W, H) {
  const [top, bottom] = DA.fut;
  const d = g.createLinearGradient(0, 0, 0, H);
  d.addColorStop(0, `rgba(255,255,255,${top})`);
  d.addColorStop(0.35, `rgba(255,255,255,${bottom + (top - bottom) * 0.5})`);
  d.addColorStop(1, `rgba(255,255,255,${bottom})`);
  g.fillStyle = d; g.fillRect(0, 0, W, H);
}

// -- the islands --------------------------------------------------------------------------

/** The glass of an island: almost empty in the center, denser towards the edge. */
export function drawGlass(g, S) {
  const c = S / 2;
  const d = g.createRadialGradient(c, c, 0, c, c, c);
  d.addColorStop(0, 'rgba(255,255,255,0.3)'); d.addColorStop(0.72, 'rgba(255,255,255,0.55)');
  d.addColorStop(0.95, 'rgba(255,255,255,1)'); d.addColorStop(1, 'rgba(255,255,255,1)');
  g.fillStyle = d; g.beginPath(); g.arc(c, c, c, 0, TAU); g.fill();
}

/**
 * The engraving of an island edge (in white, tinted by the repository): thin lines and
 * indexes inside the edge. `S`: canvas side, island radius = S / 2.
 */
export function drawEngraving(g, S) {
  const p = currentTrack();
  const c = S / 2, u = c;   // u: the radius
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
    // I: telemetry: range circles, fine graduations, aiming cross
    circle(0.94, S / 420, 0.9);
    strokes(120, 0.9, 0.93, S / 900, 0.6, 5);
    strokes(24, 0.86, 0.93, S / 500, 0.9);
    for (const r of [0.72, 0.5, 0.28]) circle(r, S / 800, 0.45, [S / 160, S / 120]);
    g.globalAlpha = 0.25; g.lineWidth = S / 900;
    g.beginPath(); g.moveTo(c - u * 0.86, c); g.lineTo(c + u * 0.86, c); g.moveTo(c, c - u * 0.86); g.lineTo(c, c + u * 0.86); g.stroke();
  } else if (p === 'j') {
    // J: the platform: twelve radial segments, their sharp joints, a hub
    strokes(12, 0.26, 0.97, S / 260, 0.9);
    circle(0.97, S / 300, 1); circle(0.62, S / 500, 0.7); circle(0.26, S / 300, 0.9);
    strokes(48, 0.88, 0.94, S / 700, 0.6, 4);
    g.globalAlpha = 0.5; g.lineWidth = S / 140; g.lineCap = 'butt';   // hazard chevrons on the crown
    for (let i = 0; i < 12; i++) { const t0 = (i + 0.3) / 12 * TAU, t1 = (i + 0.7) / 12 * TAU; g.beginPath(); g.arc(c, c, 0.78 * u, t0, t1); g.stroke(); }
  } else {
    // G: Sidereal: double thin line and chiselled indexes
    circle(0.925, S / 512, 0.6);
    strokes(72, 0.945, 0.965, S / 640, 0.5, 6);
    strokes(12, 0.935, 0.975, S / 340, 0.95);
    circle(0.86, S / 900, 0.3, [S / 256, S / 128]);
  }
  g.globalAlpha = 1;
}

/**
 * The frame of a repository plate (text and pill remain placed by the scene, with the same
 * measures).
 */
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
  // the tint veil, denser at the bottom: the plate takes the light of its island
  g.save(); filePath(b); g.clip(); g.globalAlpha = 0.14; g.fillStyle = col; g.fillRect(0, H * 0.35, W, H);
  g.globalCompositeOperation = 'source-over'; g.restore();
  g.globalAlpha = 0.9; g.lineWidth = b * 1.5; g.strokeStyle = col; filePath(b); g.stroke();
  g.globalAlpha = 1;
}

// -- the scene background -----------------------------------------------------------------

/**
 * Over the ink and aurora: stardust (fixed draw: the same sky at each repaint), the style
 * ambiance and vignetting.
 */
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
  if (stroke() === 'c') {   // the meridians: a barely said grid
    g.strokeStyle = tint; g.globalAlpha = 0.035; g.lineWidth = 1;
    const step = W / 16;
    g.beginPath();
    for (let x = step / 2; x < W; x += step) { g.moveTo(x, 0); g.lineTo(x, H); }
    for (let y = step / 2; y < H; y += step) { g.moveTo(0, y); g.lineTo(W, y); }
    g.stroke(); g.globalAlpha = 1;
  }
  if (p === 'i') {   // I: the table: a base of light under the projection
    const n = g.createRadialGradient(W / 2, H * 0.62, 0, W / 2, H * 0.62, W * 0.55);
    n.addColorStop(0, 'rgba(60,200,255,0.16)'); n.addColorStop(0.5, 'rgba(40,140,255,0.05)'); n.addColorStop(1, 'rgba(40,140,255,0)');
    g.fillStyle = n; g.fillRect(0, 0, W, H);
  }
  if (p === 'j') {   // J: the forge: a glow rising from the bottom
    const n = g.createLinearGradient(0, H * 0.45, 0, H);
    n.addColorStop(0, 'rgba(232,148,90,0)'); n.addColorStop(1, 'rgba(232,148,90,0.055)');
    g.fillStyle = n; g.fillRect(0, 0, W, H);
  }
  const v = g.createRadialGradient(W / 2, H * 0.55, Math.min(W, H) * 0.35, W / 2, H * 0.55, Math.hypot(W, H) * 0.62);
  v.addColorStop(0, 'rgba(0,0,0,0)'); v.addColorStop(1, `rgba(0,0,0,${DA.vignette})`);
  g.fillStyle = v; g.fillRect(0, 0, W, H);
}

// -- the geometry of the 3D units (styles G, I, J) ---------------------------------
//
// What each shape says stays what the column said: height = context used, glow = work. `T`:
// three (`AgoraVendor3D.THREE`).

/** The sag of a vaulted link (share of its length; 0: straight). */
export function vault() { return DA.voute || 0; }

/**
 * The angle turning the sag of a curved link upward (the library sets it sideways, `b × z`,
 * then rotates it by this angle around the link).
 */
export function vaultRotation(a, b) {
  const bx = (b.x - a.x) || 0, by = (b.y - a.y) || 0, bz = (b.z - a.z) || 0;
  const n = Math.hypot(bx, by, bz);
  if (!n) return 0;
  const ux = bx / n, uy = by / n, uz = bz / n;
  // d0: the library sag; h: the top, without its component along the link
  const d0 = bx !== 0 || by !== 0 ? [by, -bx, 0] : [-bz, 0, bx];
  const h = [-uy * ux, 1 - uy * uy, -uy * uz];
  const cx = d0[1] * h[2] - d0[2] * h[1], cy = d0[2] * h[0] - d0[0] * h[2], cz = d0[0] * h[1] - d0[1] * h[0];
  return Math.atan2(cx * ux + cy * uy + cz * uz, d0[0] * h[0] + d0[1] * h[1] + d0[2] * h[2]);
}

let GEO = null;
/**
 * The shared geometries of units, of height 1, foot at the origin (the y scale gives the
 * height). `r`: the radius of a column.
 */
function geometries(T, r) {
  if (GEO) return GEO;
  const footer = (g) => g.translate(0, 0.5, 0);
  const circles = [];
  for (const y of [0, 0.25, 0.5, 0.75, 1]) {
    for (let i = 0; i < 40; i++) {
      const a = i / 40 * TAU, b = (i + 1) / 40 * TAU, k = r * 1.03;
      circles.push(k * Math.cos(a), y, k * Math.sin(a), k * Math.cos(b), y, k * Math.sin(b));
    }
  }
  const scale = [0, 0, 0, 0, 1, 0];
  for (const y of [0, 0.25, 0.5, 0.75, 1]) scale.push(0, y, 0, -r * (y === 0 || y === 1 || y === 0.5 ? 0.6 : 0.35), y, 0);
  const lines = (pts) => new T.BufferGeometry().setAttribute('position', new T.Float32BufferAttribute(pts, 3));
  GEO = {
    tube: footer(new T.CylinderGeometry(r, r, 1, 28, 1, true)),
    coeur: footer(new T.CylinderGeometry(r * 0.64, r * 0.64, 1, 20, 1, false)),
    cercles: lines(circles),
    fente: footer(new T.PlaneGeometry(r * 0.26, 1)),
    halo: footer(new T.PlaneGeometry(r * 1.1, 1)),
    echelle: lines(scale),
    tige: lines([0, 0, 0, 0, 1, 0]),
    feuillets: (() => {   // 60 circles, one per height unit: the drawn range says how many
      const pts = [];
      for (let k = 0; k < 60; k++) for (let i = 0; i < 40; i++) {
        const a = i / 40 * TAU, b = (i + 1) / 40 * TAU, q = r * 1.08;
        pts.push(q * Math.cos(a), k, q * Math.sin(a), q * Math.cos(b), k, q * Math.sin(b));
      }
      return new T.Float32BufferAttribute(pts, 3);
    })(),
    montant: footer(new T.BoxGeometry(r * 0.17, 1, r * 0.17)),
    critique: new T.TorusGeometry(r * 1.12, r * 0.06, 6, 48).rotateX(Math.PI / 2),
  };
  return GEO;
}

/**
 * The unit of a session (in addition to the shaft for `g`, or in its place for `i` and `j`):
 * its objects (to add to the node group), `poser` (each frame) and `peindre` (tint, work,
 * dim, extinguished).
 */
export function makeUnite(T, r, col, tex, additive = true) {
  const shape = DA.unite;
  if (!shape) return null;
  const G = geometries(T, r);
  const blend = additive ? T.AdditiveBlending : T.NormalBlending;
  const M = (o) => new T.MeshBasicMaterial({ transparent: true, depthWrite: false, color: col, ...o });
  const L = (o) => new T.LineBasicMaterial({ transparent: true, depthWrite: false, color: col, ...o });
  const silent = (o) => { o.raycast = () => {}; return o; };
  const gleam = (o) => silent(new T.Sprite(new T.SpriteMaterial({ map: tex.lueur, color: col, transparent: true, depthWrite: false,
    blending: blend, ...o })));
  const tints = [];   // materials that take the repository tint
  const m = (x) => { tints.push(x); return x; };
  let painted = null;
  const tint = (c) => { if (painted !== c) { painted = c; for (const x of tints) x.color.set(c); } };

  if (shape === 'fendu') {
    // G: the shaft of A stays; at its heart, two crossed blades of light (visible from all
    // sides), white-cyan, and their halo in the repository tint.
    const ame = () => silent(new T.Mesh(G.fente, additive
      ? M({ color: '#e8fbff', opacity: 0.5, blending: blend, side: T.DoubleSide })
      : m(M({ opacity: 0.5, blending: blend, side: T.DoubleSide }))));
    const veil = () => silent(new T.Mesh(G.halo, m(M({ opacity: 0.1, blending: blend, side: T.DoubleSide, map: tex.fente }))));
    const a1 = ame(), a2 = ame(), v1 = veil(), v2 = veil();
    a2.rotation.y = v2.rotation.y = Math.PI / 2;
    const burst = gleam({}); tints.push(burst.material);
    for (const o of [v1, v2]) o.renderOrder = 2;
    for (const o of [a1, a2]) o.renderOrder = 3;
    return {
      objets: [v1, v2, a1, a2, burst],
      poser(y, head, H, t, working) {
        const h = Math.max(0.5, y - head);
        for (const o of [a1, a2, v1, v2]) { o.position.y = -y; o.scale.y = h; o.scale.x = o === a1 || o === a2 ? 1 : 1.5; }
        burst.position.y = -head; burst.scale.setScalar(r * (3.2 + (working ? 0.5 * Math.sin(t / 460) : 0)));
      },
      peindre(c, working, dim, off) {
        tint(c);
        // strict ground truth (from user feedback): the central neon is off at rest and only
        // lights up when the agent is working.
        const isActive = !!(working && !off);
        for (const o of [a1, a2]) { o.visible = isActive; o.material.opacity = dim ? 0.08 : 1; }
        for (const o of [v1, v2]) { o.visible = isActive; o.material.opacity = dim ? 0.04 : 0.8; }
        burst.visible = isActive && !dim; burst.material.opacity = 0.7;
      },
    };
  }

  if (shape === 'feuillets') {
    // I: a projected column: stacked rings, one per notch, up to the context used, in a veil
    // of light (no redundant ruler per session); only when working, the central laser axis
    // and projector light up.
    const step = 3.3;
    const geo = new T.BufferGeometry().setAttribute('position', G.feuillets);
    const rings = silent(new T.LineSegments(geo, m(L({ opacity: 0.7, blending: blend }))));
    rings.scale.y = step;
    const veil = silent(new T.Mesh(G.tube, m(M({ opacity: 0.08, blending: blend, side: T.DoubleSide, map: tex.fut }))));
    const axis = silent(new T.LineSegments(G.tige, additive
      ? L({ color: '#eaffff', opacity: 0.9, blending: blend })
      : m(L({ opacity: 0.9, blending: blend }))));
    const spotlight = gleam({}); tints.push(spotlight.material);
    return {
      objets: [veil, rings, axis, spotlight],
      poser(y, head, H, t, working) {
        const h = Math.max(0.5, y - head * 0.4);
        geo.setDrawRange(0, Math.max(1, Math.min(60, Math.floor(h / step) + 1)) * 80);
        rings.position.y = -y + 0.4;
        veil.position.y = -y; veil.scale.y = h;
        axis.position.y = -y; axis.scale.y = h;
        spotlight.position.y = 0; spotlight.scale.setScalar(r * (working ? 5 + 0.6 * Math.sin(t / 380) : 3.2));
      },
      peindre(c, working, dim, off) {
        tint(c);
        const isActive = !!(working && !off);
        rings.material.opacity = dim ? 0.06 : off ? 0.18 : working ? 1 : 0.32;
        veil.material.opacity = dim ? 0.01 : off ? 0.02 : working ? 0.26 : 0.05;
        axis.visible = isActive; axis.material.opacity = dim ? 0.08 : 1;
        spotlight.visible = isActive && !dim; spotlight.material.opacity = 0.85;
      },
    };
  }

  if (shape === 'prisme') {
    // J: a chiselled inner hexagonal prism (sober crystal double edge at rest; luminous
    // faceted heart lit only when the agent works).
    const geoPrism = new T.CylinderGeometry(r * 0.56, r * 0.56, 1, 6).translate(0, 0.5, 0);
    const intEdges = silent(new T.LineSegments(new T.EdgesGeometry(geoPrism), m(L({ opacity: 0.45 }))));
    const ame = silent(new T.Mesh(geoPrism, additive
      ? M({ color: '#eefbff', opacity: 0.9, blending: blend })
      : m(M({ opacity: 0.85, blending: blend }))));
    const halo = silent(new T.Mesh(G.coeur, m(M({ opacity: 0.55, map: tex.fut, blending: blend }))));
    const burst = gleam({}); tints.push(burst.material);
    ame.renderOrder = 3; halo.renderOrder = 2;
    return {
      objets: [intEdges, halo, ame, burst],
      poser(y, head, H, t, working) {
        const h = Math.max(0.5, y - head);
        for (const o of [intEdges, halo, ame]) { o.position.y = -y; o.scale.y = h; }
        if (working) intEdges.rotation.y = t / 1800; else intEdges.rotation.y = Math.PI / 6;
        burst.position.y = -head; burst.scale.setScalar(r * (3.1 + (working ? 0.45 * Math.sin(t / 420) : 0)));
      },
      peindre(c, working, dim, off) {
        tint(c);
        const isActive = !!(working && !off);
        intEdges.material.opacity = dim ? 0.05 : off ? 0.16 : working ? 0.95 : 0.42;
        ame.visible = isActive; ame.material.opacity = dim ? 0.08 : 0.92;
        halo.visible = isActive; halo.material.opacity = dim ? 0.04 : 0.55;
        burst.visible = isActive && !dim; burst.material.opacity = 0.7;
      },
    };
  }

  return null;
}

/**
 * The objects of an island for styles `i` (barrier) and `j` (forge), in place of the
 * standard disc. Nothing for `g` (keeps disc + glass + engraving).
 */
export function makeIsland(T, island, col, tex, additive = true) {
  const shape = DA.ile;
  if (!shape) return null;
  const ti = island.travail ? 0 : 1, R = island.R;
  const blend = additive ? T.AdditiveBlending : T.NormalBlending;
  const M = (o) => new T.MeshBasicMaterial({ transparent: true, depthWrite: false, color: col, ...o });
  const flat = (g, y, o, order = -1, spins = 0) => {
    const x = new T.Mesh(g, M(o));
    x.rotation.x = -Math.PI / 2; x.rotation.z = spins; x.position.set(island.x, y, island.z); x.renderOrder = order;
    return x;
  };
  const side = (r0, r1, h, y, panels, o, spins = 0) => {
    const x = new T.Mesh(new T.CylinderGeometry(r0, r1, h, panels, 1, true), M({ side: T.DoubleSide, ...o }));
    x.position.set(island.x, y, island.z); x.rotation.y = spins; x.renderOrder = -2;
    return x;
  };
  const vivid = island.travail ? 0.95 : 0.55;
  if (shape === 'barriere') {
    // I: a projected perimeter: a low barrier of light, full on the ground and fading
    // upward, around a floor of telemetry circles.
    const h = 11;
    const wall = side(R, R, h, h / 2, 96, { opacity: island.travail ? 0.55 : 0.3, map: tex('tranche'), blending: blend });
    wall.rotation.x = Math.PI;   // the gradient of the slice, flipped: bright on the ground
    return [
      flat(new T.CircleGeometry(R, 96), 0.2, { opacity: DA.disqueIle[ti], map: tex('verre'), blending: blend }, -2),
      flat(new T.CircleGeometry(R, 128), 0.3, { opacity: DA.gravureIle[ti], map: tex('gravure'), blending: blend }),
      wall,
      flat(new T.RingGeometry(R - 0.35, R, 160, 1), h, { opacity: vivid * 0.5, side: T.DoubleSide, blending: blend }),
      flat(new T.RingGeometry(R - DA.bordIle[ti], R, 160, 1), 0.4, { opacity: vivid, side: T.DoubleSide }),
    ];
  }
  if (shape === 'forge') {
    // J: a heavy mechanical platform: dark metal, twelve segments with sharp joints, and
    // underneath an intense glow that overflows.
    const ep = 9, Rb = R * 0.92;
    return [
      flat(new T.PlaneGeometry(R * 3.6, R * 3.6), -ep - 0.3, { opacity: island.travail ? 0.95 : 0.45, map: tex('lueur'), blending: blend }, -4),
      flat(new T.RingGeometry(Rb - 2.2, Rb, 128, 1), -ep + 0.1, { opacity: island.travail ? 1 : 0.6, side: T.DoubleSide, blending: blend }, -3),
      side(R, Rb, ep, -ep / 2, 64, { color: '#1c222e', opacity: 0.96 }),
      flat(new T.CircleGeometry(R, 96), 0.2, { color: '#121722', opacity: 0.94 }, -2),
      flat(new T.CircleGeometry(R, 128), 0.3, { opacity: DA.gravureIle[ti], map: tex('gravure') }),
      flat(new T.RingGeometry(R - DA.bordIle[ti], R, 160, 1), 0.4, { opacity: vivid, side: T.DoubleSide }),
    ];
  }
  return null;
}

/** The gradient of an island slice: bright on top, fading downward. */
export function drawSlice(g, W, H) {
  const d = g.createLinearGradient(0, 0, 0, H);
  d.addColorStop(0, 'rgba(255,255,255,1)'); d.addColorStop(0.12, 'rgba(255,255,255,0.6)'); d.addColorStop(1, 'rgba(255,255,255,0.08)');
  g.fillStyle = d; g.fillRect(0, 0, W, H);
}

/** The halo of a slot (G): a line of light, faded on its edges. */
export function drawHaloSlot(g, W, H) {
  const d = g.createLinearGradient(0, 0, W, 0);
  d.addColorStop(0, 'rgba(255,255,255,0)'); d.addColorStop(0.5, 'rgba(255,255,255,1)'); d.addColorStop(1, 'rgba(255,255,255,0)');
  g.fillStyle = d; g.fillRect(0, 0, W, H);
}

/** The arc crown of a working chamber (J): nine broken lightning bolts, radiating. */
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
