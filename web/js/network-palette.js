/*
 * Agora v2 — the user's interface, network-palette.js:
 * scene color palette read from `--scene-*` CSS tokens in `agora.css` (with Halo dark
 * fallbacks in `SCENE_FOLD`), repository/agent/human/guest/thread color resolvers, shared
 * scene constants (`SLOT_COLORS`, `HALO_K`, `STATE_THREAD`, `LINK_OP`, `REDUCED`), and
 * integer formatting (`fmtNum`).
 *
 * Leaf module: never imports `network.js`, `network-scene.js` or sibling `network-*.js`
 * modules.
 */

import { formatInteger } from './formats-pure.js';
import { freeColor, SLOT_COLORS, sceneTint } from './tints-pure.js';
import { waveDrawing } from './network-waves-pure.js';

export { SLOT_COLORS };

export const REDUCED = window.matchMedia('(prefers-reduced-motion: reduce)').matches;
export const HALO_K = 1.75; // halo radius of a ball, in radii

// -- the scene palette, read from CSS tokens -----------------------------------------------
//
// No more hard-coded scene color: like the rest of the theme, the scene reads its colors in
// agora.css (`--scene-*`, one set per theme: `:root` for Halo dark, `[data-theme="clair"]`
// for Halo light). Lazy read, kept until the theme changes (`forgetPalette`, on
// `agora:theme`). Fallback of each token: the Halo dark value, so that a missing sheet does
// not leave the scene without color.
const SCENE_FOLD = {
  fond: '#03050b', brume: '0.0011',
  'aurore-1': 'rgba(96,110,255,.17)', 'aurore-2': 'rgba(40,190,255,.10)', 'aurore-3': 'rgba(60,70,220,.11)',
  'depot-0': '#79afff', 'depot-1': '#fc8c45', 'depot-2': '#1acaa4',
  'depot-3': '#c194ff', 'depot-4': '#18c1e8', 'depot-5': '#fa7fb3',
  'depot-6': '#90c045', 'depot-7': '#ff8482', 'depot-8': '#e586de', 'depot-9': '#d3a813',
  'depot-10': '#18c6c6', 'depot-11': '#97a7fd', 'depot-12': '#5bc971', 'depot-13': '#ed990e',
  gris: '#5a6592', 'session-eteinte': '#3d4874', vif: '#ffffff', 'vif-part': '0.3',
  'chaleur-0': '#232b4e', 'chaleur-1': '#4257c8', 'chaleur-2': '#8f9bff',
  'chaleur-3': '#3fd9ff', 'chaleur-4': '#9af3ff',
  'fil-actif': '#3fd9ff', 'fil-actif-coeur': '#8f9bff', 'fil-pause': '#6470c0', 'fil-eteint': '#3a4468',
  'humain-coeur': '#fff3e4', 'humain-1': '#8f9bff', 'humain-2': '#3fd9ff', 'humain-maille': '#c3ccff',
  'electron-tete': '#e8fbff', 'electron-lueur': '#3fd9ff', 'electron-trainee': '#8f9bff',
  'invite-coeur': '#fff1cc', 'invite-1': '#ffb020', 'invite-2': '#ff7a1a',
  'invite-electron-tete': '#fff4d6', 'invite-electron-lueur': '#ffb020', 'invite-electron-trainee': '#ff7a1a',
  voisin: '#b1b8ff', hors: '#141a30', equipe: '#8f9bff',
  lueur: '0.6 0.35 0.45', melange: 'additif', 'trait-vif': '0.6', 'trait-eteint': '0.28',
  'trait-chaud': '0.35',
  wave: '#cfe0ff', 'wave-sides': '0', 'wave-stroke': '1.2', 'wave-dashes': '0 1', 'wave-fill': '0.38',
  'compte-claude': '#f0936a', 'compte-glm': '#6f9bff', 'compte-groupe': '#c9d36a', 'compte-autre': '#9aa0c4',
  'compte-openai': '#e07ad8', 'compte-google': '#4fd1a5',
};

let colorPalette = null;
let paletteVersion = 0;

/** The scene palette (frozen object until the next `forgetPalette`). */
export function paletteScene() {
  if (colorPalette) return colorPalette;
  let cs = null;
  try { cs = getComputedStyle(document.documentElement); } catch (e) { /* outside the browser */ }
  const v = (k) => ((cs && cs.getPropertyValue(`--scene-${k}`).trim()) || SCENE_FOLD[k]);
  const numbers = (k) => v(k).split(/\s+/).map(Number).filter(Number.isFinite);
  const gleam = numbers('lueur');
  colorPalette = {
    version: ++paletteVersion,
    clair: document.documentElement.dataset.theme === 'clair',
    editorial: document.documentElement.dataset.palette === 'editorial',
    fond: v('fond'), brume: Number(v('brume')) || 0,
    aurore: [v('aurore-1'), v('aurore-2'), v('aurore-3')],
    depots: SLOT_COLORS.map((_, i) => v(`depot-${i}`)),
    gris: v('gris'), sessionEteinte: v('session-eteinte'),
    // what is open and silent: the muted text of the page, legible on its ground in every theme
    repos: (cs && cs.getPropertyValue('--muted').trim()) || SCENE_FOLD['compte-autre'],
    vif: v('vif'), vifPart: Number(v('vif-part')) || 0,
    chaleur: [0, 1, 2, 3, 4].map((i) => v(`chaleur-${i}`)),
    fil: { actif: v('fil-actif'), coeur: v('fil-actif-coeur'), pause: v('fil-pause'), eteint: v('fil-eteint') },
    humain: { coeur: v('humain-coeur'), de: v('humain-1'), a: v('humain-2'), maille: v('humain-maille') },
    electron: { tete: v('electron-tete'), lueur: v('electron-lueur'), trainee: v('electron-trainee') },
    // the gateway guest and its electrons, in amber.
    invite: { coeur: v('invite-coeur'), de: v('invite-1'), a: v('invite-2'), maille: v('invite-1'),
      electron: { tete: v('invite-electron-tete'), lueur: v('invite-electron-lueur'),
        trainee: v('invite-electron-trainee') } },
    // the guest whose access is closed: pale.
    inviteClos: { coeur: v('session-eteinte'), de: v('session-eteinte'), a: v('gris'),
      maille: v('session-eteinte') },
    voisin: v('voisin'), hors: v('hors'), equipe: v('equipe'),
    // "0": no glow (light theme: bloom would whiten the pearl background)
    lueur: gleam.length === 3 && gleam[0] > 0 ? gleam : null,
    additif: v('melange') === 'additif',
    trait: { vif: Number(v('trait-vif')), eteint: Number(v('trait-eteint')), chaud: Number(v('trait-chaud')) },
    // the waves at the foot of a session (its level): their color and their drawing.
    wave: waveDrawing({ color: v('wave'), sides: Number(v('wave-sides')), stroke: Number(v('wave-stroke')),
      dashes: numbers('wave-dashes'), fill: Number(v('wave-fill')) }),
    // the color of a session's ring, that of its account.
    comptes: { claude: v('compte-claude'), glm: v('compte-glm'), groupe: v('compte-groupe'),
      openai: v('compte-openai'), google: v('compte-google'), autre: v('compte-autre') },
  };
  return colorPalette;
}

/** The theme changed: the palette will be reread at next use. */
export function forgetPalette() { colorPalette = null; }

/**
 * The color of a palette slot in the scene: modulo the palette size (a slot set beyond comes
 * back into the colors), grey without a slot. The color comes from the theme token
 * `--scene-depot-<slot>`: one slot, two variants (light on ink, darkened on pearl).
 */
export function repoSlot(slot) {
  const P = paletteScene();
  if (slot === null || slot === undefined) return P.gris;
  return P.depots[slot % P.depots.length] || P.gris;
}

/**
 * The color of a repository in the scene: its free color, adjusted to the theme backgrounds
 * (the darkened variant in light, like a slot token), else that of its slot.
 */
export function repoColor(slot, hex) {
  return freeColor(hex) ? sceneTint(hex, paletteScene().clair) : repoSlot(slot);
}

/**
 * Color of a human in the scene: the human is light: warm white core, ring in a violet ->
 * cyan gradient (like their bubbles in threads).
 */
export function colorsHuman(n) {
  const P = paletteScene();
  // a guest, in amber; their access closed (revoked, expired), pale: still seen while the
  // period covers their messages, like an ended session.
  if (n && n.invite) return openGuest(n) ? P.invite : P.inviteClos;
  return P.humain;
}

/**
 * is this guest's gateway active? (the node carries their line of `window.invites` in
 * `humain`).
 */
export function openGuest(n) {
  return !!(n && n.invite && (n.humain || {}).active);
}

export function agentColor(s) {
  return repoColor(s && s.color_slot, s && s.color_hex);
}

// The state of a thread, 3 notches: the thresholds of its liveliness (`threadLiveliness`,
// `network-pure.LIVELINESS`). active = crystal of light (cyan edges, violet heart), paused =
// tarnished violet, off = grey; colors come from the palette (`colorsThread`), sparkle and
// fill follow liveliness (`network-pure.threadDressing`), STATE_THREAD only keeps the target radii.
export const STATE_THREAD = {
  actif: { rCible: 0 },
  pause: { rCible: 75 },
  eteint: { rCible: 160 },
};

/** Edges and heart of a thread according to its state; an open one stays legible when silent. */
export function colorsThread(state, closed = false) {
  const f = paletteScene().fil;
  if (state === 'eteint' && !closed) return { aretes: paletteScene().repos, coeur: paletteScene().repos };
  if (state === 'actif') return { aretes: f.actif, coeur: f.coeur };
  if (state === 'pause') return { aretes: f.pause, coeur: f.pause };
  return { aretes: f.eteint, coeur: f.eteint };
}

/**
 * Line opacity according to the thread state (tokens `--scene-trait-*`: fuller on pearl,
 * where a 55% line gets lost).
 */
export const LINK_OP = {
  get vif() { return paletteScene().trait.vif; },
  get eteint() { return paletteScene().trait.eteint; },
};

export function fmtNum(n) { return formatInteger(n); }
