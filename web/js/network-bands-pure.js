/*
 * Odea v2 — network-bands-pure.js:
 * the two name bands of a session icon of the Network view, decided here, drawn by
 * `network-bands.js` (sprites) and `network-style.js` (painters): below the head, the
 * machine as a plinth; above it, the subscription as a lintel. Always the subscription,
 * never the model: a Vibe session running a GLM model draws "Mistral", the account it
 * runs on. A single-vendor tool that already says its subscription (Claude Code, Codex,
 * Gemini, ZCode, Cursor — a sheet entry without `compte`) keeps no lintel when the
 * session runs on that subscription; the same model behind OpenCode keeps its band.
 *
 * The subscription color is a scene token: a repository slot (`depot-<n>`, >= 4.5:1 on
 * every ground in both themes, re-tinted by every palette), the tint of its account
 * (`compte-<x>`), or the neutral account color. "Mistral" takes the free slot depot-10.
 *
 * Pure: zero DOM, unit-tested (tests/front/reseau-bandeaux-955.test.mjs).
 */

// @ts-check

import { OUTILS, providerName } from './outils.js';
import { canonicalAccountName } from './account-quota-pure.js';
import { machineOf } from './network-pure.js';

/** The tint of a subscription, by provider key (`depot-<n>` slot, `compte-<x>`, else neutral). */
export const TINTS = {
  openrouter: 'depot-4',
  kilo: 'depot-9',
  requesty: 'depot-3',
  opencode: 'depot-2',
  zai: 'depot-0',
  anthropic: 'depot-1',
  google: 'depot-12',
  cursor: 'depot-11',
  deepseek: 'depot-5',
  mistral: 'depot-10',
};
const NEUTRAL = 'compte-autre';
// the providers that run on the machine itself: the server says local
export const LOCAL = {
  'local': 'Local', 'local-llm': 'Local', 'ollama': 'Ollama', 'lmstudio': 'LM Studio',
  'lm-studio': 'LM Studio', 'vllm': 'vLLM', 'llamacpp': 'llama.cpp',
};
const LOCAL_TINT = 'depot-6';
// the multi-provider tool that must never fall back to a guessed account (agent-address-pure)
const NEVER_GUESS = new Set(['opencode']);

/** @param {string|null|undefined} v @returns {string} */
function clean(v) { return typeof v === 'string' ? v.trim().toLowerCase() : ''; }

/**
 * The sheet entry that speaks for a tool id, through its family when the id itself is
 * quiet (`cursor` says what `cursor-ide` says).
 * @param {string} toolKey
 * @returns {{fournisseur?: string, compte?: string}}
 */
function sheetOf(toolKey) {
  const f = OUTILS[toolKey] || null;
  if (!f) return {};
  if (f.fournisseur || f.compte !== undefined) return f;
  const same = (o) => (f.famille && o.famille === f.famille) || (f.icone && o.icone === f.icone);
  const sibling = Object.values(OUTILS).find((o) => same(o) && (o.fournisseur || o.compte !== undefined));
  return sibling ? { fournisseur: sibling.fournisseur, compte: sibling.compte } : {};
}

/**
 * The subscription band of a session: `{ text, tint }`, or null when the tool already
 * says it (single-vendor tool running on its own subscription). The provider decides —
 * the short name is that of the subscriptions ribbon (`canonicalAccountName`), never the
 * account label: the label only names a local account. A tool without account info falls
 * back to its vendor, except a multi-provider tool, which shows "?". The model never
 * decides: a Vibe session on a GLM model draws "Mistral".
 * @param {object} s the session (`provider`, `account_label`, `tool_account_label`)
 * @param {string} toolKey the tool id of the session (`agent_type`)
 * @returns {{text: string, tint: string}|null}
 */
export function subscriptionOf(s, toolKey) {
  const provider = clean(s && s.provider);
  const tool = sheetOf(toolKey);
  const own = clean(tool.fournisseur);
  let key = provider === 'lm-studio' ? 'lmstudio' : provider;
  if (!key && !NEVER_GUESS.has(toolKey)) key = own;   // the tool runs on its vendor's account
  if (!key) return { text: '?', tint: NEUTRAL };     // no account known: not the machine
  const local = Object.hasOwn(LOCAL, key);
  if (!local && providerName(key) === key) return { text: '?', tint: NEUTRAL };   // unknown
  // a single-vendor tool running on its own subscription says it by its icon alone
  if (tool.compte === undefined && key === own) return null;
  // the ribbon's short name; the account label only names a local account
  const label = String((s && (s.account_label || s.tool_account_label)) || '').trim();
  const account = local
    ? { provider: key, label: label || LOCAL[key], type: 'local' }
    : { provider: key, label };
  return { text: canonicalAccountName(account, []) || '?', tint: local ? LOCAL_TINT : TINTS[key] || NEUTRAL };
}

/**
 * The two bands of a session: `lintel` the subscription (null when the tool says it),
 * `plinth` the machine of its handle ("?" without one).
 * @param {object} s @param {string} toolKey
 * @returns {{lintel: {text: string, tint: string}|null, plinth: {text: string}}}
 */
export function bandsOf(s, toolKey) {
  const machine = machineOf(s && s.agent_handle);
  return {
    lintel: subscriptionOf(s, toolKey),
    plinth: { text: machine || '?' },
  };
}

/**
 * The color of a band tint in the scene palette: its token key — `depot-<n>` picks the
 * slot, `compte-<x>` the account color, anything else the neutral account color.
 * @param {{depots: string[], comptes: object}} P @param {string} tint @returns {string}
 */
export function bandTint(P, tint) {
  if (tint.startsWith('depot-')) return P.depots[Number(tint.slice(6))] || P.comptes.autre;
  if (tint.startsWith('compte-')) return P.comptes[tint.slice(7)] || P.comptes.autre;
  return P.comptes.autre;
}

// -- geometry --------------------------------------------------------------------------------
//
// Units: those of the head texture (icon canvas: 128 units, the hexagon head of the
// Clean rendering: apex at 58, shoulders at (±50.2, ±29)). HEAD_K converts a head unit
// to a multiple of the node radius r; the bands grow with the head (network-bands.js
// multiplies by r at each frame).

export const BANDS = {
  PXU: 4,                 // px of a band canvas per head unit
  APEX: 58, SX: 50.2, SY: 29,
  // the lintel: a plate resting on the roof, its underside following apex and shoulders
  LINTEL: { top: 94, chamfer: 10, margin: 18, min: 60.2, max: 104, textY: 74 },
  // the plinth: wider than the head, the bottom point of the head planted in it
  PLINTH: { top: -54, bottom: -78, chamfer: 12, margin: 20, min: 64.2, max: 108, textY: -66 },
  // from afar the names go: the lintel keeps the color of the subscription, the plinth a
  // line. The text is 0.36 of the radius tall: under `headPx` (the radius of the head in
  // px on screen) it is noise; `hysteresis` is the margin to come back near, so nothing
  // blinks at the limit.
  FAR: { headPx: 28, hysteresis: 2, lintel: { y: 62, w: 56, h: 10 }, plinth: { y: -62, w: 48, h: 7 } },
  HEAD_K: 2.5 / 128,      // a head unit, in multiples of the node radius r
};

/**
 * Whether the bands of a session show their names at this apparent size: the switch has
 * a small hysteresis (`prev` = the state of the previous frame), so a head sitting at the
 * limit does not blink.
 * @param {boolean|null} prev @param {number} headPx @returns {boolean}
 */
export function bandsFar(prev, headPx) {
  const threshold = BANDS.FAR.headPx + (prev ? BANDS.FAR.hysteresis : 0);
  return headPx < threshold;
}

/**
 * The radius the session labels count for a head wearing its bands: they sit above the
 * lintel (its canvas top, stroke included), never on it.
 */
export const LABEL_K = (BANDS.LINTEL.top + 3) * BANDS.HEAD_K;

/**
 * A name bounded to its band: never cut in its middle without a sign — past the width it
 * loses its end, marked "…". `measure(text)` gives the width in head units.
 * @param {string} text @param {number} maxUnits @param {(t: string) => number} measure
 * @returns {string}
 */
export function fitName(text, maxUnits, measure) {
  const t = String(text || '?');
  if (measure(t) <= maxUnits) return t;
  let cut = t.length - 1;
  while (cut > 1 && measure(`${t.slice(0, cut)}…`) > maxUnits) cut -= 1;
  return `${t.slice(0, cut)}…`;
}

/**
 * The lintel of a session: a plate resting on the roof of the head — its underside
 * follows the apex and the shoulders, its top is flat, its outer corners chamfered.
 * `wU`: the width of the name, in head units.
 * @param {number} wU
 */
export function lintelProfile(wU) {
  const B = BANDS.LINTEL;
  const half = Math.min(Math.max(B.min, wU / 2 + B.margin), B.max);
  const yMin = BANDS.SY - 3, yMax = B.top + 3;
  return {
    half, wU: half * 2 + 6, hU: yMax - yMin, yMin, yMax, textY: B.textY,
    anchorY: BANDS.APEX,   // the notch of the roof rides on the apex of the head
    cyFrac: (yMax - BANDS.APEX) / (yMax - yMin),
    points: [[-half + B.chamfer, B.top], [half - B.chamfer, B.top],
      [half, B.top - B.chamfer], [half, BANDS.SY], [BANDS.SX, BANDS.SY], [0, BANDS.APEX],
      [-BANDS.SX, BANDS.SY], [-half, BANDS.SY], [-half, B.top - B.chamfer]],
  };
}

/**
 * The plinth of a session: a plate wider than the head, its bottom point planted in it
 * (the plate starts above the point, at `top`).
 * @param {number} wU
 */
export function plinthProfile(wU) {
  const B = BANDS.PLINTH;
  const half = Math.min(Math.max(B.min, wU / 2 + B.margin), B.max);
  const yMin = B.bottom - 3, yMax = B.top + 3;
  return {
    half, wU: half * 2 + 6, hU: yMax - yMin, yMin, yMax, textY: B.textY,
    anchorY: B.top,         // the top of the plate, at its true height over the point
    cyFrac: (yMax - B.top) / (yMax - yMin),
    points: [[-half, B.top], [half, B.top], [half, B.bottom + B.chamfer],
      [half - B.chamfer, B.bottom], [-half + B.chamfer, B.bottom], [-half, B.bottom + B.chamfer]],
  };
}

/**
 * The band that replaces a name from afar (`kind` `'lintel'` or `'plinth'`): a small
 * bar — the lintel sits just above the apex, its bottom edge at `y`; the plinth just
 * below the point, its top edge at `y`.
 * @param {'lintel'|'plinth'} kind
 */
export function farProfile(kind) {
  const F = kind === 'lintel' ? BANDS.FAR.lintel : BANDS.FAR.plinth;
  return {
    wU: F.w + 4, hU: F.h + 4, anchorY: F.y,
    cyFrac: kind === 'lintel' ? 1 : 0,   // the edge resting against the head, at the anchor
  };
}
