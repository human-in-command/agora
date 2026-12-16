/*
 * Odea v2 — the user's interface, departure-pure.js: leaving a thread with a reason, and the
 * visible departure (the user said that when an agent leaves on its own, one must understand
 * why).
 *
 * - The reason is mandatory, 200 characters at most (`validCause`, `reasonCounter`): POST
 *   /api/v3/ui/threads/{id}/leave `{raison}`; without it the server answers 422
 *   `raison_requise`.
 * - A voluntary departure is a message `event: "depart"`, `event_data: {qui: {handle, nom,
 *   role, color_slot, color_hex}, raison, auto: false}` (`departureOf`; `color_hex` is the free
 *   color of the repository); automatic departures (session ended, handoff) keep their
 *   system line (`auto: true`). An older departure (`retrait` with `quitte`, without a
 *   reason) keeps its system line: nothing is reinterpreted.
 * - Previews: a "For You" excerpt that carries `event`/`event_data`, the line of a thread
 *   that carries `dernier_depart: {qui, raison, le}`.
 *
 * Pure logic (neither DOM nor network; only imports pure modules): unit tests in
 * tests/front/depart-534.test.mjs.
 */

// @ts-check

/**
 * Who leaves, as served in the `depart` event data.
 * @typedef {object} DepartureWho
 * @property {string} [handle]
 * @property {string} [nom]
 * @property {string} [role]
 * @property {string} [code]
 * @property {string} [repo]
 * @property {number} [color_slot]
 * @property {string} [color_hex]
 */

/**
 * A voluntary departure carried by a message (`departureOf`).
 * @typedef {object} Departure
 * @property {string} nom
 * @property {string|null} raison
 * @property {string|null} le
 * @property {number|null} slot
 * @property {string|null} hex
 * @property {DepartureWho} qui
 */

/**
 * The reason typed and checked: trimmed, its length, what remains of the 200.
 * @typedef {object} CauseCheck
 * @property {boolean} ok
 * @property {string} texte
 * @property {number} longueur
 * @property {number} reste
 */

import { repoBase, freeColor, LIGHT_BACKGROUNDS, DARK_BACKGROUNDS, shades } from './tints-pure.js';
import { displayName } from './sessions-pure.js';
import { tp } from './i18n-pure.js';

/** The reason of a departure: 200 characters at most. */
export const CAUSE_MAX = 200;

/**
 * The reason typed: `{ok, texte, longueur, reste}`, trimmed; empty or beyond 200 characters,
 * refused.
 */
/** @param {string|null|undefined} raw @returns {CauseCheck} */
export function validCause(raw) {
  const text = String(raw || '').trim();
  const length = text.length;
  return { ok: length > 0 && length <= CAUSE_MAX, texte: text, longueur: length, reste: CAUSE_MAX - length };
}

/** The counter under the field: "12 / 200". */
/** @param {string|null|undefined} raw @returns {string} */
export function reasonCounter(raw) {
  return `${validCause(raw).longueur} / ${CAUSE_MAX}`;
}

/**
 * The name of whoever leaves: `nom` (said by the server), else their role, else "repository
 * · code", else the short handle.
 */
/** @param {DepartureWho|null|undefined} who @returns {string} */
function nameOf(who) {
  const q = who || {};
  return q.nom || displayName(q.role, q.code, q.repo) || String(q.handle || tp('depart.a_session')).split('@')[0];
}

/**
 * The voluntary departure carried by a message (or a preview excerpt): `{nom, raison, le,
 * slot, hex, qui}`, or null (not a departure, or an automatic departure whose system line
 * stays). `kind` is not read.
 */
/** @param {{event?: string, event_data?: {auto?: boolean, qui?: DepartureWho, raison?: string}, created_at?: string}|null|undefined} m @returns {Departure|null} */
export function departureOf(m) {
  if (!m || m.event !== 'left') return null;
  const d = m.event_data || {};
  if (d.auto) return null;   // automatic departure: its system line stays
  const who = d.qui || {};
  return { nom: nameOf(who), raison: d.raison || null, le: m.created_at || null,
    slot: who.color_slot ?? null, hex: freeColor(who.color_hex), qui: who };
}

/** "X a quitté le fil — raison : …" (without a reason: "X a quitté le fil"). */
/** @param {Departure|null|undefined} dep @returns {string} */
export function departureText(dep) {
  if (!dep) return '';
  return dep.raison ? tp('depart.left_reason', { nom: dep.nom, raison: dep.raison }) : tp('depart.left', { nom: dep.nom });
}

/**
 * The color of whoever leaves, from their repository's slot (the one of the Network view),
 * or its free color (which wins): the first shade of each theme, which holds 4.5:1 on its
 * backgrounds: `{sombre, clair}`; null without either.
 */
/** @param {number|null|undefined} slot @param {string|null} [hex] @returns {{sombre: string, clair: string}|null} */
export function startColor(slot, hex = null) {
  const n = slot === null || slot === undefined || !Number.isFinite(Number(slot)) ? null : Number(slot);
  const base = repoBase({ slot: Number.isInteger(n) ? n : null, hex });
  if (!base) return null;
  return { sombre: shades(base, 1, DARK_BACKGROUNDS)[0], clair: shades(base, 1, LIGHT_BACKGROUNDS)[0] };
}
