// pure logic of the unified "Nouveau fil / Ajouter" modal — context inherited from
// the thread, project → deduced machine, grouping of effort variants, optional auto
// role, direct embedding of the draft without the tricky double click "Ajouter au
// fil", sorting of sessions/threads by repository, and summary of the plans per tool.
// Neither DOM nor network.

import assert from 'node:assert/strict';
import test from 'node:test';
import { fileURLToPath } from 'node:url';

const P = await import(fileURLToPath(new URL(
  '../../sentinel_agora/v2/static/js/machines-pure.js', import.meta.url)));

const OFFRES = [
  { machine: 'alien', tool: 'claude-code', repositories: ['alien-control', 'commun'] },
  { machine: 'alien', tool: 'cursor-agent', repositories: ['alien-control'] },
  { machine: 'sentinel', tool: 'claude-code', repositories: ['agora', 'sentinel-control', 'commun'] },
  { machine: 'sentinel', tool: 'gemini', repositories: ['agora', 'sentinel-control'] },
  { machine: 'sentinel', tool: 'zcode', repositories: ['agora', 'sentinel-control', 'commun'] },
];

test('contexteDuFil : hérite du dépôt et du poste de la session active du fil', () => {
  const ctx = P.threadContext([
    { agent_type: 'human', name: 'clara' },
    { agent_type: 'gemini', repo: 'agora', machine: 'sentinel', session_id: 3617, session_ended_at: null },
  ], OFFRES);
  assert.deepEqual(ctx, { depot: 'agora', machine: 'sentinel' });
});

test('contexteDuFil : privilégie les sessions vivantes face aux terminées', () => {
  const ctx = P.threadContext([
    { agent_type: 'claude-code', repo: 'alien-control', machine: 'alien', session_id: 10, session_ended_at: '2026-11-20T00:00:00Z' },
    { agent_type: 'claude-code', repo: 'alien-control', machine: 'alien', session_id: 11, session_ended_at: '2026-11-20T00:00:00Z' },
    { agent_type: 'zcode', repo: 'sentinel-control', machine: 'sentinel', session_id: 12, session_ended_at: null },
  ], OFFRES);
  assert.deepEqual(ctx, { depot: 'sentinel-control', machine: 'sentinel' });
});

test('machinePourDepot : déduit sentinel seul pour agora, et préfère le poste le mieux outillé sur un dépôt partagé', () => {
  assert.equal(P.machineForRepo(OFFRES, 'agora'), 'sentinel');
  assert.equal(P.machineForRepo(OFFRES, 'alien-control'), 'alien');
  // On `commun` (present on alien and sentinel), sentinel offers 2 tools vs 1 on alien:
  assert.equal(P.machineForRepo(OFFRES, 'commun'), 'sentinel');
  // But keeps the explicit choice of the user if allowed:
  assert.equal(P.machineForRepo(OFFRES, 'commun', 'alien'), 'alien');
});

test('depotsOrdonnes : place les projets récents/actifs en tête sans doublon', () => {
  const l = P.orderedRepos(OFFRES, ['agora', 'sentinel-control', 'agora', 'inconnu']);
  assert.deepEqual(l.map((d) => d.nom), ['agora', 'sentinel-control', 'alien-control', 'commun']);
  assert.equal(l[0].recent, true);
  assert.equal(l[2].recent, false);
});

test('regrouperModelesParBase : replie les suffixes d’effort Gemini en un modèle + pilules', () => {
  const cat = [
    { id: 'gemini-4-carbon-medium', label: 'Gemini 4 Carbon (Medium)', default: false },
    { id: 'gemini-4-carbon-high', label: 'Gemini 4 Carbon (High)', default: false },
    { id: 'gemini-4-carbon-low', label: 'Gemini 4 Carbon (Low)', default: false },
    { id: 'gemini-4-argon-high', label: 'Gemini 4 Argon (High)', default: true },
    { id: 'gemini-4-argon-low', label: 'Gemini 4 Argon (Low)', default: false },
    { id: 'gemini-pro-orchestrator', label: 'Orchestrator (Carbon)', default: false },
  ];
  const g = P.regroupModelsByBase(cat);
  assert.equal(g.length, 3);
  assert.equal(g[0].libelle, 'Gemini 4 Carbon');
  assert.deepEqual(g[0].efforts.map((e) => e.niveau), ['low', 'medium', 'high']);
  assert.equal(g[0].idDefaut, 'gemini-4-carbon-medium');
  assert.equal(g[1].defaut, true);
  assert.equal(g[1].idDefaut, 'gemini-4-argon-high');
  assert.deepEqual(g[2].efforts, []);
});

test('roleAutoLancement : garde le rôle saisi, sinon génère un nom clair et borné à 60 car.', () => {
  assert.equal(P.autoLaunchRole({ role: '  Relecteur UX  ', outilLibelle: 'Gemini', depot: 'agora' }), 'Relecteur UX');
  assert.equal(P.autoLaunchRole({ role: '', outilLibelle: 'Gemini', modeleLibelle: 'Gemini 4 Carbon (Medium)', depot: 'agora' }),
    'Gemini 4 Carbon · agora');
  const long = P.autoLaunchRole({ role: '', outilLibelle: 'Claude Code', depot: 'x'.repeat(80) });
  assert.ok(long.length <= 60);
});

test('inclureBrouillonAuto : embarque le brouillon complet sans double bouton, sans piéger les autres onglets', () => {
  const b = { machine: 'sentinel', outil: 'gemini', depot: 'agora', dossier: null, role: '', brief: '', touche: false };
  // Spawn tab, no chip: embedded directly!
  assert.equal(P.includeAutoDraft({ porte: 'lancer', lignesCount: 0, brouillon: b, offres: OFFRES }), true);
  // Sessions tab, draft untouched: does NOT add a parasite agent when inviting an existing session!
  assert.equal(P.includeAutoDraft({ porte: 'sessions', lignesCount: 1, brouillon: b, offres: OFFRES }), false);
  // Sessions tab, but the user had written a brief/role in the spawn tab: kept!
  assert.equal(P.includeAutoDraft({ porte: 'sessions', lignesCount: 1, brouillon: { ...b, role: 'Renfort' }, offres: OFFRES }), true);
});

test('separerSessionsParDepot et trierFilsParDepot : même dépôt en tête', () => {
  const sep = P.splitSessionsByRepo([
    { ref: 'a#1', depot: 'bestiaire' },
    { ref: 'b#2', depot: 'agora' },
  ], 'agora');
  assert.deepEqual(sep.duDepot.map((x) => x.ref), ['b#2']);
  assert.deepEqual(sep.autres.map((x) => x.ref), ['a#1']);

  const fils = P.sortThreadsByRepo([
    { id: 1, sujet: 'Bestiaire chap 2', participants: [{ repo: 'bestiaire' }] },
    { id: 2, sujet: 'Refonte UX', participants: [{ repo: 'agora' }] },
  ], 'agora');
  assert.equal(fils[0].fil.id, 2);
  assert.equal(fils[0].memeDepot, true);
  assert.equal(fils[1].memeDepot, false);
});

test('quotaOutil : lit la jauge du compte associé à l’outil', () => {
  const comptes = [
    { provider: 'anthropic', machines: [{ machine: 'sentinel', state: 'confirmed', tools: ['claude-code'] }],
      quotas: [{ window: 'week', utilization: 97, measured_at: '2026-11-21T23:00:00Z' }] },
    { provider: 'google', machines: [{ machine: 'sentinel', state: 'detected', tools: ['gemini'] }],
      quotas: [{ window: 'week', utilization: 14, measured_at: '2026-11-21T23:39:00Z' }] },
  ];
  assert.deepEqual(P.toolQuota(comptes, 'claude-code', 'sentinel'), { texte: 'sem. 97\u00a0%', niveau: 'haut' });
  assert.deepEqual(P.toolQuota(comptes, 'gemini', 'sentinel'), { texte: 'sem. 14\u00a0%', niveau: 'bas' });
  assert.equal(P.toolQuota(comptes, 'inconnu', 'sentinel'), null);
});

test('tri du plus léger au plus fort et résumé descriptif du modèle', () => {
  const cat = [
    { id: 'gemini-4-carbon-medium', label: 'Gemini 4 Carbon (Medium)', default: false, window: 1048576 },
    { id: 'gemini-4-carbon-high', label: 'Gemini 4 Carbon (High)', default: false, window: 1048576 },
    { id: 'gemini-4-neon-medium', label: 'Gemini 4 Neon (Medium)', default: true, window: 1048576 },
    { id: 'gemini-4-neon-high', label: 'Gemini 4 Neon (High)', default: false, window: 1048576 },
    { id: 'gemini-4-hydrogen-low', label: 'Gemini 4 Hydrogen (Low)', default: false, window: 1048576 },
    { id: 'gemini-4-hydrogen-medium', label: 'Gemini 4 Hydrogen (Medium)', default: false, window: 1048576 },
  ];
  const descs = {
    'gemini-4-hydrogen-medium': { rank: 10, cost: '€', benchmark: '≈ Haiku', media: '👁 📄', description: 'Rapide.' },
    'gemini-4-neon-medium': { rank: 20, cost: '€€', benchmark: '≈ Sonnet', media: '👁 📄', description: 'Milieu équilibré.' },
    'gemini-4-carbon-medium': { rank: 30, cost: '€€€', benchmark: '≈ Opus', media: '👁 📄', description: 'Sommet lourd.' },
  };
  const g = P.regroupModelsByBase(cat, 'gemini-4-neon-medium', descs);
  assert.deepEqual(g.map((x) => x.base), ['gemini-4-hydrogen', 'gemini-4-neon', 'gemini-4-carbon']);
  assert.equal(g[1].estAgora, true);
  assert.equal(g[1].idDefaut, 'gemini-4-neon-medium');

  const r = P.modelDescriptionSummary('', cat, 'gemini-4-neon-medium', descs);
  assert.deepEqual(r, { badges: ['€€', '≈ Sonnet', '1 M', '👁 📄'], description: 'Milieu équilibré.' });
});
