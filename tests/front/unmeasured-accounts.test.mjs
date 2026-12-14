// Pure unit tests of the connected accounts whose quota nothing measures: the Subscriptions
// screen keeps them — to set their marks, their levels, their suspension or "Manual only" —
// and says "quota not measured" where a failing reading warns; the header ribbon gives them a
// sober entry that leads to that screen, after the measured accounts and before the suspended
// ones. The two drawing modules need a DOM: their wiring is checked at source level, like
// intelligence-levels.test.mjs does.
//
// COMMAND (from the repository root):
//   node --test tests/front/unmeasured-accounts.test.mjs

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

import { quotaUnmeasured, shownAccounts } from '../../web/js/machines-pure.js';
import { bareSuspendedEntry, bareUnmeasuredEntry, orderProvidersByImportance,
  ribbonKeepsAccount } from '../../web/js/plan-metering.js';
import { DICT, translate } from '../../web/js/i18n-pure.js';

const STATIC = fileURLToPath(new URL('../../web/', import.meta.url));

// An account as GET /api/v3/machines or GET /api/v3/ui/quotas serves it (`tool_accounts[]`),
// reduced to what decides its place: unknown filling, on no machine, never read.
const account = (provider, extra = {}) => ({
  id: provider, provider, label: provider, filling_known: false, machines: [], quotas: [], ...extra,
});
const onMachine = (provider, extra = {}) => account(provider,
  { machines: [{ machine: 'desk', tools: [], state: 'confirmed' }], ...extra });
const measured = (provider, extra = {}) => account(provider,
  { filling_known: true, quotas: [{ window: '5h', utilization: 12 }], ...extra });

// -- the Subscriptions screen ------------------------------------------------------------

test('shownAccounts: a connected account nothing measures shows beside the measured ones', () => {
  const shown = shownAccounts([measured('anthropic'), onMachine('xai'), onMachine('openai')]);
  assert.deepEqual(shown.map((c) => c.provider), ['anthropic', 'xai', 'openai']);
});

test('shownAccounts: a ghost row (no machine, no quota, not suspended) stays out', () => {
  const shown = shownAccounts([measured('anthropic'), account('xai'), account('openai')]);
  assert.deepEqual(shown.map((c) => c.provider), ['anthropic']);
});

test('shownAccounts: a suspended account shows with no machine nor quota', () => {
  const shown = shownAccounts([measured('anthropic'), account('xai', { suspended: true })]);
  assert.deepEqual(shown.map((c) => c.provider), ['anthropic', 'xai']);
});

test('shownAccounts: an account read once shows though no machine declares it anymore', () => {
  const read = account('xai', { quotas: [{ window: 'week', utilization: 100 }] });
  const shown = shownAccounts([measured('anthropic'), read]);
  assert.deepEqual(shown.map((c) => c.provider), ['anthropic', 'xai']);
});

test('shownAccounts: the only subscription of its owner always shows, even a bare one', () => {
  const alone = account('xai');
  assert.deepEqual(shownAccounts([alone]), [alone]);
  // several accounts of that single provider: nothing to choose from, all show
  const second = account('xai', { id: 'xai-2' });
  assert.deepEqual(shownAccounts([alone, second]), [alone, second]);
});

test('shownAccounts: a bare account of a measured provider stays, it is the one to attach', () => {
  const local = account('anthropic', { id: 'anthropic-local' });
  const shown = shownAccounts([measured('anthropic'), local, account('xai')]);
  assert.deepEqual(shown.map((c) => c.id), ['anthropic', 'anthropic-local']);
});

test('shownAccounts: hides unbound orphan duplicates when provider has an active machine-bound account (#515)', () => {
  // Even when the orphan carries a quota and belongs to a known provider, the active
  // machine-bound account wins and the duplicate ghost card is hidden.
  const orphanWithQuota = account('xai', {
    id: 'xai-legacy',
    filling_known: true,
    quotas: [{ window: '5h', utilization: 100, source: 'out_of_credit' }],
  });
  const active = onMachine('xai', { id: 'xai-active', filling_known: true });
  const other = onMachine('anthropic', { id: 'anthropic-active', filling_known: true });
  assert.deepEqual(
    shownAccounts([orphanWithQuota, active, other]).map((c) => c.id),
    ['xai-active', 'anthropic-active'],
  );

  // Single-provider owner: duplicate orphan is still hidden beside the active machine-bound card.
  assert.deepEqual(
    shownAccounts([orphanWithQuota, active]).map((c) => c.id),
    ['xai-active'],
  );

  // A suspended unbound account stays visible so the owner can inspect or resume it.
  const suspendedOrphan = account('xai', { id: 'xai-suspended', suspended: true });
  assert.deepEqual(
    shownAccounts([orphanWithQuota, suspendedOrphan, active]).map((c) => c.id),
    ['xai-suspended', 'xai-active'],
  );

  // When the only machine-bound account is suspended, there is no active machine-bound
  // account for that provider, so an unbound row with a quota is not dropped.
  const suspendedActive = onMachine('xai', { id: 'xai-bound-suspended', suspended: true });
  assert.deepEqual(
    shownAccounts([orphanWithQuota, suspendedActive, other]).map((c) => c.id),
    ['xai-legacy', 'xai-bound-suspended', 'anthropic-active'],
  );
});

test('quotaUnmeasured: an unknown filling that nothing ever measured, nothing else', () => {
  assert.equal(quotaUnmeasured(onMachine('xai')), true);
  // a reading came: the card shows it, and a failing read warns
  assert.equal(quotaUnmeasured(onMachine('xai', { quotas: [{ window: '5h', utilization: 40 }] })), false);
  // a provider Agora knows how to fill, not read yet: another story
  assert.equal(quotaUnmeasured(onMachine('anthropic', { filling_known: true })), false);
  assert.equal(quotaUnmeasured(null), false);
  assert.equal(quotaUnmeasured({}), false);
});

test('the subscriptions card states "quota not measured" where a failing read warns, and never weighs it', () => {
  const src = readFileSync(STATIC + 'js/subscriptions.js', 'utf8');
  assert.match(src, /import \{[^}]*\bquotaUnmeasured\b[^}]*\} from '\.\/machines-pure\.js'/);
  const card = src.slice(src.indexOf('function cardAccount('));
  assert.match(card, /const unmeasured = quotaUnmeasured\(c\);/);
  // one choice: the neutral line of what nothing measures, else the warning of a failing read
  const quotaLine = card.slice(card.indexOf('fillingLine(c, view),'), card.indexOf('levelModels(c, view, manualMsg)'));
  assert.match(quotaLine, /\bunmeasured\s*\n\s*\? h\('div', \{ class: 'cp-unmeasured', title: tp\('machines\.quota_unmeasured_tip'\), text: tp\('machines\.quota_unmeasured'\) \}\)\s*: !readable \? h\('div', \{ class: 'agent-meta warn-line'/);
  // automatic arbitration weighs nothing on an account of unknown filling
  const weights = src.slice(src.indexOf('function weightChoice('));
  assert.match(weights.slice(0, weights.indexOf('const buttons')),
    /const weighable = all\.filter\(\(x\) => !x\.suspended && !x\.manual_only && x\.filling_known !== false\);/);
});

// -- the header ribbon --------------------------------------------------------------------

test('ribbonKeepsAccount: a machine declaring the account is enough, with no quota window', () => {
  assert.equal(ribbonKeepsAccount(onMachine('xai')), true);
  assert.equal(ribbonKeepsAccount(measured('anthropic')), true);
  assert.equal(ribbonKeepsAccount(account('xai', { suspended: true })), true);
  // the ghost row: no window, no machine, not suspended
  assert.equal(ribbonKeepsAccount(account('xai')), false);
  assert.equal(ribbonKeepsAccount(null), false);
});

test('bareUnmeasuredEntry: carries billing tier and backup flag for a provider nothing measures', () => {
  const cs = [onMachine('xai')];
  assert.deepEqual(bareUnmeasuredEntry(cs, 'Grok'),
    { provider: 'xai', name: 'Grok', unmeasured: true, billingTier: 'paid', backup: false, manualOnly: false, tokens7d: 0, cs });
  const freeCs = [onMachine('opencode', { billing_tier: 'free' })];
  assert.equal(bareUnmeasuredEntry(freeCs, 'OpenCode Zen').billingTier, 'free');
  const planFreeCs = [onMachine('openai', { plan: 'free' })];
  assert.equal(bareUnmeasuredEntry(planFreeCs, 'OpenAI').billingTier, 'free');
});

test('bareUnmeasuredEntry: null when the measured entry or the suspended one says it instead', () => {
  assert.equal(bareUnmeasuredEntry([measured('zai')], 'GLM'), null);
  assert.equal(bareUnmeasuredEntry([onMachine('xai', { suspended: true })], 'Grok'), null);
  // a window on another account of the provider: there is something to show
  assert.equal(bareUnmeasuredEntry([onMachine('xai'), account('xai', { quotas: [{ window: 'week', utilization: 3 }] })], 'Grok'), null);
  // the suspended entry takes it
  assert.equal(bareSuspendedEntry([onMachine('xai', { suspended: true })], 'Grok').suspended, true);
  assert.equal(bareUnmeasuredEntry([], 'Grok'), null);
  assert.equal(bareUnmeasuredEntry(null, 'Grok'), null);
});

test('bareUnmeasuredEntry: manual only is read like the measured entries read it', () => {
  assert.equal(bareUnmeasuredEntry([onMachine('xai', { id: 21 })], 'Grok', new Set([21])).manualOnly, true);
  assert.equal(bareUnmeasuredEntry([onMachine('xai', { manual_only: true })], 'Grok').manualOnly, true);
  assert.equal(bareUnmeasuredEntry([onMachine('xai', { id: 21 })], 'Grok', new Set([22])).manualOnly, false);
});

test('orderProvidersByImportance: unmeasured accounts sit in their Free/Paid tier after measured ones, suspended last', () => {
  const entries = [
    { provider: 'anthropic', name: 'Claude', suspended: true },
    { provider: 'xai', name: 'Grok', unmeasured: true, billingTier: 'paid' },
    { provider: 'opencode', name: 'OpenCode Zen', unmeasured: true, billingTier: 'free' },
    { provider: 'openai', name: 'Codex', unmeasured: true, billingTier: 'free', manualOnly: true },
    { provider: 'custom', name: 'Custom', manualOnly: true, tokens7d: 10 },
    { provider: 'openrouter', name: 'OpenRouter', backup: true, tokens7d: 50 },
    { provider: 'zai', name: 'GLM', billingTier: 'paid', tokens7d: 20 },
  ];
  const ordered = orderProvidersByImportance(entries);
  // Free (unmeasured opencode), Paid (measured zai then unmeasured xai), backup, manual (measured custom then unmeasured openai), suspended
  assert.deepEqual(ordered.map((x) => x.provider), ['opencode', 'zai', 'xai', 'openrouter', 'custom', 'openai', 'anthropic']);
  assert.deepEqual(entries.map((x) => x.provider), ['anthropic', 'xai', 'opencode', 'openai', 'custom', 'openrouter', 'zai'], 'the input stays untouched');
});

test('the ribbon draws the unmeasured account as a compact link to Subscriptions without repeating "not measured" inline', () => {
  const plans = readFileSync(STATIC + 'js/plans.js', 'utf8');
  const plansTiles = readFileSync(STATIC + 'js/plans-tiles.js', 'utf8');
  // a provider without a window: struck through when suspended, else the sober entry
  assert.match(plans, /import \{[^}]*\bbareUnmeasuredEntry\b[^}]*\} from '\.\/plan-metering\.js'/);
  assert.match(plans, /bareSuspendedEntry\(cs, displayName\(cs\[0\]\)\)/);
  assert.match(plans, /bareUnmeasuredEntry\(cs, displayName\(cs\[0\]\), manualOnlyIds\)/);
  assert.match(plans, /: item\.unmeasured \? renderUnmeasured\(item,/);
  const start = plansTiles.indexOf('export function renderUnmeasured(');
  const nextFn = plansTiles.indexOf('\nexport function ', start + 1);
  const fn = plansTiles.slice(start, nextFn === -1 ? undefined : nextFn);
  assert.ok(start > 0 && fn.length < 2000, 'renderUnmeasured found and bounded');
  // folded or unfolded alike; a link, since there is no detail to open
  assert.match(fn, /class: `\$\{folded \? 'pl-chip' : 'pl-card'\} is-unmeasured`/);
  assert.match(fn, /href: '\/subscriptions'/);
  assert.match(fn, /title: tp\('forfaits\.unmeasured_tip'\)/);
  assert.match(fn, /h\('span', \{ class: folded \? 'pl-chip-name' : 'pl-name', text: item\.name \}\)/);
  // full explanation stays in tooltip and screen-reader label, never repeated visibly on every chip
  assert.match(fn, /h\('span', \{ class: 'pl-sr', text: ` — \$\{tp\('forfaits\.unmeasured_tag'\)\}` \}\)/);
  assert.doesNotMatch(fn, /pl-chip-extra|pl-unmeasured/);
  // nothing invented: no dot, gauge, percentage, reset, nor a sheet to open
  assert.doesNotMatch(fn, /pl-gauge|pl-pct|pl-chip-pct|pl-dot|pl-reset|fmtPct|aria-haspopup|onToggle|cardTitle/);
});

test('the ribbon places unmeasured accounts inside their tier/group marks and opens no sheet on them', () => {
  const plans = readFileSync(STATIC + 'js/plans.js', 'utf8');
  const ribbon = plans.slice(plans.indexOf('function renderRibbon('));
  // Unmeasured manual-only accounts sort into the manual group after non-manual ones.
  const orderedManual = orderProvidersByImportance([
    { provider: 'openai', name: 'Codex', unmeasured: true, billingTier: 'free', manualOnly: true },
    { provider: 'xai', name: 'Grok', unmeasured: true, billingTier: 'paid' },
  ]);
  assert.deepEqual(orderedManual.map((x) => x.name), ['Grok', 'Codex']);
  assert.match(ribbon, /const inGroup = \(i\) => !i\.suspended;/);
  assert.match(ribbon, /const hasPrimary = ordered\.some\(\(i\) => inGroup\(i\) && !i\.backup && !i\.manualOnly\);/);
  assert.match(ribbon, /const hasNonManual = ordered\.some\(\(i\) => inGroup\(i\) && !i\.manualOnly\);/);
  assert.match(ribbon, /if \(inGroup\(item\) && !item\.manualOnly && item\.backup && hasPrimary && !separatedBackup\)/);
  assert.match(ribbon, /if \(inGroup\(item\) && item\.manualOnly && hasNonManual && !separatedManual\)/);
  // An entry without a sheet — unmeasured, or suspended without a window — closes the open
  // sheet of its provider and never opens one: there would be nothing to show.
  assert.match(plans, /const hasSheet = \(item\) => !item\.unmeasured && !item\.bare;/);
  assert.match(plans, /if \(openProvider && !ordered\.some\(\(m\) => entryKey\(m\) === openProvider && hasSheet\(m\)\)\) openProvider = null;/);
  assert.match(ribbon, /if \(expanded && hasSheet\(item\)\) \{\s*activeAnchor = node;\s*activeItem = item;/);
});

test('the unmeasured styles only speak in tokens, and never lower the opacity of a text', () => {
  const noHardcodedColor = /#[0-9a-f]{3,8}\b|\b(?:rgba?|hsla?)\(\s*[\d.]/i;
  const ribbon = readFileSync(STATIC + 'css/plans-ribbon.css', 'utf8');
  const block = ribbon.slice(ribbon.indexOf('.pl-card.is-unmeasured,'), ribbon.indexOf('/* Visually hidden text'));
  assert.ok(block.length > 100 && block.length < 2000, 'the unmeasured block of the ribbon');
  assert.match(block, /\.pl-card\.is-unmeasured,\s*\.pl-chip\.is-unmeasured\s*\{/);
  assert.match(block, /\.pl-unmeasured\s*\{/);
  assert.doesNotMatch(block, noHardcodedColor);
  assert.doesNotMatch(block, /opacity/);
  const card = readFileSync(STATIC + 'css/account-cards.css', 'utf8');
  const from = card.indexOf('.cp-unmeasured {');
  assert.ok(from > 0, 'the neutral line of the Subscriptions card');
  const rule = card.slice(from, card.indexOf('}', from));
  assert.match(rule, /border: 1px dashed var\(--line\);/);
  assert.match(rule, /color: var\(--muted\);/);
  assert.doesNotMatch(rule, /warn/);
  assert.doesNotMatch(rule, noHardcodedColor);
});

// -- the words ----------------------------------------------------------------------------

test('the new keys read in FR and EN, each in its own language', () => {
  for (const k of ['machines.quota_unmeasured', 'machines.quota_unmeasured_tip',
    'forfaits.unmeasured_tag', 'forfaits.unmeasured_tip']) {
    assert.ok(DICT.fr[k], `missing FR key: ${k}`);
    assert.ok(DICT.en[k], `missing EN key: ${k}`);
    assert.notEqual(DICT.fr[k], DICT.en[k], `FR and EN alike: ${k}`);
    assert.doesNotMatch(DICT.fr[k] + DICT.en[k], /\{[a-z_]+\}/, `no variable to interpolate: ${k}`);
  }
  assert.equal(translate('fr', 'machines.quota_unmeasured'), 'Quota non mesuré');
  assert.equal(translate('en', 'machines.quota_unmeasured'), 'Quota not measured');
  assert.equal(translate('fr', 'forfaits.unmeasured_tag'), 'non mesuré');
  assert.equal(translate('en', 'forfaits.unmeasured_tag'), 'not measured');
});
