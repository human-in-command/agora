// Pure unit tests: session activity on screen — labels and details, tokens of the
// last hour, top bar, state of a participant, reminder in the thread header
// (activity-pure.js); arrangement of the Sessions columns by known activity
// (sessions-pure.js). No import in the tested modules, neither DOM nor network.
//
// COMMAND (from the repository root):
//   node tests/front/activite-661.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const js = (nom) => fileURLToPath(new URL(`../../sentinel_agora/v2/static/js/${nom}`, import.meta.url));
let A; let P;
try { A = await import(js('activity-pure.js')); P = await import(js('sessions-pure.js')); } catch (e) {
  console.error(`ÉCHEC : ${e.message}`); process.exit(1);
}

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

const NOW = Date.parse('2026-10-12T17:30:00Z');
const ilYa = (s) => new Date(NOW - s * 1000).toISOString();
const act = (state, o = {}) => ({ state, detail: null, since: null, age_s: 20, stale: false, reliability: 'observed', ...o });
const heure = (sortie, o = {}) => ({ working_seconds: 600, input: 10, output: sortie, cache_read: 4100000, cache_write: 1200, requests: 9, ...o });
const S = (id, o = {}) => ({ id, code: `c${id}`, role: `Session ${id}`, agent: 'depot-claude', tool: 'claude-code',
  repo: 'depot', activity: act('idle'), tokens: null, last_hour: null, ...o });
const rep = (...sessions) => ({ now: new Date(NOW).toISOString(), machines: [{ machine: 'sentinel', sessions }] });

// -- states and labels -----------------------------------------------------------------------

cas('un état connu : travaille, attend, inactif ; inconnu, périmé ou absent : null', () => {
  assert.equal(A.knownState(act('working')), 'working');
  assert.equal(A.knownState(act('waiting')), 'waiting');
  assert.equal(A.knownState(act('idle')), 'idle');
  assert.equal(A.knownState(act('unknown')), null);
  assert.equal(A.knownState(act('working', { stale: true })), null);
  assert.equal(A.knownState(act('unknown', { stale: true })), null);
  assert.equal(A.knownState(null), null);
  assert.equal(A.knownState({ state: 'autre' }), null);
});

cas('« en veille » est le libellé de inactif, et seulement un libellé', () => {
  assert.equal(A.STATE_LABEL.idle, 'au repos');
  assert.equal(A.STATE_LABEL.working, 'travaille');
  assert.equal(A.STATE_LABEL.waiting, 'attend');
});

cas('les détails du connecteur en mots ; un mot inconnu reste tel quel', () => {
  assert.equal(A.detailText('working', 'commande'), 'lance une commande');
  assert.equal(A.detailText('working', 'tour'), 'tour en cours');
  assert.equal(A.detailText('working', 'outil'), 'utilise un outil');
  assert.equal(A.detailText('waiting', 'input needed'), 'une réponse');
  assert.equal(A.detailText('waiting', 'sandbox request'), 'une autorisation');
  assert.equal(A.detailText('waiting', 'dialog open'), 'un dialogue ouvert');
  assert.equal(A.detailText('waiting', 'quelque chose'), 'quelque chose');
  assert.equal(A.detailText('working', 'compile'), 'compile');
  assert.equal(A.detailText('working', null), null);
  assert.equal(A.detailText('idle', 'tour'), null);
});

cas('la ligne d\'état : libellé, détail, depuis ; sans date, pas de « depuis »', () => {
  const l = A.stateLine(S(1, { activity: act('working', { detail: 'commande', since: ilYa(720) }) }), NOW);
  assert.deepEqual(l, { etat: 'working', libelle: 'travaille', detail: 'lance une commande', depuisS: 720 });
  assert.equal(A.stateText(l), 'travaille · lance une commande · depuis 12 min');
  assert.equal(A.stateText(l, false), 'travaille · lance une commande');
  const sansDate = A.stateLine(S(2, { activity: act('idle') }), NOW);
  assert.equal(A.stateText(sansDate), 'au repos');
  assert.equal(A.stateLine(S(3, { activity: act('unknown') }), NOW), null);
  assert.equal(A.stateLine(S(4, { activity: null }), NOW), null);
});

cas('les durées : secondes, minutes, heures, jours', () => {
  assert.equal(A.duration(30), '30 s');
  assert.equal(A.duration(130), '2 min');
  assert.equal(A.duration(7300), '2 h');
  assert.equal(A.duration(3 * 86400), '3 j');
  assert.equal(A.secondsSince(null, NOW), null);
  assert.equal(A.secondsSince('pas une date', NOW), null);
  assert.equal(A.secondsSince(new Date(NOW + 5000).toISOString(), NOW), 0);
});

// -- tokens -----------------------------------------------------------------------------------

cas('les tokens en court : 812, 9,4 k, 38 k, 9,9 M, 12 M', () => {
  assert.equal(A.kTokens(812), '812');
  assert.equal(A.kTokens(9001), '9 k');
  assert.equal(A.kTokens(9400), '9,4 k');
  assert.equal(A.kTokens(38412), '38 k');
  assert.equal(A.kTokens(9_900_000), '9,9 M');
  assert.equal(A.kTokens(4_000_000), '4 M');
  assert.equal(A.kTokens(12_400_000), '12 M');
  assert.equal(A.kTokens(0), '0');
  assert.equal(A.kTokens(null), null);
});

cas('tokens / h = la sortie de la dernière heure ; sans mesure, « — »', () => {
  assert.equal(A.tokensPerHour(S(1, { last_hour: heure(38412) })), 38412);
  assert.equal(A.tokensPerHourText(S(1, { last_hour: heure(38412) })), '38 k / h');
  assert.equal(A.tokensPerHourText(S(2)), '—');
  assert.equal(A.tokensPerHour(S(3, { last_hour: { working_seconds: 10 } })), null);
});

cas('le survol des tokens : la sortie d\'abord, puis les autres compteurs séparés', () => {
  const t = A.tokensTitle(S(1, { last_hour: heure(38412, { working_seconds: 1460, requests: 92 }) })).split('\n');
  assert.equal(t[0], 'tokens produits sur la dernière heure : 38 k');
  assert.ok(t.includes('4,1 M de cache lu'));
  assert.ok(t.includes('92 requêtes'));
  assert.ok(t.includes('travaillé 24 min sur l\'heure'));
  assert.equal(A.tokensTitle(S(2, { why_not: { tokens: 'capacité non déclarée' } })),
    'tokens non mesurés : capacité non déclarée');
  assert.equal(A.tokensTitle(S(3)), 'tokens non mesurés pour cette session');
});

cas('la part de l\'heure travaillée, bornée entre 0 et 1', () => {
  assert.equal(A.timePart(S(1, { last_hour: heure(1, { working_seconds: 1800 }) })), 0.5);
  assert.equal(A.timePart(S(2, { last_hour: heure(1, { working_seconds: 5000 }) })), 1);
  assert.equal(A.timePart(S(3)), null);
});

cas('le total de la colonne : la somme des sorties mesurées ; aucune mesure, null', () => {
  assert.equal(A.totalTokensPerHour([S(1, { last_hour: heure(38000) }), S(2), S(3, { last_hour: heure(112000) })]), 150000);
  assert.equal(A.totalTokensPerHour([S(1), S(2)]), null);
});

// -- index, agents, top bar --------------------------------------------------------------------

cas('à plat, chaque session porte son poste et son handle agent@machine', () => {
  const l = A.flatten({ machines: [{ machine: 'sentinel', sessions: [S(1)] }, { machine: 'portable', sessions: [S(2)] }] });
  assert.deepEqual(l.map((s) => [s.id, s.machine, s.handle]),
    [[1, 'sentinel', 'depot-claude@sentinel'], [2, 'portable', 'depot-claude@portable']]);
  const ix = A.indexItems({ machines: [{ machine: 'sentinel', sessions: [S(1), S(2)] }] });
  assert.equal(ix.parId.get(2).code, 'c2');
  assert.deepEqual(ix.parHandle.get('depot-claude@sentinel').map((s) => s.id), [1, 2]);
  assert.equal(A.flatten(null).length, 0);
});

cas('un agent entier : travaille si l\'une travaille, sinon attend, sinon en veille si toutes sont connues', () => {
  assert.equal(A.agentState([S(1), S(2, { activity: act('working') })]), 'working');
  assert.equal(A.agentState([S(1), S(2, { activity: act('waiting') })]), 'waiting');
  assert.equal(A.agentState([S(1), S(2)]), 'idle');
  assert.equal(A.agentState([S(1), S(2, { activity: act('unknown') })]), null);
  assert.equal(A.agentState([]), null);
  assert.equal(A.carrierSession([S(1), S(2, { activity: act('waiting') }), S(3, { activity: act('working') })]).id, 3);
  assert.equal(A.carrierSession([]), null);
});

cas('la barre du haut : qui travaille, qui attend, la plus consommatrice d\'abord', () => {
  const r = A.topSummary(rep(
    S(1, { in_turn: true, activity: act('working', { since: ilYa(100) }), last_hour: heure(38000) }),
    S(2, { in_turn: true, activity: act('working', { since: ilYa(700) }), last_hour: heure(112000) }),
    S(3, { in_turn: true, activity: act('working', { since: ilYa(30) }) }),
    S(4, { activity: act('waiting', { detail: 'sandbox request' }) }),
    S(5),
    S(6, { activity: act('unknown', { stale: true }) })), NOW);
  assert.deepEqual(r.travail.map((s) => s.id), [2, 1, 3]);
  assert.deepEqual(r.attend.map((s) => s.id), [4]);
  assert.equal(r.connue, true);
  assert.equal(A.topText(r), '3 travaillent · 1 attend');
});

cas('la barre du haut : « · M attend » omis à zéro ; périmée ou inconnue seulement, la barre se tait', () => {
  assert.equal(A.topText(A.topSummary(rep(S(1, { in_turn: true, activity: act('working') })), NOW)), '1 travaille');
  assert.equal(A.topText(A.topSummary(rep(S(1)), NOW)), '0 travaille');
  const vide = A.topSummary(rep(S(1, { activity: act('unknown', { stale: true }) }), S(2, { activity: null })), NOW);
  assert.equal(vide.connue, false);
  assert.deepEqual([vide.travail.length, vide.attend.length], [0, 0]);
  assert.equal(A.topSummary(null, NOW).connue, false);
});

cas('le rappel de l\'en-tête du fil', () => {
  assert.equal(A.threadText([{ nom: 'Expert UX', etat: 'working' }, { nom: 'Analyste', etat: 'idle' }]),
    'Expert UX travaille');
  assert.equal(A.threadText([{ nom: 'Expert UX', etat: 'working' }, { nom: 'Intégrateur', etat: 'working' }]),
    'Expert UX, Intégrateur travaillent');
  assert.equal(A.threadText([1, 2, 3].map((i) => ({ nom: `S${i}`, etat: 'working' }))), '3 travaillent');
  assert.equal(A.threadText([{ nom: 'Expert UX', etat: 'working' }, { nom: 'T-513', etat: 'waiting' }]),
    'Expert UX travaille · T-513 attend');
  assert.equal(A.threadText([{ nom: 'Expert UX', etat: 'idle' }, null]), 'Expert UX au repos');
  assert.equal(A.threadText([{ nom: 'A', etat: 'idle' }, { nom: 'B', etat: 'idle' }]), null);
  assert.equal(A.threadText([null, null]), null);
});

cas('le nom d\'une session : son rôle, sinon « dépôt · code » ; l\'outil en clair', () => {
  assert.equal(A.activityName(S(1)), 'Session 1');
  assert.equal(A.activityName(S(2, { role: null })), 'depot · c2');
  assert.equal(A.activityName(S(3, { role: null, repo: 'aucun' })), 'c3');
  assert.equal(A.shortTool('cursor-agent'), 'Cursor');
  assert.equal(A.shortTool('claude-code'), 'Claude Code');
  assert.equal(A.shortTool('nouvel-outil'), 'nouvel-outil');
  assert.equal(A.shortTool(null), null);
});

// -- Sessions: known activity arranges the columns --------------------------------------------

const L = (id, o = {}) => ({ id, code: `c${id}`, role: `Session ${id}`, repo: 'depot-a', machine: 'sentinel',
  state: 'listening', paused: false, ended_at: null, no_open_thread: false,
  fils: { ouverts: [{ id: 1, sujet: 'fil 1', participe: true }], fermes: [] },
  last_activity: { at: new Date(NOW - 60 * 60000).toISOString() }, metrics: { pourcentage: 20, in_turn: false }, ...o });

// the column follows the ids that are working (the header's rule), not the
// connector state nor the Sessions line.
cas('Sessions : les ids qui travaillent → Travaillent ; le reste en veille', () => {
  const recente = { last_activity: { at: new Date(NOW - 60000).toISOString(), source: 'message' } };
  const etats = new Map([[1, 'working'], [3, 'idle']]);
  const r = P.arrangeSessions([L(1), L(2), L(3), L(4, recente)], NOW, new Set([2, 3]), etats);
  assert.deepEqual(r.travail.map((s) => s.id), [2, 3]);
  assert.deepEqual(r.veille.map((s) => s.id), [1, 4]);
  assert.equal(r.nettoyer.length, 0);
});

cas('Sessions : qui travaille ou attend n\'est jamais à nettoyer, même sans fil', () => {
  const etats = new Map([[4, 'waiting'], [5, 'idle']]);
  const r = P.arrangeSessions([L(1, { no_open_thread: true }), L(2), L(3, { state: 'injoignable' }),
    L(4, { no_open_thread: true }), L(5, { no_open_thread: true })], NOW, new Set([1]), etats);
  assert.deepEqual(r.travail.map((s) => s.id), [1]);
  assert.deepEqual(r.nettoyer.map((x) => [x.s.id, x.raison]), [[3, 'injoignable'], [5, 'sans_fil']]);
  assert.deepEqual(r.veille.map((s) => s.id), [2, 4]);
});

cas('Sessions : Au travail en une carte par session, dans l\'ordre des fils, chacune avec son fil', () => {
  const groupes = [{ fil: { id: 7, sujet: 'chaud' }, recents: 5, sessions: [L(1), L(2)] },
    { fil: null, recents: 0, sessions: [L(3)] }];
  assert.deepEqual(P.flattenByThread(groupes).map(({ s, fil }) => [s.id, fil && fil.id]), [[1, 7], [2, 7], [3, null]]);
  assert.deepEqual(P.flattenByThread(null), []);
});

console.log(`${n - echecs}/${n} cas`);
process.exit(echecs ? 1 : 0);
