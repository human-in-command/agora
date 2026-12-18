// Pure unit tests: the enriched Sessions screen and the alert line of "Pour toi" —
// context alert threshold, activity / context sort, unreachable ones grouped at the
// bottom, summary line, abbreviated open threads, Machine column only with several
// machines, filter by machine read from the address (sessions-pure.js — no import,
// neither DOM nor network).
//
// COMMAND (from the repository root):
//   node tests/front/sessions.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const chemin = fileURLToPath(new URL(
  '../../web/js/sessions-pure.js', import.meta.url));
let P;
try { P = await import(chemin); } catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

const mes = (pct, extra) => ({ percent: pct, context_used: 1000, ...extra });
// "For You" still serves the former shape.
const ctx = (id, pct, extra) => ({ session_id: id, role: `s${id}`, metrics: { percent: pct }, compaction_requested: null, ...extra });
const ses = (id, extra) => ({ id, role: `s${id}`, code: `c${id}`, machine: 'host', state: 'listening',
  ended_at: null, metrics: null, ...extra });
const ids = (l) => l.map((x) => x.id ?? x.session_id);

// -- context alert (Pour toi) -----------------------------------------------------

cas('le seuil d’alerte est 85 %, celui du rouge de la jauge', () => {
  assert.equal(P.ALERT_THRESHOLD, 85);
});

cas('alerte : au-delà de 85 % seulement (85 pile ne sonne pas), la plus pleine d’abord', () => {
  const r = P.contextAlerts([ctx(1, 54), ctx(2, 85), ctx(3, 86), ctx(4, 97.5), ctx(5, null)]);
  assert.deepEqual(ids(r), [4, 3]);
});

cas('alerte : une session dont le compactage est déjà demandé est dans « À compacter », pas ici', () => {
  const r = P.contextAlerts([ctx(1, 90, { compaction_requested: 12 }), ctx(2, 91)]);
  assert.deepEqual(ids(r), [2]);
});

cas('alerte : une session hibernée ne sonne pas, sa mesure dort avec elle (#1039)', () => {
  const r = P.contextAlerts([ctx(1, 99, { hibernated: true }), ctx(2, 95, { handoff: { state: 'hibernated' } }), ctx(3, 91)]);
  assert.deepEqual(ids(r), [3]);
});

cas('alerte : rien mesuré, rien à dire', () => {
  assert.deepEqual(P.contextAlerts([]), []);
  assert.deepEqual(P.contextAlerts(null), []);
  assert.deepEqual(P.contextAlerts([{ session_id: 1, metrics: null }]), []);
});

// -- state of a line of the view --------------------------------------------------------

cas('état : à l’écoute, occupée, sinon injoignable', () => {
  assert.equal(P.lineState(ses(1)), 'ecoute');
  assert.equal(P.lineState(ses(1, { state: 'busy' })), 'occupee');
  assert.equal(P.lineState(ses(1, { paused: true, push_paused_at: '2026-10-08T10:00:00Z' })), 'ecoute');
  assert.equal(P.lineState(ses(1, { state: 'injoignable' })), 'injoignable');
  assert.equal(P.lineState(ses(1, { state: 'terminee' })), 'injoignable');
});

// -- sort ---------------------------------------------------------------------------------

cas('tri par activité : l’ordre du serveur est gardé', () => {
  const l = [ses(1), ses(2, { metrics: mes(80) }), ses(3, { metrics: mes(10) })];
  assert.deepEqual(ids(P.sortSessions(l, 'activite')), [1, 2, 3]);
});

cas('tri par contexte : le plus plein d’abord, sans mesure en dernier, égalités dans l’ordre reçu', () => {
  const l = [ses(1), ses(2, { metrics: mes(20) }), ses(3, { metrics: mes(80) }),
    ses(4, { metrics: mes(20) }), ses(5, { metrics: mes(null) })];
  assert.deepEqual(ids(P.sortSessions(l, 'contexte')), [3, 2, 4, 1, 5]);
});

cas('tri : la liste reçue n’est pas modifiée', () => {
  const l = [ses(1), ses(2, { metrics: mes(80) })];
  P.sortSessions(l, 'contexte');
  assert.deepEqual(ids(l), [1, 2]);
});

// -- unreachable at the bottom -----------------------------------------------------------

cas('regroupement : les injoignables à part, l’ordre gardé dans chaque groupe', () => {
  const l = [ses(1), ses(2, { state: 'injoignable' }), ses(3, { state: 'busy' }),
    ses(4, { state: 'injoignable' }), ses(5)];
  const g = P.groupOpen(l);
  assert.deepEqual(ids(g.joignables), [1, 3, 5]);
  assert.deepEqual(ids(g.injoignables), [2, 4]);
});

// -- summary ------------------------------------------------------------------------------

cas('résumé : ouvertes, à l’écoute, en tour, injoignables, contexte le plus haut', () => {
  const l = [
    ses(1, { metrics: mes(49, { in_turn: true }) }),
    ses(2, { role: 'Incubator', metrics: mes(54) }),
    ses(3, { state: 'busy', metrics: mes(10, { in_turn: true }) }),
    ses(4, { state: 'injoignable', metrics: mes(99) }),
    ses(5, { ended_at: '2026-10-08T10:00:00Z' }),
  ];
  assert.deepEqual(P.openSummary(l), { ouvertes: 4, ecoute: 2, enTour: 2, injoignables: 1,
    plusHaut: { nom: 'Incubator', pourcentage: 54 } });
});

cas('résumé : une injoignable ne compte pas pour le contexte le plus haut ; aucune mesure, null', () => {
  const r = P.openSummary([ses(1), ses(2, { state: 'injoignable', metrics: mes(90) })]);
  assert.equal(r.plusHaut, null);
  assert.equal(r.ouvertes, 2);
});

cas('résumé : le nom est le rôle, sinon le code', () => {
  const r = P.openSummary([ses(1, { role: null, code: 'xuzig', metrics: mes(30) })]);
  assert.equal(r.plusHaut.nom, 'xuzig');
});

// -- open threads --------------------------------------------------------------------------

cas('fils abrégés : les premiers, et le reste en nombre', () => {
  const f = [{ id: 1 }, { id: 2 }, { id: 3 }];
  assert.deepEqual(P.shortenedThreads(f, 1), { visibles: [{ id: 1 }], reste: 2 });
  assert.deepEqual(P.shortenedThreads(f, 5), { visibles: f, reste: 0 });
  assert.deepEqual(P.shortenedThreads([], 1), { visibles: [], reste: 0 });
});

// -- filter by machine (link from Machines) -----------------------------------------

cas('filtre : /sessions/machine/<nom> filtre sur la machine ; sinon rien', () => {
  assert.equal(P.machineFromPath('/sessions/machine/host'), 'host');
  assert.equal(P.machineFromPath('/sessions/machine/workstation-p52'), 'workstation-p52');
  assert.equal(P.machineFromPath('/sessions/machine/a%20b'), 'a b');
  assert.equal(P.machineFromPath('/sessions'), null);
  assert.equal(P.machineFromPath('/sessions/machine/'), null);
  assert.equal(P.machineFromPath('/threads/12'), null);
  assert.equal(P.machineFromPath(''), null);
});

cas('filtre : le lien et sa lecture font l’aller-retour', () => {
  for (const m of ['host', 'a b', 'é/x']) assert.equal(P.machineFromPath(P.machineSessionsPath(m)), m);
});

// -- the exception of "terminer" ---------------------------------------------------------

cas('terminer : seule l’exception s’affiche (fermer dans Odea seulement)', () => {
  assert.equal(P.endException('process'), null);
  assert.equal(P.endException('agora_only'), 'terminer = fermer dans Odea seulement');
  assert.equal(P.endException('non'), null);
});

console.log(`${n - echecs}/${n} cas`);
process.exit(echecs ? 1 : 0);
