import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';

import {
  accountArbitrationMode,
  arbitrationModeSteps,
  orderSubscriptionAccounts,
  ribbonOverflowState,
} from '../../web/js/account-quota-pure.js';
import { DICT } from '../../web/js/i18n-pure.js';

const read = (rel) => readFileSync(new URL(`../../web/${rel}`, import.meta.url), 'utf8');
const lines = (rel) => read(rel).split('\n').length - 1;

test('ribbonOverflowState reports both directions and clamps fractional positions', () => {
  assert.deepEqual(ribbonOverflowState({ scrollLeft: 0, scrollWidth: 1000, clientWidth: 400 }),
    { canScrollLeft: false, canScrollRight: true, overflows: true });
  assert.deepEqual(ribbonOverflowState({ scrollLeft: 600, scrollWidth: 1000, clientWidth: 400 }),
    { canScrollLeft: true, canScrollRight: false, overflows: true });
  assert.deepEqual(ribbonOverflowState({ scrollLeft: 300, scrollWidth: 1000, clientWidth: 400 }),
    { canScrollLeft: true, canScrollRight: true, overflows: true });
  assert.deepEqual(ribbonOverflowState({ scrollLeft: 0, scrollWidth: 400, clientWidth: 400 }),
    { canScrollLeft: false, canScrollRight: false, overflows: false });
  // Out-of-range positions clamp to the reachable range; sub-pixel remainders settle.
  assert.deepEqual(ribbonOverflowState({ scrollLeft: -50, scrollWidth: 1000, clientWidth: 400 }),
    { canScrollLeft: false, canScrollRight: true, overflows: true });
  assert.deepEqual(ribbonOverflowState({ scrollLeft: 9999, scrollWidth: 1000, clientWidth: 400 }),
    { canScrollLeft: true, canScrollRight: false, overflows: true });
  assert.equal(ribbonOverflowState({ scrollLeft: 599.8, scrollWidth: 1000, clientWidth: 400 }).canScrollRight, false);
  assert.deepEqual(ribbonOverflowState({}), { canScrollLeft: false, canScrollRight: false, overflows: false });
  assert.deepEqual(ribbonOverflowState(), { canScrollLeft: false, canScrollRight: false, overflows: false });
});

test('orderSubscriptionAccounts follows the ribbon groups, then canonical name, then id', () => {
  const local = { id: 1, provider: 'custom', type: 'local', provider_label: 'Zulu' };
  const free = { id: 2, provider: 'custom', billing_tier: 'free', provider_label: 'Yankee' };
  const paid = { id: 3, provider: 'custom', billing_tier: 'paid', provider_label: 'Alpha' };
  const backup = { id: 4, provider: 'custom', billing_tier: 'paid', backup: true, provider_label: 'Bravo' };
  const manual = { id: 5, provider: 'custom', billing_tier: 'free', manual_only: true, provider_label: 'Charlie' };
  const suspended = { id: 6, provider: 'custom', billing_tier: 'paid', suspended: true, provider_label: 'Delta' };
  const input = [suspended, manual, paid, backup, free, local];
  assert.deepEqual(orderSubscriptionAccounts(input).map((a) => a.id), [1, 2, 3, 4, 5, 6]);
  assert.deepEqual(input.map((a) => a.id), [6, 5, 3, 4, 2, 1], 'the input is left untouched');

  // The owner's tier override counts as free; a plan label alone never does (it is free text).
  const overridden = { id: 7, provider: 'custom', billing_tier: 'paid', billing_tier_override: 'free', provider_label: 'Quebec' };
  const freePlan = { id: 8, provider: 'custom', billing_tier: 'free', plan: 'Free', provider_label: 'Romeo' };
  assert.deepEqual(orderSubscriptionAccounts([paid, freePlan, overridden]).map((a) => a.id), [7, 8, 3]);

  // Within a group: canonical name, then id; identical keys keep their relative order.
  const beta = { id: 2, provider: 'custom', billing_tier: 'paid', provider_label: 'Beta' };
  const alpha9 = { id: 9, provider: 'custom', billing_tier: 'paid', provider_label: 'Alpha' };
  const alpha3 = { id: 3, provider: 'custom', billing_tier: 'paid', provider_label: 'Alpha' };
  assert.deepEqual(orderSubscriptionAccounts([beta, alpha9, alpha3]).map((a) => a.id), [3, 9, 2]);
  const first = { provider: 'custom', billing_tier: 'paid', provider_label: 'Same', mark: 1 };
  const second = { provider: 'custom', billing_tier: 'paid', provider_label: 'Same', mark: 2 };
  assert.deepEqual(orderSubscriptionAccounts([first, second]).map((a) => a.mark), [1, 2]);

  // Suspension wins over backup, manual-only wins over backup — as in the ribbon.
  const suspendedBackup = { id: 10, provider: 'custom', backup: true, suspended: true, provider_label: 'Sierra' };
  const manualBackup = { id: 11, provider: 'custom', backup: true, manual_only: true, provider_label: 'Tango' };
  assert.deepEqual(orderSubscriptionAccounts([suspendedBackup, manualBackup, backup]).map((a) => a.id), [4, 11, 10]);

  assert.deepEqual(orderSubscriptionAccounts(null), []);
  assert.deepEqual(orderSubscriptionAccounts('nope'), []);
});

const unmeasuredFree = (extra = {}) => ({
  provider: 'custom', billing_tier: 'free', filling_known: false, quotas: [], ...extra,
});

test('accountArbitrationMode folds every mark into one of auto, manual, suspended', () => {
  assert.equal(accountArbitrationMode({ suspended: true, manual_only: true }), 'suspended');
  assert.equal(accountArbitrationMode({ manual_only: true }), 'manual');
  assert.equal(accountArbitrationMode(unmeasuredFree()), 'manual', 'unmeasured free without the opt-in is manual');
  assert.equal(accountArbitrationMode(unmeasuredFree({ auto_pick: true })), 'auto');
  assert.equal(accountArbitrationMode(unmeasuredFree({ quotas: [{ window: 'week' }] })), 'auto', 'measured free is auto');
  assert.equal(accountArbitrationMode({ billing_tier: 'paid', filling_known: false, quotas: [] }), 'auto');
  assert.equal(accountArbitrationMode({ type: 'local', filling_known: false, quotas: [] }), 'auto');
  assert.equal(accountArbitrationMode({}), 'auto');
  assert.equal(accountArbitrationMode(null), 'manual');
});

test('arbitrationModeSteps clears blockers in order and asks nothing when already in place', () => {
  assert.deepEqual(arbitrationModeSteps({ billing_tier: 'paid' }, 'auto'), []);
  assert.deepEqual(arbitrationModeSteps({ suspended: true }, 'suspended'), []);
  assert.deepEqual(arbitrationModeSteps({ billing_tier: 'paid' }, 'bogus'), []);
  assert.deepEqual(arbitrationModeSteps(null, 'auto'), []);

  assert.deepEqual(arbitrationModeSteps({ billing_tier: 'paid' }, 'suspended'),
    [{ kind: 'suspended', body: { suspended: true } }]);
  assert.deepEqual(arbitrationModeSteps({ suspended: true }, 'auto'),
    [{ kind: 'suspended', body: { suspended: false } }]);
  assert.deepEqual(arbitrationModeSteps({ suspended: true, manual_only: true }, 'auto'),
    [{ kind: 'suspended', body: { suspended: false } }, { kind: 'manual_only', body: { manual_only: false } }]);
  assert.deepEqual(arbitrationModeSteps({ billing_tier: 'paid' }, 'manual'),
    [{ kind: 'manual_only', body: { manual_only: true } }]);
  assert.deepEqual(arbitrationModeSteps({ suspended: true }, 'manual'),
    [{ kind: 'suspended', body: { suspended: false } }, { kind: 'manual_only', body: { manual_only: true } }]);
  assert.deepEqual(arbitrationModeSteps(unmeasuredFree({ auto_pick: true }), 'manual'),
    [{ kind: 'auto_pick', body: { auto_pick: false } }]);
  assert.deepEqual(arbitrationModeSteps(unmeasuredFree(), 'auto'),
    [{ kind: 'auto_pick', body: { auto_pick: true } }]);
  assert.deepEqual(arbitrationModeSteps(unmeasuredFree({ manual_only: true }), 'auto'),
    [{ kind: 'manual_only', body: { manual_only: false } }, { kind: 'auto_pick', body: { auto_pick: true } }]);

  for (const steps of [arbitrationModeSteps({ suspended: true, manual_only: true }, 'manual'),
    arbitrationModeSteps(unmeasuredFree({ manual_only: true }), 'auto'),
    arbitrationModeSteps({ billing_tier: 'paid' }, 'suspended')]) {
    assert.doesNotMatch(JSON.stringify(steps), /https?:\/\//, 'no hardcoded URL in a step');
  }
});

test('the new scroll and arbitration keys exist in both catalogs', () => {
  for (const key of ['forfaits.scroll_left_aria', 'forfaits.scroll_right_aria',
    'abonnements.arb_auto', 'abonnements.arb_manual', 'abonnements.arb_suspended', 'abonnements.arb_aria']) {
    assert.ok(DICT.fr[key], `missing French translation: ${key}`);
    assert.ok(DICT.en[key], `missing English translation: ${key}`);
  }
  assert.equal(DICT.fr['abonnements.arb_auto'], 'Auto');
  assert.equal(DICT.en['abonnements.arb_suspended'], 'Suspended');
  assert.match(DICT.fr['abonnements.arb_aria'], /\{account\}/);
});

test('the two dedicated stylesheets are linked and speak only in tokens', () => {
  const html = read('index.html');
  assert.match(html, /<link rel="stylesheet" href="\/static\/css\/sessions\.css">/);
  assert.match(html, /<link rel="stylesheet" href="\/static\/css\/subscriptions\.css">/);
  const noHardcodedColor = /#[0-9a-f]{3,8}\b|\b(?:rgba?|hsla?)\(\s*[\d.]/i;
  for (const css of ['css/sessions.css', 'css/subscriptions.css', 'css/plans-ribbon.css']) {
    assert.doesNotMatch(read(css).replace(/\/\*[\s\S]*?\*\//g, ''), noHardcodedColor, css);
  }
});

test('sessions: Work first, then Idle, then To end — in the columns and in STATES', () => {
  const src = [read('js/sessions.js'), read('js/sessions-cards.js')].join('\n');
  assert.match(src, /const STATES = \[\['', 'ss\.all'\], \['travail', 'ss\.col_work'\], \['veille', 'ss\.col_idle'\], \['nettoyer', 'ss\.col_end'\]\];/);
  const columns = src.slice(src.indexOf('function columns(rank)'), src.indexOf('function column('));
  const at = (name) => columns.indexOf(`${name}: ()`);
  assert.ok(at('travail') > -1 && at('travail') < at('veille') && at('veille') < at('nettoyer'),
    'columns() builds travail, then veille, then nettoyer');
});

test('sessions: Sort/View toggles ride in the top bar, state chips lead the list view only', () => {
  const src = read('js/sessions.js');
  assert.match(src, /inOpen \? \[h\('div', \{ class: 'ss-layout' \}/);
  assert.match(src, /lead: counts && openView === 'liste' \? choiceChips\(STATES/);
  // Tabs and Sort/View toggles share one .ss-controls row (Bar 1 stays compact), and
  // returning to the columns view releases a state filter chosen from the list view.
  assert.match(src, /h\('div', \{ class: 'ss-controls' \}, choiceChips\(\[/);
  assert.match(src, /\(v\) => \{ openView = v; if \(v === 'colonnes'\) oneColumn = ''; writeStore\(VIEW_STORE, v\); render\(\); \}/);
  assert.match(read('css/sessions.css'), /\.ss-controls \{[^}]*justify-content: space-between/);
});

test('ribbon: the strip is wrapped, its buttons and fade marks follow the real overflow', () => {
  const plans = read('js/plans.js');
  assert.match(plans, /ribbonOverflowState/);
  assert.match(plans, /class: 'pl-track-wrap'/);
  assert.match(plans, /pl-scroll-btn/);
  assert.match(plans, /'data-dir': dir/);
  assert.match(plans, /wrap\.dataset\.overflowLeft = String\(s\.canScrollLeft\)/);
  assert.match(plans, /wrap\.dataset\.overflowRight = String\(s\.canScrollRight\)/);
  assert.match(plans, /addEventListener\('scroll', \(\) => syncRibbonOverflow\(wrap, track, btnL, btnR\)/);
  assert.match(plans, /'forfaits\.scroll_left_aria'/);
  assert.match(plans, /'forfaits\.scroll_right_aria'/);
  const css = read('css/plans-ribbon.css');
  assert.match(css, /\.pl-track-wrap\[data-overflow-left="true"\]/);
  assert.match(css, /\.pl-track-wrap\[data-overflow-right="true"\]/);
  assert.match(css, /@media \(min-width: 901px\) and \(max-width: 1500px\) \{[\s\S]*?\.pl-card \{[^}]*min-width: 152px/);
  assert.doesNotMatch(css, /\.menu-wrap\.in-nav/, 'the dead nav-menu rules stay removed');
});

test('subscriptions: ribbon order everywhere, one segmented selector, the three endpoints kept', () => {
  const src = [read('js/subscriptions.js'), read('js/subscriptions-drawer.js')].join('\n');
  assert.match(src, /const accounts = orderSubscriptionAccounts\(shownAccounts\(mergedAccounts\)\);/);
  assert.match(src, /levelSummaryTable\(accounts, view/);
  assert.match(src, /accountArbitrationMode\(c\)/);
  assert.match(src, /arbitrationModeSteps\(c, value\)/);
  assert.match(src, /role: 'group', 'aria-label': tp\('abonnements\.arb_aria'/);
  assert.match(src, /\/api\/v3\/ui\/tool-accounts\/\$\{c\.id\}\/suspended/);
  assert.match(src, /\/api\/v3\/ui\/tool-accounts\/\$\{c\.id\}\/manual-only/);
  assert.match(src, /\/api\/v3\/ui\/tool-accounts\/\$\{c\.id\}\/auto-pick/);
  assert.doesNotMatch(src, /function (suspendButton|manualOnlyButton|autoPickButton)\b/,
    'the three contradictory toggles are replaced by the one selector');
  assert.match(src, /arbitrationSelector\(c, manualMsg, onReload\)/, 'the selector rides inside the progressive-disclosure inspector drawer');
});

test('the structural line budgets hold', () => {
  assert.ok(lines('css/plans-ribbon.css') <= 1093, 'plans-ribbon.css');
  assert.ok(lines('css/sessions.css') <= 500, 'sessions.css');
  assert.ok(lines('css/subscriptions.css') <= 500, 'subscriptions.css');
  assert.ok(lines('js/plans.js') <= 1172, 'plans.js');
  assert.ok(lines('js/sessions.js') <= 990, 'sessions.js');
  assert.ok(lines('js/machines-pure.js') <= 1406, 'machines-pure.js');
  assert.ok(lines('js/subscriptions.js') <= 600, 'subscriptions.js');
  assert.ok(lines('js/account-quota-pure.js') <= 600, 'account-quota-pure.js');
});
