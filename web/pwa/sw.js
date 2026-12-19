// The Odea service worker: make the interface installable and keep its shell available
// offline. It is served at /sw.js, at the root, so that its scope (/) covers every screen
// path (/, /fils/118…). The old one (/v2/ui/sw.js, scope /v2/ui/) removes itself: see
// sw-removal.js.
//
// Strategies, simple and readable:
// - the static shell (page, odea.css, the css/ stylesheets, the js/ modules): cache-first;
// - the heavy vendor libraries (3D, KaTeX, Mermaid: frozen, see PROVENANCE.md in the vendor/
//   folders): a separate cache that does not follow front versions;
// - invalidation: GET /api/v3/ui/version, which changes when index.html, odea.css or a js/
//   module changes. The version is read once per navigation: the promise is set at
//   navigation time and shared by all subresources of the load, so there is one round trip,
//   not one per served file. When it changes, the old cache is dropped and the shell is
//   precached again, with a single run in flight: concurrent requests await the same promise
//   instead of each starting their own. The page already offers to reload when the version
//   changes, so the SW adds nothing visible;
// - /api/ and /v2/ calls: network only, NEVER cached. The API talks to the real service;
//   offline, the app degrades (the existing refresh failure states apply);
// - navigation to a screen: network first (the served page is up to date by construction),
//   the cached shell as a fallback. It is the same page for every screen path, stored under
//   "/".
// Activation: install precaches the new shell atomically and then calls skipWaiting() so
// open tabs and installed PWAs do not remain pinned to an obsolete SW across deployments
// (notably when a release removes or renames an ES module). Activate drops older caches
// and calls clients.claim().

// Prefix distinct from the old SW (agora-shell): its removal empties its own cache without
// touching this one.
const PREFIX = 'odea-racine';
const PAGE = '/';  // the page, the same for every screen path
// The ES modules of the interface: the closed MODULES list of routes/ui.py, copied here. A
// module added there must be added here, otherwise it is missing offline.
const MODULES = ['app.js', 'app-auth.js', 'app-chrome.js', 'screens.js', 'screens-pure.js', 'core.js', 'core-dom.js', 'core-ident.js', 'core-pure.js', 'startup-pure.js', 'for-you.js', 'for-you-shared.js', 'for-you-questions.js', 'for-you-stack.js', 'for-you-ops.js', 'for-you-governance.js', 'newcomer-guide.js', 'newcomer-guide-pure.js', 'composer.js', 'network.js', 'network-palette.js', 'network-timeline.js', 'network-monitor.js', 'network-panels.js',
  'network-scene.js', 'network-graph.js', 'network-textures.js', 'network-facts.js', 'network-curves.js', 'network-names.js', 'network-tips.js', 'network-tracking.js', 'network-sieve.js', 'network-birth.js', 'network-sizes.js', 'network-forces.js', 'network-links.js', 'network-electrons.js', 'network-zone.js', 'network-envelopes.js', 'network-beams.js', 'network-g5-facts.js', 'network-plates.js', 'network-perimeter.js', 'network-islands.js', 'network-tags.js', 'network-viz.js', 'network-follow.js', 'network-frame.js', 'network-arrival.js', 'network-g5.js', 'network-islets.js', 'network-pointer.js', 'network-geometries.js', 'network-toolbar.js', 'network-loop.js', 'network-bundle.js', 'network-render-switch.js', 'network-init.js', 'network-update.js', 'network-update-engine.js', 'network-update-nodes.js', 'network-update-labels.js', 'network-update-read.js', 'network-filter-apply.js', 'network-force-fields.js', 'network-session-state.js', 'network-one-to-one.js', 'network-caption.js', 'network-metal.js', 'network-render-kit.js', 'network-render-holo.js', 'network-render-plain.js', 'network-renders.js', 'thread-list.js', 'thread.js', 'thread-prefs.js', 'thread-rail.js', 'thread-panels.js', 'thread-composer.js', 'thread-live.js', 'participants.js', 'participants-gauge.js', 'participants-actions.js',
  'participant-picker.js', 'participant-picker-dom.js', 'participant-picker-offers.js', 'participant-picker-models.js', 'participant-picker-catalog.js',
  'participant-picker-folder.js', 'participant-picker-launch.js', 'participant-picker-launch-ui.js', 'participant-picker-submit.js',
  'documents.js', 'documents-remarks.js', 'documents-pure.js', 'messages.js', 'messages-markdown.js', 'messages-events.js', 'messages-actions.js', 'messages-card.js', 'messages-stream.js', 'summary-flip-pure.js', 'summary-focus-sheet.js', 'admin.js', 'admin-logins.js', 'admin-console.js',
  'admin-console-pure.js', 'admin-conduct-pure.js', 'admin-commands-pure.js',
  'machines.js', 'machines-inventory.js', 'machines-cells.js',
  'session-actions.js', 'session-actions-core.js', 'session-actions-strips.js', 'session-actions-pure.js', 'sessions.js', 'sessions-shared.js', 'sessions-cards.js', 'sessions-tables.js', 'usage.js', 'usage-controls.js', 'usage-panels.js', 'usage-cache-pure.js', 'usage-cache-panel.js', 'usage-investigation-pure.js', 'usage-metric-pure.js', 'usage-calls-pure.js', 'usage-pure.js', 'usage-series-pure.js', 'usage-billing-pure.js', 'charts.js', 'filter-bar.js', 'filter-bar-pure.js', 'quota-forecast-pure.js', 'api-prices.js', 'plans.js', 'plans-shared.js', 'plans-tiles.js', 'plans-popover.js', 'ribbon-card-pure.js', 'levels-panel.js', 'levels-cascade-pure.js', 'levels-panel-pure.js', 'subscription-models-pure.js', 'account-quota-pure.js',
  'plan-metering.js', 'plan-metering-core-pure.js', 'plan-metering-ribbon-pure.js', 'subscription-availability-pure.js', 'people.js', 'people-members.js', 'people-ui.js', 'people-pure.js', 'human-presence-pure.js', 'layouts.js', 'layout-pure.js',
  'one-to-one-thread-pure.js', 'share-pure.js', 'agent-name-pure.js', 'agent-address-pure.js', 'download-pure.js', 'thread-sections-pure.js', 'goal-pure.js',
  'change-pure.js', 'sessions-pure.js', 'sessions-usage-pure.js', 'sessions-gauges-pure.js', 'handoff-pure.js', 'auto-handoff.js', 'auto-handoff-pure.js', 'warm-hibernate-pure.js', 'session-answer-pure.js', 'machines-accounts-pure.js', 'machines-effort-pure.js', 'machines-model-variants-pure.js', 'machines-models-pure.js', 'machines-participants-pure.js', 'machines-repos-pure.js', 'machines-session-marks-pure.js', 'machines-sheet-pure.js', 'machines-spawn-context-pure.js', 'machines-tools-pure.js', 'machines-withdraw-pure.js', 'machines-pure.js', 'machines-view-pure.js', 'machines-board-pure.js', 'machines-list-pure.js', 'machines-pending-pure.js', 'tool-icons.js', 'tool-sheet.js', 'tool-sheet-pure.js', 'tool-capabilities-pure.js', 'machine-connect.js', 'machine-connect-pure.js', 'attachments.js', 'attachments-media.js', 'attachments-cards.js', 'attachments-composer.js', 'attachments-types-pure.js', 'attachments-pure.js', 'attachments-carrier-pure.js', 'wakeups-pure.js',
  'reconnect-pure.js', 'neighborhood-pure.js', 'logins-pure.js', 'passkeys-pure.js', 'for-you-pure.js', 'for-you-sections-pure.js',
  'secret.js', 'secret-pure.js', 'paths-pure.js', 'refs-pure.js', 'tints-pure.js', 'model-pure.js',
  'shortcuts-pure.js', 'first-day-pure.js', 'presets-ui.js', 'markdown-pure.js', 'message-length-pure.js', 'network-activity-pure.js', 'network-arrival-pure.js', 'network-curve-pure.js', 'network-electrons-pure.js', 'network-ended-pure.js', 'network-framing-pure.js', 'network-heat-pure.js', 'network-identity-pure.js', 'network-islets-pure.js', 'network-labels-pure.js', 'network-link-style-pure.js', 'network-liveliness-pure.js', 'network-long-periods-pure.js', 'network-resumption-pure.js', 'network-scene-state-pure.js', 'network-strip-pure.js', 'network-texts-pure.js', 'network-tree-pure.js', 'network-pure.js', 'network-cockpit-pure.js', 'network-filter.js', 'network-filter-pure.js', 'network-g5-angles-pure.js', 'network-g5-choose-pure.js', 'network-g5-crossings-pure.js', 'network-g5-around-pure.js', 'network-g5-glide-pure.js', 'network-g5-islands-pure.js', 'network-g5-layout-pure.js', 'network-g5-measures-pure.js', 'network-g5-perimeter-pure.js', 'network-g5-pure.js', 'network-g5-vault-pure.js', 'network-g5-window-pure.js', 'network-icons.js', 'network-column.js', 'network-waves.js', 'network-waves-pure.js', 'network-style.js', 'network-style-3d.js', 'network-bands.js', 'network-bands-pure.js', 'outils.js', 'wakeups-ui.js', 'wakeups-ui-sections.js',
  'wakeups-display-pure.js', 'wakeups-display.js',
  'viewer.js', 'viewer-deck-pane.js', 'viewer-pure.js', 'documents-screen.js', 'documents-screen-views.js', 'documents-screen-pure.js', 'decks-screen.js', 'decks-screen-shared.js', 'decks-screen-upload.js', 'decks-screen-dialogs.js', 'decks-screen-card-passages.js', 'decks-screen-grid.js', 'decks-screen-mobile.js', 'decks-screen-nav.js', 'decks-screen-work.js', 'decks-screen-read.js', 'decks-screen-review.js', 'decks-screen-actions.js', 'decks-screen-top.js', 'decks-screen-keys.js', 'decks-screen-decide.js', 'decks-screen-remarks.js', 'decks-screen-card.js', 'decks-screen-card-head.js', 'decks-screen-block-modal.js', 'decks-screen-page.js', 'decks-screen-left.js', 'decks-screen-draw.js', 'decks-margin.js', 'decks-margin-cards.js', 'decks-anchors-pure.js', 'decks-attachments-pure.js', 'decks-blocks-pure.js', 'decks-choices-pure.js', 'decks-filing-pure.js', 'decks-merge-pure.js', 'decks-proposals-pure.js', 'decks-pure.js', 'decks-readonly-pure.js', 'decks-remarks-pure.js', 'decks-review-pure.js',
  'anchor-pure.js', 'mounting-pure.js',
  'theme-pure.js', 'theme.js', 'theme-boot.js',
  'departure-pure.js', 'document-card.js', 'all-documents.js', 'all-documents-basics-pure.js', 'all-documents-pure.js', 'all-documents-groups-pure.js',
  'events-pure.js', 'events-shared-pure.js', 'events-lifecycle-pure.js', 'events-documents-pure.js', 'events-notices-pure.js', 'handoff-events-pure.js', 'spawn-refusal-pure.js', 'question-bubble-pure.js', 'activity.js', 'activity-pure.js',  'reactions.js', 'reactions-pure.js', 'reactions-catalog-pure.js', 'access-pure.js', 'permission-pure.js', 'thread-permission.js', 'quote-pure.js',
  'gateway-pure.js', 'thread-gateway.js', 'guest-presence-pure.js', 'sketch.js', 'sketch-render.js', 'sketch-pure.js',
  'readers.js', 'readers-shared.js', 'readers-office.js', 'readers-text-archives.js', 'readers-pure.js', 'model-selection-pure.js', 'telemetry.js', 'telemetry-pure.js',
  'repositories.js', 'repositories-shared.js', 'repositories-catalog.js', 'repositories-cards.js',
  'repositories-governance.js', 'repositories-forms.js', 'repositories-pure.js', 'context-filter.js', 'context-filter-pure.js', 'subscriptions.js', 'subscriptions-drawer.js', 'subscriptions-view-pure.js',
  'i18n.js', 'i18n-pure.js', 'formats-pure.js',
  'state.js', 'poll.js', 'poll-pure.js', 'sse.js', 'sse-pure.js'];
const JS = '/static/js/';
const SHELL_CORE = [PAGE, '/static/odea.css', '/static/icons/icon-64.png?v=3'];
const SHELL = [...SHELL_CORE, ...MODULES.map((m) => JS + m)];
// The stylesheets split out of odea.css (static/css/) and the live JS module set are read
// from /api/v3/ui/version at each navigation. An added, renamed, or removed file changes
// the version and lets even an older SW precache the live asset list without hitting 404s.
const CSS = '/static/css/';
let readSheets = [];
let readModules = [];
// Vendored by the instance, frozen (PROVENANCE.md in the vendor/ folders) and heavy (5.5 MB
// for the three): not precached, kept as they are loaded, in a cache of their own that is
// not dropped at each front version. Bump VENDOR_VERSION by hand when a PROVENANCE.md
// changes: activation then empties the old cache, and the vendor files are loaded again on
// first use.
const VENDOR_VERSION = 1;
const VENDOR_PREFIX = 'odea-vendor';
const CACHE_VENDOR = VENDOR_PREFIX + '-' + VENDOR_VERSION;
const VENDOR = ['/static/vendor/agora-3d.js',
                '/static/vendor/katex/katex.min.css',
                '/static/vendor/katex/katex.min.js',
                '/static/vendor/mermaid/mermaid.min.js',
                '/static/vendor/lecteurs/pdf.min.mjs',
                '/static/vendor/lecteurs/pdf.worker.min.mjs',
                '/static/vendor/lecteurs/mammoth.browser.min.js',
                '/static/vendor/lecteurs/xlsx.full.min.js',
                '/static/vendor/lecteurs/jszip.min.js',
                '/static/vendor/lecteurs/highlight.min.js'];
// Paths that are never a screen (chemins.py, RESERVES): a navigation to them goes to the
// server, without the shell as a fallback.
const RESERVED = ['/api', '/v2', '/static', '/docs', '/redoc', '/openapi.json', '/sw.js',
                  '/favicon.ico', '/ui', '/guest', '/passerelle', '/gateway', '/healthz', '/readyz', '/metrics'];
const under = (filePath, p) => filePath === p || filePath.startsWith(p + '/');
const STATIC = new Set([...SHELL, ...VENDOR]);

// The name of the current cache, in memory: the browser can stop the SW and restart it,
// which resets the variable. It then falls back to the only existing odea-racine-* cache
// (the purge leaves just one).
let myCache = null;
// The front version, read once per navigation: the promise is set at navigation time (set
// again at each one, otherwise a kept promise would pin the old version on later reloads)
// and reused by every subresource of the load. The SW can be stopped in between: the
// variable resets, and the next request sets it again.
let versionPromise = null;
// The shell re-precache in flight: all requests that hit a stale version await the same
// promise instead of each starting one. The shell is downloaded once, not once per request.
let preload = null;

async function cacheName() {
  if (myCache) return myCache;
  const names = (await caches.keys()).filter((n) => n.startsWith(PREFIX));
  myCache = names.length === 1 ? names[0] : null;
  return myCache;
}

async function readVersion() {
  const r = await fetch('/api/v3/ui/version', { cache: 'no-store' });
  if (!r.ok) throw new Error('/api/v3/ui/version returned ' + r.status);
  const v = await r.json();
  readSheets = (v.stylesheets || []).filter((f) => f.startsWith(CSS));
  readModules = (v.modules || []).filter((f) => f.startsWith(JS) && f.endsWith('.js'));
  return v.version;
}

function shellAssets() {
  const mods = readModules.length ? readModules : MODULES.map((m) => JS + m);
  return [...SHELL_CORE, ...mods, ...readSheets];
}

// A fresh version read, set as the promise of the load: its failure matters to those
// awaiting it (the cache in place is then enough: the app degrades), not to the SW alone.
function setVersion() {
  versionPromise = readVersion();
  versionPromise.catch(() => {});
  return versionPromise;
}

// The version of the current load: the shared promise, set by the navigation, or here if a
// request arrives without a navigation (install, or only subresources after the SW
// restarts).
function frontVersion() {
  return versionPromise || setVersion();
}

// The up-to-date cache: the version of the load decides the name. When it changes, the old
// cache is dropped and the shell is precached again, with a single run in flight (concurrent
// requests await the same promise). Atomic: the whole shell or nothing, never a mix of old
// shell and new page. Offline (the read or the precache fails), the cache in place is
// enough: the app degrades, it does not break.
async function currentCache() {
  for (;;) {
    const name = PREFIX + '-' + (await frontVersion());
    if (name === (await cacheName())) return caches.open(myCache);
    if (!preload) {
      preload = (async () => {
        const cache = await caches.open(name);
        try {
          await cache.addAll(shellAssets());  // atomic: the whole shell, or nothing
        } catch (e) {
          await caches.delete(name);
          throw e;
        }
        for (const key of await caches.keys())
          if (key.startsWith(PREFIX) && key !== name) await caches.delete(key);
        myCache = name;
      })().finally(() => { preload = null; });
      preload.catch(() => {});  // the failure is carried by those awaiting it
    }
    await preload;  // ours, or the one started before us: go back and check
  }
}

async function serveShell(query, filePath) {
  let cache = null;
  if (VENDOR.includes(filePath)) {
    cache = await caches.open(CACHE_VENDOR);  // frozen: their cache does not depend on the version
  } else {
    try {
      cache = await currentCache();
    } catch (e) {
      let freshVersion = null;
      try { freshVersion = await versionPromise; } catch (_) {}
      const staleName = await cacheName();
      if (freshVersion && PREFIX + '-' + freshVersion !== staleName) {
        // Online with a newer version live, but precaching failed (e.g. a removed module
        // on an older SW): nudge SW update and prefer network over stale cached assets.
        if (self.registration && self.registration.update) {
          self.registration.update().catch(() => {});
        }
        try {
          const live = await fetch(query);
          if (live.ok) return live;
        } catch (_) {}
      }
      if (staleName) cache = await caches.open(staleName);
    }
  }
  const inCache = cache && await cache.match(filePath);
  if (inCache) return inCache;
  const answer = await fetch(query);  // first use, or empty cache
  if (cache && answer.ok) await cache.put(filePath, answer.clone());
  return answer;
}

async function serveNavigation(query) {
  setVersion();  // the read of the load: one per navigation, shared by the subresources
  try {
    const answer = await fetch(query);
    const name = await cacheName();
    if (name && answer.ok) await (await caches.open(name)).put(PAGE, answer.clone());
    return answer;
  } catch (e) {
    const name = await cacheName();
    const inCache = name && await (await caches.open(name)).match(PAGE);
    if (inCache) return inCache;
    throw e;
  }
}

self.addEventListener('install', (event) => {
  // Precache the new shell first, then skipWaiting() so open tabs and installed PWAs do
  // not stay pinned to an obsolete SW across deployments. If precaching fails (offline),
  // installation fails and the browser keeps the previous active SW.
  event.waitUntil(currentCache().then(() => self.skipWaiting()));
});

self.addEventListener('activate', (event) => {
  event.waitUntil((async () => {
    const name = await cacheName();
    for (const key of await caches.keys())
      if ((key.startsWith(PREFIX) && key !== name)
          || (key.startsWith(VENDOR_PREFIX) && key !== CACHE_VENDOR)
          || key.startsWith('agora-shell')
          || key.startsWith('agora-racine')
          || key.startsWith('agora-vendor'))
        await caches.delete(key);  // agora-shell: the cache of the old SW
    await self.clients.claim();
  })());
});

self.addEventListener('fetch', (event) => {
  const url = new URL(event.request.url);
  if (url.origin !== self.location.origin) return;
  const filePath = url.pathname;
  if (event.request.mode === 'navigate') {
    if (!RESERVED.some((p) => under(filePath, p))) event.respondWith(serveNavigation(event.request));
    return;  // /ui, /v2/ui/ and the rest: to the server (redirect, 404…)
  }
  if (STATIC.has(filePath)
      || (filePath.startsWith(CSS) && filePath.endsWith('.css'))
      || (filePath.startsWith(JS) && filePath.endsWith('.js'))) {
    event.respondWith(serveShell(event.request, filePath));
    return;
  }
  if (under(filePath, '/api') || under(filePath, '/v2'))
    event.respondWith(fetch(event.request));  // the API: network only
});
