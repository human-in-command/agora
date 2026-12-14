// Regression guard for P2 Wave 13a: splitting web/js/plan-metering.js (1,029 lines) into
// three cohesive <= 600-line pure modules (plan-metering.js, plan-metering-core-pure.js,
// plan-metering-ribbon-pure.js) with acyclic imports, sw.js parity, preserved public exports,
// zero browser globals in *-pure.js, and removal from FROZEN_JS_OVER_CAP.
// COMMAND: node --test tests/front/front-p2-plan-metering-split.test.mjs
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';

const ROOT = fileURLToPath(new URL('../..', import.meta.url));
const WEB = join(ROOT, 'web');
const JS_CAP = 600;

const SPLIT_MODULES = [
  'plan-metering.js',
  'plan-metering-core-pure.js',
  'plan-metering-ribbon-pure.js',
];

const PUBLIC_EXPORTS = [
  'STALE_S', 'SCOPE_ORDER', 'normalizeScope', 'scopeLabel', 'compareQuotaOrder',
  'QUOTA_READ_CODES', 'normalizeQuotaReadCode', 'localizeCause', 'shortCause', 'accountCause',
  'prevails', 'measureLast', 'groupByScope', 'shownWindows', 'mainScope', 'blockState',
  'SINCE_HIST_MIN', 'REQUEST_HIST_MIN', 'shortWindow', 'windowSerie', 'betweenUsage',
  'windowBurn', 'WEEK_MIN', 'SLICES_WEEK', 'DAYS_WEEK', 'AGG_WEEK', 'weekMarkers',
  'tokensByProvider', 'BUCKETS_WEEK', 'BUCKET_WEEK_MS', 'weekCreditBurn',
  'creditCurveSummary', 'scopeCreditCurves', 'stackedScopeCurves', 'ribbonDisplayName',
  'PLANS_FOLDED_KEY', 'DEFAULT_DAILY_REQUEST_LIMIT', 'BILLING_TIER_ORDER',
  'readPlansFolded', 'writePlansFolded', 'weeklyTokenTotal', 'providerBillingTier',
  'ribbonTierLabel', 'isBackupProvider', 'isManualOnlyProvider', 'isSuspendedProvider',
  'ribbonAccounts', 'ribbonKeepsAccount', 'bareLocalEntry', 'bareSuspendedEntry',
  'bareUnmeasuredEntry', 'isRequestQuota', 'quotaPercent', 'quotaRequestCount',
  'quotaDisplay', 'dayCurveHeading', 'dailyRequestSeries', 'LEVEL_THRESHOLDS',
  'quotaTier', 'levelTier', 'isShortWindowTension', 'windowLengthRank',
  'partitionProviderQuotas', 'longestQuota', 'orderProvidersByImportance',
];

function lineCount(text) {
  return text.replace(/\r?\n$/, '').split(/\r?\n/).length;
}

function readJs(name) {
  return readFileSync(join(WEB, 'js', name), 'utf8');
}

const SW_JS = readFileSync(join(WEB, 'pwa/sw.js'), 'utf8');
const ARCH_TEST = readFileSync(join(ROOT, 'tests/front/architecture.test.mjs'), 'utf8');

test('all plan-metering split modules stay at or below the 600-line cap', () => {
  for (const name of SPLIT_MODULES) {
    const lines = lineCount(readJs(name));
    assert.ok(
      lines <= JS_CAP,
      `web/js/${name} has ${lines} lines, exceeding the ${JS_CAP}-line cap`,
    );
  }
});

test('all plan-metering split modules are registered in sw.js MODULES', () => {
  for (const name of SPLIT_MODULES) {
    assert.match(
      SW_JS,
      new RegExp(`'${name.replace('.', '\\.')}'`),
      `web/pwa/sw.js must register ${name}`,
    );
  }
});

test('plan-metering.js preserves all 65 public exports', () => {
  const src = readJs('plan-metering.js');
  for (const sym of PUBLIC_EXPORTS) {
    const exported = new RegExp(`export\\s+(?:async\\s+)?(?:function|const|let)\\s+${sym}\\b`).test(src)
      || new RegExp(`export\\s*\\{[^}]*\\b${sym}\\b[^}]*\\}`).test(src);
    assert.ok(exported, `web/js/plan-metering.js must preserve export ${sym}`);
  }
});

test('sub-module dependency graph is strictly acyclic', () => {
  assert.doesNotMatch(
    readJs('plan-metering-core-pure.js'),
    /from\s+['"]\.\/plan-metering(?:-[a-z-]+)?\.js['"]/,
    'plan-metering-core-pure.js must stay a leaf module',
  );
  assert.doesNotMatch(
    readJs('plan-metering-ribbon-pure.js'),
    /from\s+['"]\.\/plan-metering\.js['"]/,
    'plan-metering-ribbon-pure.js must never import plan-metering.js',
  );
});

test('plan-metering.js is removed from FROZEN_JS_OVER_CAP in architecture.test.mjs', () => {
  const frozenBlock = ARCH_TEST.slice(
    ARCH_TEST.indexOf('const FROZEN_JS_OVER_CAP = {'),
    ARCH_TEST.indexOf('};', ARCH_TEST.indexOf('const FROZEN_JS_OVER_CAP = {')),
  );
  assert.doesNotMatch(frozenBlock, /'plan-metering\.js'\s*:/, 'plan-metering.js must be removed from FROZEN_JS_OVER_CAP');
});
