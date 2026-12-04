// Unit tests: the start of the interface. "session" and "pour-toi" start together,
// without waiting for each other — the former start queued them, one round trip
// lost (0.3 to 0.5 s on 4G). The "pour-toi" response, even if it arrives before the
// session, only reaches the screen once the session is confirmed logged in; a 401
// on the session keeps the code screen and nothing of "pour-toi" is displayed — the
// server refuses "pour-toi" without a session anyway, and its rejection is handled:
// it never shouts in the console.
//
// COMMAND (from the repository root):
//   node --test tests/front/demarrage-60.test.mjs
//
// startup-pure.js imports nothing: reads and screen are injected — Agora's DOM does
// not exist here.

import test from 'node:test';
import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const dossier = '../../sentinel_agora/v2/static/js/';
const D = await import(fileURLToPath(new URL(dossier + 'startup-pure.js', import.meta.url)));

const AUTHENTIFIEE = { authenticated: true, user: { login: 'clara' } };
const VISITEUR = { authenticated: false, login_required: false };

test('les deux lectures partent ensemble, sans attendre l\'une l\'autre', () => {
  const parties = [];
  // `demarrer` is not allowed to wait for the session before starting "pour-toi": when
  // the call returns, both reads have started.
  D.startUp(
    () => { parties.push('session'); return new Promise(() => {}); },
    () => { parties.push('pour-toi'); return new Promise(() => {}); },
    () => {});
  assert.deepEqual([...parties].sort(), ['pour-toi', 'session']);
});

test('partir lance les deux lectures et rend leurs promesses', async () => {
  let promessePourToi = null;
  const { session, pourToi } = D.leave(
    () => Promise.resolve(AUTHENTIFIEE),
    () => { promessePourToi = Promise.resolve({ questions: [1] }); return promessePourToi; });
  assert.equal(pourToi, promessePourToi); // the same read, never a second one
  assert.equal((await session).authenticated, true);
  assert.deepEqual(await pourToi, { questions: [1] });
});

test('« pour-toi » arrivé avant la session : affiché seulement après elle', async () => {
  let rendreSession = null;
  let rendrePourToi = null;
  let ouverte = null;
  const fini = D.startUp(
    () => new Promise((r) => { rendreSession = r; }),
    () => new Promise((r) => { rendrePourToi = r; }),
    (reponse, prete) => { ouverte = prete; });
  rendrePourToi({ questions: ['q1'] }); // the response arrives, the session does not
  await new Promise((r) => setTimeout(r, 0));
  assert.equal(ouverte, null);          // nothing on screen: the session has not confirmed
  rendreSession(AUTHENTIFIEE);
  assert.deepEqual(await fini, AUTHENTIFIEE);
  assert.ok(ouverte);                   // session confirmed: the response goes to the screen
  assert.deepEqual(await ouverte, { questions: ['q1'] });
});

test('session confirmée : `ouvrir` reçoit la réponse et la promesse de « pour-toi »', async () => {
  const recu = {};
  const reponse = await D.startUp(
    () => Promise.resolve(AUTHENTIFIEE),
    () => Promise.resolve({ questions: ['q1'] }),
    (s, prete) => { recu.session = s; recu.prete = prete; });
  assert.deepEqual(reponse, AUTHENTIFIEE);
  assert.equal(recu.session, reponse);
  assert.deepEqual(await recu.prete, { questions: ['q1'] });
});

test('un 401 sur la session : rien de « pour-toi » ne s\'affiche, l\'erreur remonte', async () => {
  let ouverte = 0;
  const refus = Object.assign(new Error('session refusée'), { status: 401, body: {} });
  await assert.rejects(
    D.startUp(
      () => Promise.reject(refus),
      () => Promise.resolve({ questions: ['q1'] }),
      () => { ouverte += 1; }),
    (e) => e.status === 401);
  await new Promise((r) => setTimeout(r, 0)); // "pour-toi" has time to settle
  assert.equal(ouverte, 0);                   // the code screen, nothing else
});

test('un visiteur non connecté : rien de « pour-toi » ne s\'affiche', async () => {
  let ouverte = 0;
  const reponse = await D.startUp(
    () => Promise.resolve(VISITEUR),
    () => Promise.resolve({ questions: ['q1'] }),
    () => { ouverte += 1; });
  assert.equal(reponse.authenticated, false);
  assert.equal(ouverte, 0);
});

test('une invitation (`ouvrir` null) : la session connectée n\'ouvre rien toute seule', async () => {
  let ouverte = 0;
  const reponse = await D.startUp(
    () => Promise.resolve(AUTHENTIFIEE),
    () => Promise.resolve({ questions: [] }),
    null);
  assert.equal(reponse.authenticated, true);
  assert.equal(ouverte, 0); // the arrival screen will decide
});

test('la réjection d\'un « pour-toi » jamais consommé est entendue, jamais non lue', async () => {
  const criees = [];
  const ecoute = (e) => criees.push(e);
  process.on('unhandledRejection', ecoute);
  try {
    // Visitor not logged in: the server refuses the read (401) and nobody consumes it —
    // the rejection must not blow up.
    await D.startUp(
      () => Promise.resolve(VISITEUR),
      () => Promise.reject(Object.assign(new Error('session'), { status: 401 })),
      () => {});
    await new Promise((r) => setTimeout(r, 10));
    assert.deepEqual(criees, []);
  } finally {
    process.off('unhandledRejection', ecoute);
  }
});
