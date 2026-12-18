/*
 * Odea v2 — the user's interface, network-scene.js:
 * the 3D scene of the Network view: bundle loading, graph, renderings, 1:1 thread by double
 * click, tooltips.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { localizeServerText, tn, tp } from './i18n-pure.js';
import { presenceLine } from './guest-presence-pure.js';
import { $, sessionAddress, ago, all, api, appendAll, clear, errorBox, sessionState,
  agoView, h, navigate, HUMAN_TYPE, doSessionName, statePill, plural, textPresence, toolLabel } from './core.js';
import { current } from './state.js';
import { unfilteredPath } from './context-filter-pure.js';
import { agentColor, repoSlot, repoColor, STATE_THREAD, sceneWindow, colorsThread, fmtNum, HALO_K, hlRow, threadLiveliness,
  colorsHuman, openGuest, LINK_OP, loadNetwork, forgetPalette, paletteScene, dataClean, windowCleanH, openOvSheet, openOvSessionSheet,
  doOpenDrawer, getNetworkLayers, periodLabel, REDUCED,
  renderNetwork, SLOT_COLORS, colorTemp, temperature, temperatureSerie, replayCut } from './network.js';
import { measureAge, GAUGE_THRESHOLD } from './participants.js';
import { measureState, contextText } from './sessions-pure.js';
import { readActivity, markGraph, activitySession } from './activity.js';
import { createFilterBar, filterKinds, networkFilter } from './network-filter.js';
import { fadeStep, filterCounts, heldSessions, inDisc, inWedge, keptForState, keptNodes, scheduledThreads,
  seatedCodes } from './network-filter-pure.js';
import { t as tr } from './i18n.js';
import { duration, knownState, sessionActivityState, isBackgroundJobDetail, kTokens, tokensPerHourText } from './activity-pure.js';
import { collectB2SharingModel, hasActiveSharing, isLiaison, nodeVisibleUnderLayers, organizationSummary, teamGroups, outsideRepo, teamLabel, threadLinks, who } from './share-pure.js';
import { hoverNeighborhood } from './neighborhood-pure.js';
import { liveContextMetrics, showsHibernatedBadge } from './warm-hibernate-pure.js';
import { sessionAnswerLine } from './session-answer-pure.js';
import { modelPill } from './model-pure.js';
import { ARRIVAL, advance, startBase, createIgnition, createWaiter, createQueue, createSwipe, createDeliveries, createReread, decide,
  arrivalBrake, recordDeliveryImpact, arrivalPlan, workingSynced,
  mustReread, ELECTRONS, electronLook, LIGHT, rebuildState, outOfFrame, newIds, humanDeliveries, recordDeliveries, recordMessages,
  humanParticipations, schedule, takeBack, retain, volumeUpTo,
  sizeScale, permanentTags, armedWakeup, labelRankG5, sessionFactsText, drawnThreadSessions, drawnSessionThreadCount, drawnHumanThreads, drawnHumanThreadCount, treeStrength, sceneHierarchy, treeLink, treeMass, visibleRepoName, longPeriod, separationOn, separateRepos,
  relativeSize, accountOf, TOKENS_CURVE, DAY_CURVE, lastActivity, layoutIslets, machineOf, tokenSeries, curvePath, toolOf, fogDensity,
  tierAge, livelinessState, threadDressing, strokeTint, LIVELINESS,
  framingBox, FRAMING, framingCorrection, createSceneLoop, zoneMargins,
  threadLineKind, g5LinkOpacity, g5LinkWidth, dashedIndex } from './network-pure.js';
import { formatAgentAddress } from './agent-address-pure.js';
import { repoBase, freeColor } from './tints-pure.js';
import { iconShape, iconSign } from './network-icons.js';
import { sessionBands, dressBands, LABEL_K } from './network-bands.js';
import { paintColumn } from './network-column.js';
import { createWaves } from './network-waves.js';
import { waveCount, wavePhase, waveStrength } from './network-waves-pure.js';
import { DA, drawRing, drawRingHuman, drawFramePlate, drawSky, drawCrystal, drawDisk, drawBurst,
  drawCrown, drawFut, drawEngraving, drawHaloSlot, drawHead,
  drawSlice, drawGlass, makeIsland, makeUnite, vaultRotation, vault } from './network-style.js';
import { G5, GLIDE, NO_REPOSITORY, withSomeoneElse, layoutG5, columnHead, vaultPoint } from './network-g5-pure.js';
import { humanPresenceLine, humanLastMessageText, presenceHaloOpacity, humanThreadIdsByUser } from './human-presence-pure.js';
import { clockIcon } from './wakeups-display.js';
import { dateOrTime, wakeupTip } from './wakeups-display-pure.js';
import { themeGroup } from './theme.js';

// -- the 3D graph ------------------------------------------------------------------
//
// three.js arrives through `window.AgoraVendor3D` (bundle served by the instance, loaded
// before this script). Nodes and links keep their object from one refresh to the next: their
// place is not recomputed from zero, the scene does not rebuild. The scene is organized by
// thread: threads are the anchors (charge -150; short links), a radial force attracts active
// ones to the center and pushes off ones to the edge; sessions group around the threads
// where they speak, a very connected session places itself between several threads.

// The 3D bundle, lazy: "For You" is the home, 3D a secondary tab; the vendor (~1.6 MB, one
// week of server cache) only arrives at the first opening of the view. Injection of a
// same-origin <script>: the CSP script-src 'self' accepts it.
let bundle3d = 'absent';            // absent -> chargement -> pret | echec
const bundle3dWaits = [];

export function loadBundle3d() {
  if (bundle3d !== 'absent') return;
  // on phones, the activity monitor replaces the scene; the bundle only arrives if the
  // screen switches to desktop format.
  if (window.matchMedia('(max-width: 899px)').matches) return;
  bundle3d = 'chargement';
  const s = document.createElement('script');
  s.src = '/static/vendor/agora-3d.js';
  const end = (ok) => {
    bundle3d = ok ? 'pret' : 'echec';
    const waits = bundle3dWaits.splice(0);
    for (const cb of waits) cb();
  };
  s.onload = () => end(true);
  s.onerror = () => end(false);
  document.head.appendChild(s);
}

/**
 * `cb` as soon as the bundle is there (right away if already); the request leaves as needed:
 * several waits make a single load.
 */
function whenBundle3d(cb) {
  if (bundle3d === 'pret') { cb(); return; }
  bundle3dWaits.push(cb);
  loadBundle3d();
}

export function resumeScene() {
  if (graph.G) graph.G.resumeAnimation();
  if (graph.boucle) graph.boucle.reveiller();
}

export function pauseScene() {
  if (graph.boucle) graph.boucle.arreter();
  if (graph.G) graph.G.pauseAnimation();
}

document.addEventListener('visibilitychange', () => {
  if (document.hidden) {
    if (graph.boucle) graph.boucle.arreter();
  } else if (current === 'reseau') {
    resumeScene();
  }
});

export const graph = {
  ok: null,            // WebGL available? null: not tested yet
  G: null, V: null, geo: null, octaEdges: null, boucle: null,
  nodes: new Map(),    // node key -> node object (position kept);
                       // keys "s:<handle>#<code>" (a session; a handoff chain: the code of
                       // its first), "t:<id>", "h:<handle>" (a human)
  links: new Map(),    // key "t<id>|<node>" -> link
  aviz: new Map(),     // ball key -> {n, sph, base, dim}
  hviz: new Map(),     // human key -> {n, sph, ring, base, dim}
  tviz: new Map(),     // diamond key ("t:<id>") -> {n, faces, edges, base, dim, ...}
  byCode: new Map(),   // session code -> {s, node} (shared hover, links;
                       // the folded codes of a handoff chain lead there too)
  byHum: new Map(),    // human handle -> {x, node} (shared hover)
  hoverNode: null, hoverLink: null,
  rotT: null,
  thr: null,           // window.thresholds (thread states)
  nmax: 1,             // largest volume of the period, sessions and threads (neither human
                       // nor aggregated ball)
  longue: false,       // long period (7 days and more): log scale, reserved labels
  permanentes: null,   // ids of always shown labels (long period), else null: all
  decision: rebuildState(), // signatures of the last rebuild
  differe: false,      // a rebuild waits for the end of a drag
  dernierOv: null,     // last read rendered (replayed at the end of the drag)
  idsConnus: null,     // node ids of the last rebuild
  nouveaux: new Set(), // nodes appeared since the last framing by the user
  lkeysConnus: new Set(), // link keys of the last rebuild
  epingles: new Set(), // ids pinned while an arrival settles
  mobiles: new Set(),  // ids settling (bounded speed)
};

function webglOk() {
  try {
    const c = document.createElement('canvas');
    return !!(window.WebGLRenderingContext && (c.getContext('webgl2') || c.getContext('webgl')));
  } catch (e) { return false; }
}

function noWebglMessage() {
  const w = $('#graph-wrap');
  if ($('.no-webgl', w)) return;
  w.appendChild(h('div', { class: 'no-webgl' },
    h('b', { text: tp('net.webgl_title') }),
    tp('net.webgl_missing'),
    tp('net.webgl_fallback')));
}

/**
 * Radius of a session ball: 3 + 13 x sqrt(messages / nmax), nmax = the largest volume of
 * the period (sessions and threads): the scale stays the same whatever the period. A mute
 * session (alive, without message) keeps the floor, 3.
 */
function nodeRadius(n) {
  // the column head has a fixed size: height says context
  if (rendered().g5) return G5.rayonColonne;
  return 3 + 13 * part(volume(n, n.msgs));
}

/**
 * the share of a volume on the scale, capped at 1: square root up to 24 h, logarithm beyond,
 * where the root left 88% of sessions at the floor (`network-pure.relativeSize`).
 */
function part(v) { return relativeSize(v, graph.nmax, graph.longue); }

function isB2SharedThread(n) {
  if (!n || !n.fil || !graph.b2Model) return false;
  const sh = n.fil.sharing || n.fil.partage;
  const teamId = n.fil.team_id ?? (sh && sh.team && sh.team.id) ?? null;
  return Boolean(sh || teamId != null || n.__b2Shared);
}

/**
 * Radius of a thread diamond: 4.5 + 17 x sqrt(messages / nmax). At equal volume, a thread
 * is always bigger than a session: hubs orient the graph, they read at least as big.
 * Shared-thread diamonds in B2 mode are scaled up (~1.4x) as bridge beacons.
 */
function threadRadius(n) {
  const base = 4.5 + 17 * part(volume(n, n.fil && n.fil.messages));
  return isB2SharedThread(n) ? base * 1.4 : base;
}

/**
 * The volume giving size: that of the period, or in replay the messages up to the slice.
 */
function volume(o, period) {
  return (o.__vol !== null && o.__vol !== undefined ? o.__vol : period) || 0;
}

/**
 * Radius of a human: 5 + 12 x sqrt(messages / nmax). Higher floor than a session: mute,
 * the human stays well visible — "I do not see myself" is what must no longer happen.
 */
function radiusHuman(n) {
  // a guest is seen from afar, even mute (higher floor).
  return (n.invite ? 10 : 5) + 12 * part(volume(n, n.msgs));
}

function radiusOf(n) {
  if (n.fil) return threadRadius(n);
  if (n.humain) return radiusHuman(n);
  return nodeRadius(n);
}

// -- scene renderings ---------------------------------------------
//
// The goal: compare several renderings LIVE, on real data. A rendering changes ONLY the
// representation (materials, shapes, glow, background, animation): data, forces, controls,
// panels, hover and labels are shared. Each rendering makes the three objects of a session,
// a human and a thread with the SAME fields (`sph`, `halo`, `ring`, `faces`, `edges`) that
// the `breathe` loop and hover read; what it adds lives in `extras` ({ obj, k }: scaled like
// the ball, k in radii) and animates in `anime`. `peindre*` sets opacities and colors
// according to the state (listening, dimmed by hover); `scene` sets background, mist and
// glow. The choice is kept in the browser (`odea.rendu`).


function mat(V, o) { return new V.THREE.MeshBasicMaterial({ transparent: true, ...o }); }

/**
 * Glow blending: additive on ink (light adds up), normal on pearl (no whitening).
 */
function mix(V) { return paletteScene().additif ? V.THREE.AdditiveBlending : V.THREE.NormalBlending; }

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
function editorialMetalConfig() {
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
function disposeEditorialPbr(G) {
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
function syncEditorialPbr(G, V) {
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
function editorialGoldMat(V, opts = {}) {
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
function editorialSilverMat(V, opts = {}) {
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

// -- the scene background -------------------------------------------
//
// No more flat #050a0f: the ink (or pearl) of the theme and its aurora, painted into a
// screen texture (scene.background), the same as the page aurora (tokens
// `--scene-aurore-1..3`), under glow and mist. A texture has the panel's proportion (three
// stretches the screen background), redone on resize and theme change; a ±1/255 grain breaks
// the gradient steps on ink.
function backgroundTexture(V) {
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
function gradientRing(V, Hc) {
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
 */
function iconCanvas() {
  const c = document.createElement('canvas');
  c.width = c.height = DA.px;
  const g = c.getContext('2d');
  g.scale(DA.px / ICON_PX, DA.px / ICON_PX);
  return [c, g];
}

function texture(c) {
  const t = new graph.V.THREE.CanvasTexture(c);
  t.colorSpace = graph.V.THREE.SRGBColorSpace;
  t.anisotropy = 8;
  return t;
}

/** An icon texture kept under `cle`, drawn once by `dessin(g, m)`. */
function icon(key, drawing) {
  if (!graph.icones) graph.icones = new Map();
  if (graph.icones.has(key)) return graph.icones.get(key);
  const [c, g] = iconCanvas();
  drawing(g, ICON_PX / 2);
  const t = texture(c);
  graph.icones.set(key, t);
  return t;
}

function iconTexture(tool) {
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
function diskTexture() {
  return icon('disque', (g, m) => drawDisk(g, m));
}

/** The sign of a session in the "Plain" rendering. */
function textureIcosa() {
  return icon('icosa', (g, m) => drawHead(g, m));
}

/**
 * the sparkle of a session head: the tool sign and reflections, in white, placed on the
 * tinted body.
 */
function burstTexture(tool) {
  return icon(`eclat:${tool}`, (g, m) => drawBurst(g, tool, m));
}

/** The gradient of a column shaft. */
function textureFut() { return stripTexture('fut', 4, 256, drawFut); }

/** A small gradient texture kept under `cle` (shaft, slot halo). */
function stripTexture(key, W, H, drawing) {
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
function crystalTexture() {
  return icon('cristal', (g, m) => drawCrystal(g, m));
}

/** The dotted ring of the human ("Plain" rendering). */
function humanRingTexture() {
  return icon('humain-anneau', (g, m) => drawRingHuman(g, m));
}

/**
 * The account ring: full and thin at rest; working (`arc`), a thick arc on a light circle,
 * spun by `anime`; a background job (`'points'`), a circle of dots, still.
 */
function ringTexture(arc) {
  const key = arc === 'points' ? 'anneau-points' : arc ? 'anneau-arc' : 'anneau';
  return icon(key, (g, m) => drawRing(g, m, arc));
}

// C, hologram: structures, not masses. Session as a wireframe icosahedron around a small
// core, a scanning ring running over it when listening; unreachable: grey structure, no
// core. Thread: double-structure crystal (the inside spins the other way). Human: meshed
// sphere and ring. Mist, no ground plane.
const HOLO = {
  get nom() { return tp('net.rend_adv'); },
  scene(G, V) {
    const P = paletteScene();
    G.scene().background = backgroundTexture(V);
    G.scene().fog = P.brume ? new V.THREE.FogExp2(P.fond, P.brume) : null;
    if (G.scene().fog) G.scene().fog.base = P.brume;  // density at the usual distance
    return { bloom: P.lueur, decor: [] };
  },
  // mockup M1: a session is the icon of its tool, full, in the color of its repository; a
  // ring in the color of its account; its two name bands (`network-bands.js`): the
  // machine as a plinth below, the subscription as a lintel above. Sprites
  // (always facing); the invisible sphere `sph` remains the hover target and gives the
  // scale, as before.
  agent(n, r, col) {
    const V = graph.V;
    const s = n.sess || {};
    const grp = new V.THREE.Group();
    const sph = new V.THREE.Mesh(graph.geo.sph, mat(V, { color: col, opacity: 0, depthWrite: false }));
    sph.userData.col = col;
    const halo = new V.THREE.Mesh(graph.geo.sph, mat(V, { color: col, opacity: 0, depthWrite: false }));
    halo.visible = false;
    const sprite = (tex, color) => {
      const o = new V.THREE.Sprite(new V.THREE.SpriteMaterial({ map: tex, color: color, transparent: true,
        depthWrite: false }));
      o.raycast = () => {};   // hover targets the sphere
      return o;
    };
    const toolSprite = sprite(iconTexture(toolOf(s.agent_type)), col);
    const account = accountOf(s.agent_type, s.model || (s.metrics && s.metrics.model));
    const ring = sprite(ringTexture(false), paletteScene().comptes[account] || paletteScene().comptes.autre);
    ring.userData.compte = account;
    const [plinth, lintel] = sessionBands(s, s.agent_type, paletteScene(), stripTexture, sprite);
    sph.scale.setScalar(r);
    grp.add(halo, sph, ring, toolSprite, plinth, ...(lintel ? [lintel] : []));
    return { grp, sph, halo, extras: [{ obj: toolSprite, k: 2.3 }, { obj: ring, k: 3.1 }, { obj: plinth, k: 1.05 },
      ...(lintel ? [{ obj: lintel, k: 1.15 }] : [])] };
  },
  // the human is light: warm white core (deep ink on pearl), light mesh, ring in a violet ->
  // cyan gradient.
  humain(n, r) {
    const V = graph.V;
    const P = paletteScene();
    const Hc = colorsHuman(n);
    const grp = new V.THREE.Group();
    if (P.editorial) {
      const closedGuest = !!(n.invite && !openGuest(n));
      const sph = new V.THREE.Mesh(graph.geo.sphMetal, editorialGoldMat(V, { opacity: closedGuest ? 0.45 : 1, depthWrite: true }));
      const ring = new V.THREE.Mesh(graph.geo.ringMetal, editorialGoldMat(V, { opacity: closedGuest ? 0.35 : 0.96, depthWrite: true }));
      ring.rotation.x = Math.PI / 2.6;
      const halo = new V.THREE.Mesh(graph.geo.sph, mat(V, { color: Hc.de, opacity: 0.05, depthWrite: false }));
      const meridian = new V.THREE.Mesh(graph.geo.meridianMetal, editorialGoldMat(V, { opacity: closedGuest ? 0.25 : 0.85, depthWrite: true }));
      meridian.rotation.set(Math.PI / 5, Math.PI / 3, 0);
      meridian.raycast = () => {};
      sph.scale.setScalar(r); ring.scale.setScalar(r); halo.scale.setScalar(r * HALO_K);
      grp.add(halo, sph, ring, meridian);
      return { grp, sph, ring, halo, pbr: true, extras: [{ obj: meridian, k: 1 }] };
    }
    const sph = new V.THREE.Mesh(graph.geo.wsph, mat(V, { color: Hc.maille, wireframe: true }));
    const ring = new V.THREE.Mesh(gradientRing(V, Hc), mat(V, {
      color: '#ffffff', vertexColors: true, opacity: 0.95, side: V.THREE.DoubleSide }));
    ring.rotation.x = Math.PI / 2.6;
    const halo = new V.THREE.Mesh(graph.geo.sph, mat(V, {
      color: Hc.de, opacity: 0.05, depthWrite: false }));
    const core = new V.THREE.Mesh(graph.geo.sph, mat(V, { color: Hc.coeur }));
    sph.scale.setScalar(r); ring.scale.setScalar(r); halo.scale.setScalar(r * HALO_K);
    grp.add(halo, sph, ring, core);
    return { grp, sph, ring, halo, extras: [{ obj: core, k: 0.35 }] };
  },
  fil() {
    const V = graph.V;
    const grp = new V.THREE.Group();
    const faces = new V.THREE.Mesh(graph.geo.octa, mat(V, { depthWrite: false }));
    const edges = new V.THREE.LineSegments(graph.octaEdges,
      new V.THREE.LineBasicMaterial({ transparent: true }));
    const heart = new V.THREE.LineSegments(graph.octaEdges,
      new V.THREE.LineBasicMaterial({ transparent: true, opacity: 0.6 }));
    grp.add(faces, edges, heart);
    return { grp, faces, edges, extras: [{ obj: heart, k: 0.5 }] };
  },
  // three readable states, one shape each: listening: core and scanning ring; busy: core
  // alone (working, will read at end of turn);
  // Working (activity "travaille"), the ring becomes a spinning arc; listening or busy, full
  // icon; unreachable or ended, greyed and dimmed.
  peindreSession(v, state) {
    const [icon, ring, plinth] = (v.extras || []).map((e) => e.obj);
    const lintel = ((v.extras || []).find((e) => e.obj.userData.band === 'lintel') || {}).obj;
    v.sph.material.opacity = 0;
    v.halo.visible = false;
    if (!icon) return;
    const working = !!v.travaille, job = !working && !!v.jobDeFond;
    if (v.dim) {
      icon.material.opacity = 0.08; ring.material.opacity = 0.04; plinth.material.opacity = 0.06;
      if (lintel) lintel.material.opacity = 0.06;
      return;
    }
    const off = state === 'injoignable', ended = sessionEnded(v);
    const hib = state === 'hibernated';   // repo hue stays, calm dotted ring, never dead grey
    const painted = `${state}|${ended}|${working}|${job}|${hib}|${v.sph.userData.col}`;
    if (v.etatPeint !== painted) {
      v.etatPeint = painted;
      icon.material.color.set(off && !hib ? (ended ? paletteScene().sessionEteinte : paletteScene().repos) : v.sph.userData.col);
      const tex = ringTexture(working || (job || hib ? 'points' : false));
      if (ring.material.map !== tex) { ring.material.map = tex; ring.material.needsUpdate = true; }
      if (!working) ring.material.rotation = 0;
    }
    icon.material.opacity = hib ? 0.72 : ended ? 0.45 : off ? 0.85 : 1;
    ring.material.opacity = hib ? 0.55 : ended ? 0.22 : off ? 0.5 : working ? 1 : job ? 0.85 : 0.6;
    plinth.material.opacity = hib ? 0.75 : ended ? 0.45 : off ? 0.8 : 0.9;
    if (lintel) lintel.material.opacity = plinth.material.opacity;
  },
  peindreHumain(v) {
    v.sph.material.opacity = v.dim ? 0.08 : 0.55;
    v.halo.visible = false;
    v.ring.material.opacity = v.dim ? 0.06 : 0.95;
    const core = v.extras && v.extras[0] && v.extras[0].obj;
    if (core) core.visible = !v.dim;
  },
  anime(v, type, t, dt) {
    if (type === 'agent') {
      // the account arc spins while the session works.
      const ring = v.extras && v.extras[1] && v.extras[1].obj;
      if (ring && v.travaille && !v.dim) ring.material.rotation -= dt * 0.0035;
    } else if (type === 'humain') {
      v.sph.rotation.y += dt * 0.0002;
      v.ring.rotation.z += dt * 0.0004;
    } else if (type === 'fil') {
      const heart = v.extras && v.extras[0] && v.extras[0].obj;
      if (heart) {
        heart.rotation.y -= dt * 0.0006;
        heart.rotation.x += dt * 0.0002;
        heart.material.color.set(v.coeurCol || v.edges.material.color);
        heart.material.opacity = v.dim ? 0.08 : v.etat === 'actif'
          ? 0.45 + 0.35 * (0.5 + 0.5 * Math.sin(t / 480)) : 0.35;
      }
      if (!v.dim) { v.faces.material.opacity = v.opF * 0.4; v.faces.visible = v.opF > 0; }
    }
  },
};

// the hologram is THE rendering; the selector serves performance, and tomorrow other A/B
// trials. Two modes, the same representation: "Advanced" (animations, glow, mist) and
// "Simple" (same shapes and colors, frozen, no glow nor decor, one image per logical pixel)
// for a modest machine.
// The "Plain" rendering, carried over from the mockup artifact: the same data, cards,
// sheets, strip, filters and hovers; drawing and layout change: a session is a wireframe
// hexagon in the repository color (account ring only when working), a thread a diamond and
// its cross tinted by heat, the user a light disc at the center circled by dashes, lines
// thin and straight (hot ones: more marked), repository circles dotted without band, in
// volume; forces are those of the mockup (`adjustForces`, `ecart`, `organiser`). Each drawn
// thread carries its name (`graph.permanentes`).
const PLAIN = {
  ...HOLO,
  get nom() { return tp('net.rend_clean'); },
  epure: true,
  // the G5 layout (`network-g5-pure.layoutG5`): islands in rows, columns = context, threads
  // upstairs; places are computed, not simulated.
  g5: true,
  scene(G, V) {
    HOLO.scene(G, V);
    G.scene().fog = null;
    return { bloom: null, decor: [] };
  },
  // the account arc spins while the session works; in Editorial, metallic human
  // rings drift slowly so specular highlights shimmer across the gold.
  anime(v, type, t, dt) {
    if (type === 'agent') {
      const ring = v.extras && v.extras[1] && v.extras[1].obj;
      if (ring && v.travaille && !v.dim) ring.material.rotation -= dt * 0.0035;
    } else if (type === 'humain' && v.pbr && !v.dim) {
      v.ring.rotation.z += dt * 0.00035;
      const meridian = v.extras && v.extras[0] && v.extras[0].obj;
      if (meridian && meridian.isMesh) meridian.rotation.y -= dt * 0.00025;
    }
  },
  agent(n, r, col) {
    const V = graph.V;
    const s = n.sess || {};
    const grp = new V.THREE.Group();
    const sph = new V.THREE.Mesh(graph.geo.sph, mat(V, { color: col, opacity: 0, depthWrite: false }));
    sph.userData.col = col;
    const halo = new V.THREE.Mesh(graph.geo.sph, mat(V, { color: col, opacity: 0, depthWrite: false }));
    halo.visible = false;
    const sprite = (tex, color) => {
      const o = new V.THREE.Sprite(new V.THREE.SpriteMaterial({ map: tex, color: color, transparent: true,
        depthWrite: false }));
      o.raycast = () => {};
      return o;
    };
    const icosa = sprite(textureIcosa(), col);
    icosa.renderOrder = 3;
    const burst = sprite(burstTexture(toolOf(s.agent_type)), '#ffffff');
    burst.renderOrder = 4;
    const account = accountOf(s.agent_type, s.model || (s.metrics && s.metrics.model));
    const ring = sprite(ringTexture(false), paletteScene().comptes[account] || paletteScene().comptes.autre);
    ring.userData.compte = account;
    const [plinth, lintel] = sessionBands(s, s.agent_type, paletteScene(), stripTexture, sprite);
    sph.scale.setScalar(r);
    // the session tops its column: a hexagonal shaft in the repository color, from ground to
    // head (height = context, repositioned at each frame by `setColumn`); a glow when
    // working. The shaft is hovered like it.
    // (flat color: library lights whitened the shaft on pearl)
    const column = new V.THREE.Mesh(graph.geo.colonne, mat(V, { color: col, opacity: 0.55, map: textureFut(), depthWrite: false }));
    const edges = new V.THREE.LineSegments(graph.geo.colonneAretes, new V.THREE.LineBasicMaterial({ color: col,
      transparent: true, opacity: 0.6, depthWrite: false }));   // they must not cut the plinth
    edges.raycast = () => {};
    const gleam = sprite(gleamTexture(), col);
    gleam.material.blending = mix(V);
    // the unit of the active 3D style (split G, leaves I, cage J)
    const P = paletteScene();
    const unit = makeUnite(V.THREE, G5.rayonColonne, col, { fut: textureFut(), lueur: gleamTexture(),
      fente: stripTexture('fente', 64, 4, drawHaloSlot), couronne: icon('couronne', drawCrown) }, P.additif);
    // In Editorial, add brushed silver structural collar and capital rings to the column
    // while keeping the shaft and head vivid in the repository color.
    let colArmature = null;
    if (P.editorial) {
      // no depth write: like the column edges, the silver capital must not cut the plinth
      const colBase = new V.THREE.Mesh(graph.geo.colCollar, editorialSilverMat(V, { opacity: 0.86, depthWrite: false }));
      const colCap = new V.THREE.Mesh(graph.geo.colCap, editorialSilverMat(V, { opacity: 0.86, depthWrite: false }));
      colBase.raycast = () => {};
      colCap.raycast = () => {};
      colArmature = { base: colBase, cap: colCap };
      grp.add(colBase, colCap);
    }
    grp.add(column, edges, ...(unit ? unit.objets : []), halo, sph, gleam, ring, icosa, burst, plinth,
      ...(lintel ? [lintel] : []));
    return { grp, sph, halo, colonne: column, aretes: edges, unite: unit, colArmature, extras: [{ obj: icosa, k: 2.5 }, { obj: ring, k: 3.2 },
      { obj: plinth, k: 1.05 }, { obj: gleam, k: 6.5 }, { obj: burst, k: 2.5 },
      ...(lintel ? [{ obj: lintel, k: 1.15 }] : [])] };
  },
  peindreSession(v, state) {
    HOLO.peindreSession(v, state);
    paintColumn(v, state);
    // the sparkle (sign and reflections) follows the head state
    const burst = v.extras && v.extras[4] && v.extras[4].obj;
    if (burst) burst.material.opacity = v.dim ? 0.08 : state === 'hibernated' ? 0.55
      : sessionEnded(v) ? 0.3 : state === 'injoignable' ? 0.8 : 0.95;
    if (v.colArmature) {
      const off = state === 'injoignable';
      const op = v.dim ? 0.08 : state === 'hibernated' ? 0.52 : sessionEnded(v) ? 0.32 : off ? 0.6 : v.travaille ? 0.96 : 0.78;
      v.colArmature.base.material.opacity = op;
      v.colArmature.cap.material.opacity = op;
    }
  },
  humain(n, r) {
    const V = graph.V;
    const P = paletteScene();
    const Hc = colorsHuman(n);
    const grp = new V.THREE.Group();
    const sprite = (tex, color) => {
      const o = new V.THREE.Sprite(new V.THREE.SpriteMaterial({ map: tex, color: color, transparent: true,
        depthWrite: false }));
      o.raycast = () => {};
      return o;
    };
    if (P.editorial) {
      // Editorial PBR: sculptural metallic gold sphere, halo torus, and meridian trim ring.
      const closedGuest = !!(n.invite && !openGuest(n));
      const sph = new V.THREE.Mesh(graph.geo.sphMetal, editorialGoldMat(V, { opacity: closedGuest ? 0.45 : 1, depthWrite: true }));
      const halo = new V.THREE.Mesh(graph.geo.sph, mat(V, { color: Hc.de, opacity: 0, depthWrite: false }));
      halo.visible = false;
      const ring = new V.THREE.Mesh(graph.geo.ringMetal, editorialGoldMat(V, { opacity: closedGuest ? 0.35 : 0.96, depthWrite: true }));
      ring.rotation.x = Math.PI / 2.6;
      ring.raycast = () => {};
      const meridian = new V.THREE.Mesh(graph.geo.meridianMetal, editorialGoldMat(V, { opacity: closedGuest ? 0.25 : 0.85, depthWrite: true }));
      meridian.rotation.set(Math.PI / 5, Math.PI / 3, 0);
      meridian.raycast = () => {};
      const gleam = sprite(gleamTexture(), Hc.de);
      gleam.material.blending = mix(V);
      sph.scale.setScalar(r); ring.scale.setScalar(r); halo.scale.setScalar(r * HALO_K);
      grp.add(halo, gleam, sph, ring, meridian);
      return { grp, sph, ring, halo, pbr: true, extras: [{ obj: meridian, k: 1 }, { obj: gleam, k: 3.4 }] };
    }
    const sph = new V.THREE.Mesh(graph.geo.sph, mat(V, { color: Hc.coeur, opacity: 0, depthWrite: false }));
    const halo = new V.THREE.Mesh(graph.geo.sph, mat(V, { color: Hc.de, opacity: 0, depthWrite: false }));
    halo.visible = false;
    // the gateway guest, all amber (disc, glow, ring); other palettes keep their light disc
    // and white ring.
    const disk = sprite(diskTexture(), n.invite ? Hc.de : P.electron.tete);
    const gleam = sprite(gleamTexture(), Hc.de);
    const ring = sprite(humanRingTexture(), n.invite ? Hc.a : P.vif);
    sph.scale.setScalar(r); ring.scale.setScalar(r); halo.scale.setScalar(r * HALO_K);
    grp.add(halo, gleam, sph, ring, disk);
    return { grp, sph, ring, halo, extras: [{ obj: disk, k: 1.5 }, { obj: gleam, k: 4.2 }] };
  },
  fil() {
    const V = graph.V;
    const P = paletteScene();
    const grp = new V.THREE.Group();
    const faces = new V.THREE.Mesh(graph.geo.octa, mat(V, { depthWrite: false }));
    faces.visible = false;
    // the diamond is a sprite: `dressThread` sets color and opacity like on crystal edges
    const edges = new V.THREE.Sprite(new V.THREE.SpriteMaterial({ map: crystalTexture(), transparent: true,
      depthWrite: false }));
    // a light flat ring around a thread the human writes in (`dressThread` shows or hides
    // it). In Editorial, rendered in metallic gold.
    const ringH = new V.THREE.Mesh(graph.geo.anneauFil, P.editorial
      ? editorialGoldMat(V, { opacity: 0.92, depthWrite: true })
      : mat(V, {
        color: colorsHuman().coeur,
        opacity: 0.85,
        depthWrite: false,
      }));
    ringH.rotation.x = -Math.PI / 2;
    ringH.raycast = () => {};
    ringH.visible = false;
    const gleam = new V.THREE.Sprite(new V.THREE.SpriteMaterial({
      map: gleamTexture(), color: P.fil.actif, transparent: true, opacity: 0, depthWrite: false,
      blending: mix(V),
    }));
    gleam.raycast = () => {};
    gleam.visible = false;
    grp.add(gleam, faces, edges, ringH);
    return { grp, faces, edges, anneauH: ringH, gleam, extras: [{ obj: ringH, k: 0.8 }, { obj: gleam, k: 2.8 }] };
  },
  peindreHumain(v) {
    if (v.pbr) {
      const closedGuest = !!(v.n.invite && !openGuest(v.n));
      v.sph.material.opacity = v.dim ? 0.14 : closedGuest ? 0.45 : 1;
      v.halo.visible = false;
      v.ring.material.opacity = v.dim ? 0.1 : closedGuest ? 0.35 : 0.96;
      const [meridian, gleam] = (v.extras || []).map((e) => e.obj);
      if (meridian) meridian.material.opacity = v.dim ? 0.08 : closedGuest ? 0.25 : 0.85;
      if (gleam) gleam.material.opacity = v.dim ? 0.04 : v.n.invite ? (openGuest(v.n) ? 0.35 : 0.08) : 0.22;
      return;
    }
    v.sph.material.opacity = 0;
    v.halo.visible = false;
    // disc, ring and glow of humans and guests lowered a notch: their dots remained the
    // brightest of the scene.
    v.ring.material.opacity = v.dim ? 0.08 : 0.75;
    const [disk, gleam] = (v.extras || []).map((e) => e.obj);
    if (disk) disk.material.opacity = v.dim ? 0.15 : 0.85;
    // the glow of a guest, stronger (it must jump out)
    if (gleam) gleam.material.opacity = v.dim ? 0.05 : v.n.invite ? (openGuest(v.n) ? 0.65 : 0.1) : 0.4;
  },
};

const RENDERS = {
  avance: HOLO,
  simple: {
    ...HOLO,
    get nom() { return tp('net.rend_simple'); },
    simple: true,
    anime: undefined,
    scene(G, V) {
      G.scene().background = backgroundTexture(V);   // same background, same aurora, frozen
      G.scene().fog = null;
      return { bloom: null };
    },
  },
  // the same objects as the hologram, on a fixed layout: one island per machine,
  // repositories as clusters, the humans band (`setIslets`). Nothing moves from one refresh
  // to the next.
  ilots: {
    ...HOLO,
    get nom() { return tp('net.rend_islands'); },
    ilots: true,
  },
  epure: PLAIN,
};

// Plain is the only rendering, and the default; others remain in RENDUS but nothing leads to
// them (neither menu nor a choice kept from a previous visit). The "Rendering" menu comes
// back with a 2nd offered rendering.
const OFFERED_RENDERS = ['epure'];
let nameRendered = OFFERED_RENDERS[0];
function rendered() { return RENDERS[nameRendered] || RENDERS.avance; }

/**
 * Change rendering: background and glow, then the objects of all nodes are remade (the
 * library calls `threeOf` again); positions, forces and camera do not move.
 */
function applyRendered(name) {
  if (!RENDERS[name]) return;
  nameRendered = name;
  pinHuman();
  if (!graph.G) return;
  adjustGleam(setScene(graph.G, graph.V));
  graph.aviz.clear(); graph.hviz.clear(); graph.tviz.clear();
  if (graph.linkMats) graph.linkMats.clear();
  // Kapsule ignores `nodeThreeObject(threeOf)` if the function reference is identical
  // (`state.nodeThreeObject === threeOf`), leaving old Three.js objects with destroyed
  // textures on screen during a hot switch on `/reseau`! New wrappers force immediate
  // reconstruction of nodes and links at the current frame.
  graph.G.nodeThreeObject((n) => threeOf(n))
    .linkVisibility((l) => !usesVaultArc(l))
    .linkMaterial((l) => linkMaterial(l))
    .linkCurvature(0)
    .linkColor((l) => linkColor(l))
    .linkWidth((l) => linkWidth(l));
  adjustForces(graph.G);
  graph.G.refresh();
  if (graph.G.d3ReheatSimulation) graph.G.d3ReheatSimulation();
  if (rendered().ilots) setIslets(true);
  if (rendered().g5) { graph.ilesSig = null; setG5(); }   // islands and plates in theme colors
  else if (graph.ilots) releaseIslets();
  const R = rendered(), now = performance.now();
  for (const v of graph.aviz.values()) {
    if (v.n && v.n.sess) R.peindreSession(v, sessionSceneState(v.n), now);
    setColumn(v);
  }
  updateGlows();
  resumeScene();
}

/**
 * The "Plain" rendering puts the user at the center: a single human is pinned to the origin
 * (the `__epure` mark only pins what it pinned); otherwise they are released.
 */
function pinHuman() {
  const humans = graph.humains || [];
  // in G5, the human has their place in the layout (`setG5`)
  const center = rendered().epure && !rendered().g5 && humans.length === 1;
  for (const n of graph.nodes.values()) {
    if (!n.humain) continue;
    if (center && n.fx === undefined) { n.fx = 0; n.fy = 0; n.fz = 0; n.__epure = true; }
    else if (!center && n.__epure) { delete n.fx; delete n.fy; delete n.fz; n.__epure = false; }
  }
}

// -- the "Islands" rendering ------------------------------------------------
//
// All nodes are pinned (`fx`, `fy`, `fz` = 0) on the layout of `network-pure.layoutIslets`,
// the camera goes frontal and frames. The frames (machines, humans band) are rectangles of
// the scene, their titles labels of the .glabels layer, repositioned at each frame. Leaving
// the rendering gives control back to forces.
function setIslets(framing) {
  const G = graph.G;
  if (!G || !graph.host) return;
  const { nodes } = G.graphData();
  const idOf = (code) => { const e = graph.byCode && graph.byCode.get(code); return e ? e.node.id : null; };
  const entry = { sessions: [], humains: [], fils: [] };
  for (const n of nodes) {
    if (n.fil) {
      const members = [...(n.fil.sessions || []).map((p) => idOf(p.code)), ...(n.fil.members || []).map(idOf)];
      for (const x of graph.humains || []) {
        if ((x.threads || []).some((p) => p.thread_id === n.fil.id)) members.push(humKey(x));
      }
      entry.fils.push({ id: n.id, r: radiusOf(n), membres: members.filter(Boolean) });
    } else if (n.humain) entry.humains.push({ id: n.id, r: radiusOf(n) });
    else if (n.sess) entry.sessions.push({ id: n.id, r: radiusOf(n), machine: machineOf(n.sess.agent_handle),
      depot: n.sess.repo || null });
  }
  const format = (graph.host.clientWidth || 800) / (graph.host.clientHeight || 500);
  const { positions, cadres: frames } = layoutIslets(entry, format);
  for (const n of nodes) {
    const p = positions.get(n.id);
    if (!p) continue;
    n.x = n.fx = p.x; n.y = n.fy = p.y; n.z = n.fz = 0;
    n.vx = n.vy = n.vz = 0;
  }
  graph.epingles.clear(); graph.mobiles.clear(); // the fixed layout takes precedence
  drawFrames(frames);
  G.d3ReheatSimulation();
  if (framing || !graph.ilots) {
    const cam = G.camera(), ctl = G.controls();
    const dist = cam.position.distanceTo(ctl.target) || 480;
    ctl.target.set(0, 0, 0);
    cam.up.set(0, 1, 0);
    cam.position.set(0, 0, dist);
    cam.lookAt(ctl.target);
    cam.updateMatrixWorld(true);
    frameView(true, 0);
    // Truly frontal: the library repositions the camera itself (a tween in progress and the
    // momentum of controls still tilted it).
    G.cameraPosition({ x: 0, y: 0, z: cam.position.z }, { x: 0, y: 0, z: 0 }, 0);
  }
  graph.ilots = { cadres: frames };
}

function releaseIslets() {
  for (const n of graph.nodes.values()) { delete n.fx; delete n.fy; delete n.fz; }
  graph.epingles.clear(); graph.mobiles.clear();
  drawFrames([]);
  graph.ilots = null;
  if (graph.G) { graph.G.d3ReheatSimulation(); frameView(true); }
}

/**
 * The island frames: a barely tinted rectangle and its outline, in the scene; the title
 * ("MY-HOST · 2 working out of 18") as label.
 */
function drawFrames(frames) {
  const V = graph.V, scene = graph.G.scene(), P = paletteScene();
  for (const o of graph.cadres || []) {
    scene.remove(o.obj); o.obj.traverse((x) => { if (x.geometry) x.geometry.dispose(); if (x.material) x.material.dispose(); });
    if (o.el) o.el.remove();
  }
  graph.cadres = [];
  for (const c of frames) {
    const grp = new V.THREE.Group();
    const w = c.x1 - c.x0, hh = c.y1 - c.y0;
    const background = new V.THREE.Mesh(new V.THREE.PlaneGeometry(w, hh), mat(V, {
      color: c.type === 'humains' ? P.humain.de : P.gris, opacity: c.type === 'humains' ? 0.07 : 0.05, depthWrite: false }));
    background.position.set((c.x0 + c.x1) / 2, (c.y0 + c.y1) / 2, -2);
    const pts = [[c.x0, c.y0], [c.x1, c.y0], [c.x1, c.y1], [c.x0, c.y1]].map(([x, y]) => new V.THREE.Vector3(x, y, -1));
    const edge = new V.THREE.LineLoop(new V.THREE.BufferGeometry().setFromPoints(pts),
      new V.THREE.LineBasicMaterial({ color: c.type === 'humains' ? P.humain.de : P.gris, transparent: true, opacity: 0.55 }));
    background.raycast = () => {}; edge.raycast = () => {};
    grp.add(background, edge);
    scene.add(grp);
    const el = h('span', { class: 'glabel ilot-titre' });
    graph.labelLayer.appendChild(el);
    graph.cadres.push({ c, obj: grp, el });
  }
  updateTitlesIslets();
}

/** The title text: the machine, its sessions and how many are working. */
function updateTitlesIslets() {
  for (const o of graph.cadres || []) {
    let text;
    if (o.c.type === 'humains') text = `HUMAINS · ${o.c.n}`;
    else {
      let w = 0;
      for (const v of graph.aviz.values()) {
        if (machineOf(v.n.sess && v.n.sess.agent_handle) === o.c.nom && sessionWorks(v.n.sess)) w += 1;
      }
      text = `${o.c.nom.toUpperCase()} · ${w} au travail sur ${o.c.n}`;
    }
    if (o.el.textContent !== text) o.el.textContent = text;
  }
}

/** At each frame: the title at the top-left corner of its frame. */
function setTitlesIslets(cam, hPx, wL) {
  if (!graph.cadres || !graph.cadres.length) return;
  const p = new graph.V.THREE.Vector3();
  for (const o of graph.cadres) {
    p.set(o.c.x0, o.c.y1, 0).project(cam);
    const x = ((p.x + 1) / 2) * wL + 12, y = ((1 - p.y) / 2) * (hPx * 2) + 8;
    o.el.style.transform = `translate(${Math.round(x)}px, ${Math.round(y)}px)`;
  }
}

/** Background, mist and decor of the chosen rendering; the previous one's goes away. */
function setScene(G, V) {
  const panel = document.getElementById('graph-wrap');
  if (panel) panel.classList.toggle('rendered-plain', !!rendered().epure);   // the mockup pills
  for (const o of graph.decor || []) { G.scene().remove(o); }
  const conf = rendered().scene(G, V) || {};
  syncEditorialPbr(G, V);
  graph.decor = conf.decor || [];
  for (const o of graph.decor) G.scene().add(o);
  return conf;
}

/**
 * The rendering glow, cut off in Simple mode (the pass no longer runs), and pixel density
 * (1 in Simple, that of the screen otherwise).
 */
function adjustGleam(conf) {
  const b = conf.bloom;
  if (graph.bloom) {
    graph.bloom.enabled = !!b;
    if (b) { graph.bloom.strength = b[0]; graph.bloom.radius = b[1]; graph.bloom.threshold = b[2]; }
  }
  try {
    graph.G.renderer().setPixelRatio(rendered().simple ? 1 : (window.devicePixelRatio || 1));
  } catch (e) { /* renderer not there yet */ }
}

/** Scaling of the extra objects of a rendering (`extras`). */
function extrasScale(v, s) {
  for (const e of v.extras || []) e.obj.scale.setScalar(s * e.k);
}

/**
 * is the session working right now? The measured activity (GET /v2 activity, that of the top
 * "working" counter), not the listening state: "busy" only says it is not listening.
 */
function sessionWorks(s) {
  const a = s && s.session_id != null ? activitySession(s.session_id) : null;
  return !!a && sessionActivityState(a) === 'working';
}

function nodeWorks(n, nowMs) {
  const srv = sessionWorks(n && n.sess);
  if (!n || replayCut() !== null) return srv;
  return workingSynced(tracking.allumage, n.id, srv, nowMs);
}

/**
 * The turn is over, but a job runs in the background (Claude Code `shell`): not work;
 * returns since when (ISO), or null.
 */
function backgroundJob(s) {
  const a = s && s.session_id != null ? activitySession(s.session_id) : null;
  const act = a && a.activity;
  return act && knownState(act) === 'idle' && isBackgroundJobDetail(act.detail) ? (act.since || '') : null;
}

function sessionSceneColor(s) {
  if (s && s.is_mine === false && graph.b2Model && s.color_slot == null && !s.color_hex) {
    const P = paletteScene();
    if (P.depots && P.depots.length) {
      const seed = String(s.owner_display_name || s.agent_handle || s.code || '');
      let h = 0;
      for (let i = 0; i < seed.length; i++) h = (h * 31 + seed.charCodeAt(i)) >>> 0;
      return repoSlot(h % P.depots.length);
    }
  }
  return agentColor(s);
}

function sessionSceneState(n) {
  const s = n && n.sess;
  if (s && (showsHibernatedBadge(s) || s.state === 'hibernated')) return 'hibernated';
  const st = sessionState(s);
  if (s && s.is_mine === false && graph.b2Model && s.state !== 'ended') {
    if (n.__inOpenSharedThread || st === 'injoignable') return 'ecoute';
  }
  return st;
}

/** Only an ended session pales; an open one its machine does not reach still reads. */
function sessionEnded(v) {
  return !!(v.n && v.n.sess && v.n.sess.state === 'ended');
}

function sessionSceneWorks(n, nowMs) {
  if (n && n.sess && n.sess.is_mine === false && graph.b2Model && n.sess.state !== 'ended' && n.__inOpenSharedThread) {
    return true;
  }
  return nodeWorks(n, nowMs);
}

/**
 * The three group of a session ball: a full sphere, colored by the agent (server slot). The
 * name lives in HTML, above the canvas (.glabels layer), on hover only.
 */
function agentViz(n) {
  const r = nodeRadius(n);
  const o = rendered().agent(n, r, sessionSceneColor(n.sess));
  graph.aviz.set(n.id, born({ n, sph: o.sph, halo: o.halo, extras: o.extras, base: r, dim: false,
    colonne: o.colonne || null, aretes: o.aretes || null, socle: o.socle || null, unite: o.unite || null,
    colArmature: o.colArmature || null, apparence: agentLook(n) }, o.grp));
  return o.grp;
}

/** The waves at the foot of a session, 0 to 4: its level. They undulate while it works. */
function setWaves(v, t) {
  const shown = shownOf(v.n.id);
  if (shown <= 0) return;
  const working = !!v.travaille;
  graph.waves.add(v.n.x, v.n.z, waveCount(v.n.sess), waveStrength({
    working, dimmed: !!v.dim, unreachable: sessionSceneState(v.n) === 'injoignable',
    birth: shown * (v.ne === undefined ? 1 : (t - v.ne) / FADE_MS),   // `melt` has just run
  }), working && !REDUCED, wavePhase(v.n.id));
}

/**
 * What `rendu().agent` freezes when making a session: its color, tool, account, machine
 * (any change: `rhabiller` redoes it).
 */
function agentLook(n) {
  const s = n.sess || {};
  return [nameRendered, sessionSceneColor(s), toolOf(s.agent_type), accountOf(s.agent_type, s.model || (s.metrics && s.metrics.model)),
    machineOf(s.agent_handle)[0] || '?'].join('|');
}

// -- birth of a node ---------------------------------------------------
//
// A new object comes out of its factory with the default opacities of its materials (sprites
// at 1); painting (`breathe`) only passes at the next frame. So it is hidden until its first
// painting, then fades in (`FADE_MS`), and so do its lines (`linkMaterial`, `l.__fondu`).
const FADE_MS = 600;
function born(v, grp) {
  v.grp = grp; v.ne = null;
  grp.visible = false;
  return v;
}

/**
 * After painting the frame: the opacity of each material of the node × the elapsed share of
 * the fade. What painting did not set again this frame restarts from its pre-fade value
 * (otherwise the factor would accumulate).
 */
function melt(v, t) {
  const shown = shownOf(v.n.id);   // the quick filter fades a node out, and back
  if (v.ne === undefined && shown === 1 && !v.faded) return;
  if (v.ne === null) { v.ne = t; v.grp.visible = true; }
  const birth = v.ne === undefined ? 1 : Math.min(1, (t - v.ne) / FADE_MS);
  if (birth >= 1) v.ne = undefined;
  if (!!v.veiled !== shown <= 0) { v.veiled = shown <= 0; veil(v.grp, v.veiled); }
  v.faded = shown < 1;
  if (v.veiled) return;
  const f = birth * shown;
  v.grp.traverse((o) => {
    const m = o.material;
    if (!m) return;
    const u = m.userData;
    if (u.fonduPose !== undefined && m.opacity === u.fonduPose) m.opacity = u.fonduBase;
    if (f >= 1) { delete u.fonduBase; delete u.fonduPose; return; }
    u.fonduBase = m.opacity;
    m.opacity *= f;
    u.fonduPose = m.opacity;
  });
}

// -- the quick filters -------------------------------------------------
//
// "Working", "Background job", "Scheduled" (network-filter.js): what does not match fades out in place.
// The layout and the camera do not know about it: nothing moves.
const sieve = {
  memory: new Map(),   // session shown -> its last match (`heldSessions`)
  seated: new Map(),   // the same, for the sessions shown for a wake-up
  armed: new Map(),    // and for the threads with a wake-up
  kept: null,          // ids drawn; null: everything
  shown: new Map(),    // id -> 0..1, what is hidden or fading
  repos: new Map(),    // repository -> 0..1, its most visible session
  decks: null,         // repository -> sessions matching, the number of its plate
  decksSig: 'all',
  chosen: null,
  t: 0,
};

/** How visible a node is under the filter, 0 to 1. */
function shownOf(id) { return sieve.shown.has(id) ? sieve.shown.get(id) : (passes(id) ? 1 : 0); }

/** False for what the filter hides: no label, no hover, no click. */
function passes(id) { return !sieve.kept || sieve.kept.has(id); }

function linkShown(l) {
  if (!sieve.kept && !sieve.shown.size) return 1;
  return Math.min(shownOf(l.source.id), shownOf(l.target.id));
}

/**
 * Takes an object out of what the camera and the pointer see. Not `visible`: the rays of the
 * pointer ignore it, and a hidden ball would still catch the hover of what is behind.
 */
function veil(obj, hidden) {
  obj.traverse((o) => { o.layers.mask = hidden ? 0 : 1; });
}

/** At each frame: who is shown, the numbers of the bar, the fades. */
function applySieve(t) {
  // the clock, not the frames: a slow machine fades as long as a fast one
  const dt = t - sieve.t;
  sieve.t = t;
  const replaying = replayCut() !== null;
  const chosen = networkFilter(), active = chosen.size > 0 && !replaying;
  const scheduled = scheduledThreads(graph.sceneThreads), seated = seatedCodes(scheduled);
  const kinds = new Map();
  for (const n of graph.nodes.values()) if (n.sess) kinds.set(n, filterKinds(n.sess, seated));
  graph.filterBar.update(filterCounts([...kinds.values()]), replaying);
  if (chosen !== sieve.chosen || !active) {
    sieve.chosen = chosen;
    for (const m of [sieve.memory, sieve.seated, sieve.armed]) m.clear();
  }
  sieve.kept = null;
  let decks = null;
  if (active) {
    const matching = new Set(), waiting = new Set();
    decks = new Map();
    for (const [n, list] of kinds) {
      if (!list.some((k) => chosen.has(k))) continue;
      (keptForState(list, chosen) ? matching : waiting).add(n.id);
      decks.set(repoG5(n), (decks.get(repoG5(n)) || 0) + 1);
    }
    const armed = chosen.has('scheduled') ? scheduled.map((x) => 't:' + x.id) : [];
    const [held, heldSeated, heldArmed] = [[sieve.memory, matching], [sieve.seated, waiting], [sieve.armed, armed]]
      .map(([memory, ids]) => heldSessions(memory, ids, Date.now(), graph.hoverNode ? graph.hoverNode.id : null));
    const links = [], anchors = [];
    for (const l of graph.links.values()) links.push({ from: l.source.id, to: l.target.id, session: !!l.source.sess });
    for (const n of graph.nodes.values()) if (n.humain && !n.invite && !n.teammate) anchors.push(n.id);
    sieve.kept = keptNodes(held, links, anchors, heldSeated, heldArmed);
  }
  const decksSig = decks ? [...decks].sort().join('|') : 'all';
  if (decksSig !== sieve.decksSig) { sieve.decksSig = decksSig; sieve.decks = decks; updateIslands(); }
  if (!sieve.kept && !sieve.shown.size && !sieve.veiling) return;

  const fade = REDUCED ? 0 : FADE_MS;
  for (const id of sieve.shown.keys()) if (!graph.nodes.has(id)) sieve.shown.delete(id);
  sieve.repos.clear();
  for (const n of graph.nodes.values()) {
    const target = passes(n.id) ? 1 : 0;
    const v = graph.aviz.get(n.id) || graph.hviz.get(n.id) || graph.tviz.get(n.id);
    // a node born hidden does not show at all
    const from = sieve.shown.get(n.id) ?? (!target && (!v || v.ne !== undefined) ? 0 : 1);
    const next = fadeStep(from, target, dt, fade);
    if (next === 1) sieve.shown.delete(n.id); else sieve.shown.set(n.id, next);
    if (n.sess) sieve.repos.set(repoG5(n), Math.max(sieve.repos.get(repoG5(n)) || 0, next));
  }
  for (const l of graph.links.values()) {
    const s = linkShown(l);
    const o = l.__lineObj;
    const step = s >= 1 ? undefined : Math.round(s * 8) / 8;
    if (step !== l.__shown) { l.__shown = step; if (o) o.material = linkMaterial(l); }
    // the library may have redone the line since
    if (o && !!o.userData.veiled !== s <= 0) { o.userData.veiled = s <= 0; veil(o, s <= 0); }
  }
  for (const o of graph.iles || []) {
    if (o.il) {
      const f = sieve.repos.get(o.il.repo) ?? (sieve.kept ? 0 : 1);
      o.grp.visible = f > 0;
      fadeIsland(o.opacities, (o.il.fade ?? 1) * f);
    } else if (o.perimeter) {
      const places = sieve.kept ? [...sieve.kept].map((id) => graph.nodes.get(id)).filter((n) => n && n.__g5).map((n) => n.__g5) : null;
      for (const x of o.grp.children) {
        const { quarter, disc } = x.userData;
        if (quarter) x.visible = !places || places.some((p) => inWedge(p, quarter));
        else if (disc) x.visible = !places || places.some((p) => inDisc(p, disc));
      }
    }
  }
  // one more pass once everything is back, to lift the last veils
  sieve.veiling = !!sieve.kept || sieve.shown.size > 0;
}

// A click on a filter: what was highlighted or explained may no longer be there.
addEventListener('odea:network-filter', () => {
  if (!graph.G) return;
  highlight(null);
  hideTip();
});

/**
 * Updating the scene without `G.refresh()`: it threw away and remade all objects (nodes and
 * lines) at each view read (20 s); a frame passed with their default opacities and the whole
 * scene blinked. Threads are redressed in place, a session whose frozen appearance changed
 * is remade in its group (the same object for the library), lines are re-evaluated in place
 * (`linkMaterial` set again: the library updates material and width without recreating
 * anything).
 */
function redress() {
  for (const v of graph.tviz.values()) dressThread(v);
  for (const [id, v] of Array.from(graph.aviz)) {
    if (v.apparence === agentLook(v.n)) continue;
    const grp = v.n.__threeObj;
    if (!grp || grp !== v.grp) continue;
    const fresh = agentViz(v.n);
    for (const c of [...grp.children]) {
      grp.remove(c);
      if (c.material) c.material.dispose();
    }
    for (const c of [...fresh.children]) grp.add(c);
    const w = graph.aviz.get(id);
    w.grp = grp; w.dim = v.dim; grp.visible = false;
  }
  graph.G.linkMaterial(linkMaterial);
  // width follows the thread tier (a thread becomes active without changing topology)
  if (rendered().g5) {
    const width = Array.from(graph.links.values(), linkWidth).join(',');
    if (width !== graph.largeurs) { graph.largeurs = width; graph.G.linkWidth(linkWidth); }
  }
}

/**
 * The three group of a human: a full sphere like a session, but circled by a tilted ring:
 * the ball alone says "a running tool", the ring says "a person". The light of the palette
 * (`colorsHuman`), never a repository slot: the human has no repository, and their node
 * goes through no "none" node. The label "name · human" lives in the .glabels layer,
 * permanently visible (they are few).
 */
function vizHuman(n) {
  const r = radiusHuman(n);
  const o = rendered().humain(n, r);
  graph.hviz.set(n.id, born({ n, sph: o.sph, ring: o.ring, halo: o.halo, extras: o.extras,
    pbr: !!o.pbr, base: r, dim: false }, o.grp));
  return o.grp;
}

/**
 * The thread diamond: a hollow octahedron: barely faces, edges only. The full sphere = a
 * session that *is*; the empty polyhedron = a thread that *links*. Its liveliness gives
 * color (its threshold: active / paused / off), sparkle and fill; a closed thread dots its
 * edges.
 * `dressThread` reapplies this dress at each refresh.
 */
function threadViz(n) {
  const o = rendered().fil(n);
  const v = born({ n, faces: o.faces, edges: o.edges, extras: o.extras, anneauH: o.anneauH || null,
    gleam: o.gleam || null, base: threadRadius(n), dim: false,
    etat: null, clos: null }, o.grp);
  graph.tviz.set(n.id, v);
  dressThread(v);
  return o.grp;
}

/**
 * Color, fill and dashes of a diamond according to its liveliness and closing (sparkle and
 * fill follow V, continuous; color and target radius, its threshold). Dashed edges need a
 * LineDashedMaterial: the distance geometry is set once and for all on the shared octahedron
 * (dash sizes follow the scale in `breathe`).
 */
function dressThread(v) {
  const dressing = threadDressing(livelinessOf(v.n.fil)), closed = v.n.fil.state !== 'open';
  const state = dressing.etat;
  const conf = STATE_THREAD[state];
  const b2Shared = isB2SharedThread(v.n) && !closed;
  const P = paletteScene();
  const cols = b2Shared ? { aretes: P.fil.actif, coeur: P.fil.coeur } : colorsThread(state, closed);
  v.base = threadRadius(v.n);
  v.etat = state; v.clos = closed; v.coeurCol = cols.coeur;
  v.opE = b2Shared ? Math.max(dressing.opE, 0.96) : dressing.opE;
  v.opF = dressing.opF; v.rCible = conf.rCible;
  v.n.__rCible = conf.rCible;
  v.faces.material.color.set(cols.aretes);
  v.faces.material.opacity = v.dim ? v.opF * 0.25 : v.opF;
  v.faces.visible = v.faces.material.opacity > 0.01 && !rendered().epure;
  const V = graph.V;
  if (v.edges.isSprite) { /* the diamond of the Plain rendering: sprite material, neither dashes nor stroke */ }
  else if (closed && !(v.edges.material instanceof V.THREE.LineDashedMaterial)) {
    v.edges.material.dispose();
    v.edges.material = new V.THREE.LineDashedMaterial({ transparent: true, dashSize: .3, gapSize: .2 });
  } else if (!closed && v.edges.material instanceof V.THREE.LineDashedMaterial) {
    v.edges.material.dispose();
    v.edges.material = new V.THREE.LineBasicMaterial({ transparent: true });
  }
  v.edges.material.color.set(cols.aretes);
  v.edges.material.opacity = v.dim ? Math.min(v.opE, 0.18) : v.opE;
  if (v.gleam) {
    v.gleam.visible = b2Shared;
    if (b2Shared) {
      v.gleam.material.color.set(cols.aretes);
      v.gleam.material.opacity = v.dim ? 0.06 : P.additif ? 0.52 : 0.36;
    }
  }
  // The extra structures of a rendering (the heart of a crystal) take the thread color,
  // animated or not (Simple mode).
  for (const e of v.extras || []) {
    if (e.obj.isLineSegments) {
      e.obj.material.color.set(cols.coeur);
      e.obj.material.opacity = v.dim ? 0.08 : 0.4;
    }
  }
  // the ring of threads the human writes in; the label takes the tier.
  if (v.anneauH) {
    v.anneauH.visible = !!v.n.__humainEcrit;
    v.anneauH.material.color.set(paletteScene().editorial ? editorialMetalConfig().goldColor : colorsHuman().coeur);
    v.anneauH.material.opacity = v.dim ? 0.1 : state === 'eteint' ? 0.35 : 0.85;
  }
  const el = graph.labels && graph.labels.get(v.n.id);
  if (el) for (const e of ['actif', 'pause', 'eteint']) el.classList.toggle(`fil-${e}`, e === state);
  v.tirets = undefined; // recomputed at the next pass of breathe
}

// -- what doubles a link (halo or second arc) ---------------------
//
// The library draws the soul of a link (a tube along `l.__curve`). According to the 3D style
// (`g`, `i`, `j`), the scene adds a wider halo or a second arc above it. Redone only when
// style, ends or width change; color and opacity follow `linkMaterial` (`l.__mat`) at each
// frame.

function discardGlow(o) {
  graph.G.scene().remove(o.grp);
  o.grp.traverse((x) => {
    if (x.geometry && !x.geometry.userData.partage) x.geometry.dispose();
    if (x.material) x.material.dispose();
  });
}

// the dashes of a vaulted member line: sections of `step` scene units, `on` drawn, `off` not
const MEMBER_DASH = { step: 2, on: 3, off: 2 };

function makeGlow(l, w, isActive) {
  const V = graph.V, A = l.source, B = l.target;
  if (!A || !B) return null;
  const fl = vault();
  const v0 = new V.THREE.Vector3(A.x || 0, A.y || 0, A.z || 0);
  const v2 = new V.THREE.Vector3(B.x || 0, B.y || 0, B.z || 0);
  const dist = v0.distanceTo(v2);
  if (dist < 0.5) return null;
  const grp = new V.THREE.Group();
  const tubes = [];
  const mel = mix(V);
  if (fl > 0) {
    // performance: the curved vaults are built ONLY ONCE as static geometry (instead of
    // being rebuilt 60 times/s by the linkCurvature of three-forcegraph)!
    const v1 = new V.THREE.Vector3((v0.x + v2.x) * 0.5, (v0.y + v2.y) * 0.5 + dist * fl, (v0.z + v2.z) * 0.5);
    const c = new V.THREE.QuadraticBezierCurve3(v0, v1, v2);
    // one rule for every participant line, guests included (agora#18): a tube by activity.
    const matAme = new V.THREE.MeshBasicMaterial({ transparent: true, depthWrite: false });
    // a member who never wrote: the same tube, cut into dashes
    const turns = l.membre ? Math.max(18, Math.round(c.getLength() / MEMBER_DASH.step)) : 18;
    const tube = new V.THREE.TubeGeometry(c, turns, Math.max(0.24, w * 0.48), 5, false);
    if (l.membre) tube.setIndex(dashedIndex([...tube.index.array], 5 * 6, MEMBER_DASH.on, MEMBER_DASH.off));
    tubes.push([new V.THREE.Mesh(tube, matAme), 1, true]);
    if (isActive && DA.aura && DA.aura.k) {
      const matHalo = new V.THREE.MeshBasicMaterial({ transparent: true, depthWrite: false, blending: mel });
      tubes.push([new V.THREE.Mesh(new V.THREE.TubeGeometry(c, 12, Math.max(0.4, (w * 0.5) * DA.aura.k), 4, false), matHalo), DA.aura.op, false]);
    }
    if (DA.aura && DA.aura.jumeau) {
      const top = v1.clone(); top.y += dist * DA.aura.jumeau;
      const twinMat = new V.THREE.MeshBasicMaterial({ transparent: true, depthWrite: false, blending: mel });
      tubes.push([new V.THREE.Mesh(new V.THREE.TubeGeometry(new V.THREE.QuadraticBezierCurve3(v0, top, v2), 16, Math.max(0.15, w * 0.42), 4, false), twinMat), DA.aura.op, false]);
    }
  } else if (isActive && DA.aura && DA.aura.k) {
    // Straight style (Prism `j`): three-forcegraph already draws the straight beam; only a
    // light static halo tube is added, on active links alone.
    const c = new V.THREE.LineCurve3(v0, v2);
    const matHalo = new V.THREE.MeshBasicMaterial({ transparent: true, depthWrite: false, blending: mel });
    tubes.push([new V.THREE.Mesh(new V.THREE.TubeGeometry(c, 1, Math.max(0.4, (w * 0.5) * DA.aura.k), 5, false), matHalo), DA.aura.op, false]);
  }
  if (!tubes.length) return null;
  for (const [m, , isAme] of tubes) { m.raycast = () => {}; m.renderOrder = isAme ? 2 : 1; grp.add(m); }
  let colLast = '';
  let opLast = -1;
  return {
    grp,
    peindre(col, op) {
      if (col !== colLast) {
        colLast = col;
        for (const [m] of tubes) m.material.color.set(col);
      }
      if (Math.abs(op - opLast) > 0.003) {
        opLast = op;
        for (const [m, k] of tubes) m.material.opacity = Math.min(1, op * k);
      }
    },
  };
}

/** Active Network layer toggles when sharing is active; null for solo users (no sharing UI). */
function activeLayers(ov) {
  return hasActiveSharing(ov) ? getNetworkLayers() : null;
}

/** Whether link `l` is drawn as a vaulted arc by `updateGlows` rather than a straight line. */
function usesVaultArc(l) {
  return Boolean(l && rendered().g5 && vault() > 0);
}

/** The color of an agent line: the heat of its thread, or at rest that of the thread itself. */
function restedColor(l, state) {
  return state === 'actif' ? colorTemp(linkTemp(l)) : colorsThread(state).aretes;
}

function gLinkStyle5(l) {
  const state = livelinessState(livelinessOf(l.target && l.target.fil));
  let op, col;
  let isActive = state === 'actif';
  if (humanThread(l)) {
    const H = l.source && l.source.humain ? l.source : l.target;
    col = colorsHuman(H).a;
  } else {
    col = restedColor(l, state);
  }
  const P = paletteScene();
  op = g5LinkOpacity({ kind: threadLineKind(l.source, l.target), state, member: !!l.membre, dark: !!P.editorial && !P.clair });
  if (l.__absent) { op *= 0.15; col = paletteScene().hors; isActive = false; }
  else if (graph.hlNode) {
    const linked = graph.hlLinks ? graph.hlLinks.has(l) : false;
    if (!linked) { op *= 0.15; col = paletteScene().hors; isActive = false; }
    else { op = Math.min(1, op * 1.6); col = paletteScene().voisin; isActive = true; }
  }
  if (l.__fondu !== undefined) op *= l.__fondu;
  return { col, op, actif: isActive };
}

function updateGlows() {
  const scene = graph.G && graph.G.scene();
  if (!scene) return;
  if (!graph.auras) graph.auras = new Map();
  const inG5 = rendered().g5 && (vault() > 0 || !!DA.aura);
  if (!inG5) {
    if (graph.auras.size) { for (const o of graph.auras.values()) discardGlow(o); graph.auras.clear(); }
    return;
  }
  const track = DA.piste;
  const add = paletteScene().additif ? 1 : 0;
  const vaulted = vault() > 0;
  for (const [key, l] of graph.links) {
    if (!vaulted && (l.membre || humanThread(l))) {
      const old = graph.auras.get(key);
      if (old) { discardGlow(old); graph.auras.delete(key); }
      continue;
    }
    const rawW = linkWidth(l);
    const w = rawW > 0 ? rawW : (vaulted ? (humanThread(l) ? 0.45 : 0.35) * DA.trait : 0);
    const A = l.source, B = l.target;
    if (!(w > 0) || !A || !B || !Number.isFinite(A.x) || !Number.isFinite(B.x)) {
      const old = graph.auras.get(key);
      if (old) { discardGlow(old); graph.auras.delete(key); }
      continue;
    }
    const st = gLinkStyle5(l);
    let o = graph.auras.get(key);
    const moves = !o || o.piste !== track || o.add !== add || o.actif !== st.actif || o.membre !== !!l.membre
      || Math.abs(o.w - w) > 0.04
      || Math.abs(o.ax - A.x) > 0.25 || Math.abs(o.ay - A.y) > 0.25 || Math.abs(o.az - A.z) > 0.25
      || Math.abs(o.bx - B.x) > 0.25 || Math.abs(o.by - B.y) > 0.25 || Math.abs(o.bz - B.z) > 0.25;
    if (moves) {
      if (o) { discardGlow(o); graph.auras.delete(key); }
      o = makeGlow(l, w, st.actif);
      if (!o) continue;
      o.piste = track; o.add = add; o.actif = st.actif; o.membre = !!l.membre; o.w = w;
      o.ax = A.x; o.ay = A.y; o.az = A.z; o.bx = B.x; o.by = B.y; o.bz = B.z;
      scene.add(o.grp);
      graph.auras.set(key, o);
    }
    const shown = linkShown(l);
    o.grp.visible = shown > 0;
    o.peindre(st.col, st.op * shown);
  }
  for (const [key, o] of graph.auras) {
    if (!graph.links.has(key)) { discardGlow(o); graph.auras.delete(key); }
  }
}

/**
 * The session -> thread link: grey blue, width by the volume of the pair, dimmed if the
 * thread is off, dashed for a member without message (no more mute). A thin link (width 0)
 * renders as a `Line`: the only rendering carrying dashes. Materials are cached by (opacity,
 * state, hover): the library reassigns them at each update (`rhabiller`).
 */
function linkMaterial(l) {
  const off = livelinessState(livelinessOf(l.target && l.target.fil)) === 'eteint';
  const T = linkTemp(l);
  let op = off ? LINK_OP.eteint : LINK_OP.vif;
  let col = colorTemp(T);
  if (rendered().g5) {
    // the active thread bright, the rest set back; from the human to their threads, a thin
    // line in its color
    const state = livelinessState(livelinessOf(l.target && l.target.fil));
    if (humanThread(l)) {
      const H = l.source && l.source.humain ? l.source : l.target;
      col = colorsHuman(H).a;
    } else col = restedColor(l, state);
    op = g5LinkOpacity({ kind: threadLineKind(l.source, l.target), state, member: !!l.membre });
  }
  if (l.__absent) { op *= 0.15; col = paletteScene().hors; }  // not spoken yet
  else if (graph.hlNode) {
    const linked = graph.hlLinks ? graph.hlLinks.has(l) : false;
    if (!linked) { op *= 0.15; col = paletteScene().hors; }
    else { op = Math.min(1, op * 1.6); col = paletteScene().voisin; }
  }
  if (l.__fondu !== undefined) op *= l.__fondu;   // a new line fades in
  if (l.__shown !== undefined) op *= l.__shown;   // the quick filter
  // the color and opacity of the line, for its halo or second arc; in dark, the soul of the
  // line may whiten (Forge style J)
  l.__mat = { col, op };
  if (rendered().g5 && !l.membre && linkWidth(l) > 0 && paletteScene().additif
      && DA.aura && DA.aura.coeur && !graph.hlNode && !l.__absent) {
    col = DA.aura.coeur;
  }
  const dashes = l.membre;
  const key = `${dashes ? 'd' : 'p'}${op.toFixed(3)}${col}`;
  let m = graph.linkMats && graph.linkMats.get(key);
  if (!m) {
    if (!graph.linkMats) graph.linkMats = new Map();
    m = dashes
      ? new graph.V.THREE.LineDashedMaterial({ color: col, transparent: true, opacity: op,
                                               dashSize: 1.6, gapSize: 1.1 })
      : new graph.V.THREE.MeshBasicMaterial({ color: col, transparent: true, opacity: op });
    m.userData.base = op;
    m.userData.chaud = !graph.hlNode && T >= 0.3;
    graph.linkMats.set(key, m);
  }
  return m;
}

function linkColor(l) {
  if (l.__absent) return paletteScene().hors;
  if (graph.hlNode) {
    const linked = graph.hlLinks ? graph.hlLinks.has(l) : false;
    if (!linked) return paletteScene().hors; // outside the neighborhood: nearly off
    return paletteScene().voisin;
  }
  return colorTemp(linkTemp(l));
}

/**
 * The color of a line: the liveliness of its thread; in replay, if it carries its series,
 * its own heat capped by it.
 */
function linkTemp(l) {
  return strokeTint(livelinessOf(l.target && l.target.fil), l.__temp);
}

/**
 * The liveliness of a scene thread, computed at each update (`updateGraph`): the diamond,
 * its lines and the legend read the same.
 */
function livelinessOf(t) {
  if (!t) return 0;
  return t.__viv !== undefined ? t.__viv : threadLiveliness(t);
}

/**
 * Line width: 0.6 + 0.5 x sqrt(messages of the pair), capped at 4; the hovered line thickens
 * a little. A member line renders as a dashed `Line`: its width stays the thin line one.
 */
function linkWidth(l) {
  if (l.membre) return 0;
  if (rendered().g5) {
    // legible from afar: an active thread is followed by a thick line (more still from a
    // working session); the rest steps back; from the human to their threads, a thin line.
    // A guest's line follows the agents' rule (`threadLineKind`, `g5LinkWidth`).
    return g5LinkWidth({
      kind: threadLineKind(l.source, l.target),
      active: livelinessState(livelinessOf(l.target && l.target.fil)) === 'actif',
      working: !!(l.source && l.source.sess && sessionWorks(l.source.sess)),
      hovered: l === graph.hoverLink,
    }) * DA.trait;   // width of the 3D style, same ratios
  }
  if (rendered().epure) {   // thin, straight line; a hot line a bit more marked
    const w0 = linkTemp(l) >= 0.3 ? 0.9 : 0.35;
    return l === graph.hoverLink ? w0 + 0.5 : w0;
  }
  const outside = false; // width no longer moves on hover (it required a refresh: flicker)
  if (outside) return 0.3;
  // a hot line thickens (token --scene-trait-chaud: +35% at most on ink, more on pearl,
  // where light does not carry); the library line is only the soft heart of the beam
  // (filaments surround it, `updateBeams`): thinner, it thickens a bit when hot.
  const T = linkTemp(l);
  const w = (0.35 + 0.3 * Math.sqrt(Math.max(0, volume(l, l.msgs)))) * (1 + paletteScene().trait.chaud * T);
  return l === graph.hoverLink ? Math.min(2.6, w + 0.4) : Math.min(2.6, w);
}

// -- repository envelopes --------------------------------------------
//
// The sessions of one repository are surrounded by a light sphere, in the scene (not in the
// graph group: the library neither hovers nor grabs it, and its raycast is neutralized). A
// repository with a single session also has its own: ring and name say the repository even
// when there is nothing to group; its radius is the ball and the margin. Humans, threads and
// sessions without repository are never grouped.
const FORCE_REPO = 0.04;       // pull toward the repository center, gentle (0.15 before)
// In Plain, not this pull to center (it folded branches): `repoReminder`, as a crown.
const OFF_CENTER_REPO = 1.4;    // beyond this multiple of the median distance, the pull is
                                // tripled
// The gap between neighboring envelopes (2.5 per unit of overlap and alpha, bounded):
// `DEPOTS_SEPARATION` of network-pure.js.
const MARGIN_REPO = 14;         // air between the most eccentric ball and the envelope
const RING_REPO = 0.4;       // outline opacity (no fill, to remain an outline)
const ENVELOPE = { suivi: 110, fondu: 500 };   // ms: tracking of the displayed circle, fade of a
                                                // new circle

/**
 * The placed sessions of one repository, per repository: center (average) and nodes. A
 * single-session repository appears there too.
 */
function repoGroups(nodes) {
  const by = new Map();
  for (const n of nodes) {
    const repo = n.sess && n.sess.repo;
    if (outsideRepo(n)) continue;   // the liaison has its team ring
    if (!repo || !Number.isFinite(n.x) || !Number.isFinite(n.y) || !Number.isFinite(n.z)) continue;
    if (!by.has(repo)) by.set(repo, { repo, noeuds: [], cx: 0, cy: 0, cz: 0 });
    const g = by.get(repo);
    g.noeuds.push(n); g.cx += n.x; g.cy += n.y; g.cz += n.z;
  }
  for (const g of by.values()) {
    g.cx /= g.noeuds.length; g.cy /= g.noeuds.length; g.cz /= g.noeuds.length;
  }
  return by;
}

/**
 * A single rule: the circle of a repository surrounds all its sessions, in all renderings.
 * Center: the middle of the box enclosing their balls; radius: the ball farthest from this
 * center, plus the margin. Both vary continuously with positions (neither sort, quantile nor
 * nearest half: nothing flips from one frame to the next); display follows them smoothly
 * (`updateEnvelopes`). Sessions stay grouped by forces (`repoReminder`, `separerDepots`), not
 * by a circle that would leave some out.
 */
export function repoEnvelope(g) {
  let x0 = Infinity, y0 = Infinity, z0 = Infinity, x1 = -Infinity, y1 = -Infinity, z1 = -Infinity;
  for (const n of g.noeuds) {
    const r = nodeRadius(n);
    x0 = Math.min(x0, n.x - r); x1 = Math.max(x1, n.x + r);
    y0 = Math.min(y0, n.y - r); y1 = Math.max(y1, n.y + r);
    z0 = Math.min(z0, n.z - r); z1 = Math.max(z1, n.z + r);
  }
  const cx = (x0 + x1) / 2, cy = (y0 + y1) / 2, cz = (z0 + z1) / 2;
  let r = 0;
  for (const n of g.noeuds) r = Math.max(r, Math.hypot(n.x - cx, n.y - cy, n.z - cz) + nodeRadius(n));
  return { cx, cy, cz, r: r + MARGIN_REPO };
}

/** The short name of a repository: the last segment of its path. */
function repoName(repo) { return String(repo).split('/').filter(Boolean).pop() || String(repo); }

// -- team rings -----------------------------------------------
//
// On the pattern of repository envelopes: an "Organization › Team" ring surrounds the
// liaison session and the open shared threads of the team (`share-pure.teamGroups`).
// Color of the interface accent, outside the repository palette: a team ring does not blend
// with a repository; thin double line where the repository has only one. Without an
// availability, no ring: the user's scene does not change.
const COLOR_TEAM = () => paletteScene().equipe;
const FORCE_TEAM = 0.08;      // pull toward the team center, gentler than that of the
                                // repository
const MARGIN_TEAM = 18;
const MARGIN_ORG = 42;

/** Bounding sphere of the active organization around all placed nodes. */
function orgEnvelope(nodes) {
  let x0 = Infinity, y0 = Infinity, z0 = Infinity, x1 = -Infinity, y1 = -Infinity, z1 = -Infinity;
  let count = 0;
  for (const n of nodes) {
    if (!Number.isFinite(n.x) || !Number.isFinite(n.y) || !Number.isFinite(n.z)) continue;
    const r = radiusOf(n);
    x0 = Math.min(x0, n.x - r); x1 = Math.max(x1, n.x + r);
    y0 = Math.min(y0, n.y - r); y1 = Math.max(y1, n.y + r);
    z0 = Math.min(z0, n.z - r); z1 = Math.max(z1, n.z + r);
    count += 1;
  }
  if (!count) return null;
  const cx = (x0 + x1) / 2, cy = (y0 + y1) / 2, cz = (z0 + z1) / 2;
  let r = 0;
  for (const n of nodes) {
    if (!Number.isFinite(n.x) || !Number.isFinite(n.y) || !Number.isFinite(n.z)) continue;
    r = Math.max(r, Math.hypot(n.x - cx, n.y - cy, n.z - cz) + radiusOf(n));
  }
  return { cx, cy, cz, r: r + MARGIN_ORG };
}

/** Bounding sphere of a team: like that of a repository, threads included. */
export function teamEnvelope(g) {
  const d = g.noeuds.map(n => Math.hypot(n.x - g.cx, n.y - g.cy, n.z - g.cz) + radiusOf(n)).sort((a, b) => a - b);
  const q3 = d[Math.min(d.length - 1, Math.floor(d.length * 0.75))];
  return { cx: g.cx, cy: g.cy, cz: g.cz, r: Math.min(d[d.length - 1], q3 * 1.5) + MARGIN_TEAM };
}

/**
 * The pull of sessions toward their repository, in Plain: a crown around the center of the
 * linked sessions of the repository (those with a thread over the period), not the exact
 * center: the pull to center folded the branches of the tree. A linked session is free
 * within `COHESION.rayon` of this center, brought back gently beyond (sessions of one
 * repository hold a bit tighter, its circle surrounds them all without covering the scene).
 * A session without link (the user asked they sit at the center of their repository, not at
 * the global center) is pulled more firmly, up to `ISOLEE.rayon`. Without a linked session
 * in its repository, it keeps the pull to the scene center (`organiser`). Sets `__ancree`.
 */
const COHESION = { rayon: 55, force: 0.06 };
const ISOLATED = { rayon: 45, force: 0.15 };
function repoReminder(g, alpha) {
  const linked = g.noeuds.filter((n) => n.__deg);
  for (const n of g.noeuds) n.__ancree = !n.__deg && linked.length > 0;
  if (!linked.length) return;
  let cx = 0, cy = 0, cz = 0;
  for (const n of linked) { cx += n.x / linked.length; cy += n.y / linked.length; cz += n.z / linked.length; }
  for (const n of g.noeuds) {
    const { rayon: radius, force } = n.__deg ? COHESION : ISOLATED;
    const dx = cx - n.x, dy = cy - n.y, dz = cz - n.z;
    const d = Math.hypot(dx, dy, dz);
    if (d <= radius) continue;
    const k = force * alpha * (d - radius) / d;
    n.vx += dx * k; n.vy += dy * k; n.vz += dz * k;
  }
}

/** The envelopes of the frame: repositories, teams, and organization halo. */
function envelopes() {
  // In G5 sharing mode, team quarters, satellite circles, and the outer organization ring
  // are drawn cleanly on the ground plane inside `updateIslands` instead of billboard rings.
  if (rendered().g5 && graph.g5 && graph.g5.b2) return [];
  const out = [];
  const layers = activeLayers(graph.dernierOv);
  const colors = new Map();
  for (const n of graph.nodes.values()) {
    if (n.sess && n.sess.repo && !colors.has(n.sess.repo)) {
      colors.set(n.sess.repo, repoColor(n.sess.color_slot, n.sess.color_hex));   // free color
    }
  }
  // the repository is its island and plate (`updateIslands`); only teams keep their ring
  const showRepos = !layers || nodeVisibleUnderLayers({ type: 'repo' }, layers);
  if (!rendered().g5 && showRepos) for (const [repo, g] of repoGroups(graph.nodes.values())) {
    // on a long period, the name only from 3 nodes.
    out.push({ cle: `d:${repo}`, e: repoEnvelope(g), col: colors.get(repo) || repoSlot(null),
               nom: repoName(repo), equipe: false, nomVu: visibleRepoName(g.noeuds.length, graph.longue) });
  }
  if (layers && nodeVisibleUnderLayers({ type: 'team' }, layers)) {
    for (const [id, g] of teamGroups(graph.nodes.values())) {
      out.push({ cle: `e:${id}`, e: teamEnvelope(g), col: COLOR_TEAM(), nom: g.libelle, equipe: true });
    }
  }
  if (layers && nodeVisibleUnderLayers({ type: 'organization' }, layers)) {
    const org = organizationSummary(graph.dernierOv);
    const e = org ? orgEnvelope(graph.nodes.values()) : null;
    if (org && e) {
      out.push({
        cle: 'org:active',
        e,
        col: paletteScene().fil.actif,
        nom: tp('net.org_halo_title', { name: org.name }),
        sub: tp('net.org_halo_sub', {
          members: tn('net.n_people', org.memberCount),
          teams: tn('net.n_teams', org.teamCount),
        }),
        equipe: false,
        organisation: true,
      });
    }
  }
  return out;
}

/**
 * Places, moves and removes the envelopes (called at each frame, before labels). An envelope
 * = a ring turned toward the camera (the outline reads without overloading), double for a
 * team; its name lives in HTML, at the top.
 */
function updateEnvelopes(cam, camDir, hPx, wL) {
  const V = graph.V, scene = graph.G.scene();
  if (!graph.depots) graph.depots = new Map();
  const list = envelopes();
  const views = new Set(list.map(x => x.cle));
  for (const [key, v] of graph.depots) {
    if (views.has(key)) continue;
    scene.remove(v.grp); v.rings.forEach(r => r.material.dispose()); v.el.remove();
    graph.depots.delete(key);
  }
  const top = new V.THREE.Vector3();
  const names = [];
  const tNow = performance.now();
  for (const x of list) {
    let v = graph.depots.get(x.cle);
    if (!v) {
      const grp = new V.THREE.Group();
      // a single dotted circle (a team no longer doubles it, no inner band of light).
      const rings = [1].map((r) => {
        const pts = [];
        for (let i = 0; i < 160; i++) {
          const a = (i / 160) * Math.PI * 2;
          pts.push(new V.THREE.Vector3(Math.cos(a) * r, Math.sin(a) * r, 0));
        }
        const ring = new V.THREE.LineLoop(new V.THREE.BufferGeometry().setFromPoints(pts),
          new V.THREE.LineDashedMaterial({ transparent: true,
            opacity: x.organisation ? RING_REPO * 1.15 : RING_REPO * 1.6,
            depthWrite: false,
            dashSize: x.organisation ? 0.02 : 0.035,
            gapSize: x.organisation ? 0.022 : 0.028 }));
        ring.computeLineDistances();
        ring.material.userData.op0 = ring.material.opacity;
        ring.raycast = () => {}; ring.renderOrder = x.organisation ? -2 : -1;  // neither hover nor grab
        grp.add(ring);
        return ring;
      });
      // In Editorial, add a brushed silver metallic orbital ring to organization and team envelopes.
      if (paletteScene().editorial && (x.organisation || x.equipe)) {
        const metalRing = new V.THREE.Mesh(
          new V.THREE.TorusGeometry(1, x.organisation ? 0.008 : 0.006, 10, 128),
          editorialSilverMat(V, { opacity: x.organisation ? 0.58 : 0.68, depthWrite: false }),
        );
        metalRing.userData.pbrMetal = true;
        metalRing.material.userData.op0 = metalRing.material.opacity;
        metalRing.raycast = () => {};
        metalRing.renderOrder = x.organisation ? -2 : -1;
        grp.add(metalRing);
        rings.push(metalRing);
      }
      scene.add(grp);
      const cls = x.organisation ? 'glabel depot organisation' : x.equipe ? 'glabel depot equipe' : 'glabel depot';
      const el = h('span', { class: cls });
      graph.labelLayer.appendChild(el);
      // `e`, the displayed circle; `ne`, its birth (entry fade)
      v = { grp, rings, el, col: null, nom: null, sub: null, e: { ...x.e }, t: tNow, ne: tNow };
      graph.depots.set(x.cle, v);
    }
    // The displayed circle follows its target smoothly (time constant `ENVELOPPE.suivi`): a
    // session arriving or leaving, a circle changing size no longer jump from one frame to
    // the next; a new circle fades in.
    const e = v.e;
    // the bounded step: a slow frame (a rebuild) does not make the circle jump
    const trackingK = 1 - Math.exp(-Math.min(Math.max(0, tNow - v.t), 34) / ENVELOPE.suivi);
    v.t = tNow;
    for (const c of ['cx', 'cy', 'cz', 'r']) e[c] += (x.e[c] - e[c]) * trackingK;
    const fade = Math.min(1, (tNow - v.ne) / ENVELOPE.fondu);
    if (v.fondu !== fade) { v.fondu = fade; v.rings.forEach((r) => { r.material.opacity = r.material.userData.op0 * fade; }); v.el.style.opacity = fade < 1 ? String(fade * 0.85) : ''; }
    if (v.col !== x.col) {
      v.col = x.col;
      v.rings.forEach((r) => { if (!r.userData.pbrMetal) r.material.color.set(x.col); });
      v.el.style.color = x.col;
      v.el.style.setProperty('--teinte', x.col);
    }
    if (v.nom !== x.nom || v.sub !== (x.sub || null)) {
      v.nom = x.nom; v.sub = x.sub || null;
      if (v.sub) appendAll(clear(v.el), [h('span', { class: 'gl-org-title', text: x.nom }), h('span', { class: 'gl-org-sub', text: v.sub })]);
      else v.el.textContent = x.nom;
    }
    v.rings.forEach((r) => { if (r.isMesh && !r.userData.pbrMetal) r.visible = !rendered().epure; });   // the dashes alone
    v.grp.position.set(e.cx, e.cy, e.cz);
    v.grp.scale.setScalar(e.r);
    v.grp.quaternion.copy(cam.quaternion);
    // the name: at the top of the envelope seen from the camera
    top.set(0, 1, 0).applyQuaternion(cam.quaternion).multiplyScalar(e.r).add(v.grp.position);
    const front = top.clone().sub(cam.position).dot(camDir) > 0 && x.nomVu !== false;
    v.el.classList.toggle('off', !front);
    if (front) {
      top.project(cam);
      const w = v.el.offsetWidth || 60, hN = v.el.offsetHeight || 14;
      if (v.el.offsetWidth) { v.el.__w = w; v.el.__h = hN; } // for framing
      // within the useful zone: never under a bar laid on the scene
      const z = currentZone(wL, hPx * 2);
      const x2 = Math.min(Math.max(((top.x + 1) / 2) * wL, 30), wL - 30);
      const y = Math.min(Math.max(((1 - top.y) / 2) * hPx * 2, z.haut + hN + 4), hPx * 2 - z.bas - 4);
      names.push({ v, x: x2, y, w, h: hN });
    }
  }
  // Names do not overlap: top to bottom, a name touching another moves below it.
  names.sort((a, b) => a.y - b.y);
  const setOnes = [];
  for (const m of names) {
    for (let i = 0; i < 8; i++) {
      const q = setOnes.find(o => Math.abs(o.x - m.x) < (o.w + m.w) / 2 + 4 && m.y > o.y - o.h - 2 && m.y - m.h < o.y + 2);
      if (!q) break;
      m.y = q.y + m.h + 2;
    }
    setOnes.push(m);
    m.v.el.style.transform = `translate(${Math.round(m.x)}px, ${Math.round(m.y)}px) translate(-50%, -100%)`;
  }
}

function threeOf(n) {
  if (n.fil) return threadViz(n);
  if (n.humain) return vizHuman(n);
  return agentViz(n);
}

// -- the G5 layout ------------------------------------------------
//
// The G5 mockup, chosen by the human, carried into the scene: `network-g5-pure.layoutG5`
// computes places (islands in a crown around the human, columns, thread floor); each node is
// pinned there (`fx`, `fy`, `fz`) and slides softly when it changes (force `g5`); the
// simulation decides nothing any more. Islands, their plates, floor and ruler are scene
// objects outside the graph (neither hover nor grab), redone when the layout changes
// (`updateIslands`), the plate repositioned at each frame on the edge of its island facing the
// camera (`followIslands`).

/**
 * The G5 camera: long focal length, `G5.elevation` degrees above the ground at start (the
 * crown assumes it so that front islands do not hide the foot of back ones); polar angles
 * allowed (from vertical), never under the ground. It turns around the human's axis
 * (`cadrer`).
 */
const G5_CAMERA = { fov: 18, elevation: G5.elevation, polaireMin: 0.25, polaireMax: 1.53 };
/**
 * The minimal height of a repository plate on screen, in px: an island at the back of the
 * crown keeps a name readable from afar.
 */
const PLATE_MIN_PX = 20;

/** The context used of a session, in %, or null (also for a hibernated session). */
function pctOf(s) {
  const m = liveContextMetrics(s);
  return m && m.percent != null && Number.isFinite(Number(m.percent)) ? Number(m.percent) : null;
}

/** The repository of a session node, as G5 files it (`SANS_DEPOT` without repository). */
function repoG5(n) {
  const r = n && n.sess && n.sess.repo;
  return r && r !== 'aucun' ? r : NO_REPOSITORY;   // "aucun": declared without repository
}

/** The color of each repository of the scene (that of its sessions). */
function reposTints() {
  const out = new Map();
  for (const n of graph.nodes.values()) {
    if (!n.sess) continue;
    const r = repoG5(n);
    if (!out.has(r)) out.set(r, r !== NO_REPOSITORY ? repoColor(n.sess.color_slot, n.sess.color_hex) : paletteScene().gris);
  }
  return out;
}

const GLIDE_STEP_MS = 60;

/**
 * Computes the G5 layout of the graph nodes and pins each: a new node is placed there right
 * away, an already placed one slides there (force `g5`, the simulation is restarted if a
 * target moved).
 */
function setG5() {
  const G = graph.G;
  if (!G || !rendered().g5) return;
  const { nodes } = G.graphData();
  const idOf = (code) => { const e = graph.byCode && graph.byCode.get(code); return e ? e.node.id : null; };
  const written = new Set();
  for (const x of graph.humains || []) for (const p of x.threads || []) written.add(p.thread_id);
  const entry = { sessions: [], fils: [], humains: [] };
  const b2Model = graph.b2Model || null;
  if (b2Model) {
    // what a layer hides takes no room either: the scene tightens, and the view with it
    const layers = activeLayers(graph.dernierOv);
    entry.sharing = { ...b2Model,
      teams: !layers || layers.teams ? b2Model.teams : [],
      organization: !layers || layers.organization ? b2Model.organization : null };
  }
  for (const n of nodes) {
    if (n.fil) {
      n.__humainEcrit = written.has(n.fil.id);
      const members = [...(n.fil.sessions || []).map((p) => idOf(p.code)), ...(n.fil.members || []).map(idOf)];
      // the human takes part (writes there or is a member): the thread goes up to the top
      // floor
      const human = n.__humainEcrit || !!((n.fil.humans || []).length || (n.fil.human_members || []).length);
      const sh = n.fil.sharing || n.fil.partage;
      const teamId = n.fil.team_id ?? (sh && sh.team && sh.team.id) ?? null;
      entry.fils.push({
        id: n.id,
        msgs: n.fil.messages || 0,
        membres: members.filter(Boolean),
        humain: human,
        shared: Boolean(sh || teamId != null),
        teamId,
      });
    } else if (n.humain) {
      const humThreads = [];
      if (n.invite) {
        if (n.humain.thread_id != null) humThreads.push('t:' + n.humain.thread_id);
        for (const p of n.humain.threads || []) {
          if (p && p.thread_id != null) humThreads.push('t:' + p.thread_id);
        }
      } else if (n.teammate) {
        for (const id of n.humain.teamThreadIds || []) {
          if (id != null) humThreads.push('t:' + id);
        }
        for (const p of n.humain.threads || []) {
          if (p && p.thread_id != null) humThreads.push('t:' + p.thread_id);
        }
      }
      entry.humains.push({
        id: n.id,
        invite: Boolean(n.invite),
        teammate: Boolean(n.teammate),
        peerName: n.peerName || n.humain.display_name || n.humain.name || null,
        // guests sit on a ring in the direction of their threads (beyond the teams when shown);
        // teammates pass their thread links so compass orientation can align human-only peers.
        fils: [...new Set(humThreads)],
      });
    }
    else if (n.sess) entry.sessions.push({
      id: n.id, code: n.sess.code || null, relais: n.sess.handoff_codes || [],
      repo: repoG5(n), travaille: sessionWorks(n.sess), pct: pctOf(n.sess),
      isMine: n.sess.is_mine !== false,
      ownerName: n.sess.owner_display_name || null,
      liaisonTeams: (n.sess.liaisons || n.sess.liaison || []).map((t) => t.id),
    });
  }
  // the proportion of the useful zone of the panel (without the bars laid on it): the number
  // of rows follows it
  const wL = (graph.host && graph.host.clientWidth) || 800, earlyH = (graph.host && graph.host.clientHeight) || 500;
  const z = usefulZone(wL, earlyH);
  const format = wL / Math.max(120, earlyH - z.haut - z.bas);
  const inReplay = replayCut() !== null;
  const memory = !inReplay && graph.g5Memory
    && Math.abs((graph.g5Memory.format || format) - format) / format < 0.25 ? graph.g5Memory : null;
  // the clock drives the glides; a replayed slice is always drawn afresh
  const now = Date.now(), glideMs = REDUCED ? 0 : GLIDE.ms;
  const lay = (from, at, tighten = false) => layoutG5(entry, { format, elevation: G5_CAMERA.elevation, memoire: from, now: at, glideMs, tighten });
  const d = lay(memory, inReplay ? undefined : now, !!graph.layersChanged);
  if (!inReplay) graph.g5Memory = d.memoire;
  scheduleGlide(d.gliding);
  // sessions left, or a layer changed: the view goes, in the same time, where the scene goes
  const follow = d.tightens;
  graph.layersChanged = false;
  let moves = false;
  for (const n of nodes) {
    const p = d.sessions.get(n.id) || d.fils.get(n.id) || d.humains.get(n.id);
    if (!p) continue;
    n.__g5 = { x: p.x, y: p.y, z: p.z };
    if (!Number.isFinite(n.fx) || !Number.isFinite(n.fy) || !Number.isFinite(n.fz)) {
      n.x = n.fx = p.x; n.y = n.fy = p.y; n.z = n.fz = p.z;
      n.vx = n.vy = n.vz = 0;
      moves = true;
    } else if (Math.abs(n.fx - p.x) + Math.abs(n.fy - p.y) + Math.abs(n.fz - p.z) > 0.05) moves = true;
  }
  for (const v of graph.tviz.values()) dressThread(v);   // the ring of threads the human writes in
  graph.g5 = d;
  updateIslands();
  // New data already restart the engine; otherwise the restart waits for the library to have
  // set up its simulation (restarting before made the frame fail).
  if (moves && !graph.donneesNeuves) {
    clearTimeout(graph.g5T);
    graph.g5T = setTimeout(() => { if (graph.G) graph.G.d3ReheatSimulation(); }, 30);
  }
  graph.donneesNeuves = false;
  if (follow && graph.framed && !graph.userMoved) {
    if (!d.gliding) frameOn(d, REDUCED ? 0 : 400);
    else frameOn(lay(d.memoire, now + GLIDE.ms), GLIDE.ms);
  }
}

/** Lays out again on its own while something glides. */
function scheduleGlide(gliding) {
  clearTimeout(graph.decayT);
  if (!gliding) return;
  graph.decayT = setTimeout(() => {
    if (!graph.G || !rendered().g5 || current !== 'reseau') return;   // the next view read resumes
    if (graph.dragging) { scheduleGlide(gliding); return; }
    setG5();
  }, GLIDE_STEP_MS);
}

/** Frames the layout `d` in `ms`, where its nodes will be rather than where they are. */
function frameOn(d, ms) {
  const was = graph.g5, places = [];
  for (const n of graph.nodes.values()) {
    const p = d.sessions.get(n.id) || d.fils.get(n.id) || d.humains.get(n.id);
    if (!p) continue;
    places.push([n, n.x, n.y, n.z, n.__g5]);
    n.x = p.x; n.y = p.y; n.z = p.z; n.__g5 = { x: p.x, y: p.y, z: p.z };
  }
  graph.g5 = d;
  frameView(false, ms);
  graph.g5 = was;
  for (const [n, x, y, z, g5] of places) { n.x = x; n.y = y; n.z = z; n.__g5 = g5; }
}

/**
 * When the simulation stops: each G5 node has its exact place (at one frame per second, the
 * slide has not always finished); true if a restart was needed to place it.
 */
function finishG5() {
  if (!rendered().g5 || !graph.G) return false;
  let remainder = false;
  for (const n of graph.nodes.values()) {
    const c = n.__g5;
    if (!c || !Number.isFinite(n.fx)) continue;
    if (Math.abs(n.fx - c.x) + Math.abs(n.fy - c.y) + Math.abs(n.fz - c.z) > 0.05) {
      n.fx = c.x; n.fy = c.y; n.fz = c.z; remainder = true;
    }
  }
  if (remainder) graph.G.d3ReheatSimulation();
  return remainder;
}

/**
 * The shaft of a session, at each frame: from ground to its head (the node is at the head
 * center).
 */
function setColumn(v) {
  if (!v.colonne) return;
  const on = !!rendered().g5;
  v.colonne.visible = on; v.aretes.visible = on && (!v.unite || !!DA.gardeFut);
  if (v.socle) v.socle.visible = on;
  if (v.colArmature) { v.colArmature.base.visible = on; v.colArmature.cap.visible = on; }
  if (v.unite) for (const o of v.unite.objets) if (!on) o.visible = false;
  if (!on) return;
  const head = columnHead(0).ts * 0.42;
  const hc = Math.max(0.5, (Number.isFinite(v.n.y) ? v.n.y : 0) - head);
  v.colonne.position.y = -head; v.colonne.scale.set(1, hc, 1);
  v.aretes.position.y = -head; v.aretes.scale.set(1, hc, 1);
  if (v.socle) { v.socle.visible = on; v.socle.position.y = 0.3 - (Number.isFinite(v.n.y) ? v.n.y : 0); }
  if (v.colArmature) {
    v.colArmature.base.position.y = 0.55 - (Number.isFinite(v.n.y) ? v.n.y : 0);
    v.colArmature.cap.position.y = -head;
  }
  if (v.unite) {
    const R = graph.g5 && graph.g5.regle;
    v.unite.poser(Number.isFinite(v.n.y) ? v.n.y : 0, head, R ? R.socle + R.hmax : hc, performance.now(), !!v.travaille && !REDUCED);
  }
}

/**
 * The plate of a repository: its name in capitals on a low one-line plate, edged in its
 * color; the number working as a green pill (nothing when nobody works).
 */
function plateTexture(name, col, deck) {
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
function islandTexture(what) {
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
function fadeIsland(opacities, fade = 1) {
  for (const [material, opacity] of opacities) material.opacity = opacity * fade;
}

/** The plate of a team quarter, kept: the circles are redrawn at each step of a glide. */
function quarterPlate(name, col) {
  const key = [name, col, paletteScene().version].join('|');
  if (!graph.quarterPlates) graph.quarterPlates = new Map();
  if (!graph.quarterPlates.has(key)) {
    const plate = plateTexture(name, col, 0);
    plate.t.userData = { partage: true };
    graph.quarterPlates.set(key, plate);
  }
  return graph.quarterPlates.get(key);
}

/**
 * The perimeter on the ground: my golden dashed circle, the team quarters, the circle of each
 * person, and the dotted circle of the organization.
 */
function drawPerimeter(b2, showTeams, showOrg) {
  const V = graph.V, scene = graph.G.scene(), P = paletteScene();
  const basic = (o) => new V.THREE.MeshBasicMaterial({ transparent: true, depthWrite: false, ...o });
  const neutral = (o) => { o.raycast = () => {}; return o; };
  const b2Grp = new V.THREE.Group();
  const goldCol = P.humain.de;
  const alaCol = P.vif;
  const orgCol = P.fil.actif;

  // 1. Subtle golden dashed circle around my own repositories.
  {
    const pts = [];
    for (let i = 0; i < 160; i++) {
      const a = (i / 160) * Math.PI * 2;
      pts.push(new V.THREE.Vector3(Math.cos(a) * b2.myCircleR, 0.36, Math.sin(a) * b2.myCircleR));
    }
    const myRing = neutral(new V.THREE.LineLoop(
      new V.THREE.BufferGeometry().setFromPoints(pts),
      new V.THREE.LineDashedMaterial({
        color: goldCol, transparent: true, opacity: P.clair ? 0.56 : 0.50,
        dashSize: 3.5, gapSize: 5.5, depthWrite: false,
      }),
    ));
    myRing.computeLineDistances();
    myRing.renderOrder = -1;
    b2Grp.add(myRing);
  }

  // 2. Annular sector quarters for each team I belong to.
  if (showTeams) {
    for (const q of b2.quarters) {
      const segs = Math.max(24, Math.ceil((q.aEnd - q.aStart) * 32));
      const verts = [];
      for (let i = 0; i < segs; i++) {
        const a0 = q.aStart + (i / segs) * (q.aEnd - q.aStart);
        const a1 = q.aStart + ((i + 1) / segs) * (q.aEnd - q.aStart);
        const c0 = Math.cos(a0), s0 = Math.sin(a0);
        const c1 = Math.cos(a1), s1 = Math.sin(a1);
        verts.push(
          c0 * q.rIn, 0.24, s0 * q.rIn,
          c0 * q.rOut, 0.24, s0 * q.rOut,
          c1 * q.rOut, 0.24, s1 * q.rOut,
          c0 * q.rIn, 0.24, s0 * q.rIn,
          c1 * q.rOut, 0.24, s1 * q.rOut,
          c1 * q.rIn, 0.24, s1 * q.rIn,
        );
      }
      const wGeo = new V.THREE.BufferGeometry();
      wGeo.setAttribute('position', new V.THREE.Float32BufferAttribute(verts, 3));
      const wedge = neutral(new V.THREE.Mesh(
        wGeo,
        basic({ color: alaCol, opacity: P.clair ? 0.06 : 0.015, side: V.THREE.DoubleSide }),
      ));
      wedge.renderOrder = -3;
      wedge.userData.quarter = q;
      b2Grp.add(wedge);

      // Subtle radial & arc hairline borders.
      const borderPts = [];
      for (let i = 0; i <= segs; i++) {
        const a = q.aStart + (i / segs) * (q.aEnd - q.aStart);
        borderPts.push(new V.THREE.Vector3(Math.cos(a) * q.rOut, 0.34, Math.sin(a) * q.rOut));
      }
      for (let i = segs; i >= 0; i--) {
        const a = q.aStart + (i / segs) * (q.aEnd - q.aStart);
        borderPts.push(new V.THREE.Vector3(Math.cos(a) * q.rIn, 0.34, Math.sin(a) * q.rIn));
      }
      const border = neutral(new V.THREE.LineLoop(
        new V.THREE.BufferGeometry().setFromPoints(borderPts),
        new V.THREE.LineBasicMaterial({
          color: alaCol, transparent: true, opacity: P.clair ? 0.38 : 0.30, depthWrite: false,
        }),
      ));
      border.renderOrder = -2;
      border.userData.quarter = q;
      b2Grp.add(border);

      // Team name badge cleanly outside the outer arc edge of the quarter.
      if (q.name) {
        const badgeCol = P.vif;
        const { t, W, H, px } = quarterPlate(q.name, badgeCol);
        const kp = (G5.plaque * 0.92) / px;
        const badge = neutral(new V.THREE.Sprite(new V.THREE.SpriteMaterial({
          map: t, transparent: true, depthTest: false, depthWrite: false,
        })));
        // the name runs outward from the quarter, never over the islands
        badge.center.set(0.5 - 0.5 * Math.cos(q.aMid), 0.5);
        const rBadge = q.rOut + 14;
        badge.position.set(Math.cos(q.aMid) * rBadge, 2.0, Math.sin(q.aMid) * rBadge);
        badge.scale.set(W * kp, H * kp, 1);
        badge.renderOrder = 10;
        badge.userData.quarter = q;
        b2Grp.add(badge);
        graph.b2Badges.push({ sprite: badge, w: W * kp, h: H * kp });
      }
    }
  }

  // 3. Per-person satellite circles on the perimeter.
  for (const sat of b2.satellites) {
    if (!showTeams && !sat.standalone) continue;
    const satDisc = neutral(new V.THREE.Mesh(
      new V.THREE.CircleGeometry(sat.r, 64),
      basic({ color: alaCol, opacity: P.clair ? 0.045 : 0.014 }),
    ));
    satDisc.rotation.x = -Math.PI / 2;
    satDisc.position.set(sat.x, 0.28, sat.z);
    satDisc.renderOrder = -2;
    satDisc.userData.disc = sat;
    b2Grp.add(satDisc);

    const satPts = [];
    for (let i = 0; i < 96; i++) {
      const a = (i / 96) * Math.PI * 2;
      satPts.push(new V.THREE.Vector3(sat.x + Math.cos(a) * sat.r, 0.38, sat.z + Math.sin(a) * sat.r));
    }
    const satRing = neutral(new V.THREE.LineLoop(
      new V.THREE.BufferGeometry().setFromPoints(satPts),
      new V.THREE.LineDashedMaterial({
        color: goldCol, transparent: true, opacity: P.clair ? 0.52 : 0.45,
        dashSize: 2.2, gapSize: 4.2, depthWrite: false,
      }),
    ));
    satRing.computeLineDistances();
    satRing.renderOrder = -1;
    satRing.userData.disc = sat;
    b2Grp.add(satRing);
  }

  // 4. Outer organization dotted ring + top badge (no counters).
  if (showOrg && b2.organization) {
    const orgPts = [];
    for (let i = 0; i < 200; i++) {
      const a = (i / 200) * Math.PI * 2;
      orgPts.push(new V.THREE.Vector3(Math.cos(a) * b2.orgR, 0.32, Math.sin(a) * b2.orgR));
    }
    const orgRing = neutral(new V.THREE.LineLoop(
      new V.THREE.BufferGeometry().setFromPoints(orgPts),
      new V.THREE.LineDashedMaterial({
        color: orgCol, transparent: true, opacity: P.clair ? 0.62 : 0.55,
        dashSize: 3.5, gapSize: 7.5, depthWrite: false,
      }),
    ));
    orgRing.computeLineDistances();
    orgRing.renderOrder = -2;
    b2Grp.add(orgRing);

    if (graph.labelLayer && !graph.b2OrgEl) {
      const el = h('span', {
        class: 'glabel depot organisation',
        text: tp('net.org_halo_title', { name: b2.organization.name }),
      });
      el.style.color = orgCol;
      el.style.setProperty('--teinte', orgCol);
      graph.labelLayer.appendChild(el);
      graph.b2OrgEl = el;
    }
  }

  scene.add(b2Grp);
  graph.iles.push({ il: null, grp: b2Grp, perimeter: { showTeams, showOrg } });
}

/** Takes an island (or the circles) off the scene, with what only it used. */
function discardGround(grp) {
  graph.G.scene().remove(grp);
  grp.traverse((x) => {
    if (x.geometry) x.geometry.dispose();
    if (x.material) {
      if (x.material.map && !(x.material.map.userData && x.material.map.userData.partage)) x.material.map.dispose();
      x.material.dispose();
    }
  });
}

/**
 * One step of a glide on islands already built: ground moved and scaled, ghost faded, the
 * circles around them redrawn.
 */
function glideIslands(d) {
  const byRepo = new Map(d.iles.map((island) => [island.repo, island]));
  for (const o of graph.iles || []) {
    const island = o.il && byRepo.get(o.il.repo);
    if (!island) continue;
    const k = island.R / o.built.R;
    o.ground.scale.set(k, 1, k);
    o.ground.position.set(island.x - k * o.built.x, 0, island.z - k * o.built.z);
    o.il = island;   // the plate follows at the next frame
    fadeIsland(o.opacities, island.fade);
  }
  const circles = (graph.iles || []).find((o) => o.perimeter);
  if (!circles || !d.b2) return;
  discardGround(circles.grp);
  graph.iles.splice(graph.iles.indexOf(circles), 1);
  graph.b2Badges = [];
  drawPerimeter(d.b2, circles.perimeter.showTeams, circles.perimeter.showOrg);
}

/**
 * Places (or redoes) the islands of the G5 layout: the ground disc and its edge, its
 * plate; the ground grid and the "context used" ruler. Redone only if what they show
 * changed.
 */
function updateIslands() {
  const V = graph.V, scene = graph.G && graph.G.scene();
  if (!scene) return;
  const d = rendered().g5 ? graph.g5 : null;
  // an emptied repository has no session left to give its color: the last one is kept
  if (!graph.repoTints) graph.repoTints = new Map();
  for (const [repo, col] of reposTints()) graph.repoTints.set(repo, col);
  const tints = graph.repoTints;
  const P = paletteScene();
  const layers = activeLayers(graph.dernierOv);
  const showProjects = !layers || nodeVisibleUnderLayers({ type: 'repo' }, layers);
  const showTeams = !layers || nodeVisibleUnderLayers({ type: 'team' }, layers);
  const showOrg = !layers || nodeVisibleUnderLayers({ type: 'organization' }, layers);
  const b2 = d && d.b2 ? d.b2 : null;
  const b2Sig = b2 ? [
    showTeams ? 1 : 0, showOrg ? 1 : 0,
    b2.organization ? b2.organization.name : '',
    ...b2.quarters.map((q) => `${q.id}:${q.name}`),
    ...b2.satellites.map((s) => s.id),
  ].join(',') : '';
  const b2Places = b2 ? [b2.myCircleR, b2.rIn, b2.rOut, b2.orgR, ...b2.quarters.flatMap((q) => [q.aStart * 100, q.aEnd * 100]),
    ...b2.satellites.flatMap((s) => [s.x, s.z, s.r])].map((x) => x.toFixed(1)).join(',') : '';
  const style = d ? [P.version, DA.piste, DA.sol, d.etage, showProjects ? 1 : 0, sieve.decksSig, b2Sig, ...d.iles.map((island) => [island.repo, island.travail,
    tints.get(island.repo)].join(':'))].join('|') : '';
  const sig = d ? [style, b2Places, ...d.iles.map((island) => [island.x.toFixed(1), island.z.toFixed(1), island.R.toFixed(1),
    island.fade ?? 1].join(':')), d.regle.x.toFixed(1), d.regle.z.toFixed(1)].join('|') : '';
  if (graph.ilesSig === sig) return;
  graph.ilesSig = sig;
  // during a glide the same islands are moved and scaled, not rebuilt at each step
  if (d && d.gliding && graph.ilesStyle === style) { glideIslands(d); return; }
  graph.ilesStyle = style;
  for (const o of graph.iles || []) discardGround(o.grp);
  graph.iles = [];
  if (graph.b2OrgEl) { graph.b2OrgEl.remove(); graph.b2OrgEl = null; }
  graph.b2Badges = [];
  if (graph.regleG5) {
    discardGround(graph.regleG5.grp);
    for (const el of graph.regleG5.els) el.remove();
    graph.regleG5 = null;
  }
  if (!d) return;
  const basic = (o) => new V.THREE.MeshBasicMaterial({ transparent: true, depthWrite: false, ...o });
  const neutral = (o) => { o.raycast = () => {}; return o; };
  const k = P.clair ? 2.2 : 1;
  if (showProjects) for (const island of d.iles) {
    const col = tints.get(island.repo) || P.gris;
    const grp = new V.THREE.Group();
    // the island shape according to the 3D style (barrier I, forge J); else disc + edge (G)
    const shapes = makeIsland(V.THREE, island, col, islandTexture, P.additif);
    const ti = island.travail ? 0 : 1;
    const disk = shapes ? null : neutral(new V.THREE.Mesh(new V.THREE.CircleGeometry(island.R, 128),
      basic({ color: col, opacity: Math.min(1, DA.disqueIle[ti] * 1.5 * k), map: islandTexture('verre') })));
    const edge = shapes ? null : neutral(new V.THREE.Mesh(new V.THREE.RingGeometry(island.R - DA.bordIle[ti], island.R, 160),
      basic({ color: col, opacity: island.travail ? 0.95 : 0.5, side: V.THREE.DoubleSide })));
    if (edge) { edge.rotation.x = -Math.PI / 2; edge.position.set(island.x, 0.4, island.z); edge.renderOrder = -1; }
    if (disk) { disk.rotation.x = -Math.PI / 2; disk.position.set(island.x, 0.2, island.z); disk.renderOrder = -2; }
    // In Editorial, crown every repository platform with a brushed silver 3D metallic outer rim
    // while preserving the vivid tinted translucent disc and inner color edge.
    let metalRim = null;
    if (P.editorial) {
      metalRim = neutral(new V.THREE.Mesh(
        new V.THREE.TorusGeometry(island.R, island.travail ? 0.92 : 0.62, 14, 128),
        editorialSilverMat(V, { opacity: island.travail ? 0.96 : 0.72, depthWrite: true }),
      ));
      metalRim.rotation.x = -Math.PI / 2;
      metalRim.position.set(island.x, 0.55, island.z);
    }
    const plateLabel = island.repo === NO_REPOSITORY ? tp('core.no_repo') : island.repo;
    const deck = sieve.decks ? sieve.decks.get(island.repo) || 0 : island.travail;
    const { t, W, H, px } = plateTexture(plateLabel, col, deck);
    const kp = G5.plaque / px;
    const plate = neutral(new V.THREE.Sprite(new V.THREE.SpriteMaterial({ map: t, transparent: true,
      depthTest: false, depthWrite: false })));
    plate.center.set(0.5, 0);
    plate.scale.set(W * kp, H * kp, 1);
    plate.renderOrder = 10;
    const ground = new V.THREE.Group();
    if (shapes) for (const o of shapes) ground.add(neutral(o)); else ground.add(disk, edge);
    if (metalRim) ground.add(metalRim);
    grp.add(ground, plate);
    const opacities = [];
    grp.traverse((x) => { if (x.material) opacities.push([x.material, x.material.opacity]); });
    fadeIsland(opacities, island.fade);
    scene.add(grp);
    graph.iles.push({ il: island, grp, ground, built: island, opacities, plaque: plate, w: W * kp, h: H * kp });
  }
  if (b2) drawPerimeter(b2, showTeams, showOrg);
  // the ground marker (from user feedback: no more "target" effect of central rays: 4
  // discreet markers switchable live: micro-dots, spaced circles without rays, very wide
  // grid or none).
  const extent = b2 ? Math.max(60, b2.myCircleR) : Math.max(60, ...d.iles.map((island) => Math.hypot(island.x, island.z) + island.R));
  const floor = new V.THREE.Group(); scene.add(floor);
  const floorMode = DA.sol;
  const floorY = DA.solY || 0;
  if (floorMode === 'radar') {
    // a single discreet outer circle, to give the plane a seat without any "target" effect.
    const segC = [];
    for (const k of [1.28]) {
      const rC = extent * k;
      for (let i = 0; i < 96; i++) {
        const a = (i / 96) * Math.PI * 2, b = ((i + 1) / 96) * Math.PI * 2;
        segC.push(
          new V.THREE.Vector3(Math.cos(a) * rC, floorY, Math.sin(a) * rC),
          new V.THREE.Vector3(Math.cos(b) * rC, floorY, Math.sin(b) * rC),
        );
      }
    }
    const circles = neutral(new V.THREE.LineSegments(
      new V.THREE.BufferGeometry().setFromPoints(segC),
      new V.THREE.LineBasicMaterial({ color: P.gris, transparent: true, opacity: P.clair ? 0.18 : 0.095, depthWrite: false }),
    ));
    circles.renderOrder = -3;
    floor.add(circles);
  } else if (floorMode === 'points') {
    const step = Math.max(26, Math.round(extent / 5.2));
    const rMax = extent * 1.45;
    const cross = [];
    const arm = 1.4;
    for (let x = -rMax; x <= rMax; x += step) {
      for (let z = -rMax; z <= rMax; z += step) {
        if (Math.hypot(x, z) > rMax) continue;
        cross.push(
          new V.THREE.Vector3(x - arm, floorY, z), new V.THREE.Vector3(x + arm, floorY, z),
          new V.THREE.Vector3(x, floorY, z - arm), new V.THREE.Vector3(x, floorY, z + arm),
        );
      }
    }
    const gPts = neutral(new V.THREE.LineSegments(
      new V.THREE.BufferGeometry().setFromPoints(cross),
      new V.THREE.LineBasicMaterial({ color: P.gris, transparent: true, opacity: P.clair ? 0.28 : 0.16, depthWrite: false }),
    ));
    gPts.renderOrder = -3;
    floor.add(gPts);
  } else if (floorMode === 'orbites') {
    // Three large thin circles far apart, WITHOUT converging rays or small central circle:
    // zero target effect.
    for (const [k, op] of [[0.58, 0.09], [0.98, 0.11], [1.38, 0.07]]) {
      const rC = extent * k, ptsC = [];
      for (let i = 0; i <= 160; i++) {
        const a = (i / 160) * Math.PI * 2;
        ptsC.push(new V.THREE.Vector3(Math.cos(a) * rC, floorY, Math.sin(a) * rC));
      }
      const loop = neutral(new V.THREE.Line(
        new V.THREE.BufferGeometry().setFromPoints(ptsC),
        new V.THREE.LineBasicMaterial({ color: P.gris, transparent: true, opacity: P.clair ? op * 2 : op, depthWrite: false }),
      ));
      loop.renderOrder = -3;
      floor.add(loop);
    }
  } else if (floorMode === 'grille') {
    // Very airy square grid, uniform color without a pressed central cross.
    const grid = neutral(new V.THREE.GridHelper(extent * 3.1, 14, P.gris, P.gris));
    grid.material.transparent = true;
    grid.material.opacity = P.clair ? 0.18 : 0.075;
    grid.material.depthWrite = false;
    grid.renderOrder = -3;
    grid.position.y = floorY;
    floor.add(grid);
  }
  graph.iles.push({ il: null, grp: floor });
  // the ruler: a graduation standing on the left, 0 to 100% (the height of a column); drawn
  // around its foot, placed at each frame (`followIslands`)
  const R = d.regle, seg = [new V.THREE.Vector3(0, 0, 0), new V.THREE.Vector3(0, R.socle + R.hmax, 0)];
  for (const q of [0, 25, 50, 75, 100]) {
    const y = R.socle + R.hmax * q / 100;
    seg.push(new V.THREE.Vector3(-4, y, 0), new V.THREE.Vector3(q % 50 ? 4 : 8, y, 0));
  }
  const rule = neutral(new V.THREE.LineSegments(new V.THREE.BufferGeometry().setFromPoints(seg),
    new V.THREE.LineBasicMaterial({ color: P.gris, transparent: true, opacity: 0.9 })));
  const grpR = new V.THREE.Group(); grpR.add(rule); grpR.position.set(R.x, 0, R.z); scene.add(grpR);
  const els = [0, 50, 100].map((q) => {
    const el = h('span', { class: 'glabel g5-rule', text: `${q} %` });
    el.__y = R.socle + R.hmax * q / 100;
    graph.labelLayer.appendChild(el);
    return el;
  });
  const title = h('span', { class: 'glabel g5-rule titre' }, tr('net.ctx_l1'), h('br'), tr('net.ctx_l2'));
  title.__y = R.socle + R.hmax * 1.12;
  graph.labelLayer.appendChild(title);
  els.push(title);
  graph.regleG5 = { grp: grpR, els, x: R.x, z: R.z };
}

/**
 * The foot of the G5 ruler for this camera: left of the crown as seen from here, at mid
 * depth (the view turns, the ruler stays left); `dx`, `dz`: the screen right, on the ground.
 */
function ruleFooter(cam) {
  const right = new graph.V.THREE.Vector3().setFromMatrixColumn(cam.matrixWorld, 0); right.y = 0;
  if (right.lengthSq() < 1e-9) right.set(1, 0, 0);
  right.normalize();
  let m = 0;
  for (const island of (graph.g5 && graph.g5.iles) || []) m = Math.max(m, island.R - (island.x * right.x + island.z * right.z));
  const b2 = graph.g5 && graph.g5.b2;
  if (b2) {
    m = Math.max(m, b2.orgR + 24);
    // left of the name of a quarter that runs that way
    for (const q of b2.quarters) {
      if (Math.cos(q.aMid) * right.x + Math.sin(q.aMid) * right.z < -0.6) m = Math.max(m, b2.rOut + (b2.orgR + 150) / 530 * (q.name || '').length * 14);
    }
  }
  {
    // left of the guests too: at the edge of the islands, their label would run into it
    for (const n of graph.nodes.values()) if (n.invite && n.__g5) m = Math.max(m, 70 - (n.__g5.x * right.x + n.__g5.z * right.z));
  }
  return { x: -right.x * (m + 14), z: -right.z * (m + 14), dx: right.x, dz: right.z };
}

/**
 * At each frame: each plate on the edge of its island facing the camera (a sprite: always
 * facing, never in profile or upside down); returns the screen ellipses of islands and the
 * frames of plates and ruler, for labels.
 */
function followIslands(cam, hPx, wL) {
  const out = { ellipses: [], obstacles: [] };
  if (!graph.iles || !graph.iles.length) return out;
  const V = graph.V, p = new V.THREE.Vector3(), q = new V.THREE.Vector3();
  const screen = (v) => { v.project(cam); return { x: ((v.x + 1) / 2) * wL, y: ((1 - v.y) / 2) * hPx * 2, z: v.z }; };
  const right = new V.THREE.Vector3().setFromMatrixColumn(cam.matrixWorld, 0); right.y = 0; right.normalize();
  const screenTop = new V.THREE.Vector3().setFromMatrixColumn(cam.matrixWorld, 1).normalize();
  const before = cam.getWorldDirection(new V.THREE.Vector3()); before.y = 0;
  if (before.lengthSq() < 1e-6) before.set(0, 0, -1);
  before.normalize();
  for (const o of graph.iles) {
    if (!o.il || !o.grp.visible) continue;
    const { il: island } = o;
    // the plate, on the island edge closest to the camera
    let dx = cam.position.x - island.x, dz = cam.position.z - island.z;
    const dl = Math.hypot(dx, dz) || 1; dx /= dl; dz /= dl;
    o.plaque.position.set(island.x + dx * island.R, 0.5, island.z + dz * island.R);
    const c = screen(p.set(island.x, 0, island.z));
    if (c.z > 1) continue;   // behind the camera
    const a = screen(q.set(island.x + right.x * island.R, 0, island.z + right.z * island.R));
    const b = screen(q.set(island.x + before.x * island.R, 0, island.z + before.z * island.R));
    out.ellipses.push({ repo: island.repo, cx: c.x, cy: c.y, rx: Math.hypot(a.x - c.x, a.y - c.y), ry: Math.abs(b.y - c.y) });
    // the plate frame; far away, it grows to stay readable
    const pb = screen(p.copy(o.plaque.position));
    const ph = screen(q.copy(o.plaque.position).addScaledVector(screenTop, o.h));   // a sprite stands in the screen plane
    const h0 = Math.abs(pb.y - ph.y), k = h0 > 0 && h0 < PLATE_MIN_PX ? PLATE_MIN_PX / h0 : 1;
    o.plaque.scale.set(o.w * k, o.h * k, 1);
    const hp = h0 * k, wp = hp * o.w / o.h;
    out.obstacles.push({ g: pb.x - wp / 2, d: pb.x + wp / 2, h2: pb.y - hp, b: pb.y });
  }
  // Scale B2 team quarter badges so they stay readable from afar.
  for (const b of graph.b2Badges || []) {
    if (!b.sprite.visible) continue;
    const pb = screen(p.copy(b.sprite.position));
    const ph = screen(q.copy(b.sprite.position).addScaledVector(screenTop, b.h));
    const h0 = Math.abs(pb.y - ph.y), k = h0 > 0 && h0 < PLATE_MIN_PX ? PLATE_MIN_PX / h0 : 1;
    b.sprite.scale.set(b.w * k, b.h * k, 1);
    if (pb.z <= 1) {
      const hp = h0 * k, wp = hp * b.w / b.h;
      out.obstacles.push({ g: pb.x - wp * b.sprite.center.x, d: pb.x + wp * (1 - b.sprite.center.x), h2: pb.y - hp / 2, b: pb.y + hp / 2 });
    }
  }
  // Position B2 organization title at the back/top of the outer org dotted ring.
  const b2 = graph.g5 && graph.g5.b2;
  if (b2 && graph.b2OrgEl) {
    const topPos = p.set(before.x * b2.orgR, 2, before.z * b2.orgR);
    const c = screen(topPos);
    const el = graph.b2OrgEl;
    const w = el.offsetWidth || 120, hh = el.offsetHeight || 18;
    const z = currentZone(wL, hPx * 2);
    const x2 = Math.min(Math.max(c.x, w / 2 + 12), wL - w / 2 - 12);
    const y2 = Math.min(Math.max(c.y - 8, z.haut + hh + 6), hPx * 2 - z.bas - 6);
    el.classList.toggle('off', c.z > 1);
    el.style.transform = `translate(${Math.round(x2)}px, ${Math.round(y2)}px) translate(-50%, -100%)`;
    if (c.z <= 1) out.obstacles.push({ g: x2 - w / 2, d: x2 + w / 2, h2: y2 - hh, b: y2 });
  }
  const R = graph.regleG5;
  if (R) {
    const footer = ruleFooter(cam);
    R.x = footer.x; R.z = footer.z;
    R.grp.position.set(R.x, 0, R.z);
    R.grp.rotation.y = Math.atan2(-footer.dz, footer.dx);
    for (const el of R.els) {
      const c = screen(p.set(R.x, el.__y, R.z));
      const w = el.offsetWidth || 30, hh = el.offsetHeight || 14;
      const title = el.classList.contains('titre');
      const x = title ? c.x - w / 2 : c.x - w - 10, y = title ? c.y - hh - 4 : c.y - hh / 2;
      el.classList.toggle('off', c.z > 1);
      el.style.transform = `translate(${Math.round(x)}px, ${Math.round(y)}px)`;
      out.obstacles.push({ g: x, d: x + w, h2: y, b: y + hh });
    }
  }
  return out;
}

/**
 * The graph forces according to the rendering. Advanced, Simple, Islands: threads -150,
 * sessions -50, links of 40. Plain (starting from the mockup; a gravitational model, the
 * user as the sun): tree stems (parent <-> child, `network-pure.treeLink`) are strong springs
 * (`FORCES_PLAIN.tige`), with the lengths of `plainLink`; a link outside the tree keeps the
 * d3 spring (1 / the smallest degree). Strong repulsion acts between sisters, the
 * grandparent repels its grandchild (force `arbre`, `network-pure.treeStrength`); between all, a
 * share of repulsion by mass (`plainLoad`), at bounded range, with a gap of 20 between two
 * nodes (force `ecart`). Without pull to the repository center, the scene in volume; the
 * user at the center. Reapplied at each rendering change (d3 forces keep their computed
 * values: they are given again to recompute them).
 */
function adjustForces(G) {
  G.d3Force('charge').strength((n) => (rendered().epure ? plainLoad(n) : (n.fil ? -150 : -50)))
    .distanceMax(rendered().epure ? FORCES_PLAIN.portee : Infinity);
  G.d3Force('link').distance((l) => (rendered().epure
    ? (plainLink(l) + radiusOf(l.source) + radiusOf(l.target)) * LINKS * (agentThread(l) ? AGENT_THREAD : humanThread(l) ? HUMAN_THREAD : 1) : 40))
    .strength((l) => (rendered().epure && treeLink(graph.hier, l) ? FORCES_PLAIN.tige
      : 1 / Math.max(1, Math.min(l.source.__deg || 1, l.target.__deg || 1))));
}

/**
 * (the user felt some sessions were too close, repulsion was lacking, it had gone too far):
 * between all, 70% of the former repulsion (-300 for a thread, -150 for a session, × the
 * subtree mass), up to 300; stems at 0.7.
 * Later (weaker repulsion: shorter links, tighter sessions): 35% instead of 70%. Then (go
 * lower down): 15%, and sisters repel half as much (`network-pure.TREE`).
 */
const FORCES_PLAIN = { part: 0.15, portee: 300, tige: 0.7 };
function plainLoad(n) {
  return (n.fil ? -300 : -150) * FORCES_PLAIN.part * treeMass(graph.hier && graph.hier.get(n.id));
}

/**
 * (reduce by 1/5 the distance between thread and agents): a link between a thread and an
 * agent session is 4/5 of its length. Then: all links, the user's included, again × 4/5
 * (`LIENS`); a thread <-> session link is thus 0.64 of the original.
 * Then the user's link to their threads, also × 4/5 (`HUMAN_THREAD`). Then × 4/5 again
 * everywhere (`LIENS` 0.8 -> 0.64).
 */
const LINKS = 0.64;
const AGENT_THREAD = 0.8;
const HUMAN_THREAD = 0.8;
/** A line from a human (not a guest) to a thread: thin, in their colour (`threadLineKind`). */
function humanThread(l) {
  return threadLineKind(l.source, l.target) === 'human';
}
/** A line from a session or a guest to a thread (`threadLineKind`). */
function agentThread(l) {
  return threadLineKind(l.source, l.target) === 'agent';
}
/**
 * short lines, shortening as they move away from the user.
 */
function plainLink(l) {
  const p = (x) => { const h = graph.hier && graph.hier.get(typeof x === 'object' ? x.id : x); return h ? h.prof : 2; };
  const depth = Math.max(p(l.source), p(l.target));
  return depth <= 1 ? 60 : depth === 2 ? 40 : 28;
}

function initGraph() {
  const V = window.AgoraVendor3D;
  if (!V) { graph.ok = false; noWebglMessage(); return; }
  graph.V = V;
  graph.geo = {
    sph: new V.THREE.SphereGeometry(1, 22, 16),
    octa: new V.THREE.OctahedronGeometry(1),
    // The ring of a human: torus at the equator of the sphere, tilted with the group (one
    // torus serves all, scale follows the radius).
    ring: new V.THREE.TorusGeometry(1.55, 0.045, 8, 64),
    // the shaft of a session column, of height 1, top at origin (the y scale gives the
    // height); the ring of a thread the human writes in.
    colonne: new V.THREE.CylinderGeometry(G5.rayonColonne, G5.rayonColonne, 1, 6).translate(0, -0.5, 0),
    anneauFil: new V.THREE.TorusGeometry(1, 0.05, 6, 48),
    // the base of a column, a flat square (its texture draws the ring)
    socle: new V.THREE.PlaneGeometry(G5.rayonColonne * 2 * DA.socle, G5.rayonColonne * 2 * DA.socle).rotateX(-Math.PI / 2),
    // The orbit of a listening session (Aura rendering).
    orbite: new V.THREE.TorusGeometry(1, 0.018, 6, 96),
    // Hologram rendering: structure of a session, mesh of a human.
    ico: new V.THREE.IcosahedronGeometry(1, 1),
    wsph: new V.THREE.SphereGeometry(1, 14, 10),
    // Editorial PBR metallic geometries (smooth spheres, beveled rings, column armatures).
    sphMetal: new V.THREE.SphereGeometry(0.85, 32, 24),
    ringMetal: new V.THREE.TorusGeometry(1.48, 0.088, 16, 72),
    meridianMetal: new V.THREE.TorusGeometry(1.2, 0.04, 12, 64),
    colCollar: new V.THREE.TorusGeometry(G5.rayonColonne * 1.28, 0.24, 10, 32).rotateX(-Math.PI / 2),
    colCap: new V.THREE.TorusGeometry(G5.rayonColonne * 1.08, 0.2, 10, 32).rotateX(-Math.PI / 2),
  };
  graph.octaEdges = new V.THREE.EdgesGeometry(graph.geo.octa);
  graph.geo.colonneAretes = new V.THREE.EdgesGeometry(graph.geo.colonne);
  // Dashed edges (closed threads) read the distance traveled in a `lineDistance` attribute
  // that only the Line object can compute; the shared geometry does not have it. It is set
  // here, once for all diamonds, like LineSegments.computeLineDistances: cumulative from one
  // segment to the next, so that a dash does not intersect at each corner. Dash sizes follow
  // each one's scale in breathe.
  {
    const pos = graph.octaEdges.attributes.position;
    const dist = new Float32Array(pos.count);
    const a = new V.THREE.Vector3(), b = new V.THREE.Vector3();
    for (let i = 0; i < pos.count; i += 2) {
      a.fromBufferAttribute(pos, i);
      b.fromBufferAttribute(pos, i + 1);
      dist[i] = i === 0 ? 0 : dist[i - 1];
      dist[i + 1] = dist[i] + a.distanceTo(b);
    }
    graph.octaEdges.setAttribute('lineDistance',
      new V.THREE.BufferAttribute(dist, 1));
  }
  const host = $('#scene');
  graph.host = host; // for on-screen size (nodes, labels)
  // in G5, an orbit: the view turns around the human's axis without ever rolling or going
  // under the ground (polar bounds further down); the former control ball rolled the scene
  // at the slightest slanted gesture
  const G = V.ForceGraph3D({ controlType: rendered().g5 ? 'orbit' : 'trackball' })(host)
    .showNavInfo(false)
    .nodeLabel(() => '')   // homemade tooltip (the HTML of the role would not pass)
    .linkLabel(() => '')
    .backgroundColor(paletteScene().fond);
  // The background (ink or pearl, and its aurora) is set by the rendering (`setScene` ->
  // `backgroundTexture`), under the glow.
  const size = () => [host.clientWidth || 800, host.clientHeight || 500];
  const [w0, h0] = size();
  G.width(w0).height(h0);
  const compose = G.postProcessingComposer();
  // the composer draws off screen, without the smoothing of the canvas: a full line about one
  // pixel wide would break into dashes, and dashes mean a member who never wrote
  compose.renderTarget1.samples = compose.renderTarget2.samples = 4;
  // Strength, radius and threshold set again by the theme (`--scene-lueur`, cut on pearl) at
  // each `setScene`.
  graph.bloom = new V.UnrealBloomPass(new V.THREE.Vector2(w0, h0), 0.35, 0.4, 0.6);
  compose.addPass(graph.bloom);
  compose.addPass(new V.OutputPass());
  {
    adjustGleam(setScene(G, V));
  }
  G.nodeThreeObject(threeOf)
    .nodeThreeObjectExtend(false)
    .linkColor(linkColor)
    .linkWidth(linkWidth)
    .linkMaterial(linkMaterial)
    .linkOpacity(LINK_OP.vif)
    // performance: curved vaults are drawn statically by `updateGlows` (zero 60 FPS rebuild in
    // three-forcegraph).
    .linkVisibility((l) => !usesVaultArc(l))
    .linkCurvature(0)
    // no more library particles (they only go from source to target, one ball of about 1 s
    // per message); electrons are drawn by the scene, both ways (`networkActivity`).
    .onNodeHover(onNodeHover)
    .onLinkHover(onLinkHover)
    .onLinkClick(onLinkClick)
    // frame as soon as the simulation really stops (rather than at a fixed deadline, taken
    // before the cooldown ends): the opening framing then covered positions still moving,
    // and a node could drift out of frame afterwards. The safety net (below, 3200 ms) stays
    // in case the simulation never stops. A filing stops the simulation with
    // `cooldownTicks(0)`; on stop, the engine gets its unlimited step count back. The net
    // falls before the cooldown ends (3.2 s against 4 s): its framing is only provisional,
    // the stop redoes it on the spread graph (never a camera taken in hand).
    .onEngineStop(() => {
      G.cooldownTicks(Infinity);
      if (finishG5()) return;   // exact places first, framing at the next stop
      if (!graph.framed) frameView();
      else if (graph.cadrageProvisoire) frameView(false, 400);
      graph.cadrageProvisoire = false;
      releaseArrival(); verifyNew();
    });
  // Organization by thread: threads are the anchors: charge -150 against -50 for sessions,
  // short links (40) pulling each thread to the center of its participants; a radial force
  // attracts active threads to the center, leaves paused ones halfway and pushes off ones to
  // the edge. Sessions follow their links: a very connected session places itself between
  // its threads.
  // Repulsions are softened (threads -150, sessions -50; before -400/-60): the
  // thread/session gap goes from 6.7x to 3x, the scene tightens without piling up.
  adjustForces(G);
  G.cooldownTime(4000);
  // A d3 force is a function with `initialize`: no need for the d3 handle to set one.
  const organize = (alpha) => {
    for (const n of organize.nodes || []) {
      if (!Number.isFinite(n.x)) continue; // not placed yet: the force waits
      if (rendered().epure) {   // the mockup: centering x 0.03, y 0.075 (an ellipse)
        n.vx -= n.x * 0.03 * alpha;
        n.vy -= n.y * 0.075 * alpha;
        // 3D right from arrival, as Advanced was: the same recipe, centered in z as in x: a
        // volume
        n.vz -= n.z * 0.03 * alpha;
        // An isolated session (without a thread over the period) has no link to hold it:
        // repulsion threw it far away, its repository circle covered the scene and framing
        // stepped back accordingly. The one that has a repository where other sessions have
        // threads is brought back near it by the `depot` force (`__ancree`).
        if (!n.fil && !n.humain && !n.__deg && !n.__ancree) {
          n.vx -= n.x * 0.15 * alpha; n.vy -= n.y * 0.15 * alpha; n.vz -= n.z * 0.15 * alpha;
        }
        continue;
      }
      if (n.fil) {
        if (n.fx === undefined) { // placed by hand: the force no longer touches it
          const target = n.__rCible || 0;
          const d = Math.hypot(n.x, n.y, n.z) || 1;
          // bounded acceleration: without a cap, a node gone far resonates with the charge
          // and ejects further (seen in acceptance: framing then included a lost node, the
          // scene held in a spot).
          const err = Math.min(Math.abs(d - target), 30) * Math.sign(d - target) * 0.06 * alpha;
          n.vx -= (n.x / d) * err;
          n.vy -= (n.y / d) * err;
          n.vz -= (n.z / d) * err;
        }
      } else if (!n.__deg) {
        // Isolated (alive but mute, without a thread of the period): toward the center, more
        // firmly (at 0.06 it stayed at a distance from the active group, a large empty space
        // without visible link formed between them before the first reframing): enough to
        // keep it near the group, not enough to merge it in.
        n.vx -= n.x * 0.22 * alpha;
        n.vy -= n.y * 0.22 * alpha;
      }
      // General pull to the origin, very gentle: it bounds the graph as a whole (no node
      // goes far), differentiation by state remains carried by the thread radial force.
      n.vx -= n.x * 0.012 * alpha;
      n.vy -= n.y * 0.012 * alpha;
      // Flatten depth, gently: the panel is wider than tall, a thick ellipse reads better
      // there than a ball; the slow rotation keeps the relief visible.
      n.vz -= n.z * 0.10 * alpha;
    }
  };
  organize.initialize = (nodes) => { organize.nodes = nodes; };
  G.d3Force('organiser', organize);
  // ("Plain" rendering): two nodes do not overlap: a gap of 20 more than their radii, on
  // both sides (34 before). No effect in other renderings.
  const gap = () => {
    if (!rendered().epure) return;
    const ns = gap.nodes || [];
    for (let i = 0; i < ns.length; i++) {
      const a = ns[i]; if (!Number.isFinite(a.x)) continue;
      for (let j = i + 1; j < ns.length; j++) {
        const b = ns[j]; if (!Number.isFinite(b.x)) continue;
        let dx = b.x - a.x, dy = b.y - a.y, dz = b.z - a.z;
        const d = Math.hypot(dx, dy, dz) || 0.01;
        const mini = radiusOf(a) + radiusOf(b) + 40;
        if (d >= mini) continue;
        const k = ((mini - d) / d) * 0.25;
        dx *= k; dy *= k; dz *= k;
        a.vx -= dx; a.vy -= dy; a.vz -= dz; b.vx += dx; b.vy += dy; b.vz += dz;
      }
    }
  };
  gap.initialize = (nodes) => { gap.nodes = nodes; };
  G.d3Force('ecart', gap);
  // the tree: sisters spread as a fan, the grandparent pushes the branch outward
  // (`network-pure.treeStrength`). Plain only.
  const treePushed = treeStrength(() => graph.hier);
  const tree = (alpha) => { if (rendered().epure) treePushed(alpha); };
  tree.initialize = (nodes) => treePushed.initialize(nodes);
  G.d3Force('arbre', tree);
  // a light force brings the sessions of one repository toward their common center: enough
  // for the envelope to read, not enough to freeze the layout (thread links remain masters).
  const repo = (alpha) => {
    const gs = [...repoGroups(repo.nodes || []).values()];
    for (const g of gs) {
      if (rendered().epure) repoReminder(g, alpha);
      else {
        const dist = g.noeuds.map(n => Math.hypot(n.x - g.cx, n.y - g.cy, n.z - g.cz)).sort((x, y) => x - y);
        const median = dist[Math.floor(dist.length / 2)] || 1;
        for (const n of g.noeuds) {
          const d = Math.hypot(n.x - g.cx, n.y - g.cy, n.z - g.cz);
          const k = FORCE_REPO * alpha * (d > median * OFF_CENTER_REPO ? 3 : 1);
          n.vx += (g.cx - n.x) * k;
          n.vy += (g.cy - n.y) * k;
          n.vz += (g.cz - n.z) * k;
        }
      }
      g.env = repoEnvelope(g);
    }
    // Envelopes read separately: two overlapping repositories move apart (each group steps
    // back along the axis of centers). Unbounded, this push made 30 days and "since forever"
    // diverge (18 repositories, nodes at 10^8); it is capped (`network-pure.separateRepos`)
    // and cut beyond 8 repositories or from 7 days, where cohesion alone keeps repositories
    // readable.
    if (!separationOn(gs.length, windowCleanH)) return;
    // The displayed circle, pushed apart in the screen plane (circles face the camera: a gap
    // in depth does not separate them to the eye).
    const view = graph.G ? graph.G.camera().getWorldDirection(new graph.V.THREE.Vector3()) : null;
    // The push goes to linked sessions: an isolated one (`__ancree`) follows through its
    // pull; pushed alone, it left and the circle swelled.
    separateRepos(gs.map((g) => ({ ...g.env, noeuds: g.noeuds.filter((n) => !n.__ancree) })), alpha, view);
  };
  repo.initialize = (nodes) => { repo.nodes = nodes; };
  G.d3Force('depot', repo);
  // the liaison and the shared threads of its team come closer, gently: the team ring reads
  // without freezing the scene.
  const team = (alpha) => {
    for (const g of teamGroups(team.nodes || []).values()) {
      if (g.noeuds.length < 2) continue;
      for (const n of g.noeuds) {
        n.vx += (g.cx - n.x) * FORCE_TEAM * alpha;
        n.vy += (g.cy - n.y) * FORCE_TEAM * alpha;
        n.vz += (g.cz - n.z) * FORCE_TEAM * alpha;
      }
    }
  };
  team.initialize = (nodes) => { team.nodes = nodes; };
  G.d3Force('equipe', team);
  // what settles after an arrival goes at bounded speed: set last, this force applies after
  // the others, before friction.
  const arrival = () => {
    if (!graph.mobiles.size) return;
    for (const n of arrival.nodes || []) {
      if (!graph.mobiles.has(n.id)) continue;
      const k = arrivalBrake(n.vx || 0, n.vy || 0, n.vz || 0, ARRIVAL.vitesseMax);
      if (k < 1) { n.vx *= k; n.vy *= k; n.vz *= k; }
    }
  };
  arrival.initialize = (nodes) => { arrival.nodes = nodes; };
  G.d3Force('arrivee', arrival);
  // each node slides toward its layout place, by the clock (about half a second, whatever
  // the frame rate); `finishG5` places it exactly on stop.
  const g5 = () => {
    if (!rendered().g5) return;
    const t = performance.now(), dt = Math.min(250, Math.max(0, t - (g5.t || t)));
    g5.t = t;
    const k = 1 - Math.exp(-dt / 180);
    for (const n of g5.nodes || []) {
      const c = n.__g5;
      if (!c || !Number.isFinite(n.fx)) continue;
      n.fx += (c.x - n.fx) * k; n.fy += (c.y - n.fy) * k; n.fz += (c.z - n.fz) * k;
    }
  };
  g5.initialize = (nodes) => { g5.nodes = nodes; g5.t = performance.now(); };
  G.d3Force('g5', g5);
  // The camera never moves on its own: one framing at opening (as soon as forces are set),
  // then nothing automatic. The user has the Reframe button (below); Arrange, Rotation and
  // free 3D are removed.
  graph.userMoved = false;
  // `graph.dragging` must go back to false for sure: a missed gesture end left it true, the
  // scene no longer rebuilt (a new repository only appeared on reload). Library gesture end,
  // window pointerup/pointercancel/blur, or guard delay (renewed at each movement): the
  // first to come. The deferred rebuild is replayed right away, after the gesture completes.
  graph.glissement = createSwipe({
    garde: 10000,
    minuterie: { setTimeout: (f, ms) => setTimeout(f, ms), clearTimeout: (t) => clearTimeout(t) },
    surFin: () => {
      graph.dragging = false;
      setTimeout(replayDeferred, 0);
    },
  });
  const swipingEnd = () => setTimeout(() => graph.glissement.fin(), 0);
  window.addEventListener('pointerup', swipingEnd, true);
  window.addEventListener('pointercancel', swipingEnd, true);
  window.addEventListener('blur', swipingEnd);
  G.onNodeDrag(() => { graph.userMoved = true; graph.dragging = true; graph.glissement.debut(); });
  // The placed node stays where put: the library releases fixity at gesture end, it is set
  // again, until the next period change, the only moment the scene reorganizes on purpose.
  G.onNodeDragEnd((n) => {
    if (n && n.x !== undefined) { n.fx = n.x; n.fy = n.y; n.fz = n.z; }
    if (n) { graph.epingles.delete(n.id); graph.mobiles.delete(n.id); } // placed by hand, it stays so
    graph.glissement.fin();
  });
  // "Almost flat" view: frontal, slightly tilted (~16 degrees).
  // In G5: frontal, higher (28 degrees), long focal length: columns compare as on a model,
  // relief stays readable.
  if (rendered().g5) {
    G.camera().fov = G5_CAMERA.fov; G.camera().updateProjectionMatrix();
    const el = G5_CAMERA.elevation * Math.PI / 180;
    G.cameraPosition({ x: 0, y: Math.sin(el) * 1600, z: Math.cos(el) * 1600 }, { x: 0, y: 60, z: 0 }, 0);
  } else G.cameraPosition({ x: 0, y: 140, z: 480 }, { x: 0, y: 0, z: 0 }, 0);
  // places are computed; a node is not moved by hand.
  G.enableNodeDrag(!rendered().g5);
  graph.G = G;
  if (rendered().simple) G.renderer().setPixelRatio(1);

  const controls = G.controls();
  controls.autoRotate = false;
  // Clamped angles: one passes neither above the graph nor below: the view stays readable,
  // one does not get lost. G5: turn freely around, from nearly vertical to ground level,
  // never below.
  controls.minPolarAngle = rendered().g5 ? G5_CAMERA.polaireMin : 0.95;
  controls.maxPolarAngle = rendered().g5 ? G5_CAMERA.polaireMax : 2.19;
  if (rendered().g5) { controls.enableDamping = true; controls.dampingFactor = 0.12; }   // the orbit is damped
  graph.interacting = false;
  controls.addEventListener('start', () => {
    graph.interacting = true;
    graph.userMoved = true; // the user's camera takes precedence
  });
  controls.addEventListener('end', () => {
    graph.interacting = false;
    verifyNew(); // the user may have caught up the out-of-frame node
  });

  // The name layer, on hover only: an element per entity, placed on the panel above the
  // canvas, positioned each frame on the node projection. It does not capture the mouse:
  // hover and clicks go to the graph.
  graph.labels = new Map();
  graph.labelLayer = h('div', { class: 'glabels', 'aria-hidden': 'true' });
  $('#graph-wrap').insertBefore(graph.labelLayer, $('#graph-wrap').firstChild);

  // The buttons, small and sober, in the corner of the panel.
  const tools = h('div', { class: 'graph-tools' });
  const frameViewB = h('button', { class: 'gtool', type: 'button', text: tr('net.reframe'),
    title: reframeTitle() });
  graph.bCadrer = frameViewB;
  frameViewB.addEventListener('click', () => frameView(true));
  // the scene rendering, to compare live.
  const renderedSel = h('select', { class: 'gtool', title: tp('net.render_tip'),
    'aria-label': tp('net.render_aria') },
    OFFERED_RENDERS.map((k) => h('option', { value: k, text: tp('net.render_opt', { nom: RENDERS[k].nom }) })));
  renderedSel.value = nameRendered;
  renderedSel.addEventListener('change', () => applyRendered(renderedSel.value));
  // the graph alone: the full legend folds behind this button, a "?" icon (the heat ramp is
  // only in it); odea.css masks both below 900 px, where shapes read on hover.
  const bStyle = h('button', {
    class: 'gtool gtool-style',
    type: 'button',
    text: tp('net.style_btn'),
    title: tp('net.style_tip'),
    'aria-label': tp('net.style_aria'),
    'aria-pressed': 'false',
  });
  graph.styleEl = h('div', { class: 'gstyle-pop', hidden: true }, themeGroup());
  bStyle.addEventListener('click', (ev) => {
    ev.stopPropagation();
    const open = graph.styleEl.hidden;
    graph.styleEl.hidden = !open;
    bStyle.classList.toggle('on', open);
    bStyle.setAttribute('aria-pressed', open ? 'true' : 'false');
  });
  document.addEventListener('click', (ev) => {
    if (!graph.styleEl || graph.styleEl.hidden) return;
    if (graph.styleEl.contains(ev.target) || bStyle.contains(ev.target)) return;
    graph.styleEl.hidden = true;
    bStyle.classList.remove('on');
    bStyle.setAttribute('aria-pressed', 'false');
  });
  const captionB = h('button', { class: 'gtool gtool-caption', type: 'button', text: '?',
    title: tp('net.legend_tip'), 'aria-label': tp('net.legend_aria'),
    'aria-pressed': 'false' });
  captionB.addEventListener('click', () => {
    const open = graph.legendEl.classList.toggle('ouverte');
    captionB.classList.toggle('on', open);
    captionB.setAttribute('aria-pressed', open ? 'true' : 'false');
  });
  graph.filterBar = createFilterBar('graph-tools graph-filter');
  appendAll(tools, [OFFERED_RENDERS.length > 1 ? renderedSel : null, frameViewB, bStyle, captionB].filter(Boolean));
  $('#graph-wrap').appendChild(tools);
  $('#graph-wrap').appendChild(graph.filterBar.el);
  $('#graph-wrap').appendChild(graph.styleEl);

  // The legend: sober, short lines, opened by the "Legend" button. Two encodings say
  // everything: color = repository (the dots of present repositories, followed at each
  // refresh by updateCaption; a click opens the choice of its color: palette slots then
  // "other…", set by the interface route), shape = session state (the language of
  // peindreSession, above). Displayed thresholds follow window.thresholds.
  graph.legendAct = h('span');
  graph.legendPause = h('span');
  graph.legendDepots = h('span', { class: 'lg-repos' });
  graph.legendChoixEl = h('div', { class: 'lg-l lg-choice', role: 'group', hidden: true });
  graph.legendEl = h('div', { class: 'glegend', role: 'group', 'aria-label': tp('net.legend_group_aria') },
    h('div', { class: 'lg-l' },
      h('span', { text: tp('net.lg_repo') }), ' ', graph.legendDepots),
    graph.legendChoixEl,
    h('div', { class: 'lg-l' },
      h('span', { text: tp('net.lg_icon') })),
    h('div', { class: 'lg-l' },
      h('span', { text: tp('net.lg_work') })),
    h('div', { class: 'lg-l' },
      h('span', { class: 'lg s', text: '●' }),
      // the column says context, the island the repository
      h('span', { text: rendered().g5 ? tp('net.lg_col_ctx') : tp('net.lg_size_msgs') }), '  ',
      h('span', { class: 'lg h', text: '⊙' }), h('span', { text: tp('net.human_one') }), '  ',
      h('span', { class: 'lg inv', text: '⊙' }), h('span', { text: tp('net.lg_guest') }), '  ',
      h('span', { class: 'lg f', text: '◇' }), h('span', { text: tp('net.thread_one') }), '  ',
      h('span', { class: 'lg a', text: '◆' }), h('span', null, `${tp('net.th_active')} `, graph.legendAct), '  ',
      h('span', { class: 'lg p', text: '◆' }), h('span', null, `${tp('ss.paused')} `, graph.legendPause), '  ',
      h('span', { class: 'lg e', text: '◆' }), h('span', { text: tp('net.th_idle') })),
    h('div', { class: 'lg-l' },
      h('span', { text: tp('net.lg_waves') })),
    h('div', { class: 'lg-l' },
      h('span', { text: tp('net.lg_liveliness') })),
    h('div', { class: 'lg-l' },
      h('span', { text: tp('net.lg_dashed') })),
    rendered().g5 ? h('div', { class: 'lg-l' },
      h('span', { text: tp('net.lg_g5') })) : null,
    h('div', { class: 'lg-l' },
      h('span', { text: tp('net.lg_heat_cold') }),
      h('span', { class: 'lg-chaleur', 'aria-hidden': 'true' }),
      h('span', { text: tp('net.lg_heat_hot') })),
    // only when something is shared in the scene.
    graph.legendEquipe = h('div', { class: 'lg-l', hidden: true },
      h('span', { text: tp('net.lg_team') })));
  graph.legendEl = $('#graph-wrap').appendChild(graph.legendEl);
  updateCaption();

  // the scene follows theme, palette and 3D style live (`odea:theme`): the palette is
  // reread from tokens, texture, geometry and aura caches are emptied, the rendering redoes
  // background, glow, objects, islands and lines.
  addEventListener('odea:theme', () => {
    forgetPalette();
    cachedMetalCfg = null;
    graph.legendDepotsSig = null;
    if (graph.icones) { for (const t of graph.icones.values()) t.dispose(); graph.icones.clear(); }
    if (graph.anneauH) { for (const g of graph.anneauH.values()) g.dispose(); graph.anneauH.clear(); }
    delete graph.geoCol;
    if (graph.geo && graph.geo.socle && graph.V) {
      graph.geo.socle.dispose();
      graph.geo.socle = new graph.V.THREE.PlaneGeometry(G5.rayonColonne * 2 * DA.socle, G5.rayonColonne * 2 * DA.socle).rotateX(-Math.PI / 2);
    }
    if (graph.auras) { for (const o of graph.auras.values()) discardGlow(o); graph.auras.clear(); }
    if (graph.linkMats) { for (const m of graph.linkMats.values()) m.dispose(); graph.linkMats.clear(); }
    if (graph.depots && graph.G) {
      const sc = graph.G.scene();
      for (const v of graph.depots.values()) {
        sc.remove(v.grp);
        v.rings.forEach((r) => { if (r.geometry) r.geometry.dispose(); if (r.material) r.material.dispose(); });
        if (v.el) v.el.remove();
      }
      graph.depots.clear();
    }
    graph.ilesSig = null;
    if (graph.G) {
      graph.G.backgroundColor(paletteScene().fond)
        .linkVisibility((l) => !usesVaultArc(l))
        .linkCurvature(0);
    }
    applyRendered(nameRendered);
    updateCaption(graph.dernieresSessions || []);
  });
  window.addEventListener('beforeunload', () => disposeEditorialPbr(graph.G));

  // Size follows the ZONE, not the window. `window.resize` says nothing when the zone
  // changes alone: view hidden (display:none, size 0, measure skipped) then redisplayed
  // after a window resize; right column growing once its lists are rendered; scrollbar
  // appearing. The canvas then kept its previous size (or the 800 x 500 fallback of init):
  // wrong ratio, graph spread out of frame, fixed by a reload. A ResizeObserver on the host
  // rereads the size at each real change; hidden (0 x 0), it writes nothing and waits for
  // the zone to return.
  const adjust = () => {
    const w = host.clientWidth, hgt = host.clientHeight;
    if (!w || !hgt) return;                       // view hidden: wait for display
    if (w === graph.tailleHote?.w && hgt === graph.tailleHote?.h) return;
    const firstOne = !graph.tailleHote;
    graph.tailleHote = { w, h: hgt };
    G.width(w).height(hgt);
    if (firstOne && w === w0 && hgt === h0) return; // the init size: nothing to redo
    // the screen background follows the panel proportion
    clearTimeout(graph.fondT);
    graph.fondT = setTimeout(() => { if (graph.G) graph.G.scene().background = backgroundTexture(graph.V); }, 200);
    // The window changes size: reframe too (response to a gesture, not an automatism), fast
    // and only if the user has not taken over.
    clearTimeout(graph.fitT);
    graph.fitT = setTimeout(() => frameView(false, 150), 250);
  };
  new ResizeObserver(adjust).observe(host);
  window.addEventListener('resize', adjust);

  // Minimum sizes on screen. Bounds apply whatever the zoom: on little data the camera moves
  // closer, on a lot it steps back: a node stays visible (>= 5 px), even at the end of the
  // graph (seen in production: balls of a few pixels). The same loop follows the discreet
  // rotation of threads, the dash scale of closed threads and the distances of dashed lines
  // (Line rendering does not recompute them). Self-suspended loop outside the `/reseau` view
  // or hidden tab (0 Hz at rest), restarted by `resumeScene()`.
  graph.boucle = createSceneLoop({
    planifier: requestAnimationFrame,
    annuler: typeof cancelAnimationFrame === 'function' ? cancelAnimationFrame : null,
    horlogeMs: () => performance.now(),
    doitTourner: () => current === 'reseau' && !document.hidden && !!graph.G,
    pas(t, dt) {
    const cam = graph.G.camera();
    // the mist clears when the camera steps back: zooming out to see everything no longer
    // veils the scene.
    const fog = graph.G.scene().fog;
    if (fog && fog.base) fog.density = fogDensity(fog.base, cam.position.distanceTo(graph.G.controls().target));
    const tanH = Math.tan((cam.fov * Math.PI / 180) / 2);
    const host = graph.host;
    const hPx = (host ? host.clientHeight : 800) / 2;
    const wL = host ? host.clientWidth : 1200;
    const camDir = cam.getWorldDirection(new graph.V.THREE.Vector3());
    const pv = new graph.V.THREE.Vector3();
    const hover = graph.hoverNode ? graph.hoverNode.id : null;
    // labels are first all projected (one pass), then reframed and untangled together: a
    // single label does not know whether it overlaps another before all are placed.
    const pending = [];
    applySieve(t);

    if (!graph.waves) graph.waves = createWaves(graph.V.THREE, graph.G.scene());
    graph.waves.begin();
    for (const v of graph.aviz.values()) {
      pv.set(v.n.x, v.n.y, v.n.z);
      const dN = Math.max(1, pv.distanceTo(cam.position));
      const pxByUnite = hPx / (dN * tanH);
      const kS = Math.max(1, 5 / (v.base * pxByUnite));       // node >= 5 px
      v.sph.scale.setScalar(v.base * kS);
      v.halo.scale.setScalar(v.base * kS * HALO_K);
      extrasScale(v, v.base * kS);
      const headPx = v.base * kS * pxByUnite;   // the head, in px on screen
      dressBands(v, v.base * kS, headPx);   // the bands carry the names, or their color from afar
      const R = rendered();
      v.travaille = sessionSceneWorks(v.n, Date.now());
      v.jobDeFond = backgroundJob(v.n.sess) !== null;
      R.peindreSession(v, sessionSceneState(v.n), t);
      setColumn(v);   // the shaft follows the head
      if (R.anime && !REDUCED) R.anime(v, 'agent', t, dt);
      melt(v, t);
      if (R.g5) setWaves(v, t);
      // names always visible (role and repository, readable); on a long period, the main
      // ones only.
      labelSet(v.n.id, pv, cam, camDir, headPx * LABEL_K, hPx, wL, viewTag(v.n.id, hover), dN, pending);
    }

    graph.waves.end(t);

    // Humans: same minimum scale, ring included; their label "name · human" is permanent
    // (not only on hover): they are few, and it is the answer to "I do not see myself".
    for (const v of graph.hviz.values()) {
      pv.set(v.n.x, v.n.y, v.n.z);
      const dN = Math.max(1, pv.distanceTo(cam.position));
      const pxByUnite = hPx / (dN * tanH);
      const kS = Math.max(1, 5 / (v.base * pxByUnite));
      v.sph.scale.setScalar(v.base * kS);
      v.ring.scale.setScalar(v.base * kS);
      v.halo.scale.setScalar(v.base * kS * HALO_K);
      extrasScale(v, v.base * kS);
      rendered().peindreHumain(v, t);
      // an online teammate wears a soft gold halo (gold = humans)
      if (v.n.teammate && v.halo) {
        const ho = presenceHaloOpacity(v.n.presence, t);
        if (ho > 0 && !v.dim) {
          v.halo.visible = true;
          if (v.halo.material) { v.halo.material.opacity = ho; v.halo.material.color.set(colorsHuman(v.n).de); }
        }
      }
      if (rendered().anime && !REDUCED) rendered().anime(v, 'humain', t, dt);
      melt(v, t);
      // a human's label is never erased: highest priority, like the hovered node; on
      // overlap, the other label gives way.
      labelSet(v.n.id, pv, cam, camDir, v.base * kS * pxByUnite, hPx, wL, true, dN, pending, true);
    }

    // Threads: same scale logic, discreet rotation on themselves (cut in reduced motion);
    // the dashes of a closed thread replay at the diamond scale (distance traveled lives in
    // object space, world scale does not enter).
    for (const v of graph.tviz.values()) {
      pv.set(v.n.x, v.n.y, v.n.z);
      const dN = Math.max(1, pv.distanceTo(cam.position));
      const pxByUnite = hPx / (dN * tanH);
      const kS = Math.max(1, 5 / (v.base * pxByUnite));
      v.faces.scale.setScalar(v.base * kS);
      v.edges.scale.setScalar(v.base * kS);
      extrasScale(v, v.base * kS);
      if (!REDUCED && !rendered().simple && !rendered().epure) v.edges.rotation.y += dt * 0.00022;
      if (rendered().anime && !REDUCED) rendered().anime(v, 'fil', t, dt);
      melt(v, t);
      if (v.clos && v.edges.material.dashSize !== undefined) {
        const s = v.base * kS;
        if (v.tirets === undefined || Math.abs(s - v.tirets) / v.tirets > 0.02) {
          v.tirets = s;
          v.edges.material.dashSize = 2.4 / s;
          v.edges.material.gapSize = 1.6 / s;
        }
      }
      labelSet(v.n.id, pv, cam, camDir, v.base * kS * pxByUnite, hPx, wL, viewTag(v.n.id, hover), dN, pending);
    }

    // once all visible labels are projected, reframe them within the visible frame and erase
    // overlapping ones (the closest to camera wins; the hovered label stays visible).
    updateEnvelopes(cam, camDir, hPx, wL);
    updateGlows();
    if (rendered().g5) resolveTagsG5(pending, wL, hPx * 2, hover, followIslands(cam, hPx, wL));
    else resolveTags(pending, wL, hPx * 2, hover);
    if (graph.ilots) { updateTitlesIslets(); setTitlesIslets(cam, hPx, wL); }   // islands

    // Advanced mode: hot lines beat gently (materials shared by tier: all lines of one heat
    // beat together).
    if (rendered().anime && !REDUCED && graph.linkMats) {
      const k = 0.75 + 0.45 * (0.5 + 0.5 * Math.sin(t / 650));
      for (const m of graph.linkMats.values()) {
        if (m.userData.chaud) m.opacity = Math.min(1, m.userData.base * k);
      }
    }

    // A new line fades in (eight tiers, cached materials).
    for (const l of graph.links.values()) {
      if (l.__fondu === undefined) continue;
      if (l.__ne === undefined) l.__ne = t;
      const f = Math.min(1, Math.round(((t - l.__ne) / FADE_MS) * 8) / 8);
      if (f === l.__fondu) continue;
      l.__fondu = f >= 1 ? undefined : f;
      if (l.__lineObj) l.__lineObj.material = linkMaterial(l);
    }

    // Dashed lines: their Line geometry lives in world coordinates, the library does not
    // recompute the dash distance there.
    for (const l of graph.links.values()) {
      if (l.membre && l.__lineObj && l.__lineObj.computeLineDistances) {
        l.__lineObj.computeLineDistances();
      }
    }

    if (rendered().epure) clearBeams(); else updateBeams(t);
    drawElectrons(cam, hPx, tanH);
    },
  });
  graph.boucle.reveiller();

  // The tooltip follows the pointer, within the graph frame.
  const wrap = $('#graph-wrap');
  const tip = $('#gtip');
  wrap.addEventListener('pointermove', (ev) => {
    if (tip.hidden) return;
    placeTip(ev.clientX, ev.clientY);
  });
  // With a finger, the pointer "leaves" at each lift: the tooltip shown by the tap would
  // stay invisible. Only the mouse removes it.
  wrap.addEventListener('pointerleave', (ev) => { if (ev.pointerType === 'mouse') hideTip(); });

  // click, double click and double tap, homemade on pointer events (mouse, finger, stylus).
  // Measured: the native `dblclick` only targeted the wire structure of a ball (its halo,
  // which the library hovers, was not there: tooltip visible, double click without effect),
  // never fell on the label (click-transparent layer) and does not exist with a finger; the
  // library click is lost at the slightest mouse tremor (one pixel = a drag). Here: a short,
  // still gesture is a tap; the target is chosen on screen (`screenTarget`: the ball under the
  // pointer, its label, else the closest within a margin), and two taps on the same target
  // within 500 ms (the system default delay) make a double. Capture phase: camera controls
  // deprive us of no event.
  const tape = { bas: null, derniere: null, actifs: new Set() };
  // Pressed pointers, forgotten on lift wherever it happens (a mouse released outside the
  // frame leaves no phantom second finger).
  const forget = (ev) => tape.actifs.delete(ev.pointerId);
  window.addEventListener('pointerup', forget, true);
  window.addEventListener('pointercancel', forget, true);
  host.addEventListener('pointerdown', (ev) => {
    tape.actifs.add(ev.pointerId);
    if (tape.actifs.size > 1) { tape.bas = null; return; }   // pinching is not tapping
    if (ev.pointerType === 'mouse' && ev.button !== 0) { tape.bas = null; return; }
    tape.bas = { x: ev.clientX, y: ev.clientY, t: ev.timeStamp, id: ev.pointerId };
  }, true);
  const release = (ev) => {
    const b = tape.bas;
    if (!b || b.id !== ev.pointerId || ev.type === 'pointercancel') { tape.bas = null; return; }
    tape.bas = null;
    const tol = ev.pointerType === 'mouse' ? 6 : 14;
    const moves = Math.hypot(ev.clientX - b.x, ev.clientY - b.y);
    if (moves > tol || ev.timeStamp - b.t > 700) return;   // a drag, not a tap
    onTape(screenTarget(ev.clientX, ev.clientY, ev.pointerType !== 'mouse'), ev);
  };
  host.addEventListener('pointerup', release, true);
  host.addEventListener('pointercancel', release, true);
  // Durations are read from event timestamps (their arrival), not processing time: a slow
  // scene frame does not turn a double click into two clicks.
  const onTape = (n, ev) => {
    const now = ev.timeStamp;
    const d = tape.derniere;
    const double = !!(n && d && d.id === n.id && now - d.t < 500 &&
                      Math.hypot(ev.clientX - d.x, ev.clientY - d.y) < 40);
    tape.derniere = double ? null : { id: n ? n.id : null, t: now, x: ev.clientX, y: ev.clientY };
    activateNode(n, double, ev);
  };
}

// -- plasma beams ------------------------------------
//
// The user wanted links to be less "links" and more "flow": a shimmering, moving, sober
// plasma beam. Around the line (the soft core, drawn by the library), 1 to 3 thin filaments
// wind in a helix, with offset phase, and undulate slowly; the envelope vanishes at both
// ends (the beam is born from the session and tightens on the thread). Thread heat sets
// everything: number of filaments (1 cold, 2 warm, 3 hot), amplitude, number of turns, speed
// and intensity; cold, only a nearly still thread remains. Electrons travel along the axis,
// within the beam. Cost: a 28-point Line per filament, recomputed on CPU at each frame (~60
// lines x 3 x 28 vertices, negligible); no geometry redone. Simple mode: the same filaments,
// frozen (t = 0).
const BEAM = { points: 28, ampMin: 0.35, ampMax: 3.2, toursMin: 1.2, toursMax: 3.2,
  vitMin: 0.00025, vitMax: 0.0016 };

function updateBeams(t) {
  const V = graph.V, scene = graph.G.scene(), P = paletteScene();
  if (!graph.faisceaux) graph.faisceaux = new Map();
  const seenOnes = new Set();
  const frozen = rendered().simple || REDUCED;
  const tt = frozen ? 0 : t;
  const A = new V.THREE.Vector3(), B = new V.THREE.Vector3(), d = new V.THREE.Vector3();
  const u = new V.THREE.Vector3(), w = new V.THREE.Vector3(), top = new V.THREE.Vector3(0, 1, 0);
  for (const [key, l] of graph.links) {
    const s0 = l.source, s1 = l.target;
    if (l.membre || !s0 || !s1 || !Number.isFinite(s0.x) || !Number.isFinite(s1.x)) continue;
    seenOnes.add(key);
    const T = linkTemp(l);
    const count = T < 0.2 ? 1 : T < 0.55 ? 2 : 3;
    let f = graph.faisceaux.get(key);
    if (!f || f.version !== P.version || f.lignes.length !== count) {
      if (f) for (const ln of f.lignes) { scene.remove(ln); ln.geometry.dispose(); ln.material.dispose(); }
      const col = new V.THREE.Color(colorTemp(Math.min(1, T + 0.12))).lerp(new V.THREE.Color(P.vif), P.additif ? 0.12 : 0);
      f = { version: P.version, lignes: [], T };
      for (let j = 0; j < count; j++) {
        const geo = new V.THREE.BufferGeometry();
        geo.setAttribute('position', new V.THREE.BufferAttribute(new Float32Array(BEAM.points * 3), 3));
        const ln = new V.THREE.Line(geo, new V.THREE.LineBasicMaterial({ color: col, transparent: true,
          depthWrite: false, blending: mix(V) }));
        ln.frustumCulled = false; ln.raycast = () => {}; ln.renderOrder = 1;
        scene.add(ln);
        f.lignes.push(ln);
      }
      graph.faisceaux.set(key, f);
    } else if (f.T !== T) {
      // heat changes without changing the number of filaments (replay, or a cooling thread):
      // the color follows.
      f.T = T;
      const col = new V.THREE.Color(colorTemp(Math.min(1, T + 0.12))).lerp(new V.THREE.Color(P.vif), P.additif ? 0.12 : 0);
      for (const ln of f.lignes) ln.material.color.copy(col);
    }
    A.set(s0.x, s0.y, s0.z); B.set(s1.x, s1.y, s1.z);
    d.subVectors(B, A);
    const len = d.length() || 1;
    d.divideScalar(len);
    u.crossVectors(d, Math.abs(d.y) > 0.9 ? w.set(1, 0, 0) : top).normalize();
    w.crossVectors(d, u).normalize();
    const amp = (BEAM.ampMin + (BEAM.ampMax - BEAM.ampMin) * T) * Math.min(1, len / 60);
    const turns = BEAM.toursMin + (BEAM.toursMax - BEAM.toursMin) * T;
    const vit = BEAM.vitMin + (BEAM.vitMax - BEAM.vitMin) * T;
    const linked = !l.__absent && (!graph.hlNode || (graph.hlLinks && graph.hlLinks.has(l)));
    const breathes = frozen ? 1 : 0.8 + 0.2 * Math.sin(tt / 900 + key.length);
    const op = (P.additif ? 0.16 + 0.62 * T : 0.22 + 0.6 * T) * breathes * linkShown(l) * (linked ? 1 : 0.08);
    f.lignes.forEach((ln, j) => {
      const pos = ln.geometry.attributes.position;
      const phase = (j * Math.PI * 2) / f.lignes.length;
      const wavy = 1 + 0.28 * Math.sin(tt / 1300 + j * 1.7 + key.length);
      for (let i = 0; i < BEAM.points; i++) {
        const p = i / (BEAM.points - 1);
        const env = Math.pow(Math.sin(Math.PI * p), 0.8) * amp * wavy;
        const a = phase + Math.PI * 2 * turns * p - tt * vit;
        const cx = Math.cos(a) * env, cy = Math.sin(a) * env;
        pos.setXYZ(i, A.x + d.x * len * p + u.x * cx + w.x * cy,
          A.y + d.y * len * p + u.y * cx + w.y * cy,
          A.z + d.z * len * p + u.z * cx + w.z * cy);
      }
      pos.needsUpdate = true;
      ln.material.opacity = op * (j ? 0.75 : 1);
      ln.visible = op > 0.005;
    });
  }
  for (const [key, f] of graph.faisceaux) {
    if (seenOnes.has(key)) continue;
    for (const ln of f.lignes) { scene.remove(ln); ln.geometry.dispose(); ln.material.dispose(); }
    graph.faisceaux.delete(key);
  }
}

/**
 * The beams disappear ("Plain" rendering): the library line stays alone, thin and straight.
 */
function clearBeams() {
  if (!graph.faisceaux || !graph.faisceaux.size) return;
  const scene = graph.G.scene();
  for (const f of graph.faisceaux.values()) {
    for (const ln of f.lignes) { scene.remove(ln); ln.geometry.dispose(); ln.material.dispose(); }
  }
  graph.faisceaux.clear();
}

/**
 * The label of a human: "emma · humain". No code nor repository: they have none; the name
 * is enough, the type says the rest. The machine lives in the tooltip (handle name@machine).
 */
export function humLabel(x) {
  return x ? x.name.charAt(0).toUpperCase() + x.name.slice(1) : '';
}

/**
 * the label of a guest, "Jean" then "INVITÉ" in amber (redone only if the name changes).
 */
const SHORT_STATE = { ecoute: 'en écoute', actif: 'actif', vu: 'vu récemment', muet: 'muet' };

function guestTag(el, x) {
  const name = x.display_name || humLabel(x);
  // their presence ("listening", "silent for 40 min") reads there.
  const near = x.active ? presenceLine({ presence: x.presence }) : null;
  const sig = `${name}|${x.active ? 1 : 0}|${near ? near.etat : ''}`;
  if (!el || el.dataset.inv === sig) return;
  el.dataset.inv = sig;
  // closed access, pale (they spoke in the period).
  el.classList.toggle('clos', !x.active);
  el.replaceChildren(...[document.createTextNode(name),
    h('span', { class: 'gl-inv', text: x.active ? tr('net.guest') : tr('net.guest_closed') }),
    near ? h('span', { class: `gl-pres ${near.etat}`, text: tr('net.guest_' + near.etat) || SHORT_STATE[near.etat] || '' }) : null].filter(Boolean));
  el.title = near ? `${name} — ${near.texte}` : '';
}

/**
 * The subject of a thread, cut at 40 characters, then its number of messages over the
 * period, on hover only.
 */
function labelThread(t) {
  return t.subject.length > 34 ? t.subject.slice(0, 33) + '…' : t.subject;
}

/**
 * the label of a thread, and before its subject, if it has a coming wake-up, the clock and
 * its time ("13:01", or "16/11" another day), before the subject, so the ellipsis never cuts
 * it. No mark in 3D: a thread whose label is hidden (overlap) does not show it. Rebuilt only
 * when the time or subject changes.
 */
function threadTag(el, t) {
  const pr = armedWakeup(t);
  const whenAt = pr ? dateOrTime(pr.at) : '';
  const subject = labelThread(t);
  const sig = `${whenAt}|${subject}`;
  if (el.dataset.sig === sig) return;
  el.dataset.sig = sig;
  el.textContent = subject;
  if (whenAt) {
    el.prepend(h('span', { class: 'gl-wakeup', title: wakeupTip(pr) },
      clockIcon(), whenAt));
  }
}

/**
 * Recenters the legend: the real thresholds of window.thresholds, and the dots of
 * repositories present in the period.
 */
function updateCaption(sessions, ov = graph.dernierOv) {
  if (!graph.legendAct) return;
  if (sessions) graph.dernieresSessions = sessions;
  const thr = graph.thr || {};
  const fmt = (m) => (m != null && m >= 60 && m % 60 === 0)
    ? `≤ ${m / 60} h` : `≤ ${m != null ? m : '?'} min`;
  // the age at which recency alone passes each liveliness threshold.
  const act = thr.thread_active_min != null ? thr.thread_active_min : 10;
  const idle = thr.thread_idle_min != null ? thr.thread_idle_min : 60;
  graph.legendAct.textContent = fmt(Math.round(tierAge(LIVELINESS.actif, act, idle)));
  graph.legendPause.textContent = fmt(Math.round(tierAge(LIVELINESS.pause, act, idle)));
  updateCaptionRepos(sessions || []);
  if (graph.legendEquipe) graph.legendEquipe.hidden = !hasActiveSharing(ov);
}

/**
 * The "color = repository" dots: one per present repository, in its scene color. A click
 * opens (or closes) the choice of its color, under the line (before, a click moved to the
 * next palette slot).
 */
function updateCaptionRepos(sessions) {
  if (!graph.legendDepots) return;
  const byRepo = new Map();
  for (const s of sessions) {
    if (!s.repo || byRepo.has(s.repo)) continue;
    byRepo.set(s.repo, { slot: s.color_slot, hex: freeColor(s.color_hex) });
  }
  const repos = [...byRepo.keys()].sort();
  if (graph.legendChoix && !byRepo.has(graph.legendChoix)) graph.legendChoix = null;
  const sig = [graph.legendChoix || '',
    ...repos.map((r) => `${r}:${byRepo.get(r).slot}:${byRepo.get(r).hex}`)].join('|');
  if (sig === graph.legendDepotsSig) return;
  graph.legendDepotsSig = sig;
  const toggle = (repo) => {
    graph.legendChoix = graph.legendChoix === repo ? null : repo;
    updateCaptionRepos(graph.dernieresSessions || []);
  };
  appendAll(clear(graph.legendDepots), repos.map((repo) => {
    const { slot, hex } = byRepo.get(repo);
    const b = h('button', { class: 'lg-repo', type: 'button', title: tp('net.repo_color_tip', { repo }),
      'aria-expanded': graph.legendChoix === repo ? 'true' : 'false' },
      h('span', { class: 'lg-dot', 'aria-hidden': 'true', style: `background:${repoColor(slot, hex)}` }),
      repo);
    b.addEventListener('click', () => toggle(repo));
    return b;
  }));
  const el = graph.legendChoixEl;
  el.hidden = !graph.legendChoix;
  clear(el);
  if (graph.legendChoix) {
    el.setAttribute('aria-label', tp('net.repo_color_aria', { repo: graph.legendChoix }));
    appendAll(el, colorChoice(graph.legendChoix, byRepo.get(graph.legendChoix), toggle));
  }
}

/**
 * The choice of a repository color: palette slots, then "other…", which opens the native
 * color picker. A slot sets `slot` (and erases the free color: back to the palette),
 * "other…" sets `color`: the interface route; the view rereads through the action signal
 * and repaints everything. The choice closes once set.
 */
function colorChoice(repo, { slot, hex }, toggle) {
  const n = SLOT_COLORS.length;
  const putDown = async (body, b) => {
    try {
      await api('PUT', '/api/v3/ui/network/color', { repo, ...body });
      toggle(repo);
    } catch (e) {
      if (e.status === 401) return;   // the code screen is already there
      const title = b.title;
      b.classList.add('err');
      b.title = (e.body && e.body.why) || e.message || tp('net.color_err');
      setTimeout(() => { b.classList.remove('err'); b.title = title; }, 1600);
    }
  };
  const slots = SLOT_COLORS.map((_, i) => {
    const b = h('button', { class: 'lg-slot', type: 'button', title: tp('net.swatch_tip', { n: i + 1 }),
      'aria-pressed': !hex && Number.isInteger(slot) && ((slot % n) + n) % n === i ? 'true' : 'false',
      style: `background:${repoSlot(i)}` });
    b.addEventListener('click', () => putDown({ slot: i }, b));
    return b;
  });
  // The native picker: an invisible field, opened by "other…"; it starts from the current
  // color of the repository (its free color, or that of its slot).
  const entry = h('input', { class: 'lg-other-in', type: 'color', tabindex: '-1', 'aria-hidden': 'true',
    value: hex || repoBase({ slot }) || SLOT_COLORS[0] });
  const other = h('button', { class: 'lg-other', type: 'button', 'aria-pressed': hex ? 'true' : 'false',
    title: hex ? tp('net.custom_color_tip', { hex }) : tp('net.color_other_tip') },
    h('span', { class: `lg-other-dot${hex ? '' : ' arc'}`, 'aria-hidden': 'true',
      style: hex ? `background:${repoColor(slot, hex)}` : null }),
    tp('net.color_other'));
  other.addEventListener('click', () => {
    try { entry.showPicker(); } catch (e) { entry.click(); }
  });
  entry.addEventListener('change', () => {
    const c = freeColor(entry.value);
    if (c && c !== hex) putDown({ color: c }, other);
  });
  return [h('span', { class: 'lg-choice-name', text: `${repo} :` }), ...slots, other, entry];
}

/**
 * Projects a label of the .glabels layer onto the screen, at the raw position (fixed pixel
 * size, just above the node); none is permanent, hidden behind the camera. `pv` is
 * destructive: it contains the projected position on output. The final placement (within
 * frame, without overlap) is then done by `resolveTags`, once all visible labels of
 * the frame are gathered in `pend` (overlapping or overflowing the frame is only seen once
 * all labels are placed, not one by one). `hum`: a human's label, never hidden.
 */
/**
 * on a long period, a node label only shows permanently if it is among the main ones
 * (`graph.permanentes`); others on hover, theirs or a neighbor's. 3 h and 24 h: all, as
 * before.
 */
function viewTag(id, hover) {
  return !graph.permanentes || graph.permanentes.has(id) || id === hover
    || !!(graph.nbrs && graph.nbrs.has(id));
}

function labelSet(key, pv, cam, camDir, pxRadius, hPx, wL, seen, dCam, pending, hum) {
  const el = graph.labels.get(key);
  if (!el) return;
  const front = pv.clone().sub(cam.position).dot(camDir) > 0;
  if (!front || !seen || !passes(key)) { el.classList.add('off'); return; }
  pv.project(cam);
  const x = ((pv.x + 1) / 2) * wL;
  const y = ((1 - pv.y) / 2) * (hPx * 2) - pxRadius - 6;
  el.classList.remove('off');
  // an armed wake-up keeps its clock and time ahead of idle labels when labels are
  // de-overlapped (`resolveTags`, `resolveTagsG5`).
  const nd = hum ? null : graph.nodes.get(key);
  const armed = !!(nd && nd.fil && armedWakeup(nd.fil));
  if (pending) pending.push({ el, key, x, y, dCam: dCam || 1, hum: !!hum, armed, nx: x, ny: y + pxRadius + 6, r: pxRadius });
  else el.style.transform = `translate(${Math.round(x)}px, ${Math.round(y)}px) translate(-50%, -100%)`;
}

/**
 * reframes each visible label within the graph frame (it must no longer overflow: before,
 * `overflow: hidden` on `.glabels` truncated it at the edge rather than bringing it in),
 * then erases those still overlapping once reframed. The closest to camera wins the overlap
 * (the one the eye follows turning the view); the label of the hovered or selected node, and
 * that of a human, stay visible, overlap or not: highest priority (a human's label must
 * never be erased, the other gives way). Hiding rather than moving: moving would slide the
 * label far from its node, as unreadable as the overlap it corrects.
 */
function resolveTags(pending, wL, hTotal, hover) {
  const margin = 4;
  for (const p of pending) {
    // the card opens before being measured: open it is much taller, and reframing as well as
    // overlap count its real size.
    if (p.el.classList.contains('carte')) p.el.classList.toggle('hovered', p.key === hover);
    // A session title can be long (the subject of the current thread sometimes appears
    // there): without a bound, it would exceed the frame on one side whatever the reframing.
    // `max-width` truncates it (ellipsis) before measuring, so the following reframing uses
    // a width that can really fit in the frame.
    const capW = Math.max(40, wL - margin * 2 - 14);
    if (p.el.style.maxWidth !== capW + 'px') p.el.style.maxWidth = capW + 'px';
    const w = p.el.offsetWidth || 60;
    const h = p.el.offsetHeight || 16;
    p.w = w; p.h = h;
    p.el.__w = w; p.el.__h = h;   // framing counts labels at their size
    // Reframing: anchoring is bottom-center (translate(-50%, -100%)), so the visible top is
    // y - h and the bottom y.
    const halfW = w / 2;
    if (halfW * 2 + margin * 2 > wL) p.x = wL / 2;    // does not fit even truncated: in the center
    else p.x = Math.min(Math.max(p.x, halfW + margin), wL - halfW - margin);
    p.y = Math.min(Math.max(p.y, h + margin), hTotal - margin);
  }
  // A human's label and that of the hovered node go first, whatever the distance to camera;
  // among the rest, the closest (smallest dCam) goes first and wins overlaps met after it.
  const order = pending.slice().sort((a, b) => {
    const ga = a.hum || a.key === hover, gb = b.hum || b.key === hover;
    if (ga !== gb) return ga ? -1 : 1;
    // an armed wake-up keeps its clock and time, whatever its distance to camera.
    if (!!a.armed !== !!b.armed) return a.armed ? -1 : 1;
    return a.dCam - b.dCam;
  });
  const placed = [];
  const overlaps = (bx) => placed.some(q => !(bx.d < q.g || bx.g > q.d || bx.b < q.h2 || bx.h2 > q.b));
  for (const p of order) {
    let box = { g: p.x - p.w / 2, d: p.x + p.w / 2, h2: p.y - p.h, b: p.y };
    // a card (never hidden) overlapping another shifts above or below its node, at most two
    // heights.
    if (p.el.classList.contains('carte') && overlaps(box)) {
      for (const dy of [p.h + 6, -(p.h + 6), 2 * (p.h + 6), -2 * (p.h + 6)]) {
        const y = Math.min(Math.max(p.y + dy, p.h + margin), hTotal - margin);
        const attempt = { g: box.g, d: box.d, h2: y - p.h, b: y };
        if (!overlaps(attempt)) { p.y = y; box = attempt; break; }
      }
    }
    const keyStroke = overlaps(box);
    const guard = p.hum || p.key === hover;    // never hidden
    p.el.style.opacity = (keyStroke && !guard) ? '0' : '';
    if (!keyStroke || guard) placed.push(box);
    p.el.style.transform = `translate(${Math.round(p.x)}px, ${Math.round(p.y)}px) translate(-50%, -100%)`;
  }
}

/**
 * the labels of the G5 layout, by priority: the human and the hovered node (never hidden),
 * working sessions (always shown), active threads, other threads, sessions at rest. Each
 * tries a few places around its node (above, right, left, below…) and takes the first free
 * one: neither on an already placed label, nor on a plate or the ruler, nor in the panel
 * bars, and, for a session, never on another repository's island. A resting session without
 * place keeps its percentage alone (`seul`); with no place at all, it fades (as before).
 */
function resolveTagsG5(pending, wL, hTotal, hover, islands) {
  const margin = 4;
  const zone = currentZone(wL, hTotal);
  const capW = Math.max(40, wL - margin * 2 - 14);
  const rank = (p) => labelRankG5({ guard: p.garde, working: p.travaille, active: p.actif,
    armed: p.armed, thread: p.fil });
  for (const p of pending) {
    if (p.el.classList.contains('carte')) p.el.classList.toggle('hovered', p.key === hover);
    if (p.el.style.maxWidth !== capW + 'px') p.el.style.maxWidth = capW + 'px';
    const w = p.el.offsetWidth || 60, hh = p.el.offsetHeight || 16;
    if (p.el.classList.contains('alone')) p.el.__wSeul = w;
    else { p.el.__wPlein = w; p.el.__hPlein = hh; }
    p.h = p.el.__hPlein || hh;
    p.w = p.el.__wPlein || w;
    p.wSeul = p.el.__wSeul || 44;
    p.el.__w = p.w; p.el.__h = p.h;   // for framing
    const n = graph.nodes.get(p.key);
    p.sess = !!(n && n.sess); p.fil = !!(n && n.fil);
    p.repo = p.sess ? repoG5(n) : null;
    p.garde = p.hum || p.key === hover;
    p.travaille = p.sess && !p.el.classList.contains('repos');
    p.actif = p.fil && p.el.classList.contains('fil-actif');
  }
  const order = pending.slice().sort((a, b) => rank(a) - rank(b) || a.dCam - b.dCam);
  const placed = islands.obstacles.slice();
  // the heads of working sessions: nothing is written on them
  for (const p of pending) if (p.sess && p.travaille) placed.push({ g: p.nx - p.r, d: p.nx + p.r, h2: p.ny - p.r, b: p.ny + p.r, tete: p.key });
  const keyStroke = (bx, self) => placed.some((q) => q.tete !== self && !(bx.d < q.g || bx.g > q.d || bx.b < q.h2 || bx.h2 > q.b));
  const within = (bx) => bx.g >= margin && bx.d <= wL - margin && bx.h2 >= zone.haut + margin && bx.b <= hTotal - zone.bas - margin;
  const box = (x, y, w, hh) => ({ g: x - w / 2, d: x + w / 2, h2: y - hh, b: y });
  const positioned = (p, w) => {
    const { nx, ny, r } = p, hh = p.h, e = r + 6;
    const above = box(nx, ny - e, w, hh), right = box(nx + e + w / 2, ny + hh / 2, w, hh),
      left = box(nx - e - w / 2, ny + hh / 2, w, hh), below = box(nx, ny + e + hh, w, hh);
    if (p.fil) return [right, left, above];
    return [above, right, left, below, box(nx + e + w / 2, ny - r / 2, w, hh), box(nx - e - w / 2, ny - r / 2, w, hh),
      box(nx, ny - e - hh - 2, w, hh)];
  };
  for (const p of order) {
    const free = (bx, island) => within(bx) && !keyStroke(bx, p.key) && !(island && p.sess && withSomeoneElse(bx, islands.ellipses, p.repo));
    let bx = null, alone = false;
    if (p.garde) {
      bx = positioned(p, p.w).find((q) => free(q, false)) || box(p.x, p.y, p.w, p.h);
      // within the frame, whatever happens
      const dx = Math.max(margin - bx.g, 0) - Math.max(bx.d - (wL - margin), 0);
      const dy = Math.max(p.h + margin - bx.b, 0) - Math.max(bx.b - (hTotal - margin), 0);
      bx = { g: bx.g + dx, d: bx.d + dx, h2: bx.h2 + dy, b: bx.b + dy };
    } else {
      const cands = positioned(p, p.w);
      bx = cands.find((q) => free(q, true)) || null;
      if (!bx && p.travaille) bx = cands.find((q) => free(q, false)) || cands[0];
      if (!bx && p.sess && p.el.dataset.pct) {
        bx = positioned(p, p.wSeul).slice(0, 4).find((q) => free(q, false)) || null;
        alone = !!bx;
      }
    }
    if (p.el.classList.contains('alone') !== alone) p.el.classList.toggle('alone', alone);
    if (!bx) { p.el.style.opacity = '0'; continue; }
    p.el.style.opacity = '';
    placed.push(bx);
    p.el.style.transform = `translate(${Math.round((bx.g + bx.d) / 2)}px, ${Math.round(bx.b)}px) translate(-50%, -100%)`;
  }
}

/**
 * the label of a session carries its state (dot) and, if it measures its context, its
 * percentage: what reads without hover, hence also with a finger. A working session has a
 * card (mockup M1): name and token curve of the hour, machine and model, hour total and
 * context gauge, edge in the color of its account. Rebuilt only if what it shows changes.
 */
function sessionTag(el, s) {
  const state = showsHibernatedBadge(s) || s.state === 'hibernated' ? 'hibernated' : sessionState(s);
  const m = s.metrics;
  const cm = liveContextMetrics(s), pct = cm && cm.percent != null ? cm.percent : null;   // none when hibernated
  const em = measureState(cm);   // failure said, cumulative total never a %
  const age = measureAge(cm);       // the label dates its figure
  const act = s.session_id != null ? activitySession(s.session_id) : null;
  const working = !!act && knownState(act.activity) === 'working';
  // a single card shape, at work as at rest; at rest it is greyed (`repos`), the state dot
  // says the rest.
  const sinceJob = working ? null : backgroundJob(s);
  const job = sinceJob === null ? null : sinceJob ? duration(Math.max(0, (Date.now() - Date.parse(sinceJob)) / 1000)) : '';
  // Resolved Odea tier label ("Avancé" / "Advanced"), with exact model + effort on hover;
  // falls back to "Opus 5.5 · high" (model-pure.js) when no level is resolved.
  const pm = modelPill(s.model || (m && m.model), s.effort, s);
  const model = pm ? pm.texte : '';
  const machineName = machineOf(s.agent_handle);
  const account = accountOf(s.agent_type, s.model || (m && m.model));
  readCurves();
  const serieH = graph.courbes ? graph.courbes.get(s.session_id) : null;
  const emptyTime = !serieH || !serieH.some((v) => v > 0);
  // Nothing produced over the last hour: the last known activity (24 h).
  let seriesEntry = serieH, tokens = working || !emptyTime ? tokensPerHourText(act) : '';
  let curveTitle = tp('net.curve_1h');
  if (!working && emptyTime) {
    readCurvesDay();
    const j = graph.courbesJour;
    const sj = j && j.series.get(s.session_id);
    const last = sj ? lastActivity(sj, j.debutMs, DAY_CURVE.pas, Date.now()) : null;
    if (last) {
      seriesEntry = sj;
      curveTitle = tp('net.curve_24h');
      tokens = tp('net.tokens_last_act', { total: kTokens(last.total), d: duration(last.ageMin * 60) });
    } else if (j) tokens = tp('net.no_act_24h');
  } else if (!working && !emptyTime) {
    tokens = tokensPerHourText(act);
  }
  const sig = `${state}|${doSessionName(s)}|${pct}|${em}|${age}|${working}|${tokens}|${model}|${pm ? pm.titre : ''}|${machineName}|${seriesEntry ? seriesEntry.join(',') : ''}|${job}|${detailSig(s)}`;
  if (el.dataset.sig === sig) return;
  el.dataset.sig = sig;
  const tier = pct == null ? '' : pct >= GAUGE_THRESHOLD.haut ? ' haut'
    : pct >= GAUGE_THRESHOLD.moyen ? ' moyen' : '';
  el.classList.add('carte');
  el.classList.toggle('repos', !working);
  // context at the top of the column, in the label
  if (pct != null) el.dataset.pct = String(pct); else delete el.dataset.pct;
  el.style.setProperty('--compte', paletteScene().comptes[account] || paletteScene().comptes.autre);
  appendAll(clear(el), [
    h('span', { class: 'gl-l1' },
      h('span', { class: `gl-st ${state}`, 'aria-hidden': 'true' }),
      h('span', { class: 'gl-name', text: doSessionName(s) }),
      pct != null ? h('span', { class: 'gl-pct', text: `${pct} %`, title: tp('net.ctx_used_tip') }) : null,
      tokensCurve(seriesEntry, curveTitle),
      job !== null ? h('span', { class: 'gl-job', text: job ? `⋯ ${job}` : '⋯',
        title: `${tp('act.thread_bg_job_agents', { agents: doSessionName(s) })} — ${tp('net.bg_job_tip')}` }) : null),
    h('span', { class: 'gl-l2', title: pm ? pm.titre : null, text: [machineName, model].filter(Boolean).join(' · ') }),
    h('span', { class: 'gl-l3' },
      h('span', { class: 'gl-tk', text: tokens === '—' ? '' : tokens }),
      pct != null ? h('span', { class: 'gl-gauge' + (cm && cm.stale ? ' perimee' : tier),
        title: age ? `${tp('ss.ctx_pct', { p: pct })} · ${age}` : tp('ss.ctx_pct', { p: pct }) },
        h('i', { style: `width:${Math.max(3, Math.min(100, pct))}%` }))
        // then the user's decision: a cumulative total does not compare and its total
        // answers nothing: "not measurable".
        : em === 'echec' || em === 'cumul'
          ? h('span', { class: `gl-jg ${em}`, title: contextText(cm),
            text: em === 'cumul' ? tp('ss.ctx_unmeasurable') : contextText(cm) }) : null,
      pct != null && age ? h('span', { class: 'gl-age', text: `${pct} % · ${age}` }) : null),
    // what the tooltip said, visible on opening only.
    h('span', { class: 'gl-more' }, detailsSession(s))]);
}

/** Drawn threads currently linked to session `s` in the active scene. */
function sessionDrawnThreads(s) {
  return drawnSessionThreadCount(s, graph.sceneThreads, replayCut() !== null);
}

/** Threads currently linked to human `x` in the active scene. */
function humanDrawnThreads(x) {
  return drawnHumanThreadCount(x, graph.sceneThreads, replayCut() !== null);
}

/** What `detailsSession` reads, for the card signature. */
function detailSig(s) {
  return [formatAgentAddress(s, { shortModel: false }) || sessionAddress(s), textPresence(s), agoView(s), s.waiting, s.warning,
    (s.liaisons || []).join(','), s.handed_off ? relayedText(s) : '', s.messages, s.recent,
    sessionDrawnThreads(s), s.state, periodLabel(), recentMin()].join('~');
}

/**
 * The curve of tokens produced over the last hour, in 5 min slices: real data, where an
 * animation used to beat. Nothing while the session produced nothing.
 */
function tokensCurve(seriesEntry, title = tp('net.curve_1h')) {
  const L = 64, H = 16;
  const t = curvePath(seriesEntry, L, H);
  if (!t) return null;
  const el = h('span', { class: 'gl-curve', title: title });
  el.innerHTML = `<svg width="${L}" height="${H}" viewBox="0 0 ${L} ${H}" aria-hidden="true">`
    + `<path d="${t.aire}" class="aire"/><path d="${t.ligne}" class="ligne"/>`
    + `<circle cx="${t.fin[0]}" cy="${t.fin[1]}" r="2" class="fin"/></svg>`;
  return el;
}

/**
 * The card curves: GET /api/v3/activity/history over the last hour, reread at most once a
 * minute (the measure is per minute), only when a card is on screen; cards redraw on
 * arrival. Never filtered: a displayed card shows its own session's consumption.
 */
function readCurves() {
  const c = graph.courbesLecture || (graph.courbesLecture = { lu: 0, enVol: false });
  if (c.enVol || Date.now() - c.lu < 60000) return;
  c.enVol = true;
  api('GET', unfilteredPath(`/api/v3/activity/history?since=${TOKENS_CURVE.minutes}&step=${TOKENS_CURVE.pas}`))
    .then((hist) => {
      graph.courbes = tokenSeries(hist);
      c.lu = Date.now();
      dispatchEvent(new Event('odea:activite'));
    }, () => { c.lu = Date.now(); })
    .finally(() => { c.enVol = false; });
}

/**
 * the 24 h by 30 min, for the card of a session that produced nothing over the last hour;
 * reread at most every 5 min.
 */
function readCurvesDay() {
  const c = graph.courbesJourLecture || (graph.courbesJourLecture = { lu: 0, enVol: false });
  if (c.enVol || Date.now() - c.lu < 300000) return;
  c.enVol = true;
  api('GET', unfilteredPath(`/api/v3/activity/history?since=${DAY_CURVE.minutes}&step=${DAY_CURVE.pas}`))
    .then((hist) => {
      graph.courbesJour = { series: tokenSeries(hist, DAY_CURVE.minutes / DAY_CURVE.pas),
        debutMs: Date.parse(hist.start) };
      c.lu = Date.now();
      dispatchEvent(new Event('odea:activite'));
    }, () => { c.lu = Date.now(); })
    .finally(() => { c.enVol = false; });
}

/**
 * the reread activity (every 20 s, activity.js) updates the cards without waiting for the
 * next view read.
 */
addEventListener('odea:activite', () => {
  if (graph.updating) return;
  // who works comes to the front on its island, the plate counts
  if (graph.G && rendered().g5 && current === 'reseau') setG5();
  if (!graph.labels || !graph.sessionsEtiquetees) return;
  for (const s of graph.sessionsEtiquetees) {
    const el = graph.labels.get(sessKey(s));
    if (el) sessionTag(el, s);
  }
});

/**
 * The key of a session node: the handle keeps the visual identity (agent color), the session
 * code distinguishes the ball; fallback without code: the number, always present. A handoff
 * chain keeps the code of its first session (`chain`): the successor takes over the node,
 * its place and lines, without a node "popping".
 */
function sessKey(s) { return `s:${s.agent_handle}#${s.chain || s.code || s.session_id}`; }

/**
 * The key of a human node: the handle alone: a human has neither session nor code, and the
 * handle name@machine is unambiguous.
 */
/**
 * The key of a human or guest. That of a guest changes with the state of their access: the
 * three node is built once, in its colors; a revocation must redo it (pale) without
 * reloading the page.
 */
function humKey(x) {
  const inv = x && x.invite ? (graph.invites || []).find((i) => i.handle === x.handle) : null;
  return `h:${x.handle}${inv && !inv.active ? '|clos' : ''}`;
}

// The Work / Personal mode each overview read was filtered under: the scene resets its
// layout when a read of another mode arrives, not when the selector moves (a replay of the
// previous read in between must not consume the change).
const overviewModes = new WeakMap();

/** Notes the mode `ov` was read under (network.js, at each overview read). */
export function noteOverviewMode(ov, mode) {
  if (ov && typeof ov === 'object') overviewModes.set(ov, mode);
}

export function updateGraph(rawOv) {
  // The WebGL verdict is only set once; the bundle may still be on its way (loaded at the
  // first opening of the tab). During loading, the scene waits: the panels stay, complete.
  if (graph.ok === null) {
    if (!webglOk() || bundle3d === 'echec') graph.ok = false;
    else if (bundle3d !== 'pret') {
      whenBundle3d(() => {
        if (graph.ok === null) graph.ok = !!window.AgoraVendor3D;
        if (!graph.ok) { noWebglMessage(); return; }
        if (current === 'reseau' && dataClean) renderNetwork();
      });
      return;
    } else graph.ok = true;
  }
  if (!graph.ok) { noWebglMessage(); return; }
  if (!graph.G) { initGraph(); if (!graph.G) return; }

  // Did the period or the Work / Personal context filter change since the last rendering?
  // On a filter switch, filtered-out islands must vanish at once (no fading ghost)
  // and the crown must tighten and reframe around what remains.
  const ctxMode = overviewModes.has(rawOv) ? overviewModes.get(rawOv) : graph.contextMode;
  const periodChanged = graph.periodH !== undefined && graph.periodH !== windowCleanH;
  const contextChanged = graph.contextMode !== undefined && graph.contextMode !== ctxMode;
  graph.periodH = windowCleanH;
  if (!graph.dragging) graph.contextMode = ctxMode;
  const shownLayers = JSON.stringify(activeLayers(rawOv));
  if (graph.shownLayers !== undefined && graph.shownLayers !== shownLayers) graph.layersChanged = true;
  graph.shownLayers = shownLayers;
  const resetLayout = periodChanged || contextChanged;
  const applyReset = resetLayout && !graph.dragging;
  if (applyReset) {
    for (const n of graph.nodes.values()) {
      delete n.fx; delete n.fy; delete n.fz;
    }
    graph.epingles.clear(); graph.mobiles.clear();
  }

  // The read for deferred drag replays (the Work / Personal filter applies on the server).
  graph.rawOv = rawOv;
  const ov = rawOv;
  // on 7 days and more, the scene draws the reduced period: a "N ended" ball per repository,
  // limited threads; 3 h and 24 h, the period as is (`network-pure.shrinkWindow`).
  const w = sceneWindow(ov.window);
  const layers = activeLayers(ov);
  const sessions = ((w && w.sessions) || []).filter((s) => !layers || nodeVisibleUnderLayers({ sess: s }, layers));
  const threadList = ((w && w.threads) || []).filter((t) => !layers || nodeVisibleUnderLayers({ fil: t }, layers));
  graph.sceneThreads = threadList;
  const humans = (w && w.humans) || [];
  // the user's humans, to name the 1:1 thread.
  graph.humains = humans;
  // code gateway guests: nodes at the level of humans (same shape, same place), amber;
  // outside `graph.humains` (neither the user at the center, nor "the human writes here").
  const guests = ((w && w.guests) || []).map((x) => ({ ...x, invite: true }));
  graph.invites = guests;

  // Teammates and standalone cross-team peers from active sharing.
  const b2Model = layers ? collectB2SharingModel(ov, sessions, threadList) : null;
  graph.b2Model = b2Model;
  const teammates = [];
  const teammateTeamsByHandle = new Map();
  const teammateThreadsByHandle = new Map();
  const teammateHasMachineByHandle = new Map();
  const teammatePeerNameByHandle = new Map();
  const teammatePresenceByHandle = new Map();
  const teammateLastMessageByHandle = new Map();
  // Threads each human joined or wrote in, by user id: links a teammate to their shared threads
  // even when they run no agent of their own.
  const humanThreadsByUser = humanThreadIdsByUser(threadList);
  if (b2Model && layers) {
    const humanByName = new Map();
    const firstToken = (raw) => String(raw || '').trim().toLowerCase().split(/[\s@]+/)[0] || '';
    for (const h of humans) {
      if (h.is_me) continue;
      if (h.handle) humanByName.set(String(h.handle).toLowerCase(), h);
      if (h.name) humanByName.set(String(h.name).toLowerCase(), h);
      if (h.display_name) humanByName.set(String(h.display_name).toLowerCase(), h);
      const tok = firstToken(h.name || h.handle);
      if (tok && !humanByName.has(tok)) humanByName.set(tok, h);
    }
    const teamRefById = new Map();
    for (const team of ov.teams || []) {
      if (team) teamRefById.set(team.id, { id: team.id, name: team.name, organization: team.organization_name });
    }
    for (const peer of b2Model.peers) {
      if (!layers.teams && !peer.standalone) continue;
      const existing = humanByName.get(String(peer.handle || '').toLowerCase())
        || humanByName.get(String(peer.name || '').toLowerCase())
        || humanByName.get(firstToken(peer.name));
      const teamRefs = peer.teamIds.map((id) => teamRefById.get(id)).filter(Boolean);
      const peerThreadIds = peer.userId != null && humanThreadsByUser.has(peer.userId)
        ? [...humanThreadsByUser.get(peer.userId)] : [];
      if (existing) {
        teammatePresenceByHandle.set(existing.handle, peer.presence || null);
        teammateLastMessageByHandle.set(existing.handle, {
          at: peer.lastMessageAt || null,
          sinceS: peer.lastMessageSinceS ?? null,
        });
        if (peerThreadIds.length) teammateThreadsByHandle.set(existing.handle, new Set(peerThreadIds));
        existing.teamThreadIds = [...new Set([...(existing.teamThreadIds || []), ...peerThreadIds])];
        teammateTeamsByHandle.set(existing.handle, teamRefs);
        teammateHasMachineByHandle.set(existing.handle, peer.hasMachine);
        teammatePeerNameByHandle.set(existing.handle, peer.name);
        continue;
      }
      teammates.push({
        handle: peer.handle,
        name: peer.name,
        display_name: peer.name,
        has_machine: peer.hasMachine,
        teammate: true,
        standalone: peer.standalone,
        teams: teamRefs,
        presence: peer.presence || null,
        last_message_at: peer.lastMessageAt || null,
        last_message_since_s: peer.lastMessageSinceS ?? null,
        user_id: peer.userId,
        teamThreadIds: peerThreadIds,
        messages: 0,
        threads: [],
      });
    }
  }
  const telling = [...humans, ...guests, ...teammates];

  // The common size scale: nmax = the largest volume of the period, sessions and threads
  // together: the same scale whatever the period. The human no longer counts (over 7 days
  // they set the scale and crushed everything), nor does an aggregated ball; their size is
  // capped there. State thresholds follow.
  graph.thr = (w && w.thresholds) || {};
  for (const t of threadList) { t.__temp = temperature(t, w); t.__viv = threadLiveliness(t, w); }
  graph.nmax = sizeScale({ sessions, threads: threadList });
  graph.longue = longPeriod(w);
  // on a long period, permanent labels for humans, what lives and the 25 largest; others on
  // hover.
  graph.permanentes = rendered().epure ? new Set([
    ...sessions.map((x) => sessKey(x)),
    ...telling.map((x) => humKey(x)),
    // every drawn thread (open) carries its name, not only those speaking now.
    ...threadList.map((t) => 't:' + t.id),
  ]) : graph.longue ? permanentTags([
    ...sessions.map((s) => ({ id: sessKey(s), vivant: s.state !== 'ended', poids: s.messages || 0 })),
    ...threadList.map((t) => ({ id: 't:' + t.id, vivant: (t.recent || 0) > 0 || !!armedWakeup(t),
      poids: t.messages || 0 })),
    ...telling.map((x) => ({ id: humKey(x), humain: true })),
  ]) : null;
  updateCaption(sessions, ov);

  // Labels follow (one per entity, for hover): departed ones go. The text is realigned at
  // each refresh.
  if (graph.labelLayer) {
    const seenOnes = new Set();
    const ensure = (key, text, thread) => {
      seenOnes.add(key);
      let el = graph.labels.get(key);
      if (!el) {
        // the transition softens hiding/showing on overlap (resolveTags, without
        // touching odea.css); the ellipsis cuts a title too long for the frame (max-width
        // set each frame by resolveTags according to real width).
        el = h('span', { class: `glabel ${thread} entree`,   // fade in (odea.css)
          style: 'transition: opacity .12s; overflow: hidden; text-overflow: ellipsis' });
        graph.labelLayer.appendChild(el);
        graph.labels.set(key, el);
      }
      if (text !== null && el.textContent !== text) el.textContent = text;
    };
    // the label of a session carries its state (dot) and, if it measures context, its
    // percentage: what reads without hover, hence also with a finger. Rebuilt only if one of
    // the three changes.
    for (const s of sessions) {
      const key = sessKey(s);
      ensure(key, null, 'agent');
      const el = graph.labels.get(key);
      if (s.session_id != null) el.dataset.s = String(s.session_id);
      sessionTag(el, s);
    }
    graph.sessionsEtiquetees = sessions;
    for (const x of humans) {
      const peerName = teammatePeerNameByHandle.get(x.handle);
      if (peerName) ensure(humKey(x), peerName, 'humain teammate');
      else ensure(humKey(x), humLabel(x), 'humain');
    }
    // "Jean · INVITÉ", amber (odea.css, `.glabel.humain.invite`)
    for (const x of guests) {
      ensure(humKey(x), null, 'humain invite');
      guestTag(graph.labels.get(humKey(x)), x);
    }
    for (const x of teammates) {
      const k = humKey(x);
      ensure(k, null, 'humain teammate');
      const el = graph.labels.get(k);
      const presLine = humanPresenceLine(x.presence);
      const subText = presLine ? presLine.texte : '';
      const tagSig = `${x.display_name || x.name}|${subText}`;
      if (el && el.dataset.tmSig !== tagSig) {
        el.dataset.tmSig = tagSig;
        appendAll(clear(el), [
          h('span', { class: 'gl-tm-name', text: x.display_name || x.name }),
          subText ? h('span', { class: 'gl-tm-sub', text: subText }) : null,
        ]);
      }
    }
    for (const t of threadList) {
      ensure('t:' + t.id, null, 'fil');
      threadTag(graph.labels.get('t:' + t.id), t);
    }
    for (const [key, el] of graph.labels) {
      if (!seenOnes.has(key)) { el.remove(); graph.labels.delete(key); }
    }
    graph.updating = true;
    try { markGraph(); } finally { graph.updating = false; }
  }

  // Nodes keep their object (hence place); only fields move. One ball per session of the
  // period: color by agent (server slot), size by its messages.
  const cut = replayCut();
  const isReplay = cut !== null;
  const openSharedCodes = new Set();
  if (b2Model) {
    for (const t of threadList) {
      if (t.state !== 'open') continue;
      const sh = t.sharing || t.partage;
      const teamId = t.team_id ?? (sh && sh.team && sh.team.id) ?? null;
      if (!sh && teamId == null) continue;
      for (const p of drawnThreadSessions(t, isReplay)) if (p && p.code) openSharedCodes.add(p.code);
      for (const code of t.members || []) if (code) openSharedCodes.add(code);
    }
  }
  const nodes = [], links = [], sig = [];
  const nodeOfCode = new Map();   // code -> ball (thread links)
  graph.byCode = new Map();
  graph.byHum = new Map();
  for (const s of sessions) {
    const key = sessKey(s);
    sig.push(key);
    let n = graph.nodes.get(key);
    if (!n) { n = { id: key }; graph.nodes.set(key, n); }
    n.sess = s;
    n.fil = null;
    n.msgs = s.messages;
    n.__inOpenSharedThread = openSharedCodes.has(s.code);
    nodes.push(n);
    nodeOfCode.set(s.code, n);
    graph.byCode.set(s.code, { s, node: n });
    // the folded sessions of the chain lead to the same node (their late messages and
    // deliveries leave from it).
    for (const c of s.handoff_codes || []) graph.byCode.set(c, { s, node: n });
    const v = graph.aviz.get(key);
    if (v) { // attest right away, even if the library does not redraw
      v.base = nodeRadius(n);
      v.sph.scale.setScalar(v.base);
      // The agent color, repainted by `peindreSession` according to state (grey if
      // unreachable): forget the already painted state.
      v.sph.userData.col = sessionSceneColor(s);
      v.etatPeint = null;
    }
  }

  // Threads that spoke over the period: a diamond linked to each session that wrote there,
  // and dotted to its mute members (the user's point: a guest is part of the discussion even
  // without having written).
  const lkeys = new Set();
  for (const t of threadList) {
    const key = 't:' + t.id;
    sig.push(key);
    let n = graph.nodes.get(key);
    if (!n) { n = { id: key }; graph.nodes.set(key, n); }
    n.fil = t;
    n.sess = null;
    nodes.push(n);
    const tv = graph.tviz.get(key);
    if (tv) { tv.base = threadRadius(n); dressThread(tv); }
    for (const p of drawnThreadSessions(t, isReplay)) {
      const A = nodeOfCode.get(p.code);
      if (!A) continue;
      const lkey = `t${t.id}|${A.id}`;
      lkeys.add(lkey);
      sig.push(lkey);
      let o = graph.links.get(lkey);
      if (!o) { o = { __fondu: 0 }; graph.links.set(lkey, o); }   // fades in
      o.source = A;
      o.target = n;
      o.__tid = t.id;
      o.__code = p.code;
      o.msgs = p.messages;
      o.recents = p.recent || 0;
      o.membre = false;
      linkSerie(o, p.series, w);
      links.push(o);
    }
    // Mute members: invited, not yet written in the period; linked dotted, without volume.
    for (const code of t.members || []) {
      const A = nodeOfCode.get(code);
      if (!A) continue;
      const lkey = `t${t.id}|${A.id}`;
      if (lkeys.has(lkey)) continue;
      lkeys.add(lkey);
      sig.push(lkey);
      let o = graph.links.get(lkey);
      if (!o) { o = { __fondu: 0 }; graph.links.set(lkey, o); }   // fades in
      Object.assign(o, { source: A, target: n, __tid: t.id, __code: code, msgs: 0, recents: 0,
        membre: true, series: null, __temp: null });
      links.push(o);
    }
  }

  // the series of a human in a thread, if the server gives it
  // (`threads[].humans[].series`).
  const humanSerie = new Map();
  for (const t of threadList) {
    for (const p of t.humans || []) if (p.series) humanSerie.set(`${t.id}|${p.handle}`, p.series);
  }

  // Humans: full nodes, linked to the threads they wrote in over the period: same link
  // language as a session (membership), without code or repository. Always there, even mute:
  // the answer to "I do not see myself"; a mute session can leave, a human cannot. Their
  // messages send an electron toward the thread, like those of a session.
  for (const x of telling) {
    const key = humKey(x);
    sig.push(key);
    let n = graph.nodes.get(key);
    if (!n) { n = { id: key }; graph.nodes.set(key, n); }
    n.humain = x;
    n.invite = !!x.invite;   // guests
    n.teammate = Boolean(x.teammate || teammateTeamsByHandle.has(x.handle));
    n.peerName = teammatePeerNameByHandle.get(x.handle) || x.display_name || x.name || null;
    n.teams = x.teams || teammateTeamsByHandle.get(x.handle) || null;
    n.presence = x.presence || teammatePresenceByHandle.get(x.handle) || null;
    const tmLast = teammateLastMessageByHandle.get(x.handle);
    n.last_message_at = x.last_message_at ?? (tmLast ? tmLast.at : null);
    n.last_message_since_s = x.last_message_since_s ?? (tmLast ? tmLast.sinceS : null);
    n.has_machine = x.has_machine !== undefined ? x.has_machine
      : (teammateHasMachineByHandle.has(x.handle) ? teammateHasMachineByHandle.get(x.handle) : true);
    n.sess = null;
    n.fil = null;
    n.msgs = x.messages || 0;
    nodes.push(n);
    graph.byHum.set(x.handle, { x, node: n });
    const v = graph.hviz.get(key);
    if (v) {
      v.base = radiusHuman(n);
      v.sph.scale.setScalar(v.base);
      v.ring.scale.setScalar(v.base);
    }
    // live, no line to a thread they left (`member` false); replay keeps the history
    for (const p of drawnHumanThreads(x, isReplay)) {
      const T = graph.nodes.get('t:' + p.thread_id);
      if (!T || !T.fil) continue;   // the thread did not speak: no node
      const lkey = `t${p.thread_id}|${key}`;
      lkeys.add(lkey);
      sig.push(lkey);
      let o = graph.links.get(lkey);
      if (!o) { o = { __fondu: 0 }; graph.links.set(lkey, o); }   // fades in
      o.source = n;
      o.target = T;
      o.__tid = p.thread_id;
      o.__hum = x.handle;
      o.msgs = p.messages;
      o.recents = 0;
      o.membre = false;
      linkSerie(o, p.series || humanSerie.get(`${p.thread_id}|${x.handle}`), w);
      links.push(o);
    }
    // Teammates connect to their open shared team threads inside the team ring.
    const tmThreadIds = x.teamThreadIds || (teammateThreadsByHandle.has(x.handle) ? [...teammateThreadsByHandle.get(x.handle)] : []);
    for (const tid of tmThreadIds) {
      const T = graph.nodes.get('t:' + tid);
      const lkey = `t${tid}|${key}`;
      if (!T || !T.fil || lkeys.has(lkey)) continue;
      lkeys.add(lkey);
      sig.push(lkey);
      let o = graph.links.get(lkey);
      if (!o) { o = { __fondu: 0 }; graph.links.set(lkey, o); }
      Object.assign(o, { source: n, target: T, __tid: tid, __hum: x.handle, msgs: 0, recents: 0,
        membre: true, series: null, __temp: null });
      links.push(o);
    }
    // the guest enters without having written yet: linked dotted to the thread their gateway
    // opens.
    if (x.invite && x.thread_id != null) {
      const T = graph.nodes.get('t:' + x.thread_id);
      const lkey = `t${x.thread_id}|${key}`;
      if (T && T.fil && !lkeys.has(lkey)) {
        lkeys.add(lkey);
        sig.push(lkey);
        let o = graph.links.get(lkey);
        if (!o) { o = { __fondu: 0 }; graph.links.set(lkey, o); }
        Object.assign(o, { source: n, target: T, __tid: x.thread_id, __hum: x.handle, msgs: 0, recents: 0,
          membre: true, series: null, __temp: null });
        links.push(o);
      }
    }
  }
  pinHuman();   // in the "Plain" rendering, the user at the center
  // Mute member humans of a thread of the view: same dots.
  for (const t of threadList) {
    const T = graph.nodes.get('t:' + t.id);
    for (const hm of t.human_members || []) {
      const H = graph.nodes.get(humKey(hm));
      if (!T || !H) continue;
      const lkey = `t${t.id}|${H.id}`;
      if (lkeys.has(lkey)) continue;
      lkeys.add(lkey);
      sig.push(lkey);
      let o = graph.links.get(lkey);
      if (!o) { o = { __fondu: 0 }; graph.links.set(lkey, o); }   // fades in
      Object.assign(o, { source: H, target: T, __tid: t.id, __hum: hm.handle, msgs: 0, recents: 0,
        membre: true, series: null, __temp: null });
      links.push(o);
    }
  }
  // during a replay, each line carrying its series, session or human, and each thread take
  // their volume up to the chosen slice; what has not spoken over the period dims. Session
  // states (listening, busy) stay those of now.
  const byNode = new Map();
  for (const l of links) {
    l.__vol = null; l.__absent = false;
    if (cut === null || l.membre || !l.series) continue;
    l.__vol = volumeUpTo(l.series, cut);
    l.__absent = l.__vol === 0;
    byNode.set(l.source.id, (byNode.get(l.source.id) || 0) + l.__vol);
  }
  let absents = 0;
  for (const n of nodes) {
    n.__vol = null; n.__absent = false;
    if (cut !== null && n.fil && n.fil.series) n.__vol = volumeUpTo(n.fil.series, cut);
    else if (cut !== null && byNode.has(n.id)) n.__vol = byNode.get(n.id);
    n.__absent = n.__vol === 0;
    if (n.__absent) absents += 1;
    const v = graph.aviz.get(n.id) || graph.hviz.get(n.id) || graph.tviz.get(n.id);
    if (v) v.base = radiusOf(n);
  }
  const fadeAgain = absents > 0 || graph.absents > 0;
  graph.absents = absents;

  // The departed: nodes, links, labels. Cleanup stays symmetric.
  const seenOnes = new Set(nodes.map((n) => n.id));
  for (const key of Array.from(graph.nodes.keys())) if (!seenOnes.has(key)) graph.nodes.delete(key);
  if (graph.hlNode && !graph.nodes.has(graph.hlNode.id)) highlight(null);
  for (const lkey of Array.from(graph.links.keys())) if (!lkeys.has(lkey)) graph.links.delete(lkey);
  for (const key of Array.from(graph.tviz.keys())) if (!seenOnes.has(key)) graph.tviz.delete(key);
  for (const key of Array.from(graph.aviz.keys())) if (!seenOnes.has(key)) graph.aviz.delete(key);
  for (const key of Array.from(graph.hviz.keys())) if (!seenOnes.has(key)) graph.hviz.delete(key);

  // The degree of each node (its links): a session of no thread of the period is isolated:
  // the pull force keeps it near the graph, otherwise it stretches framing and shrinks
  // everything (seen in production).
  for (const n of graph.nodes.values()) n.__deg = 0;
  for (const l of links) {
    l.source.__deg = (l.source.__deg || 0) + 1;
    l.target.__deg = (l.target.__deg || 0) + 1;
  }

  // The engine only restarts if topology changed (sessions, threads, participations):
  // volumes, colors and labels update without touching positions: a refresh without a new
  // node shakes nothing, the graph stays exactly there (production: it used to leave).
  const fingerprint = sig.sort().join('|');
  const nodesSig = nodes.map((n) => n.id).sort().join('|');
  // A drag gesture in progress: the rebuild is deferred (objects recreated mid-gesture would
  // break its completion in the library); the gesture end replays it, without having
  // consumed the node signature or period change.
  const d = decide(graph.decision, { signature: fingerprint, nodesSig, glissement: !!graph.dragging,
    framed: graph.framed, periodChanged: resetLayout });
  graph.decision = d.etat;
  graph.differe = !d.reconstruire && !!graph.dragging && (fingerprint !== graph.sig || contextChanged);
  graph.dernierOv = ov;
  if (d.reconstruire) {
    graph.sig = fingerprint;
    // outside opening, period change and Islands, an arrival or departure only moves what
    // must move (`setArrival`).
    const discreet = !d.periode && graph.framed && !!graph.idsConnus && !rendered().ilots && !rendered().g5;
    if (discreet) setArrival(nodes, links);
    graph.lkeysConnus = new Set(lkeys);
    followNew(nodes);
    graph.hier = sceneHierarchy(nodes, links);   // tree weights, before forces
    graph.G.graphData({ nodes, links });
    graph.donneesNeuves = true;   // the engine restarts by itself (`setG5`)
    // Opening framing, only once: when the simulation (4 s cooldown) has finished spreading
    // the graph. Then nothing automatic outside period change: a newcomer out of frame
    // reframes alone (`verifyNew`), not at each arrival.
    clearTimeout(graph.fitT);
    if (!graph.framed) {
      graph.fitT = setTimeout(() => {
        if (graph.framed) return;
        frameView();
        graph.cadrageProvisoire = true; // redone when the simulation stops
      }, 3200);
    }
    if (d.recadrer && !discreet && !contextChanged) frameView(false, 400);
  }
  if (applyReset) {
    graph.g5Memory = null;
    graph.ilesSig = null;
    graph.ilesStyle = null;
    clearTimeout(graph.decayT);
  }
  // in "Islands" rendering, the fixed layout follows the period nodes.
  if (rendered().ilots && (d.reconstruire || applyReset || !graph.ilots)) setIslets(applyReset);
  if (rendered().g5) setG5();   // the layout follows data (context, work, threads)
  redress(); // re-evaluates threads, sessions and lines in place (no more G.refresh(): the
               // scene blinked)
  if (contextChanged && !graph.dragging && graph.nodes.size) frameView(true, 400);
  if (fadeAgain) highlight(graph.hlNode); // dims what has not spoken yet
  resumeElectrons(); // those waiting for a new line
}

/**
 * a line carrying its series (expected from the server, per thread-session or thread-human
 * pair) keeps its own heat during replay; without series, or live, it takes that of its
 * thread.
 */
function linkSerie(o, series, w) {
  o.series = series || null;
  o.__temp = o.series && replayCut() !== null ? temperatureSerie(o.series, w) : null;
}

/**
 * before a discreet rebuild, pins the already placed nodes (except those that must move) and
 * seeds new ones near their neighbors; the simulation places them at bounded speed,
 * `releaseArrival` gives control back to forces on stop. Pins by the user or a filing are
 * neither taken nor returned.
 */
function setArrival(nodes, links) {
  const { mobiles: movable, positions } = arrivalPlan(
    nodes.map((n) => ({ id: n.id, x: n.x, y: n.y, z: n.z, fil: !!n.fil, depot: n.sess ? (n.sess.repo || null) : null,
      epingle: n.fx !== undefined && n.fx !== null && !graph.epingles.has(n.id) })),
    // a link key is that of `graph.links`: the thread, then the session or human (the
    // source)
    links.map((l) => ({ a: l.source.id, b: l.target.id, cle: `t${l.__tid}|${l.source.id}` })),
    { connus: graph.idsConnus, liensConnus: graph.lkeysConnus, enCours: graph.mobiles });
  for (const id of Array.from(graph.epingles)) if (!graph.nodes.has(id)) graph.epingles.delete(id);
  graph.mobiles = movable;
  for (const n of nodes) {
    const q = positions.get(n.id);
    if (q) { n.x = q.x; n.y = q.y; n.z = q.z; n.vx = n.vy = n.vz = 0; }
    if (movable.has(n.id)) {
      if (graph.epingles.delete(n.id)) { delete n.fx; delete n.fy; delete n.fz; }
    } else if (n.fx === undefined || n.fx === null) {
      if (!Number.isFinite(n.x)) continue;
      n.fx = n.x; n.fy = n.y; n.fz = n.z;
      n.vx = n.vy = n.vz = 0;
      graph.epingles.add(n.id);
    }
  }
}

/**
 * relaxation over, arrival pins fall: a gesture restarting the simulation (dragging a node)
 * finds all forces again.
 */
function releaseArrival() {
  for (const id of graph.epingles) {
    const n = graph.nodes.get(id);
    if (n) { delete n.fx; delete n.fy; delete n.fz; }
  }
  graph.epingles.clear();
  graph.mobiles.clear();
}

/**
 * replays the last read once the drag is over, if a rebuild was waiting for it.
 */
function replayDeferred() {
  if (!graph.differe || graph.dragging || !(graph.rawOv || graph.dernierOv) || !graph.G) return;
  if (current !== 'reseau') return; // the next opening of the tab renders everything
  updateGraph(graph.rawOv || graph.dernierOv);
}

/**
 * Keeps the nodes that appeared since the previous rebuild (not at the first: everything is
 * new at opening), and schedules their check once the simulation has settled.
 */
function followNew(nodes) {
  const ids = nodes.map((n) => n.id);
  if (graph.idsConnus) {
    for (const id of newIds(graph.idsConnus, ids)) graph.nouveaux.add(id);
  }
  graph.idsConnus = new Set(ids);
  if (graph.nouveaux.size) {
    clearTimeout(graph.nouveauxT1); clearTimeout(graph.nouveauxT2);
    graph.nouveauxT1 = setTimeout(verifyNew, 1500);
    graph.nouveauxT2 = setTimeout(verifyNew, 4800); // after the cooldown (4 s)
  }
}

/**
 * a new node placed out of frame. Camera left by the user: never reframe by force, the
 * "Reframe" pill is highlighted. Automatic camera: reframe. The signal goes off when
 * newcomers are on screen or after a "Reframe".
 */
function verifyNew() {
  if (!graph.G || !graph.nouveaux.size) { signalOutsideFrame(false); return; }
  const cam = graph.G.camera(), V = graph.V;
  const pts = [];
  for (const id of Array.from(graph.nouveaux)) {
    const n = graph.nodes.get(id);
    if (!n) { graph.nouveaux.delete(id); continue; } // gone since
    if (!Number.isFinite(n.x) || !Number.isFinite(n.y) || !Number.isFinite(n.z)) continue;
    const p = new V.THREE.Vector3(n.x, n.y, n.z).project(cam);
    pts.push({ x: p.x, y: p.y, z: p.z });
  }
  if (!pts.length) { if (!graph.nouveaux.size) signalOutsideFrame(false); return; }
  if (!outOfFrame(pts, 0.03)) { graph.nouveaux.clear(); signalOutsideFrame(false); return; }
  if (!graph.userMoved) { signalOutsideFrame(false); frameView(false, 800); return; } // gently
  signalOutsideFrame(true);
}

// what "Reframe" does, redone.
const reframeTitle = () => tp('net.reframe_tip');

function signalOutsideFrame(yes) {
  const b = graph.bCadrer;
  if (!b) return;
  b.classList.toggle('signal', !!yes);
  b.title = yes ? tp('net.reframe_new_tip')
    : reframeTitle();
}

/**
 * the content on screen for the camera as placed: each placed node at its drawn size (5 px
 * floor, like `breathe`) and its label if it has a permanent one, at its size measured by
 * `resolveTags` (60 x 16 if never shown). Nodes not yet placed by the simulation do
 * not count: their projection does not exist (a fresh node made framing NaN, the scene
 * disappeared); neither do those behind the camera. Repository names too (`noms`), at the
 * top of their envelope as `updateEnvelopes` places them. Does not touch the camera.
 */
function screenContent(wL, earlyH) {
  const V = graph.V, cam = graph.G.camera();
  const tanH = Math.tan((cam.fov * Math.PI / 180) / 2);
  const camDir = cam.getWorldDirection(new V.THREE.Vector3());
  const p = new V.THREE.Vector3();
  const els = [];
  for (const n of graph.nodes.values()) {
    if (!Number.isFinite(n.x) || !Number.isFinite(n.y) || !Number.isFinite(n.z)) continue;
    p.set(n.x, n.y, n.z);
    const dN = Math.max(1, p.distanceTo(cam.position));
    if (p.clone().sub(cam.position).dot(camDir) <= 0) continue;
    const r = Math.max(radiusOf(n) * (earlyH / 2) / (dN * tanH), 5);
    p.project(cam);
    const el = graph.labels && graph.labels.get(n.id);
    els.push({ x: ((p.x + 1) / 2) * wL, y: ((1 - p.y) / 2) * earlyH, r, d: dN,
      etiquette: !!el && (!!n.humain || viewTag(n.id, null)), prioritaire: !!n.humain,
      w: (el && el.__w) || 60, h: (el && el.__h) || 16 });
  }
  // the ground island edges and the ruler count too
  if (rendered().g5 && graph.g5) {
    const pts = [];
    for (const island of graph.g5.iles) {
      for (let i = 0; i < 12; i++) { const a = i / 12 * Math.PI * 2; pts.push([island.x + Math.cos(a) * island.R, 0, island.z + Math.sin(a) * island.R]); }
    }
    if (graph.g5.b2) {
      const rOrg = graph.g5.b2.orgR;
      for (let i = 0; i < 16; i++) { const a = i / 16 * Math.PI * 2; pts.push([Math.cos(a) * rOrg, 0, Math.sin(a) * rOrg]); }
    }
    const R = graph.g5.regle, footer = ruleFooter(cam);
    if (graph.g5.b2) {
      pts.push([footer.x - footer.dx * 16, 0, footer.z - footer.dz * 16], [footer.x, R.socle + R.hmax * 1.12, footer.z]);
    } else {
      pts.push([footer.x - footer.dx * 40, 0, footer.z - footer.dz * 40], [footer.x, R.socle + R.hmax * 1.25, footer.z]);
    }
    for (const [x, y, z] of pts) {
      p.set(x, y, z);
      if (p.clone().sub(cam.position).dot(camDir) <= 0) continue;
      const dN = p.distanceTo(cam.position);
      p.project(cam);
      els.push({ x: ((p.x + 1) / 2) * wL, y: ((1 - p.y) / 2) * earlyH, r: 2, d: dN, etiquette: false, prioritaire: false, w: 0, h: 0 });
    }
  }
  const names = [];
  for (const x of envelopes()) {
    if (x.nomVu === false) continue;
    p.set(0, 1, 0).applyQuaternion(cam.quaternion).multiplyScalar(x.e.r).add(new V.THREE.Vector3(x.e.cx, x.e.cy, x.e.cz));
    if (p.clone().sub(cam.position).dot(camDir) <= 0) continue;
    p.project(cam);
    const v = graph.depots && graph.depots.get(x.cle);
    names.push({ x: ((p.x + 1) / 2) * wL, y: ((1 - p.y) / 2) * earlyH,
      w: (v && v.el.__w) || 60, h: (v && v.el.__h) || 14 });
  }
  return { els, noms: names };
}

// the bars laid on the scene: tools, period and listening on top; heat legend, strip and
// counters at the bottom.
const SCENE_BARS = '.graph-tools, #view-reseau .ov-bar, #view-reseau .ov-rampe, #ov-stats, #ov-frise';

/**
 * what those bars take from the panel, read from the DOM at each framing (they move with
 * width and on mobile): `{haut, bas}` in px (`network-pure.zoneMargins`).
 */
function usefulZone(wL, earlyH) {
  if (!graph.host) return { haut: 0, bas: 0 };
  const hr = graph.host.getBoundingClientRect();
  const rectList = [];
  for (const el of document.querySelectorAll(SCENE_BARS)) {
    if (el.hidden) continue;
    const q = el.getBoundingClientRect();
    rectList.push({ x0: q.left - hr.left, y0: q.top - hr.top, x1: q.right - hr.left, y1: q.bottom - hr.top });
  }
  return zoneMargins(rectList, wL, earlyH);
}

/** `usefulZone` for the frame loop: reread at most twice a second. */
function currentZone(wL, earlyH) {
  const t = performance.now();
  if (!graph.zone || t - graph.zone.t > 500) graph.zone = { t, ...usefulZone(wL, earlyH) };
  return graph.zone;
}

/**
 * place the camera so that the real content (nodes, read labels, repository names) fills
 * `CADRAGE.vise` (88%) of the useful zone (panel minus the bars on it, `usefulZone`) in its
 * limiting dimension, centered on it (`network-pure.framingBox`, `correctionCadrage`). View
 * direction kept; a few passes, since labels have a fixed pixel size and perspective
 * enlarges near nodes. Only triggers if the user has not taken over, except by gesture
 * (`force`: the button, the islands). Framing on NaN carries the camera away forever, the
 * library tween starts from NaN and never returns: only placed nodes count.
 */
function frameView(force, duration) {
  if ((graph.userMoved && !force) || !graph.G || !graph.nodes.size) return;
  if (force) { graph.nouveaux.clear(); signalOutsideFrame(false); }
  const V = graph.V, G = graph.G, cam = G.camera(), ctl = G.controls();
  const tanH = Math.tan((cam.fov * Math.PI / 180) / 2), aspect = cam.aspect;
  let minX = 1e9, minY = 1e9, minZ = 1e9, maxX = -1e9, maxY = -1e9, maxZ = -1e9;
  for (const n of graph.nodes.values()) {
    if (!Number.isFinite(n.x) || !Number.isFinite(n.y) || !Number.isFinite(n.z)) continue;
    minX = Math.min(minX, n.x); maxX = Math.max(maxX, n.x);
    minY = Math.min(minY, n.y); maxY = Math.max(maxY, n.y);
    minZ = Math.min(minZ, n.z); maxZ = Math.max(maxZ, n.z);
  }
  if (minX > maxX) return; // no node placed: nothing to frame
  // the target stays on the human's vertical axis, at the center of the crown: the view
  // turns around them; only its height is adjusted
  const pivot = !!rendered().g5;
  const center = pivot ? new V.THREE.Vector3(0, (minY + maxY) / 2, 0)
    : new V.THREE.Vector3((minX + maxX) / 2, (minY + maxY) / 2, (minZ + maxZ) / 2);
  const dir = cam.position.clone().sub(ctl.target).normalize();
  if (!Number.isFinite(dir.x) || !Number.isFinite(dir.y) || !Number.isFinite(dir.z)) {
    dir.set(0, 0.28, 1).normalize(); // camera already poisoned: the starting view
  }
  const wL = (graph.host && graph.host.clientWidth) || 800, earlyH = (graph.host && graph.host.clientHeight) || 500;
  // When the right-hand sharing dock is visible in B2 mode, frame snugly on the org ring
  // inside the open canvas to its left so the constellation fills ~85-90% of the canvas.
  const isB2 = Boolean(pivot && graph.g5 && graph.g5.b2);
  let dockW = 0;
  if (isB2) {
    const dockCard = document.querySelector('#view-reseau .ov-share-card');
    if (dockCard && !dockCard.closest('[hidden]')) {
      const rDock = dockCard.getBoundingClientRect();
      const hr = graph.host ? graph.host.getBoundingClientRect() : { right: wL };
      if (rDock.width > 0 && rDock.height > 0) dockW = Math.min(wL * 0.34, Math.max(0, hr.right - rDock.left) + 14);
    }
  }
  const effW = Math.max(320, wL - dockW);
  const targetFill = isB2 ? 0.90 : FRAMING.vise;
  // start: the world box, nodes alone; little data, the graph fills anyway
  let dist = Math.max((maxY - minY) / 2 / tanH * 1.15, (maxX - minX) / 2 / tanH / aspect * 1.15,
                      (maxZ - minZ) * 1.5, 40);
  const right = new V.THREE.Vector3(), top = new V.THREE.Vector3();
  const departureCam = cam.position.clone(), departureTarget = ctl.target.clone();
  const margins = usefulZone(wL, earlyH);
  for (let past = 0; past < FRAMING.passes; past++) {
    cam.position.copy(center).addScaledVector(dir, dist);
    cam.lookAt(center);
    cam.updateMatrixWorld(true);
    const { els, noms: names } = screenContent(wL, earlyH);
    const box = framingBox(els, wL, earlyH, names);
    // the human stays in the middle: the box, symmetric around them in width (or centered
    // in the open area left of the sharing dock when B2 is active).
    if (pivot && box && !dockW) { const m = Math.max(wL / 2 - box.x0, box.x1 - wL / 2); box.x0 = wL / 2 - m; box.x1 = wL / 2 + m; }
    const { echelle: scale, dx, dy } = framingCorrection(box, effW, earlyH, targetFill, margins);
    // recenter: the content offset, brought back to the target plane
    const pxByUnite = (earlyH / 2) / (dist * tanH);
    right.setFromMatrixColumn(cam.matrixWorld, 0);
    top.setFromMatrixColumn(cam.matrixWorld, 1);
    if (pivot && !dockW) center.y -= dy / pxByUnite / Math.max(0.2, top.y);
    else if (pivot && dockW) {
      center.addScaledVector(right, dx / pxByUnite);
      center.y -= dy / pxByUnite / Math.max(0.2, top.y);
    } else center.addScaledVector(right, dx / pxByUnite).addScaledVector(top, -dy / pxByUnite);
    if (Math.abs(scale - 1) < 0.01 && ((pivot && !dockW) || Math.abs(dx) < 2) && Math.abs(dy) < 2) break;
    // damped: labels do not grow with zoom, nor does the box
    dist *= 0.35 + 0.65 * scale;
  }
  if (!Number.isFinite(dist) || !Number.isFinite(center.x) || !Number.isFinite(center.y)
    || !Number.isFinite(center.z)) { // nothing sure to aim at: the camera stays where it was
    cam.position.copy(departureCam); cam.lookAt(departureTarget); cam.updateMatrixWorld(true);
    return;
  }
  // A poisoned camera (NaN) does not repopulate by tween: the tween start is NaN, it would
  // stay. Reset straight, without animation.
  const wild = !Number.isFinite(departureCam.x) || !Number.isFinite(departureCam.y) || !Number.isFinite(departureCam.z);
  if (wild || duration === 0) {
    ctl.target.copy(center);
    cam.position.copy(center).addScaledVector(dir, dist);
    cam.lookAt(center);
    cam.updateMatrixWorld(true);
    graph.framed = true;
    return;
  }
  // the tween starts from where the camera was before the measure passes
  cam.position.copy(departureCam); cam.lookAt(departureTarget); cam.updateMatrixWorld(true);
  G.cameraPosition({ x: center.x + dir.x * dist, y: center.y + dir.y * dist, z: center.z + dir.z * dist },
                   { x: center.x, y: center.y, z: center.z }, duration === undefined ? 600 : duration);
  graph.framed = true; // opening is framed: nothing automatic after
}

function onNodeHover(node) {
  if (graph.dragging) return; // mid-drag: neither hover nor refresh
  graph.hoverNode = node || null;
  highlight(node || null);
  hlRow(node); // shared hover: the matching panel line lights up
  if (node) showTipNode(node);
  else if (!graph.hoverLink) hideTip();
}

function onLinkHover(link) {
  if (graph.dragging) return;
  graph.hoverLink = link || null;
  if (link) showTipLink(link);
  else if (!graph.hoverNode) hideTip();
}

/**
 * The neighborhood comes to the foreground, the rest fades (node materials, link colors
 * re-evaluated by refresh()). Thread edges read their state opacity in dressThread. Hovering
 * a thread: its participants stay lit: the hub reads with them. Hovering a session: its
 * threads and their other participants.
 */
export function highlight(n) {
  // no more G.refresh() at each hover: it rebuilt all lines (and particles) and made the
  // scene blink. Line materials are swapped in place; labels only keep the neighborhood.
  graph.hlNode = n || null;
  // a session or human also lights the other participants of their threads
  // (neighborhood-pure.js); a thread, as before.
  const see = n ? hoverNeighborhood(n.id, [...graph.links.values()]) : null;
  const counts = see ? see.noeuds : new Set();
  graph.hlLinks = see ? see.liens : null;
  const dim = (v) => { v.dim = (!!n && !counts.has(v.n.id)) || !!v.n.__absent; return v.dim; };
  // Sessions and humans: `breathe` repaints them each frame according to v.dim and the
  // chosen rendering.
  for (const v of graph.aviz.values()) dim(v);
  for (const v of graph.hviz.values()) dim(v);
  for (const v of graph.tviz.values()) {
    const d = dim(v);
    v.faces.material.opacity = d ? v.opF * 0.25 : v.opF;
    // like `dressThread`, Plain does not show the diamond faces: without this guard, a hover
    // lit them and the diamond kept this other look.
    v.faces.visible = v.faces.material.opacity > 0.01 && !rendered().epure;
    v.edges.material.opacity = d ? Math.min(v.opE, 0.18) : v.opE;
  }
  graph.nbrs = n ? counts : null;
  for (const l of graph.links.values()) {
    const o = l.__lineObj;
    if (o) o.material = linkMaterial(l);
  }
  for (const [key, el] of graph.labels || []) {
    const nd = graph.nodes.get(key);
    el.classList.toggle('voisin', !!n && counts.has(key));
    el.classList.toggle('far', !!n && !counts.has(key));
    el.classList.toggle('absent', !n && !!(nd && nd.__absent));
  }
}

/**
 * A click on a thread: its sheet replaces the right panel (the graph stays manipulable); a
 * double click (or the sheet button) opens the thread. A click on a ball highlights its
 * threads and lines (highlight) and opens its sheet on the right, with the actions menu; its
 * double click opens a thread with THAT session (before: the whole agent). With a finger,
 * the click also shows the tooltip: there is no hover. A click in empty space turns off the
 * highlight.
 */
function activateNode(n, double, ev) {
  const finger = ev && ev.pointerType && ev.pointerType !== 'mouse';
  if (!n || !Number.isFinite(n.x)) {
    highlight(null);
    hlRow(null);
    if (finger) hideTip();
    return;
  }
  if (n.fil) {
    if (double) { navigate(`/threads/${n.fil.id}`); return; }
    openOvSheet(n.fil.id);
  } else if (n.sess && n.sess.agrege) {
    // a "N ended" ball has no sheet; the click opens the list of the period sessions, where
    // each has its own.
    doOpenDrawer('sessions');
  } else if (n.sess) {
    // the click opens the session sheet on the right (information and "⋯" actions menu); the
    // double click keeps the 1:1.
    if (double) oneProposeForOne(n.sess);
    else openOvSessionSheet(n.sess.session_id);
  }
  highlight(n);
  hlRow(n);
  if (finger) { showTipNode(n, true); placeTip(ev.clientX, ev.clientY); }
}

/**
 * The target of a gesture on screen, in this order: the ball or diamond under the pointer
 * (its visible radius; between two, the closest center); else the touched label (it is the
 * one being read); with a mouse, the node the library hovers (the one whose tooltip is
 * shown); else the closest node within a margin around its halo (8 px with a mouse, 22 with
 * a finger). The minimum scale of `breathe` counts; nodes behind the camera do not. Measured
 * on 390 px width: labels cover balls: the targeted ball goes before another's label.
 */
function screenTarget(cx, cy, finger) {
  if (!graph.G || !graph.V || !graph.host) return null;
  const rect = graph.host.getBoundingClientRect();
  if (!rect.width || !rect.height) return null;
  const cam = graph.G.camera();
  const tanH = Math.tan((cam.fov * Math.PI / 180) / 2);
  const camDir = cam.getWorldDirection(new graph.V.THREE.Vector3());
  const p = new graph.V.THREE.Vector3();
  const margin = finger ? 22 : 8;
  let within = null, inside = Infinity, closest = null, close = Infinity;
  for (const n of graph.nodes.values()) {
    if (!Number.isFinite(n.x) || !passes(n.id)) continue;
    const v = graph.aviz.get(n.id) || graph.hviz.get(n.id) || graph.tviz.get(n.id);
    const seenR = v ? (v.sph || v.faces).scale.x : radiusOf(n);
    const rHalo = v && v.halo ? v.halo.scale.x : seenR;
    p.set(n.x, n.y, n.z);
    if (p.clone().sub(cam.position).dot(camDir) <= 0) continue;
    const k = (rect.height / 2) / (Math.max(1, p.distanceTo(cam.position)) * tanH);
    p.project(cam);
    const d = Math.hypot(cx - (rect.left + ((p.x + 1) / 2) * rect.width),
                         cy - (rect.top + ((1 - p.y) / 2) * rect.height));
    if (d <= seenR * k && d < inside) { inside = d; within = n; }
    if (d - rHalo * k <= margin && d - rHalo * k < close) { close = d - rHalo * k; closest = n; }
  }
  if (within) return within;
  let tagLabel = null, and = Infinity;
  for (const [key, el] of graph.labels || []) {
    if (el.classList.contains('off')) continue;
    const r = el.getBoundingClientRect();
    if (cx >= r.left - 2 && cx <= r.right + 2 && cy >= r.top - 2 && cy <= r.bottom + 2) {
      const n = graph.nodes.get(key);
      const d = Math.hypot(cx - (r.left + r.right) / 2, cy - (r.top + r.bottom) / 2);
      if (n && d < and) { and = d; tagLabel = n; }
    }
  }
  if (tagLabel) return tagLabel;
  if (!finger && graph.hoverNode && graph.nodes.get(graph.hoverNode.id) === graph.hoverNode) {
    return graph.hoverNode;
  }
  return closest;
}

function onLinkClick(l) {
  if (l && l.__tid) openOvSheet(l.__tid); // the line gesture: the sheet, not opening
}

// -- thread with a session by double click ----------------------
//
// "When I double click an agent in the 3D view, I can open a new 1:1 thread with it."
// Everything plays per session: the targeted ball is ONE session, and it is that one invited
// (`participants`: `handle#code`), not the whole agent: before, the gesture on a new session
// led to the 1:1 of another session of the same agent. The thread leaves in the human's name
// through the interface door POST /api/v3/ui/threads (creator the user, composer active on
// arrival); an existing open 1:1 with that session leads there without creating anything: a
// duplicate is not justified.

let oneDialogForOne = null;   // the open card, if any

export function closeDialogOneForOne() {
  if (!oneDialogForOne) return;
  oneDialogForOne.remove();
  oneDialogForOne = null;
}

/**
 * The open 1:1 thread with this session, if it exists: exactly two participants: a human and
 * it (its code). Without code (a session from before codes), the agent-level participant.
 * The inventory comes from GET /api/v3/threads (the Network view only knows the period): one
 * read at gesture time, never in background.
 */
async function oneToOneThread(s) {
  const r = await all('/api/v3/threads?state=open');
  return (r.items || []).find((t) => {
    const ps = t.participants || [];
    return ps.length === 2
      && ps.some((p) => p.agent_type === HUMAN_TYPE)
      && ps.some((p) => p.agent_type !== HUMAN_TYPE && p.handle === s.agent_handle
        && (s.code ? p.session_code === s.code : !p.session_code));
  }) || null;
}

/**
 * The double click resolved into a session: the existing open 1:1 leads there, else the
 * subject dialog. An unreadable inventory does not block the gesture: the dialog opens
 * anyway (and the server keeps its refusals). A second gesture during the read relaunches
 * nothing.
 */
let oneForProgressInOne = false;
export async function oneProposeForOne(s) {
  if (!s || !s.agent_handle || oneForProgressInOne) return;
  oneForProgressInOne = true;
  let existing = null;
  try { existing = await oneToOneThread(s); }
  catch (e) { if (e.status === 401) { oneForProgressInOne = false; return; } }
  oneForProgressInOne = false;
  if (current !== 'reseau') return;   // gone in the meantime
  if (existing) { navigate(`/threads/${existing.id}`); return; }
  openDialogOneForOne(s);
}

/**
 * The thread dialog: a sober card placed on the scene, same family as the thread panels
 * (section title, one-line input, actions): no modal window, the front end has none.
 * Proposed subject "<human> ↔ <session name> · <repository>", editable; confirmation posts
 * /api/v3/ui/threads (v3) and navigates to the created thread. An ended session will read nothing:
 * the card says so, the button stays off. What would prevent waking it (no handoff)
 * shows before sending. Escape or Cancel close; a double click on another ball replaces the
 * target.
 */
function openDialogOneForOne(s) {
  closeDialogOneForOne();
  dispatchEvent(new Event('odea:network-one2one'));
  const name = doSessionName(s);
  const address = sessionAddress(s);
  const terminated = s.state === 'ended';
  const status = h('div', { class: 'cmp-stat', role: 'status' });
  const input = h('input', { class: 'close-text', type: 'text', maxlength: '200',
    value: `${humLabel((graph.humains || [])[0]) || tp('net.me')} ↔ ${name}`,
    placeholder: tp('net.one2one_ph'), 'aria-label': tp('net.one2one_aria') });
  const open = h('button', { class: 'btn primary', type: 'button', text: tp('net.open_thread_btn') });
  const cancel = h('button', { class: 'btn', type: 'button', text: tp('presets.cancel') });
  if (terminated) { open.disabled = true; input.disabled = true; }
  const card = h('div', { class: 'one2one card', role: 'dialog',
    'aria-label': tp('net.one2one_dlg_aria', { nom: name }) },
    h('div', { class: 'section-title' }, h('span', { text: tp('net.one2one_title', { nom: name }) }),
      h('span', { class: 'sub', text: tp('net.one2one_len') })),
    input,
    terminated ? h('div', { class: 'warn-line',
      text: tp('net.one2one_ended') })
      : s.warning ? h('div', { class: 'warn-line', text: localizeServerText(s.warning) }) : null,
    h('div', { class: 'cmp-act' },
      terminated ? null : h('span', { class: 'cmp-hint', text: tp('net.one2one_hint', { adresse: address }) }),
      h('span', { class: 'pt-fill' }), cancel, open),
    status);
  oneDialogForOne = card;
  hideTip();   // the tap tooltip (finger) would pass under the card
  $('#graph-wrap').appendChild(card);
  if (!terminated) { input.focus(); input.select(); } else cancel.focus();
  cancel.addEventListener('click', closeDialogOneForOne);
  card.addEventListener('keydown', (ev) => {
    if (ev.key === 'Escape') closeDialogOneForOne();
  });
  input.addEventListener('keydown', (ev) => {
    if (ev.key === 'Enter') { ev.preventDefault(); open.click(); }
  });
  open.addEventListener('click', async () => {
    if (open.disabled) return;
    const subject = input.value.trim();
    // Empty or too short: local message, nothing leaves: maxlength bounds typing length,
    // this guard covers the rest (scripted paste).
    if (subject.length < 3 || subject.length > 200) {
      clear(status).appendChild(h('div', { class: 'error-line', role: 'alert',
        text: subject ? tp('net.one2one_too_long')
          : tp('net.one2one_too_short') }));
      input.focus();
      return;
    }
    open.disabled = true;
    try {
      // the targeted session, by its address (`participants` accepts `handle#code`); without
      // code, the agent.
      const body = s.code ? { subject: subject, participants: [address] }
        : { subject: subject, agent: s.agent_handle };
      const view = await api('POST', '/api/v3/ui/threads', body);
      closeDialogOneForOne();
      navigate(`/threads/${view.id}`);
    } catch (e) {
      if (e.status !== 401) clear(status).appendChild(errorBox(e));
      open.disabled = false;
    }
  });
}

// -- hover tooltip (node or line) --------------------------------------

function showTip(kids) {
  const tip = $('#gtip');
  tip.hidden = false;
  clear(tip);
  appendAll(tip, kids);
}

function hideTip() { $('#gtip').hidden = true; }

/** The tooltip near point (cx, cy), within the graph frame. */
function placeTip(cx, cy) {
  const wrap = $('#graph-wrap');
  const tip = $('#gtip');
  const r = wrap.getBoundingClientRect();
  let x = cx - r.left + 16, y = cy - r.top + 16;
  const tw = tip.offsetWidth || 220, th = tip.offsetHeight || 80;
  if (x + tw > r.width - 8) x = cx - r.left - tw - 14;
  if (y + th > r.height - 8) y = cy - r.top - th - 14;
  tip.style.left = `${Math.max(6, x)}px`;
  tip.style.top = `${Math.max(6, y)}px`;
}

function showTipNode(n, inFinger = false) {
  if (n.fil) {
    const t = n.fil;
    // the graph name before the participant code, which alone says nothing; code alone if
    // the session is no longer in the window.
    const shares = (t.sessions || []).map((p) => {
      const v = graph.byCode.get(p.code);
      return h('span', {
        text: `${v ? doSessionName(v.s) : p.code} — ${tn('net.n_msgs', p.messages)}` });
    });
    const V = threadLiveliness(t);
    const state = livelinessState(V);
    const LABEL = { actif: tp('net.th_active'), pause: tp('ss.paused'), eteint: tp('net.th_idle') };
    return showTip([
      h('div', { class: 'tt-name', text: t.subject }),
      armedWakeup(t) ? h('div', { class: 'tt-wakeup' }, clockIcon(), wakeupTip(armedWakeup(t))) : null,
      h('div', { class: 'tt-ident',
        text: t.sharing ? tp('net.tip_team_thread', { eq: teamLabel(t.sharing) })
          + (t.sharing.visibility === 'participants' ? tp('net.tip_1to1_liaisons') : '') + ` · #${t.id}`
          : tp('net.tip_personal_thread', { id: t.id }) }),
      h('div', { class: 'tt-state' },
        h('span', { class: 'st ' + (state === 'actif' ? 'frais' : state === 'pause' ? 'tiede' : 'froid'),
                    text: LABEL[state] + (t.state !== 'open' ? tp('net.th_closed_part') : '') }),
        tp('net.liveliness_part', { pct: Math.round(V * 100) }),
        ` · ${tp('net.msgs_total', { n: fmtNum(t.messages_total) })} · ${tp('net.tip_last_ago', { ago: ago(t.last_activity_at) })}`),
      shares.length ? h('div', { class: 'tt-sess' }, shares) : null,
      (t.humans || []).length ? h('div', { class: 'tt-sess' },
        t.humans.map((x) => h('span', {
          text: `${x.name} · ${x.guest ? tp('net.guest') : tp('net.human_one')} — ${tn('net.n_msgs', x.messages)}` }))) : null,
      (t.external || []).length ? h('div', { class: 'tt-sess' },
        t.external.map((x) => h('span', {
          text: `${who(x)} · ${tp('net.external')} — ${tn('net.n_msgs', x.messages)}` }))) : null,
      h('div', { class: 'tt-facts',
        text: tp('net.msgs_on_period', { msgs: tn('net.n_msgs', t.messages), periode: periodLabel() })
          + (t.recent ? ` (${tp('net.n_in_min', { n: t.recent, min: recentMin() })})` : '')
          + tp('net.tip_click_dblclick') }),
    ]);
  }
  // A human: the graph label, handle and machine, then their volumes: never a session state
  // or pulse.
  if (n.humain && n.invite) {
    // a code gateway guest
    const x = n.humain;
    const t = (graph.nodes.get('t:' + x.thread_id) || {}).fil;
    return showTip([
      h('div', { class: 'tt-name', text: `${x.display_name || humLabel(x)} · ${tp('net.guest')}` }),
      h('div', { class: 'tt-state', text: tp('net.tip_guest_state')
        + (x.active ? '' : tp('net.tip_guest_closed')) }),
      h('div', { class: 'tt-ident', text: t ? tp('net.tip_thread_subj', { id: x.thread_id, sujet: t.subject }) : tp('net.tip_thread_id', { id: x.thread_id }) }),
      h('div', { class: 'tt-facts', text: tp('net.msgs_on_period', { msgs: tn('net.n_msgs', x.messages || 0), periode: periodLabel() }) }),
    ]);
  }
  if (n.humain && n.teammate) {
    const x = n.humain;
    const teamNames = (n.teams || []).map((t) => teamLabel({ team: t })).filter(Boolean).join(', ');
    const presLine = humanPresenceLine(n.presence);
    const lastMsgText = humanLastMessageText(n.last_message_at, n.last_message_since_s, { includeEmpty: true });
    return showTip([
      h('div', { class: 'tt-name', text: x.display_name || humLabel(x) }),
      h('div', { class: 'tt-ident', text: tp('net.teammate_tip', { name: x.display_name || x.name }) }),
      teamNames ? h('div', { class: 'tt-state', text: teamNames }) : null,
      presLine ? h('div', { class: `tt-state tt-presence tt-presence-${presLine.etat}`, text: presLine.texte }) : null,
      lastMsgText ? h('div', { class: 'tt-facts', text: lastMsgText }) : null,
    ]);
  }
  if (n.humain) {
    const x = n.humain;
    const threads = humanDrawnThreads(x);
    return showTip([
      h('div', { class: 'tt-name', text: humLabel(x) }),
      h('div', { class: 'tt-ident', text: tp('net.tip_human_ident', { handle: x.handle, machine: x.machine }) }),
      h('div', { class: 'tt-state', text: tp('net.tip_human_state') }),
      h('div', { class: 'tt-facts',
        text: `${tp('net.msgs_on_period', { msgs: tn('net.n_msgs', x.messages || 0), periode: periodLabel() })} · ${tn('net.n_threads', threads)}` }),
    ]);
  }
  // A ball = a session of the period: its name (role else code) and repository, its address
  // `handle#code` and tool, its drawn state, declared presence, context gauge, what would
  // prevent waking it; then the gesture.
  const s = n.sess;
  // a "N ended" ball (long period): its repository, volumes, and where to find each.
  if (s.agrege) {
    return showTip([
      h('div', { class: 'tt-name', text: tn('net.tip_agg_title', s.agrege.n) }),
      h('div', { class: 'tt-ident', text: s.repo ? tp('net.tip_repo', { repo: s.repo }) : tp('ss.no_repo') }),
      h('div', { class: 'tt-state', text: tp('net.tip_agg_state') }),
      h('div', { class: 'tt-facts',
        text: `${tp('net.msgs_on_period', { msgs: tn('net.n_msgs', s.messages), periode: periodLabel() })} · ${tn('net.tip_drawn_threads', sessionDrawnThreads(s))}`
          + tp('net.tip_click_sessions') }),
    ]);
  }
  // an individual session has its card (opened on hover, it says everything the tooltip
  // said): with a mouse, no duplicate tooltip. With a finger there is no hover, hence no
  // open card: the tooltip stays.
  if (!inFinger) { hideTip(); return; }
  showTip([h('div', { class: 'tt-name', text: doSessionName(s) }), ...detailsSession(s)]);
}

/**
 * the body of a session: address and tool, liaison, state and presence, waiting, warning,
 * handoff, period facts. Built for the `.gl-plus` block of the open card and for the touch
 * tooltip.
 */
function detailsSession(s) {
  const view = agoView(s);
  const state = sessionState(s);
  return [
    h('div', { class: 'tt-ident', text: formatAgentAddress(s, { shortModel: false }) || [sessionAddress(s), toolLabel(s)].filter(Boolean).join(' · ') }),
    // the session holds an availability.
    (s.liaisons || []).length ? h('div', { class: 'tt-ident',
      text: tp('net.liaison_prefix', { eq: s.liaisons.map((t) => teamLabel({ team: t })).join(', ') }) }) : null,
    h('div', { class: 'tt-state' }, statePill(state),
      textPresence(s) ? ` · ${textPresence(s)}` : '',
      view && s.state !== 'ended' ? ` · ${view}` : ''),
    // one state, its reason: a session that will not answer for now says why (#895).
    sessionAnswerLine(s.answer) ? h('div', { class: 'tt-ident', text: sessionAnswerLine(s.answer) }) : null,
    // what can be expected from the tool, in plain words.
    s.waiting ? h('div', { class: 'tt-waiting', text: s.waiting }) : null,
    s.warning ? h('div', { class: 'tt-warn', text: localizeServerText(s.warning) }) : null,
    // the discreet trace of a handoff chain.
    s.handed_off ? h('div', { class: 'tt-ident', text: relayedText(s) }) : null,
    h('div', { class: 'tt-facts', text: sessionFactsText(s, periodLabel(), recentMin(), sessionDrawnThreads(s)) }),
  ];
}

function showTipLink(l) {
  const A = l.source;
  const who = A.sess ? doSessionName(A.sess)
    : A.humain ? humLabel(A.humain) : String(A.id);
  showTip([
    h('div', { class: 'tt-name', text: tp('net.tip_link_spoke', { qui: who, id: l.__tid }) }),
    h('div', { class: 'tt-ident',
      text: l.membre ? tp('net.tip_link_member', { periode: periodLabel() })
        : tp('net.msgs_on_period', { msgs: tn('net.n_msgs', l.msgs || 0), periode: periodLabel() })
          + (l.recents ? ` (${tp('net.n_in_min', { n: l.recents, min: recentMin() })})` : '')
          + tp('net.tip_link_membership') }),
    h('div', { class: 'tt-facts', text: tp('net.tip_click_thread') }),
  ]);
}

// -- electrons ----------------------------------------------
//
// The user's decision: what really happens travels on the session–thread lines, both ways. A
// written message leaves from its author (session or human, in their color) toward the
// thread; a message delivered to a session (its thread receipt advances, `thread_receipts`)
// leaves from the thread toward it, in `--text`; it also goes back to a human taking part in
// the thread. Scheduling (slow trip, offset bursts, waiting for a new line, reread debounce)
// is pure, in network-pure.js; here, line resolution and drawing.

const tracking = {
  livraisons: null,          // creerLivraisons: null before the first read
  file: createQueue(),
  allumage: createIgnition(), // causal synchronization electron -> column
  relecture: createReread(),
  attente: createWaiter(),
  pool: [],                  // reused points (head and trail): { coeur, halo }
  lueur: null,               // glow texture, created on demand
};
const ELECTRONS_BY_DELIVERY = 5; // a delivery of n messages: n electrons, at most 5

/** "handed off 2 times": the trace of a handoff chain. */
export function relayedText(s) {
  const n = s.handed_off || 0;
  return n ? tn('net.relayed_times', n) : '';
}

/** The window of the `recents` counters (minutes), server threshold. */
export function recentMin() {
  const thr = graph.thr || {};
  return thr.recent_min != null ? thr.recent_min : 10;
}

/** Gateway guest agent types accepted across v2/v3 payloads. */
const isGuestAgentType = (t) => t === 'guest' || t === 'invite';

/**
 * a gateway guest is in this thread (their gateway is active): what enters and leaves
 * reaches them: in amber.
 */
function threadWithGuest(tid) {
  return (graph.invites || []).some((x) => x.active && x.thread_id === tid);
}

function codeNode(code) {
  const e = code ? graph.byCode.get(code) : null;
  return e ? e.node : null;
}

/** The key of an event's line, if it can be drawn now. */
function resolveLink(e) {
  const node = e.hum ? (graph.byHum.get(e.hum) || {}).node : codeNode(e.code);
  if (!node) return null;
  const key = `t${e.fil}|${node.id}`;
  const l = graph.links.get(key);
  return l && l.source && l.source.x !== undefined ? key : null;
}

/**
 * A read of `/api/v3/ui/recent`: messages send an electron from their author to the thread,
 * deliveries from the thread to the session. A missing line (session or thread not yet in
 * the graph) rereads the view right away; the electron waits for the new line. `reprise`:
 * cold read (entering the view, returning from a hidden page): it only carries the last
 * seconds, replayed; delivery tracking restarts from there.
 */
export function networkActivity(rawR, resumption) {
  const r = rawR;
  if (!r) return;
  if (resumption || !tracking.livraisons) tracking.livraisons = createDeliveries(startBase(r));
  const events = [];
  const external = []; // sends whose line is already resolved (same scheduling)
  recordMessages(tracking.livraisons, r.items.map((m) => {
    const n = m.session_code ? codeNode(m.session_code) : null;
    return { id: m.id, thread_id: m.thread_id,
      qui: m.session_code ? (n ? n.id : `c:${m.session_code}`) : null };
  }));
  for (const m of r.items) {
    // the message of someone else's agent (shared thread) arrives without a handle: the
    // electron leaves on my liaison's line to that thread.
    if (m.external) {
      for (const key of threadLinks(graph.links.keys(), m.thread_id)) {
        const l = graph.links.get(key);
        if (l && l.source && l.source.x !== undefined) {
          external.push({ lien: key, fil: m.thread_id, sens: 'envoi', invite: threadWithGuest(m.thread_id) });
        }
      }
      continue;
    }
    const inv = isGuestAgentType(m.agent_type) || threadWithGuest(m.thread_id);
    events.push(m.session_code ? { fil: m.thread_id, code: m.session_code, sens: 'envoi', invite: inv }
      : { fil: m.thread_id, hum: m.handle, sens: 'envoi', invite: inv });
  }
  const delivered = recordDeliveries(tracking.livraisons, (r.deliveries || []).map((x) => {
    const n = codeNode(x.session_code);
    return { qui: n ? n.id : `c:${x.session_code}`, thread_id: x.thread_id, upto: x.upto,
      code: x.session_code };
  }));
  const codeOf = new Map((r.deliveries || []).map((x) => {
    const n = codeNode(x.session_code);
    return [n ? n.id : `c:${x.session_code}`, x.session_code];
  }));
  for (const x of delivered) {
    for (let i = 0; i < Math.min(x.n, ELECTRONS_BY_DELIVERY); i++) {
      events.push({ fil: x.thread_id, code: codeOf.get(x.qui), sens: 'livraison', invite: threadWithGuest(x.thread_id) });
    }
  }
  // a message in a thread a human takes part in (human–thread line) also goes back to their
  // node; their own does not come back to them.
  const atTheHumans = humanDeliveries(r.items.map((m) => ({ thread_id: m.thread_id,
    auteur: !m.session_code && !m.external ? m.handle : null })),
  // a guest whose gateway is closed receives nothing any more.
  humanParticipations([...graph.links.values()].filter((l) => !(l.source && l.source.invite
    && !(l.source.humain || {}).active))));
  for (const x of atTheHumans) {
    for (let i = 0; i < Math.min(x.n, ELECTRONS_BY_DELIVERY); i++) {
      events.push({ fil: x.thread_id, hum: x.hum, sens: 'livraison', invite: threadWithGuest(x.thread_id) });
    }
  }
  const now = Date.now();
  const ready = [...external];
  const absents = [];
  for (const e of events) {
    const link = resolveLink(e);
    if (link) ready.push({ ...e, lien: link }); else absents.push(e);
  }
  const beforeIdx = tracking.file.electrons.length;
  schedule(tracking.file, ready, now);
  saveImpacts(beforeIdx, now, resumption);
  if (absents.length) {
    retain(tracking.attente, absents, now);
    if (mustReread(tracking.relecture, true, now)) loadNetwork();
  }
}

/**
 * synchronizes column lighting with the impact of newly scheduled delivery electrons and
 * rereads activity on their arrival.
 */
function saveImpacts(sinceIdx, now, resumption) {
  if (resumption) return;
  let impactNext = null;
  for (let i = sinceIdx; i < tracking.file.electrons.length; i++) {
    const x = tracking.file.electrons[i];
    if (x.sens !== 'livraison' || !x.code) continue;
    const node = codeNode(x.code);
    if (!node || !node.sess) continue;
    recordDeliveryImpact(tracking.allumage, node.id, x.debut, ELECTRONS.dureeMs, {
      dejaAuTravail: nodeWorks(node, now),
    });
    const imp = x.debut + ELECTRONS.dureeMs;
    if (impactNext === null || imp < impactNext) impactNext = imp;
  }
  if (impactNext !== null) {
    setTimeout(() => { if (!document.hidden) readActivity({ delaiMs: 5000 }); },
      Math.max(200, impactNext - now));
  }
}

/** Electrons that were waiting for their line: after each rebuild. */
function resumeElectrons() {
  const now = Date.now();
  const ready = takeBack(tracking.attente, resolveLink, now);
  if (ready.length) {
    const beforeIdx = tracking.file.electrons.length;
    schedule(tracking.file, ready, now);
    saveImpacts(beforeIdx, now, false);
  }
}

/**
 * The glow texture: a gradient disc, full at the center (`haloCoeur` of the radius) then
 * faded to the edge. White: color comes from the material.
 */
function gleamTexture() {
  if (tracking.lueur) return tracking.lueur;
  const c = document.createElement('canvas');
  c.width = c.height = 128;
  const g = c.getContext('2d');
  const d = g.createRadialGradient(64, 64, 0, 64, 64, 64);
  d.addColorStop(0, 'rgba(255,255,255,1)');
  d.addColorStop(LIGHT.haloCoeur, 'rgba(255,255,255,0.45)');
  d.addColorStop(1, 'rgba(255,255,255,0)');
  g.fillStyle = d; g.fillRect(0, 0, 128, 128);
  tracking.lueur = new graph.V.THREE.CanvasTexture(c);
  return tracking.lueur;
}

/**
 * Point no. i of the pool (created on demand, added to the scene): an opaque core and its
 * additive glow, the same in both renderings.
 */
function mesh(i) {
  while (tracking.pool.length <= i) {
    const V = graph.V;
    const heart = new V.THREE.Mesh(graph.geo.sph, new V.THREE.MeshBasicMaterial({
      transparent: true, depthWrite: false }));
    const halo = new V.THREE.Sprite(new V.THREE.SpriteMaterial({
      map: gleamTexture(), transparent: true, depthWrite: false, depthTest: false,
      blending: V.THREE.AdditiveBlending }));
    for (const m of [halo, heart]) m.raycast = () => {};   // neither hover nor grab
    halo.renderOrder = 2; heart.renderOrder = 3;
    graph.G.scene().add(halo, heart);
    tracking.pool.push({ coeur: heart, halo });
  }
  return tracking.pool[i];
}

/**
 * Draws the electrons en route: a head and its trail per electron, a light core and its glow
 * (screen px sizes, see LUMIERE), on the session–thread line.
 */
function drawElectrons(cam, hPx, tanH) {
  const activeOnes = advance(tracking.file, Date.now(), { reduit: REDUCED });
  // electrons say the live; during a replay, they do not pass over a past scene.
  if (replayCut() !== null) activeOnes.length = 0;
  const pv = new graph.V.THREE.Vector3();
  let i = 0;
  for (const x of activeOnes) {
    const l = graph.links.get(x.lien);
    const A = l && l.source, B = l && l.target;
    if (!A || !B || !Number.isFinite(A.x) || !Number.isFinite(B.x) || linkShown(l) < 1) continue;
    const points = [x.p, ...x.trainee];
    points.forEach((p, k) => {
      // same arc as `makeGlow` draws (the library's own curve is straight and may be stale)
      const q = Math.max(0, Math.min(1, p));
      const drawnArc = usesVaultArc(l);
      if (drawnArc) { const v = vaultPoint(A, B, q, vault()); pv.set(v.x, v.y, v.z); }
      else if (l.__curve) pv.copy(l.__curve.getPoint(q));
      else pv.set(A.x + (B.x - A.x) * p, A.y + (B.y - A.y) * p, A.z + (B.z - A.z) * p);
      const pxByUnite = hPx / (Math.max(1, pv.distanceTo(cam.position)) * tanH);
      const asp = electronLook(k, ELECTRONS.trainee);
      const { coeur: heart, halo } = mesh(i++);
      heart.position.copy(pv); halo.position.copy(pv);
      heart.scale.setScalar(Math.max(LIGHT.coeurMinUnite * (asp.coeurPx / LIGHT.coeurPx), asp.coeurPx / pxByUnite));
      halo.scale.setScalar(2 * Math.max(LIGHT.haloMinUnite * (asp.haloPx / LIGHT.haloPx), asp.haloPx / pxByUnite));
      // Halo light, the same for all electrons: white-cyan head and cyan glow, violet trail
      // (on pearl: deep violet head, deep cyan trail, glow in normal blending, more
      // discreet). The author reads on the line, heat on its color.
      const P = paletteScene();
      // what enters and leaves a thread where there is a guest: in amber.
      const key = `${P.version}|${k ? 't' : 'h'}|${x.invite ? 'i' : ''}`;
      if (heart.userData.col !== key) {
        heart.userData.col = key;
        const E = x.invite ? P.invite.electron : P.electron;
        heart.material.color.set(k ? E.trainee : E.tete);
        halo.material.color.set(k ? E.trainee : E.lueur);
        const b = mix(graph.V);
        if (halo.material.blending !== b) { halo.material.blending = b; halo.material.needsUpdate = true; }
      }
      heart.material.opacity = asp.opaciteCoeur;
      halo.material.opacity = asp.opaciteHalo * (P.additif ? 1 : 0.35);
      heart.visible = halo.visible = true;
    });
  }
  for (; i < tracking.pool.length; i++) tracking.pool[i].coeur.visible = tracking.pool[i].halo.visible = false;
}
