/*
 * Odea — launch-modal-cleanup.test.mjs: guards the progressive disclosure of the
 * "Launch an agent" modal — the compact, deduplicated account chips of the arbitration
 * banner (pure functions of model-selection-pure.js) and, by file reading, the folded
 * manual tool/model override and its FR/EN i18n parity.
 */

import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

import { compactLaunchAccountSummary, launchAccountChip } from '../../web/js/model-selection-pure.js';

const ROOT = fileURLToPath(new URL('../../', import.meta.url));
const NOW = Date.parse('2026-11-23T21:00:00Z');

test('compactLaunchAccountSummary deduplicates providers regardless of case', () => {
  const view = {
    tool_accounts: [
      { provider: 'OpenAI', label: 'OpenAI', filling: 100, saturated: true, windows: [] },
      { provider: 'openai', label: 'openai', filling: 80, windows: [] },
      { provider: 'xai', label: 'xAI', windows: [] },
      { provider: 'xAI', label: 'xAI Pro', filling: 40, windows: [] },
    ],
  };
  const chips = compactLaunchAccountSummary(view, NOW);
  // Ascending sort puts "xAI Pro" (40) first; both OpenAI rows carry a reading, and the
  // saturated 100% twin replaces the optimistic 80% one; unmeasured "xai" drops out.
  assert.deepEqual(chips.map((c) => c.libelle), ['xAI Pro', 'OpenAI']);
  assert.equal(chips[1].sature, true);
});

test('compactLaunchAccountSummary drops the chips that carry no signal', () => {
  const view = {
    tool_accounts: [
      { provider: 'zai', label: 'GLM', filling: 30, windows: [] },
      { provider: 'empty1', label: 'Nothing', windows: [] },
      { provider: 'empty2', label: 'Neither', filling: null, windows: [] },
    ],
  };
  const chips = compactLaunchAccountSummary(view, NOW);
  assert.deepEqual(chips.map((c) => c.libelle), ['GLM']);
});

test('compactLaunchAccountSummary keeps saturated and partially saturated chips', () => {
  const view = {
    tool_accounts: [
      { provider: 'google', label: 'Google', filling: null, saturated: true, windows: [] },
      { provider: 'anthropic', label: 'Claude', filling: 10, scopes: {
        fable: { filling: 100, saturated: true }, '': { filling: 10, saturated: false },
      }, windows: [] },
    ],
  };
  const chips = compactLaunchAccountSummary(view, NOW);
  // Ascending sort: "Claude" (10) comes before "Google" (null reading, sorted last).
  assert.deepEqual(chips.map((c) => c.libelle), ['Claude', 'Google']);
  assert.equal(chips[0].partiellement_sature, true);
  assert.equal(chips[1].sature, true);
});

test('launchAccountChip renders a saturated account without a reading', () => {
  const chip = launchAccountChip({ provider: 'google', libelle: 'Google Workspace',
    remplissage: null, sature: true, partiellement_sature: false, manuel_seulement: false });
  assert.equal(chip.nom, 'Google');
  assert.equal(chip.valeur.length > 0, true);
});

test('participant-picker-dom.js folds the manual tool/model picker behind a closed details', () => {
  const js = readFileSync(`${ROOT}web/js/participant-picker-dom.js`, 'utf8');
  assert.ok(js.includes("'fp-manual-override'"), 'the manual override is a <details class="fp-manual-override">');
  assert.ok(js.includes("tp('cp.manual_override')"), 'its summary uses the i18n key cp.manual_override');
});

test('participant-picker-launch.js and -ui.js keep the arbitration level as the source of truth', () => {
  const js = readFileSync(`${ROOT}web/js/participant-picker-launch.js`, 'utf8');
  const ui = readFileSync(`${ROOT}web/js/participant-picker-launch-ui.js`, 'utf8');
  assert.ok(ui.includes('compactLaunchAccountSummary'), 'the banner uses the compact, deduplicated chips');
  assert.ok(/function ensureToolValid\(\) \{\s*\/\/ A chosen arbitration level/.test(js),
    'ensureToolValid preserves a chosen level across project or machine changes');
  assert.ok(/applyLevelCard\(c\);\s*\n\s*ctx\.paintAll\(\);/.test(ui),
    'a level card click repaints the whole modal (footer and note included)');
});

test('i18n parity: cp.manual_override exists in both the FR and EN catalogs', () => {
  const js = readFileSync(`${ROOT}web/js/i18n-pure.js`, 'utf8');
  const hits = [...js.matchAll(/'cp\.manual_override':\s*'[^']+'/g)];
  assert.equal(hits.length, 2, 'exactly one FR and one EN entry');
  const values = hits.map((m) => m[0]);
  assert.ok(values.some((v) => v.includes('Choix manuel')), 'FR wording present');
  assert.ok(values.some((v) => v.includes('Manual tool')), 'EN wording present');
});
