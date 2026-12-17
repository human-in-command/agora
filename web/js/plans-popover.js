/*
 * Odea v2 — the user's interface, plans-popover.js:
 * the one floating detail popover (#911) opened from every ribbon card or collapsed chip,
 * whatever the account kind: its state and when it comes back, its 24 h / 7 d volumes,
 * the 7-day curve (credit burn, daily requests, or plain consumption), the primary/secondary
 * scope groups of the provider's own meter when it has one, recent burn pills, server
 * forecasts, and viewport-clamped positioning.
 *
 * Imports `plans-shared.js`; never imports `plans.js` or `plans-tiles.js`.
 */

import { ago, h, parse, when } from './core.js';
import { AGG_WEEK, DAYS_WEEK, SLICES_WEEK, creditCurveSummary, stackedScopeCurves,
         weekMarkers, scopeLabel, quotaDisplay, dayCurveHeading, levelTier,
         windowLengthRank } from './plan-metering.js';
import { shortDueDate } from './model-selection-pure.js';
import { tn, tp } from './i18n-pure.js';
import { formatDecimal, formatTokensShort, formatPercent } from './formats-pure.js';
import { SVG_NS, compactDue, dueDate, reliabilityLabel, tagLabel } from './plans-shared.js';
import { ribbonCardModel, volumeLine } from './ribbon-card-pure.js';

const HISTO_H = 28;
const HISTO_PX = 160;

/** What was burned over a period ("3 points en 30 min"). */
function burnPill(v, period) {
  const n = v >= 1 ? Math.round(v) : Math.round(v * 10) / 10;
  return h('span', { class: 'f-delta', text: tn('forfaits.burned', n, { n: formatDecimal(n, 1), periode: period }) });
}

/**
 * The 7-day consumption sparkline of an account without a credit curve (#911): the daily
 * series as one line on its own peak scale, the last point dotted. Strictly the days the
 * series holds — nothing invented.
 */
function usageCurveSvg(daily) {
  const width = 70;
  const values = daily.map((v) => Math.max(0, Number(v) || 0));
  const n = values.length;
  const peak = Math.max(1, ...values);
  const svg = document.createElementNS(SVG_NS, 'svg');
  svg.setAttribute('viewBox', `0 0 ${width} ${HISTO_H}`);
  svg.setAttribute('width', String(HISTO_PX));
  svg.setAttribute('height', String(HISTO_H));
  // The sheet stretches every curve to its full width (the 7j / 24h marks land on the ends);
  // the strokes keep their width under the stretch (CSS, plans-popover.css).
  svg.setAttribute('preserveAspectRatio', 'none');
  svg.setAttribute('class', 'f-curve');
  svg.setAttribute('role', 'img');
  svg.setAttribute('aria-label', tp('forfaits.activity_days', { n }));
  const base = document.createElementNS(SVG_NS, 'line');
  base.setAttribute('x1', '0'); base.setAttribute('x2', String(width));
  base.setAttribute('y1', String(HISTO_H - 1)); base.setAttribute('y2', String(HISTO_H - 1));
  base.setAttribute('class', 'fc-base');
  svg.appendChild(base);
  const X = (k) => (n > 1 ? width * k / (n - 1) : width);
  const Y = (v) => (HISTO_H - 3) * (1 - v / peak) + 1.5;
  if (n > 1) {
    const d = values.map((v, i) => `${i ? 'L' : 'M'}${X(i).toFixed(1)} ${Y(v).toFixed(1)}`).join('');
    const area = document.createElementNS(SVG_NS, 'path');
    area.setAttribute('d', `${d}L${X(n - 1).toFixed(1)} ${HISTO_H - 1}L0 ${HISTO_H - 1}Z`);
    area.setAttribute('class', 'fc-area');
    svg.appendChild(area);
    const line = document.createElementNS(SVG_NS, 'path');
    line.setAttribute('d', d);
    line.setAttribute('class', 'fc-line');
    svg.appendChild(line);
  }
  const dot = document.createElementNS(SVG_NS, 'circle');
  dot.setAttribute('cx', X(n - 1).toFixed(1));
  dot.setAttribute('cy', Y(values[n - 1]).toFixed(1));
  dot.setAttribute('r', '1.8');
  dot.setAttribute('class', 'fc-point fc-point-end');
  svg.appendChild(dot);
  return svg;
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
  svg.setAttribute('preserveAspectRatio', 'none');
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
  svg.setAttribute('preserveAspectRatio', 'none');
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
    const tier = levelTier(q, item.degrade, nowMs);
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

/**
 * The one floating detail popover (#911), opened from every card and collapsed chip: the
 * state and when it comes back, the 24 h / 7 d volumes, the 7-day curve, the provider's own
 * meter when it has one, and the link to set the account up in Subscriptions.
 */
export function renderDetailPopover(item, nowMs, onClose) {
  const pop = h('div', {
    class: 'pl-pop',
    role: 'dialog',
    'aria-label': tp('forfaits.detail_aria', { nom: item.name }),
  });
  const sub = item.fullLabel !== item.name ? item.fullLabel : (item.plan || '');
  const model = ribbonCardModel(item, nowMs);
  // The state once, in the title badge, with when it comes back beside it (#911 review):
  // « Plein · ↻ 3j », « Refuse · ↻ dans 12 min ». A refusal's whole sentence stays in the
  // footer, where the sheet explains itself.
  const whenTxt = model.whenText
    || (model.whenIso ? `↻ ${compactDue(model.whenIso, nowMs) || dueDate(model.whenIso) || ''}`.trim() : null);
  pop.appendChild(h('div', { class: 'pl-pop-head' },
    h('div', { class: 'pl-pop-title' },
      h('b', { text: item.name }),
      sub ? h('span', { class: 'pl-pop-sub', text: sub }) : null),
    item.suspended ? h('span', { class: 'pl-badge is-suspended', text: tp('forfaits.suspended_tag') })
      : item.manualOnly ? h('span', { class: 'pl-badge is-manual', text: tp('forfaits.manual_tag') }) : null,
    h('span', {
      class: `pl-badge is-${model.tone}`,
      text: whenTxt ? `${model.stateText} · ${whenTxt}` : model.stateText,
    }),
    h('button', {
      class: 'pl-pop-close', type: 'button',
      'aria-label': tp('forfaits.close'), text: '✕', onclick: onClose,
    })));

  const body = h('div', { class: 'pl-pop-body' });
  const refusingSentence = model.state === 'refusing' && item.retry && item.retry.active
    ? tp('forfaits.refusing_retry', { duree: item.retry.duree || '' })
    : null;
  // 1. The volumes (#911): 24 h and 7 d, never for an out-of-service account, and a
  // missing figure never shown as zero.
  const outOfService = model.state === 'suspended' || model.state === 'unconnected'
    || model.state === 'offline';
  if (!outOfService) {
    const vol7 = volumeLine(item.usage7d, { sessions: true });
    if (model.volume || vol7) {
      body.appendChild(h('div', { class: 'pl-pop-volume' },
        model.volume ? h('div', { class: 'pl-pop-vol-line' },
          h('span', { class: 'pl-pop-vol-lbl', text: tp('forfaits.vol_24h') }),
          h('span', { class: 'pl-pop-vol-val', text: model.volume })) : null,
        vol7 ? h('div', { class: 'pl-pop-vol-line' },
          h('span', { class: 'pl-pop-vol-lbl', text: tp('forfaits.vol_7d') }),
          h('span', { class: 'pl-pop-vol-val', text: vol7 })) : null));
    }
  }
  // 2. The provider's own meter, when it has one.
  const secondaryPools = Array.isArray(item.secondaryPools) ? item.secondaryPools : [];
  const hasSecondary = secondaryPools.length > 0;
  if (item.primaryGroup) {
    body.appendChild(renderPopoverGroup(item.primaryGroup, hasSecondary ? 'primary' : null, item, nowMs));
  }
  if (hasSecondary) {
    const secWrap = h('div', { class: 'pl-pop-secondary' });
    for (const g of secondaryPools) {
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
  // 3. The 7-day curve (#911): the credit burn when the meter draws one, else the plain
  // daily consumption series of the account, when it holds two days or more.
  const usageDaily = item.usage7d && Array.isArray(item.usage7d.daily) ? item.usage7d.daily : null;
  const usageCurve = !curve && usageDaily && usageDaily.length >= 2 ? usageCurveSvg(usageDaily) : null;
  const deltas = Array.isArray(item.deltas) ? item.deltas : [];
  const forecasts = Array.isArray(item.forecasts) ? item.forecasts : [];
  if (curve || dayCurve || usageCurve || deltas.length || forecasts.length) {
    const trend = h('div', { class: 'pl-pop-trend' });
    const headRight = curve
      ? tp('forfaits.credit_peak', { pic: formatPercent(curve.pic, 1), pas: curve.step })
      : tp('forfaits.recent_deltas');
    const tokensTip = item.tokens7d > 0 ? tp('forfaits.tokens_7d_tip', { total: formatTokensShort(item.tokens7d) }) : null;
    trend.appendChild(h('div', { class: 'pl-pop-trend-head', title: scopesDraw ? tokensTip : null },
      h('strong', { text: curve
        ? tp('forfaits.activity_days', { n: curve.days })
        : dayHead ? dayHead.title
          : usageCurve ? tp('forfaits.activity_days', { n: usageDaily.length })
            : tp('forfaits.recent_deltas') }),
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
    if (usageCurve && !curve && !dayCurve) {
      trend.appendChild(h('div', { class: 'pl-pop-curve' },
        h('span', { class: 'f-curve-frame' },
          usageCurve,
          h('span', { class: 'fc-rep fc-rep-7j', text: tp('forfaits.days_short', { n: usageDaily.length }) }),
          h('span', { class: 'fc-rep fc-rep-24h', text: '24h' }))));
    }
    if (deltas.length) {
      trend.appendChild(h('div', { class: 'pl-pop-deltas' },
        ...deltas.map(([d, tag]) => burnPill(d, tag))));
    }
    for (const f of forecasts) {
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
  // No recent Codex session (#518): a neutral muted line, never the red failure one;
  // the last observed figure stays, with its age.
  const observedTxt = item.lastObserved ? tp('forfaits.cause_codex_no_recent_observed_short') : null;
  // An account without a meter or out of service says why, in its own words (#911).
  const bareTxt = item.suspended ? tp('forfaits.suspended_tip')
    : item.unmeasured ? tp(item.unconnected === true ? 'forfaits.unconnected_tip' : 'forfaits.unmeasured_tip')
      : null;
  body.appendChild(h('div', { class: 'pl-pop-foot' },
    item.causeDetail || item.cause
      ? h('span', { class: 'pl-pop-err', text: tp('forfaits.measure_failing', { cause: item.causeDetail || item.cause }) })
      : h('span', { text: [refusingSentence, bareTxt, observedTxt, measuredTxt].filter(Boolean).join(' · ') }),
    relTxt ? h('span', { text: relTxt }) : null));
  // The screen of the subscriptions holds what the sheet sums up: each account, its
  // machines, "Manual only", the attachments. Following the link closes the sheet.
  body.appendChild(h('a', { class: 'pl-pop-open', href: '/subscriptions',
    onclick: onClose }, tp('forfaits.open_subscriptions'), ' →'));

  pop.appendChild(body);
  return pop;
}

/** Positions the floating detail popover centered beneath the clicked trigger, clamped in view. */
export function positionPopover(pop, host, anchor) {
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
