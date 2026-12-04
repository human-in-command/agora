// Unit tests: on a weak network, reads no longer pile up. An identical GET (same
// path) already in flight returns the same promise — a single fetch; a POST always
// goes; a poll skips its tick if the previous read lags; the exceeded delay of a
// poll counts as a missed tick — never the resume banner (reserved for 502/503 and
// the outright network error, reconnect-pure.js). The former rules remain: Agora
// unavailable, a read waits for the resume and is replayed, an action fails and
// never restarts on its own.
//
// COMMAND (from the repository root):
//   node --test tests/front/lot-e-60.test.mjs
//
// core-pure.js imports nothing: `fetch`, unavailability and resume are injected —
// the server here is a fake, the resume a spy.

import test from 'node:test';
import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const dossier = '../../sentinel_agora/v2/static/js/';
const N = await import(fileURLToPath(new URL(dossier + 'core-pure.js', import.meta.url)));
const R = await import(fileURLToPath(new URL(dossier + 'reconnect-pure.js', import.meta.url)));

class ApiError extends Error {
  constructor(status, body) {
    super((body && body.why) || `Erreur ${status}`);
    this.status = status;
    this.body = body || {};
  }
}

const OK = (corps) => ({ ok: true, status: 200, headers: { get: () => null },
  json: async () => corps });
const COUPURE = { ok: false, status: 502, json: async () => null };

/** A fake server: counts the calls; without a given response, it holds the
 *  request (`tenus`) until it is released — a stalled network. */
function serveurFaux(reponse) {
  const appels = [];
  const tenus = [];
  const fetch = (chemin, requete) => {
    appels.push({ chemin, requete });
    if (reponse) return reponse(appels.length - 1, chemin, requete);
    return new Promise((resoudre, rejeter) => { tenus.push({ resoudre, rejeter }); });
  };
  return {
    fetch, appels, tenus,
    rendre: () => { while (tenus.length) tenus.shift().resoudre(OK({ n: 1 })); },
  };
}

/** Agora's call, plugged into the fake server; `attendreReprise` is a spy: the
 *  resume banner must not light up here. */
function lecteur(serveur, reprise) {
  return N.createReader({
    fetch: serveur.fetch,
    indisponible: R.unavailable,
    echecGeste: R.actionFailure,
    attendreReprise: reprise || (() => Promise.resolve()),
    ApiError,
  });
}

/** A fetch that waits for the request to be aborted — a black-hole connection,
 *  which only the poll delay unties. */
const trouNoir = (chemin, requete) => new Promise((resoudre, rejeter) => {
  requete.signal.addEventListener('abort', () => {
    const e = new Error('Abandonnée');
    e.name = 'AbortError';
    rejeter(e);
  });
});

test('deux call GET identiques simultanés : un seul fetch, la même promesse', async () => {
  const s = serveurFaux(() => OK({ v: 7 }));
  const call = lecteur(s);
  const [a, b] = await Promise.all([
    call('GET', '/api/ui/pour-toi'),
    call('GET', '/api/ui/pour-toi'),
  ]);
  assert.equal(s.appels.length, 1);
  assert.deepEqual(a, { v: 7 });
  assert.equal(b, a);
});

test('deux GET de chemins différents, puis un identique après le retour : deux puis un', async () => {
  const s = serveurFaux(() => OK({}));
  const call = lecteur(s);
  await Promise.all([call('GET', '/api/ui/pour-toi'), call('GET', '/api/threads/7')]);
  assert.equal(s.appels.length, 2); // not the same path: not merged
  await call('GET', '/api/ui/pour-toi');
  await call('GET', '/api/ui/pour-toi');
  assert.equal(s.appels.length, 4); // the flight empties: each read goes again
});

test('deux POST simultanés : deux fetch — un geste n’est jamais fusionné', async () => {
  const s = serveurFaux(() => OK({}));
  const call = lecteur(s);
  await Promise.all([
    call('POST', '/api/ui/threads/7/messages', { texte: 'a' }),
    call('POST', '/api/ui/threads/7/messages', { texte: 'a' }),
  ]);
  assert.equal(s.appels.length, 2);
});

test('la clé de fusion est le chemin ET le délai : un GET sans délai ne se fond pas dans un GET avec', async () => {
  const s = serveurFaux(() => OK({ v: 1 }));
  const call = lecteur(s);
  const [sans, avec] = await Promise.all([
    call('GET', '/api/ui/pour-toi'),
    call('GET', '/api/ui/pour-toi', undefined, { delaiMs: 20000 }),
  ]);
  assert.equal(s.appels.length, 2); // two reads, never delai_poll for the one without delay
  assert.deepEqual(sans, { v: 1 });
  assert.deepEqual(avec, { v: 1 });
  // same path, same delay: the merge does happen
  await Promise.all([
    call('GET', '/api/ui/pour-toi', undefined, { delaiMs: 20000 }),
    call('GET', '/api/ui/pour-toi', undefined, { delaiMs: 20000 }),
  ]);
  assert.equal(s.appels.length, 3);
});

test('ensemble : les deux lectures du tick partent en parallèle, la garde attend les deux', async () => {
  const s = serveurFaux(); // reads held: stalled network
  const call = lecteur(s);
  const garde = N.createGuard();
  const parties = [];
  const tick = N.set(
    () => { parties.push('pour-toi'); return call('GET', '/api/ui/pour-toi'); },
    () => { parties.push('fil'); return call('GET', '/api/threads/7'); });

  const premier = garde.passer(tick);
  assert.deepEqual(parties, ['pour-toi', 'fil']); // sent together, not in series
  assert.equal(s.appels.length, 2);
  assert.equal(garde.passer(tick), null);         // in flight: the next tick skips
  s.rendre();
  await premier;                                  // the guard waits for both
  const dernier = garde.passer(tick);
  assert.equal(s.appels.length, 4);
  s.rendre();
  const [a, b] = await dernier;
  assert.deepEqual(a.value, { n: 1 });
  assert.deepEqual(b.value, { n: 1 });
});

test('ensemble : une lecture qui échoue seule ne retient pas l’autre, rien ne crie', async () => {
  // 404: an ordinary error, which does not wait for the resume (a 502 would be replayed
  // and succeed — existing rule).
  const s = serveurFaux((i) => (i === 0
    ? { ok: false, status: 404, json: async () => null } : OK({ v: 2 })));
  const call = lecteur(s);
  const tick = N.set(
    () => call('GET', '/api/ui/pour-toi'),
    () => call('GET', '/api/threads/7'));
  const [a, b] = await tick(); // allSettled: the tick settles despite the failure
  assert.equal(a.status, 'rejected');
  assert.equal(a.reason.status, 404);
  assert.deepEqual(b.value, { v: 2 });
});

test('un tick pendant une lecture en vol : sauté, aucun fetch ; revenu, le suivant repart', async () => {
  const s = serveurFaux(); // the reads wait: stalled network
  const call = lecteur(s);
  const garde = N.createGuard();
  const tick = () => garde.passer(() => call('GET', '/api/threads/7/messages'));

  const premier = tick();
  assert.equal(s.appels.length, 1);
  assert.equal(tick(), null);        // in flight: the next tick passes its turn
  assert.equal(tick(), null);
  assert.equal(s.appels.length, 1);  // no further fetch
  s.rendre();
  assert.deepEqual(await premier, { n: 1 });
  const dernier = tick();            // back: the following tick goes again
  assert.equal(s.appels.length, 2);
  s.rendre();
  assert.deepEqual(await dernier, { n: 1 });
});

test('délai de poll dépassé : un tick manqué, jamais de bandeau de reprise', async () => {
  let reprises = 0;
  const call = N.createReader({
    fetch: trouNoir,
    indisponible: R.unavailable,
    echecGeste: R.actionFailure,
    attendreReprise: () => { reprises += 1; return Promise.resolve(); },
    ApiError,
  });
  await assert.rejects(
    call('GET', '/api/ui/pour-toi', undefined, { delaiMs: 15 }),
    (e) => e instanceof ApiError && e.status === 0 && e.body.error === 'delai_poll');
  assert.equal(reprises, 0); // the banner stays reserved for 502/503 and the network
});

test('deux GET identiques et un délai dépassé : un seul fetch, les deux manqués, pas de reprise', async () => {
  let reprises = 0;
  const call = N.createReader({
    fetch: trouNoir,
    indisponible: R.unavailable,
    echecGeste: R.actionFailure,
    attendreReprise: () => { reprises += 1; return Promise.resolve(); },
    ApiError,
  });
  const resultats = await Promise.allSettled([
    call('GET', '/api/pulse', undefined, { delaiMs: 15 }),
    call('GET', '/api/pulse', undefined, { delaiMs: 15 }),
  ]);
  assert.equal(resultats[0].status, 'rejected');
  assert.equal(resultats[1].status, 'rejected');
  assert.equal(resultats[1].reason.body.error, 'delai_poll');
  assert.equal(reprises, 0);
});

test('tickManque : reconnaît l’erreur du délai dépassé, elle seule', () => {
  // The views use it to silence a missed tick; "Pour toi" says it in place — it does
  // not call it.
  assert.equal(N.missedTick(new ApiError(0, { error: 'delai_poll' })), true);
  assert.equal(N.missedTick(new ApiError(502, { error: 'agora_indisponible' })), false);
  assert.equal(N.missedTick(new ApiError(404, null)), false);
  assert.equal(N.missedTick(null), false);
  assert.equal(N.missedTick(new Error('autre')), false);
});

test('Agora indisponible (502) : une lecture attend la reprise et se rejoue (règle intacte)', async () => {
  let coupure = true;
  const s = serveurFaux(() => (coupure ? COUPURE : OK({ v: 1 })));
  let reprises = 0;
  const call = N.createReader({
    fetch: s.fetch,
    indisponible: R.unavailable,
    echecGeste: R.actionFailure,
    attendreReprise: () => { reprises += 1; coupure = false; return Promise.resolve(); },
    ApiError,
  });
  assert.deepEqual(await call('GET', '/api/threads/7'), { v: 1 });
  assert.equal(reprises, 1);
  assert.equal(s.appels.length, 2); // replayed once, after the resume
});

test('un geste sur 502 : il échoue et ne repart jamais seul (règle intacte)', async () => {
  const s = serveurFaux(() => COUPURE);
  const call = lecteur(s);
  await assert.rejects(
    call('POST', '/api/ui/threads/7/messages', { texte: 'x' }),
    (e) => e.status === 502 && e.body.error === 'agora_indisponible');
  assert.equal(s.appels.length, 1);
});
