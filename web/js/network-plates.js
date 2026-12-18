/*
 * Odea v2 — the user's interface, network-plates.js:
 * the plates and ground textures of the Network islands layout: a repository plate (name,
 * working pill), the island disc textures, the team quarter plates and the fade of an island.
 * Owner of the plate caches (`graph.quarterPlates` and the plate texture map).
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { $ } from './core.js';
import { drawEngraving, drawFramePlate, drawGlass, drawSlice } from './network-style.js';
import { graph } from './network-graph.js';
import { paletteScene } from './network.js';

/**
 * The plate of a repository: its name in capitals on a low one-line plate, edged in its
 * color; the number working as a green pill (nothing when nobody works).
 */
export function plateTexture(name, col, deck) {
  const P = paletteScene();
  const cs = getComputedStyle(document.documentElement);
  // the page tokens (background, "working" green); the scene background color as fallback
  const background = cs.getPropertyValue('--bg').trim() || P.fond;
  const alive = cs.getPropertyValue('--live').trim() || P.vif;
  const mono = cs.getPropertyValue('--mono').trim() || 'monospace';
  const px = 144, text = String(name).toUpperCase();   // twice thinner, same proportions
  const c = document.createElement('canvas'), g = c.getContext('2d');
  g.font = `700 ${px}px ${mono}`;
  const wn = g.measureText(text).width, pad = px * 0.32, pr = px * 0.42;
  const wp = deck ? pr * 2 + px * 0.25 : 0;
  c.width = Math.ceil(wn + pad * 2 + wp); c.height = Math.ceil(px * 1.3);
  const W = c.width, H = c.height;
  drawFramePlate(g, W, H, px, col, background, P.clair);
  g.font = `700 ${px}px ${mono}`; g.fillStyle = col; g.textAlign = 'left'; g.textBaseline = 'middle';
  g.fillText(text, pad, H / 2 + px * 0.04);
  if (deck) {
    const cx = pad + wn + px * 0.25 + pr, cy = H / 2;
    g.beginPath(); g.arc(cx, cy, pr, 0, Math.PI * 2);
    if (P.editorial) {
      g.fillStyle = cs.getPropertyValue('--panel-2').trim() || background;
      g.fill();
      g.lineWidth = Math.max(4, px * 0.08);
      g.strokeStyle = cs.getPropertyValue('--line').trim() || P.gris;
      g.stroke();
      g.font = `700 ${px * 0.62}px ${cs.getPropertyValue('--sans').trim() || 'sans-serif'}`;
      g.fillStyle = cs.getPropertyValue('--text').trim() || P.vif; g.textAlign = 'center';
      g.fillText(String(deck), cx, cy + px * 0.04);
    } else {
      g.fillStyle = alive; g.fill();
      g.font = `800 ${px * 0.62}px ${cs.getPropertyValue('--sans').trim() || 'sans-serif'}`;
      g.fillStyle = background; g.textAlign = 'center';
      g.fillText(String(deck), cx, cy + px * 0.04);
    }
  }
  const t = new graph.V.THREE.CanvasTexture(c);
  t.colorSpace = graph.V.THREE.SRGBColorSpace; t.anisotropy = 8;
  return { t, W, H, px };
}

/**
 * performance: island textures (512 px engraving, 256 px glass, glow, slice) are identical
 * in white from one island to another (the material tints them): kept once in `graph.icones`
 * instead of allocating a 2048×2048 canvas (16 MB VRAM) per repository!
 */
export function islandTexture(what) {
  if (!graph.icones) graph.icones = new Map();
  const key = `ile:${what}`;
  if (graph.icones.has(key)) return graph.icones.get(key);
  const c = document.createElement('canvas');
  if (what === 'tranche') { c.width = 4; c.height = 128; drawSlice(c.getContext('2d'), 4, 128); }
  else if (what === 'lueur') {
    c.width = c.height = 128;
    const g = c.getContext('2d'), d = g.createRadialGradient(64, 64, 0, 64, 64, 64);
    d.addColorStop(0, 'rgba(255,255,255,1)'); d.addColorStop(0.35, 'rgba(255,255,255,0.35)'); d.addColorStop(1, 'rgba(255,255,255,0)');
    g.fillStyle = d; g.fillRect(0, 0, 128, 128);
  } else {
    const S = what === 'verre' ? 256 : 512;
    c.width = c.height = S;
    (what === 'verre' ? drawGlass : drawEngraving)(c.getContext('2d'), S);
  }
  const t = new graph.V.THREE.CanvasTexture(c);
  t.colorSpace = graph.V.THREE.SRGBColorSpace; t.anisotropy = 4;
  t.userData = { partage: true };
  graph.icones.set(key, t);
  return t;
}

/** A pale (emptied) island: every material at its share of its own opacity. */
export function fadeIsland(opacities, fade = 1) {
  for (const [material, opacity] of opacities) material.opacity = opacity * fade;
}

/** The plate of a team quarter, kept: the circles are redrawn at each step of a glide. */
export function quarterPlate(name, col) {
  const key = [name, col, paletteScene().version].join('|');
  if (!graph.quarterPlates) graph.quarterPlates = new Map();
  if (!graph.quarterPlates.has(key)) {
    const plate = plateTexture(name, col, 0);
    plate.t.userData = { partage: true };
    graph.quarterPlates.set(key, plate);
  }
  return graph.quarterPlates.get(key);
}
