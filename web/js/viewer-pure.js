// @ts-check
/*
 * Odea v2 — viewer-pure.js: seeing an attached image full screen. The rules, without
 * DOM or network: the list of images of a thread and navigation, zoom bounds, zoom around a
 * point (wheel, pinch, double tap), panning limited to the image, the decision of a swipe
 * gesture. Point coordinates are relative to the center of the view, except `isInImage`
 * (relative to its top-left corner). Image state: { z, x, y }, zoom and offset of its center
 * from the center of the view. Testable by node alone (tests/front/visionneuse.test.mjs).
 */

import { tp } from './i18n-pure.js';
export const ZOOM_MAX = 6;
/** The zoom of a double tap (or double click). */
export const ZOOM_DOUBLE = 2.5;
/**
 * The zoom floor, relative to the fitted image (100% = fitted): "−" goes below fitted: a
 * small image enlarged to fill the screen gets back its real size (50% of a 2× enlargement)
 * and can shrink down to a quarter of fitted.
 */
export const ZOOM_MIN = 0.25;
/** A small image is enlarged up to twice its size, no more. */
const ENLARGED_MAX = 2;
const IMAGE = /^image\/(png|jpeg|gif|webp)$/;

// -- the list and navigation -------------------------------------------------------------

function order(a, b) {
  return (Date.parse(a.created_at) || 0) - (Date.parse(b.created_at) || 0) || a.id - b.id;
}

/**
 * The known images of a thread: `anciennes` completed by `nouvelles`, one per id (an image
 * seen again completes the old one without erasing its fields), from oldest to most recent.
 * Only images get in. Returns a new list.
 */
export function mergeImages(olderOnes, newEntries) {
  const par = new Map();
  for (const p of [...(olderOnes || []), ...(newEntries || [])]) {
    if (!p || !IMAGE.test(p.type || '')) continue;
    const seen = par.get(p.id) || {};
    const x = { ...seen };
    for (const [k, v] of Object.entries(p)) if (v !== undefined && v !== null) x[k] = v;
    par.set(p.id, x);
  }
  return [...par.values()].sort(order);
}

export function indexById(list, id) {
  return (list || []).findIndex((p) => p.id === id);
}

/**
 * The neighboring place (`sens` 1: next, -1: previous), null at the edge: the list does not
 * loop.
 */
export function neighbor(i, n, direction) {
  const j = i + direction;
  return i >= 0 && j >= 0 && j < n ? j : null;
}

/** "2 / 5"; nothing for a single image. */
export function counter(i, n) {
  return i >= 0 && n > 1 ? `${i + 1} / ${n}` : '';
}

/**
 * The counter of a deck: "block 3 / 7", followed by the title of the next one, the one
 * reached with "next". Nothing for a single image, like `compteur`.
 */
export function deckCounter(i, n, following) {
  if (!(i >= 0) || !(n > 1)) return '';
  const t = tp('visio.deck_counter', { i: i + 1, n });
  const s = following ? imageTitle(following).trim() : '';
  return s ? tp('visio.deck_next', { t, s }) : t;
}

/** Name · author · date, without gaps. */
export function caption(p, author, whenAt) {
  return [p && p.name, author, whenAt].filter(Boolean).join(' · ');
}

/**
 * The title of an image: the caption of its block when it comes from a document, else its
 * file name.
 */
export function imageTitle(p) {
  return (p && (p.titre || p.name)) || '';
}

/**
 * "Reply on this image" only makes sense if the message carrying it is known.
 */
export function answerPossible(p) {
  return !!(p && p.message_id);
}

// -- zoom ------------------------------------------------------------------------------

/**
 * The maximal zoom of an image: at least 2 times its real size, never less than ZOOM_MAX.
 * Zoom is relative to the fitted image, whose scale to the real image is `taille.w / nw`: a
 * 3644 px board on a 390 px screen (scale ≈ 0.107) goes up to ≈ 18.7.
 */
export function zoomMax(size, nw) {
  if (!size || !(size.w > 0) || !(nw > 0)) return ZOOM_MAX;
  return Math.max(ZOOM_MAX, (2 * nw) / size.w);
}

/** Zoom brought between ZOOM_MIN and `max` (ZOOM_MAX without precision). */
export function clamp(z, max = ZOOM_MAX) {
  if (!(z >= ZOOM_MIN)) return ZOOM_MIN;
  return z > max ? max : z;
}

/**
 * Double tap: toggles between fitted and enlarged (from any other zoom, including below
 * 100%, back to fitted). Never exceeds `max`.
 */
export function toggleZoom(z, max = ZOOM_MAX) {
  return Math.abs(z - 1) <= 0.05 ? Math.min(ZOOM_DOUBLE, max) : 1;
}

/**
 * The zoom after a wheel notch: upward enlarges. `mode`: that of `WheelEvent.deltaMode` (0
 * pixels, 1 lines, 2 pages).
 */
export function wheelZoom(z, deltaY, mode, max = ZOOM_MAX) {
  const k = mode === 1 ? 0.05 : mode === 2 ? 0.5 : 0.0015;
  return clamp(z * Math.exp(-deltaY * k), max);
}

// -- size and panning ----------------------------------------------------------------

/**
 * The size of the image fitted to the view (ratio kept), with its maximal zoom (`max`, see
 * zoomMax).
 */
export function fittedSize(nw, nh, vw, vh) {
  if (!(nw > 0) || !(nh > 0)) return { w: vw, h: vh, max: ZOOM_MAX };
  const k = Math.min(vw / nw, vh / nh, ENLARGED_MAX);
  const t = { w: nw * k, h: nh * k };
  return { ...t, max: zoomMax(t, nw) };
}

function bound(v, max) {
  return v > max ? max : v < -max ? -max : v;
}

/**
 * Bounded zoom, offset brought back so the image does not leave the view: on an axis where
 * it fits entirely, it stays centered.
 */
export function limitTo(e, size, view) {
  const z = clamp(e.z, size.max);
  const mx = Math.max(0, (size.w * z - view.w) / 2);
  const my = Math.max(0, (size.h * z - view.h) / 2);
  return { z, x: bound(e.x, mx) + 0, y: bound(e.y, my) + 0 };
}

/** Goes to zoom `z1` keeping the point `foyer` of the image fixed. */
export function zoomAround(e, z1, focusPoint, size, view) {
  const z = clamp(z1, size.max);
  const r = z / e.z;
  return limitTo({ z, x: focusPoint.x - (focusPoint.x - e.x) * r, y: focusPoint.y - (focusPoint.y - e.y) * r },
    size, view);
}

export function distance(a, b) { return Math.hypot(a.x - b.x, a.y - b.y); }
export function middle(a, b) { return { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2 }; }

/**
 * Two-finger pinch. `dep`: the state at the start of the gesture ({ z, x, y }), `d` the
 * distance and `m` the midpoint of the fingers then; `d1`, `m1`: now. The point of the image
 * under the starting midpoint follows the current midpoint.
 */
export function pinch(dep, d1, m1, size, view) {
  const z = clamp(dep.z * (dep.d > 0 ? d1 / dep.d : 1), size.max);
  const r = z / dep.z;
  return limitTo({ z, x: m1.x - (dep.m.x - dep.x) * r, y: m1.y - (dep.m.y - dep.y) * r },
    size, view);
}

// -- gestures ------------------------------------------------------------------------------

/** Two taps close enough in time and space. */
export function doubleTap(before, after, ms = 350, px = 30) {
  return !!before && after.t - before.t <= ms && Math.hypot(after.x - before.x, after.y - before.y) <= px;
}

/**
 * What a finger released on the fitted image does, after sliding by (dx, dy): 'fermer'
 * (downward), 'suivant' (left), 'precedent' (right) or 'rien'. The dominant direction wins.
 */
export function decision(dx, dy, view) {
  const sx = Math.max(60, view.w * 0.18);
  const sy = Math.max(80, view.h * 0.12);
  if (dy > sy && dy > Math.abs(dx) * 1.2) return 'fermer';
  if (Math.abs(dx) > sx && Math.abs(dx) > Math.abs(dy) * 1.2) return dx < 0 ? 'suivant' : 'precedent';
  return 'rien';
}

/**
 * Does point `p` (relative to the top-left corner of the view) fall on the image? Otherwise
 * a click closes.
 */
export function isInImage(p, e, size, view) {
  const halfWidth = (size.w * e.z) / 2;
  const halfH = (size.h * e.z) / 2;
  const cx = view.w / 2 + e.x;
  const cy = view.h / 2 + e.y;
  return Math.abs(p.x - cx) <= halfWidth && Math.abs(p.y - cy) <= halfH;
}

// -- margins and panel of a deck ---------------------------------------------------------

/**
 * The margin around the fitted image: the image no longer touches the edge of the stage, so
 * a capture of Odea is not confused with the application. With a mouse on a wide screen,
 * arrows live left and right: the margin makes room for them; with a finger, a short margin.
 */
export function margins(mouse) {
  return mouse ? { x: 76, y: 20 } : { x: 12, y: 12 };
}

/** The size of the fitted image within the view minus its margins. */
export function sizeWithMargins(nw, nh, vw, vh, m) {
  return fittedSize(nw, nh, Math.max(1, vw - 2 * m.x), Math.max(1, vh - 2 * m.y));
}

/**
 * What the panel shows of block `blockId`: `section`: the title and text of the live section
 * where it is (or itself, if it is a section), null outside a section; `remarques`: those
 * already written on this block, from oldest to most recent. `blocs`: the blocks of the deck
 * in their order; `remarques`: those of the document (`{ id, block, body, author, created_at
 * }`).
 */
export function blockContext(blocks, remarks, blockId) {
  let section = null;
  for (const b of blocks || []) {
    if (!b) continue;
    if (b.type === 'section' && !b.archived) section = b;
    if (b.id === blockId) break;
  }
  const s = section ? {
    titre: (typeof section.heading === 'string' ? section.heading : '').trim(),
    texte: (typeof section.description === 'string' ? section.description : '').trim(),
  } : null;
  const rs = (remarks || []).filter((r) => r && r.block === blockId && String(r.body || '').trim())
    .sort((a, b) => (Date.parse(a.created_at) || 0) - (Date.parse(b.created_at) || 0) || (a.id || 0) - (b.id || 0));
  return { section: s && (s.titre || s.texte) ? s : null, remarques: rs };
}

// -- viewer choice shortcuts (G/R/E for default 3 choices, 1-4 for custom choices) -------

const DEFAULT_VIEWER_LETTERS = { kept: 'G', to_redo: 'R', discarded: 'E' };

/**
 * Whether `choices` is the canonical default 3-choice set (`kept`, `to_redo`, `discarded`).
 */
export function isDefaultChoiceSet(choices) {
  if (!Array.isArray(choices) || choices.length !== 3) return false;
  const keys = new Set(choices.map((c) => c && (c.cle || c.key)));
  return keys.size === 3 && keys.has('kept') && keys.has('to_redo') && keys.has('discarded');
}

/**
 * Keyboard shortcut label for a choice button in the viewer:
 * `G` / `R` / `E` for the default 3 choices, or `1`..`4` for custom choices.
 */
export function viewerChoiceShortcut(choice, index, allChoices) {
  const key = choice && (choice.cle || choice.key);
  if (isDefaultChoiceSet(allChoices) && DEFAULT_VIEWER_LETTERS[key]) {
    return DEFAULT_VIEWER_LETTERS[key];
  }
  return String(index + 1);
}

/**
 * Maps a keyboard key pressed in the viewer to a verdict action `{ statut }` or `null`:
 * - Default 3 choices: `G` -> `kept`, `R` -> `to_redo`, `E` -> `discarded` (digits `1`-`3` also work).
 * - Custom choices: digits `1`-`4` map to choice index; letter keys do not trigger custom verdicts.
 */
export function viewerKeyStroke(key, choices) {
  if (!Array.isArray(choices) || !choices.length) return null;
  const k = key && key.length === 1 ? key.toLowerCase() : '';
  if (/^[1-4]$/.test(k)) {
    const c = choices[Number(k) - 1];
    return c ? { statut: c.cle || c.key } : null;
  }
  if (isDefaultChoiceSet(choices)) {
    if (k === 'g') return { statut: 'kept' };
    if (k === 'r') return { statut: 'to_redo' };
    if (k === 'e') return { statut: 'discarded' };
  }
  return null;
}
