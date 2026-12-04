// The code gateway seen from the thread: the texts, without DOM.

import { tp } from './i18n-pure.js';
export const DURATIONS = [
  { h: 1, get libelle() { return tp('pass.dur_1h'); } },
  { h: 4, get libelle() { return tp('pass.dur_4h'); } },
  { h: 24, get libelle() { return tp('pass.dur_24h'); } },
  { h: 72, get libelle() { return tp('pass.dur_3d'); } },
  { h: 168, get libelle() { return tp('pass.dur_7d'); } },
];
export const DEFAULT_DURATION = 24;

const STATES = { to_activate: 'pass.st_pending', active: 'pass.st_active', expired: 'pass.st_expired', revoked: 'pass.st_revoked' };

/** The state in words ("code to pass on", "entered", …). */
export function stateLabel(p) {
  const k = STATES[p && p.state];
  return k ? tp(k) : '—';
}

/** The date line of a gateway: what matters according to its state. */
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
 * The actions allowed according to the state: revoke while it is valid, otherwise make
 * another code for the same guest (or if they have lost access).
 */
export function actionsList(p) {
  if (!p) return [];
  // The short message is sent (code, entry link, link to the guide served by Agora); the
  // full documentation stays unfoldable on the card.
  if (p.state === 'to_activate') return ['copier_envoi', 'copier_code', 'revoquer'];
  if (p.state === 'active') return ['prolonger', 'revoquer', 'rearmer'];   // active: extend, revoke or rearm
  return ['rearmer'];
}

/** A guest name acceptable on the interface side (the server decides). */
export function validName(name) {
  const n = String(name || '').trim().replace(/\s+/g, ' ');
  return n.length >= 2 && n.length <= 40;
}
