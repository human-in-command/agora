/*
 * Odea v2 — the user's interface, passkeys-pure.js:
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

// @ts-check

import { tp } from './i18n-pure.js';

/**
 * @typedef {object} PasskeyOptionsJson
 * @property {string} challenge
 * @property {{id: string}} user
 * @property {Array<{id: string}>} [excludeCredentials]
 * @property {Array<{id: string}>} [allowCredentials]
 *
 * @typedef {object} PasskeyCreationOptions
 * @property {ArrayBuffer} challenge
 * @property {{id: ArrayBuffer}} user
 * @property {Array<{id: ArrayBuffer}>} excludeCredentials
 *
 * @typedef {object} PasskeyRequestOptions
 * @property {ArrayBuffer} challenge
 * @property {Array<{id: string|ArrayBuffer}>} [allowCredentials]
 *
 * @typedef {object} PasskeyResponseData
 * @property {ArrayBuffer} clientDataJSON
 * @property {ArrayBuffer} [attestationObject]
 * @property {() => string[]} [getTransports]
 * @property {ArrayBuffer} [authenticatorData]
 * @property {ArrayBuffer} [signature]
 * @property {ArrayBuffer} [userHandle]
 *
 * @typedef {object} PasskeyResponseJson
 * @property {string} clientDataJSON
 * @property {string} [attestationObject]
 * @property {string[]} [transports]
 * @property {string} [authenticatorData]
 * @property {string} [signature]
 * @property {string} [userHandle]
 *
 * @typedef {object} PasskeyCredential
 * @property {string} id
 * @property {ArrayBuffer} rawId
 * @property {string} type
 * @property {PasskeyResponseData} response
 * @property {() => object} [getClientExtensionResults]
 * @property {string|null} [authenticatorAttachment]
 *
 * @typedef {object} PasskeyCredentialJson
 * @property {string} id
 * @property {string} rawId
 * @property {string} type
 * @property {PasskeyResponseJson} response
 * @property {object} clientExtensionResults
 * @property {string|null} authenticatorAttachment
 *
 * @typedef {object} PasskeyFactor
 * @property {string} kind
 * @property {string} created_at
 * @property {string|null} [last_used_at]
 * @property {string} [label]
 * @property {boolean} [synced]
 * @property {boolean} [synchronisee]
 *
 * @typedef {object} PasskeyFactorLine
 * @property {string} titre
 * @property {string} detail
 */

/**
 * base64url (without `=`) → ArrayBuffer.
 * @param {string|null|undefined} text
 * @returns {ArrayBuffer}
 */
export function deB64url(text) {
  const s = String(text || '').replace(/-/g, '+').replace(/_/g, '/');
  const bin = atob(s + '='.repeat((4 - (s.length % 4)) % 4));
  const out = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i += 1) out[i] = bin.charCodeAt(i);
  return out.buffer;
}

/**
 * ArrayBuffer (or view) → base64url without `=`.
 * @param {ArrayBuffer|ArrayBufferView} buf
 * @returns {string}
 */
export function enB64url(buf) {
  const bytes = buf instanceof ArrayBuffer ? new Uint8Array(buf)
    : new Uint8Array(buf.buffer, buf.byteOffset, buf.byteLength);
  let bin = '';
  for (const o of bytes) bin += String.fromCharCode(o);
  return btoa(bin).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
}

/** @param {Array<{id: string}>|null|undefined} list @returns {Array<{id: ArrayBuffer}>} */
const withIds = (list) => (list || []).map((c) => ({ ...c, id: deB64url(c.id) }));

/**
 * The registration options (server JSON) → `publicKey` of `navigator.credentials.create`.
 * @param {PasskeyOptionsJson} json
 * @returns {PasskeyCreationOptions}
 */
export function creationOptions(json) {
  return { ...json, challenge: deB64url(json.challenge),
    user: { ...json.user, id: deB64url(json.user.id) },
    excludeCredentials: withIds(json.excludeCredentials) };
}

/**
 * The sign-in options (server JSON) → `publicKey` of `navigator.credentials.get`.
 * @param {PasskeyOptionsJson} json
 * @returns {PasskeyRequestOptions}
 */
export function requestOptions(json) {
  /** @type {PasskeyRequestOptions} */
  const out = { ...json, challenge: deB64url(json.challenge) };
  if (json.allowCredentials) out.allowCredentials = withIds(json.allowCredentials);
  return out;
}

/**
 * The browser response (`PublicKeyCredential`) → the JSON the server checks (the shape of
 * `toJSON()`).
 * @param {PasskeyCredential} cred
 * @returns {PasskeyCredentialJson}
 */
export function credentialJson(cred) {
  const r = cred.response;
  /** @type {PasskeyResponseJson} */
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
 * @param {{name?: string, message?: string}|null|undefined} e
 * @returns {string|null}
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
 * @param {PasskeyFactor} f
 * @param {(iso: string) => string} when
 * @returns {PasskeyFactorLine}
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
