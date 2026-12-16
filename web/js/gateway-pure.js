// The code gateway seen from the thread: the texts, without DOM.

// @ts-check

/**
 * A gateway (pass code) of a thread, as served: its state and the lines the card reads.
 * @typedef {object} GatewayRow
 * @property {string} [state]
 * @property {string|null} [expires_on]
 * @property {string|null} [activated_at]
 * @property {string|null} [seen_on]
 * @property {string|null} [revoked_on]
 * @property {string|null} [revoked_by]
 */

/**
 * Formats an ISO instant for the card ("12/11 09:00"), '' when missing.
 * @typedef {(iso: string|null|undefined) => string} GatewayDateFmt
 */

import { tp } from './i18n-pure.js';
export const DURATIONS = [
  { h: 1, get libelle() { return tp('pass.dur_1h'); } },
  { h: 4, get libelle() { return tp('pass.dur_4h'); } },
  { h: 24, get libelle() { return tp('pass.dur_24h'); } },
  { h: 72, get libelle() { return tp('pass.dur_3d'); } },
  { h: 168, get libelle() { return tp('pass.dur_7d'); } },
  { h: 720, get libelle() { return tp('pass.dur_30d'); } },
  { h: 2160, get libelle() { return tp('pass.dur_90d'); } },
  { h: 8760, get libelle() { return tp('pass.dur_365d'); } },
];
export const DEFAULT_DURATION = 24;

export const PERMISSIONS = [
  { key: 'read_write', get label() { return tp('pass.perm_read_write'); } },
  { key: 'read_only', get label() { return tp('pass.perm_read_only'); } },
  { key: 'write_only', get label() { return tp('pass.perm_write_only'); } },
  { key: 'read_ask', get label() { return tp('pass.perm_read_ask'); } },
];
export const DEFAULT_PERMISSION = 'read_write';

const PERM_KEYS = {
  read_write: 'pass.perm_read_write',
  read_only: 'pass.perm_read_only',
  write_only: 'pass.perm_write_only',
  read_ask: 'pass.perm_read_ask',
};

/** Normalizes a gateway permission mode, defaulting to read_write. */
/** @param {string|null|undefined} raw @returns {string} */
export function normalizePermissions(raw) {
  const k = String(raw || '').trim().toLowerCase();
  return PERM_KEYS[k] ? k : DEFAULT_PERMISSION;
}

/** Returns the localized human-readable label for a gateway permission mode. */
/** @param {string|null|undefined} raw @returns {string} */
export function permissionLabel(raw) {
  return tp(PERM_KEYS[normalizePermissions(raw)]);
}

const STATES = { to_activate: 'pass.st_pending', active: 'pass.st_active', expired: 'pass.st_expired', revoked: 'pass.st_revoked' };

/** The state in words ("code to pass on", "entered", …). */
/** @param {GatewayRow|null|undefined} p @returns {string} */
export function stateLabel(p) {
  const k = STATES[p && p.state];
  return k ? tp(k) : '—';
}

/** The date line of a gateway: what matters according to its state. */
/** @param {GatewayRow|null|undefined} p @param {GatewayDateFmt} fmt @returns {string} */
export function datesLine(p, fmt) {
  if (!p) return '';
  const f = (iso) => (iso ? fmt(iso) : '');
  if (p.state === 'to_activate') return tp('pass.valid_until', { d: f(p.expires_on) });
  if (p.state === 'active') {
    return [tp('pass.joined_on', { d: f(p.activated_at) }), p.seen_on ? tp('pass.seen_at', { d: f(p.seen_on) }) : null,
      tp('pass.until', { d: f(p.expires_on) })].filter(Boolean).join(' · ');
  }
  if (p.state === 'revoked') return p.revoked_by
    ? tp('pass.revoked_by', { d: f(p.revoked_on), par: p.revoked_by })
    : tp('pass.revoked_on', { d: f(p.revoked_on) });
  return tp('pass.expired_on', { d: f(p.expires_on) });
}

/**
 * The actions allowed according to the state: revoke while valid, extend while active or
 * expired, or make another code for the same guest (e.g. if revoked or access was lost).
 */
/** @param {GatewayRow|null|undefined} p @returns {string[]} */
export function actionsList(p) {
  if (!p) return [];
  // The short message is sent (code, entry link, link to the guide served by Odea); the
  // full documentation stays unfoldable on the card.
  if (p.state === 'to_activate') return ['copier_envoi', 'copier_code', 'revoquer'];
  if (p.state === 'active') return ['prolonger', 'revoquer', 'rearmer'];   // active: extend, revoke or rearm
  if (p.state === 'expired') return ['prolonger', 'rearmer'];              // expired: extend in place or rearm
  return ['rearmer'];
}

/** A guest name acceptable on the interface side (the server decides). */
/** @param {string|null|undefined} name @returns {boolean} */
export function validName(name) {
  const n = String(name || '').trim().replace(/\s+/g, ' ');
  return n.length >= 2 && n.length <= 40;
}

/** Splits gateways into active (usable or pending activation) and history (expired or revoked). */
/** @param {GatewayRow[]|null|undefined} gateways @returns {{active: GatewayRow[], history: GatewayRow[]}} */
export function partitionGateways(gateways) {
  const active = [];
  const history = [];
  for (const g of gateways || []) {
    if (!g) continue;
    if (g.state === 'revoked' || g.state === 'expired') history.push(g);
    else active.push(g);
  }
  return { active, history };
}
