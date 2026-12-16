/*
 * Odea v2 — the user's interface, secret-pure.js:
 * a secret entrusted to the agents of a thread (the user's choice): what sending refuses
 * before leaving, and the state shown under the message ("delivered to N sessions, erased",
 * "waiting for delivery"). The interface never displays the secret: the server returns it
 * nowhere.
 *
 * Pure logic (neither DOM nor network; imports only the translation, `tp` / `tn` of
 * i18n-pure.js): unit tests in tests/front/secret.test.mjs. The bounds are those of the
 * server (domain/secrets.py; test_secrets.py checks it).
 */

// @ts-check

import { tn, tp } from './i18n-pure.js';
import { formatInteger } from './formats-pure.js';
import { readableName } from './events-pure.js';

/**
 * @typedef {object} SecretBlock
 * @property {number} [recipients]
 * @property {number} [destinataires]
 * @property {number} [received]
 * @property {number} [recus]
 * @property {string} [state]
 * @property {string} [etat]
 * @property {string} [reason]
 * @property {string} [raison]
 *
 * @typedef {object} HumanSecretItem
 * @property {string|number} [id]
 * @property {string} [status]
 * @property {string} [consumed_at]
 * @property {string} [destroyed_at]
 * @property {string} [expires_at]
 * @property {string} [label]
 * @property {string} [author_role]
 * @property {string} [author_handle]
 */

export const SECRET_MAX = 8000;
export const NOTE_MAX = 200;

/** @param {number} n @returns {string} */
const sessions = (n) => tn('secret.n_sessions', n);

/**
 * The refusal to show before sending, or null. Never copies the secret.
 * @param {string|null|undefined} secret
 * @param {string|null|undefined} note
 * @returns {string|null}
 */
export function refusalBeforeSend(secret, note) {
  const s = String(secret || '').trim();
  if (!s) return tp('secret.empty');
  if (s.length > SECRET_MAX) return tp('secret.too_long', { max: formatInteger(SECRET_MAX) });
  const n = String(note || '');
  if (/[\r\n]/.test(n)) return tp('secret.note_one_line');
  if (n.trim().replace(/\s+/g, ' ').length > NOTE_MAX) return tp('secret.note_too_long', { max: NOTE_MAX });
  return null;
}

/**
 * The state of a secret (`secret` block of a message), on one line; null without a block.
 * @param {SecretBlock|null|undefined} s
 * @returns {string|null}
 */
export function secretState(s) {
  if (!s) return null;
  const n = Number(s.recipients != null ? s.recipients : s.destinataires) || 0;
  const k = Number(s.received != null ? s.received : s.recus) || 0;
  const state = s.state != null ? s.state : s.etat;
  const reason = s.reason != null ? s.reason : s.raison;
  if (state !== 'erased' && state !== 'efface') {
    return k ? tp('secret.waiting_received', { recus: sessions(k), total: n })
      : tp('secret.waiting', { total: sessions(n) });
  }
  if (reason === 'delivered' || reason === 'livre') return tp('secret.delivered_erased', { recus: sessions(k) });
  const delivered = tp(k ? 'secret.delivered_of' : 'secret.delivered_none', { recus: sessions(k), total: n });
  if (reason === 'timeout' || reason === 'delai') return tp('secret.erased_after', { livre: delivered });
  if (reason === 'sessions_closed' || reason === 'sessions_closes') return tp('secret.erased_sessions', { livre: delivered });
  if (reason === 'message_deleted' || reason === 'message_supprime') return tp('secret.erased_message', { livre: delivered });
  return tp('secret.erased', { livre: delivered });
}

/**
 * The attributes of the secret field. By default the browser must not offer to save it: a
 * text field (never `password`), masked in CSS (`-webkit-text-security`), outside any
 * `form`, with the exclusions of common managers (LastPass, 1Password, Bitwarden, Dashlane
 * via `data-form-type`). `autoriser` (the key button) restores password behavior for this
 * send. `hidingCss` false (browser without `-webkit-text-security`): the field stays
 * `password`, the secret is never displayed in clear.
 * @param {boolean} allow
 * @param {boolean} [hidingCss]
 * @returns {Record<string, string>}
 */
export function fieldAttributes(allow, hidingCss = true) {
  const common = { spellcheck: 'false', autocapitalize: 'off', autocorrect: 'off' };
  if (allow) return { ...common, type: 'password', autocomplete: 'new-password', name: 'secret-confie' };
  return { ...common, type: hidingCss ? 'text' : 'password', autocomplete: 'off', name: 'confie',
    'data-lpignore': 'true', 'data-1p-ignore': 'true', 'data-bwignore': 'true',
    'data-form-type': 'other' };
}

/**
 * The thread text of a secret without the leading emoji of old messages: the interface
 * replaces it with a line padlock.
 * @param {string|null|undefined} text
 * @returns {string}
 */
export function withoutLockEmoji(text) {
  return String(text == null ? '' : text).replace(/^\u{1F512}\uFE0F?\s*/u, '');
}

/**
 * Filters a thread's agent-to-human secrets list to keep only those still available
 * (unconsumed, not destroyed, and not expired relative to `nowMs`). Pure.
 * @param {unknown} items
 * @param {number} [nowMs]
 * @returns {HumanSecretItem[]}
 */
export function activeHumanSecrets(items, nowMs = Date.now()) {
  if (!Array.isArray(items)) return [];
  return items
    .filter((s) => {
      if (!s || s.status !== 'available') return false;
      if (s.consumed_at || s.destroyed_at) return false;
      if (s.expires_at) {
        const exp = Date.parse(s.expires_at);
        if (Number.isFinite(exp) && exp <= nowMs) return false;
      }
      return true;
    })
    .sort((a, b) => Number(a.id || 0) - Number(b.id || 0));
}

/**
 * Formats the remaining TTL of an ephemeral secret ("expires in 14 min" / "expire dans 14 min").
 * Returns an empty string if already expired or if `expiresAt` is missing/invalid. Pure.
 * @param {string|null|undefined} expiresAt
 * @param {number} [nowMs]
 * @returns {string}
 */
export function remainingTtlLabel(expiresAt, nowMs = Date.now()) {
  if (!expiresAt) return '';
  const exp = Date.parse(expiresAt);
  if (!Number.isFinite(exp)) return '';
  const diffMs = exp - nowMs;
  if (diffMs <= 0) return '';
  if (diffMs < 60000) return tp('secret.for_human_expires_soon');
  const mins = Math.ceil(diffMs / 60000);
  if (mins < 60) return tn('secret.for_human_expires_min', mins);
  const hours = Math.round(mins / 60);
  return tn('secret.for_human_expires_hour', hours);
}

/**
 * Human-readable author display name for an agent-to-human secret card. Pure.
 * @param {HumanSecretItem|null|undefined} item
 * @returns {string}
 */
export function secretAuthorLabel(item) {
  if (!item) return '';
  const role = item.author_role != null ? String(item.author_role).trim() : '';
  if (role) return role;
  const handle = item.author_handle != null ? String(item.author_handle).trim() : '';
  return handle ? readableName(handle) : '';
}

/**
 * Stable fingerprint of the active secrets list to avoid DOM churn on poll ticks. Pure.
 * @param {unknown} items
 * @param {number} [nowMs]
 * @returns {string}
 */
export function humanSecretsSignature(items, nowMs = Date.now()) {
  return JSON.stringify(
    activeHumanSecrets(items, nowMs).map((s) => [
      s.id,
      s.label || '',
      secretAuthorLabel(s),
      remainingTtlLabel(s.expires_at, nowMs),
    ]),
  );
}

/**
 * Fixed-length masked placeholder shown before the user explicitly reveals the secret value.
 * @returns {string}
 */
export function maskedSecretDisplay() {
  return '••••••••••••';
}
