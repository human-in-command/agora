// Tests of the service worker: sw.js loaded in a sandbox — fake caches, a fake
// network, a fake self; no browser. The behaviour held there: the re-preloading of the
// shell only starts once despite simultaneous requests, the front version is only read
// once per navigation — set again at each one, the SW staying alive from one load to
// the next — (not one per served file), and the vendor cache — separate from the
// shell — survives a change of front version. The rest keeps its former reflexes:
// offline degradation, cached page as a fallback.
//
// COMMAND (from the repository root):
//   node tests/front/sw-60.test.mjs

import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';
import { fileURLToPath } from 'node:url';

const SW = readFileSync(fileURLToPath(new URL('../../web/pwa/sw.js', import.meta.url)), 'utf8');
const ORIGINE = 'https://odea.test';

// A response sufficient for the SW: body, status, clone, json.
function reponse(corps, statut = 200) {
  return {
    ok: statut >= 200 && statut < 300,
    status: statut,
    body: corps,
    clone() { return reponse(corps, statut); },
    async json() { return JSON.parse(corps); },
  };
}

// The environment of a case: named caches (name -> path -> response), a network that
// serves `contenus` and the current version. The arrays keep what the SW asked the
// network for and put in cache; `changerVersion` and `changerReseau` drive the network
// during a case (deployment, outage).
function environnement({ version, contenus = {}, horsLigne = false, feuilles = [], modules = undefined, strictAddAll = false }) {
  const nomsCaches = new Map();
  const fetchAppels = [];   // each file requested from the network (excluding the version)
  const versionsLues = [];  // each read of /api/v3/ui/version
  const addAllAppels = [];  // each addAll started, with its list
  let versionCourante = version;
  let modulesCourants = modules;
  let coupe = horsLigne;

  const duReseau = (chemin) => contenus[chemin] === undefined
    ? reponse('inconnu au réseau : ' + chemin, 404)
    : reponse(contenus[chemin]);

  async function fetch(entree) {
    const brut = typeof entree === 'string' ? entree : entree.url;
    const chemin = brut.startsWith(ORIGINE) ? brut.slice(ORIGINE.length) : brut;
    if (chemin === '/api/v3/ui/version') {
      if (coupe) throw new Error('réseau indisponible');
      versionsLues.push(versionCourante);
      const body = { version: versionCourante, stylesheets: feuilles };
      if (modulesCourants !== undefined) body.modules = modulesCourants;
      return reponse(JSON.stringify(body));
    }
    fetchAppels.push(chemin);
    if (coupe) throw new Error('réseau indisponible');
    return duReseau(chemin);
  }

  const caches = {
    async open(nom) {
      if (!nomsCaches.has(nom)) nomsCaches.set(nom, new Map());
      const entrees = nomsCaches.get(nom);
      return {
        async match(chemin) { return entrees.get(chemin); },
        async put(chemin, r) { entrees.set(chemin, r); },
        async addAll(chemins) {
          addAllAppels.push([...chemins]);
          if (strictAddAll) {
            const staged = [];
            for (const chemin of chemins) {
              const r = duReseau(chemin);
              if (!r.ok) throw new TypeError(`addAll failed (${r.status}): ${chemin}`);
              staged.push([chemin, r]);
            }
            for (const [chemin, r] of staged) entrees.set(chemin, r);
            return;
          }
          for (const chemin of chemins) entrees.set(chemin, duReseau(chemin));
        },
      };
    },
    async keys() { return [...nomsCaches.keys()]; },
    async delete(nom) { return nomsCaches.delete(nom); },
  };

  return { nomsCaches, fetch, caches, fetchAppels, versionsLues, addAllAppels,
           skipWaitingAppels: 0, updateAppels: 0,
           changerVersion: (v) => { versionCourante = v; },
           changerModules: (m) => { modulesCourants = m; },
           changerReseau: (enLigne) => { coupe = !enLigne; } };
}

// sw.js loaded once per case: it sets its listeners on the fake self.
function charger(env) {
  const ecouteurs = {};
  const self = {
    location: { origin: ORIGINE },
    clients: { claim: async () => {} },
    skipWaiting: async () => { env.skipWaitingAppels += 1; },
    registration: { update: async () => { env.updateAppels += 1; } },
    addEventListener: (type, fn) => { ecouteurs[type] = fn; },
  };
  vm.runInContext(SW, vm.createContext({ self, caches: env.caches, fetch: env.fetch, URL, console }),
                  { filename: 'pwa/sw.js' });
  return ecouteurs;
}

// A request passed to the SW's fetch handler: its response promise.
function requete(ecouteurs, chemin, mode = 'same-origin') {
  let tenue = null;
  ecouteurs.fetch({ request: { url: ORIGINE + chemin, mode }, respondWith: (p) => { tenue = p; } });
  return tenue;
}

let n = 0; let echecs = 0;
async function cas(nom, f) {
  n += 1;
  try { await f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

const FICHIERS = ['/static/js/app.js', '/static/js/core.js', '/static/js/thread.js',
  '/static/js/for-you.js', '/static/js/composer.js', '/static/js/network.js',
  '/static/js/documents.js', '/static/js/messages.js', '/static/js/theme.js',
  '/static/js/reactions.js'];
const corpsNeufs = (suffixe) => Object.fromEntries(FICHIERS.map((c) => [c, c + ' ' + suffixe]));
const cachePlein = (suffixe) => new Map(FICHIERS.map((c) => [c, reponse(c + ' ' + suffixe)]));

await cas('version nouvelle : des requêtes simultanées, un seul re-préchargement du shell', async () => {
  const env = environnement({ version: 'v2', contenus: corpsNeufs('v2') });
  env.nomsCaches.set('odea-racine-v1', cachePlein('v1'));
  const ecouteurs = charger(env);
  const reponses = await Promise.all(FICHIERS.map((c) => requete(ecouteurs, c)));
  assert.equal(env.addAllAppels.length, 1, 'addAll parti ' + env.addAllAppels.length + ' fois');
  assert.deepEqual([...env.nomsCaches.keys()].sort(), ['odea-racine-v2']);  // the old cache purged
  for (let i = 0; i < FICHIERS.length; i += 1)
    assert.equal(reponses[i].body, FICHIERS[i] + ' v2');  // served from the new shell, not the old one
});

await cas('une navigation : dix sous-ressources, une seule lecture de version', async () => {
  const env = environnement({ version: 'v1', contenus: { '/': 'page v1', ...corpsNeufs('v1') } });
  env.nomsCaches.set('odea-racine-v1', cachePlein('v1'));  // up to date: nothing to re-preload
  const ecouteurs = charger(env);
  const navigation = requete(ecouteurs, '/', 'navigate');
  const reponses = await Promise.all(FICHIERS.map((c) => requete(ecouteurs, c)));
  await navigation;
  assert.equal(env.versionsLues.length, 1, 'versions lues : ' + env.versionsLues.length);
  assert.equal(env.addAllAppels.length, 0);  // cache up to date, no re-preloading
  assert.deepEqual(env.fetchAppels, ['/']);  // the files come from the cache, not from the network
  for (let i = 0; i < FICHIERS.length; i += 1)
    assert.equal(reponses[i].body, FICHIERS[i] + ' v1');
});

await cas('deux navigations, la version change entre elles : relue à chacune, shell v2 re-préchargé une fois', async () => {
  const contenus = { '/': 'page v1', ...corpsNeufs('v1') };
  const env = environnement({ version: 'v1', contenus });
  const ecouteurs = charger(env);
  await requete(ecouteurs, '/', 'navigate');  // navigation 1: version v1 fills the cache
  await requete(ecouteurs, '/static/js/app.js');
  assert.deepEqual(env.versionsLues, ['v1']);
  const prechargesAvant = env.addAllAppels.length;
  // A deployment happens: version v2 is served, the page and the files change
  env.changerVersion('v2');
  Object.assign(contenus, { '/': 'page v2', ...corpsNeufs('v2') });
  await requete(ecouteurs, '/', 'navigate');  // navigation 2, the SW stayed alive
  const r = await requete(ecouteurs, '/static/js/app.js');
  assert.deepEqual(env.versionsLues, ['v1', 'v2']);  // one read per navigation
  assert.equal(env.addAllAppels.length - prechargesAvant, 1);  // a single re-preloading
  assert.deepEqual([...env.nomsCaches.keys()].sort(), ['odea-racine-v2']);
  assert.equal(r.body, '/static/js/app.js v2');
});

await cas('lecture de version ratée : la navigation suivante relit bien la version', async () => {
  const contenus = { '/': 'page v1', ...corpsNeufs('v1') };
  const env = environnement({ version: 'v1', contenus });
  env.nomsCaches.set('odea-racine-v1', cachePlein('v1'));
  const ecouteurs = charger(env);
  env.changerReseau(false);  // offline: the read fails, the shell degrades
  const r = await requete(ecouteurs, '/static/js/app.js');
  assert.equal(r.body, '/static/js/app.js v1');
  env.changerReseau(true);  // back online, a deployment has happened
  env.changerVersion('v2');
  Object.assign(contenus, { '/': 'page v2', ...corpsNeufs('v2') });
  await requete(ecouteurs, '/', 'navigate');
  const apres = await requete(ecouteurs, '/static/js/app.js');
  assert.deepEqual(env.versionsLues, ['v2']);  // the failed promise did not stay stuck
  assert.equal(apres.body, '/static/js/app.js v2');
  assert.deepEqual([...env.nomsCaches.keys()].sort(), ['odea-racine-v2']);
});

await cas('version nouvelle : le cache des vendor, à part, n\'est pas vidé', async () => {
  const env = environnement({ version: 'v2', contenus: corpsNeufs('v2') });
  env.nomsCaches.set('odea-racine-v1', cachePlein('v1'));
  env.nomsCaches.set('odea-vendor-1', new Map([
    ['/static/vendor/mermaid/mermaid.min.js', reponse('mermaid')],
    ['/static/vendor/katex/katex.min.js', reponse('katex')],
  ]));
  const ecouteurs = charger(env);
  const r = await requete(ecouteurs, '/static/js/app.js');  // the version change goes through here
  assert.equal(r.body, '/static/js/app.js v2');
  assert.ok(env.nomsCaches.has('odea-vendor-1'), 'le cache vendor a survécu au changement de version');
  assert.equal(env.nomsCaches.get('odea-vendor-1').get('/static/vendor/mermaid/mermaid.min.js').body, 'mermaid');
  assert.deepEqual([...env.nomsCaches.keys()].filter((nom) => nom.startsWith('odea-racine')), ['odea-racine-v2']);
});

await cas('vendor : servi de son cache à lui, sans lire la version', async () => {
  const env = environnement({ version: 'v1', contenus: {} });
  env.nomsCaches.set('odea-vendor-1', new Map([['/static/vendor/mermaid/mermaid.min.js', reponse('mermaid')]]));
  const ecouteurs = charger(env);
  const r = await requete(ecouteurs, '/static/vendor/mermaid/mermaid.min.js');
  assert.equal(r.body, 'mermaid');
  assert.deepEqual(env.versionsLues, []);  // the vendor files do not depend on the front version
});

await cas('hors ligne : la version illisible, le shell vient du cache en place', async () => {
  const env = environnement({ version: 'v1', contenus: {}, horsLigne: true });
  env.nomsCaches.set('odea-racine-v1', cachePlein('v1'));
  const ecouteurs = charger(env);
  const r = await requete(ecouteurs, '/static/js/app.js');
  assert.equal(r.body, '/static/js/app.js v1');  // the app degrades, it does not break
});

await cas('hors ligne : la navigation sert la page du cache', async () => {
  const env = environnement({ version: 'v1', contenus: {}, horsLigne: true });
  env.nomsCaches.set('odea-racine-v1', new Map([['/', reponse('page v1')]]));
  const ecouteurs = charger(env);
  const r = await requete(ecouteurs, '/', 'navigate');
  assert.equal(r.body, 'page v1');
});

await cas('activation : les vieux caches partent, le cache vendor reste', async () => {
  const env = environnement({ version: 'v1', contenus: {} });
  env.nomsCaches.set('odea-racine-v1', new Map());
  env.nomsCaches.set('odea-vendor-1', new Map());
  env.nomsCaches.set('agora-shell-v42', new Map());  // the cache of the former SW
  const ecouteurs = charger(env);
  const tenues = new Set();
  ecouteurs.activate({ waitUntil: (p) => tenues.add(p) });
  await Promise.all(tenues);
  assert.deepEqual([...env.nomsCaches.keys()].sort(), ['odea-racine-v1', 'odea-vendor-1']);
});

await cas('une feuille de static/css/, connue par la version, entre au shell et se sert du cache', async () => {
  const feuille = '/static/css/essai.css';
  const env = environnement({ version: 'v2', feuilles: [feuille],
                              contenus: { ...corpsNeufs('v2'), [feuille]: 'feuille v2' } });
  env.nomsCaches.set('odea-racine-v1', cachePlein('v1'));  // former shell, without the stylesheet
  const ecouteurs = charger(env);
  const tenue = requete(ecouteurs, feuille);
  assert.ok(tenue, 'le SW laisse passer la feuille au réseau');
  assert.equal((await tenue).body, 'feuille v2');
  assert.equal(env.addAllAppels.length, 1);
  assert.ok(env.addAllAppels[0].includes(feuille), 'la feuille manque au shell préchargé');
  assert.deepEqual(env.fetchAppels.filter((c) => c === feuille), []);  // served from the cache
});

const SHELL_CORE_FILES = {
  '/': 'page v2',
  '/static/odea.css': 'css v2',
  '/static/icons/icon-64.png?v=3': 'icon',
};

await cas('install calls skipWaiting after precaching succeeds, and skips it when offline', async () => {
  const envOk = environnement({
    version: 'v2',
    modules: FICHIERS,
    strictAddAll: true,
    contenus: { ...SHELL_CORE_FILES, ...corpsNeufs('v2') },
  });
  const ecouteursOk = charger(envOk);
  const heldOk = new Set();
  ecouteursOk.install({ waitUntil: (p) => heldOk.add(p) });
  await Promise.all(heldOk);
  assert.equal(envOk.skipWaitingAppels, 1, 'skipWaiting must be called after atomic precache');
  assert.deepEqual([...envOk.nomsCaches.keys()].sort(), ['odea-racine-v2']);

  const envOff = environnement({ version: 'v2', horsLigne: true, strictAddAll: true });
  const ecouteursOff = charger(envOff);
  const heldOff = new Set();
  ecouteursOff.install({ waitUntil: (p) => heldOff.add(p) });
  await assert.rejects(() => Promise.all(heldOff));
  assert.equal(envOff.skipWaitingAppels, 0, 'skipWaiting must not run when offline install fails');
});

await cas('version payload modules list lets an older SW precache cleanly after module removal or addition', async () => {
  const liveModules = ['/static/js/app.js', '/static/js/brand-new-module.js'];
  const env = environnement({
    version: 'v2',
    modules: liveModules,
    strictAddAll: true,
    contenus: {
      ...SHELL_CORE_FILES,
      '/static/js/app.js': '/static/js/app.js v2',
      '/static/js/brand-new-module.js': '/static/js/brand-new-module.js v2',
    },
  });
  env.nomsCaches.set('odea-racine-v1', cachePlein('v1'));
  const ecouteurs = charger(env);
  const rApp = await requete(ecouteurs, '/static/js/app.js');
  const rNew = await requete(ecouteurs, '/static/js/brand-new-module.js');
  assert.equal(env.addAllAppels.length, 1);
  assert.equal(rApp.body, '/static/js/app.js v2');
  assert.equal(rNew.body, '/static/js/brand-new-module.js v2');
  assert.deepEqual([...env.nomsCaches.keys()].sort(), ['odea-racine-v2']);
});

await cas('online precache 404 cleans empty cache, triggers SW update, and serves live network asset instead of stale v1', async () => {
  const env = environnement({
    version: 'v2',
    strictAddAll: true,
    contenus: { '/static/js/app.js': '/static/js/app.js v2' },  // other hardcoded modules 404
  });
  env.nomsCaches.set('odea-racine-v1', cachePlein('v1'));
  const ecouteurs = charger(env);
  const r = await requete(ecouteurs, '/static/js/app.js');
  assert.equal(r.body, '/static/js/app.js v2', 'must serve fresh live module rather than stale v1 cache');
  assert.equal(env.updateAppels, 1, 'must nudge browser to update SW script');
  assert.deepEqual([...env.nomsCaches.keys()], ['odea-racine-v1'], 'failed v2 cache must be deleted');
  assert.equal(env.nomsCaches.get('odea-racine-v1').get('/static/js/app.js').body, '/static/js/app.js v1');
});

await cas('online precache failure still degrades to stale cache when live fetch is unavailable', async () => {
  const env = environnement({
    version: 'v2',
    strictAddAll: true,
    contenus: {},  // live asset also returns 404
  });
  env.nomsCaches.set('odea-racine-v1', cachePlein('v1'));
  const ecouteurs = charger(env);
  const r = await requete(ecouteurs, '/static/js/app.js');
  assert.equal(r.body, '/static/js/app.js v1', 'must fall back to stale cache when live fetch is not ok');
  assert.equal(env.updateAppels, 1);
  assert.deepEqual([...env.nomsCaches.keys()], ['odea-racine-v1']);
});

console.log(`${n - echecs}/${n} cas`);
process.exit(echecs ? 1 : 0);
