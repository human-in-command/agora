// the order of the offered tools (that of the server) and the default choice, which
// is never a deprecated tool. Pure logic of machines-pure.js — neither DOM nor
// network.
//
// COMMAND (from the repository root):
//   node tests/front/lancement-579.test.mjs

import assert from 'node:assert/strict';
import test from 'node:test';
import { fileURLToPath } from 'node:url';

const P = await import(fileURLToPath(new URL(
  '../../sentinel_agora/v2/static/js/machines-pure.js', import.meta.url)));

const refs = [
  { machine: 'sentinel', tool: 'claude-code', deprecated: false, niveau: 6 },
  { machine: 'sentinel', tool: 'cursor-agent', deprecated: false, niveau: 6 },
  { machine: 'sentinel', tool: 'zcode', deprecated: false, niveau: 4 },
  { machine: 'sentinel', tool: 'cursor-ide', deprecated: true, niveau: 0 },
];

test('l’ordre du serveur est gardé, même si un déprécié est rencontré d’abord', () => {
  const vus = ['cursor-ide', 'zcode', 'cursor-agent', 'claude-code', 'codex'];
  assert.deepEqual(P.toolOrder(vus, refs),
    ['claude-code', 'cursor-agent', 'zcode', 'cursor-ide', 'codex']);
});

test('une autre machine ne mélange pas son ordre', () => {
  const r = [...refs, { machine: 'nomade', tool: 'cursor-agent', deprecated: false, niveau: 6 },
    { machine: 'nomade', tool: 'cursor-ide', deprecated: true, niveau: 0 }];
  assert.deepEqual(P.toolOrder(['cursor-ide', 'cursor-agent'], r.filter((o) => o.machine === 'nomade')),
    ['cursor-agent', 'cursor-ide']);
});

test('choix par défaut : le premier qui n’est pas déprécié', () => {
  const outils = ['claude-code', 'cursor-agent', 'cursor-ide'];
  assert.equal(P.defaultToolChoice(outils, { deprecies: ['cursor-ide'] }), 'claude-code');
});

test('choix par défaut : un déprécié en tête est sauté', () => {
  assert.equal(P.defaultToolChoice(
    ['cursor-ide', 'cursor-agent'], { deprecies: new Set(['cursor-ide']) }), 'cursor-agent');
});

test('choix par défaut : un déprécié déjà choisi est conservé', () => {
  assert.equal(P.defaultToolChoice(
    ['claude-code', 'cursor-ide'], { deprecies: ['cursor-ide'], garder: 'cursor-ide' }), 'cursor-ide');
});

test('choix par défaut : un déprécié seul reste le choix', () => {
  assert.equal(P.defaultToolChoice(['cursor-ide'], { deprecies: ['cursor-ide'] }), 'cursor-ide');
});

test('choix par défaut : un outil interdit ne gagne pas, même le seul non déprécié', () => {
  assert.equal(P.defaultToolChoice(
    ['cursor-agent', 'cursor-ide'],
    { deprecies: ['cursor-ide'], interdits: ['cursor-agent'] }), 'cursor-ide');
});

test('libellé : la marque seulement quand le serveur dit déprécié', () => {
  assert.equal(P.toolLabel('cursor-ide', true), 'cursor-ide — déprécié');
  assert.equal(P.toolLabel('cursor-agent', false), 'cursor-agent');
  assert.equal(P.deprecatedMark(), 'déprécié');
});

test('poste : un outil seulement inventorié reprend sa place, le déprécié reste après', () => {
  const installations = [{ tool: 'cursor-agent' }, { tool: 'cursor-ide' }];
  const inventaire = [{ tool: 'cursor-agent' }, { tool: 'zcode' }, { tool: 'cursor-ide' }];
  const sessions = [{ tool: 'codex' }, { tool: 'cursor-ide' }];
  assert.deepEqual(P.toolsInOrder(installations, inventaire, sessions),
    ['cursor-agent', 'zcode', 'cursor-ide', 'codex']);
});
