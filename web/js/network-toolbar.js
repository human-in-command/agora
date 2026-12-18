/*
 * Odea v2 — the user's interface, network-toolbar.js:
 * the controls laid over the Network scene: the label layer, the buttons (Reframe, rendering
 * selector when several are offered, Style, legend), the filter bar and the legend. Owner of
 * these elements (`graph.labelLayer`, `graph.bCadrer`, `graph.styleEl`, `graph.filterBar`,
 * `graph.legend*`).
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { $, appendAll, h } from './core.js';
import { OFFERED_RENDERS, RENDERS, rendered, renderedName } from './network-renders.js';
import { createFilterBar } from './network-filter.js';
import { frameView, reframeTitle } from './network-frame.js';
import { graph } from './network-graph.js';
import { themeGroup } from './theme.js';
import { tp } from './i18n-pure.js';
import { t as tr } from './i18n.js';
import { updateCaption } from './network-caption.js';

/** Build the controls over the scene; `applyRendered(name)` switches the rendering. */
export function buildToolbar(applyRendered) {
  // The name layer, on hover only: an element per entity, placed on the panel above the
  // canvas, positioned each frame on the node projection. It does not capture the mouse:
  // hover and clicks go to the graph.
  graph.labels = new Map();
  graph.labelLayer = h('div', { class: 'glabels', 'aria-hidden': 'true' });
  $('#graph-wrap').insertBefore(graph.labelLayer, $('#graph-wrap').firstChild);

  // The buttons, small and sober, in the corner of the panel.
  const tools = h('div', { class: 'graph-tools' });
  const frameViewB = h('button', { class: 'gtool', type: 'button', text: tr('net.reframe'),
    title: reframeTitle() });
  graph.bCadrer = frameViewB;
  frameViewB.addEventListener('click', () => frameView(true));
  // the scene rendering, to compare live.
  const renderedSel = h('select', { class: 'gtool', title: tp('net.render_tip'),
    'aria-label': tp('net.render_aria') },
    OFFERED_RENDERS.map((k) => h('option', { value: k, text: tp('net.render_opt', { nom: RENDERS[k].nom }) })));
  renderedSel.value = renderedName();
  renderedSel.addEventListener('change', () => applyRendered(renderedSel.value));
  // the graph alone: the full legend folds behind this button, a "?" icon (the heat ramp is
  // only in it); odea.css masks both below 900 px, where shapes read on hover.
  const bStyle = h('button', {
    class: 'gtool gtool-style',
    type: 'button',
    text: tp('net.style_btn'),
    title: tp('net.style_tip'),
    'aria-label': tp('net.style_aria'),
    'aria-pressed': 'false',
  });
  graph.styleEl = h('div', { class: 'gstyle-pop', hidden: true }, themeGroup());
  bStyle.addEventListener('click', (ev) => {
    ev.stopPropagation();
    const open = graph.styleEl.hidden;
    graph.styleEl.hidden = !open;
    bStyle.classList.toggle('on', open);
    bStyle.setAttribute('aria-pressed', open ? 'true' : 'false');
  });
  document.addEventListener('click', (ev) => {
    if (!graph.styleEl || graph.styleEl.hidden) return;
    if (graph.styleEl.contains(ev.target) || bStyle.contains(ev.target)) return;
    graph.styleEl.hidden = true;
    bStyle.classList.remove('on');
    bStyle.setAttribute('aria-pressed', 'false');
  });
  const captionB = h('button', { class: 'gtool gtool-caption', type: 'button', text: '?',
    title: tp('net.legend_tip'), 'aria-label': tp('net.legend_aria'),
    'aria-pressed': 'false' });
  captionB.addEventListener('click', () => {
    const open = graph.legendEl.classList.toggle('ouverte');
    captionB.classList.toggle('on', open);
    captionB.setAttribute('aria-pressed', open ? 'true' : 'false');
  });
  graph.filterBar = createFilterBar('graph-tools graph-filter');
  appendAll(tools, [OFFERED_RENDERS.length > 1 ? renderedSel : null, frameViewB, bStyle, captionB].filter(Boolean));
  $('#graph-wrap').appendChild(tools);
  $('#graph-wrap').appendChild(graph.filterBar.el);
  $('#graph-wrap').appendChild(graph.styleEl);

  // The legend: sober, short lines, opened by the "Legend" button. Two encodings say
  // everything: color = repository (the dots of present repositories, followed at each
  // refresh by updateCaption; a click opens the choice of its color: palette slots then
  // "other…", set by the interface route), shape = session state (the language of
  // peindreSession, above). Displayed thresholds follow window.thresholds.
  graph.legendAct = h('span');
  graph.legendPause = h('span');
  graph.legendDepots = h('span', { class: 'lg-repos' });
  graph.legendChoixEl = h('div', { class: 'lg-l lg-choice', role: 'group', hidden: true });
  graph.legendEl = h('div', { class: 'glegend', role: 'group', 'aria-label': tp('net.legend_group_aria') },
    h('div', { class: 'lg-l' },
      h('span', { text: tp('net.lg_repo') }), ' ', graph.legendDepots),
    graph.legendChoixEl,
    h('div', { class: 'lg-l' },
      h('span', { text: tp('net.lg_icon') })),
    h('div', { class: 'lg-l' },
      h('span', { text: tp('net.lg_work') })),
    h('div', { class: 'lg-l' },
      h('span', { class: 'lg s', text: '●' }),
      // the column says context, the island the repository
      h('span', { text: rendered().g5 ? tp('net.lg_col_ctx') : tp('net.lg_size_msgs') }), '  ',
      h('span', { class: 'lg h', text: '⊙' }), h('span', { text: tp('net.human_one') }), '  ',
      h('span', { class: 'lg inv', text: '⊙' }), h('span', { text: tp('net.lg_guest') }), '  ',
      h('span', { class: 'lg f', text: '◇' }), h('span', { text: tp('net.thread_one') }), '  ',
      h('span', { class: 'lg a', text: '◆' }), h('span', null, `${tp('net.th_active')} `, graph.legendAct), '  ',
      h('span', { class: 'lg p', text: '◆' }), h('span', null, `${tp('ss.paused')} `, graph.legendPause), '  ',
      h('span', { class: 'lg e', text: '◆' }), h('span', { text: tp('net.th_idle') })),
    h('div', { class: 'lg-l' },
      h('span', { text: tp('net.lg_waves') })),
    h('div', { class: 'lg-l' },
      h('span', { text: tp('net.lg_liveliness') })),
    h('div', { class: 'lg-l' },
      h('span', { text: tp('net.lg_dashed') })),
    rendered().g5 ? h('div', { class: 'lg-l' },
      h('span', { text: tp('net.lg_g5') })) : null,
    h('div', { class: 'lg-l' },
      h('span', { text: tp('net.lg_heat_cold') }),
      h('span', { class: 'lg-chaleur', 'aria-hidden': 'true' }),
      h('span', { text: tp('net.lg_heat_hot') })),
    // only when something is shared in the scene.
    graph.legendEquipe = h('div', { class: 'lg-l', hidden: true },
      h('span', { text: tp('net.lg_team') })));
  graph.legendEl = $('#graph-wrap').appendChild(graph.legendEl);
  updateCaption();
}
