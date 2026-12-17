// Pure unit tests of the "can I still work" rule (#910): one pure function decides
// availability for the header ribbon groups and the Subscriptions screen alike —
// connected, not suspended, no full main-scope window still running, no retry pause
// running; ended windows and pauses count as available, a missing or old reading never
// means full, a provider whose rows all come from refusals has no meter, and a local
// provider answers by its live state. The old group sentences are gone, replaced by
// "N sur M disponibles" / "N of M available".
//
// COMMAND (from the repository root):
//   node --test tests/front/ribbon-available-910.test.mjs

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

import {
  providerHasMeter,
  subscriptionAvailable,
} from '../../web/js/subscription-availability-pure.js';
import {
  bareUnmeasuredEntry,
  ribbonGroupSummary,
} from '../../web/js/plan-metering-ribbon-pure.js';
import { noMeterRestLine } from '../../web/js/subscriptions-view-pure.js';
import { DICT, setAppLanguage, tn } from '../../web/js/i18n-pure.js';

const STATIC = fileURLToPath(new URL('../../web/', import.meta.url));
const NOW = Date.parse('2026-12-16T12:00:00Z');
const FRESH = '2026-12-16T11:55:00Z';   // 5 min ago: a current reading
const STALE = '2026-12-16T10:00:00Z';   // 2 h ago: an old reading, full only while its reset is ahead
const WEEK_RESET = '2026-12-23T09:00:00Z';
const PAST_RESET = '2026-12-15T09:00:00Z';

const acct = (provider, extra = {}) => ({
  id: 1, provider, label: provider,
  machines: [{ machine: 'desk', tools: [], state: 'confirmed' }],
  quotas: [],
  ...extra,
});
const quota = (extra = {}) => ({
  scope: '', window: 'week', utilization: 40,
  measured_at: FRESH, resets_at: WEEK_RESET,
  ...extra,
});
const mkLocal = (binding) => ({
  id: 7, type: 'local', billing_tier: 'local', provider: 'ollama', label: 'Ollama',
  installations: [{ tool: 'opencode', accounts: [{ tool_account_id: 7, ...binding }] }],
});

// -- the meter ---------------------------------------------------------------------------

test('providerHasMeter: a row read from the meter counts, a row written after a refusal does not', () => {
  assert.equal(providerHasMeter([acct('opencode', { quotas: [quota({ source: 'connector' })] })]), true);
  // A mixed provider keeps its meter.
  assert.equal(providerHasMeter([acct('opencode', {
    quotas: [quota({ source: 'out_of_credit' }), quota({ source: 'connector' })],
  })]), true);
  // Every row from refusals: no meter.
  assert.equal(providerHasMeter([acct('opencode', { quotas: [quota({ source: 'out_of_credit' })] })]), false);
  // Nothing read at all: no meter either.
  assert.equal(providerHasMeter([acct('opencode')]), false);
  // A legacy row without a source is a real reading.
  assert.equal(providerHasMeter([acct('opencode', { quotas: [quota()] })]), true);
  assert.equal(providerHasMeter(null), false);
});

// -- the rule ----------------------------------------------------------------------------

test('subscriptionAvailable: a full main-scope window still running is not available, an ended one is', () => {
  const fullRunning = acct('anthropic', { quotas: [quota({ utilization: 100 })] });
  const v = subscriptionAvailable({ cs: [fullRunning] }, NOW);
  assert.equal(v.available, false);
  assert.equal(v.excluded, false);   // counts in the total, out of the available share
  assert.equal(v.reason, 'full');

  // The window has ended: available again.
  const fullEnded = acct('anthropic', { quotas: [quota({ utilization: 100, resets_at: PAST_RESET })] });
  assert.equal(subscriptionAvailable({ cs: [fullEnded] }, NOW).available, true);

  // A full secondary scope does not make the subscription unavailable.
  const fullSecondary = acct('anthropic', { quotas: [
    quota({ utilization: 20 }),
    { scope: 'opus', window: 'week', utilization: 100, measured_at: FRESH, resets_at: WEEK_RESET },
  ] });
  assert.equal(subscriptionAvailable({ cs: [fullSecondary] }, NOW).available, true);

  // Any window of the main scope at 100 % stops the subscription, even a short one while
  // the week has room — and an ended short window does not.
  const fullShort = acct('anthropic', { quotas: [
    quota({ window: 'week', utilization: 40 }),
    quota({ window: '5h', utilization: 100 }),
  ] });
  assert.equal(subscriptionAvailable({ cs: [fullShort] }, NOW).available, false);
  const fullShortEnded = acct('anthropic', { quotas: [
    quota({ window: 'week', utilization: 40 }),
    quota({ window: '5h', utilization: 100, resets_at: PAST_RESET }),
  ] });
  assert.equal(subscriptionAvailable({ cs: [fullShortEnded] }, NOW).available, true);

  // An old reading at 100 % stays full while its reset is still ahead: a used share never
  // goes down before the reset (#911 review, real data).
  const oldFull = acct('anthropic', { quotas: [quota({ utilization: 100, measured_at: STALE })] });
  assert.equal(subscriptionAvailable({ cs: [oldFull] }, NOW).available, false);
  assert.equal(subscriptionAvailable({ cs: [oldFull] }, NOW).reason, 'full');
  // A reset that elapsed, or no reset known at all: the window ended or never said when —
  // available, however full the old reading was.
  const oldFullEnded = acct('anthropic', {
    quotas: [quota({ utilization: 100, measured_at: STALE, resets_at: PAST_RESET })],
  });
  assert.equal(subscriptionAvailable({ cs: [oldFullEnded] }, NOW).available, true);
  const oldFullNoReset = acct('anthropic', {
    quotas: [quota({ utilization: 100, measured_at: STALE, resets_at: null })],
  });
  assert.equal(subscriptionAvailable({ cs: [oldFullNoReset] }, NOW).available, true);
  // The same without age: a full reading that never named its reset is available too.
  const freshNoReset = acct('anthropic', { quotas: [quota({ utilization: 100, resets_at: null })] });
  assert.equal(subscriptionAvailable({ cs: [freshNoReset] }, NOW).available, true);
});

test('subscriptionAvailable: a running retry pause is not available, an ended one is', () => {
  const running = acct('xai', { retry_at: '2026-12-16T12:40:00Z' });
  const v = subscriptionAvailable({ cs: [running] }, NOW);
  assert.equal(v.available, false);
  assert.equal(v.excluded, false);
  assert.equal(v.reason, 'retry');
  assert.equal(v.retryUntil, Date.parse('2026-12-16T12:40:00Z'));

  // The pause has ended: available.
  const ended = acct('xai', { retry_at: '2026-12-16T11:30:00Z' });
  assert.equal(subscriptionAvailable({ cs: [ended] }, NOW).available, true);
});

test('subscriptionAvailable: a provider without a meter is available, or in its backoff', () => {
  // Every row written after a refusal: no guessed gauge, no window, available.
  const refused = acct('opencode', { quotas: [quota({ utilization: 100, source: 'out_of_credit' })] });
  const v = subscriptionAvailable({ cs: [refused] }, NOW);
  assert.equal(v.available, true);
  assert.equal(v.noMeter, true);

  // During its backoff it refuses, with the next try.
  const pausing = acct('opencode', {
    quotas: [quota({ utilization: 100, source: 'out_of_credit' })],
    retry_at: '2026-12-16T12:40:00Z',
  });
  const vp = subscriptionAvailable({ cs: [pausing] }, NOW);
  assert.equal(vp.available, false);
  assert.equal(vp.excluded, false);
  assert.equal(vp.reason, 'retry');
});

test('subscriptionAvailable: suspended and unconnected accounts are out of both numbers', () => {
  const suspended = acct('anthropic', { suspended: true, quotas: [quota()] });
  const vs = subscriptionAvailable({ cs: [suspended] }, NOW);
  assert.equal(vs.available, false);
  assert.equal(vs.excluded, true);
  assert.equal(vs.reason, 'suspended');

  // A synthetic account no machine declares anymore.
  const synth = acct('mistral', { machines: [] });
  const vu = subscriptionAvailable({ cs: [synth] }, NOW);
  assert.equal(vu.available, false);
  assert.equal(vu.excluded, true);
  assert.equal(vu.reason, 'unconnected');
});

test('subscriptionAvailable: one available account is enough for a provider carrying several', () => {
  const full = acct('xai', { id: 1, quotas: [quota({ utilization: 100 })] });
  const fresh = acct('xai', { id: 2, quotas: [quota({ utilization: 10 })] });
  assert.equal(subscriptionAvailable({ cs: [full, fresh] }, NOW).available, true);
});

test('subscriptionAvailable: one suspended account never hides a full or paused sibling', () => {
  // One suspended and one full: the provider stays in the total, unavailable, reason full.
  const suspended = acct('xai', { id: 1, suspended: true });
  const full = acct('xai', { id: 2, quotas: [quota({ utilization: 100 })] });
  const v = subscriptionAvailable({ cs: [suspended, full] }, NOW);
  assert.equal(v.available, false);
  assert.equal(v.excluded, false);
  assert.equal(v.reason, 'full');

  // All accounts out: the provider is out of both numbers.
  const offline = mkLocal({ status: 'offline', available: false, available_slots: 0, max_slots: 1 });
  const allOut = subscriptionAvailable({
    cs: [acct('xai', { id: 1, suspended: true }), offline],
  }, NOW);
  assert.equal(allOut.available, false);
  assert.equal(allOut.excluded, true);
});

test('subscriptionAvailable: a local provider answers by its live state, only offline excluded', () => {
  const ready = mkLocal({ available: true, status: 'ready', warm: true, max_slots: 4, available_slots: 3 });
  const cold = mkLocal({ available: true, status: 'ready', warm: false, max_slots: 2, available_slots: 2 });
  const busy = mkLocal({ available: true, status: 'busy', warm: true, max_slots: 4, available_slots: 0 });
  for (const c of [ready, cold, busy]) {
    const v = subscriptionAvailable({ cs: [c] }, NOW);
    assert.equal(v.available, true);
    assert.equal(v.excluded, false);
  }
  const offline = mkLocal({ status: 'offline', available: false, available_slots: 0, max_slots: 1 });
  const vo = subscriptionAvailable({ cs: [offline] }, NOW);
  assert.equal(vo.available, false);
  assert.equal(vo.excluded, true);
  assert.equal(vo.reason, 'offline');
});

// -- the ribbon --------------------------------------------------------------------------

test('bareUnmeasuredEntry: a provider refused out of credit gets the sober entry, not a guessed gauge', () => {
  const refused = [acct('opencode', { quotas: [quota({ utilization: 100, source: 'out_of_credit' })] })];
  const entry = bareUnmeasuredEntry(refused, 'OpenCode Zen', null);
  assert.equal(entry.unmeasured, true);
  assert.equal(entry.unconnected, undefined);
  // A provider with a real meter row keeps its measured entry.
  assert.equal(bareUnmeasuredEntry([acct('opencode', { quotas: [quota({ source: 'connector' })] })], 'OpenCode Zen', null), null);
});

test('ribbonGroupSummary: the group counts available providers and names the excluded ones', () => {
  const items = [
    { name: 'Claude', cs: [acct('anthropic', { quotas: [quota()] })] },
    { name: 'Grok', cs: [acct('xai', { quotas: [quota({ utilization: 100 })] })] },
    { name: 'Zen', cs: [acct('opencode', { quotas: [quota({ utilization: 100, source: 'out_of_credit' })] })] },
    { name: 'Mistral', cs: [acct('mistral', { machines: [] })] },
    { name: 'GLM', cs: [acct('zai', { suspended: true })] },
  ];
  const s = ribbonGroupSummary(items, NOW);
  assert.equal(s.total, 3);            // the suspended and unconnected ones are out of both numbers
  assert.equal(s.availableCount, 2);   // Claude and Zen (refused, no meter, no backoff running)
  assert.deepEqual(s.excluded, [
    { name: 'Mistral', reason: 'unconnected' },
    { name: 'GLM', reason: 'suspended' },
  ]);
});

test('ribbonGroupSummary: the local group says how many are available, an offline one excluded', () => {
  const s = ribbonGroupSummary([
    { name: 'Ollama', cs: [mkLocal({ available: true, status: 'ready', warm: true, max_slots: 4, available_slots: 3 })] },
    { name: 'vLLM', cs: [mkLocal({ status: 'offline', available: false, available_slots: 0, max_slots: 1 })] },
  ], NOW);
  assert.equal(s.total, 1);
  assert.equal(s.availableCount, 1);
  assert.deepEqual(s.excluded, [{ name: 'vLLM', reason: 'offline' }]);
  assert.equal(s.tier, 'open');
});

// -- the Subscriptions card ----------------------------------------------------------------

test('noMeterRestLine: the refused card shows its next try, else "Available", never a gauge', () => {
  setAppLanguage('fr');
  const refused = acct('opencode', {
    quotas: [quota({ utilization: 100, source: 'out_of_credit' })],
    retry_at: '2026-12-16T12:40:00Z',
  });
  const line = noMeterRestLine(refused, NOW);
  assert.equal(line.kind, 'retry');
  assert.equal(line.text, 'refuse, nouvel essai dans 40 min');

  const calm = acct('opencode', { quotas: [quota({ utilization: 100, source: 'out_of_credit' })] });
  assert.deepEqual(noMeterRestLine(calm, NOW), { kind: 'available', text: 'Disponible' });

  // A metered account, a bare one, or a local one keeps its own gauge block.
  assert.equal(noMeterRestLine(acct('anthropic', { quotas: [quota({ source: 'connector' })] }), NOW), null);
  assert.equal(noMeterRestLine(acct('xai'), NOW), null);
  assert.equal(noMeterRestLine(mkLocal({ status: 'offline', available: false, available_slots: 0, max_slots: 1 }), NOW), null);

  setAppLanguage('en');
  assert.equal(noMeterRestLine(refused, NOW).text, 'refusing, next try in 40 min');
  assert.equal(noMeterRestLine(calm, NOW).text, 'Available');
  setAppLanguage('fr');
});

// -- the words and the wiring ---------------------------------------------------------------

test('the #910 keys read in FR and EN, the old group texts are gone', () => {
  for (const k of ['forfaits.group_avail_one', 'forfaits.group_avail_many',
    'forfaits.refusing_retry', 'abonnements.no_meter_available']) {
    assert.ok(DICT.fr[k], `missing FR key: ${k}`);
    assert.ok(DICT.en[k], `missing EN key: ${k}`);
    assert.notEqual(DICT.fr[k], DICT.en[k], `FR and EN alike: ${k}`);
  }
  assert.equal(DICT.fr['forfaits.group_avail_one'], '{n} sur {total} disponible');
  assert.equal(DICT.fr['forfaits.group_avail_many'], '{n} sur {total} disponibles');
  assert.equal(DICT.en['forfaits.group_avail_many'], '{n} of {total} available');
  assert.equal(tn('forfaits.group_avail', 2, { total: 5 }), '2 sur 5 disponibles');
  assert.equal(tn('forfaits.group_avail', 1, { total: 5 }), '1 sur 5 disponible');
  for (const gone of ['forfaits.group_avg', 'forfaits.group_count_one', 'forfaits.group_count_many',
    'forfaits.group_saturated_one', 'forfaits.group_saturated_many', 'forfaits.group_full_one',
    'forfaits.group_full_many', 'forfaits.group_active_plus_one', 'forfaits.group_active_plus_many']) {
    assert.equal(DICT.fr[gone], undefined, `old FR key still there: ${gone}`);
    assert.equal(DICT.en[gone], undefined, `old EN key still there: ${gone}`);
  }
});

test('the ribbon gives a refused provider the sober entry, and the group head the available sentence', () => {
  const plans = readFileSync(STATIC + 'js/plans.js', 'utf8');
  const tiles = readFileSync(STATIC + 'js/plans-tiles.js', 'utf8');
  const popover = readFileSync(STATIC + 'js/plans-popover.js', 'utf8');
  const subs = readFileSync(STATIC + 'js/subscriptions.js', 'utf8');
  // Only a provider with a real meter gets a measured card.
  assert.match(plans, /providerHasMeter\(cs\)\s*\n\s*\? buildProviderModel\(cs, histLast, usage, manualOnlyIds, nowMs\)/);
  // The group head says "N of M available", folded and unfolded alike; the old texts are gone.
  assert.match(tiles, /tn\('forfaits\.group_avail', avail, \{ total \}\)/);
  assert.doesNotMatch(tiles, /group_avg|group_full|group_active_plus|group_saturated|group_count/);
  // The refused provider answers with its state and next try (#911: the one card reads the
  // pure content model), not a guessed gauge.
  assert.match(tiles, /pl-state-word is-\$\{model\.tone\}/);
  assert.match(popover, /tp\('forfaits\.refusing_retry', \{ duree: item\.retry\.duree \|\| '' \}\)/);
  // The Subscriptions card shows the same line.
  assert.match(subs, /noMeterRestLine\(c\)/);
});
