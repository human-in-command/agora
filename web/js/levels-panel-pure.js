/*
 * Odea v2 — the user's interface, levels-panel-pure.js:
 * pure logic of the "Levels" panel (levels-panel.js) and of the Subscriptions screen: what
 * each cognitive level gives right now and why, how full a subscription was over time, the
 * latest handoffs and launches.
 *
 * Everything comes from GET /api/v3/ui/model-selection/panel, computed by the server with
 * the rule that really picks a model; nothing is recomputed here. No DOM, no network: tested
 * under node --test (tests/front/levels-panel.test.mjs).
 */

// @ts-check

/**
 * The panel view of GET /api/v3/ui/model-selection/panel.
 * @typedef {object} LevelsPanelView
 * @property {Array.<LevelsPanelAccount>} [accounts]
 * @property {Array.<LevelsPanelLevel>} [levels]
 * @property {Array.<LevelsPanelHandoff>} [handoffs]
 * @property {Array.<LevelsPanelLaunch>} [launches]
 */

/**
 * One account of the panel.
 * @typedef {object} LevelsPanelAccount
 * @property {number} id
 * @property {string} provider
 * @property {string} label
 * @property {string} billing_tier
 * @property {number|null} filling
 * @property {number|null} [trend_24h]
 * @property {Array.<number|null>} [history]
 */

/**
 * One level of the panel: its chosen pick and the candidates it came from.
 * @typedef {object} LevelsPanelLevel
 * @property {number} rank
 * @property {string} reason
 * @property {{tool: string, model: string, effort: string, provider: string, rank: number, tool_account_id?: number, account_id?: number}|null} chosen
 * @property {Array.<{tool: string, model: string, effort: string, provider: string, reason: string, tool_account_id?: number, account_id?: number}>} [candidates]
 */

/**
 * One latest handoff of the panel.
 * @typedef {object} LevelsPanelHandoff
 * @property {string} at
 * @property {string|null} name
 * @property {string} [trigger]
 * @property {{model: string, effort: string}|null} [from]
 * @property {{model: string, effort: string}|null} [to]
 * @property {number|null} [thread_id]
 * @property {number|null} [session_id]
 */

/**
 * One latest launch of the panel.
 * @typedef {object} LevelsPanelLaunch
 * @property {string} at
 * @property {string|null} name
 * @property {string|null} [level]
 * @property {boolean} [fallback]
 * @property {string|null} [model]
 * @property {string|null} [effort]
 * @property {number|null} [thread_id]
 * @property {number|null} [session_id]
 */

/**
 * A provider → display name map, by provider or account id.
 * @typedef {Map.<string|number, string>} NameMap
 */

import { tp } from './i18n-pure.js';
import { briefLabel, sessionLevelInfo } from './model-pure.js';
import { COGNITIVE_TIERS } from './model-selection-pure.js';
import { subscriptionToolPair } from './outils.js';
import { canonicalAccountName } from './account-quota-pure.js';

const RE_EFFORT_SUFFIX = /-(low|medium|high|xhigh|max)$/i;

/** The lines of a list shown at most. */
export const LIST_MAX = 8;

/**
 * "Opus 5.5 · high": the short name of a model, then its reasoning effort when it is known
 * (given apart, or as the suffix of the identifier). '' without a model.
 */
/** @param {string|null|undefined} model @param {string|null|undefined} effort @returns {string} */
export function modelName(model, effort) {
  let id = String(model || '').trim();
  if (!id) return '';
  id = id.slice(id.lastIndexOf('/') + 1);
  let eff = String(effort || '').trim().toLowerCase();
  const suffix = RE_EFFORT_SUFFIX.exec(id);
  if (suffix) {
    if (!eff) eff = suffix[1].toLowerCase();
    id = id.slice(0, suffix.index);
  }
  const glm = /^glm-(.+)$/i.exec(id);
  const name = glm ? `GLM ${glm[1]}` : briefLabel(id);
  return eff ? `${name} · ${eff}` : name;
}

/** The name of an account: that of the header ribbon, else the first word of its label. */
/**
 * @param {string} provider
 * @param {string|null|undefined} label
 * @param {NameMap|null} names
 * @returns {string}
 */
export function accountName(provider, label, names) {
  const known = names && names.get(provider);
  return known || canonicalAccountName({ provider, label });
}

/** The level slug of an entry ("expert") as its translated label, '' when unknown. */
/** @param {number|string|null|undefined} level @returns {string} */
function levelLabel(level) {
  const l = sessionLevelInfo(level);
  return l ? l.label : '';
}

const WHY = {
  suspended: 'levels.why_suspended',
  saturated: 'levels.why_saturated',
  manual_only: 'levels.why_manual',
};

/** Billing-tier priority, the ordered automatic choice's: local before free before paid. */
const TIER_RANK = { local: 0, free: 1, paid: 2 };

/** The tier rank of a provider, paid when the panel says nothing about it (the server's default). */
/** @param {Map.<string|number, string>} tiers @param {string|number|null|undefined} provider @returns {number} */
function tierRankOf(tiers, provider) {
  const t = String((tiers && tiers.get(provider)) || '').trim().toLowerCase();
  return Object.hasOwn(TIER_RANK, t) ? TIER_RANK[t] : TIER_RANK.paid;
}

/**
 * "Claude · Claude Code, because Google is almost full": the subscription · tool of a level, and why that one.
 * The "because" clause blames the first blocked provider that truly explains the choice: one with no healthy
 * candidate on this level (it could have served it), sitting on a billing tier at least as prioritary as the
 * winner's (a free or local winner was picked regardless of a paid provider's state). Blocked providers
 * failing either rule are skipped, not the whole note.
 */
/**
 * @param {LevelsPanelLevel} level
 * @param {((provider: string, id: number|null) => string)} nameOf
 * @param {Map.<string|number, string>} tiers
 * @returns {string}
 */
function levelNote(level, nameOf, tiers) {
  const chosenId = level.chosen.tool_account_id ?? level.chosen.account_id;
  const account = subscriptionToolPair(nameOf(level.chosen.provider, chosenId), level.chosen.tool);
  if (level.reason === 'saturated_best_quota') return tp('levels.at_wall', { nom: account });
  const candidates = level.candidates || [];
  const healthy = new Set(candidates
    .filter((c) => c.reason === 'runner_up' || c.reason === 'best_quota')
    .map((c) => c.tool_account_id ?? c.account_id ?? c.provider));
  const chosenTier = tierRankOf(tiers, level.chosen.tool_account_id ?? level.chosen.account_id ?? level.chosen.provider);
  const blocked = candidates.find((c) => {
    const id = c.tool_account_id ?? c.account_id;
    const key = id ?? c.provider;
    const chosenKey = chosenId ?? level.chosen.provider;
    return WHY[c.reason] && key !== chosenKey && !healthy.has(key)
      && tierRankOf(tiers, key) <= chosenTier;
  });
  return blocked ? tp(WHY[blocked.reason], { nom: account,
    autre: nameOf(blocked.provider, blocked.tool_account_id ?? blocked.account_id) }) : account;
}

/** The name of each account served by the view: `provider → name`, by account id when known. */
/**
 * @param {LevelsPanelView|null|undefined} view
 * @param {NameMap|null} names
 * @returns {((provider: string, id: number|null) => string)}
 */
function nameResolver(view, names) {
  const accounts = (view && view.accounts) || [];
  const labels = new Map(accounts.map((a) => [a.provider, a.label]));
  return (provider, id) => {
    if (id != null && names && names.get(id)) return names.get(id);
    const account = accounts.find((a) => id != null && a.id === id) || accounts.find((a) => a.provider === provider);
    // Several accounts of one provider: the provider alone is ambiguous, so the canonical
    // name (provider and label) says which one it is.
    const shared = account && accounts.filter((a) => a.provider === account.provider).length > 1;
    if (shared) return canonicalAccountName(account, accounts);
    return names && names.get(provider) || (account ? canonicalAccountName(account, accounts)
      : accountName(provider, labels.get(provider), names));
  };
}

/**
 * The line of each level: `{rank, label, help, model, note, warn}`. `help`: what the level is
 * for, the very text the agents read (tier.<rank>.help); `warn`: no model, or not one of this
 * level.
 */
/**
 * @param {LevelsPanelView|null|undefined} view
 * @param {NameMap|null} names
 * @returns {Array.<{rank: number, label: string, help: string, model: string, note: string, warn: boolean}>}
 */
export function levelLines(view, names) {
  const nameOf = nameResolver(view, names);
  /** @type {Array.<[string|number, string]>} */
  const pairs = ((view && view.accounts) || []).flatMap((a) => [[a.id, a.billing_tier], [a.provider, a.billing_tier]]);
  const tiers = new Map(pairs);
  const byRank = new Map(((view && view.levels) || []).map((l) => [l.rank, l]));
  return COGNITIVE_TIERS.map((tier) => {
    const level = byRank.get(tier.rank);
    const line = { rank: tier.rank, label: tier.label, help: tier.help };
    if (!level || !level.chosen) return { ...line, model: '—', note: tp('levels.none'), warn: true };
    return {
      ...line,
      model: modelName(level.chosen.model, level.chosen.effort),
      note: [levelNote(level, nameOf, tiers),
        level.reason === 'fallback' ? tp('levels.fallback', { niveau: levelLabel(level.chosen.rank) }) : '',
        tier.rank === 50 ? tp('levels.on_approval') : ''].filter(Boolean).join(', '),
      warn: level.reason === 'fallback' || level.reason === 'saturated_best_quota',
    };
  });
}

/** "↗ +4", "↘ −12" or "=" over 24 h; '' without a reference point. */
/** @param {number|null|undefined} delta @returns {string} */
export function trendText(delta) {
  if (delta == null || !Number.isFinite(Number(delta))) return '';
  const n = Math.round(Number(delta));
  if (n === 0) return '=';
  return n > 0 ? `↗ +${n}` : `↘ −${-n}`;
}

/**
 * How full a provider's subscription is, `{filling, trend, history}`, `filling` null without a
 * reading now; null without a curve to draw.
 */
/**
 * @param {LevelsPanelView|null|undefined} view
 * @param {string|number} id
 * @param {string|null} [provider]
 * @returns {{filling: number|null, trend: string, history: Array.<number|null>}|null}
 */
export function accountFilling(view, id, provider = null) {
  const accounts = (view && view.accounts) || [];
  const a = accounts.find((x) => x.id === id) || accounts.find((x) => x.provider === (provider || id));
  const history = (a && a.history) || [];
  if (history.filter((v) => v != null).length < 2) return null;
  return { filling: a.filling == null ? null : Math.round(a.filling), trend: trendText(a.trend_24h), history };
}

/**
 * The trend line of a history as SVG paths, `{line, area}`: 0 at the bottom, 100
 * (or the highest value) at the top. A null point breaks the line: a gap stays a gap.
 */
/**
 * @param {Array.<number|null>|null} history
 * @param {number} width
 * @param {number} height
 * @returns {{line: string, area: string}}
 */
export function trendPaths(history, width, height) {
  const pts = history || [];
  const top = Math.max(100, ...pts.filter((v) => v != null));
  const x = (i) => (pts.length > 1 ? (i * width) / (pts.length - 1) : width);
  const y = (v) => 1.5 + (height - 3) * (1 - v / top);
  const runs = [];
  let run = null;
  pts.forEach((v, i) => {
    if (v == null) { run = null; return; }
    if (!run) { run = []; runs.push(run); }
    run.push(i);
  });
  const draw = (r) => r.map((i, k) => `${k ? 'L' : 'M'}${x(i).toFixed(1)} ${y(pts[i]).toFixed(1)}`).join('');
  const drawn = runs.filter((r) => r.length > 1);
  return {
    line: drawn.map(draw).join(''),
    area: drawn.map((r) => `${draw(r)}L${x(r[r.length - 1]).toFixed(1)} ${height}L${x(r[0]).toFixed(1)} ${height}Z`).join(''),
  };
}

/** Where a line opens: its thread, else its session, else nowhere. */
/** @param {{thread_id?: number|null, session_id?: number|null}} l @returns {string|null} */
function lineHref(l) {
  if (l.thread_id) return `/threads/${l.thread_id}`;
  return l.session_id ? `/sessions#s${l.session_id}` : null;
}

/**
 * The latest handoffs: who, how it was triggered, the model, and the one before (`from`) when
 * it changed.
 */
/**
 * @param {LevelsPanelView|null|undefined} view
 * @returns {Array.<{at: string, name: string, how: string, warn: boolean, from: string, model: string, href: string|null}>}
 */
export function handoffLines(view) {
  return ((view && view.handoffs) || []).slice(0, LIST_MAX).map((l) => {
    const from = modelName(l.from && l.from.model, l.from && l.from.effort);
    const model = modelName(l.to && l.to.model, l.to && l.to.effort) || '—';
    return {
      at: l.at,
      name: l.name || '—',
      how: l.trigger === 'auto' ? tp('levels.handoff_auto') : tp('levels.handoff_asked'),
      warn: false,
      from: from === model ? '' : from,
      model,
      href: lineHref(l),
    };
  });
}

/** The latest launches: who, the level asked for (or a model imposed), the model obtained. */
/**
 * @param {LevelsPanelView|null|undefined} view
 * @returns {Array.<{at: string, name: string, how: string, warn: boolean, from: string, model: string, href: string|null}>}
 */
export function launchLines(view) {
  return ((view && view.launches) || []).slice(0, LIST_MAX).map((l) => {
    const level = levelLabel(l.level);
    return {
      at: l.at,
      name: l.name || '—',
      how: !level ? tp('levels.imposed')
        : l.fallback ? tp('levels.launch_fallback', { niveau: level }) : level,
      warn: !!(level && l.fallback),
      from: '',
      model: modelName(l.model, l.effort) || '—',
      href: lineHref(l),
    };
  });
}
