// Wave 3a suite (Front P1 UX): the deterministic snapshot that skips unchanged redraws,
// the readable brief label of every provider family, and the Subscriptions settings
// drawer with its tick-skip. The two drawing modules need a DOM: their wiring is
// checked at source level, like unmeasured-accounts.test.mjs does.
//
// COMMAND (from the repository root):
//   node --test tests/front/front-p1-ux-suite.test.mjs

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

import { stableSnapshot } from '../../web/js/account-quota-pure.js';
import { briefLabel } from '../../web/js/model-pure.js';
import { modelName } from '../../web/js/levels-panel-pure.js';
import { DICT } from '../../web/js/i18n-pure.js';

const read = (rel) => readFileSync(new URL(`../../web/${rel}`, import.meta.url), 'utf8');
const lines = (rel) => read(rel).split('\n').length - 1;

// -- stableSnapshot ------------------------------------------------------------------------

test('stableSnapshot is deterministic and insensitive to key order', () => {
  assert.equal(stableSnapshot({ b: 1, a: 2 }), stableSnapshot({ a: 2, b: 1 }));
  assert.equal(stableSnapshot({ x: [{ b: 1, a: 2 }] }), stableSnapshot({ x: [{ a: 2, b: 1 }] }));
  assert.equal(stableSnapshot({ a: [1, 2, { c: 3 }] }), stableSnapshot({ a: [1, 2, { c: 3 }] }));
  assert.notEqual(stableSnapshot({ a: 1 }), stableSnapshot({ a: 2 }));
  assert.notEqual(stableSnapshot([1, 2]), stableSnapshot([2, 1]), 'array order still matters');
  assert.equal(stableSnapshot('fr'), '"fr"');
  assert.equal(stableSnapshot(3), '3');
});

test('stableSnapshot tolerates null and undefined alike, and survives cycles', () => {
  assert.equal(stableSnapshot(null), 'null');
  assert.equal(stableSnapshot(undefined), 'null');
  assert.equal(stableSnapshot({ a: undefined }), stableSnapshot({ a: null }));
  assert.equal(stableSnapshot({ a: [undefined] }), stableSnapshot({ a: [null] }));
  const cyclic = {};
  cyclic.self = cyclic;
  assert.doesNotThrow(() => stableSnapshot(cyclic));
  assert.match(stableSnapshot(cyclic), /Circular/);
});

// -- briefLabel ----------------------------------------------------------------------------

test('briefLabel reads every provider family on its last segment', () => {
  assert.equal(briefLabel('gpt-6-luna'), 'GPT-6 Luna');
  assert.equal(briefLabel('gpt-6.3-astra-max'), 'GPT-6.3 Astra Max');
  assert.equal(briefLabel('gpt-5.4-mini'), 'GPT-5.4 Mini');
  assert.equal(briefLabel('gpt-6'), 'GPT-6');
  assert.equal(briefLabel('grok-4.7'), 'Grok 4.7');
  assert.equal(briefLabel('composer-2.5'), 'Composer 2.5');
  assert.equal(briefLabel('mistral-large-4-0'), 'Mistral Large 4.0');
  assert.equal(briefLabel('mistral-medium-3.5'), 'Mistral Medium 3.5');
  assert.equal(briefLabel('glm-5.3-flash'), 'GLM-5.3 Flash');
  assert.equal(briefLabel('glm-5.3'), 'GLM-5.3');
  assert.equal(briefLabel('GLM-5.3'), 'GLM-5.3');
});

test('briefLabel strips the free suffix and brands the free models', () => {
  assert.equal(briefLabel('openrouter/free'), 'Free');
  assert.equal(briefLabel('free'), 'Free');
  assert.equal(briefLabel('muse-ember-1.1-free'), 'Muse Ember 1.1');
  assert.equal(briefLabel('hy4-flash-free'), 'HY4 Flash');
  assert.equal(briefLabel('deepseek-v4.1-flash-free'), 'DeepSeek V4.1 Flash');
});

test('briefLabel keeps the Claude, Gemini, libelle and fallback behaviour intact', () => {
  assert.equal(briefLabel('claude-sonnet-5-5'), 'Sonnet 5.5');
  assert.equal(briefLabel('claude-opus-5-5-fast'), 'Opus 5.5 Fast');
  assert.equal(briefLabel('claude-sonnet-4-5-20250929'), 'Sonnet 4.5');
  assert.equal(briefLabel('gemini-4-neon-lite'), 'Neon 4 Lite');
  assert.equal(briefLabel('gemini-4-neon-high'), 'Neon 4');
  assert.equal(briefLabel('account:zai/GLM-5.3'), 'GLM-5.3');
  assert.equal(briefLabel({ id: 'gpt-6-luna', libelle: 'Custom' }), 'Custom');
  assert.equal(briefLabel({ id: 'x/y', libelle: 'Auto' }), 'Auto');
  assert.equal(briefLabel(null), '');
  assert.equal(briefLabel('some/other-model'), 'other-model');
});

test('modelName keeps its own spaced GLM label (non-regression)', () => {
  assert.equal(modelName('claude-opus-5-5', 'high'), 'Opus 5.5 · high');
  assert.equal(modelName('gemini-4-neon-xhigh', null), 'Neon 4 · xhigh');
  assert.equal(modelName('account:plan/GLM-5.3', ''), 'GLM 5.3');
  assert.equal(modelName('glm-5.3', ''), 'GLM 5.3');
  assert.equal(modelName('claude-sonnet-5-5', undefined), 'Sonnet 5.5');
  assert.equal(modelName('', 'high'), '');
});

// -- i18n ----------------------------------------------------------------------------------

test('the Subscriptions words read in FR and EN, each in its own language', () => {
  assert.equal(DICT.fr['abonnements.next'], 'Prochain lancement (Standard) : ');
  assert.equal(DICT.en['abonnements.next'], 'Next launch (Standard): ');
  assert.equal(DICT.fr['abonnements.settings'], 'Réglages & niveaux');
  assert.equal(DICT.en['abonnements.settings'], 'Settings & levels');
});

// -- plans.js wiring -----------------------------------------------------------------------

test('plans: history and forecasts are read on demand, never by the per-minute refresh', () => {
  const plans = read('js/plans.js');
  assert.match(plans, /import \{[^}]*\bstableSnapshot\b[^}]*\} from '\.\/account-quota-pure\.js'/);
  assert.match(plans, /import \{[^}]*\bcurrentAppLanguage\b[^}]*\} from '\.\/i18n-pure\.js'/);
  const refresh = plans.slice(plans.indexOf('async function refresh()'),
    plans.indexOf('async function readPopoverDetails'));
  assert.match(refresh, /if \(openProvider\) readPopoverDetails\(\);/);
  assert.doesNotMatch(refresh, /quotas\/history/, 'the tick no longer reads the history');
  assert.doesNotMatch(refresh, /quotas\/forecast/, 'the tick no longer reads the forecasts');
  assert.equal((refresh.match(/drawRibbon\(\);/g) || []).length, 1,
    'one draw per tick, never two');
  const details = plans.slice(plans.indexOf('async function readPopoverDetails'),
    plans.indexOf('function drawRibbon()'));
  assert.match(details, /\/api\/v3\/ui\/quotas\/history\?since=\$\{WEEK_MIN\}/);
  assert.match(details, /\/api\/v3\/ui\/quotas\/forecast/);
  assert.match(details, /drawRibbon\(\);/, 'the sheet recomputes with the fresh history');
  // Opening a sheet asks for its details right away.
  assert.match(plans, /if \(openProvider\) readPopoverDetails\(\); if \(lastDraw\) lastDraw\(\);/);
});

test('plans: the tick skips the DOM redraw when the snapshot is unchanged, and keeps the scroll', () => {
  const plans = read('js/plans.js');
  assert.match(plans, /let lastDraw = null; let lastRibbonSnap = null;/);
  assert.match(plans, /stableSnapshot\(\[accountsLast, histLast, actLast, selLast, forecastLast, detailAccountsLast, folded, openProvider, levelsOpen, currentAppLanguage\(\)\]\)/);
  assert.match(plans, /if \(snap === lastRibbonSnap\) return; lastRibbonSnap = snap;/);
  assert.match(plans, /const prevScroll = el\.querySelector\('\.pl-track'\)\?\.scrollLeft; clear\(el\);/);
  assert.match(plans, /if \(prevScroll != null\) track\.scrollLeft = prevScroll; el\.hidden = false;/);
});

// -- subscriptions.js wiring ---------------------------------------------------------------

test('subscriptions: the settings drawer folds the controls, the visible zone stays put', () => {
  const src = read('js/subscriptions.js');
  assert.match(src, /import \{[^}]*\bstableSnapshot\b[^}]*\} from '\.\/account-quota-pure\.js'/);
  assert.match(src, /import \{[^}]*\bcurrentAppLanguage\b[^}]*\} from '\.\/i18n-pure\.js'/);
  assert.match(src, /const openSettings = new Set\(\);/);
  assert.match(src, /h\('details', \{ class: 'sp-settings', open: openSettings\.has\(c\.id\), ontoggle:/);
  assert.match(src, /openSettings\.add\(c\.id\)/);
  assert.match(src, /openSettings\.delete\(c\.id\)/);
  assert.match(src, /h\('summary', \{ text: tp\('abonnements\.settings'\) \}\)/);
  const card = src.slice(src.indexOf('function cardAccount('));
  const at = (s) => card.indexOf(s);
  const settingsAt = at("class: 'sp-settings'");
  assert.ok(at("class: 'cp-t'") > -1 && at("class: 'cp-t'") < at('fillingLine(c, view),'),
    'the title and arbitration selector stay visible, first');
  assert.ok(at('fillingLine(c, view),') < settingsAt, 'the filling line stays visible, before the drawer');
  assert.ok(settingsAt < at("class: 'cp-by'"), 'the consumers line stays visible, after the drawer');
  for (const fn of ['preferredToolSelector(c, all, manualMsg)', 'billingTierChoice(c, all, manualMsg)',
    'levelModels(c, view, manualMsg)', 'weightChoice(c, all, view, manualMsg)',
    'accountMarks(c, manualMsg)', 'attachment(c, all)']) {
    assert.ok(at(fn) > settingsAt && at(fn) < at("class: 'cp-by'"), `${fn} rides inside the drawer`);
  }
});

test('subscriptions: a tick with unchanged data skips the redraw, the matrix keeps its scroll', () => {
  const src = read('js/subscriptions.js');
  assert.match(src, /stableSnapshot\(\{ accounts, view, lang: currentAppLanguage\(\) \}\)/);
  assert.match(src, /if \(opts && subsMounted && snap === lastSubsSnap\) return;/);
  assert.match(src, /class: 'sp-matrix-scroll sp-matrix-wrap'/);
  assert.match(src, /el\.querySelector\('\.sp-matrix-wrap'\)\?\.scrollLeft/);
  assert.match(src, /wrap\.scrollLeft = matrixScroll/);
  assert.match(src, /lastSubsSnap = snap; subsMounted = true;/);
});

// -- styles and budgets --------------------------------------------------------------------

test('the drawer stylesheet speaks only in tokens', () => {
  const css = read('css/subscriptions.css');
  assert.match(css, /\.sp-settings \{/);
  assert.match(css, /\.sp-settings > summary \{/);
  const noHardcodedColor = /#[0-9a-f]{3,8}\b|\b(?:rgba?|hsla?)\(\s*[\d.]/i;
  assert.doesNotMatch(css.replace(/\/\*[\s\S]*?\*\//g, ''), noHardcodedColor);
  assert.match(css, /var\(--line\)/);
  assert.match(css, /var\(--muted\)/);
});

test('the structural line budgets hold', () => {
  assert.ok(lines('js/plans.js') <= 1172, 'plans.js');
  assert.ok(lines('js/subscriptions.js') <= 600, 'subscriptions.js');
  assert.ok(lines('js/account-quota-pure.js') <= 600, 'account-quota-pure.js');
  assert.ok(lines('js/model-pure.js') <= 600, 'model-pure.js');
  assert.ok(lines('css/subscriptions.css') <= 500, 'subscriptions.css');
});
