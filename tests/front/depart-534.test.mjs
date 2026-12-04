// Pure unit tests: leaving a thread with a reason, and the visible departure — the
// mandatory reason (200 characters at most, counter), reading a departure message
// (`event: "depart"`, `event_data: {qui, raison, auto}`), its text in the thread
// and in previews, its color (the slot of the session's repository), and what is
// not one (automatic departures, ordinary system lines). departure-pure.js: neither
// DOM nor network.
//
// COMMAND (from the repository root):
//   node tests/front/depart-534.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const dossier = '../../sentinel_agora/v2/static/js/';
let D; let T;
try {
  D = await import(fileURLToPath(new URL(dossier + 'departure-pure.js', import.meta.url)));
  T = await import(fileURLToPath(new URL(dossier + 'tints-pure.js', import.meta.url)));
} catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

const qui = { handle: 'nomad-control-claude@p52', nom: 'Nomade', role: 'Nomade', color_slot: 2 };
const depart = (x) => ({ id: 9, kind: 'event', event: 'left', created_at: '2026-10-09T20:00:00Z',
  content: 'Nomade a quitté le fil', event_data: { qui, raison: 'ma part est faite', auto: false }, ...x });

// -- the reason -------------------------------------------------------------------------

cas('raison : 200 caractères au plus', () => { assert.equal(D.CAUSE_MAX, 200); });

cas('raison : vide ou blanche → refusée ; sinon gardée, rognée', () => {
  assert.equal(D.validCause('').ok, false);
  assert.equal(D.validCause('   \n ').ok, false);
  assert.deepEqual(D.validCause('  fini ici  '), { ok: true, texte: 'fini ici', longueur: 8, reste: 192 });
});

cas('raison : au-delà de 200 → refusée (le compteur passe en négatif)', () => {
  const r = D.validCause('x'.repeat(201));
  assert.equal(r.ok, false);
  assert.equal(r.reste, -1);
  assert.equal(D.validCause('x'.repeat(200)).ok, true);
});

cas('raison : le compteur', () => {
  assert.equal(D.reasonCounter(''), '0 / 200');
  assert.equal(D.reasonCounter('abc'), '3 / 200');
});

// -- the departure message ------------------------------------------------------------

cas('départ volontaire : lu, avec qui, raison et date', () => {
  const d = D.departureOf(depart());
  assert.equal(d.nom, 'Nomade');
  assert.equal(d.raison, 'ma part est faite');
  assert.equal(d.le, '2026-10-09T20:00:00Z');
  assert.equal(d.slot, 2);
});

cas('départ : quel que soit le `kind` porté (systeme ou event)', () => {
  assert.ok(D.departureOf(depart({ kind: 'system' })));
});

cas('départ automatique (auto: true) : pas un départ visible, sa ligne reste', () => {
  assert.equal(D.departureOf(depart({ event_data: { qui, raison: null, auto: true, cause: 'session terminée' } })), null);
});

cas('lignes ordinaires : null (retrait par l’interface, session terminée, autre événement, message)', () => {
  assert.equal(D.departureOf({ kind: 'system', event: 'removed', event_data: { par: 'systeme', retire: 'x' } }), null);
  assert.equal(D.departureOf({ kind: 'system', event: 'joined', event_data: {} }), null);
  assert.equal(D.departureOf({ kind: 'message', content: 'bonjour' }), null);
  assert.equal(D.departureOf(null), null);
});

cas('départ d’avant (`retrait` avec `quitte`, sans raison) : sa ligne système reste', () => {
  assert.equal(D.departureOf({ kind: 'system', event: 'removed', created_at: 't',
    event_data: { quitte: true, retire: 'scribe', par: 'agent' } }), null);
});

cas('nom : `nom`, sinon le rôle, sinon « dépôt · code », sinon le handle court', () => {
  assert.equal(D.departureOf(depart({ event_data: { qui: { role: 'R' }, raison: 'r' } })).nom, 'R');
  assert.equal(D.departureOf(depart({ event_data: { qui: { code: 'janeh', repo: 'nomad-control' }, raison: 'r' } })).nom,
    'nomad-control · janeh');
  assert.equal(D.departureOf(depart({ event_data: { qui: { handle: 'abc-claude@p52' }, raison: 'r' } })).nom, 'abc-claude');
});

cas('texte : « X a quitté le fil — raison : … », ou sans raison', () => {
  assert.equal(D.departureText(D.departureOf(depart())), 'Nomade a quitté le fil — raison : ma part est faite');
  assert.equal(D.departureText({ nom: 'scribe', raison: null }), 'scribe a quitté le fil');
});

cas('aperçu (Pour toi) : un extrait qui porte l’événement', () => {
  const x = { auteur: 'x', extrait: 'Nomade a quitté le fil', event: 'left',
    event_data: { qui, raison: 'ma part est faite', auto: false }, age_min: 3 };
  assert.equal(D.departureText(D.departureOf(x)), 'Nomade a quitté le fil — raison : ma part est faite');
});

cas('couleur : la case du dépôt, une nuance par thème (≥ 4,5:1), null sans case', () => {
  const c = D.startColor(2);
  assert.equal(c.sombre, T.shades(T.slotBase(2), 1, T.DARK_BACKGROUNDS)[0]);
  assert.equal(c.clair, T.shades(T.slotBase(2), 1, T.LIGHT_BACKGROUNDS)[0]);
  assert.equal(D.startColor(null), null);
  assert.equal(D.startColor(undefined), null);
});

console.log(`${n - echecs}/${n} cas`);
process.exit(echecs ? 1 : 0);
