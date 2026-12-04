// Pure unit tests: Sessions v2, arranged by what there is to do — À nettoyer
// (unreachable, without thread, mute), Au travail (by thread, the hottest at the
// top), En veille (by repository); search, machine pills, real effect of the
// selection (sessions-pure.js — no import, neither DOM nor network).
//
// COMMAND (from the repository root):
//   node tests/front/sessions-v2-612.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const chemin = fileURLToPath(new URL(
  '../../sentinel_agora/v2/static/js/sessions-pure.js', import.meta.url));
let P;
try { P = await import(chemin); } catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

const NOW = Date.parse('2026-10-10T10:00:00Z');
const ilYa = (min) => new Date(NOW - min * 60000).toISOString();
const fil = (id, subject = `fil ${id}`) => ({ id, subject, participating: true, by_session: true });
const S = (id, o = {}) => ({ id, code: `c${id}`, role: `Session ${id}`, repo: 'depot-a', machine: 'sentinel',
  state: 'listening', paused: false, ended_at: null, no_open_thread: false,
  threads: { open: [fil(1)], closed: [] }, last_activity: { at: ilYa(60), source: 'message' },
  metrics: { percent: 20, in_turn: false }, ...o });
const ids = (l) => l.map((x) => (x.s ? x.s.id : x.id));

// -- the arrangement rule -----------------------------------------------------------------

// to clean = nobody needs it any more — unreachable, otherwise without an open
// thread; never a session at work.
cas('injoignable, puis sans fil : à nettoyer, dans cet ordre de raison', () => {
  const r = P.arrangeSessions([S(2, { no_open_thread: true }), S(1, { state: 'injoignable' })], NOW);
  assert.deepEqual(r.nettoyer.map((x) => [x.s.id, x.raison]), [[1, 'injoignable'], [2, 'sans_fil']]);
  assert.deepEqual(r.travail, []);
  assert.deepEqual(r.veille, []);
});

cas('silencieuse depuis des heures dans un fil ouvert : en veille, pas à nettoyer', () => {
  const r = P.arrangeSessions([S(1, { last_activity: { at: ilYa(900) } })], NOW);
  assert.deepEqual(ids(r.veille), [1]);
  assert.equal(r.nettoyer.length, 0);
});

cas('au travail sans fil ouvert : au travail, jamais à nettoyer', () => {
  const r = P.arrangeSessions([
    S(1, { no_open_thread: true, metrics: { percent: 10, in_turn: true } }),
    S(2, { no_open_thread: true, last_activity: { at: ilYa(2), source: 'message' } }),
  ], NOW);
  assert.deepEqual(ids(r.travail), [1, 2]);
  assert.equal(r.nettoyer.length, 0);
});

cas('en pause et sans fil : à nettoyer (sans fil) ; en pause dans un fil : en veille', () => {
  assert.equal(P.cleanCause(S(1, { paused: true, no_open_thread: true })), 'sans_fil');
  const r = P.arrangeSessions([S(2, { paused: true })], NOW);
  assert.deepEqual(ids(r.veille), [2]);
});

// without the activity response, the single rule read from the line (turn in progress
// or busy, or a message less than 3 min old).
cas('travaillent : en tour, occupée, ou message il y a moins de 3 min ; sinon en veille', () => {
  const r = P.arrangeSessions([
    S(1, { metrics: { percent: 30, in_turn: true } }),
    S(2, { state: 'busy' }),
    S(3, { last_activity: { at: ilYa(2.9), source: 'message' } }),
    S(4, { last_activity: { at: ilYa(3.1), source: 'message' } }),
    S(5, { last_activity: { at: ilYa(1), source: 'tour' } }),
    S(6),
  ], NOW);
  assert.deepEqual(ids(r.travail), [1, 2, 3]);
  assert.deepEqual(ids(r.veille), [4, 5, 6]);
});

cas('les terminées ne sont rangées nulle part ; chaque ouverte dans une seule colonne', () => {
  const l = [S(1, { ended_at: ilYa(5) }), S(2), S(3, { state: 'injoignable' }), S(4, { state: 'busy' })];
  const r = P.arrangeSessions(l, NOW);
  assert.equal(r.nettoyer.length + r.travail.length + r.veille.length, 3);
  assert.deepEqual(P.figuresV2(l, r), { ouvertes: 3, ecoute: 1, travail: 1, nettoyer: 1 });
});

cas('etatAffiche : « tour » prime sur l’écoute, jamais sur l’injoignable', () => {
  assert.equal(P.shownState(S(1, { metrics: { in_turn: true } })), 'tour');
  assert.equal(P.shownState(S(1, { state: 'injoignable', metrics: { in_turn: true } })), 'injoignable');
  assert.equal(P.shownState(S(1)), 'ecoute');
});

// -- Au travail, by thread -------------------------------------------------------------------

const T = (id, recents, sessions = [], min = 1) => ({ id, recent: recents, last_activity_at: ilYa(min), sessions });

cas('une session va sous le fil où elle a le plus écrit ; le fil le plus chaud en haut', () => {
  const a = S(1, { threads: { open: [fil(10), fil(20)], closed: [] } });
  const b = S(2, { threads: { open: [fil(20)], closed: [] } });
  const threads = [T(10, 3, [{ code: 'c1', recent: 1 }]), T(20, 9, [{ code: 'c1', recent: 0 }, { code: 'c2', recent: 4 }])];
  const g = P.groupByThread([a, b], threads);
  assert.deepEqual(g.map((x) => [x.fil.id, x.recents, ids(x.sessions)]), [[20, 9, [2]], [10, 3, [1]]]);
});

cas('à égalité de messages de la session, le fil le plus chaud, puis le plus récent', () => {
  const a = S(1, { threads: { open: [fil(10), fil(20), fil(30)], closed: [] } });
  assert.equal(P.groupByThread([a], [T(10, 2), T(20, 5), T(30, 5, [], 0)])[0].fil.id, 30);
});

cas('sans vue d’ensemble : le premier fil ouvert, sans chaleur', () => {
  const a = S(1, { threads: { open: [fil(7, 'sept'), fil(8)], closed: [] } });
  assert.deepEqual(P.groupByThread([a], null), [{ fil: { id: 7, subject: 'sept' }, recents: 0, sessions: [a] }]);
});

cas('un fil où elle ne participe pas ne compte pas ; sans fil du tout, groupe « null » en dernier', () => {
  const a = S(1, { threads: { open: [{ ...fil(10), participating: false }, fil(20)], closed: [] } });
  const b = S(2, { threads: { open: [], closed: [] } });
  const g = P.groupByThread([b, a], [T(10, 50, [{ code: 'c1', recent: 9 }]), T(20, 1)]);
  assert.deepEqual(g.map((x) => (x.fil ? x.fil.id : null)), [20, null]);
});

// -- En veille, by repository ------------------------------------------------------------------

cas('par dépôt : le plus fourni d’abord, puis l’alphabet, « sans dépôt » en dernier', () => {
  const l = [S(1, { repo: 'b' }), S(2, { repo: 'aucun' }), S(3, { repo: 'a' }), S(4, { repo: 'c' }), S(5, { repo: 'c' })];
  assert.deepEqual(P.groupByRepo(l).map((g) => [g.depot, ids(g.sessions)]),
    [['c', [4, 5]], ['a', [3]], ['b', [1]], [null, [2]]]);
});

// -- search, machines, ring, selection --------------------------------------------------

cas('recherche : chaque mot, casse et accents ignorés, sur nom, dépôt, machine, modèle, fil', () => {
  const l = [S(1, { role: 'Éprouveur dashboards', repo: 'source-matrix' }),
    S(2, { role: 'Lot 612', machine: 'alien', threads: { open: [fil(3, 'Refonte Sessions v2')], closed: [] } }),
    S(3, { role: null, code: 'kocat', repo: 'forge', model: 'claude-opus-5-5' })];
  assert.deepEqual(ids(P.searchSessions(l, 'eprouveur')), [1]);
  assert.deepEqual(ids(P.searchSessions(l, 'SESSIONS alien')), [2]);
  assert.deepEqual(ids(P.searchSessions(l, 'opus kocat')), [3]);
  assert.deepEqual(ids(P.searchSessions(l, '  ')), [1, 2, 3]);
  assert.deepEqual(ids(P.searchSessions(l, 'introuvable')), []);
});

cas('compteMachines : la plus fournie d’abord, puis l’alphabet', () => {
  const l = [S(1, { machine: 'nomade' }), S(2), S(3, { machine: 'alien' }), S(4)];
  assert.deepEqual(P.countMachines(l), [{ machine: 'sentinel', n: 2 }, { machine: 'alien', n: 1 }, { machine: 'nomade', n: 1 }]);
});

cas('niveauAnneau : bas, moyen dès 50 %, haut au-delà de 85 %, inconnu sans mesure', () => {
  assert.deepEqual([null, 0, 49, 50, 85, 86].map(P.ringLevel), ['inconnu', 'bas', 'bas', 'moyen', 'moyen', 'haut']);
});

cas('texteMax : « 1 M », « 1,5 M », « 200 k », null sans taille', () => {
  assert.deepEqual([1000000, 1500000, 200000, 0, null].map(P.maxText), ['1 M', '1,5 M', '200 k', null, null]);
});

cas('casesDepots : la case de palet de Réseau par dépôt, jamais inventée', () => {
  const m = P.repoSlots([{ repo: 'a', color_slot: 2 }, { repo: 'a', color_slot: 4 }, { repo: 'b', color_slot: null }, { repo: null, color_slot: 1 }]);
  assert.deepEqual([...m], [['a', 2]]);
});

cas('effetSelection : l’effet réel de « Terminer », par mode, au singulier et au pluriel', () => {
  assert.equal(P.selectionEffect(['process', 'process', 'agora_only']),
    '2 processus arrêtés par leur machine · 1 fermée dans Agora seulement');
  assert.equal(P.selectionEffect(['process', 'none', 'requested']),
    '1 processus arrêté par sa machine · 1 fin déjà demandée · 1 impossible à terminer d’ici');
  assert.equal(P.selectionEffect(['none', 'none']), '2 impossibles à terminer d’ici');
});

cas('limiter : les premières, « + N autres » ; pas de « + 1 autre » ; tout une fois déplié', () => {
  const l = [1, 2, 3, 4, 5, 6, 7, 8, 9, 10];
  assert.deepEqual(P.limitTo(l, 8, false), { visibles: [1, 2, 3, 4, 5, 6, 7, 8], reste: 2 });
  assert.deepEqual(P.limitTo(l.slice(0, 9), 8, false), { visibles: l.slice(0, 9), reste: 0 });
  assert.deepEqual(P.limitTo(l, 8, true), { visibles: l, reste: 0 });
});

console.log(`${n - echecs}/${n} cas`);
if (echecs) process.exit(1);
