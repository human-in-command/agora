// Unit tests: conditional revalidation of the interface's GETs, then the server
// clock. Revalidation: the last response of a path is kept in memory (a bounded Map
// path → {etag, data}) and conditions the next read: `If-None-Match` goes with the
// request, a 304 returns the memorized data — the SAME object as at the previous
// tick, which the views recognize by their signature so as not to redraw. A response
// without ETag, a POST, a GET with a body: nothing is memorized, nothing is
// conditioned. In memory only: nothing goes to disk. Clock: the server time is read
// from the `Date` header of each response (200 as well as 304) — the `now` of the
// polling no longer goes; ages are computed client-side from the absolute timestamp.
//
// COMMAND (from the repository root):
//   node --test tests/front/lot-c-60.test.mjs
//
// core-pure.js imports nothing: the server is a fake, the resume a spy (same setup
// as lot-e-60.test.mjs).

import test from 'node:test';
import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const dossier = '../../sentinel_agora/v2/static/js/';
const N = await import(fileURLToPath(new URL(dossier + 'core-pure.js', import.meta.url)));
const R = await import(fileURLToPath(new URL(dossier + 'reconnect-pure.js', import.meta.url)));
const P = await import(fileURLToPath(new URL(dossier + 'for-you-pure.js', import.meta.url)));
const RP = await import(fileURLToPath(new URL(dossier + 'network-pure.js', import.meta.url)));

class ApiError extends Error {
  constructor(status, body) {
    super((body && body.why) || `Erreur ${status}`);
    this.status = status;
    this.body = body || {};
  }
}

/** A 200 response: body, and the ETag in the header (null: without ETag). */
const OK = (corps, etag) => ({ ok: true, status: 200,
  headers: { get: (n) => (String(n).toLowerCase() === 'etag' ? etag : null) },
  json: async () => corps });

/** The server's 304: no body to read, an ETag in the headers. */
const INCHANGE = () => ({ ok: false, status: 304,
  headers: { get: () => null }, json: async () => null });

/** A fake server that plays the given responses, in order; it notes each
 *  request (path, headers). */
function serveurFaux(reponses) {
  const appels = [];
  const fetch = (chemin, requete) => {
    appels.push({ chemin, requete });
    const suivante = reponses[Math.min(appels.length - 1, reponses.length - 1)];
    return suivante(chemin, requete);
  };
  return { fetch, appels };
}

/** Agora's call, plugged into the fake server; `attendreReprise` is a spy: the
 *  resume banner must not light up here. */
function lecteur(serveur) {
  let reprises = 0;
  const call = N.createReader({
    fetch: serveur.fetch,
    indisponible: R.unavailable,
    echecGeste: R.actionFailure,
    attendreReprise: () => { reprises += 1; return Promise.resolve(); },
    ApiError,
    noterDate: N.recordServerClock,
  });
  return { call, reprises: () => reprises };
}

const siNoneMatch = (requete) => requete.headers['If-None-Match'];

test('un 304 rend la donnée mémorisée : le même objet, jamais le bandeau', async () => {
  const s = serveurFaux([() => OK({ v: 7 }, '"e1"'), () => INCHANGE(), () => INCHANGE()]);
  const { call, reprises } = lecteur(s);
  const premier = await call('GET', '/api/ui/pour-toi');
  assert.equal(siNoneMatch(s.appels[0].requete), undefined); // first read: bare
  const second = await call('GET', '/api/ui/pour-toi');
  assert.equal(siNoneMatch(s.appels[1].requete), '"e1"');    // conditioned on the received ETag
  assert.equal(second, premier);                             // the same object as at the previous tick
  const troisieme = await call('GET', '/api/ui/pour-toi', undefined, { delaiMs: 20000 });
  assert.equal(troisieme, premier);                          // a poll too
  assert.equal(reprises(), 0);                               // a 304 lights nothing
});

test('donnée changée : 200, nouvel ETag, la mémoire suit', async () => {
  const s = serveurFaux([() => OK({ v: 1 }, '"e1"'), () => OK({ v: 2 }, '"e2"')]);
  const { call } = lecteur(s);
  assert.deepEqual(await call('GET', '/api/pulse'), { v: 1 });
  assert.deepEqual(await call('GET', '/api/pulse'), { v: 2 });
  assert.equal(siNoneMatch(s.appels[1].requete), '"e1"');    // the old ETag offered
});

test('sans ETag dans la réponse, rien n\'est mémorisé, rien n\'est conditionné', async () => {
  const s = serveurFaux([() => OK({ v: 1 }), () => OK({ v: 1 })]);
  const { call } = lecteur(s);
  await call('GET', '/api/threads/7');
  await call('GET', '/api/threads/7');
  assert.equal(siNoneMatch(s.appels[1].requete), undefined);
});

test('la mémoire est bornée : les 200 derniers chemins, le plus vieux sort', async () => {
  const reponses = [];
  for (let i = 0; i <= N.MEMORY_MAX + 1; i++) reponses.push(() => OK({}, `"e${i}"`));
  const s = serveurFaux(reponses);
  const { call } = lecteur(s);
  for (let i = 0; i <= N.MEMORY_MAX + 1; i++) await call('GET', `/api/x/${i}`);
  // The first path has left the memory: it goes bare again.
  await call('GET', '/api/x/0');
  assert.equal(siNoneMatch(s.appels[N.MEMORY_MAX + 2].requete), undefined);
  // The last path still holds: it goes conditioned again.
  await call('GET', `/api/x/${N.MEMORY_MAX + 1}`);
  const dernier = s.appels[s.appels.length - 1];
  assert.equal(dernier.chemin, `/api/x/${N.MEMORY_MAX + 1}`);
  assert.equal(siNoneMatch(dernier.requete), `"e${N.MEMORY_MAX + 1}"`);
});

test('un POST n\'est jamais mémorisé : le GET d\'après repart nu', async () => {
  const s = serveurFaux([() => OK({ ok: true }, '"e1"'), () => OK({ ok: true }, '"e1"'),
    () => OK({ v: 1 }, '"e2"')]);
  const { call } = lecteur(s);
  await call('POST', '/api/ui/threads/7/messages', { texte: 'a' });
  await call('POST', '/api/ui/threads/7/messages', { texte: 'a' });
  assert.equal(siNoneMatch(s.appels[1].requete), undefined); // an action goes as is
  await call('GET', '/api/ui/threads/7/messages');
  assert.equal(siNoneMatch(s.appels[2].requete), undefined); // nothing kept from POSTs
});

test('un GET avec corps n\'est pas mémorisé (la clé de fusion, elle, ne bouge pas)', async () => {
  const s = serveurFaux([() => OK({ v: 1 }, '"e1"'), () => OK({ v: 1 }, '"e1"'),
    () => OK({ v: 1 }, '"e1"')]);
  const { call } = lecteur(s);
  await call('GET', '/api/threads/7/messages', { q: 1 });
  await call('GET', '/api/threads/7/messages', { q: 1 });
  assert.equal(siNoneMatch(s.appels[1].requete), undefined);
  // The bare path was memorized elsewhere: conditioned.
  await call('GET', '/api/threads/7/messages');
  assert.equal(siNoneMatch(s.appels[2].requete), undefined);
});

test('une erreur ordinaire (404) ne remplace pas la mémoire : le suivant reconditionne', async () => {
  const s = serveurFaux([() => OK({ v: 1 }, '"e1"'), () => ({ ok: false, status: 404,
    headers: { get: () => null }, json: async () => null }), () => INCHANGE()]);
  const { call, reprises } = lecteur(s);
  const premier = await call('GET', '/api/threads/7');
  await assert.rejects(call('GET', '/api/threads/7'), (e) => e.status === 404);
  // The following 304 still returns the data of the first 200: the failure kept
  // nothing.
  assert.equal(await call('GET', '/api/threads/7'), premier);
  const dernier = s.appels[s.appels.length - 1];
  assert.equal(siNoneMatch(dernier.requete), '"e1"');
  assert.equal(reprises(), 0);
});

// -- the server clock, recomputed ages ------------------------------------------

const avecDate = (corps, etag, dateServeur) => ({ ok: true, status: 200,
  headers: { get: (n) => (String(n).toLowerCase() === 'etag' ? etag
    : String(n).toLowerCase() === 'date' ? dateServeur : null) },
  json: async () => corps });

test('l\'en-tête Date de chaque réponse règle l\'horloge du serveur, un 304 aussi', async () => {
  N.clock.decalageMs = 0;
  const dateServeur = new Date(Date.now() + 5000).toUTCString();
  const attendu = Date.parse(dateServeur); // the Date header is precise to the second
  const s = serveurFaux([() => avecDate({ v: 1 }, '"e1"', dateServeur), () => INCHANGE()]);
  const { call } = lecteur(s);
  await call('GET', '/api/ui/pour-toi');
  assert.ok(Math.abs(N.now() - attendu) < 50); // the server time is read
  const decalage = N.clock.decalageMs;
  await call('GET', '/api/ui/pour-toi');              // a 304 carries its Date too
  assert.ok(Math.abs(N.clock.decalageMs - decalage) < 50);
});

test('sans en-tête Date, le décalage connu reste', async () => {
  N.clock.decalageMs = 7000;
  const s = serveurFaux([() => OK({ v: 1 }, '"e1"')]);
  const { call } = lecteur(s);
  await call('GET', '/api/threads/7');
  assert.equal(N.clock.decalageMs, 7000);
  N.clock.decalageMs = 0;
});

test('ageMinute : le compte en minutes pleines qu\'affichait age_min', () => {
  const mtn = Date.parse('2026-10-20T10:05:30Z');
  assert.equal(P.ageMinute('2026-10-20T10:00:00Z', mtn), 5); // 5 min 30 s: 5 full minutes
  assert.equal(P.ageMinute('2026-10-20T10:05:00Z', mtn), 0);
  assert.equal(P.ageMinute('2026-10-20T10:06:00Z', mtn), 0); // in the future: 0, never negative
  assert.equal(P.ageMinute('illisible', mtn), null);
});

test('depuisFenetre : le since du serveur pour les jours, sinon la grille des tranches', () => {
  const mtn = Date.parse('2026-10-20T10:03:27Z');
  // 10:03:27 → 5 min grid = 10:00; the 3 h period (36 × 5) starts at 10:00 - 175 min,
  // its last slot [10:00, 10:05) is partial and contains now.
  assert.equal(RP.sinceWindow({ h: 3, bucket_min: 5, buckets: 36 }, mtn),
    Date.parse('2026-10-20T07:05:00Z'));
  // Same slot → same start: the stability the 304 expects.
  assert.equal(RP.sinceWindow({ h: 3, bucket_min: 5, buckets: 36 },
    Date.parse('2026-10-20T10:00:00Z')), Date.parse('2026-10-20T07:05:00Z'));
  // At the next slot, the grid moves forward by one slot.
  assert.equal(RP.sinceWindow({ h: 3, bucket_min: 5, buckets: 36 },
    Date.parse('2026-10-20T10:05:00Z')), Date.parse('2026-10-20T07:10:00Z'));
  // Periods in Paris days: the server's since is authoritative (microseconds trimmed,
  // like noyau.parse).
  assert.equal(RP.sinceWindow({ h: 720, bucket_min: 1440, buckets: 30,
    since: '2026-09-21T00:00:00.123456Z' }, mtn), Date.parse('2026-09-21T00:00:00.123Z'));
  // Without a readable slot: NaN.
  assert.equal(RP.sinceWindow({ h: 3, since: 'x' }, mtn), NaN);
  // The recent grid: 24 × 5 min, last bucket = that of the current one.
  assert.equal(RP.sinceRecent(mtn), Date.parse('2026-10-20T08:05:00Z'));
});
