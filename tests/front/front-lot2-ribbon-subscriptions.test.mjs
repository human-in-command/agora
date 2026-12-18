// Unit and regression tests for quota ribbon & subscriptions view upgrade (#657):
// - Header quota ribbon horizontal group folding (Free / Paid / Local), aggregated mini-bar,
//   live usage readout for unmetered free tiers (`usage_24h` + `retry_at` countdown), and
//   primary-pool tint isolation (Google Gemini never tinted red by secondary Claude/GPT).
// - Subscriptions screen redesign: collapsible level matrix, grouped sections (Local / Free /
//   Paid / Manual-Suspended), uniform resting cards with tool icons, closed-card governance
//   badges, 7-day real consumption sparklines, progressive-disclosure side drawer, and
//   graceful fallbacks when backend telemetry fields are absent.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

import {
  PLANS_GROUP_FOLDED_KEY,
  accountLiveUsage,
  bareUnmeasuredEntry,
  compactTokens,
  isUnmeasuredConnected,
  readFoldedGroups,
  retryCountdown,
  ribbonGroupSummary,
  writeFoldedGroups,
} from '../../web/js/plan-metering.js';
import {
  accountHealthBadges,
  accountIconKey,
  accountPlanSubtitle,
  accountPrimaryQuota,
  groupSubscriptionSections,
  mergeQuotaTelemetry,
  sparklinePaths,
  usageSparklineModel,
} from '../../web/js/subscriptions-view-pure.js';
import { DICT, setAppLanguage, tn } from '../../web/js/i18n-pure.js';

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..', '..');
const read = (rel) => readFileSync(path.join(ROOT, rel), 'utf8');
const lineCount = (s) => (s.length === 0 ? 0 : s.split(/\r?\n/).length - (s.endsWith('\n') ? 1 : 0));

function stripCssComments(src) {
  let out = '';
  let i = 0;
  while (i < src.length) {
    const start = src.indexOf('/*', i);
    if (start < 0) { out += src.slice(i); break; }
    out += src.slice(i, start);
    const end = src.indexOf('*/', start + 2);
    if (end < 0) break;
    i = end + 2;
  }
  return out;
}

function memoryStorage() {
  const map = new Map();
  return {
    getItem: (k) => (map.has(k) ? map.get(k) : null),
    setItem: (k, v) => { map.set(k, String(v)); },
  };
}

test('folded ribbon groups persist cleanly and ignore unknown values', () => {
  const store = memoryStorage();
  assert.deepEqual([...readFoldedGroups(store)], []);
  assert.equal(writeFoldedGroups(store, new Set(['free', 'bogus'])), true);
  assert.equal(store.getItem(PLANS_GROUP_FOLDED_KEY), '["free"]');
  assert.deepEqual([...readFoldedGroups(store)], ['free']);
  assert.deepEqual([...readFoldedGroups(null)], []);
});

test('retryCountdown formats future backoff cleanly and returns null when absent or past', () => {
  setAppLanguage('fr');
  const now = Date.parse('2026-12-14T10:00:00Z');
  assert.equal(retryCountdown(null, now), null);
  assert.equal(retryCountdown('2026-12-14T09:55:00Z', now), null);
  const r12 = retryCountdown('2026-12-14T10:12:00Z', now);
  assert.equal(r12.active, true);
  assert.equal(r12.minutes, 12);
  assert.equal(r12.label, '↻ dans 12 min');
  setAppLanguage('en');
  assert.equal(retryCountdown('2026-12-14T10:12:00Z', now).label, '↻ in 12 min');
  // A pause of an hour or more says when the account comes back.
  assert.match(retryCountdown('2026-12-14T12:30:00Z', now).label, /^↻ back around \d\d:\d\d$/);
  setAppLanguage('fr');
  assert.match(retryCountdown('2026-12-14T12:30:00Z', now).label, /^↻ retour vers \d\d:\d\d$/);
  // Past a day, only the duration is true (a monthly limit).
  assert.equal(retryCountdown('2026-12-17T10:00:00Z', now).label, '↻ dans 72 h');
});

test('accountLiveUsage and ribbonGroupSummary aggregate telemetry with graceful fallback', () => {
  const now = Date.parse('2026-12-14T10:00:00Z');
  assert.deepEqual(accountLiveUsage([{ id: 1, provider: 'opencode' }], now), {
    usage24h: null,
    usage7d: null,
    retry: null,
  });
  const live = accountLiveUsage([{
    id: 2,
    provider: 'opencode',
    usage_24h: { tokens: 308000000, requests: 32, sessions: 4 },
    usage_7d: { tokens: 1120000000, requests: 118, sessions: 32, daily: [1, 2, 3, 4, 5, 6, 7] },
    retry_at: '2026-12-14T10:12:00Z',
    retry_attempt: 2,
    retry_reason: 'rate_limited',
  }], now);
  assert.equal(live.usage24h.tokens, 308000000);
  assert.equal(live.usage7d.daily.length, 7);
  assert.equal(live.retry.active, true);
  assert.match(compactTokens(308000000), /308\s*M/);

  // A measured ribbon entry carries its accounts (`cs`); the availability rule reads them.
  const measuredItem = (id, pct, state) => ({
    longPct: pct,
    longState: state,
    cs: [{
      id,
      provider: 'anthropic',
      machines: [{ machine: 'm', tools: [], state: 'confirmed' }],
      quotas: [{ scope: '', window: 'week', utilization: pct,
        measured_at: '2026-12-14T09:55:00Z', resets_at: '2026-12-21T09:00:00Z' }],
    }],
  });
  const summary = ribbonGroupSummary([
    measuredItem(1, 0, 'open'),
    measuredItem(2, 59, 'open'),
    measuredItem(3, 100, 'blocked'),
    { unmeasured: true, usage24h: { tokens: 308000000, requests: 32 } },
  ], now);
  assert.equal(summary.total, 4);
  assert.equal(summary.availableCount, 3);
  assert.deepEqual(summary.excluded, []);
  assert.equal(summary.measuredCount, 3);
  assert.equal(summary.avgPct, 53);
  assert.equal(summary.saturatedCount, 1);
  assert.equal(summary.unmeasuredActiveCount, 1);
  assert.equal(summary.tier, 'warn');

  // All measured accounts saturated, but an active unmetered account keeps the group amber (`warn`), never red (`blocked`).
  const allFullWithActive = ribbonGroupSummary([
    { longPct: 100, longState: 'blocked' },
    { longPct: 100, longState: 'blocked' },
    { longPct: 100, longState: 'blocked' },
    { unmeasured: true, usage24h: { tokens: 203000000, requests: 1695 } },
  ]);
  assert.equal(allFullWithActive.measuredCount, 3);
  assert.equal(allFullWithActive.saturatedCount, 3);
  assert.equal(allFullWithActive.unmeasuredActiveCount, 1);
  assert.equal(allFullWithActive.tier, 'warn');

  // When the unmetered account is paused in `retry_at`, manual-only, or suspended, the group turns red (`blocked`).
  for (const inactiveUnmeasured of [
    { unmeasured: true, retry: { active: true, minutes: 12 } },
    { unmeasured: true, manualOnly: true },
    { unmeasured: true, suspended: true },
  ]) {
    const blocked = ribbonGroupSummary([
      { longPct: 100, longState: 'blocked' },
      { longPct: 100, longState: 'blocked' },
      { longPct: 100, longState: 'blocked' },
      inactiveUnmeasured,
    ]);
    assert.equal(blocked.unmeasuredActiveCount, 0);
    assert.equal(blocked.tier, 'blocked');
  }

  // The group sentence (#910): one rule, the three groups, FR and EN alike.
  setAppLanguage('fr');
  assert.equal(tn('forfaits.group_avail', 2, { total: 5 }), '2 sur 5 disponibles');
  assert.equal(tn('forfaits.group_avail', 1, { total: 5 }), '1 sur 5 disponible');
  setAppLanguage('en');
  assert.equal(tn('forfaits.group_avail', 2, { total: 5 }), '2 of 5 available');
  assert.equal(tn('forfaits.group_avail', 1, { total: 5 }), '1 of 5 available');
  setAppLanguage('fr');
});

test('isUnmeasuredConnected and bareUnmeasuredEntry exclude synthetic unconnected accounts from active counts', () => {
  // Legacy fixtures omitting `machines` stay backward-compatible (connected).
  assert.equal(isUnmeasuredConnected([{ id: 1, provider: 'opencode', quotas: [] }]), true);
  assert.equal(bareUnmeasuredEntry([{ id: 1, provider: 'opencode', quotas: [] }], 'OpenCode Zen').unconnected, undefined);

  // Connected unmeasured account (confirmed or detected, even with quota read_failed) stays connected.
  assert.equal(isUnmeasuredConnected([
    { id: 2, provider: 'opencode', machines: [{ machine: 'host-a', state: 'confirmed', error_code: 'read_failed' }], quotas: [] },
  ]), true);

  // Synthetic unauthenticated account (`machines: []`), excluded machines, or auth_failed -> unconnected.
  const synth = [{ id: 3, provider: 'mistral', billing_tier: 'free', machines: [], quotas: [] }];
  assert.equal(isUnmeasuredConnected(synth), false);
  const synthEntry = bareUnmeasuredEntry(synth, 'Mistral');
  assert.equal(synthEntry.unconnected, true);

  assert.equal(isUnmeasuredConnected([
    { id: 4, provider: 'mistral', machines: [{ machine: 'host-a', state: 'excluded' }], quotas: [] },
  ]), false);
  assert.equal(isUnmeasuredConnected([
    { id: 5, provider: 'mistral', machines: [{ machine: 'host-a', state: 'confirmed', error_code: 'auth_failed' }], quotas: [] },
  ]), false);

  // 3 full measured + 1 connected active + 1 unconnected synthetic -> +1 active (never +2).
  const mixed = ribbonGroupSummary([
    { longPct: 100, longState: 'blocked' },
    { longPct: 100, longState: 'blocked' },
    { longPct: 100, longState: 'blocked' },
    { unmeasured: true, usage24h: { tokens: 203000000, requests: 1695 } },
    synthEntry,
  ]);
  assert.equal(mixed.saturatedCount, 3);
  assert.equal(mixed.unmeasuredActiveCount, 1);
  assert.equal(mixed.tier, 'warn');

  // 3 full measured + ONLY an unconnected synthetic account -> red `blocked`.
  const allBlocked = ribbonGroupSummary([
    { longPct: 100, longState: 'blocked' },
    { longPct: 100, longState: 'blocked' },
    { longPct: 100, longState: 'blocked' },
    synthEntry,
  ]);
  assert.equal(allBlocked.unmeasuredActiveCount, 0);
  assert.equal(allBlocked.tier, 'blocked');

  // Subscriptions closed-card badges show neutral `stale` ("Not connected" / "Non connecté") on unconnected accounts.
  setAppLanguage('fr');
  const badgesFr = accountHealthBadges({
    id: 3, provider: 'mistral', billing_tier: 'free', filling_known: false, machines: [], quotas: [],
  });
  assert.equal(badgesFr.some((b) => b.kind === 'stale' && b.text === 'Non connecté'), true);
  setAppLanguage('en');
  const badgesEn = accountHealthBadges({
    id: 3, provider: 'mistral', billing_tier: 'free', filling_known: false, machines: [], quotas: [],
  });
  assert.equal(badgesEn.some((b) => b.kind === 'stale' && b.text === 'Not connected'), true);
  setAppLanguage('fr');
});

test('no recent Codex session renders a neutral last-observed badge, real failures stay red (#518)', () => {
  const codex = (quotas) => ({
    id: 9, provider: 'openai', billing_tier: 'paid', machines: [], quotas,
    quota_readable: { state: 'no', code: 'no_recent_rate_limit', reason: 'no recent Codex session rate limit reported' },
  });
  // A past measure exists: "observed during the last session", muted `stale` kind, exact cause as title.
  setAppLanguage('fr');
  let badges = accountHealthBadges(codex([{ window: 'week', utilization: 60, measured_at: '2026-12-14T09:00:00Z' }]));
  let b = badges.find((x) => x.kind === 'stale' && x.text === 'observé lors de la dernière session');
  assert.ok(b, 'FR neutral badge present');
  assert.equal(b.title, 'aucune session Codex récente n’a remonté de quota');
  assert.equal(badges.some((x) => x.kind === 'warn' || x.kind === 'err'), false);
  setAppLanguage('en');
  badges = accountHealthBadges(codex([{ window: 'week', utilization: 60, measured_at: '2026-12-14T09:00:00Z' }]));
  b = badges.find((x) => x.kind === 'stale' && x.text === 'observed during the last session');
  assert.ok(b, 'EN neutral badge present');
  assert.equal(b.title, 'no recent Codex session reported a rate limit');
  // No measure at all: the existing "no recent session" text, also neutral.
  setAppLanguage('fr');
  badges = accountHealthBadges(codex([]));
  b = badges.find((x) => x.kind === 'stale' && x.text === 'aucune session récente');
  assert.ok(b, 'FR no-measure neutral badge keeps the existing text');
  // A genuine read failure keeps the red warning badge.
  setAppLanguage('fr');
  badges = accountHealthBadges({
    id: 10, provider: 'openai', billing_tier: 'paid', machines: [], quotas: [],
    quota_readable: { state: 'no', code: 'read_failed', reason: 'boom' },
  });
  assert.equal(badges.some((x) => x.kind === 'warn' && x.text === DICT.fr['abonnements.badge_read_err']), true);
  assert.equal(badges.some((x) => x.kind === 'stale' && x.text === 'observé lors de la dernière session'), false);
  setAppLanguage('fr');
});

test('subscriptions-view-pure isolates primary pool tone (Google Gemini never tinted red by secondary Claude/GPT)', () => {
  const google = {
    id: 10,
    provider: 'google',
    billing_tier: 'paid',
    plan: 'Ultra',
    zdr: 'yes',
    quota_readable: { state: 'yes' },
    quotas: [
      { scope: 'gemini', window: 'week', utilization: 31, measured_at: '2026-12-14T10:00:00Z' },
      { scope: 'claude-gpt', window: 'week', utilization: 100, measured_at: '2026-12-14T10:00:00Z' },
    ],
  };
  const primary = accountPrimaryQuota(google);
  assert.equal(primary.primary.scope, 'gemini');
  assert.equal(primary.pct, 31);
  assert.equal(primary.tier, 'bas');
  assert.equal(primary.secondaryCount, 1);

  // A past-reset window at 100 % is not a full account: neutral tier.
  const past = accountPrimaryQuota({ ...google, quotas: [{ scope: 'gemini', window: 'week', utilization: 100, resets_at: '2026-12-13T10:00:00Z', measured_at: '2026-12-14T10:00:00Z' }] }, Date.parse('2026-12-14T10:00:00Z'));
  assert.equal(past.tier, 'inconnue');
  assert.equal(accountPlanSubtitle({ provider: 'claude', plan: 'max', billing_tier: 'paid', quotas: [{ window: 'week', utilization: 10 }] }), 'Max');
  assert.equal(accountPlanSubtitle({ provider: 'google', plan: 'abonnement', billing_tier: 'paid', quotas: [{ window: 'week', utilization: 10 }] }), 'Payant');

  const badges = accountHealthBadges(google, Date.parse('2026-12-14T10:00:00Z'), primary);
  assert.equal(badges.some((b) => b.kind === 'zdr'), true);
  assert.equal(badges.some((b) => b.kind === 'sec' && b.text.includes('+1')), true);
  assert.equal(badges.some((b) => b.kind === 'err'), false);
});

test('groupSubscriptionSections, icons, subtitles, telemetry merge and sparkline handle all account types', () => {
  const merged = mergeQuotaTelemetry(
    [{ id: 7, provider: 'opencode', billing_tier: 'free', filling_known: false, quotas: [] }],
    [{ id: 7, provider: 'opencode', usage_24h: { tokens: 5000000, requests: 12 }, usage_7d: { tokens: 12000000, sessions: 4, daily: [0, 1, 2, 0, 3, 2, 4] } }],
  );
  assert.equal(merged[0].usage_24h.requests, 12);
  assert.equal(accountIconKey(merged[0]), 'opencode');
  assert.equal(accountIconKey({ provider: 'google' }), 'gemini');
  assert.equal(accountIconKey({ provider: 'openai' }), 'codex');

  const spark = usageSparklineModel(merged[0], null);
  assert.equal(spark.idle, false);
  assert.equal(spark.paths.flat, false);
  assert.ok(spark.paths.dLine.startsWith('M'));
  assert.equal(sparklinePaths([0, 0, 0]).flat, true);

  setAppLanguage('fr');
  assert.equal(accountPlanSubtitle({ provider: 'openai', plan: 'free', billing_tier: 'free', quotas: [{ window: 'month', utilization: 59 }] }), 'Gratuit');

  const sections = groupSubscriptionSections([
    { id: 1, type: 'local', billing_tier: 'local' },
    { id: 2, provider: 'openai', billing_tier: 'free', quotas: [{ window: 'month', utilization: 59 }] },
    { id: 3, provider: 'google', billing_tier: 'paid', quotas: [{ window: 'week', utilization: 31 }] },
    { id: 4, provider: 'anthropic', billing_tier: 'paid', suspended: true },
    { id: 5, provider: 'mistral', billing_tier: 'paid', manual_only: true },
  ]);
  assert.deepEqual(sections.local.map((a) => a.id), [1]);
  assert.deepEqual(sections.free.map((a) => a.id), [2]);
  assert.deepEqual(sections.paid.map((a) => a.id), [3]);
  assert.deepEqual(sections.inactive.map((a) => a.id), [4, 5]);
});

test('all Lot 2 JS/CSS modules meet caps, sw.js/index.html registration, acyclic imports, and token-only CSS', () => {
  const jsMods = [
    'plan-metering-ribbon-pure.js',
    'plan-metering.js',
    'plans-shared.js',
    'plans-tiles.js',
    'plans.js',
    'subscriptions-view-pure.js',
    'subscriptions-drawer.js',
    'subscriptions.js',
  ];
  const sw = read('web/pwa/sw.js');
  for (const mod of jsMods) {
    const src = read(path.join('web', 'js', mod));
    assert.ok(lineCount(src) <= 600, `web/js/${mod} exceeds 600 lines (${lineCount(src)})`);
    assert.ok(sw.includes(`'${mod}'`), `web/pwa/sw.js missing '${mod}'`);
    assert.doesNotMatch(src, /\.(?:innerHTML|outerHTML|insertAdjacentHTML)\b/, `${mod} must not inject raw HTML`);
  }
  assert.doesNotMatch(read('web/js/subscriptions-drawer.js'), /from\s+['"]\.\/subscriptions\.js['"]/);
  assert.doesNotMatch(read('web/js/subscriptions-view-pure.js'), /from\s+['"]\.\/subscriptions(?:-drawer)?\.js['"]/);

  const html = read('web/index.html');
  const noHardcodedColor = /#[0-9a-f]{3,8}\b|\b(?:rgba?|hsla?)\(\s*[\d.]/i;
  for (const css of ['plans-header.css', 'subscriptions.css', 'subscriptions-drawer.css']) {
    const src = read(path.join('web', 'css', css));
    assert.ok(lineCount(src) <= 500, `web/css/${css} exceeds 500 lines (${lineCount(src)})`);
    assert.ok(html.includes(`/static/css/${css}`), `web/index.html missing ${css}`);
    assert.doesNotMatch(stripCssComments(src), noHardcodedColor, `web/css/${css} must use theme tokens only`);
  }

  for (const key of ['forfaits.group_fold', 'forfaits.group_unfold', 'forfaits.retry_in',
    'forfaits.group_avail_one', 'forfaits.group_avail_many',
    'forfaits.refusing_retry', 'abonnements.no_meter_available',
    'forfaits.unconnected_tag', 'forfaits.unconnected_tip',
    'abonnements.sec_local', 'abonnements.sec_inactive', 'abonnements.drawer_aria']) {
    assert.ok(DICT.fr[key], `missing FR key ${key}`);
    assert.ok(DICT.en[key], `missing EN key ${key}`);
  }
});
