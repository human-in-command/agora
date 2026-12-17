/*
 * Odea v2 — subscriptions-view-pure.js:
 * Pure DOM-free view helpers for the Subscriptions screen: collapsible preference storage,
 * quota telemetry merge (`usage_24h`, `usage_7d`, `retry_at`), billing-section grouping
 * (`local` / `free` / `paid` / `inactive`), tool-icon resolution, primary-pool quota
 * partitioning (secondary pools never tint the card), closed-card governance badges, the
 * no-meter resting line of a provider refused out of credit (#910), and 7-day real
 * consumption sparkline SVG paths.
 *
 * Native ES module, DOM-free pure logic, no build tool.
 */

import { tn, tp } from './i18n-pure.js';
import { formatInteger } from './formats-pure.js';
import { accountArbitrationMode, isLocalAccount, quotaLevelTier } from './account-quota-pure.js';
import { machineReadFailed, quotaUnmeasured } from './machines-pure.js';
import { groupByScope, isNoRecentRateLimit, localizeCause, quotaPercent, scopeLabel, shortCause } from './plan-metering-core-pure.js';
import {
  accountLiveUsage,
  compactTokens,
  partitionProviderQuotas,
  providerBillingTier,
} from './plan-metering-ribbon-pure.js';
import { isUnmeasuredConnected, providerHasMeter, subscriptionAvailable } from './subscription-availability-pure.js';
// @ts-check

/**
 * A subscription account row of the Subscriptions screen.
 * @typedef {import('./account-quota-pure.js').SubscriptionAccount} SubscriptionAccount
 */

/**
 * One quota account of GET /api/v3/ui/quotas, for the telemetry merge.
 * @typedef {object} QuotaTelemetryAccount
 * @property {number|null} [id]
 * @property {string} [provider]
 * @property {string|null} [retry_at]
 * @property {number|null} [retry_attempt]
 * @property {string|null} [retry_reason]
 * @property {{tokens?: number, sessions?: number, requests?: number}|null} [usage_24h]
 * @property {{tokens?: number, sessions?: number, requests?: number, daily?: number[]}|null} [usage_7d]
 */

/**
 * The panel view, for the filling-history fallback of the sparkline.
 * @typedef {import('./levels-panel-pure.js').LevelsPanelView} LevelsPanelView
 */

/**
 * The primary quota view of a resting card.
 * @typedef {object} PrimaryQuotaInfo
 * @property {object|null} primary
 * @property {object|null} primaryGroup
 * @property {Array.<{scope?: string, quotas?: object[]}>} secondaryPools
 * @property {number} secondaryCount
 * @property {number|null} pct
 * @property {string} tier
 */

import { accountFilling } from './levels-panel-pure.js';

export const SUBS_MATRIX_OPEN_KEY = 'odea.subs.matrix.open';
export const SUBS_INACTIVE_OPEN_KEY = 'odea.subs.inactive.open';

const PROVIDER_ICON = {
  google: 'gemini',
  gemini: 'gemini',
  openai: 'codex',
  codex: 'codex',
  anthropic: 'claude-code',
  claude: 'claude-code',
  cursor: 'cursor',
  zai: 'zcode',
  zcode: 'zcode',
  opencode: 'opencode',
  mistral: 'vibe',
  vibe: 'vibe',
  xai: 'grok',
  grok: 'grok',
};

const KNOWN_TOOL_ICONS = new Set([
  'claude-code', 'claude-desktop', 'cursor', 'cursor-agent', 'cursor-ide',
  'zcode', 'codex', 'gemini', 'opencode', 'pi', 'dsh', 'vibe', 'grok',
]);

/** Reads a boolean UI preference from storage (returns `fallback` on missing/error). */
/**
 * @param {Storage|null|undefined} storage
 * @param {string} key
 * @param {boolean} [fallback]
 * @returns {boolean}
 */
export function readBoolPref(storage, key, fallback = false) {
  if (!storage || typeof storage.getItem !== 'function') return fallback;
  try {
    const v = storage.getItem(key);
    if (v === '1') return true;
    if (v === '0') return false;
  } catch (e) { /* ignore storage errors */ }
  return fallback;
}

/** Persists a boolean UI preference in storage. */
/**
 * @param {Storage|null|undefined} storage
 * @param {string} key
 * @param {boolean} value
 * @returns {boolean}
 */
export function writeBoolPref(storage, key, value) {
  if (!storage || typeof storage.setItem !== 'function') return false;
  try {
    storage.setItem(key, value ? '1' : '0');
    return true;
  } catch (e) {
    return false;
  }
}

/**
 * Merges optional live quota telemetry (`retry_at`, `retry_attempt`, `retry_reason`,
 * `usage_24h`, `usage_7d`) returned by `GET /api/v3/ui/quotas` onto subscription account
 * rows without mutating inputs. Gracefully passes accounts through unchanged if absent.
 */
/**
 * @param {SubscriptionAccount[]|null|undefined} accounts
 * @param {QuotaTelemetryAccount[]|null} quotaAccounts
 * @returns {SubscriptionAccount[]}
 */
export function mergeQuotaTelemetry(accounts, quotaAccounts) {
  const list = Array.isArray(accounts) ? accounts : [];
  if (!Array.isArray(quotaAccounts) || !quotaAccounts.length) return list;
  const byId = new Map();
  const byProvider = new Map();
  for (const q of quotaAccounts) {
    if (!q) continue;
    if (q.id != null) byId.set(q.id, q);
    if (q.provider && !byProvider.has(q.provider)) byProvider.set(q.provider, q);
  }
  return list.map((acc) => {
    if (!acc) return acc;
    const src = (acc.id != null && byId.get(acc.id)) || byProvider.get(acc.provider);
    if (!src) return acc;
    return {
      ...acc,
      retry_at: acc.retry_at ?? src.retry_at ?? null,
      retry_attempt: acc.retry_attempt ?? src.retry_attempt ?? 0,
      retry_reason: acc.retry_reason ?? src.retry_reason ?? null,
      usage_24h: acc.usage_24h ?? src.usage_24h ?? null,
      usage_7d: acc.usage_7d ?? src.usage_7d ?? null,
    };
  });
}

/**
 * Splits ordered subscription accounts into four visual sections matching the ribbon:
 * `local`, `free`, `paid`, and `inactive` (manual-only or suspended accounts).
 */
/**
 * @param {SubscriptionAccount[]|null} accounts
 * @returns {{local: SubscriptionAccount[], free: SubscriptionAccount[], paid: SubscriptionAccount[], inactive: SubscriptionAccount[]}}
 */
export function groupSubscriptionSections(accounts) {
  const out = { local: [], free: [], paid: [], inactive: [] };
  for (const c of accounts || []) {
    if (!c) continue;
    const mode = accountArbitrationMode(c);
    if (c.suspended === true || mode === 'suspended' || c.manual_only === true) {
      out.inactive.push(c);
      continue;
    }
    const tier = providerBillingTier([c]);
    if (tier === 'local') out.local.push(c);
    else if (tier === 'free') out.free.push(c);
    else out.paid.push(c);
  }
  return out;
}

/** Resolves the `tool-icons.js` identifier for an account (`''` falls back to ring icon). */
/** @param {SubscriptionAccount|null|undefined} c @returns {string} */
export function accountIconKey(c) {
  if (!c) return '';
  const pref = String(c.preferred_tool || '').trim().toLowerCase();
  if (KNOWN_TOOL_ICONS.has(pref)) return pref;
  for (const m of c.machines || []) {
    for (const t of m.tools || []) {
      const key = String(t || '').trim().toLowerCase();
      if (KNOWN_TOOL_ICONS.has(key)) return key;
    }
  }
  const prov = String(c.provider || '').trim().toLowerCase();
  return PROVIDER_ICON[prov] || '';
}

/** Single concise plan/billing subtitle with no duplicated "free · abonnement" + "Gratuit". */
/** @param {SubscriptionAccount|null|undefined} c @returns {string} */
export function accountPlanSubtitle(c) {
  if (!c) return '';
  const local = isLocalAccount(c);
  const unmeasured = quotaUnmeasured(c);
  const tier = providerBillingTier([c]);
  const plan = String(c.plan || '').trim();
  const planIsFreeWord = /^(?:free|gratuit|trial|essai)$/i.test(plan);
  const planIsGenericWord = /^(?:abonnement|abonnements|subscription|subscriptions)$/i.test(plan);
  if (local) return tp('abonnements.type_local');
  if (tier === 'free' && unmeasured) return tp('abonnements.unmeasured_free_plan');
  if (tier === 'free') return c.type === 'api' ? `${tp('abonnements.tier_free')} · API` : tp('abonnements.tier_free');
  if (plan && !planIsFreeWord && !planIsGenericWord) return plan.charAt(0).toUpperCase() + plan.slice(1);
  return c.type === 'api' ? 'API' : tp('abonnements.tier_paid');
}

/**
 * Extracts the primary quota window and secondary pools of an account. Only the primary
 * window drives the resting card's gauge and tone — secondary pools never tint the card.
 */
/**
 * @param {SubscriptionAccount|null|undefined} c
 * @param {number} [nowMs]
 * @returns {PrimaryQuotaInfo}
 */
export function accountPrimaryQuota(c, nowMs = Date.now()) {
  const quotas = (c && Array.isArray(c.quotas)) ? c.quotas : [];
  if (!quotas.length) {
    return { primary: null, primaryGroup: null, secondaryPools: [], secondaryCount: 0, pct: null, tier: 'inconnue' };
  }
  const groups = groupByScope(quotas);
  const part = partitionProviderQuotas(groups, c.primary_scope ?? null);
  const primary = part.longWindow || quotas[0];
  const pct = primary && primary.unit !== 'amount' ? quotaPercent(primary) : null;
  // A window whose reset has passed is not a full account: neutral tone, never red.
  const past = !!(primary && primary.resets_at && Number.isFinite(Date.parse(primary.resets_at)) && Date.parse(primary.resets_at) <= nowMs);
  const tier = past || pct == null ? 'inconnue' : quotaLevelTier(pct);
  return {
    primary,
    primaryGroup: part.primaryGroup,
    secondaryPools: part.secondaryPools,
    secondaryCount: part.secondaryPools.length,
    pct,
    tier,
  };
}

/**
 * The resting-card line of an account whose quota rows all come from refusals (#910): no
 * meter, so no guessed percentage nor window — the backoff while it runs, "Not connected"
 * when no machine declares it, else "Available". Null for every other account, whose gauge
 * block keeps its own reading.
 * @param {SubscriptionAccount|null|undefined} c
 * @param {number} [nowMs]
 * @returns {{kind: string, text: string}|null}
 */
export function noMeterRestLine(c, nowMs = Date.now()) {
  if (!c || c.suspended === true || isLocalAccount(c)) return null;
  const quotas = Array.isArray(c.quotas) ? c.quotas : [];
  if (!quotas.length || providerHasMeter([c])) return null;
  const verdict = subscriptionAvailable({ cs: [c] }, nowMs);
  if (verdict.reason === 'unconnected') {
    return { kind: 'stale', text: tp('forfaits.unconnected_tag') };
  }
  if (verdict.reason === 'retry') {
    const live = accountLiveUsage(c, nowMs);
    return { kind: 'retry', text: tp('forfaits.refusing_retry', { duree: live.retry ? live.retry.duree : '' }) };
  }
  return { kind: 'available', text: tp('abonnements.no_meter_available') };
}

/**
 * Governance, health, retry cooldown, and secondary-pool badges visible on a resting card
 * (so ZDR, Supervised, failure alerts, and secondary pools never hide behind a closed drawer).
 */
/**
 * @param {SubscriptionAccount|null|undefined} c
 * @param {number} [nowMs]
 * @param {PrimaryQuotaInfo|null} [primaryInfo]
 * @returns {Array.<{kind: string, text: string, title?: string}>}
 */
export function accountHealthBadges(c, nowMs = Date.now(), primaryInfo = null) {
  const badges = [];
  if (!c) return badges;
  if (c.zdr === 'yes') {
    badges.push({ kind: 'zdr', text: tp('abonnements.badge_zdr') });
  } else {
    badges.push({ kind: 'non-zdr', text: tp('abonnements.badge_non_zdr') });
  }
  if (c.supervised === true) {
    badges.push({ kind: 'supervised', text: tp('abonnements.badge_supervised') });
  }
  const live = accountLiveUsage(c, nowMs);
  if (live.retry && live.retry.active) {
    badges.push({ kind: 'retry', text: live.retry.label, title: live.retry.reason || live.retry.label });
  }
  const local = isLocalAccount(c);
  const unmeasured = quotaUnmeasured(c);
  const readable = c.quota_readable && c.quota_readable.state === 'yes';
  const failedMachine = (c.machines || []).find(machineReadFailed);
  if (!local && !unmeasured && !readable) {
    const code = c.quota_readable && (c.quota_readable.code || (c.quota_readable.reason ? 'read_failed' : null));
    const reason = localizeCause(code) || tp('machines.reason_unknown');
    if (isNoRecentRateLimit(code)) {
      // No recent Codex session is not a failure (#518): a neutral badge, the exact
      // cause as title; "observed during the last session" only when a past measure
      // exists, the existing "no recent session" text otherwise.
      const hasPast = (c.quotas || []).length > 0;
      badges.push({
        kind: 'stale',
        text: hasPast ? tp('forfaits.cause_codex_no_recent_observed_short') : shortCause(code),
        title: reason,
      });
    } else {
      badges.push({ kind: 'warn', text: tp('abonnements.badge_read_err'), title: reason });
    }
  } else if (failedMachine) {
    badges.push({
      kind: 'err',
      text: `${failedMachine.machine}${tp('machines.poste_failed')}`,
      title: localizeCause(failedMachine.error_code || 'read_failed') || tp('machines.poste_failed'),
    });
  } else if (!local && unmeasured && !isUnmeasuredConnected(c)) {
    badges.push({
      kind: 'stale',
      text: tp('forfaits.unconnected_tag'),
      title: tp('forfaits.unconnected_tip'),
    });
  }
  const info = primaryInfo || accountPrimaryQuota(c);
  if (info.secondaryCount > 0) {
    const firstSec = info.secondaryPools[0];
    const secLabel = firstSec && firstSec.scope ? scopeLabel(firstSec.scope, { short: true }) : '';
    const secQuota = firstSec && firstSec.quotas && firstSec.quotas[0];
    const secPct = secQuota && secQuota.unit !== 'amount' ? quotaPercent(secQuota) : null;
    const baseText = tn('abonnements.badge_pool_more', info.secondaryCount);
    const detail = secLabel && secPct != null ? ` · ${secLabel} ${Math.round(secPct)} %` : '';
    badges.push({ kind: 'sec', text: `${baseText}${detail}` });
  }
  return badges;
}

/** Builds normalized SVG line/area path coordinates for a compact 7-day mini-sparkline. */
/**
 * @param {number[]|null|undefined} values
 * @param {number} [width]
 * @param {number} [height]
 * @returns {{flat: boolean, dLine: string, dArea: string}|null}
 */
export function sparklinePaths(values, width = 100, height = 22) {
  const nums = (values || []).map((v) => (Number.isFinite(Number(v)) ? Math.max(0, Number(v)) : 0));
  if (nums.length < 2) return null;
  const max = Math.max(...nums);
  if (max <= 0) return { flat: true, dLine: `M2,${height - 3} L${width - 2},${height - 3}`, dArea: '' };
  const padX = 2;
  const topY = 3;
  const botY = height - 3;
  const spanX = width - padX * 2;
  const spanY = botY - topY;
  const pts = nums.map((v, i) => {
    const x = Math.round((padX + (i / (nums.length - 1)) * spanX) * 10) / 10;
    const y = Math.round((botY - (v / max) * spanY) * 10) / 10;
    return [x, y];
  });
  const dLine = pts.map(([x, y], i) => `${i ? 'L' : 'M'}${x},${y}`).join(' ');
  const dArea = `${dLine} L${pts[pts.length - 1][0]},${botY} L${pts[0][0]},${botY} Z`;
  return { flat: false, dLine, dArea };
}

/**
 * Builds the 7-day real consumption sparkline & summary for any resting card (works for
 * metered plans, local backends, and unmetered free plans such as OpenCode Zen). Gracefully
 * falls back to 7-day filling history when `usage_7d` is absent.
 */
/**
 * @param {SubscriptionAccount|null|undefined} c
 * @param {LevelsPanelView|null|undefined} view
 * @returns {{label: string, summary: string, idle: boolean, paths: {flat: boolean, dLine: string, dArea: string}|null}}
 */
export function usageSparklineModel(c, view) {
  const u7 = c && c.usage_7d;
  if (u7 && typeof u7 === 'object') {
    const tokens = Number(u7.tokens) || 0;
    const sessions = Number(u7.sessions) || 0;
    const requests = Number(u7.requests) || 0;
    const active = tokens > 0 || sessions > 0 || requests > 0;
    const series = Array.isArray(u7.daily) && u7.daily.length >= 2 ? u7.daily : null;
    const paths = series ? sparklinePaths(series) : null;
    const tokText = tokens > 0 ? compactTokens(tokens) : '0 tok';
    const summary = !active
      ? tp('abonnements.usage_7d_idle')
      : sessions > 0
        ? tp('abonnements.usage_7d_summary', { tokens: tokText, sessions: formatInteger(sessions) })
        : `${tokText} · ${formatInteger(requests)} req`;
    return {
      label: tp('abonnements.usage_7d_label'),
      summary,
      idle: !active,
      paths,
    };
  }
  const fill = view && c ? accountFilling(view, c.id, c.provider) : null;
  if (fill && Array.isArray(fill.history) && fill.history.length >= 2) {
    const paths = sparklinePaths(fill.history);
    const hasSignal = fill.history.some((v) => Number(v) > 0);
    return {
      label: tp('abonnements.filling'),
      summary: fill.filling != null ? `${Math.round(fill.filling)} %${fill.trend ? ` ${fill.trend}` : ''}` : '—',
      idle: !hasSignal,
      paths,
    };
  }
  return {
    label: tp('abonnements.usage_7d_label'),
    summary: tp('abonnements.usage_7d_idle'),
    idle: true,
    paths: { flat: true, dLine: 'M2,19 L98,19', dArea: '' },
  };
}
