/*
 * Agora v2 — the user's interface, passkeys-pure.js:
 * passkeys, in addition to the code: converting the options the server returns (JSON,
 * base64url) into what `navigator.credentials` expects (ArrayBuffer), and the browser's
 * response into the JSON the server checks; the line of a passkey in "My sign-in methods".
 *
 * Recent browsers can do these conversions themselves
 * (`PublicKeyCredential.parseCreationOptionsFromJSON`, `toJSON()`): they are used when they
 * exist, these functions are the fallback.
 *
 * Pure logic (neither DOM nor network; imports only the translation, `tp` of i18n-pure.js):
 * unit tests in tests/front/passkeys-38.test.mjs.
 */

import { tp } from './i18n-pure.js';

/** base64url (without `=`) → ArrayBuffer. */
export function deB64url(text) {
  const s = String(text || '').replace(/-/g, '+').replace(/_/g, '/');
  const bin = atob(s + '='.repeat((4 - (s.length % 4)) % 4));
  const out = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i += 1) out[i] = bin.charCodeAt(i);
  return out.buffer;
}

/** ArrayBuffer (or view) → base64url without `=`. */
export function enB64url(buf) {
  const bytes = buf instanceof ArrayBuffer ? new Uint8Array(buf)
    : new Uint8Array(buf.buffer, buf.byteOffset, buf.byteLength);
  let bin = '';
  for (const o of bytes) bin += String.fromCharCode(o);
  return btoa(bin).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
}

const withIds = (list) => (list || []).map((c) => ({ ...c, id: deB64url(c.id) }));

/**
 * The registration options (server JSON) → `publicKey` of `navigator.credentials.create`.
 */
export function creationOptions(json) {
  return { ...json, challenge: deB64url(json.challenge),
    user: { ...json.user, id: deB64url(json.user.id) },
    excludeCredentials: withIds(json.excludeCredentials) };
}

/**
 * The sign-in options (server JSON) → `publicKey` of `navigator.credentials.get`.
 */
export function requestOptions(json) {
  const out = { ...json, challenge: deB64url(json.challenge) };
  if (json.allowCredentials) out.allowCredentials = withIds(json.allowCredentials);
  return out;
}

/**
 * The browser response (`PublicKeyCredential`) → the JSON the server checks (the shape of
 * `toJSON()`).
 */
export function credentialJson(cred) {
  const r = cred.response;
  const response = { clientDataJSON: enB64url(r.clientDataJSON) };
  if (r.attestationObject) {
    response.attestationObject = enB64url(r.attestationObject);
    if (typeof r.getTransports === 'function') response.transports = r.getTransports();
  }
  if (r.authenticatorData) response.authenticatorData = enB64url(r.authenticatorData);
  if (r.signature) response.signature = enB64url(r.signature);
  if (r.userHandle) response.userHandle = enB64url(r.userHandle);
  return { id: cred.id, rawId: enB64url(cred.rawId), type: cred.type, response,
    clientExtensionResults: typeof cred.getClientExtensionResults === 'function'
      ? cred.getClientExtensionResults() : {},
    authenticatorAttachment: cred.authenticatorAttachment || null };
}

/**
 * The message of a browser refusal (the user cancelled, the time ran out, the device
 * cannot); null for a cancellation, which deserves no message.
 */
export function browserMessage(e) {
  const name = e && e.name;
  if (name === 'NotAllowedError' || name === 'AbortError') return null;
  if (name === 'InvalidStateError') return tp('pk.device_has_one');
  if (name === 'SecurityError') return tp('pk.https_only');
  if (name === 'NotSupportedError') return tp('pk.browser_unsupported');
  return (e && e.message) || tp('pk.failed');
}

/**
 * A line of "My sign-in methods": `{ titre, detail }`. `when` formats a date (injected: the
 * core.js function).
 */
export function factorLine(f, when) {
  if (f.kind === 'code') {
    return { titre: tp('pk.personal_code'), detail: tp('pk.set_on', { quand: when(f.created_at) }) };
  }
  const usageValue = f.last_used_at ? tp('pk.last_used', { quand: when(f.last_used_at) }) : tp('pk.never_used');
  return { titre: f.label || 'Passkey',
    detail: [tp('pk.added_on', { quand: when(f.created_at) }), usageValue, (f.synced || f.synchronisee) ? tp('pk.synced') : null]
      .filter(Boolean).join(' · ') };
}
