/*
 * Odea v2 — the user's interface, app.js:
 * Application entry point: SPA router, lazy dynamic screen loaders (keeping heavy secondary
 * screens out of the static boot graph), polling/SSE orchestration, version check, role
 * setup, and startup sequence. Auth/lock/setup flows live in `app-auth.js`; header menu and
 * navigation chrome live in `app-chrome.js`.
 *
 * Native ES module, no build tool; served as a closed list by `web/pwa/sw.js`.
 */

import { $, $$, api, call, h, inResumption, navigate, reopenApi } from './core.js';
import { appEl, busy, current, docRef, isPlatformAdmin, POLL_MS, setBadge,
  setCurrent, setCurrentUser, setDocRef, setPlatformAdmin, setThreadId, threadId } from './state.js';
import { registerPoll, unregisterPoll } from './poll.js';
import { viewNeedsFastBeat } from './poll-pure.js';
import { startSse, stopSse } from './sse.js';
import { createGuard, POLL_DELAY_MS, pollZone, set } from './core-pure.js';
import { startUp } from './startup-pure.js';
import { canonicalPath, innerPath, pathFromHash, pathParts } from './paths-pure.js';
import { isSameThreadPath } from './anchor-pure.js';
import { parseGoPath, resolvedPath, resolvePath } from './refs-pure.js';
import { armNotification, refreshForYou } from './for-you.js';
import { openThread } from './thread-list.js';
import { followThread, setHuman } from './thread.js';
import { refFromPath } from './documents-screen-pure.js';
import { startPlans } from './plans.js';
import { followRevisionActivity, startActivity } from './activity.js';
import { startSuccessorAuto } from './auto-handoff.js';
import { startContextFilter, syncContextFilterView } from './context-filter.js';
import { startTelemetrie } from './telemetry.js';
import { askMachines } from './machines.js';
import { projectsTarget } from './repositories-pure.js';
import { noMachine } from './first-day-pure.js';
import { setLanguageServer } from './i18n.js';
import { tp } from './i18n-pure.js';
import { forbidOpeningFile } from './attachments.js';
import { initAuth } from './app-auth.js';
import { initChrome } from './app-chrome.js';
import { routeOfScreen, viewForPathHead } from './screens-pure.js';
import { followNetworkActivity, hasNetworkGraph, loadScreen, refreshBadgeDocuments,
  setProjectsTarget, syncAdminRole, syncNetworkScene, syncThreadsDocsLayer } from './screens.js';
import './composer.js';
import './participants.js';
import './messages.js';

// -- auth & header chrome bootstrap -------------------------------------------------------

let chromeApi = null;
const auth = initAuth({
  showApp: (user, ready) => showApp(user, ready),
  stopPolling: () => stopPolling(),
  stopSse,
  closeMenu: () => { if (chromeApi) chromeApi.closeMenu(); },
});
chromeApi = initChrome({
  lock: auth.lock,
  onGuestArrival: (code, connected) => arrival(code, connected),
});

// -- navigation & routing -----------------------------------------------------------------

$$('.tab[data-view], .menu-item[data-view]').forEach((t) => t.addEventListener('click', () => {
  navigate('/' + routeOfScreen(t.dataset.view));
}));

addEventListener('odea:navigation', () => { if (!appEl.hidden) route(); });
addEventListener('popstate', () => { if (!appEl.hidden) route(); });

forbidOpeningFile();

document.addEventListener('click', (ev) => {
  if (ev.defaultPrevented || ev.button !== 0 || ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey) return;
  const target = /** @type {Element} */ (ev.target);
  const a = /** @type {HTMLAnchorElement|null} */ (target.closest && target.closest('a[href]'));
  if (!a || (a.target && a.target !== '_self') || a.hasAttribute('download')) return;
  const filePath = innerPath(a.href, location.origin);
  if (filePath === null) return;
  ev.preventDefault();
  // A link to the open thread itself: nothing would change, the thread shows its latest message.
  if (isSameThreadPath(location.pathname + location.search + location.hash, filePath)) {
    dispatchEvent(new Event('odea:thread-reveal'));
    return;
  }
  navigate(filePath);
});

let lastScreen = null;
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

function route(ready) {
  const renamed = canonicalPath(location.pathname);
  if (renamed !== null) history.replaceState(null, '', renamed + location.search + location.hash);
  const shares = pathParts(location.pathname);
  const [head, sub] = shares;
  if (head === 'go') { followRef(parseGoPath(location.pathname)); return; }
  if (head === 'document') {
    const validDoc = /^\d+$/.test(shares[1] || '') && /^\d+$/.test(shares[2] || '');
    setDocRef(validDoc ? { fil: Number(shares[1]), doc: Number(shares[2]) } : null);
    navigate(docRef ? `/threads/${docRef.fil}/doc/d${docRef.doc}` : '/threads', true);
    return;
  }
  lastScreen = location.pathname + location.search + location.hash;
  const view = viewForPathHead(head);
  if (view === 'depots') setProjectsTarget(projectsTarget(shares.slice(1)));
  if (view === 'postes') askMachines(shares.slice(1), current === 'postes');
  const wasThreads = current === 'threads';
  setThreadId(view === 'threads' && /^\d+$/.test(sub || '') ? Number(sub) : null);
  setCurrent(view);
  syncContextFilterView();
  $$('.tab, .menu-item[data-view]').forEach((t) => t.classList.toggle('on', t.dataset.view === view));
  chromeApi.markMore(view);
  chromeApi.closeMore();
  $$('.view').forEach((v) => v.classList.toggle('on', v.id === 'view-' + view));
  const layerRef = view === 'threads' && threadId !== null ? refFromPath(shares) : null;
  setDocRef(layerRef && /^d\d+$/.test(layerRef) ? { fil: threadId, doc: Number(layerRef.slice(1)) } : null);
  if (view === 'threads') syncThreadsDocsLayer(threadId !== null ? { tid: threadId, ref: layerRef } : null);
  syncNetworkScene(view);
  if (view === 'threads' && wasThreads) return openThread(true);
  loadScreen(view, true, undefined, ready);
  if (ready && view !== 'pourtoi') refreshForYou(undefined, undefined, ready);
}

// -- refresh & polling --------------------------------------------------------------------

const PT_POLL_MS = 5000;
const POLL_DELAY = { delaiMs: POLL_DELAY_MS };
const viewsGuard = createGuard();
const forYouGuard = createGuard();
const recentsGuard = createGuard();
const versionGuard = createGuard();

function startPolling() {
  stopPolling();
  const beatView = () => {
    if (current === 'pourtoi') return;
    const el = $('#view-' + current);
    const zone = pollZone(current);
    if (busy(zone ? $(zone, el) || el : el)) return;
    viewsGuard.passer(() => loadScreen(current, false, POLL_DELAY));
  };
  registerPoll('views', () => {
    refreshBadge();
    if (current !== 'documents') refreshBadgeDocuments();
    beatView();
  }, {
    intervalMs: POLL_MS,
    sse: 'slow',
    respectHidden: true,
    respectResuming: true,
    when: () => !appEl.hidden,
  });
  registerPoll('views-fast', beatView, {
    intervalMs: POLL_MS,
    sse: 'keep',
    respectHidden: true,
    respectResuming: true,
    when: () => !appEl.hidden && viewNeedsFastBeat(current),
  });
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

function updateServiceWorker() {
  if (!('serviceWorker' in navigator)) return Promise.resolve(null);
  return navigator.serviceWorker.getRegistration()
    .then((reg) => (reg ? reg.update().then(() => reg) : null))
    .catch(() => null);
}

async function reloadWithFreshWorker() {
  try {
    const reg = await updateServiceWorker();
    const pending = reg && (reg.installing || reg.waiting);
    if (pending && pending.state !== 'activated' && pending.state !== 'redundant') {
      await new Promise((resolve) => {
        const timer = setTimeout(resolve, 2500);
        pending.addEventListener('statechange', () => {
          if (pending.state === 'activated' || pending.state === 'redundant') {
            clearTimeout(timer);
            resolve();
          }
        });
      });
    }
  } catch (e) { /* best effort: reload even if SW update is unavailable */ }
  location.reload();
}

let viewVersion = null;
async function verifyVersion() {
  let v;
  try { v = (await api('GET', '/api/v3/ui/version', undefined, POLL_DELAY)).version; } catch (e) { return; }
  if (viewVersion === null) { viewVersion = v; return; }
  if (v !== viewVersion && !$('#bandeau-version')) {
    updateServiceWorker();
    document.body.appendChild(h('div', { id: 'bandeau-version', class: 'version-banner', role: 'status' },
      tp('app.new_ui_version'),
      h('button', { class: 'btn small primary', type: 'button', text: tp('app.reload'),
        onclick: () => reloadWithFreshWorker() })));
  }
}
registerPoll('version', () => { versionGuard.passer(verifyVersion); }, {
  intervalMs: 60000,
  sse: 'keep',
  respectHidden: true,
  respectResuming: true,
});

async function followMessages() {
  if (current !== 'reseau' || !hasNetworkGraph() || document.hidden || appEl.hidden || inResumption()) return;
  await followNetworkActivity(followRevisionActivity);
}
registerPoll('network-recent', () => { recentsGuard.passer(followMessages); }, {
  intervalMs: 2000,
  sse: 'keep',
  respectHidden: true,
  respectResuming: true,
  when: () => current === 'reseau' && hasNetworkGraph() && !appEl.hidden,
});

function stopPolling() {
  unregisterPoll('views-fast');
  unregisterPoll('views');
  unregisterPoll('for-you');
}

window.addEventListener('odea:reprise', () => {
  if (appEl.hidden) return;
  verifyVersion();
  refreshForYou();
  if (current && current !== 'pourtoi' && !busy($('#view-' + current))) {
    refreshBadge();
    loadScreen(current, false);
  }
});

document.addEventListener('visibilitychange', () => {
  if (document.hidden || appEl.hidden) return;
  refreshForYou();
  if (current && current !== 'pourtoi' && !busy($('#view-' + current))) {
    refreshBadge();
    loadScreen(current, false);
  }
});

function applyRole(user) {
  setPlatformAdmin(!user || user.platform_admin !== false);
  setCurrentUser(user || null);
  setHuman(user && user.login);
  syncAdminRole(user);
}

async function refreshBadge() {
  if (!isPlatformAdmin()) return;
  try {
    const p = await api('GET', '/api/v3/admin/enrollments?limit=1', undefined, POLL_DELAY);
    setBadge(p.total);
  } catch (e) { /* the badge will wait */ }
}

addEventListener('odea:lang', () => {
  if (!appEl.hidden && current) loadScreen(current, true);
});

// -- startup ------------------------------------------------------------------------------

function showApp(user, ready) {
  reopenApi();
  if (user) applyRole(user);
  else call('GET', '/api/v3/ui/session').then((s) => { applyRole(s.user); refreshBadge(); }, () => {});
  verifyVersion();
  auth.lock.hidden = true;
  appEl.hidden = false;
  route(ready);
  refreshBadge();
  if (current !== 'documents') refreshBadgeDocuments();
  startPlans();
  startActivity();
  startSuccessorAuto();
  startContextFilter();
  startTelemetrie();
  followMachines();
  startPolling();
  startSse();
  armNotification();
}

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
  if (!without) unregisterPoll('machines');
}

function invitationCode() {
  const m = /^#invitation(?:=([^&]*))?$/.exec(location.hash || '');
  if (!m) return null;
  history.replaceState(null, '', location.pathname + location.search);
  return decodeURIComponent(m[1] || '');
}

/**
 * @typedef {import('./startup-pure.js').SessionAnswer & {user?: any, lang?: string,
 *   passkeys?: any, login_required?: boolean, setup_required?: boolean,
 *   code_defined?: boolean, locked_for_s?: number}} StartAnswer
 */

async function start() {
  const converti = pathFromHash(location.hash);
  if (converti !== null && location.pathname === '/') history.replaceState(null, '', converti);
  const invitationData = invitationCode();
  /** @type {StartAnswer} */
  let s;
  try {
    s = await startUp(() => call('GET', '/api/v3/ui/session'),
      () => call('GET', '/api/v3/ui/for-you'),
      invitationData === null ? (answer, ready) => showApp(/** @type {StartAnswer} */ (answer).user, ready) : null);
  } catch (e) {
    auth.lock.hidden = false;
    auth.setLockMsg(e.body.why || tp('lock.unreachable'), true);
    return;
  }
  if (s.lang) setLanguageServer(s.lang);
  auth.showPasskey(s.passkeys);
  if (!s.authenticated) auth.showLogin(s.login_required);
  if (invitationData !== null) {
    if (s.authenticated) applyRole(s.user);
    arrival(invitationData, s.authenticated ? s.user : null);
    return;
  }
  if (s.authenticated) return;
  if (s.setup_required) {
    auth.showSetup();
    return;
  }
  auth.showLock('');
  if (!s.code_defined) {
    auth.setLockMsg(tp('lock.no_code_defined', { cmd: 'odea-server --set-ui-code' }), true);
  } else if (s.locked_for_s) {
    auth.countdown(s.locked_for_s);
  } else {
    auth.setLockMsg(tp('lock.enter_code'));
  }
}

function arrival(code, connected) {
  auth.lock.hidden = true;
  appEl.hidden = true;
  void import('./people.js').then((m) => m.openInvitation(code, connected, (r) => {
    navigate('/people');
    showApp(r.new_user ? { platform_admin: false } : null);
  }, () => { if (connected) showApp(connected); else auth.showLock(tp('lock.enter_code')); }));
}

start();
