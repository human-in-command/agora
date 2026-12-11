/*
 * Agora — charts.js: the drawing of the charts (HTML and SVG, no library). The calculations
 * come from the `*-pure.js` modules; the colors are the `--chart-*` tokens, through the
 * classes `cs-0` (others) to `cs-6` (css/usage.css).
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

let gradients = 0;

/** A vertical fade of the color `--cs` in force; `stops`: `[[offset, opacity], …]`. */
function fade(id, stops) {
  return svg('defs', null, svg('linearGradient', { id, x1: 0, y1: 0, x2: 0, y2: 1 },
    ...stops.map(([offset, opacity]) => svg('stop', { class: 'ch-stop', offset, 'stop-opacity': opacity }))));
}

/** The curve of a quota: what was measured, then where it is heading (quotaCurve). */
export function quotaChart(curve) {
  const id = `ch-fade-${++gradients}`;
  return h('span', { class: 'ch-quota', 'aria-hidden': 'true' },
    (curve.holes || []).map(([x, width]) => h('i', { class: 'ch-hole', style: `left:${x}%;width:${width}%` })),
    stretched('ch-quota-svg', fade(id, [[0, 0.3], [1, 0.03]]),
      curve.fan ? svg('path', { class: 'ch-fan', d: curve.fan }) : null,
      curve.area ? svg('path', { class: 'ch-under', fill: `url(#${id})`, d: curve.area }) : null,
      curve.mid ? svg('path', { class: 'ch-mid', d: curve.mid }) : null,
      svg('path', { class: 'ch-past', d: curve.past })),
    curve.nowX < 99.5 ? h('i', { class: 'ch-now', style: `left:${curve.nowX}%` }) : null,
    h('i', { class: 'ch-dot', style: `left:${curve.last[0]}%;top:${curve.last[1]}%` }),
    curve.fullX != null ? h('i', { class: 'ch-dot is-full', style: `left:${curve.fullX}%;top:0` }) : null);
}

/**
 * The use over time, in stacked layers.
 *   bars    [{ total, label }], the moments that can be read and held
 *   layers  [{ slot, area, edge }] from the bottom up (streamLayers)
 *   top     the value at the top of the axis; `format(value)` writes it
 *   ticks   [{ at (0..1), label }] under the chart
 *   gap     { width (0..1), label } at the left: the part nothing is known about, or null
 *   picked  the index of the moment held open, or null
 *   onPick(index), tip(index) → node
 */
export function streamChart({ bars, layers, top, format, ticks, gap, picked, label, onPick, tip }) {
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
  h('i', { style: `bottom:${Math.min(100, bar.total / top * 100)}%` })));
  // From the top down: where a layer is empty, its line lies under that of the one below.
  const painted = layers.slice().reverse().map(({ slot, area, edge }) => {
    const id = `ch-fade-${++gradients}`;
    return svg('g', { class: `cs-${slot}` }, fade(id, slot ? [[0, 0.95], [1, 0.5]] : [[0, 0.3], [1, 0.12]]),
      svg('path', { fill: `url(#${id})`, d: area }), svg('path', { class: 'ch-edge', d: edge }));
  });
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
    stretched('ch-stream', ...painted),
    h('div', { class: 'ch-cols' }, buttons),
    tooltip),
    h('div', { class: 'ch-x', 'aria-hidden': 'true' },
      ticks.map((t) => h('span', { style: `left:${t.at * 100}%`, class: t.at < 0.04 ? 'to-right' : t.at > 0.96 ? 'to-left' : null, text: t.label }))));
}

/** A ring: `arcs` (pieArcs) and the color slot of each. */
export function ringChart(arcs, slots, label) {
  return svg('svg', { viewBox: '0 0 42 42', class: 'co-ring', role: 'img', 'aria-label': label },
    ...arcs.map((a, i) => svg('path', { d: a.d, fill: 'none', 'stroke-width': 5.5, class: `co-arc cs-${slots[i]}` })));
}
