/*
 * Agora v2 — the user's interface, plans.js:
 * the collapsible AI plan ribbon below the header navigation: one compact card per provider,
 * ordered by importance (primary subscriptions carrying the most 7-day token work first,
 * backup/free/trial accounts last). Urgency is conveyed by color, border emphasis and reset
 * countdown rather than position, keeping every subscription in a stable place.
 *
 * A fold/unfold toggle at the right collapses the ribbon into a single slim line of compact
 * chips (status dot, name, percentage, and urgent countdown or failure code), persisted per
 * device in localStorage (`agora.plans.folded`). Clicking any card or collapsed chip opens
 * a floating detail popover showing every scope and window, reset deadlines, the 7-day credit
 * curve (percentage points of the longest window burned per 4 h, one scale for every
 * subscription, last 24 h highlighted), the pace of the last 24 h in words, 30 min / 1 h /
 * 24 h trend deltas, measurement age, source and reliability. Colors follow the consumed
 * level alone (green, orange from 70 %, dark orange from 85 %, red when blocked).
 *
 * Stale or failing measure: the last real value stays visible, muted and hatched, with age
 * and short failure cause ("429"). Never invents figures: no derivative without its reference
 * points, no curve without quota readings; a failed poll preserves the last successful display.
 *
 * Data: GET /api/v3/ui/quotas, GET /api/v3/ui/quotas/history, GET /api/v3/activity/history
 * and GET /api/v3/ui/model-selection (for authoritative backup flags), fetched in parallel
 * every minute while the tab is visible. The same model-selection view feeds the
 * "Intelligence levels" summary: one button at the right of the ribbon opens a popover
 * with the 5 cognitive tiers (Fast / Standard / Advanced / Expert / Max), the (tool,
 * model) candidate each currently picks and why — pressure, quota wall with its reset,
 * backup or manual-only account — plus the other accounts as candidates not picked.
 *
 * Native ES module, no build tool; started by app.js on unlock (`showApp`), nothing at
 * module load.
 */

import { $, ago, api, clear, h, parse, span, when } from './core.js';
import { registerPoll } from './poll.js';
import { unfilteredPath } from './context-filter-pure.js';
import { REQUEST_HIST_MIN, SINCE_HIST_MIN, AGG_WEEK, WEEK_MIN, SLICES_WEEK,
         weekCreditBurn, creditCurveSummary, scopeCreditCurves, lastDayBurn, burnForecast,
         usageGap, blockState, shownWindows, shortWindow, tokensByProvider,
         weekMarkers, windowSerie, prevails, mainScope, normalizeScope, scopeLabel,
         readPlansFolded, writePlansFolded, weeklyTokenTotal, isBackupProvider,
         isManualOnlyProvider, isSuspendedProvider, ribbonKeepsAccount, bareSuspendedEntry, openRouterRequests, longestQuota, mostCriticalQuota,
         levelTier, orderProvidersByImportance } from './plan-metering.js';
import { shortDueDate, nextDelivery, COGNITIVE_TIERS, formatLevelCandidateReason,
         TOOL_OF_PROVIDER } from './model-selection-pure.js';
import { tp, currentAppLanguage } from './i18n-pure.js';
import { formatDecimal, formatInteger, formatTokensShort, formatPercent } from './formats-pure.js';

const POLL_MS = 60000;
const WINDOW_KEY = {
  '5h': 'machines.window_5h',
  week: 'machines.week',
  cycle: 'machines.window_cycle',
  jour: 'machines.window_day',
  day: 'machines.window_day',
};
const RELIABILITY_KEY = {
  official: 'machines.reliability_official',
  observed: 'machines.reliability_observed',
  assumed: 'machines.reliability_assumed',
};
const TAG = { '5h': '5 h' };
const windowName = (f) => (WINDOW_KEY[f] ? tp(WINDOW_KEY[f]) : f);
const reliabilityLabel = (f) => (RELIABILITY_KEY[f] ? tp(RELIABILITY_KEY[f]) : f);
const tagLabel = (f) => (
  f === 'week' ? tp('machines.week_short')
    : (f === 'jour' || f === 'day') ? tp('machines.day_short')
      : TAG[f] || f
);
const SVG_NS = 'http://www.w3.org/2000/svg';
const HISTO_H = 28;
const HISTO_PX = 160;

let timer = null;
let histLast = null;
let actLast = null;
let selLast = null;
let openProvider = null;
let levelsOpen = false;
let folded = false;
let wired = false;
let lastDraw = null;

/**
 * Display name for the header ribbon: "OpenRouter Free" for OpenRouter, the provider label
 * when the account label names an organization (e.g. enterprise Cursor), otherwise the first
 * word of the account label ("Claude", "GLM").
 */
function displayName(c) {
  if (c.provider === 'openrouter') return 'OpenRouter Free';
  if (c.provider === 'cursor' && c.provider_label) return c.provider_label;
  return String(c.label || c.provider_label || c.provider).trim().split(/\s+/)[0];
}

/** "in 2 h" / "past (10 min ago)": human-readable reset deadline for tooltips. */
function dueDate(iso) {
  const d = parse(iso);
  if (!d) return null;
  const s = (d.getTime() - Date.now()) / 1000;
  return s > 0 ? tp('machines.due_in', { duree: span(s) }) : tp('machines.past_reset', { ago: ago(iso) });
}

/** Ultra-compact reset countdown for cards and collapsed chips ("42m", "2h13", "4j"). */
function compactDue(iso, nowMs) {
  const s = shortDueDate(iso, nowMs);
  if (!s) return null;
  return s.replace(/\u00a0min$/, 'm').replace(/\u00a0h$/, 'h').replace(/\u00a0j$/, 'j').replace(/\u00a0/g, '');
}

/** Picks the account in `cs` carrying the freshest measure for `(scope, win)`. */
function windowAccount(cs, win, scope = null) {
  const want = scope == null ? null : normalizeScope(scope);
  let best = null;
  for (const c of cs) for (const q of c.quotas || []) {
    if (q.window !== win) continue;
    if (want !== null && normalizeScope(q.scope) !== want) continue;
    if (prevails(q, best && best.quota)) best = { compte: c, quota: q };
  }
  return best;
}

/** "+4 %" / "-15 %": signed trend delta text. */
function deltaText(v) {
  const n = Math.abs(v) < 10 ? Math.round(v * 10) / 10 : Math.round(v);
  const s = n > 0 ? '+' : n < 0 ? '−' : '';
  return `${s}${formatPercent(Math.abs(n), 1)}`;
}

/** A derivative pill ("+4 % / 30 min"), omitted when no reference point exists. */
function deltaPill(d, tag) {
  return d ? h('span', { class: 'f-delta' }, deltaText(d.v), h('i', { text: ` / ${tag}` })) : null;
}

function fmtPctCompact(v) {
  if (v == null) return '—';
  const rounded = v >= 10 || Math.abs(v - Math.round(v)) < 0.05 ? Math.round(v) : Math.round(v * 10) / 10;
  return formatPercent(rounded, 1);
}

function fmtPctTight(v) {
  if (v == null) return '—';
  const rounded = v >= 10 || Math.abs(v - Math.round(v)) < 0.05 ? Math.round(v) : Math.round(v * 10) / 10;
  return `${formatDecimal(rounded, 1)}%`;
}

function fmtFreeRequests(q) {
  const r = openRouterRequests(q);
  if (!r) return '—';
  return `${formatInteger(r.used)} / ${formatInteger(r.limit)}`;
}

function tierBadgeLabel(tier) {
  if (tier === 'blocked') return tp('forfaits.state_blocked');
  if (tier === 'crit') return tp('forfaits.state_crit');
  if (tier === 'warn') return tp('forfaits.state_warn');
  if (tier === 'stale') return tp('forfaits.state_stale');
  if (tier === 'warm') return tp('forfaits.state_warm');
  return tp('forfaits.state_open');
}

/** Runs of consecutive readable buckets of `points` within [from, to). */
function runsOf(points, from, to) {
  const out = [];
  let cur = null;
  for (let k = from; k < to; k++) {
    if (points[k] == null) { cur = null; continue; }
    if (!cur) { cur = []; out.push(cur); }
    cur.push(k);
  }
  return out;
}

/** The shared frame of a week curve: the veil over the last 24 h, the baseline, day ticks. */
function curveFrame(svg, width) {
  const { bande24h: strip24h, coches: ticks } = weekMarkers(width);
  if (strip24h) {
    const r = document.createElementNS(SVG_NS, 'rect');
    r.setAttribute('x', String(strip24h.x));
    r.setAttribute('y', '2');
    r.setAttribute('width', String(strip24h.largeur));
    r.setAttribute('height', String(HISTO_H - 3));
    r.setAttribute('class', 'fc-strip-24h');
    svg.appendChild(r);
  }
  const base = document.createElementNS(SVG_NS, 'line');
  base.setAttribute('x1', '0');
  base.setAttribute('x2', String(width));
  base.setAttribute('y1', String(HISTO_H - 1));
  base.setAttribute('y2', String(HISTO_H - 1));
  base.setAttribute('class', 'fc-base');
  svg.appendChild(base);
  for (const { x, recent, bord: edge } of ticks) {
    const t = document.createElementNS(SVG_NS, 'line');
    t.setAttribute('x1', String(x));
    t.setAttribute('x2', String(x));
    t.setAttribute('y1', recent ? '5' : String(HISTO_H - 1 - (edge ? 5.5 : 3.2)));
    t.setAttribute('y2', String(HISTO_H - 1));
    t.setAttribute('class', `fc-day${recent ? ' fc-day-24h' : edge ? ' fc-day-bord' : ''}`);
    svg.appendChild(t);
  }
}

/** An empty week-curve canvas: viewBox, size, class, role and the shared frame. */
function curveSvg(extraClass, aria) {
  const width = SLICES_WEEK;
  const svg = document.createElementNS(SVG_NS, 'svg');
  svg.setAttribute('viewBox', `0 0 ${width} ${HISTO_H}`);
  svg.setAttribute('width', String(HISTO_PX));
  svg.setAttribute('height', String(HISTO_H));
  svg.setAttribute('class', `f-curve${extraClass ? ` ${extraClass}` : ''}`);
  svg.setAttribute('role', 'img');
  if (aria) svg.setAttribute('aria-label', aria);
  curveFrame(svg, width);
  return svg;
}

/**
 * 7-day credit sparkline: 42 four-hour points of percentage points burned on the longest
 * window, last 24 h highlighted, daily ticks along the baseline, dot at now. The top of the
 * frame is this curve's own peak (a stand-in of 1 only when nothing burned at all): each
 * subscription reads on its own scale, its peak written beside it.
 * A bucket without any reading (null) breaks the line: a gap stays a gap.
 */
function weekCurve(points) {
  const summary = creditCurveSummary(points);
  if (!summary) return null;
  const n = points.length;
  const width = SLICES_WEEK;
  const pic = summary.peak || 1;
  const svg = curveSvg(null, tp('forfaits.week_aria', { total: formatPercent(summary.total, 1) }));
  const X = (k) => (n > 1 ? width * k / (n - 1) : width);
  const Y = (v) => (HISTO_H - 3) * (1 - v / pic) + 1.5;
  const runs = (from, to) => runsOf(points, from, to);
  const line = (run) => run.map((k, i) => `${i ? 'L' : 'M'}${X(k).toFixed(1)} ${Y(points[k]).toFixed(1)}`).join('');
  for (const run of runs(0, n)) {
    if (run.length < 2) continue;
    const area = document.createElementNS(SVG_NS, 'path');
    const x0 = X(run[0]).toFixed(1);
    const x1 = X(run[run.length - 1]).toFixed(1);
    area.setAttribute('d', `${line(run)}L${x1} ${HISTO_H - 1}L${x0} ${HISTO_H - 1}Z`);
    area.setAttribute('class', 'fc-area');
    svg.appendChild(area);
  }
  const nbDay = Math.max(1, Math.round(24 / AGG_WEEK));
  for (const [from, to, cls] of [[0, n - nbDay + 1, 'fc-line'], [n - nbDay, n, 'fc-line fc-line-day']]) {
    for (const run of runs(Math.max(0, from), to)) {
      if (run.length < 2) continue;
      const p = document.createElementNS(SVG_NS, 'path');
      p.setAttribute('d', line(run));
      p.setAttribute('class', cls);
      svg.appendChild(p);
    }
  }
  for (let k = 0; k < n; k++) {
    if (points[k] == null) continue;
    const c = document.createElementNS(SVG_NS, 'circle');
    c.setAttribute('cx', X(k).toFixed(1));
    c.setAttribute('cy', Y(points[k]).toFixed(1));
    c.setAttribute('r', k === n - 1 ? '1.8' : '1.2');
    c.setAttribute('class', `fc-point${k >= n - nbDay ? ' fc-point-day' : ''}${k === n - 1 ? ' fc-point-end' : ''}`);
    svg.appendChild(c);
  }
  return { svg, total: summary.total, pic: summary.peak };
}

/**
 * The multi-scope sheet's "Activity 7 days": one line per scope, superposed in one frame,
 * two colors, all curves on one shared vertical scale (the top is the highest peak across
 * scopes) so relative heights stay honest without per-curve numbers. No area fill
 * (superposed areas would hide each other) and no per-day variant:
 * the color tells the scope, the veil over the last 24 h tells today.
 */
function weekCurveScopes(curves) {
  const width = SLICES_WEEK;
  const svg = curveSvg('f-curve-scopes', tp('forfaits.week_scopes_aria', { n: curves.length }));
  const legend = [];
  const sharedPeak = Math.max(1, ...curves.map((c) => c.peak || 0));
  curves.forEach((c, i) => {
    const cls = i % 2 ? 'b' : 'a';
    const n = c.points.length;
    const X = (k) => (n > 1 ? width * k / (n - 1) : width);
    const Y = (v) => (HISTO_H - 3) * (1 - v / sharedPeak) + 1.5;
    const line = (run) => run.map((k, j) => `${j ? 'L' : 'M'}${X(k).toFixed(1)} ${Y(c.points[k]).toFixed(1)}`).join('');
    let end = null;
    for (const run of runsOf(c.points, 0, n)) {
      end = run[run.length - 1];
      if (run.length < 2) continue;
      const p = document.createElementNS(SVG_NS, 'path');
      p.setAttribute('d', line(run));
      p.setAttribute('class', `fc-line fc-scope-${cls}`);
      svg.appendChild(p);
    }
    if (end != null) {
      const dot = document.createElementNS(SVG_NS, 'circle');
      dot.setAttribute('cx', X(end).toFixed(1));
      dot.setAttribute('cy', Y(c.points[end]).toFixed(1));
      dot.setAttribute('r', '1.8');
      dot.setAttribute('class', `fc-point fc-scope-${cls} fc-point-end`);
      svg.appendChild(dot);
    }
    legend.push({ cls, scope: c.scope, peak: c.peak });
  });
  return { svg, legend };
}

/** The pace line of the detail popover, from the last 24 h burn of the longest window. */
function forecastText(f) {
  if (!f) return '';
  if (f.kind === 'full') return '';
  if (f.kind === 'idle') return tp('forfaits.pace_idle');
  if (f.kind === 'holds') return tp('forfaits.pace_holds');
  return tp('forfaits.pace_exhausts', { dans: span(f.inS) });
}

function chevronSvg(up) {
  const svg = document.createElementNS(SVG_NS, 'svg');
  svg.setAttribute('viewBox', '0 0 16 16');
  svg.setAttribute('aria-hidden', 'true');
  const p = document.createElementNS(SVG_NS, 'path');
  p.setAttribute('d', up ? 'M3.5 10 8 5.5 12.5 10' : 'M3.5 6 8 10.5 12.5 6');
  svg.appendChild(p);
  return svg;
}

/** Builds the display model of one provider from its accounts, quota history and 7-day usage. */
function buildProviderModel(cs, hist, usage, backupProviders, manualOnlyProviders, nowMs) {
  const { qs, montrees: shown, groupes: groups, fraiche: fresh } = shownWindows(cs);
  if (!qs.length) return null;
  const prov = cs[0].provider;
  const isFreeRequests = prov === 'openrouter';
  const name = displayName(cs[0]);
  const { ageS, perimee: stale, cause, degrade } = blockState(cs, nowMs);
  // Headline figures (collapsed chip, expanded card number, color, reset) follow the
  // primary scope (first group in canonical scope order); secondary scopes stay visible
  // in the card bars, subtitle, and detail sheet.
  const primaryQuotas = groups.length ? groups[0].quotas : shown;
  const binding = mostCriticalQuota(primaryQuotas, nowMs, degrade);
  const bindingPct = binding && binding.unit !== 'amount' ? Math.round(binding.utilization * 10) / 10 : null;
  const state = levelTier(binding, degrade);
  const bindingResetShort = binding ? compactDue(binding.resets_at, nowMs) : null;
  const bindingWindow = binding ? tagLabel(binding.window) : '';

  const longest = longestQuota(primaryQuotas) || binding;
  const longestPct = longest && longest.unit !== 'amount' ? Math.round(longest.utilization * 10) / 10 : null;
  const longestState = levelTier(longest, degrade);
  const longestResetShort = longest ? compactDue(longest.resets_at, nowMs) : null;

  const scopesSummary = groups.map((g) => {
    const worst = mostCriticalQuota(g.quotas, nowMs, degrade) || g.quotas[0];
    const pct = worst.unit === 'amount' ? null : Math.round(worst.utilization * 10) / 10;
    return {
      scope: g.scope,
      label: g.scope ? scopeLabel(g.scope, { short: true }) : tp('forfaits.scope_general_short'),
      window: worst.window,
      windowTag: tagLabel(worst.window),
      usedPct: pct,
      tier: levelTier(worst, degrade),
    };
  });

  const trendScope = mainScope(cs, nowMs);
  const win = shortWindow(cs, nowMs, trendScope);
  const ctend = win && windowAccount(cs, win, trendScope);
  const seriesEntry = windowSerie(ctend && ctend.compte, hist, win, nowMs, REQUEST_HIST_MIN, trendScope);
  const deltas = degrade ? [] : [
    [usageGap(seriesEntry, nowMs, 30), '30 min'],
    [usageGap(seriesEntry, nowMs, 60), '1 h'],
    [usageGap(seriesEntry, nowMs, SINCE_HIST_MIN), '24 h'],
  ].filter(([d]) => d != null);

  const tokens = usage && usage.get(prov);
  const tokens7d = weeklyTokenTotal(tokens);
  // The 7-day curve reads the credit burned on the longest window (no percentage for the free
  // OpenRouter requests: no curve there).
  const accountIds = cs.map((c) => c.id);
  const credit = !isFreeRequests && longest && longest.unit !== 'amount'
    ? weekCreditBurn(accountIds, hist, longest.window, nowMs)
    : null;
  // The detail sheet of a multi-scope subscription draws one curve per scope, each on its
  // own scale; the banner keeps the single merged curve (the most loaded bucket).
  const creditScopes = credit && groups.length > 1
    ? scopeCreditCurves(groups.map((g) => g.scope ?? ''), accountIds, hist, longest.window, nowMs)
    : null;
  const forecast = credit && !degrade
    ? burnForecast(longest, lastDayBurn(weekCreditBurn(accountIds, hist, longest.window, nowMs,
      { scope: longest.scope ?? '' })), nowMs)
    : null;
  const backup = isBackupProvider(cs, backupProviders);
  const manualOnly = isManualOnlyProvider(cs, manualOnlyProviders);
  const suspended = isSuspendedProvider(cs);
  const plan = cs.map((c) => c.plan).find(Boolean) || null;
  const fullLabel = cs.map((c) => c.label || c.provider_label || c.provider).join(' + ');

  return {
    provider: prov,
    isFreeRequests,
    name,
    plan,
    fullLabel,
    backup,
    manualOnly,
    suspended,
    tokens7d,
    cs,
    qs,
    shown,
    groups,
    fresh,
    binding,
    bindingPct,
    bindingWindow,
    bindingResetShort,
    longest,
    longestPct,
    longestState,
    longestResetShort,
    scopesSummary,
    state,
    ageS,
    stale,
    cause,
    degrade,
    credit,
    creditScopes,
    forecast,
    deltas,
  };
}

/** Concise window subtitle shown on the expanded card, making 5 h vs week limits explicit. */
function cardSubtitle(item) {
  if (item.degrade) {
    const head = item.cause || tp('forfaits.stale_short');
    return item.ageS != null ? `${head} · ${span(item.ageS)}` : head;
  }
  if (item.isFreeRequests) {
    return tp('forfaits.free_requests_sub');
  }
  if (item.scopesSummary.length > 1) {
    const compactScope = (lbl) => (lbl === 'Cl·GPT' ? 'Cl·G' : lbl === 'Fable' ? 'Fab' : lbl.replace(/\.$/, ''));
    return item.scopesSummary.map((s) => {
      const winPart = s.window === '5h' ? ' 5h' : '';
      return `${compactScope(s.label)}${winPart} ${fmtPctTight(s.usedPct)}`;
    }).join(' · ');
  }
  if (item.shown.length > 1) {
    return item.shown.map((q) => `${tagLabel(q.window)} ${fmtPctTight(q.utilization)}`).join(' · ');
  }
  return item.bindingWindow;
}

/** Native hover summary so a quick mouseover shows exact reset times without even clicking. */
function cardTitle(item) {
  const lines = [
    item.isFreeRequests
      ? `${item.name} · ${tp('forfaits.free_tag')}`
      : item.cs.map((c) => `${c.provider_label || c.provider} · ${c.label}`).join(' + '),
    ...item.qs.map((q) => {
      const val = item.isFreeRequests
        ? tp('forfaits.free_requests_detail', { count: fmtFreeRequests(q) })
        : (q.unit === 'amount' ? formatDecimal(q.utilization, 1) : formatPercent(q.utilization, 1));
      const sc = normalizeScope(q.scope);
      const label = sc ? `${scopeLabel(sc)} · ${windowName(q.window)}` : windowName(q.window);
      return `${label} : ${val}`
        + (q.resets_at ? ` — ${tp('forfaits.resets_at', { quand: when(q.resets_at) })} (${dueDate(q.resets_at)})` : '');
    }),
  ];
  if (item.suspended) lines.push(tp('forfaits.suspended_tip'));
  else if (item.manualOnly) lines.push(tp('forfaits.manual_tip'));
  if (item.cause) lines.push(tp('forfaits.measure_failing', { cause: item.cause }));
  return lines.join('\n');
}

/** Floating detail popover opened when clicking a card or a collapsed chip. */
function renderDetailPopover(item, nowMs, onClose) {
  const pop = h('div', {
    class: 'pl-pop',
    role: 'dialog',
    'aria-label': tp('forfaits.detail_aria', { nom: item.name }),
  });
  const sub = item.isFreeRequests
    ? tp('forfaits.free_tag')
    : (item.fullLabel !== item.name ? item.fullLabel : (item.plan || ''));
  pop.appendChild(h('div', { class: 'pl-pop-head' },
    h('div', { class: 'pl-pop-title' },
      h('b', { text: item.name }),
      sub ? h('span', { class: 'pl-pop-sub', text: sub }) : null),
    item.suspended ? h('span', { class: 'pl-badge is-suspended', text: tp('forfaits.suspended_tag') })
      : item.manualOnly ? h('span', { class: 'pl-badge is-manual', text: tp('forfaits.manual_tag') }) : null,
    h('span', { class: `pl-badge is-${item.state}`, text: tierBadgeLabel(item.state) }),
    h('button', {
      class: 'pl-pop-close', type: 'button',
      'aria-label': tp('forfaits.close'), text: '✕', onclick: onClose,
    })));

  const body = h('div', { class: 'pl-pop-body' });
  for (const g of item.groups) {
    const grp = h('div', { class: 'pl-pop-group' });
    if (g.scope) grp.appendChild(h('div', { class: 'pl-pop-scope', text: scopeLabel(g.scope) }));
    for (const q of g.quotas) {
      const amount = q.unit === 'amount';
      const pct = amount ? null : Math.round(q.utilization * 10) / 10;
      const tier = levelTier(q, item.degrade);
      const reset = shortDueDate(q.resets_at, nowMs);
      const valText = item.isFreeRequests
        ? fmtFreeRequests(q)
        : amount ? formatDecimal(q.utilization, 1)
          : `${q.reliability === 'assumed' ? '≈ ' : ''}${fmtPctCompact(pct)}`;
      const resetTitle = q.resets_at ? `${tp('forfaits.resets_at', { quand: when(q.resets_at) })} (${dueDate(q.resets_at)})` : null;
      grp.appendChild(h('div', { class: 'pl-pop-win' },
        h('span', { class: 'pl-pop-tag', text: tagLabel(q.window) }),
        amount ? h('span') : h('span', { class: 'pl-gauge-bar', 'aria-hidden': 'true' },
          h('span', { class: `pl-gauge-fill is-${tier}`, style: `width:${Math.max(0, Math.min(100, pct ?? 0))}%` })),
        h('span', { class: `pl-pop-pct is-${tier}`, text: valText }),
        reset ? h('span', {
          class: `pl-pop-reset${tier === 'blocked' ? ' is-blocked' : tier === 'crit' ? ' is-crit' : tier === 'warn' ? ' is-warn' : ''}`,
          title: resetTitle,
          text: `↻ ${reset}`,
        }) : h('span', { class: 'pl-pop-reset', text: '' })));
    }
    body.appendChild(grp);
  }

  const curve = item.credit ? weekCurve(item.credit) : null;
  // A multi-scope sheet draws one curve per scope, superposed, on one shared scale; the
  // header keeps the merged peak (the most loaded reading).
  const scopesDraw = curve && item.creditScopes ? weekCurveScopes(item.creditScopes) : null;
  const pace = forecastText(item.forecast);
  if (curve || item.deltas.length || pace) {
    const trend = h('div', { class: 'pl-pop-trend' });
    const headRight = curve
      ? tp('forfaits.credit_peak', { total: formatPercent(curve.total, 1), pic: formatPercent(curve.pic, 1) })
      : tp('forfaits.recent_deltas');
    const tokensTip = item.tokens7d > 0 ? tp('forfaits.tokens_7d_tip', { total: formatTokensShort(item.tokens7d) }) : null;
    trend.appendChild(h('div', { class: 'pl-pop-trend-head' },
      h('strong', { text: curve ? tp('forfaits.activity_7d') : tp('forfaits.recent_deltas') }),
      curve ? h('span', { text: headRight, title: tokensTip }) : null));
    if (scopesDraw) {
      trend.appendChild(h('div', { class: 'pl-pop-curve' },
        h('span', { class: 'f-curve-frame', 'aria-hidden': 'true' },
          scopesDraw.svg,
          h('span', { class: 'fc-rep fc-rep-7j', text: tp('forfaits.seven_days') }),
          h('span', { class: 'fc-rep fc-rep-24h', text: '24h' })),
        h('span', { class: 'pl-pop-curve-leg', role: 'img', 'aria-label': tp('forfaits.week_scopes_aria', { n: scopesDraw.legend.length }) },
          ...scopesDraw.legend.map((l) => h('span', { class: 'fc-leg' },
            h('span', { class: `fc-leg-dot ${l.cls}`, 'aria-hidden': 'true' }),
            (l.scope ? scopeLabel(l.scope, { short: true }) : tp('forfaits.scope_general_short')))))));
    } else if (curve) {
      trend.appendChild(h('div', { class: 'pl-pop-curve' },
        h('span', { class: 'f-curve-frame', 'aria-hidden': 'true' },
          curve.svg,
          h('span', { class: 'fc-rep fc-rep-7j', text: tp('forfaits.seven_days') }),
          h('span', { class: 'fc-rep fc-rep-24h', text: '24h' }))));
    }
    if (item.deltas.length) {
      trend.appendChild(h('div', { class: 'pl-pop-deltas' },
        ...item.deltas.map(([d, tag]) => deltaPill(d, tag))));
    }
    if (pace) trend.appendChild(h('div', { class: 'pl-pop-pace', text: pace }));
    body.appendChild(trend);
  }

  const measured = item.fresh && parse(item.fresh.measured_at);
  const measuredTxt = measured
    ? tp('machines.quota_measured', {
      ago: ago(item.fresh.measured_at),
      quand: when(item.fresh.measured_at),
      par: item.fresh.machine ? tp('machines.quota_by', { machine: item.fresh.machine }) : '',
    })
    : '';
  const relTxt = item.fresh && item.fresh.reliability
    ? reliabilityLabel(item.fresh.reliability)
      + (item.fresh.reliability === 'assumed' ? tp('forfaits.estimate_note') : '')
    : '';
  body.appendChild(h('div', { class: 'pl-pop-foot' },
    item.cause
      ? h('span', { class: 'pl-pop-err', text: tp('forfaits.measure_failing', { cause: item.cause }) })
      : h('span', { text: measuredTxt }),
    relTxt ? h('span', { text: relTxt }) : null));
  // The screen of the subscriptions holds what the sheet sums up: each account, its
  // machines, "Manual only", the attachments. Following the link closes the sheet.
  body.appendChild(h('a', { class: 'pl-pop-open', href: '/subscriptions',
    onclick: () => { openProvider = null; if (lastDraw) lastDraw(); } }, tp('forfaits.open_subscriptions'), ' →'));

  pop.appendChild(body);
  return pop;
}

/** Positions the floating detail popover centered beneath the clicked trigger, clamped in view. */
function positionPopover(pop, host, anchor) {
  if (!pop || !host || !anchor) return;
  if (globalThis.matchMedia && globalThis.matchMedia('(max-width: 640px)').matches) {
    pop.style.left = '';
    pop.style.right = '';
    return;
  }
  const hr = host.getBoundingClientRect();
  const ar = anchor.getBoundingClientRect();
  const pw = pop.offsetWidth || 416;
  const vw = globalThis.innerWidth || 1920;
  let desiredLeft = ar.left + ar.width / 2 - pw / 2;
  desiredLeft = Math.max(16, Math.min(vw - pw - 16, desiredLeft));
  pop.style.right = 'auto';
  pop.style.left = `${Math.round(desiredLeft - hr.left)}px`;
}

function renderCard(item, expanded, onToggle) {
  const card = h('button', {
    class: `pl-card is-${item.state}${item.isFreeRequests ? ' is-free' : ''}${item.manualOnly ? ' is-manual' : item.backup ? ' is-backup' : ''}`,
    type: 'button',
    dataset: { provider: item.provider },
    title: cardTitle(item),
    'aria-haspopup': 'dialog',
    'aria-expanded': expanded ? 'true' : 'false',
    onclick: onToggle,
  });
  const topVal = item.isFreeRequests ? fmtFreeRequests(item.binding) : fmtPctTight(item.bindingPct);
  const top = h('div', { class: 'pl-top' },
    h('span', { class: 'pl-name', text: item.name }),
    h('span', { class: 'pl-pct', text: topVal }));

  const bars = h('div', { class: 'pl-bars', 'aria-hidden': 'true' });
  if (item.scopesSummary.length > 1) {
    for (const s of item.scopesSummary) {
      bars.appendChild(h('span', { class: 'pl-gauge-bar' },
        h('span', { class: `pl-gauge-fill is-${s.tier}`, style: `width:${Math.max(0, Math.min(100, s.usedPct ?? 0))}%` })));
    }
  } else {
    bars.appendChild(h('span', { class: 'pl-gauge-bar' },
      h('span', { class: `pl-gauge-fill is-${item.state}`, style: `width:${Math.max(0, Math.min(100, item.bindingPct ?? 0))}%` })));
  }

  const meta = h('div', { class: 'pl-meta' },
    h('span', { class: 'pl-sub', text: cardSubtitle(item) }),
    item.bindingResetShort && !item.degrade
      ? h('span', { class: 'pl-reset', text: `↻${item.bindingResetShort}` })
      : null);

  card.append(top, bars, meta);
  return card;
}

function renderChip(item, expanded, onToggle) {
  const chipState = item.longestState;
  const showUrgentReset = (chipState === 'blocked' || chipState === 'crit' || chipState === 'warn')
    && item.longestResetShort;
  const extra = item.degrade ? (item.cause || (item.ageS != null ? span(item.ageS) : null))
    : showUrgentReset ? `↻${item.longestResetShort}`
      : item.isFreeRequests ? tp('forfaits.free_tag') : null;
  const chipVal = item.isFreeRequests ? fmtFreeRequests(item.longest) : fmtPctTight(item.longestPct);
  return h('button', {
    class: `pl-chip is-${chipState}${item.manualOnly ? ' is-manual' : item.backup ? ' is-backup' : ''}`,
    type: 'button',
    dataset: { provider: item.provider },
    title: cardTitle(item),
    'aria-haspopup': 'dialog',
    'aria-expanded': expanded ? 'true' : 'false',
    onclick: onToggle,
  },
  h('span', { class: `pl-dot is-${chipState}`, 'aria-hidden': 'true' }),
  h('span', { class: 'pl-chip-name', text: item.name }),
  h('span', { class: 'pl-chip-pct', text: chipVal }),
  extra ? h('span', { class: 'pl-chip-extra', text: extra }) : null);
}

/**
 * A suspended provider, folded (chip) or unfolded (card): greyed out, its name alone under a
 * single neutral line, with no status dot, percentage nor reset — the tooltip and the detail
 * popover keep them. A hidden word puts "suspended" in the accessible name. With no quota
 * window there is no detail to open: a plain label instead of a button.
 */
function renderSuspended(item, expanded, onToggle) {
  const label = [
    h('span', { class: folded ? 'pl-chip-name' : 'pl-name', text: item.name }),
    h('span', { class: 'pl-sr', text: ` — ${tp('forfaits.suspended_tag')}` }),
  ];
  const cls = `${folded ? 'pl-chip' : 'pl-card'} is-suspended`;
  if (item.bare) {
    return h('span', { class: `${cls} pl-bare`, title: tp('forfaits.suspended_tip'),
      dataset: { provider: item.provider } }, ...label);
  }
  return h('button', {
    class: cls,
    type: 'button',
    dataset: { provider: item.provider },
    title: cardTitle(item),
    'aria-haspopup': 'dialog',
    'aria-expanded': expanded ? 'true' : 'false',
    onclick: onToggle,
  }, ...label);
}

// -- the intelligence levels of the arbitration ---------------------------------------------
//
// The 5 cognitive tiers (Fast / Standard / Advanced / Expert / Max), each with the
// (tool, model) candidate that currently wins and why — quota pressure, quota wall with
// its reset, backup or manual-only account — then the other accounts as candidates not
// picked, each with its own reason. Everything comes from the already-fetched
// GET /api/v3/ui/model-selection; nothing is invented: without a winner, the tier says so.

/** The account of `accounts` serving `provider`, or null. */
function accountOf(accounts, provider) {
  return provider ? (accounts.find((a) => a.provider === provider) || null) : null;
}

/** The compact "tool · model" of a candidate line, its tool alone without a model. */
function candidateLabel(tool, model) {
  return model ? `${tool} · ${model}` : tool;
}

/**
 * The candidate lines of one tier from the arbitration view: the effective winner first
 * (the fallback when the tier's own model sits at its quota wall), the wall itself as a
 * line when there is one, then the other accounts, each with its reason in words.
 */
function tierCandidates(entry, accounts) {
  const lang = currentAppLanguage();
  const lines = [];
  // The effective winner: the fallback when the tier's own model sits at its quota wall —
  // except the reserved rank (50), never replaced: at the wall, it cannot be picked.
  const reservedWall = !!(entry && entry.saturated && Number(entry.rank) === 50);
  const winner = reservedWall ? null
    : entry && entry.saturated && entry.fallback ? entry.fallback
      : entry && entry.choice;
  if (winner) {
    const account = accountOf(accounts, winner.provider || winner.tool_account);
    const reset = account ? nextDelivery(account.windows || []) : null;
    lines.push({
      tool: winner.tool || TOOL_OF_PROVIDER[winner.provider || winner.tool_account] || '',
      model: winner.model,
      won: true,
      reason: formatLevelCandidateReason({ won: true, pressure: winner.pressure,
        reset_in: reset && reset.dans }, lang),
    });
  } else if (entry && !entry.saturated) {
    lines.push({ tool: '', model: '', won: false, none: true,
      reason: tp('forfaits.levels_no_winner') });
  }
  if (entry && entry.saturated) {
    const account = accountOf(accounts, entry.tool_account);
    const reset = account ? nextDelivery(account.windows || []) : null;
    lines.push({
      tool: entry.tool || TOOL_OF_PROVIDER[entry.tool_account] || '',
      model: entry.model,
      won: false, wall: true,
      reason: formatLevelCandidateReason({ won: true, saturated: true,
        reserved: reservedWall, pressure: entry.pressure,
        reset_in: reset && reset.dans }, lang),
    });
  }
  const winProvider = winner && (winner.provider || winner.tool_account);
  for (const a of accounts) {
    if (winProvider && a.provider === winProvider) continue;
    const reset = nextDelivery(a.windows || []);
    lines.push({
      tool: TOOL_OF_PROVIDER[a.provider] || a.provider,
      model: '',
      won: false,
      reason: formatLevelCandidateReason({ saturated: !!a.saturated, backup: !!a.backup,
        suspended: !!a.suspended, manual_only: !!a.manual_only, pressure: a.pressure, reset_in: reset && reset.dans }, lang),
    });
  }
  return lines;
}

/** One tier row of the levels popover: its head (rank, label, description), then its lines. */
function renderLevelTier(tier, entry, accounts) {
  const lines = tierCandidates(entry, accounts);
  const row = h('div', { class: 'pl-level' },
    h('div', { class: 'pl-level-head' },
      h('span', { class: 'pl-level-rank', text: String(tier.rank) }),
      h('span', { class: 'pl-level-name', text: tier.label }),
      h('span', { class: 'pl-level-help', text: ` — ${tier.help}` })));
  for (const l of lines) {
    row.appendChild(h('div', { class: `pl-level-line${l.won ? ' is-winner' : l.wall ? ' is-wall' : l.none ? ' is-none' : ''}`,
      title: l.none ? l.reason : candidateLabel(l.tool, l.model) },
      h('span', { class: 'pl-level-mark', 'aria-hidden': 'true',
        text: l.won ? '▸' : l.wall ? '⚠' : l.none ? '—' : '·' }),
      h('span', { class: 'pl-level-cand', text: l.none ? l.reason : candidateLabel(l.tool, l.model) }),
      l.none ? null : h('span', { class: 'pl-level-why', text: l.reason })));
  }
  return row;
}

/** The "Intelligence levels" popover of the ribbon, from the arbitration view. */
function renderLevelsPopover(onClose) {
  const accounts = (selLast && selLast.tool_accounts) || [];
  const levels = (selLast && selLast.levels) || {};
  const pop = h('div', {
    class: 'pl-pop pl-levels-pop',
    role: 'dialog',
    'aria-label': tp('forfaits.levels_aria'),
  });
  pop.appendChild(h('div', { class: 'pl-pop-head' },
    h('div', { class: 'pl-pop-title' },
      h('b', { text: tp('forfaits.levels_title') })),
    h('button', {
      class: 'pl-pop-close', type: 'button',
      'aria-label': tp('forfaits.close'), text: '✕', onclick: onClose,
    })));
  const list = h('div', { class: 'pl-levels' });
  for (const tier of COGNITIVE_TIERS) {
    list.appendChild(renderLevelTier(tier, levels[tier.rank] || levels[String(tier.rank)] || null, accounts));
  }
  pop.appendChild(list);
  return pop;
}

function renderRibbon(el, ordered, nowMs) {
  el.classList.add('pl-host');
  el.classList.toggle('is-folded', folded);
  clear(el);
  if (!ordered.length) {
    el.hidden = true;
    return;
  }

  const track = h('div', { class: 'pl-track', role: 'region', 'aria-label': tp('forfaits.ribbon_aria') });
  let activeAnchor = null;
  let activeItem = null;
  let separatedBackup = false;
  let separatedManual = false;
  const hasPrimary = ordered.some((i) => !i.backup && !i.manualOnly);
  const hasNonManual = ordered.some((i) => !i.manualOnly);

  for (const item of ordered) {
    if (!item.suspended && !item.manualOnly && item.backup && hasPrimary && !separatedBackup) {
      separatedBackup = true;
      track.appendChild(h('div', { class: 'pl-sep', 'aria-hidden': 'true' }));
      track.appendChild(h('span', { class: 'pl-group-tag', text: tp('forfaits.backup_tag') }));
    }
    if (!item.suspended && item.manualOnly && hasNonManual && !separatedManual) {
      separatedManual = true;
      track.appendChild(h('div', { class: 'pl-sep', 'aria-hidden': 'true' }));
      track.appendChild(h('span', { class: 'pl-group-tag', text: tp('forfaits.manual_tag') }));
    }
    const expanded = openProvider === item.provider;
    const onToggle = (ev) => {
      ev.stopPropagation();
      openProvider = openProvider === item.provider ? null : item.provider;
      levelsOpen = false;
      if (lastDraw) lastDraw();
    };
    const node = item.suspended ? renderSuspended(item, expanded, onToggle)
      : folded ? renderChip(item, expanded, onToggle) : renderCard(item, expanded, onToggle);
    if (expanded) {
      activeAnchor = node;
      activeItem = item;
    }
    track.appendChild(node);
  }

  const foldLabel = folded ? tp('forfaits.unfold') : tp('forfaits.fold');
  const foldBtn = h('button', {
    class: 'pl-fold-btn',
    type: 'button',
    'aria-expanded': folded ? 'false' : 'true',
    'aria-label': foldLabel,
    title: foldLabel,
    onclick: (ev) => {
      ev.stopPropagation();
      folded = !folded;
      writePlansFolded(globalThis.localStorage, folded);
      if (lastDraw) lastDraw();
    },
  }, chevronSvg(!folded));

  // The "Intelligence levels" summary: a discreet button at the right of the ribbon, as
  // soon as the arbitration view says anything (hidden without it — nothing invented).
  const levelsKnown = Object.keys((selLast && selLast.levels) || {}).length > 0;
  const levelsBtn = levelsKnown ? h('button', {
    class: 'pl-levels-btn',
    type: 'button',
    'aria-haspopup': 'dialog',
    'aria-expanded': levelsOpen ? 'true' : 'false',
    'aria-label': tp('forfaits.levels_btn_aria'),
    title: tp('forfaits.levels_btn_aria'),
    onclick: (ev) => {
      ev.stopPropagation();
      openProvider = null;
      levelsOpen = !levelsOpen;
      if (lastDraw) lastDraw();
    },
  }, tp('forfaits.levels_btn')) : null;

  el.appendChild(h('div', { class: 'pl-bar' }, track, levelsBtn, foldBtn));

  if (activeItem) {
    const pop = renderDetailPopover(activeItem, nowMs, () => {
      openProvider = null;
      if (lastDraw) lastDraw();
    });
    el.appendChild(pop);
    requestAnimationFrame(() => positionPopover(pop, el, activeAnchor));
  }
  if (levelsOpen && levelsBtn) {
    const pop = renderLevelsPopover(() => {
      levelsOpen = false;
      if (lastDraw) lastDraw();
    });
    el.appendChild(pop);
    requestAnimationFrame(() => positionPopover(pop, el, levelsBtn));
  }
  el.hidden = false;
}

function wireInteractions() {
  if (wired) return;
  wired = true;
  document.addEventListener('click', (ev) => {
    if ((openProvider || levelsOpen) && !ev.target.closest('#forfaits')) {
      openProvider = null;
      levelsOpen = false;
      if (lastDraw) lastDraw();
    }
  });
  document.addEventListener('keydown', (ev) => {
    if (ev.key !== 'Escape' || (!openProvider && !levelsOpen)) return;
    const target = openProvider ? $(`#forfaits [data-provider="${openProvider}"]`)
      : $('.pl-levels-btn', $('#forfaits') || document);
    openProvider = null;
    levelsOpen = false;
    if (lastDraw) lastDraw();
    if (target) target.focus();
  });
  globalThis.addEventListener('resize', () => {
    if (!openProvider && !levelsOpen) return;
    const host = $('#forfaits');
    const pop = host && $('.pl-pop', host);
    const anchor = host && (openProvider
      ? $(`[data-provider="${openProvider}"]`, host) : $('.pl-levels-btn', host));
    if (pop && anchor) positionPopover(pop, host, anchor);
  });
}

async function refresh() {
  const [qRes, hRes, aRes, sRes] = await Promise.allSettled([
    api('GET', '/api/v3/ui/quotas'),
    api('GET', `/api/v3/ui/quotas/history?since=${WEEK_MIN}`),
    // Plan metering covers the whole account: never filtered.
    api('GET', unfilteredPath(`/api/v3/activity/history?since=${WEEK_MIN}&step=60`)),
    api('GET', '/api/v3/ui/model-selection'),
  ]);
  if (qRes.status !== 'fulfilled') return;
  const data = qRes.value;
  if (hRes.status === 'fulfilled') histLast = hRes.value;
  if (aRes.status === 'fulfilled') actLast = aRes.value;
  if (sRes.status === 'fulfilled') selLast = sRes.value;

  const usage = tokensByProvider(actLast, SLICES_WEEK);
  const backupProviders = new Set(
    ((selLast && selLast.tool_accounts) || [])
      .filter((a) => a && a.backup === true)
      .map((a) => a.provider),
  );
  const manualOnlyProviders = new Set(
    ((selLast && selLast.tool_accounts) || [])
      .filter((a) => a && a.manual_only === true)
      .map((a) => a.provider),
  );
  const el = $('#forfaits');
  if (!el) return;

  const providers = new Map();
  for (const c of data.tool_accounts || []) {
    if (!ribbonKeepsAccount(c)) continue;
    const list = providers.get(c.provider) || [];
    list.push(c);
    providers.set(c.provider, list);
  }
  const nowMs = Date.now();
  const models = [...providers.values()]
    .map((cs) => buildProviderModel(cs, histLast, usage, backupProviders, manualOnlyProviders, nowMs)
      || bareSuspendedEntry(cs, displayName(cs[0])))
    .filter(Boolean);
  const ordered = orderProvidersByImportance(models);
  if (openProvider && !ordered.some((m) => m.provider === openProvider)) openProvider = null;

  lastDraw = () => renderRibbon(el, ordered, Date.now());
  lastDraw();

  const copy = $('#forfaits-conso');
  if (copy) {
    clear(copy);
    copy.hidden = true;
  }
}

/** Triggers an immediate refresh of the header quota ribbon (e.g. after toggling manual-only). */
export function refreshPlans() {
  return refresh();
}

/**
 * Started by app.js on unlock (`showApp`): reads the device's persisted fold preference,
 * wires dismiss handlers, performs the first read, then refreshes every minute while visible.
 */
export function startPlans() {
  folded = readPlansFolded(globalThis.localStorage);
  wireInteractions();
  if (timer) return;
  refresh();
  timer = registerPoll('plans', () => { refresh(); }, {
    intervalMs: POLL_MS,
    sse: 'keep',
    respectHidden: true,
  });
}
