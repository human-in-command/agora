/*
 * Odea v2 — the user's interface, screens.js:
 * Screen loader registry mapping each registered screen id (`screens-pure.js`) to its
 * module entry point (static for boot views, literal dynamic `import()` for deferred
 * secondary views) and screen-level lifecycle helpers.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { $, api, clear, h } from './core.js';
import { POLL_DELAY_MS } from './core-pure.js';
import { current } from './state.js';
import { BADGE_PATH as DOCUMENTS_BADGE_PATH, badge as badgeDocuments } from './all-documents-pure.js';
import { tn } from './i18n-pure.js';
import { refreshForYou } from './for-you.js';
import { loadThreads, refreshThreads } from './thread-list.js';
import { loadMachineScreen } from './machines.js';
import { loadSubscriptions } from './subscriptions.js';
import { measureRenderedView } from './telemetry.js';

const POLL_DELAY = { delaiMs: POLL_DELAY_MS };

let sceneMod = null;
let netPureMod = null;
let sceneP = null;
let docsMod = null;
let docsP = null;
let adminMod = null;
let adminP = null;
let documentsView = null;
let documentsP = null;
let pendingProjectTarget = undefined;
let networkReading = null;

/** Queues the repository target parsed from `/projects/...` before lazy module load. */
export function setProjectsTarget(target) {
  pendingProjectTarget = target;
}

/** Lazy-loads the 3D network scene and its pure activity reader. */
export function loadSceneMod() {
  return sceneP || (sceneP = Promise.all([import('./network-scene.js'), import('./network-pure.js')]).then(
    ([s, p]) => {
      netPureMod = p;
      networkReading = networkReading || p.createReading();
      return (sceneMod = s);
    },
    (e) => { sceneP = null; throw e; },
  ));
}

/** Lazy-loads the thread document layer module. */
export function loadDocsMod() {
  return docsP || (docsP = import('./documents-screen.js').then(
    (m) => (docsMod = m),
    (e) => { docsP = null; throw e; },
  ));
}

/** Lazy-loads the cloisonned platform administration console module. */
export function loadAdminMod() {
  return adminP || (adminP = import('./admin-console.js').then(
    (m) => (adminMod = m),
    (e) => { adminP = null; throw e; },
  ));
}

/** Syncs admin tab and menu entry visibility once the session role is known. */
export function syncAdminRole(user) {
  if ((user && user.platform_admin !== false) || adminMod || adminP) {
    void loadAdminMod().then((m) => m.syncAdminChrome(user || null)).catch(() => {});
  }
}

/** Updates the open document layer inside the Threads screen. */
export function syncThreadsDocsLayer(arg) {
  if (arg?.ref || docsMod || docsP) {
    void loadDocsMod().then((m) => {
      if (current === 'threads') m.updateLayerDocument(arg);
    }).catch(() => {});
  }
}

/** Syncs the 3D network scene state (active, paused, or dialog closed) on view change. */
export function syncNetworkScene(view) {
  if (view !== 'reseau' && sceneMod) sceneMod.closeDialogOneForOne();
  if (view === 'reseau') {
    void loadSceneMod().then((m) => {
      if (current === 'reseau') {
        m.resumeScene();
        m.loadBundle3d();
      }
    }).catch(() => {});
  } else if (sceneMod) {
    sceneMod.pauseScene();
  }
}

/** Whether the 3D network scene graph is currently mounted and ready for activity ticks. */
export function hasNetworkGraph() {
  return !!(sceneMod && sceneMod.graph.G);
}

/** Fetches recent network activity and feeds the 3D scene if mounted. */
export async function followNetworkActivity(onActivityRev) {
  if (!hasNetworkGraph() || !netPureMod) return;
  const reading = netPureMod.prepareReading(networkReading, Date.now());
  let r;
  try {
    r = await api('GET', '/api/v3/ui/recent?' + reading.params.join('&'), undefined, POLL_DELAY);
  } catch (e) { return; }
  netPureMod.recordReading(networkReading, r, Date.now());
  if (r && r.activity_rev !== undefined && onActivityRev) onActivityRev(r.activity_rev);
  sceneMod.networkActivity(r, reading.reprise);
}

/** Updates the Documents tab badge count. */
export function setBadgeDocuments(n) {
  const tab = $('.nav .tab[data-view="documents"]');
  if (!tab) return;
  let b = $('[data-docs-badge]', tab);
  if (!b) tab.append(b = h('span', { class: 'badge docs-badge', 'data-docs-badge': '' }));
  b.textContent = String(n);
  b.hidden = !n;
  b.title = n ? tn('app.badge_new_for_you', n) : '';
}

/** Refreshes the Documents tab badge count from the server. */
export async function refreshBadgeDocuments() {
  try {
    setBadgeDocuments(badgeDocuments(await api('GET', DOCUMENTS_BADGE_PATH, undefined, POLL_DELAY)));
  } catch (e) { /* the badge will wait */ }
}

function loadDocuments(full, opts) {
  const el = $('#view-documents');
  if (!el) return;
  if (!documentsView) {
    if (!documentsP) {
      documentsP = import('./all-documents.js').then((m) => {
        clear(el);
        documentsView = m.mount(el, {
          lire: (filePath, options) => api('GET', filePath, undefined, options),
          envoyer: (filePath, body) => api('POST', filePath, body),
          surComptes: (accounts) => setBadgeDocuments(badgeDocuments({ counts: accounts })),
        });
      }, (e) => { documentsP = null; throw e; });
    }
    return documentsP;
  }
  return documentsView.relire(full ? undefined : opts);
}

function loadProjects(opts) {
  return import('./repositories.js').then((m) => {
    const target = pendingProjectTarget;
    pendingProjectTarget = undefined;
    if (target !== undefined) m.askProject(target);
    return m.loadRepositories(opts);
  });
}

/**
 * Loader map keyed by registered screen id (`screens-pure.js`).
 * @type {Record<string, (ctx: {full: boolean, opts?: unknown, ready?: unknown}) => unknown>}
 */
export const SCREEN_LOADERS = {
  pourtoi: ({ full, opts, ready }) => refreshForYou(full, opts, ready),
  documents: ({ full, opts }) => loadDocuments(full, opts),
  reseau: ({ opts }) => import('./network.js').then((m) => m.loadNetwork(opts)),
  threads: ({ full, opts }) => (full ? loadThreads() : refreshThreads(opts)),
  admin: ({ opts }) => loadAdminMod().then((m) => m.loadAdminConsole(opts)),
  postes: ({ opts }) => loadMachineScreen(opts),
  abonnements: ({ opts }) => loadSubscriptions(opts),
  depots: ({ opts }) => loadProjects(opts),
  sessions: ({ full, opts }) => import('./sessions.js').then((m) => m.loadSessions(full, opts)),
  consommation: ({ full, opts }) => import('./usage.js').then((m) => m.loadUsage(full, opts)),
  personnes: ({ opts }) => import('./people.js').then((m) => m.loadPeople(opts)),
  connexions: ({ opts }) => import('./admin.js').then((m) => m.loadLogins(opts)),
};

/**
 * Loads or refreshes a screen by id, recording first-paint telemetry on full navigation.
 * @param {string} view
 * @param {boolean} full
 * @param {unknown} [opts]
 * @param {unknown} [ready]
 */
export function loadScreen(view, full, opts = undefined, ready = undefined) {
  const loader = SCREEN_LOADERS[view];
  if (!loader) return undefined;
  if (!full) return loader({ full, opts, ready });
  return measureRenderedView(view, () => loader({ full, opts, ready }));
}
