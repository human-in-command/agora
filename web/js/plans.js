/*
 * Agora v2 — the user's interface, plans.js:
 * the collapsible AI plan ribbon below the header navigation: one compact card per provider,
 * ordered by billing hierarchy (`Local -> Free -> Paid`, carrying the most 7-day token work
 * first within each tier, explicit backup and manual-only accounts after). Urgency is conveyed
 * by color, border emphasis and reset countdown rather than position, keeping every
 * subscription in a stable place.
 *
 * A fold/unfold toggle at the right collapses the ribbon into a single slim line of compact
 * chips (status dot, name, percentage, and urgent countdown or failure code), persisted per
 * device in localStorage (`agora.plans.folded`). Clicking any card or collapsed chip opens
 * a floating detail popover showing every scope and window, reset deadlines, the 7-day credit
 * curve (percentage points of the longest window burned per 4 h, one scale for every
 * subscription, last 24 h highlighted; since the start of the period for a limit longer than
 * a week), the server's forecast in words, 30 min / 1 h / 24 h trend deltas, measurement age, source and reliability. Colors follow the consumed
 * level alone (green, orange from 70 %, dark orange from 85 %, red when blocked).
 * Daily request-counted quotas draw today's progression against their daily limit instead.
 *
 * A connected account whose quota nothing measures (a provider Agora cannot fill) keeps its
 * place, sober: its name and "not measured", no gauge nor percentage. Its entry is a link to
 * the Subscriptions screen, where its marks, its levels and its suspension are set.
 *
 * Stale or failing measure: the last real value stays visible, muted and hatched, with age
 * and short failure cause ("429"). Never invents figures: no derivative without its reference
 * points, no curve without quota readings; a failed poll preserves the last successful display.
 *
 * Data: GET /api/v3/ui/quotas, GET /api/v3/activity/history and GET /api/v3/ui/model-selection
 * (for the manual-only flags), fetched in parallel every minute while the tab is visible;
 * GET /api/v3/ui/quotas/history and /forecast are read on demand, only while a detail
 * sheet is open. One button at the right of the ribbon opens the
 * "Levels" panel (levels-panel.js), whose own view is read only while it is open.
 *
 * Native ES module, no build tool; started by app.js on unlock (`showApp`), nothing at
 * module load.
 */

import { $, ago, api, clear, h, parse, span, when } from './core.js';
import { registerPoll } from './poll.js';
import { unfilteredPath } from './context-filter-pure.js';
import { REQUEST_HIST_MIN, SINCE_HIST_MIN, AGG_WEEK, DAYS_WEEK, WEEK_MIN, SLICES_WEEK,
         weekCreditBurn, creditCurveSummary, scopeCreditCurves, stackedScopeCurves,
         windowBurn, blockState, shownWindows, shortWindow, tokensByProvider,
         weekMarkers, windowSerie, prevails, mainScope, normalizeScope, scopeLabel,
         readPlansFolded, writePlansFolded, weeklyTokenTotal, isBackupProvider,
         providerBillingTier, ribbonDisplayName, ribbonTierLabel,
         isManualOnlyProvider, isSuspendedProvider, ribbonAccounts, ribbonKeepsAccount, bareLocalEntry, bareSuspendedEntry, bareUnmeasuredEntry,
         isRequestQuota, quotaPercent, quotaDisplay, dayCurveHeading, dailyRequestSeries, longestQuota,
         levelTier, isShortWindowTension, windowLengthRank, partitionProviderQuotas,
         orderProvidersByImportance } from './plan-metering.js';
import { mergeAccountDetails } from './subscription-models-pure.js';
import { byPressure, forecastOf, forecastSentence, periodBurn } from './quota-forecast-pure.js';
import { shortDueDate } from './model-selection-pure.js';
import { renderLevelsPanel } from './levels-panel.js';
import { currentAppLanguage, tn, tp } from './i18n-pure.js';
import { formatDecimal, formatTokensShort, formatPercent } from './formats-pure.js';
import { QUOTA_RELIABILITY_KEYS, QUOTA_WINDOW_KEYS, ribbonOverflowState, stableSnapshot } from './account-quota-pure.js';

const POLL_MS = 60000;
const WINDOW_KEY = QUOTA_WINDOW_KEYS;
const RELIABILITY_KEY = QUOTA_RELIABILITY_KEYS;
const TAG = { '5h': '5 h' };
// The windows longer than a week, until the server tells the start of their period.
const MONTH_WINDOWS = new Set(['cycle', 'month']);
const windowName = (f) => (WINDOW_KEY[f] ? tp(WINDOW_KEY[f]) : f);
const reliabilityLabel = (f) => (RELIABILITY_KEY[f] ? tp(RELIABILITY_KEY[f]) : f);
const tagLabel = (f) => (
  f === 'week' ? tp('machines.week_short')
    : (f === 'jour' || f === 'day') ? tp('machines.day_short')
      : (f === 'cycle' || f === 'month') ? tp('machines.month')
        : TAG[f] || f
);
const SVG_NS = 'http://www.w3.org/2000/svg';
const HISTO_H = 28;
const HISTO_PX = 160;

const UI_ENTRY_KEYS = new WeakMap();
const entryKey = (item) => {
  const registered = item && UI_ENTRY_KEYS.get(item);
  if (registered) return registered;
  const id = item && item.cs && item.cs[0] && item.cs[0].id;
  return id == null ? item.provider : `${item.provider}:${id}`;
};

let timer = null;
let histLast = null;
let actLast = null;
let selLast = null;
let forecastLast = null;
let accountsLast = null;
let detailAccountsLast = [];
let panelLast = null;     // the last view of the levels panel
let panelFailed = false;  // its last read failed, and nothing was read before
let openProvider = null;
let levelsOpen = false;
let folded = false;
let wired = false;
let lastDraw = null; let lastRibbonSnap = null;

/**
 * Display name for the header ribbon (delegates to the pure `ribbonDisplayName` helper).
 */
function displayName(c) {
  return ribbonDisplayName(c, accountsLast || []);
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

/** What was burned over a period ("3 points en 30 min"). */
function burnPill(v, period) {
  const n = v >= 1 ? Math.round(v) : Math.round(v * 10) / 10;
  return h('span', { class: 'f-delta', text: tn('forfaits.burned', n, { n: formatDecimal(n, 1), periode: period }) });
}

function fmtPctTight(v) {
  if (v == null) return '—';
  const rounded = v >= 10 || Math.abs(v - Math.round(v)) < 0.05 ? Math.round(v) : Math.round(v * 10) / 10;
  return `${formatDecimal(rounded, 1)}%`;
}

function tierBadgeLabel(tier) {
  if (tier === 'blocked') return tp('forfaits.state_blocked');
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

/** The shared frame of a curve over `hours`: the veil over the last 24 h, the baseline, day ticks. */
function curveFrame(svg, width, hours) {
  const scale = width / hours;
  const { bande24h: strip24h, coches: ticks } = weekMarkers(hours);
  if (strip24h) {
    const r = document.createElementNS(SVG_NS, 'rect');
    r.setAttribute('x', String(strip24h.x * scale));
    r.setAttribute('y', '2');
    r.setAttribute('width', String(strip24h.largeur * scale));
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
    t.setAttribute('x1', String(x * scale));
    t.setAttribute('x2', String(x * scale));
    t.setAttribute('y1', recent ? '5' : String(HISTO_H - 1 - (edge ? 5.5 : 3.2)));
    t.setAttribute('y2', String(HISTO_H - 1));
    t.setAttribute('class', `fc-day${recent ? ' fc-day-24h' : edge ? ' fc-day-bord' : ''}`);
    svg.appendChild(t);
  }
}

/** An empty curve canvas: viewBox, size, class, role and the shared frame. */
function curveSvg(extraClass, aria, hours = SLICES_WEEK) {
  const width = SLICES_WEEK;
  const svg = document.createElementNS(SVG_NS, 'svg');
  svg.setAttribute('viewBox', `0 0 ${width} ${HISTO_H}`);
  svg.setAttribute('width', String(HISTO_PX));
  svg.setAttribute('height', String(HISTO_H));
  svg.setAttribute('class', `f-curve${extraClass ? ` ${extraClass}` : ''}`);
  svg.setAttribute('role', 'img');
  if (aria) svg.setAttribute('aria-label', aria);
  curveFrame(svg, width, hours);
  return svg;
}

/**
 * Credit sparkline: the percentage points burned on the longest window, 42 four-hour points
 * over 7 days, or every `step` hours since the start of the period of a limit longer than a
 * week; last 24 h highlighted, daily ticks along the baseline, dot at now. The top of the
 * frame is this curve's own peak (a stand-in of 1 only when nothing burned at all): each
 * subscription reads on its own scale, its peak written beside it.
 * A bucket without any reading (null) breaks the line: a gap stays a gap.
 */
function weekCurve(points, { step = AGG_WEEK, days = DAYS_WEEK } = {}) {
  const summary = creditCurveSummary(points);
  if (!summary) return null;
  const n = points.length;
  const width = SLICES_WEEK;
  const pic = summary.peak || 1;
  const svg = curveSvg(null, tp('forfaits.curve_aria',
    { pas: step, n: days, pic: formatPercent(summary.peak, 1) }), points.length * step);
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
  const nbDay = Math.max(1, Math.round(24 / step));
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
  return { svg, total: summary.total, pic: summary.peak, step, days };
}

/**
 * Today's request progression for a daily request-counted quota: the day's real readings
 * only (strict ground truth — no synthetic point at the UTC reset, so a single reading
 * draws its dot alone). Like `weekCurve`, the scale is the day's own peak (a stand-in of
 * 1 when nothing was used yet): on the fixed 0..limit scale a small count would hug the
 * baseline unreadably. The percentage and raw count stay in the heading and aria label.
 */
function dayRequestsCurve(series, nowMs) {
  const head = dayCurveHeading(series);
  if (!head) return null;
  const width = SLICES_WEEK;
  const points = series.points;
  const last = points[points.length - 1];
  const peak = Math.max(1, ...points.map((p) => p.used));
  const svg = document.createElementNS(SVG_NS, 'svg');
  svg.setAttribute('viewBox', `0 0 ${width} ${HISTO_H}`);
  svg.setAttribute('width', String(HISTO_PX));
  svg.setAttribute('height', String(HISTO_H));
  svg.setAttribute('class', 'f-curve');
  svg.setAttribute('role', 'img');
  svg.setAttribute('aria-label', head.aria);
  const base = document.createElementNS(SVG_NS, 'line');
  base.setAttribute('x1', '0');
  base.setAttribute('x2', String(width));
  base.setAttribute('y1', String(HISTO_H - 1));
  base.setAttribute('y2', String(HISTO_H - 1));
  base.setAttribute('class', 'fc-base');
  svg.appendChild(base);
  const end = Math.max(nowMs || 0, last.t, series.start + 1);
  const X = (t) => width * (t - series.start) / (end - series.start);
  const Y = (v) => (HISTO_H - 3) * (1 - Math.max(0, Math.min(peak, v)) / peak) + 1.5;
  if (points.length > 1) {
    const d = points.map((p, i) => `${i ? 'L' : 'M'}${X(p.t).toFixed(1)} ${Y(p.used).toFixed(1)}`).join('');
    const area = document.createElementNS(SVG_NS, 'path');
    area.setAttribute('d', `${d}L${X(last.t).toFixed(1)} ${HISTO_H - 1}L${X(points[0].t).toFixed(1)} ${HISTO_H - 1}Z`);
    area.setAttribute('class', 'fc-area');
    svg.appendChild(area);
    const line = document.createElementNS(SVG_NS, 'path');
    line.setAttribute('d', d);
    line.setAttribute('class', 'fc-line fc-line-day');
    svg.appendChild(line);
  }
  const dot = document.createElementNS(SVG_NS, 'circle');
  dot.setAttribute('cx', X(last.t).toFixed(1));
  dot.setAttribute('cy', Y(last.used).toFixed(1));
  dot.setAttribute('r', '1.8');
  dot.setAttribute('class', 'fc-point fc-point-day fc-point-end');
  svg.appendChild(dot);
  return svg;
}

/**
 * The multi-scope sheet's "Activity 7 days": one stacked curve per scope (in canonical
 * group order), each drawn on its own vertical scale (`peak || 1`) so a busy scope never
 * crushes a quieter one. Every SVG shares the same 7-day / 24-hour horizontal grid; each
 * entry carries the scope's color dot, short name and own peak.
 */
function weekCurveScopes(curves, { step = AGG_WEEK, days = DAYS_WEEK } = {}) {
  const width = SLICES_WEEK;
  return stackedScopeCurves(curves).map((c) => {
    const label = c.scope ? scopeLabel(c.scope, { short: true }) : tp('forfaits.scope_general_short');
    const aria = `${label} — ${tp('forfaits.curve_aria', { pas: step, n: days, pic: formatPercent(c.peak, 1) })}`;
    const svg = curveSvg(`f-curve-scope fc-scope-${c.cls}`, aria, c.points.length * step || SLICES_WEEK);
    const n = c.ratios.length;
    const X = (k) => (n > 1 ? width * k / (n - 1) : width);
    const Y = (r) => (HISTO_H - 3) * (1 - r) + 1.5;
    const line = (run) => run.map((k, j) => `${j ? 'L' : 'M'}${X(k).toFixed(1)} ${Y(c.ratios[k]).toFixed(1)}`).join('');
    const runs = runsOf(c.ratios, 0, n);
    const end = runs.length ? runs[runs.length - 1][runs[runs.length - 1].length - 1] : null;
    for (const run of runs) {
      if (run.length < 2) {
        if (run[0] !== end) {
          const dot = document.createElementNS(SVG_NS, 'circle');
          dot.setAttribute('cx', X(run[0]).toFixed(1));
          dot.setAttribute('cy', Y(c.ratios[run[0]]).toFixed(1));
          dot.setAttribute('r', '1.2');
          dot.setAttribute('class', `fc-point fc-scope-${c.cls}`);
          svg.appendChild(dot);
        }
        continue;
      }
      const area = document.createElementNS(SVG_NS, 'path');
      const x0 = X(run[0]).toFixed(1);
      const x1 = X(run[run.length - 1]).toFixed(1);
      area.setAttribute('d', `${line(run)}L${x1} ${HISTO_H - 1}L${x0} ${HISTO_H - 1}Z`);
      area.setAttribute('class', `fc-area fc-scope-${c.cls}`);
      svg.appendChild(area);
      const p = document.createElementNS(SVG_NS, 'path');
      p.setAttribute('d', line(run));
      p.setAttribute('class', `fc-line fc-scope-${c.cls}`);
      svg.appendChild(p);
    }
    if (end != null) {
      const dot = document.createElementNS(SVG_NS, 'circle');
      dot.setAttribute('cx', X(end).toFixed(1));
      dot.setAttribute('cy', Y(c.ratios[end]).toFixed(1));
      dot.setAttribute('r', '1.8');
      dot.setAttribute('class', `fc-point fc-scope-${c.cls} fc-point-end`);
      svg.appendChild(dot);
    }
    return {
      scope: c.scope,
      label,
      cls: c.cls,
      peak: c.peak,
      peakText: tp('forfaits.credit_peak', { pic: formatPercent(c.peak, 1), pas: step }),
      svg,
    };
  });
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
function buildProviderModel(cs, hist, usage, manualOnlyIds, nowMs) {
  const { qs, montrees: shown, groupes: groups, fraiche: fresh } = shownWindows(cs);
  if (!qs.length) return null;
  const prov = cs[0].provider;
  const name = displayName(cs[0]);
  const { ageS, perimee: stale, cause, causeDetail, quotaUnreadable, degrade } = blockState(cs, nowMs);
  // Partition into primary long window, optional primary 5 h short rail, and secondary
  // pools. The primary long window always drives the headline percentage, 6 px bar, tile
  // tint, and detail popover global status; the 5 h rail alerts independently at >= 85%
  // without tinting the long window; secondary pools never tint the tile.
  const explicitPrimaryScope = cs.map((c) => c && c.primary_scope)
    .find((s) => s != null && String(s).trim() !== '') ?? null;
  const partition = partitionProviderQuotas(groups, explicitPrimaryScope);
  const orderedGroups = partition.primaryGroup
    ? [partition.primaryGroup, ...partition.secondaryPools]
    : groups;
  const longWindow = partition.longWindow || longestQuota(shown) || shown[0];
  const longPct = quotaPercent(longWindow);
  const longState = levelTier(longWindow, degrade);
  const longResetShort = longWindow ? compactDue(longWindow.resets_at, nowMs) : null;
  const longWindowTag = longWindow ? tagLabel(longWindow.window) : '';

  const shortWin = partition.shortWindow;
  const shortPct = shortWin ? quotaPercent(shortWin) : null;
  const shortState = shortWin ? levelTier(shortWin, degrade) : null;
  const shortResetShort = shortWin ? compactDue(shortWin.resets_at, nowMs) : null;
  const shortTension = isShortWindowTension(shortWin, degrade);

  const state = longState;
  const longest = longWindow;
  const longestPct = longPct;
  const longestState = longState;
  const longestResetShort = longResetShort;

  const trendScope = partition.primaryScope || mainScope(cs, nowMs);
  const win = shortWindow(cs, nowMs, trendScope);
  const ctend = win && windowAccount(cs, win, trendScope);
  const seriesEntry = windowSerie(ctend && ctend.compte, hist, win, nowMs, REQUEST_HIST_MIN, trendScope);
  const deltas = degrade ? [] : [
    [windowBurn(seriesEntry, nowMs, 30), '30 min'],
    [windowBurn(seriesEntry, nowMs, 60), '1 h'],
    [windowBurn(seriesEntry, nowMs, SINCE_HIST_MIN), '24 h'],
  ].filter(([d]) => d != null);

  const tokens = usage && usage.get(prov);
  const tokens7d = weeklyTokenTotal(tokens);
  // The 7-day curve reads the credit burned on the longest window; a daily request-counted
  // quota draws today's progression against its daily limit instead.
  const accountIds = cs.map((c) => c.id);
  // That of a limit longer than a week goes from the start of its period, once the forecasts
  // are read.
  const longestAccount = longest && cs.find((c) => (c.quotas || []).includes(longest));
  const longestEntry = longestAccount && forecastOf(forecastLast, longestAccount.id, longest.scope, longest.window);
  const monthly = longestEntry ? longestEntry.starts_at != null : !!longest && MONTH_WINDOWS.has(longest.window);
  const isDailyRequests = !!(longest && isRequestQuota(longest) && (longest.window === 'day' || longest.window === 'jour'));
  const curved = !isDailyRequests && longest && longest.unit !== 'amount';
  const period = curved && monthly ? periodBurn(longestEntry, longest, nowMs) : null;
  const credit = !curved ? null
    : monthly ? period && period.points : weekCreditBurn(accountIds, hist, longest.window, nowMs);
  // The detail sheet of a multi-scope subscription draws one curve per scope, each on its
  // own scale; the banner keeps the single merged curve (the most loaded bucket).
  const creditScopes = credit && !monthly && orderedGroups.length > 1
    ? scopeCreditCurves(orderedGroups.map((g) => g.scope ?? ''), accountIds, hist, longest.window, nowMs)
    : null;
  const dayRequests = isDailyRequests && !degrade
    ? dailyRequestSeries(accountIds, hist, nowMs, longest.limit || undefined)
    : null;
  // Where each scope is heading before its reset (the server's forecast).
  const forecasts = degrade ? [] : scopeForecasts(orderedGroups, cs, nowMs);
  const billingTier = providerBillingTier(cs);
  const backup = isBackupProvider(cs);
  const manualOnly = isManualOnlyProvider(cs, manualOnlyIds);
  const suspended = isSuspendedProvider(cs);
  const plan = cs.map((c) => c.plan).find(Boolean) || null;
  const fullLabel = cs.map((c) => c.label || c.provider_label || c.provider).join(' + ');

  return {
    provider: prov,
    name,
    plan,
    fullLabel,
    billingTier,
    backup,
    manualOnly,
    suspended,
    tokens7d,
    cs,
    qs,
    shown,
    groups: orderedGroups,
    primaryGroup: partition.primaryGroup,
    secondaryPools: partition.secondaryPools,
    secondaryCount: partition.secondaryPools.length,
    fresh,
    binding: longWindow,
    bindingPct: longPct,
    longWindow,
    longPct,
    longState,
    longResetShort,
    longWindowTag,
    shortWindow: shortWin,
    shortPct,
    shortState,
    shortResetShort,
    shortTension,
    longest,
    longestPct,
    longestState,
    longestResetShort,
    state,
    ageS,
    stale,
    cause,
    causeDetail,
    quotaUnreadable,
    degrade,
    credit,
    creditScopes,
    dayRequests,
    period,
    forecasts,
    deltas,
  };
}

/** The forecast of each scope, on its most pressing window: `[{ scope, text, sub }]`. */
function scopeForecasts(groups, cs, nowMs) {
  const out = [];
  for (const g of groups) {
    let worst = null;
    for (const q of g.quotas) {
      const account = cs.find((c) => (c.quotas || []).includes(q));
      const entry = account && forecastOf(forecastLast, account.id, q.scope, q.window);
      const seen = { q, forecast: entry && entry.forecast, startsAt: entry && entry.starts_at, pct: Number(q.utilization) };
      if (!worst || byPressure(seen, worst) < 0) worst = seen;
    }
    const said = worst && forecastSentence(worst.forecast, worst.q.resets_at, nowMs, worst.startsAt);
    if (said) out.push({ scope: g.scope, ...said });
  }
  return out;
}

/** Renders one scope group inside the detail popover, longest window first. */
function renderPopoverGroup(g, role, item, nowMs) {
  const grp = h('div', { class: `pl-pop-group${role ? ` is-${role}` : ''}` });
  const scopeTxt = g.scope ? scopeLabel(g.scope) : (role ? tp('forfaits.scope_general_short') : '');
  if (scopeTxt || role) {
    grp.appendChild(h('div', { class: 'pl-pop-group-head' },
      scopeTxt ? h('span', { class: 'pl-pop-scope', text: scopeTxt }) : h('span'),
      role === 'primary'
        ? h('span', { class: 'pl-role-badge is-primary', text: tp('forfaits.primary_pool_tag') })
        : role === 'secondary'
          ? h('span', { class: 'pl-role-badge is-secondary', text: tp('forfaits.secondary_pool_tag') })
          : null));
  }
  const rows = [...g.quotas].sort((a, b) => windowLengthRank(b.window) - windowLengthRank(a.window));
  for (const q of rows) {
    const amount = q.unit === 'amount';
    const d = quotaDisplay(q, { style: 'compact' });
    const pct = d.pct;
    const tier = levelTier(q, item.degrade);
    const reset = shortDueDate(q.resets_at, nowMs);
    const valText = amount ? d.main : `${q.reliability === 'assumed' ? '≈ ' : ''}${d.main}`;
    const resetTitle = q.resets_at ? `${tp('forfaits.resets_at', { quand: when(q.resets_at) })} (${dueDate(q.resets_at)})` : null;
    grp.appendChild(h('div', { class: 'pl-pop-win' },
      h('span', { class: 'pl-pop-tag', text: tagLabel(q.window) }),
      amount ? h('span') : h('span', { class: 'pl-gauge-bar', 'aria-hidden': 'true' },
        h('span', { class: `pl-gauge-fill is-${tier}`, style: `width:${Math.max(0, Math.min(100, pct ?? 0))}%` })),
      h('span', { class: `pl-pop-pct is-${tier}`, title: d.detail || null }, valText,
        d.count ? h('small', { class: 'pl-pop-count', text: d.count }) : null,
        q.measured_at ? h('small', { class: 'pl-pop-age', text: ago(q.measured_at) }) : null),
      reset ? h('span', {
        class: `pl-pop-reset${tier === 'blocked' ? ' is-blocked' : tier === 'warn' ? ' is-warn' : ''}`,
        title: resetTitle,
        text: `↻ ${reset}`,
      }) : h('span', { class: 'pl-pop-reset', text: '' })));
  }
  return grp;
}

/** Native hover summary so a quick mouseover shows exact reset times without even clicking. */
function cardTitle(item) {
  const lines = [
    item.cs.map((c) => `${c.provider_label || c.provider} · ${c.label}`).join(' + '),
    ...item.qs.map((q) => {
      const d = quotaDisplay(q, { style: 'full' });
      const val = d.detail ? `${d.main} (${d.detail})` : d.main;
      const sc = normalizeScope(q.scope);
      const label = sc ? `${scopeLabel(sc)} · ${windowName(q.window)}` : windowName(q.window);
      return `${label} : ${val}`
        + (q.resets_at ? ` — ${tp('forfaits.resets_at', { quand: when(q.resets_at) })} (${dueDate(q.resets_at)})` : '');
    }),
  ];
  if (item.suspended) lines.push(tp('forfaits.suspended_tip'));
  else if (item.manualOnly) lines.push(tp('forfaits.manual_tip'));
  if (item.causeDetail || item.cause) lines.push(tp('forfaits.measure_failing', { cause: item.causeDetail || item.cause }));
  return lines.join('\n');
}

/** Floating detail popover opened when clicking a card or a collapsed chip. */
function renderDetailPopover(item, nowMs, onClose) {
  const pop = h('div', {
    class: 'pl-pop',
    role: 'dialog',
    'aria-label': tp('forfaits.detail_aria', { nom: item.name }),
  });
  const sub = item.fullLabel !== item.name ? item.fullLabel : (item.plan || '');
  pop.appendChild(h('div', { class: 'pl-pop-head' },
    h('div', { class: 'pl-pop-title' },
      h('b', { text: item.name }),
      sub ? h('span', { class: 'pl-pop-sub', text: sub }) : null),
    item.suspended ? h('span', { class: 'pl-badge is-suspended', text: tp('forfaits.suspended_tag') })
      : item.manualOnly ? h('span', { class: 'pl-badge is-manual', text: tp('forfaits.manual_tag') }) : null,
    h('span', { class: `pl-badge is-${item.longState}`, text: tierBadgeLabel(item.longState) }),
    h('button', {
      class: 'pl-pop-close', type: 'button',
      'aria-label': tp('forfaits.close'), text: '✕', onclick: onClose,
    })));

  const body = h('div', { class: 'pl-pop-body' });
  const hasSecondary = item.secondaryPools.length > 0;
  if (item.primaryGroup) {
    body.appendChild(renderPopoverGroup(item.primaryGroup, hasSecondary ? 'primary' : null, item, nowMs));
  }
  if (hasSecondary) {
    const secWrap = h('div', { class: 'pl-pop-secondary' });
    for (const g of item.secondaryPools) {
      secWrap.appendChild(renderPopoverGroup(g, 'secondary', item, nowMs));
    }
    secWrap.appendChild(h('p', { class: 'pl-pop-sec-note', text: tp('forfaits.secondary_pool_note') }));
    body.appendChild(secWrap);
  }

  const curve = item.credit ? weekCurve(item.credit, item.period || {}) : null;
  // A multi-scope sheet stacks one curve per scope in canonical order, each on its own
  // vertical scale with its own peak; the global header omits a misleading merged peak.
  const scopesDraw = curve && item.creditScopes
    ? weekCurveScopes(item.creditScopes, { step: curve.step, days: curve.days })
    : null;
  const dayHead = !curve && item.dayRequests ? dayCurveHeading(item.dayRequests) : null;
  const dayCurve = dayHead ? dayRequestsCurve(item.dayRequests, nowMs) : null;
  const dayHeadRight = dayHead ? dayHead.right : null;
  if (curve || dayCurve || item.deltas.length || item.forecasts.length) {
    const trend = h('div', { class: 'pl-pop-trend' });
    const headRight = curve
      ? tp('forfaits.credit_peak', { pic: formatPercent(curve.pic, 1), pas: curve.step })
      : tp('forfaits.recent_deltas');
    const tokensTip = item.tokens7d > 0 ? tp('forfaits.tokens_7d_tip', { total: formatTokensShort(item.tokens7d) }) : null;
    trend.appendChild(h('div', { class: 'pl-pop-trend-head', title: scopesDraw ? tokensTip : null },
      h('strong', { text: curve ? tp('forfaits.activity_days', { n: curve.days }) : dayHead ? dayHead.title : tp('forfaits.recent_deltas') }),
      curve && !scopesDraw ? h('span', { text: headRight, title: tokensTip })
        : dayHeadRight ? h('span', { text: dayHeadRight }) : null));
    if (scopesDraw) {
      trend.appendChild(h('div', {
        class: 'pl-pop-curves',
        role: 'group',
        'aria-label': tp('forfaits.week_scopes_aria', { n: scopesDraw.length }),
      },
        ...scopesDraw.map((s) => h('div', { class: 'pl-pop-scope-curve' },
          h('div', { class: 'pl-pop-scope-curve-head' },
            h('span', { class: 'fc-leg' },
              h('span', { class: `fc-leg-dot ${s.cls}`, 'aria-hidden': 'true' }),
              s.label),
            h('span', { class: 'pl-pop-scope-curve-peak', text: s.peakText })),
          h('span', { class: 'f-curve-frame' }, s.svg))),
        h('div', { class: 'pl-pop-curves-axis', 'aria-hidden': 'true' },
          h('span', { class: 'pl-pop-axis-7j', text: tp('forfaits.days_short', { n: curve.days }) }),
          h('span', { class: 'pl-pop-axis-24h', text: '24h' }))));
    } else if (curve) {
      trend.appendChild(h('div', { class: 'pl-pop-curve' },
        h('span', { class: 'f-curve-frame', 'aria-hidden': 'true' },
          curve.svg,
          h('span', { class: 'fc-rep fc-rep-7j', text: tp('forfaits.days_short', { n: curve.days }) }),
          h('span', { class: 'fc-rep fc-rep-24h', text: '24h' }))));
    }
    if (dayCurve) {
      trend.appendChild(h('div', { class: 'pl-pop-curve' },
        h('span', { class: 'f-curve-frame' },
          dayCurve,
          h('span', { class: 'fc-rep fc-rep-7j', text: '00h UTC' }),
          h('span', { class: 'fc-rep fc-rep-24h', text: tp('forfaits.now_short') }))));
    }
    if (item.deltas.length) {
      trend.appendChild(h('div', { class: 'pl-pop-deltas' },
        ...item.deltas.map(([d, tag]) => burnPill(d, tag))));
    }
    for (const f of item.forecasts) {
      const scope = item.forecasts.length > 1
        ? `${f.scope ? scopeLabel(f.scope, { short: true }) : tp('forfaits.scope_general_short')} : ` : '';
      trend.appendChild(h('div', { class: 'pl-pop-pace' }, scope, h('b', { text: f.text }), f.sub ? ` · ${f.sub}` : ''));
    }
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
    item.causeDetail || item.cause
      ? h('span', { class: 'pl-pop-err', text: tp('forfaits.measure_failing', { cause: item.causeDetail || item.cause }) })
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
  const shortAlertCls = item.shortTension ? ` has-short-${item.shortState}` : '';
  const card = h('button', {
    class: `pl-card is-${item.longState}${shortAlertCls}${item.manualOnly ? ' is-manual' : item.backup ? ' is-backup' : ''}`,
    type: 'button',
    dataset: { provider: entryKey(item) },
    title: cardTitle(item),
    'aria-haspopup': 'dialog',
    'aria-expanded': expanded ? 'true' : 'false',
    onclick: onToggle,
  });
  const topVal = quotaDisplay(item.longWindow, { style: 'tight' }).main;
  const secondaryBadge = item.secondaryCount > 0
    ? h('span', {
      class: 'pl-sec-pill',
      title: tn('forfaits.secondary_badge_tip', item.secondaryCount, { n: item.secondaryCount }),
      text: `+${item.secondaryCount}`,
    })
    : null;
  const top = h('div', { class: 'pl-top' },
    h('span', { class: 'pl-name-wrap' },
      h('span', { class: 'pl-name', text: item.name }),
      secondaryBadge),
    h('span', { class: 'pl-pct', text: topVal }));

  const bars = h('div', { class: `pl-bars${item.shortWindow ? ' is-dual' : ''}`, 'aria-hidden': 'true' },
    h('span', { class: 'pl-gauge-bar pl-gauge-long' },
      h('span', { class: `pl-gauge-fill is-${item.longState}`, style: `width:${Math.max(0, Math.min(100, item.longPct ?? 0))}%` })),
    item.shortWindow
      ? h('span', { class: 'pl-gauge-bar pl-gauge-short' },
        h('span', { class: `pl-gauge-fill is-${item.shortState}`, style: `width:${Math.max(0, Math.min(100, item.shortPct ?? 0))}%` }))
      : null);

  let meta;
  if (item.degrade) {
    if (item.quotaUnreadable && item.longWindow) {
      meta = h('div', { class: 'pl-meta' },
        h('span', { class: 'pl-sub', text: item.longWindowTag }),
        item.longResetShort ? h('span', { class: 'pl-reset', text: `↻${item.longResetShort}` }) : null);
    } else {
      const head = item.cause || tp('forfaits.stale_short');
      const txt = item.ageS != null ? `${head} · ${span(item.ageS)}` : head;
      meta = h('div', { class: 'pl-meta' }, h('span', { class: 'pl-sub', text: txt }));
    }
  } else if (item.shortWindow && item.shortTension) {
    const shortTxt = `5 h ${fmtPctTight(item.shortPct)}${item.shortResetShort ? ` ↻${item.shortResetShort}` : ''}`;
    const longTxt = `${item.longWindowTag}${item.longResetShort ? ` ↻${item.longResetShort}` : ''}`;
    meta = h('div', { class: 'pl-meta' },
      h('span', { class: `pl-sub pl-short-alert is-${item.shortState}`, text: shortTxt }),
      h('span', { class: 'pl-reset pl-long-meta', text: longTxt }));
  } else if (item.shortWindow) {
    const subTxt = `5 h ${fmtPctTight(item.shortPct)} · ${item.longWindowTag}`;
    meta = h('div', { class: 'pl-meta' },
      h('span', { class: 'pl-sub', text: subTxt }),
      item.longResetShort ? h('span', { class: 'pl-reset', text: `↻${item.longResetShort}` }) : null);
  } else {
    const count = quotaDisplay(item.longWindow).count;
    const subTxt = count ? `${item.longWindowTag} · ${count}` : item.longWindowTag;
    meta = h('div', { class: 'pl-meta' },
      h('span', { class: 'pl-sub', text: subTxt }),
      item.longResetShort ? h('span', { class: 'pl-reset', text: `↻${item.longResetShort}` }) : null);
  }

  card.append(top, bars, meta);
  return card;
}

function renderChip(item, expanded, onToggle) {
  const chipState = item.longState;
  const showUrgentReset = (chipState === 'blocked' || chipState === 'warn')
    && item.longResetShort;
  const extra = item.quotaUnreadable && item.longWindow
    ? (item.longResetShort ? `↻${item.longResetShort}` : null)
    : item.degrade ? (item.cause || (item.ageS != null ? span(item.ageS) : null))
    : showUrgentReset ? `↻${item.longResetShort}` : null;
  const chipVal = quotaDisplay(item.longWindow, { style: 'tight' }).main;
  const shortBadge = item.shortTension
    ? h('span', { class: `pl-chip-short is-${item.shortState}`, text: `5h ${fmtPctTight(item.shortPct)}` })
    : null;
  return h('button', {
    class: `pl-chip is-${chipState}${item.manualOnly ? ' is-manual' : item.backup ? ' is-backup' : ''}`,
    type: 'button',
    dataset: { provider: entryKey(item) },
    title: cardTitle(item),
    'aria-haspopup': 'dialog',
    'aria-expanded': expanded ? 'true' : 'false',
    onclick: onToggle,
  },
  h('span', { class: `pl-dot is-${chipState}`, 'aria-hidden': 'true' }),
  h('span', { class: 'pl-chip-name', text: item.name }),
  h('span', { class: 'pl-chip-pct', text: chipVal }),
  extra ? h('span', { class: 'pl-chip-extra', text: extra }) : null,
  shortBadge);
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
      dataset: { provider: entryKey(item) } }, ...label);
  }
  return h('button', {
    class: cls,
    type: 'button',
    dataset: { provider: entryKey(item) },
    title: cardTitle(item),
    'aria-haspopup': 'dialog',
    'aria-expanded': expanded ? 'true' : 'false',
    onclick: onToggle,
  }, ...label);
}

/**
 * A local inference provider (no quota windows): live readiness dot (`is-open` / `is-warm` /
 * `is-warn` / `is-stale`) and compact summary (`Ready · X/Y`, `Cold`, `Busy`, `Offline`),
 * placed in the `Local` billing tier and linking to the Subscriptions screen.
 */
function renderLocal(item) {
  const cls = `${folded ? 'pl-chip' : 'pl-card'} is-${item.state}${item.manualOnly ? ' is-manual' : item.backup ? ' is-backup' : ''}`;
  const onClick = () => {
    openProvider = null;
    levelsOpen = false;
    if (lastDraw) lastDraw();
  };
  if (folded) {
    return h('a', {
      class: cls,
      href: '/subscriptions',
      style: 'text-decoration:none',
      title: item.tip,
      dataset: { provider: entryKey(item) },
      onclick: onClick,
    },
    h('span', { class: `pl-dot is-${item.state}`, 'aria-hidden': 'true' }),
    h('span', { class: 'pl-chip-name', text: item.name }),
    h('span', { class: 'pl-chip-extra', text: item.summary }));
  }
  return h('a', {
    class: cls,
    href: '/subscriptions',
    style: 'text-decoration:none',
    title: item.tip,
    dataset: { provider: entryKey(item) },
    onclick: onClick,
  },
  h('div', { class: 'pl-top' },
    h('span', { class: 'pl-name', text: item.name }),
    h('span', { class: `pl-dot is-${item.state}`, 'aria-hidden': 'true' })),
  h('div', { class: 'pl-meta' },
    h('span', { class: 'pl-sub', text: item.summary })));
}

/**
 * A connected account no window measures, folded (chip) or unfolded (card): its name alone
 * under a dashed border, with no status dot, gauge, percentage, reset or repeated "not
 * measured" label — the full explanation stays in its hover tooltip, screen-reader label and
 * on the Subscriptions screen. Following the link closes an open sheet.
 */
function renderUnmeasured(item) {
  return h('a', {
    class: `${folded ? 'pl-chip' : 'pl-card'} is-unmeasured`,
    href: '/subscriptions',
    title: tp('forfaits.unmeasured_tip'),
    dataset: { provider: entryKey(item) },
    onclick: () => {
      openProvider = null;
      levelsOpen = false;
      if (lastDraw) lastDraw();
    },
  },
  h('span', { class: folded ? 'pl-chip-name' : 'pl-name', text: item.name }),
  h('span', { class: 'pl-sr', text: ` — ${tp('forfaits.unmeasured_tag')}` }));
}

/**
 * Whether an entry of the ribbon has a detail sheet to open: a measured one, suspended or
 * not. Not what nothing measures, nor a suspended provider without a window.
 */
const hasSheet = (item) => !item.unmeasured && !item.bare;

/** Keeps the strip wrap's overflow marks (fade edges, scroll buttons) in step with its real scroll position. */
function syncRibbonOverflow(wrap, track, btnL, btnR) {
  const s = ribbonOverflowState(track);
  wrap.dataset.overflowLeft = String(s.canScrollLeft);
  wrap.dataset.overflowRight = String(s.canScrollRight);
  btnL.disabled = !s.canScrollLeft; btnR.disabled = !s.canScrollRight;
}
function renderRibbon(el, ordered, nowMs) {
  el.classList.add('pl-host');
  el.classList.toggle('is-folded', folded);
  const prevScroll = el.querySelector('.pl-track')?.scrollLeft; clear(el);
  if (!ordered.length) {
    el.hidden = true;
    return;
  }

  const track = h('div', { class: 'pl-track', role: 'region', 'aria-label': tp('forfaits.ribbon_aria') });
  let activeAnchor = null;
  let activeItem = null;
  let separatedBackup = false;
  let separatedManual = false;
  // Tier and group marks cover every active (non-suspended) account, measured or not; suspended stay outside, last.
  const inGroup = (i) => !i.suspended;
  const hasPrimary = ordered.some((i) => inGroup(i) && !i.backup && !i.manualOnly);
  const hasNonManual = ordered.some((i) => inGroup(i) && !i.manualOnly);
  const primaryTiers = new Set(
    ordered.filter((i) => inGroup(i) && !i.backup && !i.manualOnly).map((i) => i.billingTier || 'paid'),
  );
  const showTierTags = primaryTiers.size > 1;
  let currentTier = null;

  for (const item of ordered) {
    if (showTierTags && inGroup(item) && !item.backup && !item.manualOnly) {
      const tier = item.billingTier || 'paid';
      if (tier !== currentTier) {
        if (currentTier !== null) track.appendChild(h('div', { class: 'pl-sep', 'aria-hidden': 'true' }));
        currentTier = tier;
        track.appendChild(h('span', { class: 'pl-group-tag', text: ribbonTierLabel(tier) }));
      }
    }
    if (inGroup(item) && !item.manualOnly && item.backup && hasPrimary && !separatedBackup) {
      separatedBackup = true;
      track.appendChild(h('div', { class: 'pl-sep', 'aria-hidden': 'true' }));
      track.appendChild(h('span', { class: 'pl-group-tag', text: tp('forfaits.backup_tag') }));
    }
    if (inGroup(item) && item.manualOnly && hasNonManual && !separatedManual) {
      separatedManual = true;
      track.appendChild(h('div', { class: 'pl-sep', 'aria-hidden': 'true' }));
      track.appendChild(h('span', { class: 'pl-group-tag', text: tp('forfaits.manual_tag') }));
    }
    const key = entryKey(item);
    const expanded = openProvider === key;
    const onToggle = (ev) => {
      ev.stopPropagation();
      openProvider = openProvider === key ? null : key;
      levelsOpen = false;
      if (openProvider) readPopoverDetails(); if (lastDraw) lastDraw();
    };
    const node = item.suspended ? renderSuspended(item, expanded, onToggle)
      : item.local ? renderLocal(item)
        : item.unmeasured ? renderUnmeasured(item)
          : folded ? renderChip(item, expanded, onToggle) : renderCard(item, expanded, onToggle);
    if (expanded && hasSheet(item)) {
      activeAnchor = node;
      activeItem = item;
    }
    track.appendChild(node);
  }

  // Discreet scroll buttons around the strip: at 1440px the cards overflow, these (and the fade marks) keep the tail reachable.
  const scrollBtn = (dir) => h('button', {
    class: `pl-scroll-btn ${dir}`, type: 'button', 'data-dir': dir,
    'aria-label': tp(dir === 'left' ? 'forfaits.scroll_left_aria' : 'forfaits.scroll_right_aria'),
    onclick: (ev) => { ev.stopPropagation(); track.scrollBy({ left: track.clientWidth * .8 * (dir === 'left' ? -1 : 1), behavior: 'smooth' }); },
  }, chevronSvg(false));
  const btnL = scrollBtn('left'); const btnR = scrollBtn('right');
  const wrap = h('div', { class: 'pl-track-wrap' }, btnL, track, btnR);
  track.addEventListener('scroll', () => syncRibbonOverflow(wrap, track, btnL, btnR), { passive: true }); requestAnimationFrame(() => syncRibbonOverflow(wrap, track, btnL, btnR));

  const foldLabel = folded ? tp('forfaits.unfold') : tp('forfaits.fold');
  const foldBtn = h('button', {
    class: 'pl-fold-btn', type: 'button', 'aria-expanded': folded ? 'false' : 'true',
    'aria-label': foldLabel, title: foldLabel,
    onclick: (ev) => { ev.stopPropagation(); folded = !folded; writePlansFolded(globalThis.localStorage, folded); if (lastDraw) lastDraw(); },
  }, chevronSvg(!folded));

  // The "Intelligence levels" summary button (hidden without the arbitration view — nothing invented).
  const levelsKnown = Object.keys((selLast && selLast.levels) || {}).length > 0;
  const levelsBtn = levelsKnown ? h('button', {
    class: 'pl-levels-btn', type: 'button', 'aria-haspopup': 'dialog',
    'aria-expanded': levelsOpen ? 'true' : 'false',
    'aria-label': tp('forfaits.levels_btn_aria'), title: tp('forfaits.levels_btn_aria'),
    onclick: (ev) => { ev.stopPropagation(); openProvider = null; levelsOpen = !levelsOpen; if (levelsOpen) readLevelsPanel(); if (lastDraw) lastDraw(); },
  }, tp('forfaits.levels_btn')) : null;

  el.appendChild(h('div', { class: 'pl-bar' }, wrap, levelsBtn, foldBtn));

  if (activeItem) {
    const pop = renderDetailPopover(activeItem, nowMs, () => {
      openProvider = null;
      if (lastDraw) lastDraw();
    });
    el.appendChild(pop);
    requestAnimationFrame(() => positionPopover(pop, el, activeAnchor));
  }
  if (levelsOpen && levelsBtn) {
    // Keyed by provider, and by account id when known, so several accounts of one provider
    // keep their own ribbon names; a later same-provider entry never overwrites the first.
    const names = new Map();
    for (const i of ordered) {
      if (!names.has(i.provider)) names.set(i.provider, i.name);
      const id = i.cs && i.cs[0] && i.cs[0].id;
      if (id != null && !names.has(id)) names.set(id, i.name);
    }
    const pop = renderLevelsPanel(panelLast, names, () => {
      levelsOpen = false;
      if (lastDraw) lastDraw();
    }, panelFailed);
    el.appendChild(pop);
    requestAnimationFrame(() => positionPopover(pop, el, levelsBtn));
  }
  if (prevScroll != null) track.scrollLeft = prevScroll; el.hidden = false;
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
    const target = openProvider ? $(`#forfaits [data-provider="${openProvider}"]`) : $('.pl-levels-btn', $('#forfaits') || document);
    openProvider = null;
    levelsOpen = false;
    if (lastDraw) lastDraw();
    if (target) target.focus();
  });
  window.addEventListener('agora:lang', () => { if (lastDraw) drawRibbon(); });
  globalThis.addEventListener('resize', () => {
    const host = $('#forfaits');
    const wrap = host && $('.pl-track-wrap', host);
    const track = host && $('.pl-track', host);
    const btnL = wrap && wrap.querySelector('[data-dir="left"]'); const btnR = wrap && wrap.querySelector('[data-dir="right"]');
    if (wrap && track && btnL && btnR) syncRibbonOverflow(wrap, track, btnL, btnR);
    if (!openProvider && !levelsOpen) return;
    const pop = host && $('.pl-pop', host);
    const anchor = host && (openProvider
      ? $(`[data-provider="${openProvider}"]`, host) : $('.pl-levels-btn', host));
    if (pop && anchor) positionPopover(pop, host, anchor);
  });
}

/** Reads the view of the levels panel; a failed read keeps the last one shown. */
async function readLevelsPanel() {
  try {
    panelLast = await api('GET', '/api/v3/ui/model-selection/panel');
    panelFailed = false;
  } catch (e) { panelFailed = !panelLast; }
  if (levelsOpen && lastDraw) lastDraw();
}

async function refresh() {
  if (levelsOpen) readLevelsPanel();
  if (openProvider) readPopoverDetails();
  const [qRes, aRes, sRes, dRes] = await Promise.allSettled([
    api('GET', '/api/v3/ui/quotas'),
    // Plan metering covers the whole account: never filtered.
    api('GET', unfilteredPath(`/api/v3/activity/history?since=${WEEK_MIN}&step=60`)),
    api('GET', '/api/v3/ui/model-selection'),
    api('GET', '/api/v3/ui/tool-accounts'),
  ]);
  if (qRes.status !== 'fulfilled') return;
  accountsLast = qRes.value.tool_accounts || [];
  if (aRes.status === 'fulfilled') actLast = aRes.value;
  if (sRes.status === 'fulfilled') selLast = sRes.value;
  if (dRes.status === 'fulfilled') detailAccountsLast = (dRes.value && (dRes.value.tool_accounts || dRes.value.items)) || [];
  drawRibbon();
}

/** Reads the history and forecasts the open sheet shows, on demand only. */
async function readPopoverDetails() {
  const [hRes, fRes] = await Promise.allSettled([api('GET', `/api/v3/ui/quotas/history?since=${WEEK_MIN}`), api('GET', '/api/v3/ui/quotas/forecast')]);
  if (hRes.status === 'fulfilled') histLast = hRes.value; if (fRes.status === 'fulfilled') forecastLast = fRes.value;
  drawRibbon();
}

/** Draws the ribbon from the last reads. */
function drawRibbon() {
  const usage = tokensByProvider(actLast, SLICES_WEEK);
  const manualOnlyIds = new Set(
    ((selLast && selLast.tool_accounts) || [])
      .filter((a) => a && a.manual_only === true)
      .filter((a) => a.id != null)
      .map((a) => a.id),
  );
  const el = $('#forfaits');
  if (!el) return;
  const snap = stableSnapshot([accountsLast, histLast, actLast, selLast, forecastLast, detailAccountsLast, folded, openProvider, levelsOpen, currentAppLanguage()]);
  if (snap === lastRibbonSnap) return; lastRibbonSnap = snap;

  // Unbound orphan rows of a provider with a real machine-bound account are dropped first
  // (#526, same rule as the Subscriptions screen), so their stale windows never feed a tile.
  const mergedAccounts = ribbonAccounts(mergeAccountDetails(accountsLast, detailAccountsLast));
  const providers = new Map();
  for (const c of mergedAccounts) {
    if (!ribbonKeepsAccount(c)) continue;
    const groupKey = `${c.provider}:${c.id}`;
    const list = providers.get(groupKey) || [];
    list.push(c);
    providers.set(groupKey, list);
  }
  const nowMs = Date.now();
  // No quota window: live local readiness when local, struck-through when suspended, else
  // the sober entry of a connected account nothing measures.
  const models = [...providers.values()].map((cs) => {
    const item = buildProviderModel(cs, histLast, usage, manualOnlyIds, nowMs)
      || bareLocalEntry(cs, displayName(cs[0]), manualOnlyIds)
      || bareSuspendedEntry(cs, displayName(cs[0]))
      || bareUnmeasuredEntry(cs, displayName(cs[0]), manualOnlyIds);
    if (item) UI_ENTRY_KEYS.set(item, cs[0].id == null ? cs[0].provider : `${cs[0].provider}:${cs[0].id}`);
    return item;
  }).filter(Boolean);
  const ordered = orderProvidersByImportance(models);
  // A provider left without a sheet (nothing measures it anymore, or it is struck through
  // without a window) closes the open one: there would be nothing to show.
  if (openProvider && !ordered.some((m) => entryKey(m) === openProvider && hasSheet(m))) openProvider = null;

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
