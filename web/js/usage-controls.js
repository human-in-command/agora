/*
 * Odea v2 — usage-controls.js:
 * Period presets + custom date-range popover, explicit metric selector, Quick Views bar,
 * clickable filter breadcrumb, and metric-reactive streamchart panel for `/usage`.
 *
 * Native ES module, no build tool; leaf module imported by `usage.js`.
 */

import { tp } from './i18n-pure.js';
import { formatHourMinute, formatShortDay, formatShortDayTime } from './formats-pure.js';
import { appendAll, clear, h } from './core.js';
import { CHART_SLOTS, axisTop, legendEntries, streamLayers } from './usage-pure.js';
import { USAGE_METRICS, USAGE_PRESETS, formatMetricValue, toDateTimeLocal,
  usageAxisTicks } from './usage-investigation-pure.js';
import { choiceChips } from './filter-bar.js';
import { streamChart } from './charts.js';
import { t as tr } from './i18n.js';
import { usageIconSvg } from './usage-panels.js';

/** Formats a chart bar time range concisely for tooltips and breadcrumbs. */
export function barTimeLabel(bar, preset) {
  const from = new Date(bar.from), to = new Date(bar.to);
  if (bar.to - bar.from >= 6 * 3600e3) return `${formatShortDayTime(from)} – ${formatShortDayTime(to)}`;
  if (preset === '7d' || preset === '30d' || preset === '90d' || preset === 'all' || preset === 'custom') {
    return `${formatShortDayTime(from)} – ${formatHourMinute(to)}`;
  }
  return bar.to - bar.from <= 60e3 ? formatHourMinute(from) : `${formatHourMinute(from)} – ${formatHourMinute(to)}`;
}

/** Row 1: period presets (`15m`..`all`), custom `[from, to]` popover, and metric selector. */
export function renderPeriodAndMetricBar({
  el, usage, preset, customFrom, customTo, rangeOpen, rangeErr, metric,
  onPreset, onToggleRange, onApplyRange, onResetRange, onMetric,
}) {
  const sinceTxt = usage && usage.since ? formatShortDayTime(new Date(usage.since)) : '—';
  const untilTxt = usage && usage.until ? formatShortDayTime(new Date(usage.until)) : '—';

  let pop = null;
  if (rangeOpen) {
    const fVal = toDateTimeLocal(customFrom || (usage && usage.since) || Date.now() - 24 * 3600e3);
    const tVal = toDateTimeLocal(customTo || (usage && usage.until) || Date.now());
    const fromInp = h('input', { type: 'datetime-local', class: 'co-range-inp', value: fVal, 'aria-label': tr('usage.range_from') });
    const toInp = h('input', { type: 'datetime-local', class: 'co-range-inp', value: tVal, 'aria-label': tr('usage.range_to') });
    pop = h('div', { class: 'co-range-pop', role: 'dialog', 'aria-label': tr('usage.range_aria') },
      h('label', { class: 'co-range-field' }, h('span', { text: tr('usage.range_from') }), fromInp),
      h('label', { class: 'co-range-field' }, h('span', { text: tr('usage.range_to') }), toInp),
      rangeErr ? h('p', { class: 'co-range-err', text: rangeErr }) : null,
      h('div', { class: 'co-range-acts' },
        h('button', { type: 'button', class: 'btn', onclick: onResetRange, text: tr('usage.range_reset') }),
        h('button', { type: 'button', class: 'btn primary', onclick: () => onApplyRange(fromInp.value, toInp.value), text: tr('usage.range_apply') })));
  }

  appendAll(clear(el), [
    h('div', { class: 'co-period-left' },
      choiceChips(USAGE_PRESETS.map((p) => [p, tr(`usage.win_${p}`)]), preset === 'custom' ? null : preset, onPreset, tr('usage.window')),
      h('div', { class: 'co-range-wrap' },
        h('button', {
          class: `co-range-btn${preset === 'custom' || rangeOpen ? ' on' : ''}`,
          type: 'button',
          dataset: { usageRangeBtn: '1' },
          'aria-expanded': rangeOpen ? 'true' : 'false',
          onclick: onToggleRange,
        }, usageIconSvg('calendar', 13), h('span', { text: tp('usage.range_btn', { de: sinceTxt, a: untilTxt }) })),
        pop)),
    h('div', { class: 'co-metric-right' },
      h('span', { class: 'co-zone-lbl', text: tr('usage.metric_label') }),
      choiceChips(USAGE_METRICS.map((m) => [m, tr(`usage.metric_${m}`)]), metric, onMetric, tr('usage.metric_label'))),
  ]);
}

/** Left zone of Row 2: monochrome-SVG Quick Views (`Top consumers`, `By tier`, `Anomalies`). */
export function renderQuickViews({ el, quickView, filters, anomCount, onQuickView }) {
  const anomOn = (filters.status || []).includes('anomaly');
  const btn = (id, icon, label, on, badge) => h('button', {
    class: `co-qv-btn${on ? ' on' : ''}${id === 'anomalies' && anomCount ? ' has-anom' : ''}`,
    type: 'button',
    dataset: { quickView: id },
    'aria-pressed': on ? 'true' : 'false',
    onclick: () => onQuickView(id),
  }, usageIconSvg(icon, 13), h('span', { text: label }), badge ? h('em', { class: 'co-qv-n', text: String(badge) }) : null);

  appendAll(clear(el), [
    h('span', { class: 'co-zone-lbl', text: tr('usage.quick_views') }),
    h('div', { class: 'co-qv-group', role: 'group', 'aria-label': tr('usage.quick_views') },
      btn('top', 'bolt', tr('usage.view_top'), quickView === 'top' && !anomOn, null),
      btn('tier', 'bars', tr('usage.view_tier'), quickView === 'tier' && !anomOn, null),
      btn('anomalies', 'alert', tr('usage.view_anomalies'), anomOn, anomCount || null)),
  ]);
}

/** Right zone of Row 2: clickable scope breadcrumb reflecting active filters & picked slice. */
export function renderBreadcrumb({ el, fDims, filters, pickedBar, preset, quickView, onClearAll, onRemoveDim, onClearBar }) {
  const parts = [h('button', { type: 'button', class: 'co-crumb-item', onclick: onClearAll, text: tr('usage.all') })];
  for (const d of fDims) {
    const vals = filters[d.key];
    if (!vals || !vals.length) continue;
    const label = vals.length === 1 ? d.name(vals[0]) : `${d.label} (${vals.length})`;
    parts.push(h('span', { class: 'co-crumb-sep', text: '›' }));
    parts.push(h('button', {
      type: 'button', class: 'co-crumb-item on',
      title: tp('filters.remove', { nom: label }),
      onclick: () => onRemoveDim(d.key),
      text: label,
    }));
  }
  if (pickedBar) {
    parts.push(h('span', { class: 'co-crumb-sep', text: '›' }));
    parts.push(h('button', {
      type: 'button', class: 'co-crumb-item on',
      onclick: onClearBar,
      text: tp('usage.bar_picked', { when: barTimeLabel(pickedBar, preset) }),
    }));
  } else if (parts.length === 1) {
    parts.push(h('span', { class: 'co-crumb-sep', text: '›' }));
    parts.push(h('span', { class: 'co-crumb-tail', text: tr(`usage.view_${quickView === 'anomalies' ? 'tier' : quickView}`) }));
  }
  clear(el).appendChild(h('nav', { class: 'co-crumb', 'aria-label': tr('usage.crumb_aria') }, parts));
}

/** Metric-reactive chronological streamchart panel with color legend and drill-down buttons. */
export function renderRhythmPanel({ usage, bars, dim, offered, slots, index, metric, preset, onSplit, onPick }) {
  if (!bars.length) return h('section', { class: 'panel co-rhythm' }, h('p', { class: 'co-empty', text: tr('usage.nothing') }));
  // Without a color: the small consumers, or, for the levels, the models that have none.
  const nameOf = (key) => (key == null ? tp(dim.key === 'level' ? 'usage.no_level' : 'usage.others') : dim.name(key));
  const start = bars[0].from, end = bars[bars.length - 1].to;
  const since = usage.measured_since ? Date.parse(usage.measured_since) : null;
  const gap = since && since > bars[0].to ? Math.min(1, (since - start) / (end - start)) : 0;
  const fmt = (v) => formatMetricValue(v, metric);

  const tip = (i) => h('div', null,
    h('span', { class: 'ch-tip-t', text: barTimeLabel(bars[i], preset) }),
    h('b', { text: bars[i].total ? fmt(bars[i].total) : tr('usage.nothing') }),
    bars[i].parts.slice(0, CHART_SLOTS + 1).map((p) => h('span', { class: 'ch-tip-l' },
      h('i', { class: `cs-${slots.get(p.key) || 0}` }), h('em', { text: nameOf(p.key) }), h('span', { text: fmt(p.value) }))));

  const maxVal = Math.max(...bars.map((b) => b.total));
  const top = metric === 'quota' ? (maxVal > 0 ? Math.max(0.5, Math.ceil(maxVal * 1.2 * 2) / 2) : 1) : axisTop(maxVal);
  const ticks = usageAxisTicks(start, end).map((tk) => ({
    at: tk.at,
    label: tk.mode === 'day' ? formatShortDay(new Date(tk.ms)) : formatHourMinute(new Date(tk.ms)),
  }));
  const legendItems = legendEntries(bars, slots);
  const drillTargets = offered.filter((d) =>
    ['billing_tier', 'provider', 'account', 'level', 'project', 'model', 'thread', 'session'].includes(d.key));

  return h('section', { class: 'panel co-rhythm' },
    h('div', { class: 'co-chart-head' },
      h('div', { class: 'co-chart-title' },
        h('h2', { text: tr(`usage.chart_title_${metric}`) }),
        h('span', { class: 'co-chart-sub', text: dim.label })),
      legendItems.length ? h('div', { class: 'co-chart-legend' },
        legendItems.map(({ key, slot }) => h('span', { class: 'co-leg-item' }, h('i', { class: `cs-${slot}` }), h('span', { text: nameOf(key) })))) : null),
    drillTargets.length > 1 ? h('div', { class: 'co-drill', role: 'group', 'aria-label': tr('usage.drilldown_label') },
      h('span', { class: 'co-drill-label', text: tr('usage.split') }),
      drillTargets.map((t) => h('button', {
        class: `co-drill-btn${dim.key === t.key ? ' on' : ''}`,
        type: 'button',
        'aria-pressed': dim.key === t.key ? 'true' : 'false',
        onclick: () => onSplit(t.key),
        text: t.label,
      }))) : null,
    streamChart({
      bars: bars.map((b) => ({ total: b.total, label: `${barTimeLabel(b, preset)} : ${fmt(b.total)}` })),
      layers: streamLayers(bars, [...slots.keys(), null], top).map((l) => ({ ...l, slot: slots.get(l.key) || 0 })),
      top, format: fmt, ticks,
      gap: gap ? { width: gap, label: tp('usage.no_measure_before', { quand: formatShortDayTime(new Date(since)) }) } : null,
      picked: index >= 0 ? index : null,
      label: tr('usage.rhythm'), tip,
      onPick: (i) => onPick(bars[i].from),
    }));
}
