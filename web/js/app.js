/*
 * Agora v2 — the user's interface.
 *
 * Static page, without external dependency or resource: the 3D library itself is served by
 * the instance (`/static/vendor/agora-3d.js`) and no longer arrives at load: 3D is a
 * secondary tab, the bundle is injected at the first opening of the Network view. KaTeX, for
 * message maths, is likewise served by the instance (`/static/vendor/katex/`) and loaded on
 * demand: at the first message carrying some, by js/messages.js; without it, math code stays
 * displayed as is. Mermaid, for diagrams, follows the pattern of the 3D bundle: vendored
 * (`/static/vendor/mermaid/`) and injected at the first ```mermaid block met; without it,
 * the source stays as code. It talks to the v2 API with the interface cookie and the header
 * `X-Agora-Interface: 1` (operator rights, without an agent session): see `interface.py` and
 * `routes/ui.py`.
 *
 * Screens (address in the fragment, the phone's back button works):
 *   /pour-toi        the home: all the questions agents ask the user, grouped by
 *                    thread: answer with checkboxes (multiple choice, the
 *                    recommended one distinguished) and free text, both leave
 *                    together; one "Send" per thread sends at once everything
 *                    answered; an expired question is closed in place (inline
 *                    confirmation, the author is warned);
 *                    drafts in localStorage, never a lost dictation;
 *                    rerun every 5 s (visible only), badge on the tab and in the
 *                    title, silent notification at each new question. Below,
 *                    the threads the user takes part in: last movement, excerpts
 *                    of the last three messages, "Write" to post a message
 *                    there; "To" designates the concerned agent.
 *   /reseau          the overview: a single period (24 h by default, up to
 *                    "since forever", stored in
 *                    `localStorage['agora.window_h']`) drives the whole screen:
 *                    the 3D scene organized by thread: one ball per session,
 *                    colored by its agent (`color_slot`, server table
 *                    `interface.agent_colors`) and sized by its messages of the
 *                    period; a diamond per thread that spoke, in 3 state notches
 *                    (active in the center, paused halfway, off at the edge),
 *                    linked to the sessions that wrote there; never a link
 *                    between sessions, no more Ariadne node; each human is a
 *                    full node there: pink sphere circled by a ring, label
 *                    "name · human" permanently visible, linked to the threads
 *                    they wrote in, always the same, mute (a human has neither
 *                    session nor repository); names only show on hover, nodes
 *                    are drag-and-dropped, a click opens the sheet on the right
 *                    (of a thread, or of a session with its actions menu), a
 *                    double click opens the thread; a double click (or double
 *                    tap) on a session ball or its label opens a thread with
 *                    THAT session: the existing open 1:1 if there is one,
 *                    otherwise a sober subject dialog and the thread leaves in
 *                    the human's name (POST /api/v3/ui/threads, `handle#code`). The
 *                    right panels and the banner counters are unchanged.
 *                    The screen fits in 100dvh from 1280x800. Without WebGL: a
 *                    clear message, the panels remain.
 *                    `prefers-reduced-motion`: no rotation, still electrons.
 *   /fils            list of threads: one card per thread: freshness diamond
 *                    (3 notches, dotted if closed), subject, total messages,
 *                    volume bar, participants' repositories by volume, a single
 *                    state (active / closed / archived), mandate badge only if
 *                    it has a holder; filters Open (default) · Closed (archives
 *                    included) · All; without a chosen thread, the most recently
 *                    active one opens by itself.
 *   /threads/<id>       a thread, in messaging mode: each one speaking, with code
 *                    and role of sessions, the decision register. A message can
 *                    designate its recipient ("to"), shown next to the author.
 *                    Each session carries a badge and a color edge, the same at
 *                    reload: colors are assigned in order of appearance of the
 *                    thread's sessions; on large screens, participants and
 *                    thread details go up into a rail to the right of messages.
 *                    A single "Documents" card lists the deposited reports and
 *                    the review decks.
 *   /threads/<id>/doc/<t5|d73>
 *                    the layer of a thread document: it replaces the center and
 *                    the rail; on desktop it takes the full width under the menu
 *                    and the thread list is masked (full screen on phones). A
 *                    breadcrumb "← thread › document" leads back to the thread:
 *                    the arrow, Escape outside input, the browser's Back button.
 *                    A review deck (t<n>) mounts the block screen there
 *                    (decks-screen.js); a Markdown (d<n>) is read there, its
 *                    remarks and input on the right, "Download (.md)".
 *                    The old page /document/<thread>/<doc> redirects there.
 *                    /threads/<id>/files shows the grid of exchanged files: an
 *                    image opens in the viewer, which browses the thread's
 *                    images.
 *   /documents       the documents of all threads, from most recently active to
 *                    oldest. Combinable filters To decide, Modified,
 *                    Yesterday's. A line opens /threads/<id>/doc/t<id>.
 *   /projects[/<id>]
 *                    the directory of projects. /projects/<id> opens the sheet of the
 *                    project; /projects/sans-fiche/<machine>/<key> a project a machine
 *                    declares without a sheet. Former addresses: /repositories, /depots
 *   /subscriptions   the tool accounts and their plans: gauges per window, the machines
 *                    that consume each one, "Manual only", attaching a local account
 *                    (subscriptions.js); the credits ribbon of the header leads there
 *   /machines[/tools[/<tool>]]
 *                    /machines/tools/<tool> opens the sheet of a tool, /machines/tools
 *                    compares them (tool-sheet.js). The machines: their tools, their projects, their
 *                    sessions; at the foot of the card its token, its identities,
 *                    "Revoke…", "Remove…", "Merge…" (admin.js draws them); the
 *                    installation at the top, and the codes waiting for the platform
 *                    admin; the removed machines at the foot of the screen. Former
 *                    addresses: /postes, /enrollments, /machine-tokens, /enrolements
 *   /connexions      log of sign-ins to the interface
 *   /consommation    who burned what (separate menu): 24 h / 7 days window,
 *                    sessions, rings by repository, thread, model, spawner
 *   /sessions        all sessions: Open, Without open thread, Ended (7 d); end
 *                    one or several sessions, the real effect said before
 *                    sending
 *
 * An agent identity shows everywhere with the same component, `ident()`: "machine ›
 * repository › Tool", then in small "session « code »" followed by the role if any. The name
 * (`<repository>-<tool>`, derived by Agora) and the session number only appear in a tooltip:
 * the name is deduced from the rest. An application (type `application`) is named by its
 * name, in place of the tool. Only a message header reverses the order (colored session
 * first, agent in small). The "unusual closing" banner is the other exception: an inline
 * identity, in its sentence.
 *
 * All text coming from the API is set as a text node (never innerHTML): an agent message
 * cannot inject a tag. Only exception, sanctioned by the user for advanced renderings: the
 * KaTeX output, checked and without a style attribute (replayed by the CSSOM for the CSP),
 * enters the DOM through an inert template, see `mathEl`.
 *
 * Modules: native ES modules, no build tool, served as a closed list by `routes/ui.py`
 * (`/static/js/<name>.js`, CSP `script-src 'self'`) and kept by the service worker
 * (`pwa/sw.js`). This file is the entry point: lock, navigation, timers, version and
 * startup; it imports all the others, evaluated before it. Roles:
 *   core.js         DOM tools, times, labels, name and state of a session, API
 *   core-pure.js     the mechanics of call() on a weak network:
 *                    identical GETs merged, a poll tick skipped, timeout
 *   startup-pure.js the start: session and "pour-toi" in parallel
 *   reconnect-pure.js  Agora restarts: banner, probes, resumption
 *   for-you.js       "For You"
 *   composer.js        length of a message, "To", presets
 *   network.js        Network view: panels, sheet, drawer
 *   network-scene.js  Network view: the 3D scene
 *   thread-list.js    list of threads, "New thread"
 *   thread.js           an open thread
 *   participants.js  participants of a thread: gauge, add, spawn, listening
 *   participant-picker.js  choosing participants ("New thread", "add…")
 *   documents.js     documents of a thread and remarks
 *   documents-screen.js  the documents of a thread full screen
 *   messages.js      message rendering (Markdown, KaTeX, Mermaid)
 *   admin.js         enrollments, machines and sign-in log
 *   machines.js        the directory of machines
 *   plans.js      the AI plan indicator of the header
 *   usage.js the "Consumption" screen
 *   sessions.js      the "Sessions" screen: end by hand
 *   people.js     the "People" screen and a guest's arrival
 *   layouts.js  make an agent available to a team, "Team agents"
 *   layout-pure.js  the pure logic of availability (tested without DOM)
 *   one-to-one-thread-pure.js   the 1-1 thread between liaisons: arrangement, "Visible to"
 *   session-actions.js  the actions of a session, the same everywhere: "⋯" menu,
 *                    confirmation strip (thread card, Sessions, Network)
 *   change-pure.js  after an action, which views reread:
 *                    `api()` emits "agora:change" with the scope of the action,
 *                    each view plugs in through `afterAction` (core.js)
 * Loading rule: at module level, only declarations and wirings that use only the core;
 * everything else is called later (events, `start()`). A shared `let` is only written in its
 * module (an import is read-only): `clearTints`, `clearMsgsById`.
 */

import { $, $$, api, call, clear, inResumption, h, navigate, reopenApi } from './core.js';
import { appEl, busy, current, docRef, isPlatformAdmin, POLL_MS, registerLockHandler, setBadge,
  setCurrent, setCurrentUser, setDocRef, setPlatformAdmin, setThreadId, threadId } from './state.js';
import { registerPoll, unregisterPoll } from './poll.js';
import { viewNeedsFastBeat } from './poll-pure.js';
import { startSse, stopSse } from './sse.js';
import { createGuard, pollZone, set, POLL_DELAY_MS } from './core-pure.js';
import { startUp } from './startup-pure.js';
import { pathFromHash, innerPath, pathParts, canonicalPath } from './paths-pure.js';
import { parseGoPath, resolvePath, resolvedPath } from './refs-pure.js';
import { armNotification, forgetForYou, refreshForYou } from './for-you.js';
import { loadNetwork } from './network.js';
import { createReading, recordReading, prepareReading } from './network-pure.js';
import { networkActivity, loadBundle3d, closeDialogOneForOne, graph, pauseScene, resumeScene } from './network-scene.js';
import { loadThreads, openThread, refreshThreads } from './thread-list.js';
import { setHuman, followThread } from './thread.js';
import { updateLayerDocument } from './documents-screen.js';
import { mount as mountDocuments } from './all-documents.js';
import { BADGE_PATH as DOCUMENTS_BADGE_PATH, badge as badgeDocuments } from './all-documents-pure.js';
import { refFromPath } from './documents-screen-pure.js';
import { startPlans } from './plans.js';
import { startActivity, followRevisionActivity } from './activity.js';
import { startSuccessorAuto } from './auto-handoff.js';
import { startContextFilter, syncContextFilterView } from './context-filter.js';
import { loadLogins } from './admin.js';
import { loadAdminConsole, syncAdminChrome } from './admin-console.js';
import { startTelemetrie, measureRenderedView } from './telemetry.js';
import { askMachines, loadMachineScreen } from './machines.js';
import { askProject, loadRepositories } from './repositories.js';
import { loadSubscriptions } from './subscriptions.js';
import { projectsTarget } from './repositories-pure.js';
import { loadSessions } from './sessions.js';
import { noMachine } from './first-day-pure.js';
import { loadUsage } from './usage.js';
import { linkCode, loadPeople, openInvitation } from './people.js';
import { credentialJson, browserMessage, requestOptions } from './passkeys-pure.js';
import { themeGroup } from './theme.js';
import { applyLanguageDom, setLanguageServer, languageGroup, t } from './i18n.js';
import { tn, tp } from './i18n-pure.js';
import { displayGroup, forbidOpeningFile } from './attachments.js';
import './composer.js';
import './participants.js';
import './messages.js';

// -- lock --------------------------------------------------------------------------------

const lock = $('#lock');
const lockForm = $('#lock-form');
const setupForm = $('#setup-form');
const setupMsg = $('#setup-msg');
const setupGo = $('#setup-go');
const lockMsg = $('#lock-msg');
// The code is typed in a password field (8 characters at least, free text; older codes of 4
// to 7 digits still work): the server judges, the screen filters nothing.
const codeEl = $('#lock-code');
const goEl = $('#lock-go');
// The identifier, asked only from two users with a code (`login_required`), remembered by
// the browser.
const loginEl = $('#lock-login');
// The passkey, offered only if the server says it is available (HTTPS under its domain) and
// if the browser can do it.
const passkeyEl = $('#lock-passkey');
const LOGIN_KEY = 'agora.login';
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
  setCurrent(null); // on unlock, the view reloads entirely
  forgetForYou();
  document.title = 'Agora'; // the title badge disappears with the session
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
    // Arriving on Agora: "For You" (UX feedback: an old bookmarked #reseau landed on the 3D
    // view). Deep links (/fils/N) stay honoured during the session, only arrival forces it.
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

/**
 * Passkey sign-in, without identifier: the browser offers those of the domain, the server
 * checks the signature. A cancellation says nothing; a server refusal, its reason.
 */
async function submitPasskey() {
  if (sending || lockTimer) return;
  sending = true;
  setKeys(true);
  setLockMsg(tp('lock.passkey_progress'));
  try {
    const o = await call('POST', '/api/v3/ui/login/passkey/options', {});
    const PKC = window.PublicKeyCredential;
    const publicKey = typeof PKC.parseRequestOptionsFromJSON === 'function'
      ? PKC.parseRequestOptionsFromJSON(o.options) : requestOptions(o.options);
    const cred = await navigator.credentials.get({ publicKey });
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

// First-run wizard (blank database: users == 0).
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
  const sEmail = $('#setup-email');
  const sLogin = $('#setup-login');
  const sCode = $('#setup-code');
  const sCode2 = $('#setup-code2');
  const setSetupMsg = (text, err) => {
    if (!setupMsg) return;
    setupMsg.textContent = text || '';
    setupMsg.classList.toggle('err', !!err);
  };
  sEmail && sEmail.addEventListener('blur', () => {
    if (sLogin && !sLogin.value.trim() && sEmail.value.includes('@')) {
      sLogin.value = sEmail.value.split('@')[0].toLowerCase().replace(/[^a-z0-9-]+/g, '-').replace(/^-|-$/g, '').slice(0, 63);
    }
  });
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

// -- secondary menu
// -------------------------------------------------------------------------
// Rare actions behind "⋯": Appearance, People, Enrollments, Machines, Connections, Lock.
// Escape and click outside close it; arrows walk the entries (left/right: the Appearance
// segment, in theme.js).

const menuBtn = $('#menu-btn');
const menuPop = $('#menu-pop');

function closeMenu() {
  if (!menuPop || menuPop.hidden) return;
  menuPop.hidden = true;
  menuBtn.setAttribute('aria-expanded', 'false');
}

function openMenu() {
  menuPop.hidden = false;
  menuBtn.setAttribute('aria-expanded', 'true');
  const target = $('[data-theme-choix].on', menuPop) || $('button:not([hidden])', menuPop);
  if (target) target.focus({ preventScroll: true });
}

function menuEntries() {
  return $$('button', menuPop).filter((b) => !b.hidden && !b.hasAttribute('data-theme-choix'));
}

// From 1840 px (also covers the PWA window maximized to 1916 px on a 1920×1080 screen), tabs
// fit on two lines and the eighth cell (under Machines, to the right of Sessions) hosts the
// ⋯ menu as an "Options" tab. Elsewhere, it stays at the end of the header.
const SCREEN_LARGE = window.matchMedia('(min-width: 1840px)');
function placeMenu() {
  const wrap = menuBtn && menuBtn.closest('.menu-wrap');
  const nav = $('header.top .nav');
  const head = $('header.top');
  if (!wrap || !nav || !head) return;
  const inside = SCREEN_LARGE.matches;
  wrap.classList.toggle('in-nav', inside);
  if (inside && wrap.parentNode !== nav) nav.appendChild(wrap);
  else if (!inside && wrap.parentNode !== head) head.appendChild(wrap);
}
placeMenu();
SCREEN_LARGE.addEventListener('change', placeMenu);

if (menuBtn && menuPop) {
  menuBtn.addEventListener('click', (ev) => {
    ev.stopPropagation();
    if (menuPop.hidden) openMenu(); else closeMenu();
  });
  menuPop.addEventListener('click', (ev) => { if (ev.target.closest('button')) closeMenu(); });
  document.addEventListener('click', (ev) => {
    if (!menuPop.hidden && !ev.target.closest('.menu-wrap')) closeMenu();
  });
  document.addEventListener('keydown', (ev) => {
    if (menuPop.hidden) return;
    if (ev.key === 'Escape') {
      closeMenu();
      menuBtn.focus();
      return;
    }
    if (ev.key !== 'ArrowDown' && ev.key !== 'ArrowUp') return;
    const inside = menuPop.contains(document.activeElement) || document.activeElement === menuBtn;
    if (!inside) return;
    const entryList = menuEntries();
    const theme = $('[data-theme-choix].on', menuPop) || $('[data-theme-choix]', menuPop);
    const onTheme = document.activeElement && document.activeElement.hasAttribute('data-theme-choix');
    const i = entryList.indexOf(document.activeElement);
    if (!onTheme && i < 0 && document.activeElement !== menuBtn) return;
    ev.preventDefault();
    ev.stopPropagation();
    if (ev.key === 'ArrowDown') {
      if (onTheme || document.activeElement === menuBtn) (entryList[0] || theme).focus();
      else if (i < entryList.length - 1) entryList[i + 1].focus();
      else if (theme) theme.focus();
    } else if (onTheme || document.activeElement === menuBtn) (entryList[entryList.length - 1] || theme).focus();
    else if (i > 0) entryList[i - 1].focus();
    else if (theme) theme.focus();
  });
}

// -- navigation
// -------------------------------------------------------------------------------

// The Machines tab (the machines, their tools, their projects, their sessions, the
// administration of each, the installation, the enrollment desk). The screen is called
// "Machines" for the user; the tab carries the same name everywhere (paths and internal
// names keep "postes"). Its badge: the machine codes waiting for a decision (the platform
// admin alone reads them). Set here, before wiring the tabs, as long as index.html does not
// carry it itself.
(function setTabMachines() {
  const nav = $('.nav');
  if (nav && !$('.tab[data-view="postes"]', nav)) {
    // before "Plus" (hidden on desktop), at the end of visible tabs
    nav.insertBefore(h('button', { class: 'tab', type: 'button', dataset: { view: 'postes' } },
      'Machines', h('span', { class: 'badge', 'data-badge': '', hidden: true })), $('#plus-btn', nav));
  }
  const main = $('main');
  if (main && !$('#view-postes')) {
    main.append(h('section', { class: 'view', id: 'view-postes', 'aria-label': 'Machines' }));
  }
})();

// On phones, the bottom bar keeps For You, Threads, Documents, Sessions and "Plus"; Network,
// Conso., Projects, Subscriptions and Machines move into the #plus-pop panel above the bar
// (agora.css only shows "Plus" below 640 px). A tap on a line leads there (the common wiring
// of `.menu-item[data-view]`, below), a tap elsewhere closes; "Plus" is the current tab when
// one of them is on screen, and relays their badges: the total on "Plus", each one's own on
// its line.
const MORE_VIEWS = ['reseau', 'personnes', 'consommation', 'depots', 'abonnements', 'postes'];
const moreBtn = $('#plus-btn');
const popMore = $('#plus-pop');

function closeMore() {
  if (!popMore || popMore.hidden) return;
  popMore.hidden = true;
  moreBtn.setAttribute('aria-expanded', 'false');
}

function markMore(view) {
  if (moreBtn) moreBtn.classList.toggle('on', MORE_VIEWS.includes(view));
}

function relayPillsMore() {
  if (!moreBtn || !popMore) return;
  let total = 0;
  for (const v of MORE_VIEWS) {
    const b = $('.nav .tab[data-view="' + v + '"] .badge:not([hidden])');
    const t = b ? b.textContent.trim() : '';
    const n = t ? (parseInt(t, 10) || 1) : 0;
    const line = $('.more-item[data-view="' + v + '"] [data-plus-ligne]', popMore);
    if (line) { line.textContent = t; line.hidden = !n; }
    total += n;
  }
  const pt = $('[data-plus-badge]', moreBtn);
  if (pt) { pt.textContent = total ? String(total) : ''; pt.hidden = !total; }
}

if (moreBtn && popMore) {
  moreBtn.addEventListener('click', (ev) => {
    ev.stopPropagation();
    if (!popMore.hidden) { closeMore(); return; }
    relayPillsMore();
    popMore.hidden = false;
    moreBtn.setAttribute('aria-expanded', 'true');
  });
  popMore.addEventListener('click', (ev) => { if (ev.target.closest('button')) closeMore(); });
  document.addEventListener('click', (ev) => {
    if (!popMore.hidden && !ev.target.closest('#plus-pop')) closeMore();
  });
  document.addEventListener('keydown', (ev) => {
    if (ev.key === 'Escape' && !popMore.hidden) { closeMore(); moreBtn.focus(); }
  });
  // A badge set later on one of the three tabs moves onto "Plus".
  const tabs = MORE_VIEWS.map((v) => $('.nav .tab[data-view="' + v + '"]')).filter(Boolean);
  const obs = typeof MutationObserver === 'function' ? new MutationObserver(relayPillsMore) : null;
  if (obs) for (const o of tabs) obs.observe(o, { subtree: true, childList: true, characterData: true, attributes: true, attributeFilter: ['hidden'] });
}

// Panel icons, for a menu still in the former format (button = a word). The current HTML
// already carries them: we do not rewrite.
const MENU_ICONS = {
  personnes: [['circle', { cx: '9', cy: '9', r: '3.2' }],
    ['path', { d: 'M3 19c.9-3 3.2-4.5 6-4.5s5.1 1.5 6 4.5M16 6.5a3 3 0 0 1 0 5.6M18 14.8c1.4.6 2.4 2 3 4.2' }]],
  enroll: [['path', { d: 'M12 3 4 7v5c0 4.5 3.4 8 8 9 4.6-1 8-4.5 8-9V7z' }],
    ['path', { d: 'm9 12 2 2 4-4' }]],
  connexions: [['path', { d: 'M4 6h16M4 12h16M4 18h10' }]],
  verrou: [['rect', { x: '5', y: '11', width: '14', height: '9', rx: '2' }],
    ['path', { d: 'M8 11V8a4 4 0 0 1 8 0v3' }]],
};
const MENU_HELPS = {
  personnes: ['menu.personnes', 'menu.personnes_aide'],
  connexions: ['menu.connexions', 'menu.connexions_aide'],
  verrou: ['menu.lock', 'menu.lock_aide'],
};

function svgMenu(key) {
  const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
  svg.setAttribute('viewBox', '0 0 24 24');
  svg.setAttribute('aria-hidden', 'true');
  for (const [tag, attrs] of MENU_ICONS[key]) {
    const el = document.createElementNS('http://www.w3.org/2000/svg', tag);
    for (const [k, v] of Object.entries(attrs)) el.setAttribute(k, v);
    svg.appendChild(el);
  }
  return svg;
}

/** Sets icon and help line if the entry is still a bare label. */
function dressEntry(btn, key) {
  if (!btn) return;
  if (key === 'verrou') btn.classList.add('menu-lock');
  if ($('.menu-help', btn)) return;
  const badge = $('[data-badge]', btn);
  const [name, help] = MENU_HELPS[key].map((k) => tp(k));
  clear(btn);
  btn.append(
    h('span', { class: 'menu-ic', 'aria-hidden': 'true' }, svgMenu(key)),
    h('span', { class: 'menu-txt' },
      h('span', { class: 'menu-name', text: name }),
      h('span', { class: 'menu-help', text: help })),
  );
  if (badge) { badge.classList.add('menu-bd'); btn.append(badge); }
}

function createEntry(key, attrs) {
  const btn = h('button', { class: 'menu-item', type: 'button', role: 'menuitem', ...attrs });
  dressEntry(btn, key);
  return btn;
}

// "Teams" (organizations, teams, shared agents, invitations) is a top-level tab; ensure
// the view container and guest arrival link on the lock screen exist.
(function setEntryPeople() {
  const nav = $('header.top .nav');
  if (nav && !$('.tab[data-view="personnes"]', nav)) {
    const after = $('.tab[data-view="reseau"]', nav);
    const btn = h('button', { class: 'tab', type: 'button', dataset: { view: 'personnes' }, text: tp('nav.personnes') });
    if (after && after.nextSibling) nav.insertBefore(btn, after.nextSibling);
    else nav.insertBefore(btn, $('#plus-btn', nav));
  }
  const main = $('main');
  if (main && !$('#view-personnes')) {
    main.append(h('section', { class: 'view', id: 'view-personnes', 'aria-label': tp('nav.personnes') }));
  }
  // A guest's arrival, from the code screen.
  const box = $('.lock-box', lock);
  if (box && !$('.lock-invitation', box)) {
    box.appendChild(h('button', { class: 'link lock-invitation', type: 'button', text: tp('lock.have_invitation'),
      onclick: () => arrival('', null) }));
  }
})();

// "Connections" (the log of sign-ins to the interface), in the "⋯" menu, before "Lock".
(function setEntryLogins() {
  const menu = $('#menu-pop');
  const lock = $('#lock-btn');
  if (menu && lock && !$('.menu-item[data-view="connexions"]', menu)) {
    menu.insertBefore(createEntry('connexions', { dataset: { view: 'connexions' } }), lock);
  }
  const main = $('main');
  if (main && !$('#view-connexions')) {
    main.append(h('section', { class: 'view', id: 'view-connexions', 'aria-label': tp('menu.connexions') }));
  }
})();

// "Appearance" and "Language" at the top of the "⋯" menu.
(function setLook() {
  const menu = $('#menu-pop');
  if (menu && !$('.menu-theme', menu)) menu.insertBefore(themeGroup(), menu.firstChild);
  const theme = menu && $('.menu-theme', menu);
  if (theme && !$('.menu-lang', menu)) theme.after(languageGroup());
})();

// Separators, "Escape to close" footer, and dressing of still-bare entries.
(function menuPanel() {
  const menu = $('#menu-pop');
  if (!menu) return;
  dressEntry($('.menu-item[data-view="personnes"]', menu), 'personnes');
  dressEntry($('.menu-item[data-view="connexions"]', menu), 'connexions');
  dressEntry($('#lock-btn'), 'verrou');
  const theme = $('.menu-theme', menu);
  if (theme && !(theme.nextElementSibling && theme.nextElementSibling.classList.contains('menu-sep'))) {
    theme.after(h('div', { class: 'menu-sep', role: 'separator' }));
  }
  const lock = $('#lock-btn');
  if (lock && !(lock.previousElementSibling && lock.previousElementSibling.classList.contains('menu-sep'))) {
    lock.before(h('div', { class: 'menu-sep', role: 'separator' }));
  }
  if (!$('.menu-footer', menu)) {
    menu.appendChild(h('div', { class: 'menu-footer' }, h('kbd', { text: tp('menu.esc') }), tp('menu.close')));
  }
})();

// "Attachments in the thread" under Language / Appearance (attachments.js; hidden without server
// v67).
(function setDisplayAttachments() {
  const anchor = $('#menu-pop .menu-lang') || $('#menu-pop .menu-theme');
  if (anchor && !$('#menu-pop .menu-affichage')) anchor.after(displayGroup());
})();
applyLanguageDom();

// "For You" is the home: empty or unknown path, it is this one. Screens are real paths
// (`/threads/118`), no longer fragments; former French addresses are rewritten by
// `canonicalPath` (paths-pure.js) before the table is read.
const VIEWS = { '': 'pourtoi', network: 'reseau', usage: 'consommation', threads: 'threads', documents: 'documents', document: 'document', machines: 'postes', sessions: 'sessions', projects: 'depots', subscriptions: 'abonnements', admin: 'admin', people: 'personnes', logins: 'connexions' };
const PATH_OF = { pourtoi: '', reseau: 'network', consommation: 'usage', threads: 'threads', documents: 'documents', postes: 'machines', sessions: 'sessions', depots: 'projects', abonnements: 'subscriptions', admin: 'admin', personnes: 'people', connexions: 'logins' };

// `[data-view]` on tabs too: "Plus" has no screen.
$$('.tab[data-view], .menu-item[data-view]').forEach((t) => t.addEventListener('click', () => {
  navigate('/' + PATH_OF[t.dataset.view]);
}));

// The screen follows the path: an interface action (`naviguer`, core.js), the browser's
// back or forward (popstate).
addEventListener('agora:navigation', () => { if (!appEl.hidden) route(); });
addEventListener('popstate', () => { if (!appEl.hidden) route(); });

// Nowhere in the application does a file dropped by mistake open the browser on it (drop
// zones take the gesture first, to say their effect).
forbidOpeningFile();

// An internal link (`<a href="/threads/12">`) changes screen without reloading the page;
// Ctrl/Cmd-click, middle click or target=_blank keep the browser behavior (a real path also
// opens in a new tab).
document.addEventListener('click', (ev) => {
  if (ev.defaultPrevented || ev.button !== 0 || ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey) return;
  const a = ev.target.closest && ev.target.closest('a[href]');
  if (!a || (a.target && a.target !== '_self') || a.hasAttribute('download')) return;
  const filePath = innerPath(a.href, location.origin);
  if (filePath === null) return;
  ev.preventDefault();
  navigate(filePath);
});

// The target of a clicked reference. The server answers "not found" for an unknown object
// and for one the viewer cannot see alike: the same notice, no existence leak.
let lastScreen = null;  // the last screen routed, where a reference that leads nowhere returns
async function followRef(ref) {
  const lost = () => {
    navigate(lastScreen || '/', true);
    const note = h('div', { class: 'copy-notice refus', role: 'status', text: tp('ref.not_found') });
    document.body.appendChild(note);
    setTimeout(() => note.remove(), 3500);
  };
  if (!ref) { lost(); return; }
  try {
    const r = await api('GET', resolvePath(ref.kind, ref.id));
    const tid = r && Number(r.thread_id);
    if (tid > 0) navigate(resolvedPath(ref.kind, ref.id, tid), true); else lost();
  } catch (e) { lost(); }
}

// `prete`: the "pour-toi" response already started at the beginning, consumed by the first
// mounting of the screen; other calls (navigation, back) carry none and let it reread.
function route(ready) {
  // A former address (bookmark, old link, push notification) is rewritten in place.
  const renamed = canonicalPath(location.pathname);
  if (renamed !== null) history.replaceState(null, '', renamed + location.search + location.hash);
  const shares = pathParts(location.pathname);
  const [head, sub] = shares;
  // /go/<msg|doc>/<id>: a reference clicked in a text; resolved here, then replaced by the
  // thread address (no history entry, Back skips it).
  if (head === 'go') { followRef(parseGoPath(location.pathname)); return; }
  lastScreen = location.pathname + location.search + location.hash;
  const view = VIEWS[head] || 'pourtoi';
  // /projects/12 opens the sheet of a project, /projects/sans-fiche/<machine>/<key> a
  // project a machine declares without one: said before the read that draws the screen.
  if (view === 'depots') askProject(projectsTarget(shares.slice(1)));
  // /machines/tools/codex opens the sheet of a tool, /machines/tools compares them.
  if (view === 'postes') askMachines(shares.slice(1), current === 'postes');
  const wasThreads = current === 'threads';
  setThreadId(view === 'threads' && /^\d+$/.test(sub || '') ? Number(sub) : null);
  // The page of a document carried both numbers: the origin thread (the "back" button) and
  // the document. Every document now opens in THE LAYER of its thread: the old address
  // redirects there (without a history entry: an older bookmark lands in the same place), a
  // broken address falls back to the threads.
  setDocRef(view === 'document' && /^\d+$/.test(shares[1] || '') && /^\d+$/.test(shares[2] || '')
    ? { fil: Number(shares[1]), doc: Number(shares[2]) } : null);
  if (view === 'document') {
    navigate(docRef ? `/threads/${docRef.fil}/doc/d${docRef.doc}` : '/threads', true);
    return;
  }
  setCurrent(view);
  syncContextFilterView();
  // The 1:1 dialog does not survive leaving the Network view: the scene it targeted is no
  // longer there.
  if (view !== 'reseau') closeDialogOneForOne();
  $$('.tab, .menu-item[data-view]').forEach((t) => t.classList.toggle('on', t.dataset.view === view));
  markMore(view);
  closeMore();
  $$('.view').forEach((v) => v.classList.toggle('on', v.id === 'view-' + view));
  // The thread document layer: /threads/<id>/doc/t5 (deck), /threads/<id>/doc/d73 (Markdown) or
  // /threads/<id>/files (the exchanged files). The server serves the page for any screen
  // path (fallback of app.py, chemins.est_chemin_ecran): direct reload works, with no route
  // to add. Mounts, replaces or unmounts; the browser's Back button responds like the
  // breadcrumb arrow.
  const layerRef = view === 'threads' && threadId !== null ? refFromPath(shares) : null;
  // docRef: a Markdown document is open there; the action signal rereads its remarks
  // (change-pure.js, afterAction).
  setDocRef(layerRef && /^d\d+$/.test(layerRef) ? { fil: threadId, doc: Number(layerRef.slice(1)) } : null);
  if (view === 'threads') updateLayerDocument(threadId !== null ? { tid: threadId, ref: layerRef } : null);
  if (view === 'threads' && wasThreads) return openThread(true); // we stay in the threads
  // The 3D scene and its rAF loop stop when its tab is left (they resume on return): neither
  // GPU nor 60 Hz callbacks outside `/reseau`.
  if (view === 'reseau') resumeScene(); else pauseScene();
  // The 3D bundle only arrives at the first opening of the view.
  if (view === 'reseau') loadBundle3d();
  load(view, true, undefined, ready);
  // On another screen (a thread opened directly), the "pour-toi" response started at the
  // beginning is not lost: the thread's questions use it without waiting for the 5 s
  // heartbeat.
  if (ready && view !== 'pourtoi') refreshForYou(undefined, undefined, ready);
}

let documentsView = null;

// The view mounts once and rereads in place: coming back from a document finds the chip,
// filters and position in the list again.
function loadDocuments(full, opts) {
  const el = $('#view-documents');
  if (!el) return;
  if (!documentsView) {
    clear(el);
    documentsView = mountDocuments(el, {
      lire: (filePath, options) => api('GET', filePath, undefined, options),
      envoyer: (filePath, body) => api('POST', filePath, body),
      surComptes: (accounts) => setBadgeDocuments(badgeDocuments({ counts: accounts })),
    });
    return;
  }
  documentsView.relire(full ? undefined : opts);
}

// The Documents tab badge, the new ones for you (neither notes nor modified), in cyan like
// the "new" dot.
function setBadgeDocuments(n) {
  const tab = $('.nav .tab[data-view="documents"]');
  if (!tab) return;
  let b = $('[data-docs-badge]', tab);
  if (!b) tab.append(b = h('span', { class: 'badge docs-badge', 'data-docs-badge': '' }));
  b.textContent = String(n);
  b.hidden = !n;
  b.title = n ? tn('app.badge_new_for_you', n) : '';
}

async function refreshBadgeDocuments() {
  try {
    setBadgeDocuments(badgeDocuments(await api('GET', DOCUMENTS_BADGE_PATH, undefined, POLL_DELAY)));
  } catch (e) { /* the badge will wait */ }
}

function loadInternal(view, full, opts, ready) {
  if (view === 'pourtoi') return refreshForYou(full, opts, ready);
  if (view === 'documents') return loadDocuments(full, opts);
  if (view === 'reseau') return loadNetwork(opts);
  if (view === 'threads') return full ? loadThreads() : refreshThreads(opts);
  // A document no longer moves: only its address now counts, the layer of its thread, which
  // only navigation mounts; its remarks reread themselves (documents-screen.js).
  // The cloisonned /admin console: strictly the platform administrator (the
  // server seals it too; a non-admin is sent back home).
  if (view === 'admin') return loadAdminConsole(opts);
  if (view === 'postes') return loadMachineScreen(opts);
  if (view === 'abonnements') return loadSubscriptions(opts);
  if (view === 'depots') return loadRepositories(opts);
  if (view === 'sessions') return loadSessions(full, opts);
  if (view === 'consommation') return loadUsage(full, opts);
  if (view === 'personnes') return loadPeople(opts);
  if (view === 'connexions') return loadLogins(opts);
}

function load(view, full, opts, ready) {
  if (!full) return loadInternal(view, full, opts, ready);
  return measureRenderedView(view, () => loadInternal(view, full, opts, ready));
}

// -- refresh
// ------------------------------------------------------------------------------------

const PT_POLL_MS = 5000;    // "For You"

// Each poll skips its tick if the previous one has not returned: when the network stalls,
// requests no longer pile up. All reads launched under a guard carry the timeout
// (POLL_DELAY_MS): beyond it, a missed tick, without ever lighting the resume banner. The
// first load of a view by the user takes none.
const POLL_DELAY = { delaiMs: POLL_DELAY_MS };
const viewsGuard = createGuard();    // the displayed view (the POLL_MS beat)
const forYouGuard = createGuard(); // "For You" and the followed thread, at 5 s
const recentsGuard = createGuard(); // the recent Network messages, at 2 s
const versionGuard = createGuard(); // the front version, every minute

function startPolling() {
  stopPolling();
  // During an Agora restart, reruns stay quiet: the view keeps its content, "agora:reprise"
  // rereads it on return.
  const beatView = () => {
    if (current === 'pourtoi') return; // its own cadence is 5 s (below)
    const el = $('#view-' + current);
    const zone = pollZone(current);
    if (busy(zone ? $(zone, el) || el : el)) return;
    viewsGuard.passer(() => load(current, false, POLL_DELAY));
  };
  registerPoll('views', () => {
    refreshBadge();
    if (current !== 'documents') refreshBadgeDocuments(); // the view sets it at each read
    beatView();
  }, {
    intervalMs: POLL_MS,
    sse: 'slow',
    respectHidden: true,
    respectResuming: true,
    when: () => !appEl.hidden,
  });
  // Machines: no SSE event carries a machine's state, so while the screen is shown it keeps
  // the 20 s beat instead of the slowed one.
  registerPoll('views-fast', beatView, {
    intervalMs: POLL_MS,
    sse: 'keep',
    respectHidden: true,
    respectResuming: true,
    when: () => !appEl.hidden && viewNeedsFastBeat(current),
  });
  // "For You": its own cadence, queried even from another tab of the interface (badge, title
  // and notifications live everywhere), but only when the browser tab is visible. Both reads
  // leave together (in parallel, as before the guard).
  registerPoll('for-you', () => {
    forYouGuard.passer(set(() => refreshForYou(undefined, POLL_DELAY),
      () => followThread()));
  }, {
    intervalMs: PT_POLL_MS,
    sse: 'slow',
    respectHidden: true,
    respectResuming: true,
    when: () => !appEl.hidden,
  });
}

// New front version: the code is loaded only once per page; when it changes on the server, a
// banner offers to reload.
let viewVersion = null;
async function verifyVersion() {
  let v;
  try { v = (await api('GET', '/api/v3/ui/version', undefined, POLL_DELAY)).version; } catch (e) { return; }
  if (viewVersion === null) { viewVersion = v; return; }
  if (v !== viewVersion && !$('#bandeau-version')) {
    document.body.appendChild(h('div', { id: 'bandeau-version', class: 'version-banner', role: 'status' },
      tp('app.new_ui_version'),
      h('button', { class: 'btn small primary', type: 'button', text: tp('app.reload'),
        onclick: () => location.reload() })));
  }
}
registerPoll('version', () => { versionGuard.passer(verifyVersion); }, {
  intervalMs: 60000,
  sse: 'keep',
  respectHidden: true,
  respectResuming: true,
});

// The Network balls: messages written since the last read, every 2 s while the Network tab
// is open. Also deliveries (`delivered_at`, resume point); the scene turns them into electrons,
// both ways (`networkActivity`). On entering the view and returning to a hidden page, the
// read is cold (`since_s`): only the last seconds are replayed.
const networkReading = createReading();
async function followMessages() {
  if (current !== 'reseau' || !graph.G || document.hidden || appEl.hidden || inResumption()) return;
  const reading = prepareReading(networkReading, Date.now());
  let r;
  try {
    r = await api('GET', '/api/v3/ui/recent?' + reading.params.join('&'), undefined, POLL_DELAY);
  } catch (e) { return; }
  recordReading(networkReading, r, Date.now());
  if (r && r.activity_rev !== undefined) followRevisionActivity(r.activity_rev);
  networkActivity(r, reading.reprise);
}
registerPoll('network-recent', () => { recentsGuard.passer(followMessages); }, {
  intervalMs: 2000,
  sse: 'keep',
  respectHidden: true,
  respectResuming: true,
  when: () => current === 'reseau' && !!graph.G && !appEl.hidden,
});

function stopPolling() {
  unregisterPoll('views-fast');
  unregisterPoll('views');
  unregisterPoll('for-you');
}

// Agora is back (core.js): the view rereads as on returning to the tab, without touching a
// view where the user is acting; the version is reread (a restart often delivers a new
// interface).
window.addEventListener('agora:reprise', () => {
  if (appEl.hidden) return;
  verifyVersion();
  refreshForYou();
  if (current && current !== 'pourtoi' && !busy($('#view-' + current))) {
    refreshBadge();
    load(current, false);
  }
});

document.addEventListener('visibilitychange', () => {
  if (document.hidden || appEl.hidden) return;
  refreshForYou();
  if (current && current !== 'pourtoi' && !busy($('#view-' + current))) {
    refreshBadge();
    load(current, false);
  }
});

function applyRole(user) {
  setPlatformAdmin(!user || user.platform_admin !== false);
  setCurrentUser(user || null);
  setHuman(user && user.login);
  // The Admin tab (and the Options re-entry) follow the signed-in account and
  // the admin / standard-user view mode (admin-console.js).
  syncAdminChrome(user || null);
}

// The badge is a poll like the others: its GET carries the timeout, and if it drags, the
// identical one of the next tick merges into it (single-flight, core-pure.js), so nothing
// piles up.
async function refreshBadge() {
  if (!isPlatformAdmin()) return;
  try {
    const p = await api('GET', '/api/v3/admin/enrollments?limit=1', undefined, POLL_DELAY);
    setBadge(p.total);
  } catch (e) { /* the badge will wait */ }
}

// Live language switch: redraws the current view without reloading the page.
addEventListener('agora:lang', () => {
  if (!appEl.hidden && current) load(current, true);
});

// -- startup
// ---------------------------------------------------------------------------------------

function showApp(user, ready) {
  reopenApi(); // the session is (re)opened: calls leave again
  if (user) applyRole(user);
  else call('GET', '/api/v3/ui/session').then((s) => { applyRole(s.user); refreshBadge(); }, () => {});
  verifyVersion();
  lock.hidden = true;
  appEl.hidden = false;
  route(ready); // the "pour-toi" response, started with the session, was waiting here
  refreshBadge();
  if (current !== 'documents') refreshBadgeDocuments();
  startPlans(); // the header plans, at their own cadence
  startActivity(); // who is working, in the header and the thread
  startSuccessorAuto(); // the automatic handoff switch, in the header
  startContextFilter(); // the Work / Personal switches, next to it
  startTelemetrie(); // front auditor (freezes, API waits, slow renderings)
  followMachines(); // without a machine, neither Network, Conso., Sessions nor Machines
  startPolling();
  startSse();
  armNotification(); // permission requested at the first gesture
}

// A newcomer without a machine (hence without a session: a session lives on one's own
// A newcomer without a machine sees neither the machine-only tabs (Consumption, Sessions,
// Subscriptions) nor "Auto handoff", while keeping Machines (where to connect one) and
// Network (shared team threads) visible; machine tabs appear at their first machine (reread every minute).
// `/api/v3/machines` only returns the user's machines. By default everything is shown: a read
// failure removes nothing (the existing user's view does not change).
function followMachines() {
  registerPoll('machines', () => { readMachines(); }, {
    intervalMs: 60000,
    sse: 'keep',
    respectHidden: true,
    when: () => !appEl.hidden,
  });
  readMachines();
}
async function readMachines() {
  let d;
  try { d = await api('GET', '/api/v3/machines', undefined, POLL_DELAY); } catch (e) { return; }
  const without = noMachine(d);
  appEl.classList.toggle('without-machine', without);
  // A machine is there: nothing left to watch for (no rereading for existing users).
  if (!without) unregisterPoll('machines');
}

async function start() {
  // An old `#fils/118` link (bookmark, `/v2/ui/#fils/118` redirected to `/#fils/118`)
  // becomes `/threads/118`, without a history entry.
  const converti = pathFromHash(location.hash);
  if (converti !== null && location.pathname === '/') history.replaceState(null, '', converti);
  // "pour-toi" leaves at the same time as the session: the old start queued them, a lost
  // round trip (0.3 to 0.5 s in 4G). Its response is only displayed once the session is
  // confirmed, and a 401 keeps the code screen. An invitation decides the screen: `ouvrir`
  // does not overtake it. ("Appearance" is already read at module load, hence in parallel.)
  const invitationData = linkCode();
  let s;
  try {
    s = await startUp(() => call('GET', '/api/v3/ui/session'),
      () => call('GET', '/api/v3/ui/for-you'),
      invitationData === null ? (answer, ready) => showApp(answer.user, ready) : null);
  } catch (e) {
    lock.hidden = false;
    setLockMsg(e.body.why || tp('lock.unreachable'), true);
    return;
  }
  if (s.lang) setLanguageServer(s.lang);
  showPasskey(s.passkeys); // also for a later relock
  // the identifier is also asked on the code screen reached by cancelling an invitation
  if (!s.authenticated) showLogin(s.login_required);
  // An invitation link (`/#invitation=<code>`) opens the arrival screen, signed in or not.
  if (invitationData !== null) {
    if (s.authenticated) applyRole(s.user);
    arrival(invitationData, s.authenticated ? s.user : null);
    return;
  }
  if (s.authenticated) return; // ouvrir has already mounted the interface
  if (s.setup_required) {
    showSetup();
    return;
  }
  showLock('');
  if (!s.code_defined) {
    setLockMsg(tp('lock.no_code_defined', { cmd: 'agora-server --set-ui-code' }), true);
  } else if (s.locked_for_s) {
    countdown(s.locked_for_s);
  } else {
    setLockMsg(tp('lock.enter_code'));
  }
}

/**
 * The guest arrival screen; then "People". Cancelled: the previous screen (the application
 * if a session is open, else the code).
 */
function arrival(code, connected) {
  lock.hidden = true;
  appEl.hidden = true;
  openInvitation(code, connected, (r) => {
    navigate('/people');
    showApp(r.new_user ? { platform_admin: false } : null);
  }, () => { if (connected) showApp(connected); else showLock(tp('lock.enter_code')); });
}

start();
