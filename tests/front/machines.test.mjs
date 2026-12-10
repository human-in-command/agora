// Pure unit tests: the Machines screen (formerly "Postes") — inventory folded when
// everything is confirmed, sessions summarized per repository instead of being
// listed, what sessions can do once per tool (machines-pure.js — no import, neither
// DOM nor network).
//
// COMMAND (from the repository root):
//   node tests/front/machines.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const chemin = fileURLToPath(new URL(
  '../../web/js/machines-pure.js', import.meta.url));
let P;
try { P = await import(chemin); } catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

// -- the accounts of the Subscriptions screen ---------------------------------------------

cas('abonnements : un remplissage inconnu n’est pas montré, sauf s’il est seul', () => {
  const now = Date.parse('2026-01-08T12:00:00Z');
  const q = (utilization, resets_at) => ({ utilization, resets_at });
  const compte = (provider, ...quotas) => ({ provider, quotas });
  const vus = (...c) => P.shownAccounts(c, now).map((x) => x.provider);
  assert.deepEqual(vus(compte('anthropic', q(40, null)), compte('openai')), ['anthropic']);
  assert.deepEqual(vus(compte('openai')), ['openai']);
  assert.deepEqual(vus(compte('zai', q(0, null)), compte('openai', q(100, '2026-01-08T11:00:00Z'))), ['zai']);
  assert.deepEqual(vus(compte('zai', q(0, null)), compte('openai', q(100, '2026-01-08T13:00:00Z'))), ['zai', 'openai']);
  // A local account of a known provider stays: it is the one to attach.
  assert.equal(P.shownAccounts([compte('anthropic', q(40, null)), compte('anthropic'), compte('xai')], now).length, 2);
});

// -- sessions per repository ------------------------------------------------------------

cas('sessions par dépôt : le plus fourni d’abord, puis par nom ; sans dépôt en dernier', () => {
  const s = (repo) => ({ repo });
  const r = P.sessionsByRepo([s('web-portal'), s('ops-control'), s(null), s('ops-control'),
    s('forge-demo'), s('acme-incubator'), s('web-portal'), s('ops-control'), s('-')]);
  assert.deepEqual(r, [
    { depot: 'ops-control', n: 3 }, { depot: 'web-portal', n: 2 },
    { depot: 'acme-incubator', n: 1 }, { depot: 'forge-demo', n: 1 }, { depot: null, n: 2 }]);
});

// -- the link to Sessions ----------------------------------------------------------------

cas('résumé des sessions : à l’écoute, occupées, injoignables', () => {
  const etats = ['ecoute', 'ecoute', 'injoignable', 'occupee', 'ecoute', 'injoignable'];
  assert.equal(P.machineSessionsSummary(etats), '6 sessions : 3 à l’écoute, 1 en plein tour, 2 ne reçoivent pas');
  assert.equal(P.machineSessionsSummary(['ecoute']), '1 session : 1 à l’écoute');
  assert.equal(P.machineSessionsSummary([]), 'aucune session ouverte');
});

// -- what sessions can do ----------------------------------------------------------------

const caps = (oui, non) => Object.fromEntries([
  ...oui.map((id) => [id, { state: 'yes' }]), ...non.map((id) => [id, { state: 'no', reason: 'r' }])]);

cas('capacités : une ligne par outil ; « pareil » quand toutes ses sessions disent la même chose', () => {
  const s = (outil, c, etat = 'ecoute') => ({ outil, capacites: c, etat });
  const r = P.capabilitiesByTool([
    s('claude-code', caps(['a', 'b'], ['c'])),
    s('claude-code', caps(['b', 'a'], ['c'])),
    s('claude-code', caps(['a'], ['b', 'c']), 'injoignable'),   // unreachable: ignored
    s('zcode', caps(['a'], [])),
    s('zcode', caps(['a', 'b'], [])),
  ]);
  assert.deepEqual(r.map((x) => [x.outil, x.n, x.pareil, x.oui, x.non]), [
    ['claude-code', 2, true, 2, 1],
    ['zcode', 2, false, 1, 0],   // not alike: the counts of the first one
  ]);
});

cas('capacités : sans session joignable ni déclaration, rien', () => {
  assert.deepEqual(P.capabilitiesByTool([{ outil: 'x', capacites: {}, etat: 'ecoute' }]), []);
  assert.deepEqual(P.capabilitiesByTool([]), []);
});

// the line of a tool carries what can be expected from it — that of its first
// reachable session, nothing (null) when the server does not know.
cas('capacités : la phrase « ce qu’on peut attendre » de la première session', () => {
  const s = (outil, attente) => ({ outil, capacites: caps(['a'], []), etat: 'ecoute', attente });
  const r = P.capabilitiesByTool([
    s('claude-code', 'se réveille seul à chaque message'),
    s('claude-code', null),   // the first one keeps the floor
    s('application', 'lit quand on le lui demande, ne se réveille pas'),
  ]);
  assert.deepEqual(r.map((x) => [x.outil, x.attente]), [
    ['claude-code', 'se réveille seul à chaque message'],
    ['application', 'lit quand on le lui demande, ne se réveille pas'],
  ]);
});

// -- removal ------------------------------------------------------------------------------

cas('retrait : compteur de raison, 1 à 300 caractères', () => {
  assert.equal(P.reasonCounter(''), '0 / 300');
  assert.equal(P.withdrawalCause('').ok, false);
  assert.equal(P.withdrawalCause('   ').ok, false);
  assert.equal(P.withdrawalCause('a').ok, true);
  assert.equal(P.reasonCounter('a'), '1 / 300');
  assert.equal(P.reasonCounter('  ab  '), '2 / 300');
  assert.equal(P.withdrawalCause('x'.repeat(300)).ok, true);
  assert.equal(P.reasonCounter('x'.repeat(300)), '300 / 300');
  assert.equal(P.withdrawalCause('x'.repeat(301)).ok, false);
});

cas('retrait : un libellé humain par refus du serveur', () => {
  const ops = P.refusalLabel('operator_not_removable');
  const deja = P.refusalLabel('already_removed');
  const inconnu = P.refusalLabel('not_found');
  const champ = P.refusalLabel('invalid_field');
  const autre = P.refusalLabel('autre');
  for (const lib of [ops, deja, inconnu, champ, autre]) assert.equal(typeof lib, 'string');
  assert.match(ops, /pas une machine/);
  assert.match(deja, /déjà retirée/);
  assert.match(inconnu, /inconnue/);
  assert.match(champ, /1 et 300/);
  assert.equal(new Set([ops, deja, inconnu, champ, autre]).size, 5);
});

cas('retrait : résumé du succès, pluriel compris', () => {
  assert.equal(P.withdrawalSummary('nomade', 0), 'nomade retirée · aucune session terminée');
  assert.equal(P.withdrawalSummary('nomade', 1), 'nomade retirée · 1 session terminée');
  assert.equal(P.withdrawalSummary('nomade', 3), 'nomade retirée · 3 sessions terminées');
});

cas('retrait : la page retired=true ne garde que les machines retirées', () => {
  const r = P.removedMachines([
    { name: 'alien', retired_at: null },
    { name: 'ancien', retired_at: '2026-10-10T09:00:00' },
    null,
  ]);
  assert.deepEqual(r.map((m) => m.name), ['ancien']);
  assert.deepEqual(P.removedMachines(null), []);
});

console.log(`${n - echecs}/${n} cas`);
process.exit(echecs ? 1 : 0);
