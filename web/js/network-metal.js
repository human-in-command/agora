/*
 * Odea v2 — the user's interface, network-metal.js:
 * the Editorial PBR metallic foundation of the Network scene: metal config read from the
 * theme tokens, generated environment map, gold and silver materials. Owner of
 * `cachedMetalCfg`; gold = the human only, silver = the rest (closed pair of materials).
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { graph } from './network-graph.js';
import { paletteScene } from './network.js';

// -- Editorial PBR metallic foundation ----------------------------------------
//
// Strictly scoped to the Editorial palette (`paletteScene().editorial`):
// builds a procedural studio PMREM environment map, warm/cool directional
// lighting, and MeshStandardMaterial factories for metallic gold (humans) and
// brushed silver (platform rims, column armatures, org/team orbital rings).
// Non-Editorial palettes keep their existing MeshBasicMaterial rendering and
// null scene.environment unchanged.

const EDITORIAL_METAL_DEFAULTS = {
  goldDark: 0xe6c373,
  goldLight: 0xb88f3b,
  silverDark: 0xb6c0ce,
  silverLight: 0x8a929e,
  envDark: 1.35,
  envLight: 1.0,
  goldRoughness: 0.22,
  silverRoughness: 0.26,
};

let cachedMetalCfg = null;

/**
 * Reads optional Editorial metallic CSS variables from `:root` with safe
 * built-in defaults, cached per `paletteScene().version`.
 */
/** Forget the config read from the tokens (theme change): the next read redoes it. */
export function forgetMetalConfig() { cachedMetalCfg = null; }

export function editorialMetalConfig() {
  const P = paletteScene();
  if (cachedMetalCfg && cachedMetalCfg.version === P.version) return cachedMetalCfg;
  let cs = null;
  try { cs = getComputedStyle(document.documentElement); } catch (e) { /* outside browser */ }
  const readVar = (name) => (cs ? cs.getPropertyValue(name).trim() : '');
  const readNum = (name, fallback, min, max) => {
    const raw = readVar(name);
    if (!raw) return fallback;
    const n = Number(raw);
    return Number.isFinite(n) ? Math.min(max, Math.max(min, n)) : fallback;
  };
  const light = !!P.clair;
  cachedMetalCfg = {
    version: P.version,
    light,
    goldColor: readVar('--scene-metal-or') || (light ? EDITORIAL_METAL_DEFAULTS.goldLight : EDITORIAL_METAL_DEFAULTS.goldDark),
    silverColor: readVar('--scene-metal-argent') || (light ? EDITORIAL_METAL_DEFAULTS.silverLight : EDITORIAL_METAL_DEFAULTS.silverDark),
    envIntensity: readNum('--scene-metal-env', light ? EDITORIAL_METAL_DEFAULTS.envLight : EDITORIAL_METAL_DEFAULTS.envDark, 0, 4),
    goldRoughness: readNum('--scene-metal-or-rugosite', EDITORIAL_METAL_DEFAULTS.goldRoughness, 0.04, 1),
    silverRoughness: readNum('--scene-metal-argent-rugosite', EDITORIAL_METAL_DEFAULTS.silverRoughness, 0.04, 1),
  };
  return cachedMetalCfg;
}

/**
 * Generates a lightweight equirectangular studio reflection map on an offscreen
 * canvas (warm champagne key softbox + cool silver rim softbox + zenith band)
 * and prefilters it via PMREMGenerator for PBR metallic specular highlights.
 */
function buildEditorialEnvMap(G, V, isLight) {
  const W = 512, H = 256;
  const c = document.createElement('canvas');
  c.width = W; c.height = H;
  const g = c.getContext('2d');

  // Base studio dome gradient
  const bg = g.createLinearGradient(0, 0, 0, H);
  if (isLight) {
    bg.addColorStop(0.0, 'rgb(232,228,220)');
    bg.addColorStop(0.46, 'rgb(196,192,184)');
    bg.addColorStop(0.54, 'rgb(112,108,102)');
    bg.addColorStop(1.0, 'rgb(156,152,144)');
  } else {
    bg.addColorStop(0.0, 'rgb(14,16,24)');
    bg.addColorStop(0.46, 'rgb(24,27,36)');
    bg.addColorStop(0.54, 'rgb(12,14,20)');
    bg.addColorStop(1.0, 'rgb(8,9,13)');
  }
  g.fillStyle = bg;
  g.fillRect(0, 0, W, H);

  const softbox = (cx, cy, rx, ry, inner, mid) => {
    g.save();
    g.translate(cx * W, cy * H);
    g.scale(rx * W, ry * H);
    const rad = g.createRadialGradient(0, 0, 0, 0, 0, 1);
    rad.addColorStop(0, inner);
    rad.addColorStop(0.42, mid);
    rad.addColorStop(1, 'rgba(0,0,0,0)');
    g.fillStyle = rad;
    g.beginPath();
    g.arc(0, 0, 1, 0, Math.PI * 2);
    g.fill();
    g.restore();
  };

  if (isLight) {
    // Dark graphite contrast ribs so bronze gold & silver show crisp metallic bands on alabaster
    softbox(0.28, 0.44, 0.16, 0.24, 'rgba(26,28,34,0.72)', 'rgba(42,44,52,0.34)');
    softbox(0.76, 0.48, 0.15, 0.22, 'rgba(28,30,36,0.68)', 'rgba(46,48,56,0.30)');
    // Bright studio softboxes for crisp specular glints
    softbox(0.18, 0.22, 0.18, 0.14, 'rgba(255,253,246,1.0)', 'rgba(255,244,218,0.62)');
    softbox(0.64, 0.24, 0.16, 0.13, 'rgba(248,252,255,0.96)', 'rgba(220,230,246,0.52)');
    softbox(0.48, 0.08, 0.42, 0.08, 'rgba(255,252,244,0.88)', 'rgba(245,240,228,0.40)');
  } else {
    // Warm-champagne key softbox (primary metallic glint)
    softbox(0.20, 0.24, 0.19, 0.15, 'rgba(255,246,220,1.0)', 'rgba(244,208,136,0.55)');
    // Secondary warm studio strip
    softbox(0.42, 0.36, 0.11, 0.06, 'rgba(255,240,204,0.85)', 'rgba(228,188,116,0.32)');
    // Cool-silver rim softbox (opposite side for specular contrast)
    softbox(0.72, 0.26, 0.17, 0.14, 'rgba(236,244,255,0.98)', 'rgba(176,196,228,0.45)');
    // Overhead studio zenith band (catches horizontal rings & platform bezels)
    softbox(0.50, 0.09, 0.44, 0.08, 'rgba(255,250,238,0.80)', 'rgba(220,226,240,0.30)');
    // Subtle warm/cool horizon sheen
    softbox(0.12, 0.50, 0.22, 0.05, 'rgba(232,202,148,0.42)', 'rgba(180,152,104,0.16)');
    softbox(0.84, 0.50, 0.20, 0.05, 'rgba(196,212,236,0.38)', 'rgba(140,160,192,0.14)');
  }

  const tex = new V.THREE.CanvasTexture(c);
  tex.mapping = V.THREE.EquirectangularReflectionMapping;
  tex.colorSpace = V.THREE.SRGBColorSpace;
  const pmrem = new V.THREE.PMREMGenerator(G.renderer());
  if (typeof pmrem.compileEquirectangularShader === 'function') pmrem.compileEquirectangularShader();
  const rt = pmrem.fromEquirectangular(tex);
  tex.dispose();
  pmrem.dispose();
  return rt;
}

/**
 * Releases Editorial PBR GPU resources (PMREM render target, studio lights)
 * and restores the renderer tone mapping state.
 */
export function disposeEditorialPbr(G) {
  const pbr = graph.pbr;
  if (!pbr) return;
  const scene = G && G.scene ? G.scene() : null;
  if (scene) {
    if (scene.environment === (pbr.envRT && pbr.envRT.texture)) scene.environment = null;
    if (pbr.lights) scene.remove(pbr.lights);
  }
  if (pbr.envRT) pbr.envRT.dispose();
  try {
    const renderer = G && G.renderer ? G.renderer() : null;
    if (renderer && pbr.prevToneMapping !== undefined) {
      renderer.toneMapping = pbr.prevToneMapping;
      renderer.toneMappingExposure = pbr.prevExposure;
    }
  } catch (e) { /* renderer unavailable */ }
  graph.pbr = null;
}

/**
 * Activates, updates, or tears down the Editorial PBR studio lighting and
 * procedural environment map according to the active palette and theme.
 */
export function syncEditorialPbr(G, V) {
  if (!G || !V || !V.THREE) return;
  const P = paletteScene();
  if (!P.editorial) {
    disposeEditorialPbr(G);
    return;
  }
  const isLight = !!P.clair;
  const scene = G.scene();
  if (graph.pbr && graph.pbr.isLight === isLight) {
    if (graph.pbr.envRT) scene.environment = graph.pbr.envRT.texture;
    return;
  }
  const prevToneMapping = graph.pbr ? graph.pbr.prevToneMapping : undefined;
  const prevExposure = graph.pbr ? graph.pbr.prevExposure : undefined;
  disposeEditorialPbr(G);

  const renderer = G.renderer();
  const savedTone = prevToneMapping !== undefined ? prevToneMapping : renderer.toneMapping;
  const savedExp = prevExposure !== undefined ? prevExposure : renderer.toneMappingExposure;
  if (!isLight && V.THREE.ACESFilmicToneMapping !== undefined) {
    renderer.toneMapping = V.THREE.ACESFilmicToneMapping;
    renderer.toneMappingExposure = 1.08;
  } else if (V.THREE.NoToneMapping !== undefined) {
    renderer.toneMapping = V.THREE.NoToneMapping;
    renderer.toneMappingExposure = 1.0;
  }

  const envRT = buildEditorialEnvMap(G, V, isLight);
  scene.environment = envRT.texture;

  const lights = new V.THREE.Group();
  lights.name = 'editorial-pbr-lights';
  const warmKey = new V.THREE.DirectionalLight(0xfff1d6, isLight ? 2.1 : 2.8);
  warmKey.position.set(180, 260, 220);
  const coolRim = new V.THREE.DirectionalLight(0xd8e6ff, isLight ? 1.4 : 1.9);
  coolRim.position.set(-220, 150, -180);
  const hemi = new V.THREE.HemisphereLight(
    isLight ? 0xfbf8f0 : 0xdfe6f5,
    isLight ? 0x8f887c : 0x26221b,
    isLight ? 0.9 : 0.65,
  );
  lights.add(warmKey, coolRim, hemi);
  scene.add(lights);

  graph.pbr = { isLight, envRT, lights, prevToneMapping: savedTone, prevExposure: savedExp };
}

/** Metallic gold PBR material for Editorial human nodes and rings. */
export function editorialGoldMat(V, opts = {}) {
  const cfg = editorialMetalConfig();
  const base = new V.THREE.Color(opts.color !== undefined ? opts.color : cfg.goldColor);
  const emissive = base.clone().multiplyScalar(cfg.light ? 0.14 : 0.18);
  return new V.THREE.MeshStandardMaterial({
    color: base,
    metalness: 0.92,
    roughness: cfg.goldRoughness,
    envMapIntensity: cfg.envIntensity,
    emissive,
    emissiveIntensity: 1,
    transparent: true,
    ...opts,
  });
}

/** Brushed silver/platinum PBR material for Editorial rims, armatures, and orbital rings. */
export function editorialSilverMat(V, opts = {}) {
  const cfg = editorialMetalConfig();
  const base = new V.THREE.Color(opts.color !== undefined ? opts.color : cfg.silverColor);
  const emissive = base.clone().multiplyScalar(cfg.light ? 0.12 : 0.16);
  return new V.THREE.MeshStandardMaterial({
    color: base,
    metalness: 0.88,
    roughness: cfg.silverRoughness,
    envMapIntensity: cfg.envIntensity,
    emissive,
    emissiveIntensity: 1,
    transparent: true,
    ...opts,
  });
}
