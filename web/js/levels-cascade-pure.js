// @ts-check
/*
 * Odea v2 — levels-cascade-pure.js:
 * Pure DOM-free view-model builder for the redesigned "Intelligence levels" panel:
 * resting cards (1st try + honest status + immediate fallback + excluded summary pill)
 * and in-place progressive disclosure (numbered server-order active chain + grouped
 * same-provider multi-model entries + structured excluded reasons with `retry_at`
 * countdown). Gracefully falls back when additive backend fields are absent.
 *
 * Native ES module, DOM-free pure logic, no build tool.
 */

import { tn, tp } from './i18n-pure.js';
import { formatDecimal, formatPercent } from './formats-pure.js';
import { sessionLevelInfo } from './model-pure.js';
import { COGNITIVE_TIERS } from './model-selection-pure.js';
import { subscriptionToolPair } from './outils.js';
import { canonicalAccountName } from './account-quota-pure.js';
import { accountName, modelName } from './levels-panel-pure.js';
import {
  accountLiveUsage,
  compactTokens,
  providerBillingTier,
  retryCountdown,
} from './plan-metering-ribbon-pure.js';
import { accountIconKey } from './subscriptions-view-pure.js';

const LEVEL_DOT_SLOT = { 10: 4, 20: 3, 30: 2, 40: 1, 50: 5 };

const EXCLUDED_META = {
  local_offline: { badge: 'levels.badge_offline', detail: 'levels.why_detail_offline', tone: 'muted' },
  offline: { badge: 'levels.badge_offline', detail: 'levels.why_detail_offline', tone: 'muted' },
  local_busy: { badge: 'levels.badge_busy', detail: 'levels.why_detail_busy', tone: 'warn' },
  busy: { badge: 'levels.badge_busy', detail: 'levels.why_detail_busy', tone: 'warn' },
  saturated: { badge: 'levels.badge_saturated', detail: 'levels.why_detail_saturated', tone: 'bad' },
  quota_paused: { badge: 'levels.badge_cooldown', detail: 'levels.why_detail_cooldown', tone: 'warn' },
  supervised: { badge: 'levels.badge_supervised', detail: 'levels.why_detail_supervised', tone: 'muted' },
  manual_only: { badge: 'levels.badge_manual', detail: 'levels.why_detail_manual', tone: 'muted' },
  zdr_excluded: { badge: 'levels.badge_non_zdr', detail: 'levels.why_detail_non_zdr', tone: 'muted' },
  unknown_filling: { badge: 'levels.badge_unmeasured', detail: 'levels.why_detail_unmeasured', tone: 'muted' },
  disabled: { badge: 'levels.badge_disabled', detail: 'levels.why_detail_disabled', tone: 'muted' },
  out_of_catalog: { badge: 'levels.badge_catalog', detail: 'levels.why_detail_catalog', tone: 'muted' },
  suspended: { badge: 'levels.badge_suspended', detail: 'levels.why_detail_suspended', tone: 'muted' },
};

function normTier(raw) {
  const s = String(raw || '').trim().toLowerCase();
  return s === 'local' || s === 'free' || s === 'paid' ? s : '';
}

function tierLabel(tier) {
  if (tier === 'local') return tp('levels.tier_local');
  if (tier === 'free') return tp('levels.tier_free');
  return tp('levels.tier_paid');
}

function pctLabel(v) {
  if (v == null || !Number.isFinite(Number(v))) return null;
  return formatPercent(Math.round(Number(v)), 0);
}

function paceLabel(v) {
  if (v == null || !Number.isFinite(Number(v))) return null;
  return formatDecimal(Number(v), 2);
}

/** Builds provider lookup maps from `view.accounts` and optional `quotaAccounts`. */
function buildAccountIndex(view, names, quotaAccounts) {
  const panelAccs = (view && Array.isArray(view.accounts)) ? view.accounts : [];
  const qAccs = Array.isArray(quotaAccounts) ? quotaAccounts : [];
  const panelByProv = new Map();
  for (const a of panelAccs) {
    if (a && a.provider && !panelByProv.has(a.provider)) panelByProv.set(a.provider, a);
  }
  const quotaByProv = new Map();
  for (const a of qAccs) {
    if (!a || !a.provider) continue;
    if (!quotaByProv.has(a.provider)) quotaByProv.set(a.provider, []);
    quotaByProv.get(a.provider).push(a);
  }

  const resolveName = (provider, id = null) => {
    if (id != null && names && names.get(id)) return names.get(id);
    if (names && names.get(provider)) return names.get(provider);
    const pa = (id != null && panelAccs.find((a) => a.id === id)) || panelByProv.get(provider);
    if (pa) return canonicalAccountName(pa, panelAccs);
    const qs = quotaByProv.get(provider);
    if (qs && qs[0]) return canonicalAccountName(qs[0], qAccs);
    return accountName(provider, '', names);
  };

  const resolveTier = (candidate) => {
    const direct = normTier(candidate && candidate.billing_tier);
    if (direct) return direct;
    const prov = candidate && candidate.provider;
    const pa = panelByProv.get(prov);
    if (pa && normTier(pa.billing_tier)) return normTier(pa.billing_tier);
    const qs = quotaByProv.get(prov);
    if (qs && qs.length) return providerBillingTier(qs);
    return prov === 'local' ? 'local' : 'paid';
  };

  return { panelByProv, quotaByProv, resolveName, resolveTier };
}

/** Normalizes one raw candidate (server order preserved) into a display entry. */
function normalizeCandidate(raw, idx, accountIndex, nowMs) {
  const provider = String(raw.provider || '').trim();
  const tool = String(raw.tool || '').trim();
  const billingTier = accountIndex.resolveTier(raw);
  const pa = accountIndex.panelByProv.get(provider);
  const qs = accountIndex.quotaByProv.get(provider) || [];
  const live = qs.length ? accountLiveUsage(qs, nowMs) : { usage24h: null, usage7d: null, retry: null };
  const retryAt = raw.retry_at || (pa && pa.retry_at) || null;
  const retry = retryCountdown(retryAt, nowMs) || (live.retry && live.retry.active ? live.retry : null);

  const reason = String(raw.reason || '').trim();
  const saturated = raw.saturated === true || reason === 'saturated';
  const selected = typeof raw.selected === 'boolean' ? raw.selected : reason === 'best_quota';
  const eligible = typeof raw.eligible === 'boolean'
    ? (raw.eligible && !saturated)
    : (selected || reason === 'runner_up');

  const filling = raw.filling != null && Number.isFinite(Number(raw.filling)) ? Number(raw.filling) : null;
  const pace = raw.pace != null && Number.isFinite(Number(raw.pace)) ? Number(raw.pace) : null;
  const unmeasuredFree = billingTier === 'free' && filling == null && pace == null;

  const accountTitle = accountIndex.resolveName(provider, raw.tool_account_id ?? raw.account_id ?? null);
  const pairLabel = subscriptionToolPair(accountTitle, tool);
  const iconKey = accountIconKey({ provider, preferred_tool: tool });
  const model = modelName(raw.model, raw.effort) || String(raw.model || '—');

  return {
    index: idx,
    provider,
    tool,
    model,
    accountTitle,
    pairLabel,
    iconKey,
    billingTier,
    tierLabel: tierLabel(billingTier),
    reason,
    selected,
    eligible,
    saturated,
    overridden: raw.overridden === true,
    filling,
    pctText: pctLabel(filling),
    pace,
    paceText: paceLabel(pace),
    unmeasuredFree,
    usage24h: live.usage24h,
    usage24hTokens: live.usage24h && live.usage24h.tokens > 0 ? compactTokens(live.usage24h.tokens) : null,
    retry,
    retryAttempt: Number(raw.retry_attempt ?? (pa && pa.retry_attempt) ?? 0) || 0,
    extraModels: [],
  };
}

/**
 * Groups consecutive or duplicate candidates sharing the same `(provider, bucketKey)` so
 * multi-model free/supervised accounts (e.g. 3 models on one provider) stay compact while
 * keeping the exact representative order (`+N models` tooltip).
 */
export function groupCandidatesByProvider(list) {
  const out = [];
  const seen = new Map();
  for (const item of list || []) {
    const bucket = item.selected
      ? `selected:${item.provider}:${item.model}`
      : `${item.eligible ? 'elig' : 'excl'}:${item.provider}:${item.reason}`;
    const existing = seen.get(bucket);
    if (existing) {
      if (item.model && item.model !== existing.model && !existing.extraModels.includes(item.model)) {
        existing.extraModels.push(item.model);
      }
      continue;
    }
    const clone = { ...item, extraModels: [...(item.extraModels || [])] };
    seen.set(bucket, clone);
    out.push(clone);
  }
  return out;
}

/** Localized structured badge & detail for an active or excluded candidate row. */
function describeCandidateWhy(cand, stepNumber) {
  if (cand.eligible) {
    if (stepNumber === 1) {
      let detail = tp('levels.why_first_paid');
      if (cand.unmeasuredFree) detail = tp('levels.why_first_unmeasured');
      else if (cand.billingTier === 'local') detail = tp('levels.why_first_local');
      else if (cand.billingTier === 'free') detail = tp('levels.why_first_free');
      return { badge: tp('levels.badge_first'), badgeTone: 'ok', detail };
    }
    let detail = tp('levels.why_runner_generic');
    if (cand.unmeasuredFree) detail = tp('levels.why_runner_unmeasured');
    else if (cand.billingTier === 'free') detail = tp('levels.why_runner_free');
    else if (cand.paceText) detail = tp('levels.why_runner_paid', { pace: cand.paceText });
    return { badge: null, badgeTone: '', detail };
  }

  const meta = EXCLUDED_META[cand.reason] || {
    badge: 'levels.badge_suspended',
    detail: 'levels.why_detail_suspended',
    tone: 'muted',
  };
  if (cand.reason === 'quota_paused' && cand.retry && cand.retry.active) {
    return { badge: cand.retry.label, badgeTone: 'warn', detail: tp(meta.detail) };
  }
  return { badge: tp(meta.badge), badgeTone: meta.tone, detail: tp(meta.detail) };
}

/** Concise resting-card category tag & honest status sentence for the #1 choice. */
function buildPrimarySummary(primary, levelReason, chosenRank, isMax) {
  if (!primary) {
    return {
      tierTag: tp('levels.none'),
      tierTone: 'warn',
      statusText: tp('levels.none'),
      statusTone: 'warn',
    };
  }
  if (isMax) {
    return {
      tierTag: tp('levels.max_lock'),
      tierTone: 'gold',
      statusText: [tp('levels.status_max_approval'), primary.pctText].filter(Boolean).join(' · '),
      statusTone: 'gold',
    };
  }
  let tierTag = primary.tierLabel;
  let tierTone = primary.billingTier === 'free' ? 'free' : (primary.billingTier === 'local' ? 'local' : 'paid');
  if (primary.unmeasuredFree) tierTag = tp('levels.tier_free_unmeasured');
  else if (primary.billingTier === 'free' && primary.pctText) tierTag = tp('levels.tier_free_pct', { pct: primary.pctText });
  else if (primary.billingTier === 'paid' && primary.pctText) tierTag = tp('levels.tier_paid_pct', { pct: primary.pctText });

  let statusText;
  let statusTone = 'muted';
  if (levelReason === 'fallback' && chosenRank) {
    const info = sessionLevelInfo(chosenRank);
    statusText = tp('levels.status_fallback_tier', { niveau: info ? info.label : String(chosenRank) });
    statusTone = 'warn';
  } else if (primary.unmeasuredFree) {
    statusText = primary.usage24hTokens
      ? tp('levels.status_unmeasured_usage', { tokens: primary.usage24hTokens })
      : tp('levels.status_unmeasured_free');
    statusTone = 'ok';
  } else if (primary.billingTier === 'local') {
    statusText = tp('levels.status_local_ready');
    statusTone = 'ok';
  } else if (primary.pctText && primary.paceText) {
    statusText = tp('levels.status_measured_pace', { tier: primary.tierLabel, pct: primary.pctText, pace: primary.paceText });
  } else if (primary.pctText) {
    statusText = tp('levels.status_measured', { tier: primary.tierLabel, pct: primary.pctText });
  } else {
    statusText = primary.pairLabel;
  }
  return { tierTag, tierTone, statusText, statusTone };
}

/**
 * Builds all 5 cognitive tier cascade models for the "Intelligence levels" panel.
 * Pure, deterministic, zero DOM/network access.
 */
export function buildLevelsCascade(view, names = null, quotaAccounts = [], nowMs = Date.now()) {
  const accountIndex = buildAccountIndex(view, names, quotaAccounts);
  const byRank = new Map(((view && view.levels) || []).map((l) => [l.rank, l]));

  return COGNITIVE_TIERS.map((tier) => {
    const level = byRank.get(tier.rank) || null;
    const isMax = tier.rank === 50;
    const rawCands = (level && Array.isArray(level.candidates)) ? level.candidates : [];
    const normalized = rawCands.map((c, i) => normalizeCandidate(c, i, accountIndex, nowMs));

    const activeRaw = normalized.filter((c) => c.eligible);
    const excludedRaw = normalized.filter((c) => !c.eligible);

    // Ensure `level.chosen` is always #1 even on cross-tier fallback or minimal legacy payloads.
    if (level && level.chosen) {
      const ch = level.chosen;
      const alreadyFirst = activeRaw[0] && activeRaw[0].selected;
      if (!alreadyFirst) {
        const synthesized = normalizeCandidate({
          tool: ch.tool,
          model: ch.model,
          effort: ch.effort,
          provider: ch.provider,
          reason: level.reason || 'best_quota',
          selected: true,
          eligible: true,
          filling: accountIndex.panelByProv.get(ch.provider)?.filling ?? null,
          pace: accountIndex.panelByProv.get(ch.provider)?.pace ?? null,
        }, -1, accountIndex, nowMs);
        activeRaw.unshift(synthesized);
      }
    }

    const active = groupCandidatesByProvider(activeRaw).map((c, idx) => ({
      ...c,
      step: idx + 1,
      why: describeCandidateWhy(c, idx + 1),
    }));
    const excluded = groupCandidatesByProvider(excludedRaw).map((c) => ({
      ...c,
      why: describeCandidateWhy(c, 0),
    }));

    const primary = active[0] || null;
    const runners = active.slice(1);
    const primaryMeta = buildPrimarySummary(
      primary,
      level ? level.reason : '',
      level && level.chosen ? level.chosen.rank : null,
      isMax,
    );

    const hasWarnExcluded = excluded.some((c) => c.saturated || c.reason === 'quota_paused' || (c.retry && c.retry.active));
    const pillParts = [];
    if (runners.length > 0 && !hasWarnExcluded) pillParts.push(tn('levels.pill_runners', runners.length));
    if (excluded.length > 0) {
      pillParts.push(hasWarnExcluded
        ? tn('levels.pill_excluded_warn', excluded.length)
        : tn('levels.pill_excluded', excluded.length));
    }

    return {
      rank: tier.rank,
      slug: tier.key,
      label: tier.label,
      subtitle: tp(`levels.sub_${tier.rank}`),
      help: tier.help,
      dotSlot: LEVEL_DOT_SLOT[tier.rank] || 1,
      isMax,
      warn: !!(level && (level.reason === 'fallback' || level.reason === 'saturated_best_quota')) || !primary,
      primary,
      primaryMeta,
      runners,
      active,
      excluded,
      hasWarnExcluded,
      summaryPill: pillParts.join(' · '),
      totalCount: active.length + excluded.length,
    };
  });
}
