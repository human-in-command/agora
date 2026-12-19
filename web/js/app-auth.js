/*
 * Odea v2 — app-auth.js:
 * Lock screen, code and passkey sign-in, rate-limit countdown, first-run setup wizard,
 * and logout button wiring.
 *
 * Native ES module, no build tool; leaf module initialized by app.js.
 */

import { $, call, navigate } from './core.js';
import { appEl, registerLockHandler, setCurrent } from './state.js';
import { forgetForYou } from './for-you.js';
import { applyLanguageDom, t } from './i18n.js';
import { tp } from './i18n-pure.js';
import {
  createPrefillSelection,
  onShortLoginBlur,
  onShortLoginFocus,
  onShortLoginInput,
  onShortLoginMouseDown,
  onShortLoginMouseUp,
  prefillShortLoginOnEmailBlur,
} from './logins-pure.js';
import { browserMessage, credentialJson, requestOptions } from './passkeys-pure.js';

const LOGIN_KEY = 'odea.login';

/**
 * Prefills the short identifier from the e-mail on blur and selects the prefilled text on entry.
 * @param {HTMLInputElement | null} sEmail
 * @param {HTMLInputElement | null} sLogin
 */
function wireShortLoginPrefill(sEmail, sLogin) {
  if (!sEmail || !sLogin) return;
  let state = createPrefillSelection();
  sEmail.addEventListener('blur', () => {
    const res = prefillShortLoginOnEmailBlur(state, sEmail.value, sLogin.value);
    state = res.state;
    if (res.value !== null) sLogin.value = res.value;
  });
  sLogin.addEventListener('mousedown', () => {
    state = onShortLoginMouseDown(state, document.activeElement === sLogin);
  });
  sLogin.addEventListener('focus', () => {
    if (onShortLoginFocus(state, sLogin.value).select) sLogin.select();
  });
  sLogin.addEventListener('mouseup', (ev) => {
    const res = onShortLoginMouseUp(state, sLogin.value);
    state = res.state;
    if (res.preventDefault) ev.preventDefault();
  });
  sLogin.addEventListener('input', () => {
    state = onShortLoginInput(state);
  });
  sLogin.addEventListener('blur', () => {
    state = onShortLoginBlur(state);
  });
}

/**
 * Wires the lock screen, passkey flow, first-run setup wizard, and logout button.
 */
export function initAuth({ showApp, stopPolling, stopSse, closeMenu }) {
  const lock = /** @type {HTMLElement} */ ($('#lock'));
  const lockForm = $('#lock-form');
  const setupForm = $('#setup-form');
  const setupMsg = $('#setup-msg');
  const setupGo = $('#setup-go');
  const lockMsg = $('#lock-msg');
  const codeEl = $('#lock-code');
  const goEl = $('#lock-go');
  const loginEl = $('#lock-login');
  const passkeyEl = $('#lock-passkey');
  let loginRequired = false;
  let lockTimer = null;
  let sending = false;

  function showLogin(required) {
    loginRequired = !!required;
    loginEl.hidden = !loginRequired;
    if (loginRequired && !loginEl.value) {
      try { loginEl.value = localStorage.getItem(LOGIN_KEY) || ''; } catch (e) { /* storage refused */ }
    }
  }

  function showPasskey(available) {
    passkeyEl.hidden = !(available && window.PublicKeyCredential && navigator.credentials);
  }

  function setLockMsg(text, err) {
    lockMsg.textContent = text || '';
    lockMsg.classList.toggle('err', !!err);
  }

  function setKeys(disabled) {
    codeEl.disabled = disabled;
    loginEl.disabled = disabled;
    goEl.disabled = disabled;
    passkeyEl.disabled = disabled;
  }

  function focusLock() {
    if (lock.hidden || codeEl.disabled) return;
    (loginRequired && !loginEl.value ? loginEl : codeEl).focus();
  }

  function countdown(seconds) {
    if (lockTimer) clearInterval(lockTimer);
    let left = seconds;
    const tick = () => {
      if (left <= 0) {
        clearInterval(lockTimer);
        lockTimer = null;
        setKeys(false);
        setLockMsg(tp('lock.enter_code'));
        focusLock();
        return;
      }
      const m = Math.floor(left / 60), s = left % 60;
      setLockMsg(tp('lock.try_again', { temps: `${m}:${String(s).padStart(2, '0')}` }), true);
      left -= 1;
    };
    setKeys(true);
    tick();
    lockTimer = setInterval(tick, 1000);
  }

  function showLock(message) {
    stopPolling();
    stopSse();
    setCurrent(null);
    forgetForYou();
    document.title = 'Odea';
    appEl.hidden = true;
    lock.hidden = false;
    codeEl.value = '';
    if (!lockTimer) setKeys(false);
    if (message) setLockMsg(message, false);
    focusLock();
  }
  registerLockHandler(showLock);

  async function submitCode() {
    if (sending || lockTimer) return;
    const login = loginRequired ? loginEl.value.trim().toLowerCase() : '';
    if (loginRequired && !login) {
      setLockMsg(tp('lock.enter_email'), true);
      loginEl.focus();
      return;
    }
    const tried = codeEl.value;
    if (!tried.trim()) {
      setLockMsg(tp('lock.enter_code'), true);
      codeEl.focus();
      return;
    }
    sending = true;
    setKeys(true);
    setLockMsg(tp('lock.checking'));
    try {
      await call('POST', '/api/v3/ui/login', login ? { code: tried, login } : { code: tried });
      codeEl.value = '';
      if (login) {
        try { localStorage.setItem(LOGIN_KEY, login); } catch (e) { /* storage refused */ }
      }
      sending = false;
      setKeys(false);
      setLockMsg('');
      navigate('/', true);
      showApp();
    } catch (e) {
      sending = false;
      codeEl.value = '';
      setKeys(false);
      const b = e.body || {};
      if (e.status === 429) countdown(b.retry_after_s || 60);
      else if (b.error === 'identifier_required') {
        showLogin(true);
        setLockMsg(tp('lock.enter_email_and_code'), true);
        loginEl.focus();
      } else {
        if (e.status === 401) setLockMsg(`${tp('lock.wrong_code')} ${b.what_to_do || ''}`.trim(), true);
        else setLockMsg(b.why ? `${b.why} ${b.what_to_do || ''}` : e.message, true);
        codeEl.focus();
      }
    }
  }

  async function submitPasskey() {
    if (sending || lockTimer) return;
    sending = true;
    setKeys(true);
    setLockMsg(tp('lock.passkey_progress'));
    try {
      const o = await call('POST', '/api/v3/ui/login/passkey/options', {});
      const PKC = window.PublicKeyCredential;
      const publicKey = /** @type {PublicKeyCredentialRequestOptions} */ (typeof PKC.parseRequestOptionsFromJSON === 'function'
        ? PKC.parseRequestOptionsFromJSON(o.options) : requestOptions(o.options));
      const cred = /** @type {PublicKeyCredential} */ (await navigator.credentials.get({ publicKey }));
      const json = typeof cred.toJSON === 'function' ? cred.toJSON() : credentialJson(cred);
      await call('POST', '/api/v3/ui/login/passkey/verify', { ceremony: o.ceremony, credential: json });
      sending = false;
      setKeys(false);
      setLockMsg('');
      navigate('/', true);
      showApp();
    } catch (e) {
      sending = false;
      setKeys(false);
      const b = e.body || {};
      if (e.status === 429) countdown(b.retry_after_s || 60);
      else if (e.status) setLockMsg(b.why ? `${b.why} ${b.what_to_do || ''}`.trim() : e.message, true);
      else {
        const m = browserMessage(e);
        setLockMsg(m || tp('lock.passkey_retry'), !!m);
      }
    }
  }

  passkeyEl.addEventListener('click', () => submitPasskey());
  $('#lock-form').addEventListener('submit', (ev) => {
    ev.preventDefault();
    submitCode();
  });

  function showSetup() {
    stopPolling();
    setCurrent(null);
    document.title = t('setup.page_title');
    appEl.hidden = true;
    lock.hidden = false;
    if (lockForm) lockForm.hidden = true;
    if (setupForm) setupForm.hidden = false;
    applyLanguageDom();
    const n = $('#setup-name');
    if (n) n.focus();
  }

  if (setupForm) {
    const sName = $('#setup-name');
    const sOrg = $('#setup-org');
    const sEmail = /** @type {HTMLInputElement | null} */ ($('#setup-email'));
    const sLogin = /** @type {HTMLInputElement | null} */ ($('#setup-login'));
    const sCode = $('#setup-code');
    const sCode2 = $('#setup-code2');
    const setSetupMsg = (text, err) => {
      if (!setupMsg) return;
      setupMsg.textContent = text || '';
      setupMsg.classList.toggle('err', !!err);
    };
    wireShortLoginPrefill(sEmail, sLogin);
    setupForm.addEventListener('submit', async (ev) => {
      ev.preventDefault();
      if (sending) return;
      const email = (sEmail?.value || '').trim();
      const login = (sLogin?.value || '').trim().toLowerCase();
      const code = sCode?.value || '';
      const code2 = sCode2?.value || '';
      if (!email || !email.includes('@')) { setSetupMsg(t('setup.err_email'), true); sEmail?.focus(); return; }
      if (!login || login.length < 2) { setSetupMsg(t('setup.err_login'), true); sLogin?.focus(); return; }
      if (code.length < 8) { setSetupMsg(t('setup.err_code_len'), true); sCode?.focus(); return; }
      if (code !== code2) { setSetupMsg(t('setup.err_code_match'), true); sCode2?.focus(); return; }
      sending = true;
      if (setupGo) setupGo.disabled = true;
      setSetupMsg(t('setup.init_progress'), false);
      try {
        const res = await call('POST', '/api/v3/ui/setup', {
          login,
          email,
          display_name: (sName?.value || '').trim() || null,
          organization_name: (sOrg?.value || '').trim() || null,
          personal_code: code,
        });
        if (sCode) sCode.value = '';
        if (sCode2) sCode2.value = '';
        setupForm.hidden = true;
        if (lockForm) lockForm.hidden = false;
        sending = false;
        if (setupGo) setupGo.disabled = false;
        navigate('/', true);
        showApp(res.user);
      } catch (e) {
        sending = false;
        if (setupGo) setupGo.disabled = false;
        const b = e.body || {};
        setSetupMsg(b.why ? `${b.why} ${b.what_to_do || ''}`.trim() : e.message, true);
      }
    });
  }

  codeEl.addEventListener('input', () => {
    if (lockMsg.classList.contains('err') && !lockTimer) setLockMsg('');
  });

  $('#lock-btn').addEventListener('click', async () => {
    closeMenu();
    try { await call('POST', '/api/v3/ui/logout'); } catch (e) { /* locks anyway */ }
    showLock(tp('lock.locked_msg'));
  });

  return { lock, showLogin, showPasskey, setLockMsg, countdown, showLock, showSetup };
}
