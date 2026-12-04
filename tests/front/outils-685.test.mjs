// the "Lancer" door did not offer ZCode when opening. Before a repository was chosen,
// the "Outil" column only showed the tools of the first machine of the offers
// ("alien", sorted before "sentinel"), which does not have ZCode. Before the
// repository, it now shows the tools of all machines; choosing a tool, then a
// repository, keeps a machine that spawns it. Pure logic of machines-pure.js, neither
// DOM nor network.
//
// COMMAND (from the repository root):
//   node --test tests/front/outils-685.test.mjs

import assert from 'node:assert/strict';
import test from 'node:test';
import { fileURLToPath } from 'node:url';

const P = await import(fileURLToPath(new URL(
  '../../sentinel_agora/v2/static/js/machines-pure.js', import.meta.url)));

// The observed shape: alien first (the server sorts by machine), without ZCode.
const OFFRES = [
  { machine: 'alien', tool: 'claude-code', repositories: ['alien-control'] },
  { machine: 'alien', tool: 'cursor-agent', repositories: ['alien-control'] },
  { machine: 'sentinel', tool: 'claude-code', repositories: ['sentinel-control', 'commun'] },
  { machine: 'sentinel', tool: 'cursor-agent', repositories: ['sentinel-control', 'commun'] },
  { machine: 'sentinel', tool: 'zcode', repositories: ['sentinel-control', 'commun'] },
  { machine: 'alien', tool: 'claude-code', repositories: ['commun'] },
];
const INDISPOS = [
  { machine: 'alien', tool: 'cursor-ide', reason: 'ne se lance pas' },
  { machine: 'nomade', tool: 'claude-code', reason: 'poste éteint' },
  { machine: 'sentinel', tool: 'cursor-ide', reason: 'ne se lance pas' },
];
const outils = P.repoIndex(OFFRES).outils;

test('outilsProposes : sans dépôt, les outils de toutes les machines (ZCode compris)', () => {
  const r = P.offeredTools({ outils, indispos: INDISPOS, machine: 'alien', sansLieu: true });
  assert.deepEqual(r.lancables, ['claude-code', 'cursor-agent', 'zcode']);
  // A tool spawned elsewhere is not greyed for the breakdown of another machine; a tool
  // that spawns nowhere is, only once.
  assert.deepEqual(r.indispos.map((x) => x.tool), ['cursor-ide']);
});

test('outilsProposes : avec un dépôt, ceux de sa machine seulement (inchangé)', () => {
  const r = P.offeredTools({ outils, indispos: INDISPOS, machine: 'alien', sansLieu: false });
  assert.deepEqual(r.lancables, ['claude-code', 'cursor-agent']);
  assert.deepEqual(r.indispos.map((x) => x.tool), ['cursor-ide']);
  const s = P.offeredTools({ outils, indispos: INDISPOS, machine: 'sentinel', sansLieu: false });
  assert.deepEqual(s.lancables, ['claude-code', 'cursor-agent', 'zcode']);
});

test('outilsProposes : sans offre, rien ne casse', () => {
  const r = P.offeredTools({ outils: new Map(), indispos: [], machine: '', sansLieu: true });
  assert.deepEqual(r, { lancables: [], indispos: [] });
});

test('machinePourOutil : la machine actuelle si elle lance l’outil', () => {
  assert.equal(P.machineForTool(['alien', 'sentinel'], outils, 'claude-code', 'alien'), 'alien');
});

test('machinePourOutil : sinon la première qui le lance (ZCode → sentinel)', () => {
  assert.equal(P.machineForTool(['alien', 'sentinel'], outils, 'zcode', 'alien'), 'sentinel');
});

test('machinePourOutil : aucune ne le lance — l’actuelle si permise, sinon la première', () => {
  assert.equal(P.machineForTool(['alien'], outils, 'zcode', 'alien'), 'alien');
  assert.equal(P.machineForTool(['alien'], outils, 'zcode', 'sentinel'), 'alien');
  assert.equal(P.machineForTool([], outils, 'zcode', 'alien'), 'alien');
});
