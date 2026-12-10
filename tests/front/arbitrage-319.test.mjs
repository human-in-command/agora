import test from 'node:test';
import assert from 'node:assert/strict';

import {
  MODEL_SELECTION_ROLES,
  modelSelectionRoleCards,
  modelBaseKey,
  shortDueDate,
  nextDelivery,
  resolveModelInCatalog,
  modelSelectionAccountSummary,
} from '../../web/js/model-selection-pure.js';
import { eventRendering } from '../../web/js/events-pure.js';

const NOW = Date.parse('2026-11-23T21:00:00Z');

test('vocabulaire des 5 rôles d’arbitrage', () => {
  assert.deepEqual(
    MODEL_SELECTION_ROLES.map((r) => [r.rang, r.libelle]),
    [[10, 'Petite main'], [20, 'Agent'], [30, 'Coordinateur'], [40, 'Expert'], [50, 'No one else can do it']],
  );
});

test('lissage clef de base ↔ identifiant de catalogue', () => {
  const cat = [
    { id: 'gemini-4-neon-low' },
    { id: 'gemini-4-neon-medium', default: true },
    { id: 'gemini-4-neon-high' },
    { id: 'gemini-4-carbon-low' },
    { id: 'gemini-4-carbon-medium' },
    { id: 'glm-5.3' },
    { id: 'account:zai-individual-coding-plan/GLM-5.4' },
  ];
  assert.equal(modelBaseKey('gemini-4-neon-medium'), 'gemini-4-neon');
  assert.equal(resolveModelInCatalog('gemini-4-neon', cat), 'gemini-4-neon-medium');
  assert.equal(resolveModelInCatalog('gemini-4-carbon', cat), 'gemini-4-carbon-medium');
  assert.equal(resolveModelInCatalog('gemini-4-neon-high', cat), 'gemini-4-neon-high');
  // if xhigh is not listed in a partial catalog, fall back to high before medium
  assert.equal(resolveModelInCatalog('gemini-4-neon-xhigh', cat), 'gemini-4-neon-high');
  assert.equal(
    resolveModelInCatalog('gemini-4-neon-xhigh', [...cat, { id: 'gemini-4-neon-xhigh' }]),
    'gemini-4-neon-xhigh',
  );
  assert.equal(resolveModelInCatalog('glm-5.3', cat), 'glm-5.3');
  assert.equal(resolveModelInCatalog('glm-5.4', cat), 'account:zai-individual-coding-plan/GLM-5.4');
  assert.equal(resolveModelInCatalog('inconnu', cat), '');
});

test('échéances courtes de remise à zéro', () => {
  assert.equal(shortDueDate('2026-11-23T21:45:00Z', NOW), '45\u00a0min');
  assert.equal(shortDueDate('2026-11-23T23:30:00Z', NOW), '2h30');
  assert.equal(shortDueDate('2026-11-25T21:00:00Z', NOW), '2\u00a0j');
  assert.equal(shortDueDate('2026-11-23T20:00:00Z', NOW), null);
  const rem = nextDelivery([
    { window: '5h', utilization: 10, resets_at: '2026-11-23T22:00:00Z' },
    { window: 'week', utilization: 87, resets_at: '2026-11-30T21:10:00Z' },
  ], NOW);
  assert.equal(rem.window, 'week');
  assert.equal(rem.dans, '7\u00a0j');
});

test('cartes de rôles, saturation rang 40 et repli', () => {
  const vue = {
    tool_accounts: [
      { provider: 'anthropic', label: 'Claude', pressure: 100, saturated: true, position: 'first', windows: [] },
      { provider: 'google', label: 'Google', pressure: 87, saturated: false, position: 'first', windows: [{ window: 'week', utilization: 87, resets_at: '2026-11-30T21:10:00Z' }] },
      { provider: 'zai', label: 'GLM', pressure: 29.6, saturated: false, position: 'first', windows: [] },
      { provider: 'cursor', label: 'Acme', pressure: 38.2, saturated: false, position: 'after', windows: [] },
    ],
    levels: {
      20: { role: 'agent', model: 'glm-5.3', tool_account: 'zai', pressure: 29.6, saturated: false, explanation: 'glm-5.3 (zai, pression 30)' },
      40: {
        role: 'expert', model: 'claude-fable-5-2', tool_account: 'anthropic', pressure: 100, saturated: true,
        explanation: 'claude-fable-5-2 (anthropic, pression 100 — saturé) ; repli coordinateur : gemini-4-carbon (google, pression 87)',
        fallback: { model: 'gemini-4-carbon', tool_account: 'google', rank: 30, role: 'coordinator', pressure: 87 },
      },
    },
  };
  const offres = [
    { machine: 'sentinel', tool: 'zcode', models: [{ id: 'glm-5.3' }] },
    { machine: 'sentinel', tool: 'gemini', models: [{ id: 'gemini-4-carbon-medium', default: true }] },
  ];
  const cartes = modelSelectionRoleCards(vue, offres, 'sentinel');
  const agent = cartes.find((c) => c.rang === 20);
  assert.equal(agent.outil, 'zcode');
  assert.equal(agent.modeleId, 'glm-5.3');
  assert.equal(agent.disponible, true);

  const expert = cartes.find((c) => c.rang === 40);
  assert.equal(expert.sature, true);
  assert.equal(expert.outil, 'gemini');
  assert.equal(expert.modeleId, 'gemini-4-carbon-medium');
  assert.equal(expert.disponible, true);

  const cps = modelSelectionAccountSummary(vue, NOW);
  assert.deepEqual(cps.map((c) => c.provider), ['zai', 'google', 'anthropic', 'cursor']);
  assert.equal(cps[1].remise.dans, '7\u00a0j');
});

test('trace d’arbitrage rendue dans la ligne de relais', () => {
  const g = eventRendering({
    kind: 'system',
    event: 'invited',
    event_data: {
      par: 'relais',
      ancienne: 'agora-zcode@sentinel',
      releve: 'agora-gemini@sentinel#miwiv',
      outil: 'gemini',
      modele: 'gemini-4-neon-medium',
      arbitrage: 'gemini-4-neon (google, pression 3) ; écarté glm-5.3 (zai, pression 30)',
    },
  });
  assert.match(g.texte, /outil gemini/);
  assert.match(g.texte, /modèle gemini-4-neon-medium/);
  assert.match(g.texte, /arbitrage : gemini-4-neon \(google, pression 3\)/);
});

test('modelSelectionRoleCards prefers explicit target.tool over provider fallback', () => {
  const view = {
    tool_accounts: [],
    levels: {
      30: {
        role: 'coordinator',
        model: 'claude-opus-5-5',
        tool_account: 'google',
        tool: 'gemini',
        pressure: 0,
        saturated: false,
      },
    },
  };
  const offers = [
    { machine: 'sentinel', tool: 'gemini', models: [{ id: 'claude-opus-5-5' }] },
  ];
  const cards = modelSelectionRoleCards(view, offers, 'sentinel');
  const coord = cards.find((c) => c.rang === 30);
  assert.equal(coord.outil, 'gemini');
  assert.equal(coord.modeleId, 'claude-opus-5-5');
  assert.equal(coord.disponible, true);
});

test('modelSelectionRoleCards carries the effort a model serves its level with', () => {
  const view = { levels: { 40: { model: 'claude-opus-5-5-high', effort: 'high', tool: 'claude-code' } } };
  const offers = [{ machine: 'host', tool: 'claude-code', models: [{ id: 'claude-opus-5-5' }] }];
  const card = modelSelectionRoleCards(view, offers, 'host').find((c) => c.rang === 40);
  assert.equal(card.modeleId, 'claude-opus-5-5');
  assert.equal(card.effort, 'high');
});
