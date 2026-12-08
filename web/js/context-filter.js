/*
 * Agora v2 — the user's interface, context-filter.js:
 * the two header switches (Work / Personal) of the context filter. The state is read from
 * and written to `localStorage` (`agora.context_filter`); at each change the
 * `agora:context-filter` event tells the screens (projects, For you) to redraw.
 * The logic is in context-filter-pure.js. Started by app.js on unlock; nothing at module load.
 */

import { $, clear, h } from './core.js';
import { contextLabels, loadFilter, saveFilter, toggleContext, TAGS } from './context-filter-pure.js';

let filter = null;

/** The current state (read from the storage the first time). */
export function currentContextFilter() {
  if (!filter) filter = loadFilter(globalThis.localStorage);
  return filter;
}

function render() {
  const wrap = $('#context-filter');
  if (!wrap) return;
  const labels = contextLabels();
  const cur = currentContextFilter();
  wrap.setAttribute('aria-label', labels.group);
  wrap.hidden = false;
  clear(wrap);
  for (const tag of TAGS) {
    wrap.appendChild(h('button', {
      class: 'cf-switch' + (cur[tag] ? ' on' : ''), type: 'button', role: 'switch',
      'aria-checked': cur[tag] ? 'true' : 'false', 'aria-label': labels[tag], title: labels.hint,
      'data-context': tag,
      onclick: () => {
        filter = toggleContext(currentContextFilter(), tag);
        saveFilter(globalThis.localStorage, filter);
        render();
        dispatchEvent(new CustomEvent('agora:context-filter', { detail: filter }));
      },
    }, h('span', { class: 'cf-track', 'aria-hidden': 'true' }), h('span', { text: labels[tag] })));
  }
}

/** Draws the switches and keeps their labels in step with the language. */
export function startContextFilter() {
  render();
  addEventListener('agora:lang', render);
}
