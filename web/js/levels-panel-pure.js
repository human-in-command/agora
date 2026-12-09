/*
 * Agora v2 — the user's interface, levels-panel-pure.js:
 * pure logic of the "Levels" panel (levels-panel.js): what each cognitive level gives right
 * now, the subscriptions in the order they are picked with the trend of their pressure, the
 * latest handoffs and launches, and the candidates of one level.
 *
 * Everything comes from GET /api/v3/ui/model-selection/panel, computed by the server with
 * the rule that really picks a model; nothing is recomputed here. No DOM, no network: tested
 * under node --test (tests/front/levels-panel.test.mjs).
 */

import { tp } from './i18n-pure.js';
import { briefLabel, sessionLevelInfo } from './model-pure.js';
import { COGNITIVE_TIERS, shortDueDate } from './model-selection-pure.js';
import { COMPTES } from './outils.js';

const RE_EFFORT_SUFFIX = /-(low|medium|high|xhigh|max)$/i;

/** The lines of a list, and the working sessions of a level, shown at most. */
export const LIST_MAX = 4;
export const WORKING_MAX = 6;

/**
 * "Opus 5.5 · high": the short name of a model, then its reasoning effort when it is known
 * (given apart, or as the suffix of the identifier). '' without a model.
 */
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
export function accountName(provider, label, names) {
  const known = names && names.get(provider);
  return known || String(label || COMPTES[provider] || provider || '').trim().split(/\s+/)[0];
}

/** The level slug of an entry ("expert") as its translated label, '' when unknown. */
function levelLabel(level) {
  const l = sessionLevelInfo(level);
  return l ? l.label : '';
}

const FALLBACK_WHY = {
  suspended: 'levels.why_suspended',
  saturated: 'levels.why_saturated',
  manual_only: 'levels.why_manual',
};

/** "fallback: Google suspended": why a level gives a model of another one. */
function fallbackText(level, nameOf) {
  const blocked = (level.candidates || []).find((c) => FALLBACK_WHY[c.reason]);
  return blocked
    ? tp('levels.fallback_why', { why: tp(FALLBACK_WHY[blocked.reason], { nom: nameOf(blocked.provider) }) })
    : tp('levels.fallback');
}

/** The second line of a tile: `{text, warn}`. */
function tileNote(tier, level, nameOf) {
  const chosen = level && level.chosen;
  if (!chosen) return { text: tp('levels.none'), warn: true };
  if (level.reason === 'fallback') return { text: fallbackText(level, nameOf), warn: true };
  if (level.reason === 'saturated_best_quota') return { text: tp('levels.at_wall'), warn: true };
  if (tier.rank === 50) return { text: tp('levels.on_approval'), warn: false };
  return { text: nameOf(chosen.provider), warn: false };
}

/** A working session of a level: its name and where it opens. */
function workingLine(s) {
  return {
    id: s.id,
    name: s.name || s.code || `#${s.id}`,
    model: modelName(s.model, s.effort),
    href: `/sessions#s${s.id}`,
  };
}

/** The name of each account served by the view: `provider → name`. */
function nameResolver(view, names) {
  const labels = new Map(((view && view.accounts) || []).map((a) => [a.provider, a.label]));
  return (provider) => accountName(provider, labels.get(provider), names);
}

/** The working sessions at `rank` (`working`: ids known from the activity, or null). */
function workingAt(view, rank, working) {
  if (!working) return [];
  return ((view && view.sessions) || [])
    .filter((s) => working.has(s.id) && (sessionLevelInfo(s.level) || {}).rank === rank);
}

/**
 * The five tiles: `{rank, label, model, note, warn, working}`. `working`: the ids of the
 * working sessions, null when the activity is unknown (the count is then null: not said).
 */
export function levelTiles(view, working, names) {
  const nameOf = nameResolver(view, names);
  const byRank = new Map(((view && view.levels) || []).map((l) => [l.rank, l]));
  return COGNITIVE_TIERS.map((tier) => {
    const level = byRank.get(tier.rank) || null;
    const note = tileNote(tier, level, nameOf);
    return {
      rank: tier.rank,
      label: tier.label,
      model: level && level.chosen ? modelName(level.chosen.model, level.chosen.effort) : '—',
      note: note.text,
      warn: note.warn,
      working: working ? workingAt(view, tier.rank, working).length : null,
    };
  });
}

/** "↗ +4", "↘ −12" or "=" over 24 h; '' without a reference point. */
export function trendText(delta) {
  if (delta == null || !Number.isFinite(Number(delta))) return '';
  const n = Math.round(Number(delta));
  if (n === 0) return '=';
  return n > 0 ? `↗ +${n}` : `↘ −${-n}`;
}

/** The subscriptions, in the order they are picked: what each line of the panel says. */
export function accountLines(view, names, nowMs) {
  const nameOf = nameResolver(view, names);
  return ((view && view.accounts) || []).map((a) => ({
    provider: a.provider,
    name: nameOf(a.provider),
    order: a.order == null ? '–' : String(a.order),
    off: a.state !== 'active',
    state: a.state === 'suspended' ? tp('levels.suspended')
      : a.state === 'manual_only' ? tp('levels.manual') : '',
    pressure: a.pressure == null ? '—' : String(Math.round(a.pressure)),
    trend: trendText(a.trend_24h),
    used: a.used == null ? '—' : `${Math.round(a.used)} %`,
    reset: shortDueDate(a.resets_at, nowMs) || '—',
    history: Array.isArray(a.history) ? a.history : [],
  }));
}

/**
 * The trend line of a pressure history as SVG paths, `{line, area}`: 0 at the bottom, 100
 * (or the highest value) at the top. A null point breaks the line: a gap stays a gap.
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
function lineHref(l) {
  if (l.thread_id) return `/threads/${l.thread_id}`;
  return l.session_id ? `/sessions#s${l.session_id}` : null;
}

/**
 * The latest handoffs: who, how it was triggered, the model, and the one before (`from`) when
 * it changed.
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

const REASON_KEY = {
  best_quota: 'levels.r_chosen',
  runner_up: 'levels.r_next',
  saturated: 'levels.r_saturated',
  backup_provider: 'levels.r_backup',
  suspended: 'levels.r_suspended',
  manual_only: 'levels.r_manual',
  disabled: 'levels.r_disabled',
  zdr_excluded: 'levels.r_zdr',
  out_of_catalog: 'levels.r_absent',
};

/**
 * One level in detail: its candidates (`{model, account, why, won}`), the one really picked
 * first, then the sessions working at that level (`working`, plus `more` not shown).
 */
export function levelDetail(view, rank, working, names) {
  const nameOf = nameResolver(view, names);
  const level = ((view && view.levels) || []).find((l) => l.rank === rank) || null;
  const candidates = ((level && level.candidates) || []).map((c) => ({
    model: modelName(c.model, c.effort),
    account: nameOf(c.provider),
    why: REASON_KEY[c.reason] ? tp(REASON_KEY[c.reason], { p: Math.round(c.pressure || 0) }) : '',
    won: c.reason === 'best_quota',
  }));
  if (level && level.chosen && level.reason === 'fallback') {
    candidates.unshift({
      model: modelName(level.chosen.model, level.chosen.effort),
      account: nameOf(level.chosen.provider),
      why: tp('levels.r_fallback', { niveau: levelLabel(level.chosen.rank) }),
      won: true,
    });
  }
  const at = workingAt(view, rank, working).map(workingLine);
  return {
    label: (COGNITIVE_TIERS.find((t) => t.rank === rank) || {}).label || '',
    candidates,
    working: at.slice(0, WORKING_MAX),
    more: Math.max(0, at.length - WORKING_MAX),
  };
}
