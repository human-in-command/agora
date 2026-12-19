/*
 * Odea v2 — the user's interface, logins-pure.js:
 * the sign-in screen and the connection log: the rule of the code of a new account, the
 * summarized browser, a log line, the text of the "new IP" alert of "For You".
 *
 * Pure logic (neither DOM nor network; imports only the translation, `tp` of i18n-pure.js):
 * unit tests in tests/front/connexions.test.mjs.
 */

// @ts-check

/**
 * A connection log row (GET /api/v3/ui/logins), as served.
 * @typedef {object} LoginRow
 * @property {boolean} [ok]
 * @property {string} [display_name]
 * @property {string} [login]
 * @property {string} [origin]
 * @property {boolean} [new_ip]
 * @property {string} [ip]
 * @property {string} [browser]
 */

/**
 * A log row as labels (`loginLine`).
 * @typedef {object} LoginLine
 * @property {string} statut
 * @property {boolean} ko
 * @property {string} qui
 * @property {string} origine
 * @property {boolean} nouvelle
 * @property {string} ip
 * @property {string} navigateur
 */

import { tp } from './i18n-pure.js';

export const CODE_MIN = 8;
export const CODE_MAX = 128;

/**
 * The rule of a new code, the same as the server's (`domain/connexion.code_conforme`): edges
 * trimmed, composed accents (NFC), 8 to 128 printable characters (the space is one; neither
 * tab nor newline). The server judges last.
 */
/** @param {unknown} code @returns {boolean} */
export function codeMatches(code) {
  if (typeof code !== 'string') return false;
  const c = code.trim().normalize('NFC');
  const n = [...c].length;
  return n >= CODE_MIN && n <= CODE_MAX && /^(?:[^\p{C}\p{Z}]| )*$/u.test(c);
}

/** @type {Array.<[RegExp, string]>} */
const BROWSERS = [
  [/Edg(?:e|A|iOS)?\/(\d+)/, 'Edge'], [/OPR\/(\d+)/, 'Opera'], [/Firefox\/(\d+)/, 'Firefox'],
  [/FxiOS\/(\d+)/, 'Firefox'], [/CriOS\/(\d+)/, 'Chrome'], [/Chrome\/(\d+)/, 'Chrome'],
  [/Version\/(\d+)[.\d]* (?:Mobile\/\S+ )?Safari\//, 'Safari']];
/** @type {Array.<[RegExp, string]>} */
const SYSTEMS = [
  [/iPhone/, 'iPhone'], [/iPad/, 'iPad'], [/Android/, 'Android'], [/Windows/, 'Windows'],
  [/Mac OS X|Macintosh/, 'macOS'], [/CrOS/, 'ChromeOS'], [/Linux/, 'Linux']];

/** "Firefox 131 · Linux"; an unrecognized text, as is, truncated to 40. */
/** @param {string|null|undefined} ua @returns {string} */
export function browserSummary(ua) {
  const s = String(ua || '').trim();
  if (!s) return tp('connex.unknown_browser');
  const nav = BROWSERS.map(([re, name]) => { const m = re.exec(s); return m && `${name} ${m[1]}`; })
    .find(Boolean);
  const sys = (SYSTEMS.find(([re]) => re.test(s)) || [])[1];
  if (nav) return sys ? `${nav} · ${sys}` : nav;
  return s.slice(0, 40);
}

// The keys of the origins, translated at use.
const ORIGINS = { lan: 'connex.origin_lan', public: 'connex.origin_public' };

/** A log line (`GET /api/v3/ui/logins`), as labels. */
/** @param {LoginRow} l @returns {LoginLine} */
export function loginLine(l) {
  return {
    statut: l.ok ? tp('connex.succeeded') : tp('connex.failed'),
    ko: !l.ok,
    qui: l.display_name || l.login || tp('connex.no_account'),
    origine: ORIGINS[l.origin] ? tp(ORIGINS[l.origin]) : l.origin,
    nouvelle: !!l.new_ip,
    ip: l.ip,
    navigateur: browserSummary(l.browser),
  };
}

/**
 * The text of a "new IP" alert of "For You". A missing field is not written: neither
 * "(undefined)" nor "null".
 */
/** @param {LoginRow|null|undefined} l @returns {string} */
export function alertText(l) {
  const a = l || {};
  const x = loginLine(a);
  const ou = x.origine ? ` (${x.origine})` : '';
  const nav = String(a.browser || '').trim() ? `, ${x.navigateur}` : '';
  return tp('connex.alert_new_ip', { ip: x.ip || tp('connex.unknown_address'), ou, nav });
}

/**
 * @typedef {object} PrefillSelectionState
 * @property {boolean} prefilled
 * @property {boolean} enteringByMouse
 */

/**
 * Derives a short identifier from an e-mail address.
 * @param {string} email
 * @returns {string}
 */
export function suggestShortLogin(email) {
  if (!email || !email.includes('@')) return '';
  return email.split('@')[0].toLowerCase().replace(/[^a-z0-9-]+/g, '-').replace(/^-|-$/g, '').slice(0, 63);
}

/** @returns {PrefillSelectionState} */
export function createPrefillSelection() {
  return { prefilled: false, enteringByMouse: false };
}

/**
 * Prefills the short identifier when the e-mail field is left and the identifier is empty.
 * @param {PrefillSelectionState} state
 * @param {string} email
 * @param {string} currentLogin
 * @returns {{ value: string|null, state: PrefillSelectionState }}
 */
export function prefillShortLoginOnEmailBlur(state, email, currentLogin) {
  if (currentLogin.trim()) return { value: null, state };
  const suggested = suggestShortLogin(email);
  if (!suggested) return { value: null, state };
  return { value: suggested, state: { ...state, prefilled: true } };
}

/**
 * Records whether a mouse press is entering the short identifier field for the first time.
 * @param {PrefillSelectionState} state
 * @param {boolean} isAlreadyFocused
 * @returns {PrefillSelectionState}
 */
export function onShortLoginMouseDown(state, isAlreadyFocused) {
  return { ...state, enteringByMouse: !isAlreadyFocused && state.prefilled };
}

/**
 * Decides whether entering the short identifier field should select all prefilled text.
 * @param {PrefillSelectionState} state
 * @param {string} currentValue
 * @returns {{ select: boolean }}
 */
export function onShortLoginFocus(state, currentValue) {
  return { select: Boolean(state.prefilled && currentValue) };
}

/**
 * Preserves the focus selection on the mouseup that completes a click into the field.
 * @param {PrefillSelectionState} state
 * @param {string} currentValue
 * @returns {{ preventDefault: boolean, state: PrefillSelectionState }}
 */
export function onShortLoginMouseUp(state, currentValue) {
  if (!state.enteringByMouse) return { preventDefault: false, state };
  return {
    preventDefault: Boolean(state.prefilled && currentValue),
    state: { ...state, enteringByMouse: false },
  };
}

/**
 * Clears the prefilled marker once the user edits the short identifier.
 * @param {PrefillSelectionState} state
 * @returns {PrefillSelectionState}
 */
export function onShortLoginInput(state) {
  return { ...state, prefilled: false, enteringByMouse: false };
}

/**
 * Clears any pending mouse-entry flag when focus leaves the short identifier field.
 * @param {PrefillSelectionState} state
 * @returns {PrefillSelectionState}
 */
export function onShortLoginBlur(state) {
  return { ...state, enteringByMouse: false };
}
