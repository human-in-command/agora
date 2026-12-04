// the "Lancer" door starts with the MACHINE (only connected ones, that is those with
// an offer: the server only serves live machines), then the repositories OF THAT
// machine, then the tool. No more choice of mode (plan / ask) in the interface:
// Cursor goes without `mode`. Pure logic of machines-pure.js, neither DOM nor network.
//
// COMMAND (from the repository root):
//   node --test tests/front/machine-d-abord-694.test.mjs

import assert from 'node:assert/strict';
import test from 'node:test';
import { fileURLToPath } from 'node:url';

const P = await import(fileURLToPath(new URL(
  '../../sentinel_agora/v2/static/js/machines-pure.js', import.meta.url)));

const OFFRES = [
  { machine: 'alien', tool: 'claude-code', repositories: ['alien-control', 'commun'] },
  { machine: 'alien', tool: 'cursor-agent', repositories: ['alien-control'], modes: ['plan', 'ask'],
    models: [{ id: 'm1' }] },
  { machine: 'sentinel', tool: 'claude-code', repositories: ['sentinel-control', 'commun'] },
  { machine: 'sentinel', tool: 'zcode', repositories: ['sentinel-control'] },
];

test('les machines connectées : une par machine ayant une offre, dans l’ordre du serveur', () => {
  assert.deepEqual(P.connectedMachines(OFFRES), ['alien', 'sentinel']);
  assert.deepEqual(P.connectedMachines([]), []);
  assert.deepEqual(P.connectedMachines(null), []);
  assert.deepEqual(P.connectedMachines([{ machine: '', tool: 'x' }, null]), []);
});

test('les dépôts d’une machine : ceux de cette machine seulement, jamais mélangés', () => {
  const alien = P.machineRepos(OFFRES, 'alien');
  assert.deepEqual(alien.map((d) => d.nom), ['alien-control', 'commun']);
  assert.ok(alien.every((d) => d.machines.length === 1 && d.machines[0] === 'alien'));
  const sentinel = P.machineRepos(OFFRES, 'sentinel');
  assert.deepEqual(sentinel.map((d) => d.nom), ['commun', 'sentinel-control']);
  assert.deepEqual(P.machineRepos(OFFRES, 'nomade'), []);
  assert.deepEqual(P.machineRepos(OFFRES, ''), []);
});

test('la machine préchoisie : la courante si elle est connectée, sinon la première', () => {
  assert.equal(P.initialMachine(['alien', 'sentinel'], 'sentinel'), 'sentinel');
  assert.equal(P.initialMachine(['alien', 'sentinel'], 'nomade'), 'alien');
  assert.equal(P.initialMachine(['alien', 'sentinel'], ''), 'alien');
  assert.equal(P.initialMachine(['sentinel'], ''), 'sentinel');
  assert.equal(P.initialMachine([], 'alien'), '');
});

test('plus de mode à l’interface : le corps du lancement n’en porte jamais', () => {
  // even from an offer of an old machine that still declares modes.
  const o = OFFRES[1];
  assert.deepEqual(P.launchFields('', o.models, null), {});
  assert.deepEqual(P.launchFields('m1', o.models, null), { model: 'm1' });
  assert.equal('mode' in P.launchFields('m1', o.models, null), false);
});
