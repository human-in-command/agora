// the two-door "Participants" window — the pure logic of machines-pure.js (grouping
// of cards, filter, door count, index of spawnable repositories, sentence and
// footer). Neither DOM nor network.
//
// COMMAND (from the repository root):
//   node tests/front/fenetre-673.test.mjs

import assert from 'node:assert/strict';
import test from 'node:test';
import { fileURLToPath } from 'node:url';

const P = await import(fileURLToPath(new URL(
  '../../web/js/machines-pure.js', import.meta.url)));

// -- nomAgent -------------------------------------------------------------------------------

test('nomAgent : l’outil se retire du nom, l’adresse reste au survol', () => {
  assert.equal(P.agentName({ name: 'ops-control-zcode', agent_type: 'zcode' }), 'ops-control');
  assert.equal(P.agentName({ name: 'acme-cloud', agent_type: 'claude-code' }), 'acme-cloud');
  assert.equal(P.agentName({ name: '', handle: 'x@sentinel', agent_type: '' }), 'x@sentinel');
});

// -- cartesInviter / filtrerCartes -------------------------------------------------------

const CARTES = [
  { ref: 'a#1', titre: 'T-513 présentations', sous: 'web-portal · Claude Code',
    depot: 'web-portal', outil: 'Claude Code', machine: 'sentinel', session_id: 1 },
  { ref: 'b#2', titre: 'Conducteur du cycle', sous: 'web-portal · Claude Code',
    depot: 'web-portal', outil: 'Claude Code', machine: 'sentinel', session_id: 2 },
  { ref: 'c', titre: 'Assistant personnel', sous: 'ops-control · ZCode',
    depot: 'ops-control', outil: 'ZCode', machine: 'sentinel', session_id: null },
  { ref: 'd#3', titre: 'Expert UX', sous: 'ops-control · Claude Code',
    depot: 'ops-control', outil: 'Claude Code', machine: 'sentinel', session_id: 3 },
  { ref: 'clara@sentinel', titre: 'Clara', sous: 'humain', depot: null, outil: null,
    machine: 'sentinel', humain: true, session_id: null },
  { ref: 'e', titre: 'Vagabond', sous: '—', depot: null, outil: 'Cursor',
    machine: 'nomade', session_id: null },
];

test('cartesInviter : trois groupes — vivantes, sans session, humains', () => {
  const g = P.inviteCards(CARTES);
  assert.deepEqual(g.vivantes.map((x) => x.ref), ['d#3', 'b#2', 'a#1']); // by repository, then title
  assert.deepEqual(g.sans.map((x) => x.ref), ['c', 'e']);   // without repository last
  assert.deepEqual(g.humains.map((x) => x.ref), ['clara@sentinel']);
});

test('cartesInviter : dans un groupe, par dépôt puis par titre', () => {
  const g = P.inviteCards([
    { ref: 'x', titre: 'Zébulon', depot: 'zeta', outil: 'ZCode', machine: 'm' },
    { ref: 'y', titre: 'Alpha', depot: 'alpha', outil: 'ZCode', machine: 'm' },
    { ref: 'z', titre: 'Aa', depot: 'alpha', outil: 'ZCode', machine: 'm' },
  ]);
  assert.deepEqual(g.sans.map((c) => c.ref), ['z', 'y', 'x']);
});

test('filtrerCartes : rôle, dépôt, outil, machine — sans accents ni casse', () => {
  const g = P.inviteCards(CARTES);
  assert.deepEqual(P.filterCards(g, 'présentations').vivantes.map((x) => x.ref), ['a#1']);
  assert.deepEqual(P.filterCards(g, 'WEB-PORTAL').vivantes.map((x) => x.ref), ['b#2', 'a#1']);
  assert.deepEqual(P.filterCards(g, 'zcode').sans.map((x) => x.ref), ['c']);
  assert.deepEqual(P.filterCards(g, 'nomade').sans.map((x) => x.ref), ['e']);
  assert.equal(P.filterCards(g, '').sans.length, 2);
  const ready = { pretes: [{ ref: 'ready', titre: 'Ready' }] };
  assert.deepEqual(P.filterCards(ready, 'read').pretes.map((x) => x.ref), ['ready']);
  assert.deepEqual(P.filterCards(g, 'clara').humains.map((x) => x.ref), ['clara@sentinel']);
  assert.equal(P.filterCards(g, 'rien du tout').vivantes.length, 0);
});

// -- indexDepots -------------------------------------------------------------------------

const OFFRES = [
  { machine: 'sentinel', tool: 'claude-code',
    repository_details: [
      { name: 'web-portal', path: '/home/alice/web-portal', source: 'session', to_approve: false },
      { name: 'ops-control', path: '/home/alice/ops-control', source: 'session', to_approve: true },
    ] },
  { machine: 'sentinel', tool: 'zcode', repositories: ['web-portal'] },
  { machine: 'nomade', tool: 'claude-code',
    repository_details: [
      { name: 'web-portal', path: '/x/web-portal', source: 'racine', to_approve: false },
      { name: 'parti', path: '/gone', source: 'racine', to_approve: false, missing: true },
    ] },
];

test('indexDepots : une entrée par dépôt, ses machines, tri par nom', () => {
  const idx = P.repoIndex(OFFRES);
  assert.deepEqual(idx.depots.map((d) => d.nom), ['ops-control', 'parti', 'web-portal']);
  const sm = idx.depots.find((d) => d.nom === 'web-portal');
  assert.deepEqual(sm.machines, ['sentinel', 'nomade']);
  assert.equal(sm.chemin, '/home/alice/web-portal');
  assert.equal(sm.manquant, false);
  assert.equal(sm.a_approuver, false);
});

test('indexDepots : manquant seulement si tout le listing l’est ; à approuver si un seul l’est', () => {
  const idx = P.repoIndex([...OFFRES,
    { machine: 'nomade', tool: 'zcode', repository_details: [{ name: 'parti', missing: false }] }]);
  const parti = idx.depots.find((d) => d.nom === 'parti');
  assert.equal(parti.manquant, false);          // one live listing is enough
  const sc = idx.depots.find((d) => d.nom === 'ops-control');
  assert.equal(sc.a_approuver, true);
});

test('indexDepots : les outils par machine, dans l’ordre du serveur', () => {
  const idx = P.repoIndex(OFFRES);
  assert.deepEqual(idx.outils.get('sentinel'), ['claude-code', 'zcode']);
  assert.deepEqual(idx.outils.get('nomade'), ['claude-code']);
  assert.equal(idx.outils.size, 2);
});

// -- phraseLancement --------------------------------------------------------------------

test('phraseLancement : « Une session Claude Code sur sentinel, dans… »', () => {
  assert.equal(P.launchSentence({ outil: 'Claude Code', machine: 'sentinel',
    depot: 'web-portal', role: 'Relecteur du lot' }),
    'Une session Claude Code sur sentinel, dans web-portal, entrera dans le fil comme « Relecteur du lot ».');
});

test('phraseLancement : un dossier choisi, un autre fil, un rôle attendu', () => {
  assert.equal(P.launchSentence({ outil: 'ZCode', machine: 'nomade',
    dossier: '/tmp/essaix', role: 'Essayeur', dansFil: 'ce fil' }),
    'Une session ZCode sur nomade, dans le dossier /tmp/essaix, entrera dans ce fil comme « Essayeur ».');
  assert.equal(P.launchSentence({ outil: 'Cursor', machine: 'sentinel',
    depot: 'forge-demo', role: '  ' }),
    'Une session Cursor sur sentinel, dans forge-demo, entrera dans le fil comme « … ».');
});

test('phraseLancement : sans dépôt ni dossier, rien à dire', () => {
  assert.equal(P.launchSentence({ outil: 'ZCode', machine: 'sentinel', role: 'Rien' }), null);
});

// -- textePied --------------------------------------------------------------------------

test('textePied : à la création sans lancement, « réveillé à la création »', () => {
  assert.equal(P.footerText({ participants: 1, lancees: 0, creation: true }),
    '1 participant · réveillé à la création');
  assert.equal(P.footerText({ participants: 2, lancees: 0, creation: true }),
    '2 participants · réveillés à la création');
});

test('textePied : avec lancements, création ou ajout pareil', () => {
  assert.equal(P.footerText({ participants: 2, lancees: 1, creation: true }),
    '2 participants · 1 session sera lancée');
  assert.equal(P.footerText({ participants: 3, lancees: 2, creation: false }),
    '3 participants · 2 sessions seront lancées');
});

test('textePied : à l’ajout sans lancement, pas de « réveillé » ; vide, sobre', () => {
  assert.equal(P.footerText({ participants: 2, lancees: 0, creation: false }), '2 participants');
  assert.equal(P.footerText({ participants: 0, lancees: 0, creation: true }),
    'aucun participant pour l’instant');
});

// -- repliSansSession (acceptance testing) --------------------------------------------------

test('repliSansSession : replié par défaut, ouvert reste ouvert', () => {
  assert.equal(P.noSessionFold(false, ''), true);
  assert.equal(P.noSessionFold(true, ''), false);
});

test('repliSansSession : le filtre, s’il a du texte, déplie et y cherche', () => {
  assert.equal(P.noSessionFold(false, 'alien'), false);
  assert.equal(P.noSessionFold(false, '  alien-control  '), false);
  assert.equal(P.noSessionFold(true, 'alien'), false);
});

test('an agent lent to the team is in its own group, neither a person nor an idle agent', () => {
  const g = P.inviteCards([{ ref: 'dispo:4', titre: 'Atlas', prete: true, humain: false, session_id: null },
    { ref: 'clara', titre: 'Clara', humain: true, session_id: null }]);
  assert.deepEqual(g.pretes.map((x) => x.ref), ['dispo:4']);
  assert.deepEqual(g.humains.map((x) => x.ref), ['clara']);
  assert.equal(g.sans.length, 0);
});
