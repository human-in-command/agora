// @ts-check
/*
 * Odea v2 — plan-metering-ribbon-pure.js:
 * Pure header-ribbon logic: billing tier classification, fold persistence, bare provider
 * entries (local / suspended / unmeasured), daily request series, dual-track quota
 * partitioning (`partitionProviderQuotas`), longest-window selection, and importance ordering.
 *
 * Native ES module, DOM-free pure logic, no build tool.
 */

import { tp } from './i18n-pure.js';
import { formatDecimal, formatInteger, formatPercent } from './formats-pure.js';
import { localAccountStatus } from './subscription-models-pure.js';
import { canonicalAccountName, filterOrphanAccounts, isLocalAccount } from './account-quota-pure.js';
import { isUnmeasuredConnected, providerHasMeter, subscriptionAvailable } from './subscription-availability-pure.js';
import {
  DEFAULT_DAILY_REQUEST_LIMIT,
  normalizeScope,
  parseIsoTime,
  quotaOrderValue,
  quotaRequestCount,
  scopeRank,
  windowLengthRank,
} from './plan-metering-core-pure.js';

export const PLANS_FOLDED_KEY = 'odea.plans.folded';
export const PLANS_GROUP_FOLDED_KEY = 'odea.plans.groups.folded';
const FREE_PLAN_RE = /^(?:free|trial|gratuit|essai)$/i;
export const BILLING_TIER_ORDER = Object.freeze(['local', 'free', 'paid']);
const BILLING_TIER_GROUP = { local: 0, free: 1, paid: 2 };
const BILLING_TIER_KEY = {
  local: 'forfaits.tier_local',
  free: 'forfaits.tier_free',
  paid: 'forfaits.tier_paid',
};
const LOCAL_STATE_TIER = { ready: 'open', cold: 'warm', busy: 'warn', offline: 'stale' };
const LOCAL_STATE_RANK = { ready: 0, cold: 1, busy: 2, offline: 3 };

/** Display name for the header ribbon. */
export function ribbonDisplayName(c, all = []) {
  return canonicalAccountName(c, all);
}

/**
 * Reads the persisted collapsed state of the header quota ribbon from storage.
 * Returns false on missing or unreadable storage.
 */
export function readPlansFolded(storage) {
  if (!storage || typeof storage.getItem !== 'function') return false;
  try {
    return storage.getItem(PLANS_FOLDED_KEY) === '1';
  } catch (e) {
    return false;
  }
}

/**
 * Persists the collapsed state of the header quota ribbon on the current device.
 * Returns true if written, false if storage is unavailable or refuses writes.
 */
export function writePlansFolded(storage, folded) {
  if (!storage || typeof storage.setItem !== 'function') return false;
  try {
    storage.setItem(PLANS_FOLDED_KEY, folded ? '1' : '0');
    return true;
  } catch (e) {
    return false;
  }
}

/**
 * Reads the persisted set of horizontally collapsed ribbon tier groups (`'local'`, `'free'`,
 * `'paid'`) from storage. Returns an empty Set on missing or invalid storage.
 */
export function readFoldedGroups(storage) {
  const out = new Set();
  if (!storage || typeof storage.getItem !== 'function') return out;
  try {
    const raw = storage.getItem(PLANS_GROUP_FOLDED_KEY);
    if (!raw) return out;
    const list = JSON.parse(raw);
    if (!Array.isArray(list)) return out;
    for (const item of list) {
      const k = String(item || '').trim().toLowerCase();
      if (BILLING_TIER_ORDER.includes(k)) out.add(k);
    }
  } catch (e) { /* ignore malformed storage */ }
  return out;
}

/** Persists the horizontally collapsed ribbon tier groups (`Set` or array). */
export function writeFoldedGroups(storage, groups) {
  if (!storage || typeof storage.setItem !== 'function') return false;
  try {
    const clean = [...(groups || [])]
      .map((k) => String(k || '').trim().toLowerCase())
      .filter((k) => BILLING_TIER_ORDER.includes(k))
      .sort();
    storage.setItem(PLANS_GROUP_FOLDED_KEY, JSON.stringify([...new Set(clean)]));
    return true;
  } catch (e) {
    return false;
  }
}

/** Formats a token volume compactly for ribbon tiles and subscription cards (e.g. `308 M`). */
export function compactTokens(n) {
  const v = Number(n);
  if (!Number.isFinite(v) || v <= 0) return '0';
  if (v >= 1e9) return `${formatDecimal(v / 1e9, v >= 10e9 ? 1 : 2)} Md`;
  if (v >= 1e6) return `${formatDecimal(v / 1e6, v >= 100e6 ? 0 : 1)} M`;
  if (v >= 1e3) return `${formatDecimal(v / 1e3, v >= 100e3 ? 0 : 1)} k`;
  return formatInteger(Math.round(v));
}

/**
 * Formats an active post-failure backoff (`retry_at` in RFC3339) as a compact countdown
 * (`↻ dans 12 min` / `↻ in 12 min`), or null when absent or already elapsed. `duree` carries
 * the bare duration, for callers phrasing the backoff themselves (#910).
 */
export function retryCountdown(retryAt, nowMs = Date.now()) {
  const target = parseIsoTime(retryAt);
  if (target == null || target <= nowMs) return null;
  const remainingMs = target - nowMs;
  const mins = Math.max(1, Math.ceil(remainingMs / 60000));
  const duree = mins >= 60
    ? `${Math.floor(mins / 60)} h${mins % 60 ? ` ${mins % 60}` : ''}`
    : `${mins} min`;
  // A pause of hours (a usage limit) says when the account comes back; beyond a day
  // the hour alone would mislead, so the duration stays.
  const pad = (n) => String(n).padStart(2, '0');
  const at = new Date(target);
  const heure = `${pad(at.getHours())}:${pad(at.getMinutes())}`;
  return {
    active: true,
    remainingMs,
    minutes: mins,
    duree,
    label: mins >= 60 && mins <= 24 * 60 ? tp('forfaits.retry_around', { heure }) : tp('forfaits.retry_in', { duree }),
  };
}

function sumUsageObj(accounts, field) {
  let found = false;
  let tokens = 0;
  let input = 0;
  let output = 0;
  let cacheRead = 0;
  let cacheWrite = 0;
  let requests = 0;
  let sessions = 0;
  let daily = null;
  for (const c of accounts) {
    const u = c && c[field];
    if (!u || typeof u !== 'object') continue;
    found = true;
    tokens += Number(u.tokens) || 0;
    input += Number(u.input) || 0;
    output += Number(u.output) || 0;
    cacheRead += Number(u.cache_read) || 0;
    cacheWrite += Number(u.cache_write) || 0;
    requests += Number(u.requests) || 0;
    sessions += Number(u.sessions) || 0;
    if (Array.isArray(u.daily) && u.daily.length) {
      if (!daily) daily = new Array(u.daily.length).fill(0);
      for (let i = 0; i < Math.min(daily.length, u.daily.length); i++) {
        daily[i] += Number(u.daily[i]) || 0;
      }
    }
  }
  if (!found) return null;
  return {
    tokens,
    input,
    output,
    cache_read: cacheRead,
    cache_write: cacheWrite,
    requests,
    sessions,
    ...(daily ? { daily } : {}),
  };
}

/**
 * Extracts live 24h/7d usage telemetry and any active backoff cooldown from one account or
 * a provider's account list. Gracefully returns null fields when backend telemetry is absent.
 */
export function accountLiveUsage(csOrAccount, nowMs = Date.now()) {
  const list = Array.isArray(csOrAccount) ? csOrAccount : (csOrAccount ? [csOrAccount] : []);
  const usage24h = sumUsageObj(list, 'usage_24h');
  const usage7d = sumUsageObj(list, 'usage_7d');
  let retry = null;
  for (const c of list) {
    if (!c || !c.retry_at) continue;
    const r = retryCountdown(c.retry_at, nowMs);
    if (r && (!retry || r.remainingMs < retry.remainingMs)) {
      retry = { ...r, attempt: Number(c.retry_attempt) || 0, reason: c.retry_reason || null };
    }
  }
  return { usage24h, usage7d, retry };
}

/**
 * Computes the aggregated summary for a collapsible billing-tier group (`free` / `paid`
 * / `local`) in the header quota ribbon (#910): the "N of M available" sentence shared by
 * the three groups, the accounts out of both numbers (suspended, unconnected, offline) with
 * their reason, plus the measured fill statistics that drive the bar tone. Secondary pools
 * never inflate the group summary.
 */
export function ribbonGroupSummary(items, nowMs = Date.now()) {
  const list = Array.isArray(items) ? items : [];
  let measuredCount = 0;
  let pctSum = 0;
  let saturatedCount = 0;
  let unmeasuredActiveCount = 0;
  let unmeasuredRetryCount = 0;
  let tokens24h = 0;
  let requests24h = 0;
  let total = 0;
  let availableCount = 0;
  const excluded = [];
  for (const item of list) {
    if (!item) continue;
    const verdict = subscriptionAvailable(item, nowMs);
    if (verdict.excluded) {
      excluded.push({ name: item.name || item.provider || '', reason: verdict.reason });
      continue;
    }
    total += 1;
    if (verdict.available) availableCount += 1;
    if (item.usage24h) {
      tokens24h += Number(item.usage24h.tokens) || 0;
      requests24h += Number(item.usage24h.requests) || 0;
    }
    if (item.unmeasured) {
      if (item.manualOnly) continue;
      if (item.retry && item.retry.active) {
        unmeasuredRetryCount += 1;
      } else {
        unmeasuredActiveCount += 1;
      }
      continue;
    }
    if (item.local || item.longPct == null || !Number.isFinite(item.longPct)) continue;
    // A window whose reset already elapsed carries no current signal: never let a
    // stale 100% gauge count towards saturation or drive the group red.
    if (item.longState === 'stale') continue;
    measuredCount += 1;
    const clamped = Math.max(0, Math.min(100, Number(item.longPct)));
    pctSum += clamped;
    if (clamped >= 100 || item.longState === 'blocked') saturatedCount += 1;
  }
  const avgPct = measuredCount > 0 ? Math.round(pctSum / measuredCount) : null;
  let tier = 'open';
  if (measuredCount === 0) {
    if (availableCount > 0 || tokens24h > 0 || requests24h > 0) tier = 'open';
    else if (unmeasuredRetryCount > 0) tier = 'warn';
    else tier = 'stale';
  } else if (saturatedCount === measuredCount) {
    tier = unmeasuredActiveCount > 0 ? 'warn' : 'blocked';
  } else if (avgPct >= 85 || saturatedCount > 0) {
    tier = 'warn';
  } else if (avgPct >= 70) {
    tier = 'warm';
  }
  return {
    total,
    availableCount,
    excluded,
    measuredCount,
    avgPct,
    saturatedCount,
    unmeasuredActiveCount,
    tier,
    tokens24h,
    requests24h,
  };
}

/** Total tokens consumed over the 7-day series of a provider (0 when untracked). */
export function weeklyTokenTotal(tokens) {
  if (!Array.isArray(tokens) || !tokens.length) return 0;
  let sum = 0;
  for (const v of tokens) {
    if (Number.isFinite(v) && v > 0) sum += v;
  }
  return sum;
}

function accountBillingTier(c) {
  if (!c) return 'paid';
  const tier = String(c.billing_tier || '').trim().toLowerCase();
  if (isLocalAccount(c)) return 'local';
  if (tier === 'free') return 'free';
  if (tier === 'paid') return 'paid';
  if (FREE_PLAN_RE.test(String(c.plan || '').trim())) return 'free';
  return 'paid';
}

/**
 * Billing tier of a provider's accounts (`'local'`, `'free'`, or `'paid'`), matching
 * Odea's automatic choice hierarchy (`Local -> Free -> Paid`).
 */
export function providerBillingTier(cs) {
  if (!Array.isArray(cs) || !cs.length) return 'paid';
  const tiers = cs.map(accountBillingTier);
  if (tiers.includes('local')) return 'local';
  if (tiers.every((t) => t === 'free')) return 'free';
  return 'paid';
}

/** Localized header-ribbon group tag for a billing tier (`Local`, `Gratuit`/`Free`, `Payant`/`Paid`). */
export function ribbonTierLabel(tier) {
  const key = BILLING_TIER_KEY[String(tier || '').trim().toLowerCase()] || BILLING_TIER_KEY.paid;
  return tp(key);
}

/** Whether a provider's accounts are explicitly flagged as backup (`backup: true`). */
export function isBackupProvider(cs) {
  if (!Array.isArray(cs) || !cs.length) return false;
  return cs.some((c) => c && c.backup === true);
}

/** Whether a provider's accounts are marked manual-only by the owner. */
export function isManualOnlyProvider(cs, manualOnlyIds = null) {
  if (!Array.isArray(cs) || !cs.length) return false;
  const ids = cs.map((c) => c && c.id).filter((id) => id != null);
  if (manualOnlyIds && typeof manualOnlyIds.has === 'function'
      && ids.some((id) => manualOnlyIds.has(id))) {
    return true;
  }
  return cs.some((c) => c && c.manual_only === true);
}

/** Whether a provider is suspended by the owner. */
export function isSuspendedProvider(cs) {
  if (!Array.isArray(cs) || !cs.length) return false;
  return cs.some((c) => c && c.suspended === true);
}

/** Drop unbound, non-suspended orphan accounts when a provider has a bound account. */
export const ribbonAccounts = filterOrphanAccounts;

/**
 * Whether an account belongs in the header ribbon: it has quota windows to show, its
 * provider is suspended, or a machine declares it.
 */
export function ribbonKeepsAccount(c) {
  if (!c) return false;
  return (c.quotas || []).length > 0
    || c.suspended === true
    || (c.machines || []).length > 0
    || (c.installations || []).length > 0;
}

/**
 * Ribbon entry for a local inference provider (no quota windows): live readiness state
 * (`ready` -> `open`, `cold` -> `warm`, `busy` -> `warn`, `offline` -> `stale`) and slot
 * occupancy (`X/Y`), placed in the `Local` billing tier rather than `unmeasured`.
 */
export function bareLocalEntry(cs, name, manualOnlyIds = null) {
  if (!Array.isArray(cs) || !cs.length || isSuspendedProvider(cs)) return null;
  if (cs.some((c) => c && (c.quotas || []).length > 0)) return null;
  if (providerBillingTier(cs) !== 'local') return null;
  const statuses = cs.map((c) => localAccountStatus(c)).filter(Boolean);
  if (!statuses.length) return null;
  const primary = statuses.reduce((best, s) =>
    ((LOCAL_STATE_RANK[s.state] ?? 9) < (LOCAL_STATE_RANK[best.state] ?? 9) ? s : best));
  const slotsUsed = statuses.reduce((sum, s) => sum + (s.slotsUsed || 0), 0);
  const slotsMax = statuses.reduce((sum, s) => sum + (s.slotsMax || 0), 0);
  const slotsCompact = slotsMax > 0 ? `${slotsUsed}/${slotsMax}` : '';
  const summary = slotsCompact ? `${primary.label} · ${slotsCompact}` : primary.label;
  const tip = slotsMax > 0
    ? `${name} — ${primary.label} (${tp('abonnements.local_slots', { used: slotsUsed, max: slotsMax })})`
    : `${name} — ${primary.label}`;
  return {
    provider: cs[0].provider,
    name,
    local: true,
    bare: true,
    billingTier: 'local',
    backup: isBackupProvider(cs),
    manualOnly: isManualOnlyProvider(cs, manualOnlyIds),
    state: LOCAL_STATE_TIER[primary.state] || 'stale',
    localState: primary.state,
    localLabel: primary.label,
    slotsUsed,
    slotsMax,
    slotsCompact,
    summary,
    tip,
    tokens7d: 0,
    cs,
  };
}

/** The bare ribbon entry of a suspended provider with no quota window to show. */
export function bareSuspendedEntry(cs, name) {
  if (!isSuspendedProvider(cs)) return null;
  return { provider: cs[0].provider, name, suspended: true, bare: true, tokens7d: 0, cs };
}

/**
 * The bare ribbon entry of a provider no window measures: no quota rows at all, or rows
 * that all come from refusals (`source = out_of_credit`, #910) — a provider without a meter
 * never gets a gauge nor a window, only the sober entry with its backoff when one runs.
 */
export function bareUnmeasuredEntry(cs, name, manualOnlyIds) {
  if (!Array.isArray(cs) || !cs.length || isSuspendedProvider(cs)) return null;
  if (providerHasMeter(cs)) return null;
  const connected = isUnmeasuredConnected(cs);
  return {
    provider: cs[0].provider,
    name,
    unmeasured: true,
    ...(connected ? {} : { unconnected: true }),
    billingTier: providerBillingTier(cs),
    backup: isBackupProvider(cs),
    manualOnly: isManualOnlyProvider(cs, manualOnlyIds),
    tokens7d: 0,
    cs,
  };
}

/**
 * Heading and aria label for a daily request progression curve: the percentage is the
 * main figure, with the raw request count kept as a discreet detail.
 */
export function dayCurveHeading(series) {
  if (!series || !Array.isArray(series.points) || !series.points.length || !(series.limit > 0)) return null;
  const last = series.points[series.points.length - 1];
  const pct = Math.round(Math.max(0, Math.min(100, (last.used / series.limit) * 100)) * 10) / 10;
  const pctText = formatPercent(pct, 1);
  const count = `${formatInteger(last.used)} / ${formatInteger(series.limit)}`;
  return {
    title: tp('forfaits.activity_today'),
    right: `${pctText} · ${count}`,
    pct,
    pctText,
    count,
    aria: tp('forfaits.day_curve_aria', {
      pct: pctText,
      used: formatInteger(last.used),
      limit: formatInteger(series.limit),
    }),
  };
}

/**
 * Today's used requests for a daily request-counted quota, from the quota history: the
 * readings of the UTC day in progress, oldest to newest, simultaneous ones merged by
 * keeping the highest use. Matches both `jour` (legacy) and `day` window names.
 */
export function dailyRequestSeries(accountIds, hist, nowMs, limit = DEFAULT_DAILY_REQUEST_LIMIT) {
  if (!hist || nowMs == null || !(limit > 0)) return null;
  const ids = new Set(accountIds || []);
  const day = new Date(nowMs);
  const start = Date.UTC(day.getUTCFullYear(), day.getUTCMonth(), day.getUTCDate());
  const byTime = new Map();
  for (const m of hist.measurements || []) {
    if (!ids.has(m.tool_account_id) || (m.window !== 'jour' && m.window !== 'day')) continue;
    const req = quotaRequestCount(m, limit);
    if (!req) continue;
    const t = parseIsoTime(m.measured_at);
    if (t == null || t < start || t > nowMs) continue;
    const prev = byTime.get(t);
    if (prev == null || req.used > prev) byTime.set(t, req.used);
  }
  if (!byTime.size) return null;
  const points = [...byTime.entries()]
    .sort((a, b) => a[0] - b[0])
    .map(([t, used]) => ({ t, used }));
  return { points, limit, start };
}

/**
 * Picks the longest quota window of a provider for the collapsed ribbon (week or cycle,
 * never 5 h when a longer window exists). When multiple scopes share the longest window,
 * picks the most loaded scope (highest utilization first, tie-broken by earliest reset).
 */
export function longestQuota(shown) {
  if (!Array.isArray(shown) || !shown.length) return null;
  const pctQuotas = shown.filter((q) => q && q.unit !== 'amount');
  const pool = pctQuotas.length ? pctQuotas : shown;
  const maxRank = Math.max(...pool.map((q) => windowLengthRank(q.window)));
  const longest = pool.filter((q) => windowLengthRank(q.window) === maxRank);
  return longest.reduce((best, q) => {
    if (!best) return q;
    const bu = quotaOrderValue(best);
    const qu = quotaOrderValue(q);
    if (qu !== bu) return qu > bu ? q : best;
    const bt = parseIsoTime(best.resets_at) ?? Infinity;
    const qt = parseIsoTime(q.resets_at) ?? Infinity;
    return qt < bt ? q : best;
  }, null);
}

/**
 * Partitions a provider's scope-grouped quotas into `primaryScope`, `primaryGroup`,
 * `longWindow`, `shortWindow`, and `secondaryPools`.
 */
export function partitionProviderQuotas(groups, primaryScope = null) {
  if (!Array.isArray(groups) || !groups.length) {
    return {
      primaryScope: '',
      primaryGroup: null,
      longWindow: null,
      shortWindow: null,
      secondaryPools: [],
    };
  }
  const normalized = groups
    .filter((g) => g && Array.isArray(g.quotas) && g.quotas.length > 0)
    .map((g) => ({ scope: normalizeScope(g.scope), quotas: g.quotas }));
  if (!normalized.length) {
    return {
      primaryScope: '',
      primaryGroup: null,
      longWindow: null,
      shortWindow: null,
      secondaryPools: [],
    };
  }
  const ordered = [...normalized].sort((a, b) => {
    const r = scopeRank(a.scope) - scopeRank(b.scope);
    return r !== 0 ? r : a.scope.localeCompare(b.scope);
  });

  let primaryGroup = null;
  if (primaryScope != null) {
    const wanted = normalizeScope(primaryScope);
    primaryGroup = ordered.find((g) => g.scope === wanted) || null;
  }
  if (!primaryGroup) {
    primaryGroup = ordered[0];
  }

  const primaryQuotas = primaryGroup.quotas;
  const longWin = longestQuota(primaryQuotas) || primaryQuotas[0] || null;
  const fiveHour = primaryQuotas.find((q) => q && String(q.window || '').trim().toLowerCase() === '5h') || null;
  const shortWin = fiveHour && longWin && fiveHour !== longWin
    && String(longWin.window || '').trim().toLowerCase() !== '5h'
    ? fiveHour
    : null;
  const secondaryPools = ordered.filter((g) => g !== primaryGroup);

  return {
    primaryScope: primaryGroup.scope,
    primaryGroup,
    longWindow: longWin,
    shortWindow: shortWin,
    secondaryPools,
  };
}

function importanceGroup(entry) {
  if (entry && entry.suspended) return 5;
  if (entry && entry.manualOnly) return 4;
  if (entry && entry.backup) return 3;
  const tier = String((entry && entry.billingTier) || 'paid').trim().toLowerCase();
  return Object.hasOwn(BILLING_TIER_GROUP, tier) ? BILLING_TIER_GROUP[tier] : BILLING_TIER_GROUP.paid;
}

/**
 * Orders providers by importance (`Local -> Free -> Paid`, then backup, manual-only,
 * suspended; within each group measured first, then highest 7-day tokens, then utilization,
 * then alphabetical). Returns a new sorted array without mutating `entries`.
 */
export function orderProvidersByImportance(entries) {
  return [...(entries || [])].sort((a, b) => {
    const ga = importanceGroup(a);
    const gb = importanceGroup(b);
    if (ga !== gb) return ga - gb;
    const ua = a.unmeasured ? 1 : 0;
    const ub = b.unmeasured ? 1 : 0;
    if (ua !== ub) return ua - ub;
    const ta = Number(a.tokens7d || 0);
    const tb = Number(b.tokens7d || 0);
    if (ta !== tb) return tb - ta;
    const pa = Number(a.bindingPct ?? -1);
    const pb = Number(b.bindingPct ?? -1);
    if (pa !== pb) return pb - pa;
    return String(a.name || a.provider || '').localeCompare(String(b.name || b.provider || ''));
  });
}
