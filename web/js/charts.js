/*
 * Agora — charts.js: the drawing of the charts (HTML and SVG, no library). The calculations
 * come from the `*-pure.js` modules; the colors are the `--chart-*` tokens, through the
 * classes `cs-0` (others) to `cs-5` (css/usage.css).
 */

import { h } from './core.js';

const SVG_NS = 'http://www.w3.org/2000/svg';

/** An SVG element with its attributes. */
export function svg(tag, attrs, ...children) {
  const el = document.createElementNS(SVG_NS, tag);
  for (const [k, v] of Object.entries(attrs || {})) if (v != null) el.setAttribute(k, String(v));
  el.append(...children.filter(Boolean));
  return el;
}

/** A frame stretched over its box (0 to 100 both ways): its lines keep their width. */
function stretched(cls, ...children) {
  return svg('svg', { viewBox: '0 0 100 100', preserveAspectRatio: 'none', class: cls, 'aria-hidden': 'true' }, ...children);
}

/** The small curve of a quota: what was measured, then where it is heading (quotaCurve). */
export function quotaChart(curve) {
  return h('span', { class: 'ch-quota', 'aria-hidden': 'true' },
    stretched('ch-quota-svg',
      curve.fan ? svg('path', { class: 'ch-fan', d: curve.fan }) : null,
      curve.mid ? svg('path', { class: 'ch-mid', d: curve.mid }) : null,
      svg('path', { class: 'ch-past', d: curve.past })),
    curve.floor ? h('small', { text: `${curve.floor} %` }) : null,
    curve.nowX < 99.5 ? h('i', { class: 'ch-now', style: `left:${curve.nowX}%` }) : null);
}

/**
 * Stacked bars over time, the smoothed line above them.
 *   bars    [{ total, parts: [{ slot, value }], label }]
 *   top     the value at the top of the axis; `format(value)` writes it
 *   line    the smoothed totals
 *   ticks   [{ at (0..1), label }] under the chart
 *   gap     { width (0..1), label } at the left: the part nothing is known about, or null
 *   marks   [{ index, label }] above the spikes
 *   picked  the index of the bar held open, or null
 *   onPick(index), tip(index) → node
 */
export function barsChart({ bars, top, format, line, ticks, gap, marks, picked, label, onPick, tip }) {
  const n = bars.length;
  const tooltip = h('div', { class: 'ch-tip', hidden: true });
  const show = (i) => {
    tooltip.replaceChildren(tip(i));
    tooltip.hidden = false;
    const at = (i + 0.5) / n;
    tooltip.style.left = `${at * 100}%`;
    tooltip.classList.toggle('to-left', at > 0.6);
  };
  const buttons = bars.map((bar, i) => h('button', {
    class: `ch-bar${picked === i ? ' on' : ''}`, type: 'button', 'aria-label': bar.label,
    'aria-pressed': picked === i ? 'true' : 'false', tabindex: i === (picked ?? n - 1) ? '0' : '-1',
    dataset: { bar: String(i) },
    onmouseenter: () => show(i), onfocus: () => show(i), onclick: () => onPick(i) },
  h('span', { class: 'ch-stack', style: `height:${Math.min(100, bar.total / top * 100)}%` },
    bar.parts.map((p) => h('i', { class: `cs-${p.slot}`, style: `flex-grow:${p.value}` })))));
  const points = line.map((v, i) => `${i ? 'L' : 'M'}${((i + 0.5) / n * 100).toFixed(2)} ${(100 - Math.min(100, v / top * 100)).toFixed(2)}`).join('');
  return h('div', { class: 'ch-bars' },
    h('div', { class: 'ch-y', 'aria-hidden': 'true' },
      [1, 0.5, 0].map((k) => h('span', { text: k ? format(top * k) : '0' }))),
    h('div', { class: 'ch-plot', role: 'group', 'aria-label': label,
      onmouseleave: () => { tooltip.hidden = true; },
      onfocusout: () => { tooltip.hidden = true; },
      onkeydown: (ev) => {
        const step = { ArrowLeft: -1, ArrowRight: 1 }[ev.key];
        const i = buttons.indexOf(document.activeElement);
        if (!step || i < 0 || !buttons[i + step]) return;
        ev.preventDefault();
        buttons[i].tabIndex = -1; buttons[i + step].tabIndex = 0;
        buttons[i + step].focus();
      } },
    h('div', { class: 'ch-grid', 'aria-hidden': 'true' }, h('i'), h('i'), h('i')),
    gap ? h('div', { class: 'ch-gap', style: `width:${gap.width * 100}%` }, h('span', { text: gap.label })) : null,
    h('div', { class: 'ch-cols' }, buttons),
    points ? stretched('ch-line', svg('path', { d: points })) : null,
    marks.map((m) => h('span', { class: `ch-mark${m.index / n > 0.82 ? ' to-left' : m.index / n < 0.1 ? ' to-right' : ''}`,
      style: `left:${(m.index + 0.5) / n * 100}%;bottom:${Math.min(100, bars[m.index].total / top * 100)}%`,
      'aria-hidden': 'true', text: m.label })),
    tooltip),
    h('div', { class: 'ch-x', 'aria-hidden': 'true' },
      ticks.map((t) => h('span', { style: `left:${t.at * 100}%`, class: t.at < 0.04 ? 'to-right' : t.at > 0.96 ? 'to-left' : null, text: t.label }))));
}

/** A ring: `arcs` (pieArcs) and the color slot of each. */
export function ringChart(arcs, slots, label) {
  return svg('svg', { viewBox: '0 0 42 42', class: 'co-ring', role: 'img', 'aria-label': label },
    ...arcs.map((a, i) => svg('path', { d: a.d, fill: 'none', 'stroke-width': 5.5, class: `co-arc cs-${slots[i]}` })));
}
