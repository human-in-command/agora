/*
 * Odea v2 — the user's interface, network-textures.js:
 * the canvas textures of the Network scene: background, human gradient ring, tool icons and
 * the textures of the Plain rendering. Owner of the texture caches (`graph.icones`,
 * `graph.anneauH`, `graph.fond`); closed list of textures = the functions exported here.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { DA, drawBurst, drawCrystal, drawDisk, drawFut, drawHead, drawRing, drawRingHuman, drawSky } from './network-style.js';
import { graph } from './network-graph.js';
import { LIGHT } from './network-pure.js';
import { iconShape, iconSign } from './network-icons.js';
import { paletteScene } from './network.js';

// -- the scene background -------------------------------------------
//
// No more flat #050a0f: the ink (or pearl) of the theme and its aurora, painted into a
// screen texture (scene.background), the same as the page aurora (tokens
// `--scene-aurore-1..3`), under glow and mist. A texture has the panel's proportion (three
// stretches the screen background), redone on resize and theme change; a ±1/255 grain breaks
// the gradient steps on ink.
export function backgroundTexture(V) {
  const P = paletteScene();
  const host = graph.host;
  const W = 1600;
  const H = Math.max(160, Math.round(W * ((host && host.clientHeight) || 500) / ((host && host.clientWidth) || 800)));
  const c = document.createElement('canvas');
  c.width = W; c.height = H;
  const g = c.getContext('2d');
  g.fillStyle = P.fond; g.fillRect(0, 0, W, H);
  const task = (cx, cy, rx, ry, col) => {
    g.save(); g.translate(cx * W, cy * H); g.scale(rx * W, ry * H);
    const d = g.createRadialGradient(0, 0, 0, 0, 0, 1);
    d.addColorStop(0, col); d.addColorStop(1, 'rgba(0,0,0,0)');
    g.fillStyle = d; g.beginPath(); g.arc(0, 0, 1, 0, Math.PI * 2); g.fill(); g.restore();
  };
  task(0.18, 0.05, 0.62, 0.62, P.aurore[0]);   // violet, top left
  task(0.90, 0.18, 0.50, 0.55, P.aurore[1]);   // cyan, right
  task(0.50, 1.10, 0.75, 0.62, P.aurore[2]);   // deep violet, under the scene
  const img = g.getImageData(0, 0, W, H);
  for (let i = 0; i < img.data.length; i += 4) {
    const n = (Math.random() - 0.5) * 2;
    img.data[i] += n; img.data[i + 1] += n; img.data[i + 2] += n;
  }
  g.putImageData(img, 0, 0);
  if (!P.clair) drawSky(g, W, H, P.electron.tete);   // stardust, style ambiance and vignetting
  const t = new V.THREE.CanvasTexture(c);
  t.colorSpace = V.THREE.SRGBColorSpace;
  if (graph.fond) graph.fond.dispose();
  graph.fond = t;
  return t;
}

/**
 * The ring of a human as a gradient (violet -> cyan): vertex colors on a copy of the torus,
 * redone on palette change.
 */
export function gradientRing(V, Hc) {
  const P = paletteScene();
  Hc = Hc || P.humain;
  const key = `${P.version}|${Hc === P.invite ? 'i' : Hc === P.inviteClos ? 'c' : 'h'}`;   // the guest has its own
  if (!graph.anneauH) graph.anneauH = new Map();
  if (graph.anneauH.has(key)) return graph.anneauH.get(key);
  const geo = graph.geo.ring.clone();
  const pos = geo.attributes.position;
  const a = new V.THREE.Color(Hc.de), b = new V.THREE.Color(Hc.a);
  const col = new Float32Array(pos.count * 3);
  const c = new V.THREE.Color();
  for (let i = 0; i < pos.count; i++) {
    const t = 0.5 + 0.5 * Math.cos(Math.atan2(pos.getY(i), pos.getX(i)));
    c.copy(a).lerp(b, t);
    col[i * 3] = c.r; col[i * 3 + 1] = c.g; col[i * 3 + 2] = c.b;
  }
  geo.setAttribute('color', new V.THREE.BufferAttribute(col, 3));
  for (const [k, g] of graph.anneauH) if (!k.startsWith(`${P.version}|`)) { g.dispose(); graph.anneauH.delete(k); }
  graph.anneauH.set(key, geo);
  return geo;
}

// -- session icons ---------------------------------------------
//
// Drawn once in a canvas, in white: the sprite tints them (repository color for the icon,
// account color for the ring). The tool sign is hollowed out (the scene shows through):
// asterisk for Claude Code, cube for Cursor, Z for ZCode, dot for another tool.
const ICON_PX = 128;

/**
 * the canvas is finer than its frame (`DA.px` pixels for `ICON_PX` units): drawings keep
 * their measures, the line stays sharp up close.
 * @returns {[HTMLCanvasElement, CanvasRenderingContext2D]}
 */
function iconCanvas() {
  const px = /** @type {{ px: number }} */ (DA).px;
  const c = document.createElement('canvas');
  c.width = c.height = px;
  const g = c.getContext('2d');
  g.scale(px / ICON_PX, px / ICON_PX);
  return [c, g];
}

function texture(c) {
  const t = new graph.V.THREE.CanvasTexture(c);
  t.colorSpace = graph.V.THREE.SRGBColorSpace;
  t.anisotropy = 8;
  return t;
}

/** An icon texture kept under `cle`, drawn once by `dessin(g, m)`. */
export function icon(key, drawing) {
  if (!graph.icones) graph.icones = new Map();
  if (graph.icones.has(key)) return graph.icones.get(key);
  const [c, g] = iconCanvas();
  drawing(g, ICON_PX / 2);
  const t = texture(c);
  graph.icones.set(key, t);
  return t;
}

export function iconTexture(tool) {
  if (!graph.icones) graph.icones = new Map();
  if (graph.icones.has(tool)) return graph.icones.get(tool);
  const [c, g] = iconCanvas();
  const m = ICON_PX / 2;
  g.fillStyle = '#ffffff';
  g.beginPath();
  iconShape(g, tool, m);
  g.closePath();
  g.fill();
  // the sign, hollowed
  g.globalCompositeOperation = 'destination-out';
  g.strokeStyle = '#000'; g.fillStyle = '#000'; g.lineCap = 'round'; g.lineJoin = 'round';
  iconSign(g, tool, m);
  const t = texture(c);
  graph.icones.set(tool, t);
  return t;
}

/**
 * The dot of a session in the "Plain" rendering: a full disc, tinted like the tool icon.
 */
export function diskTexture() {
  return icon('disque', (g, m) => drawDisk(g, m));
}

/** The sign of a session in the "Plain" rendering. */
export function textureIcosa() {
  return icon('icosa', (g, m) => drawHead(g, m));
}

/**
 * the sparkle of a session head: the tool sign and reflections, in white, placed on the
 * tinted body.
 */
export function burstTexture(tool) {
  return icon(`eclat:${tool}`, (g, m) => drawBurst(g, tool, m));
}

/** The gradient of a column shaft. */
export function textureFut() { return stripTexture('fut', 4, 256, drawFut); }

/** A small gradient texture kept under `cle` (shaft, slot halo). */
export function stripTexture(key, W, H, drawing) {
  if (!graph.icones) graph.icones = new Map();
  if (graph.icones.has(key)) return graph.icones.get(key);
  const c = document.createElement('canvas');
  c.width = W; c.height = H;
  drawing(c.getContext('2d'), W, H);
  const t = texture(c);
  graph.icones.set(key, t);
  return t;
}

/** The diamond of a thread in the "Plain" rendering ("crystal" of the mockup). */
export function crystalTexture() {
  return icon('cristal', (g, m) => drawCrystal(g, m));
}

/** The dotted ring of the human ("Plain" rendering). */
export function humanRingTexture() {
  return icon('humain-anneau', (g, m) => drawRingHuman(g, m));
}

/**
 * The account ring: full and thin at rest; working (`arc`), a thick arc on a light circle,
 * spun by `anime`; a background job (`'points'`), a circle of dots, still.
 */
export function ringTexture(arc) {
  const key = arc === 'points' ? 'anneau-points' : arc ? 'anneau-arc' : 'anneau';
  return icon(key, (g, m) => drawRing(g, m, arc));
}

/**
 * The glow texture: a gradient disc, full at the center (`haloCoeur` of the radius) then
 * faded to the edge. White: color comes from the material.
 */
let gleam = null;   // the glow texture, created on demand
export function gleamTexture() {
  if (gleam) return gleam;
  const c = document.createElement('canvas');
  c.width = c.height = 128;
  const g = c.getContext('2d');
  const d = g.createRadialGradient(64, 64, 0, 64, 64, 64);
  d.addColorStop(0, 'rgba(255,255,255,1)');
  d.addColorStop(LIGHT.haloCoeur, 'rgba(255,255,255,0.45)');
  d.addColorStop(1, 'rgba(255,255,255,0)');
  g.fillStyle = d; g.fillRect(0, 0, 128, 128);
  gleam = new graph.V.THREE.CanvasTexture(c);
  return gleam;
}
