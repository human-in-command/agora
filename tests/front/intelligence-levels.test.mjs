// Unit tests for the pure cognitive 5-tier scale of model-selection-pure.js: the canonical
// tiers (Fast / Standard / Advanced / Expert / Max, ranks 10–50), the resolution of both
// level vocabularies (current backend role keys and clean pre-1.0 keys), the tier of a
// session with its exact model + effort hover tooltip, and the reason a (tool, model)
// candidate wins or is skipped for a tier. The wiring of the participant badge and of the
// plans "Intelligence levels" summary is checked at source level, like i18n.test.mjs does.
//
// COMMAND (from the repository root): node --test tests/front/intelligence-levels.test.mjs

import assert from 'node:assert/strict';
import { test } from 'node:test';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

import { COGNITIVE_TIERS, cognitiveTierRank, cognitiveTierOfRank, cognitiveTierForSession,
         formatLevelCandidateReason } from '../../web/js/model-selection-pure.js';
import { DICT, setAppLanguage, translate } from '../../web/js/i18n-pure.js';

const STATIC = fileURLToPath(new URL('../../web/', import.meta.url));

// A model-selection view as served by GET /api/v3/ui/model-selection.
const SELECTION = {
  tool_accounts: [
    { provider: 'anthropic', label: 'Claude', pressure: 100, saturated: true, backup: false,
      manual_only: false, windows: [{ window: 'week', utilization: 100, resets_at: '2099-01-08T21:00:00Z' }] },
    { provider: 'google', label: 'Google', pressure: 29.6, saturated: false, backup: false,
      manual_only: false, windows: [] },
    { provider: 'zai', label: 'GLM', pressure: 30, saturated: false, backup: false, manual_only: false },
    { provider: 'cursor', label: 'Acme', pressure: 38.2, saturated: false, backup: true, manual_only: false },
  ],
  levels: {
    10: { rank: 10, role: 'small-hands', model: 'gemini-4-hydrogen-low', tool: 'gemini', tool_account: 'google', pressure: 12, saturated: false },
    20: { rank: 20, role: 'agent', model: 'glm-5.3', tool: 'zcode', tool_account: 'zai', pressure: 30, saturated: false },
    40: { rank: 40, role: 'expert', model: 'claude-fable-5-2', tool: 'claude-code', tool_account: 'anthropic', pressure: 100, saturated: true,
      fallback: { model: 'gemini-4-carbon', tool: 'gemini', tool_account: 'google', provider: 'google', rank: 40, role: 'expert', pressure: 29.6 } },
  },
};

test('the 5 cognitive tiers, their ranks and keys', () => {
  assert.deepEqual(COGNITIVE_TIERS.map((t) => t.rank), [10, 20, 30, 40, 50]);
  assert.deepEqual(COGNITIVE_TIERS.map((t) => t.key), ['fast', 'standard', 'advanced', 'expert', 'max']);
  assert.equal(COGNITIVE_TIERS.find((t) => t.defaut).rank, 20);
  assert.equal(cognitiveTierOfRank(30).key, 'advanced');
  assert.equal(cognitiveTierOfRank(55), null);
});

test('tier labels and descriptions read in FR then EN', () => {
  try {
    setAppLanguage('fr');
    assert.deepEqual(COGNITIVE_TIERS.map((t) => t.label), ['Rapide', 'Standard', 'Avancé', 'Expert', 'Ultime']);
    assert.equal(COGNITIVE_TIERS[0].help, 'veille, triage, vérifications simples');
    assert.equal(COGNITIVE_TIERS[4].help, 'hors-catégorie');

    setAppLanguage('en');
    assert.deepEqual(COGNITIVE_TIERS.map((t) => t.label), ['Fast', 'Standard', 'Advanced', 'Expert', 'Max']);
    assert.equal(COGNITIVE_TIERS[0].help, 'monitoring, triage, simple checks');
    assert.equal(COGNITIVE_TIERS[2].help, 'steering, design, UX/UI, demanding creation, complex problems');
    assert.equal(COGNITIVE_TIERS[4].help, 'out-of-category');
  } finally {
    setAppLanguage('fr');
  }
});

test('both level vocabularies and numeric ranks resolve to a cognitive rank', () => {
  // current backend role keys
  assert.equal(cognitiveTierRank('small-hands'), 10);
  assert.equal(cognitiveTierRank('agent'), 20);
  assert.equal(cognitiveTierRank('coordinator'), 30);
  assert.equal(cognitiveTierRank('expert'), 40);
  assert.equal(cognitiveTierRank('no-one-else'), 50);
  // clean pre-1.0 keys
  assert.deepEqual(['fast', 'standard', 'advanced', 'expert', 'max'].map(cognitiveTierRank),
    [10, 20, 30, 40, 50]);
  // case, separators, numeric ranks, level objects
  assert.equal(cognitiveTierRank('Fast'), 10);
  assert.equal(cognitiveTierRank('small_hands'), 10);
  assert.equal(cognitiveTierRank('small hands'), 10);
  assert.equal(cognitiveTierRank(30), 30);
  assert.equal(cognitiveTierRank('40'), 40);
  assert.equal(cognitiveTierRank({ rank: 20 }), 20);
  assert.equal(cognitiveTierRank({ role: 'advanced' }), 30);
  // unknown or malformed: null, never a guess
  assert.equal(cognitiveTierRank('inconnu'), null);
  assert.equal(cognitiveTierRank('15'), null);
  assert.equal(cognitiveTierRank(''), null);
  assert.equal(cognitiveTierRank(null), null);
});

test('a session explicit level wins, with the exact model + effort on hover', () => {
  // level object (rank), tooltip = exact model · effort
  const byLevel = cognitiveTierForSession(
    { level: { rank: 30 }, model: 'gemini-4-neon-high', effort: { level: 'high', source: 'metric' } }, null);
  assert.equal(byLevel.rank, 30);
  assert.equal(byLevel.label, 'Avancé');
  assert.equal(byLevel.tooltip, 'gemini-4-neon-high · high');

  // clean key of the upcoming vocabulary, effort as a plain string
  const byKey = cognitiveTierForSession({ level: 'fast', model: 'gemini-4-hydrogen-low', effort: 'low' }, null);
  assert.equal(byKey.rank, 10);
  assert.equal(byKey.tooltip, 'gemini-4-hydrogen-low · low');

  // current backend key, no effort: the model alone; no model: no tooltip, the rank stays
  assert.equal(cognitiveTierForSession({ level: 'no-one-else', model: 'claude-fable-5-2' }, null).tooltip, 'claude-fable-5-2');
  const withoutModel = cognitiveTierForSession({ level: 'expert' }, null);
  assert.equal(withoutModel.rank, 40);
  assert.equal(withoutModel.tooltip, null);
});

test('without a level, the model resolves the tier from the arbitration view', () => {
  // exact identifier of a level's winner
  const exact = cognitiveTierForSession({ model: 'glm-5.3' }, SELECTION);
  assert.equal(exact.rank, 20);
  assert.equal(exact.key, 'standard');
  assert.equal(exact.tooltip, 'glm-5.3');

  // effort variant of a level's model: the base key carries the rank
  const variant = cognitiveTierForSession(
    { model: 'gemini-4-hydrogen-xhigh', effort: { level: 'xhigh', source: 'requested' } }, SELECTION);
  assert.equal(variant.rank, 10);
  assert.equal(variant.tooltip, 'gemini-4-hydrogen-xhigh · xhigh');

  // the fallback of a saturated level serves its rank too
  assert.equal(cognitiveTierForSession({ model: 'gemini-4-carbon' }, SELECTION).rank, 40);

  // a non-winning candidate of a level resolves to that level, and effort-qualified models
  // distinguish tiers sharing the same base key
  const withCandidates = {
    levels: {
      20: { rank: 20, role: 'standard', model: 'gemini-4-neon-medium', candidates: [{ model_id: 'gemini-4-neon-medium' }] },
      30: { rank: 30, role: 'advanced', model: 'gemini-4-neon-high', candidates: [{ model_id: 'gemini-4-neon-high' }, { model_id: 'claude-opus-5-5' }] },
      40: { rank: 40, role: 'expert', model: 'gemini-4-neon-xhigh', candidates: [{ model_id: 'gemini-4-neon-xhigh' }] },
    },
  };
  assert.equal(cognitiveTierForSession({ model: 'claude-opus-5-5', effort: { level: 'medium' } }, withCandidates).rank, 30);
  assert.equal(cognitiveTierForSession({ model: 'gemini-4-neon', effort: { level: 'high' } }, withCandidates).rank, 30);
  assert.equal(cognitiveTierForSession({ model: 'gemini-4-neon', effort: { level: 'xhigh' } }, withCandidates).rank, 40);

  // unknown model, no view: nothing invented
  assert.equal(cognitiveTierForSession({ model: 'inconnu-9' }, SELECTION), null);
  assert.equal(cognitiveTierForSession({ model: 'glm-5.3' }, null), null);
  assert.equal(cognitiveTierForSession({}, SELECTION), null);
  assert.equal(cognitiveTierForSession(null, SELECTION), null);
});

test('why a candidate wins or is skipped, in FR and EN', () => {
  // winner: the pressure that picked it
  assert.equal(formatLevelCandidateReason({ won: true, pressure: 30 }, 'fr'), 'retenu — pression 30 %');
  assert.equal(formatLevelCandidateReason({ won: true, pressure: 30 }, 'en'), 'picked — pressure 30 %');
  assert.equal(formatLevelCandidateReason({ won: true }, 'en'), 'picked');

  // runner-up: its pressure says why it lost
  assert.equal(formatLevelCandidateReason({ pressure: 87 }, 'fr'), 'non retenu — pression 87 %');
  assert.equal(formatLevelCandidateReason({ pressure: 87 }, 'en'), 'not picked — pressure 87 %');
  assert.equal(formatLevelCandidateReason({}, 'en'), 'not picked');

  // quota wall, with its reset when known
  assert.equal(formatLevelCandidateReason({ saturated: true, reset_in: '2 j' }, 'fr'), 'au plafond — remise à zéro dans 2 j');
  assert.equal(formatLevelCandidateReason({ saturated: true, reset_in: '2 d' }, 'en'), 'at the wall — resets in 2 d');
  assert.equal(formatLevelCandidateReason({ saturated: true }, 'en'), 'at its quota wall');

  // the reserved rank never gives way at its wall
  assert.equal(formatLevelCandidateReason({ won: true, saturated: true, reserved: true }, 'fr'),
    'réservé, jamais remplacé');
  assert.equal(formatLevelCandidateReason({ won: true, saturated: true, reserved: true }, 'en'),
    'reserved, never replaced');

  // account-level reasons: ZDR, backup, manual-only, excluded tool
  assert.equal(formatLevelCandidateReason({ zdr: false }, 'fr'), 'sans garantie de zéro rétention de données');
  assert.equal(formatLevelCandidateReason({ zdr: false }, 'en'), 'no zero data retention guarantee');
  assert.equal(formatLevelCandidateReason({ backup: true }, 'fr'), 'fournisseur de secours');
  assert.equal(formatLevelCandidateReason({ backup: true }, 'en'), 'backup provider');
  assert.equal(formatLevelCandidateReason({ manual_only: true }, 'en'), 'manual only');
  assert.equal(formatLevelCandidateReason({ excluded: true }, 'fr'), 'outil écarté de l’arbitrage');
  // an empty candidate says nothing
  assert.equal(formatLevelCandidateReason(null, 'fr'), 'non retenu');
});

test('the reason priorities: excluded > manual > ZDR > backup > wall', () => {
  const c = { excluded: true, manual_only: true, zdr: false, saturated: true, backup: true };
  assert.equal(formatLevelCandidateReason(c, 'en'), 'tool excluded from arbitration');
  delete c.excluded;
  assert.equal(formatLevelCandidateReason(c, 'en'), 'manual only');
  delete c.manual_only;
  assert.equal(formatLevelCandidateReason(c, 'en'), 'no zero data retention guarantee');
  delete c.zdr;
  // a backup account is structurally out of everyday arbitration, even at its wall
  assert.equal(formatLevelCandidateReason(c, 'en'), 'backup provider');
  delete c.backup;
  assert.equal(formatLevelCandidateReason(c, 'en'), 'at its quota wall');
});

test('the new i18n keys hold their EN/FR parity', () => {
  const keys = [
    'tier.10.label', 'tier.10.help', 'tier.20.label', 'tier.20.help', 'tier.30.label', 'tier.30.help',
    'tier.40.label', 'tier.40.help', 'tier.50.label', 'tier.50.help',
    'tier.cand_win', 'tier.cand_win_plain', 'tier.cand_skip', 'tier.cand_skip_plain',
    'tier.cand_wall', 'tier.cand_wall_plain', 'tier.cand_zdr', 'tier.cand_backup',
    'tier.cand_manual', 'tier.cand_excluded', 'tier.cand_reserved',
    'forfaits.levels_title', 'forfaits.levels_aria', 'forfaits.levels_btn',
    'forfaits.levels_btn_aria', 'forfaits.levels_winner', 'forfaits.levels_no_winner',
    'modele.tip_level',
  ];
  for (const k of keys) {
    assert.ok(DICT.fr[k], `missing FR key: ${k}`);
    assert.ok(DICT.en[k], `missing EN key: ${k}`);
    const vars = (s) => [...new Set(s.match(/\{[a-z_]+\}/g) || [])].sort().join(',');
    assert.equal(vars(DICT.en[k]), vars(DICT.fr[k]), `different variables: ${k}`);
  }
  assert.notEqual(translate('fr', 'forfaits.levels_title'), translate('en', 'forfaits.levels_title'));
});

test('the participant card wires the tier badge and its hover tooltip', () => {
  const src = readFileSync(STATIC + 'js/participants.js', 'utf8');
  // the badge resolves through the pure helper, from the arbitration view (60 s cache)
  assert.match(src, /import \{ cognitiveTierForSession \} from '\.\/model-selection-pure\.js'/);
  assert.match(src, /api\('GET', '\/api\/v3\/ui\/model-selection'\)/);
  // the badge replaces the raw model slug, its title and aria-label say model + effort
  assert.match(src, /class: 'tag modele ppl-niveau'/);
  assert.match(src, /title: t\.tooltip \|\| t\.label, 'aria-label': t\.tooltip \|\| t\.label/);
  // a card built before the view arrives is patched in place from model + effort
  assert.match(src, /data-tier-model/);
  assert.match(src, /cognitiveTierForSession\(\s*\{ model: chip\.dataset\.tierModel, effort: chip\.dataset\.tierEffort \|\| null \}, arbitration\.view\)/);
});

test('the plans ribbon carries the intelligence levels summary', () => {
  const src = readFileSync(STATIC + 'js/plans.js', 'utf8');
  // the summary consumes the already-fetched model-selection view
  assert.match(src, /import \{ shortDueDate, nextDelivery, COGNITIVE_TIERS, formatLevelCandidateReason,/);
  assert.match(src, /renderLevelsPopover/);
  assert.match(src, /tierCandidates\(entry, accounts\)/);
  assert.match(src, /levels\[tier\.rank\] \|\| levels\[String\(tier\.rank\)\]/);
  // the button opens a labelled dialog
  assert.match(src, /class: 'pl-levels-btn'/);
  assert.match(src, /'aria-label': tp\('forfaits\.levels_btn_aria'\)/);

  const css = readFileSync(STATIC + 'css/plans-ribbon.css', 'utf8');
  assert.match(css, /\.pl-levels-btn/);
  assert.match(css, /\.pl-levels/);
  assert.match(css, /\.pl-level-line\.is-winner/);
  // colors only through the tokens (rule: WCAG contrast kept by theme.test.mjs)
  assert.doesNotMatch(css.slice(css.indexOf('.pl-levels-btn')), /#[0-9a-f]{3,8}\b/i);
});
