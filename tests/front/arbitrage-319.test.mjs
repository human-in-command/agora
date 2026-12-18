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
  modelSelectionScopeLabel,
} from '../../web/js/model-selection-pure.js';
import { currentAppLanguage, setAppLanguage } from '../../web/js/i18n-pure.js';
import { eventRendering } from '../../web/js/events-pure.js';

const NOW = Date.parse('2026-11-23T21:00:00Z');

test('vocabulaire des 5 rôles d’arbitrage', () => {
  assert.deepEqual(
    MODEL_SELECTION_ROLES.map((r) => [r.rang, r.libelle]),
    [[10, 'Basique'], [20, 'Standard'], [30, 'Avancé'], [40, 'Expert'], [50, 'Ultime']],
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
      { provider: 'anthropic', label: 'Claude', filling: 100, saturated: true, windows: [] },
      { provider: 'google', label: 'Google', filling: 87, saturated: false, windows: [{ window: 'week', utilization: 87, resets_at: '2026-11-30T21:10:00Z' }] },
      { provider: 'zai', label: 'GLM', filling: 29.6, saturated: false, windows: [] },
      { provider: 'cursor', label: 'Acme', filling: null, saturated: false, manual_only: true, windows: [] },
    ],
    levels: {
      20: { role: 'agent', model: 'glm-5.3', tool_account: 'zai', filling: 29.6, saturated: false, explanation: 'glm-5.3 (zai, pression 30)' },
      40: {
        role: 'expert', model: 'claude-fable-5-2', tool_account: 'anthropic', filling: 100, saturated: true,
        explanation: 'claude-fable-5-2 (anthropic, pression 100 — saturé) ; repli coordinateur : gemini-4-carbon (google, pression 87)',
        fallback: { model: 'gemini-4-carbon', tool_account: 'google', rank: 30, role: 'coordinator', filling: 87 },
      },
    },
  };
  const offres = [
    { machine: 'host', tool: 'zcode', models: [{ id: 'glm-5.3' }] },
    { machine: 'host', tool: 'gemini', models: [{ id: 'gemini-4-carbon-medium', default: true }] },
  ];
  const cartes = modelSelectionRoleCards(vue, offres, 'host');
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
      ancienne: 'agora-zcode@host',
      releve: 'agora-gemini@host#miwiv',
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
        filling: 0,
        saturated: false,
      },
    },
  };
  const offers = [
    { machine: 'host', tool: 'gemini', models: [{ id: 'claude-opus-5-5' }] },
  ];
  const cards = modelSelectionRoleCards(view, offers, 'host');
  const coord = cards.find((c) => c.rang === 30);
  assert.equal(coord.outil, 'gemini');
  assert.equal(coord.modeleId, 'claude-opus-5-5');
  assert.equal(coord.disponible, true);
});

test('une carte sans offre sur ce poste ne nomme aucun modèle étranger (#1039)', () => {
  const view = {
    levels: {
      40: { role: 'expert', model: 'claude-fable-5-2', tool_account: 'anthropic', tool: 'claude-code', filling: 12, saturated: false, explanation: 'claude-fable-5-2 (anthropic)' },
      20: { role: 'agent', model: 'opencode-big', tool_account: 'opencode', tool: 'opencode', filling: 3, saturated: false, explanation: 'opencode-big (opencode)' },
    },
  };
  const offers = [{ machine: 'host', tool: 'opencode', models: [{ id: 'opencode-big' }] }];
  const cards = modelSelectionRoleCards(view, offers, 'host');
  const expert = cards.find((c) => c.rang === 40);
  assert.equal(expert.disponible, false);
  assert.equal(expert.cible.model, '');
  assert.equal(expert.explication, '');
  const agent = cards.find((c) => c.rang === 20);
  assert.equal(agent.disponible, true);
  assert.equal(agent.cible.model, 'opencode-big');
  assert.match(agent.explication, /opencode-big/);
});

test('modelSelectionRoleCards carries the effort a model serves its level with', () => {
  const view = { levels: { 40: { model: 'claude-opus-5-5-high', effort: 'high', tool: 'claude-code' } } };
  const offers = [{ machine: 'host', tool: 'claude-code', models: [{ id: 'claude-opus-5-5' }] }];
  const card = modelSelectionRoleCards(view, offers, 'host').find((c) => c.rang === 40);
  assert.equal(card.slug, 'expert');
  assert.equal(card.modeleId, 'claude-opus-5-5');
  assert.equal(card.effort, 'high');
});

test('modelSelectionAccountSummary shows per-scope detail when partially saturated and only flags sature when all scopes are saturated', () => {
  const prevLang = currentAppLanguage();
  try {
    const view = {
      tool_accounts: [
        {
          provider: 'google',
          label: 'Google',
          filling: 100,
          saturated: true,
          scopes: {
            gemini: { filling: 6, saturated: false },
            'claude-gpt': { filling: 100, saturated: true },
          },
          windows: [],
        },
        {
          provider: 'anthropic',
          label: 'Claude',
          filling: 100,
          saturated: true,
          scopes: {
            '': { filling: 100, saturated: true },
            fable: { filling: 100, saturated: true },
          },
          windows: [],
        },
        {
          provider: 'zai',
          label: 'GLM',
          filling: 30,
          saturated: false,
          scopes: {
            'scope-a': { filling: 30, saturated: false },
            'scope-b': { filling: 10, saturated: false },
          },
          windows: [],
        },
        {
          provider: 'custom',
          label: 'Account',
          filling: 100,
          saturated: true,
          scopes: {
            'scope-b': { filling: 6, saturated: false },
            'scope-a': { filling: 100, saturated: true },
          },
          windows: [],
        },
      ],
    };

    setAppLanguage('fr');
    const fr = modelSelectionAccountSummary(view, NOW);
    const googleFr = fr.find((a) => a.provider === 'google');
    assert.equal(googleFr.sature, false);
    assert.equal(googleFr.partiellement_sature, true);
    assert.equal(googleFr.detail_scopes, 'Cl·GPT saturé, Gemini 6\u00a0%');

    const anthropicFr = fr.find((a) => a.provider === 'anthropic');
    assert.equal(anthropicFr.sature, true);
    assert.equal(anthropicFr.partiellement_sature, false);
    assert.equal(anthropicFr.detail_scopes, '');

    const zaiFr = fr.find((a) => a.provider === 'zai');
    assert.equal(zaiFr.sature, false);
    assert.equal(zaiFr.partiellement_sature, false);
    assert.equal(zaiFr.detail_scopes, '');

    setAppLanguage('en');
    const en = modelSelectionAccountSummary(view, NOW);
    const googleEn = en.find((a) => a.provider === 'google');
    assert.equal(googleEn.sature, false);
    assert.equal(googleEn.partiellement_sature, true);
    assert.equal(googleEn.detail_scopes, 'Cl·GPT saturated, Gemini 6\u00a0%');

    const customEn = en.find((a) => a.provider === 'custom');
    assert.equal(customEn.sature, false);
    assert.equal(customEn.partiellement_sature, true);
    assert.equal(customEn.detail_scopes, 'scope-a saturated, scope-b 6\u00a0%');
    assert.equal(modelSelectionScopeLabel('claude-gpt'), 'Cl·GPT');
    assert.equal(modelSelectionScopeLabel('gemini'), 'Gemini');
    assert.equal(modelSelectionScopeLabel(''), 'All');
  } finally {
    setAppLanguage(prevLang);
  }
});
