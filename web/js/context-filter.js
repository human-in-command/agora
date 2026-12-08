/*
 * Agora v2 — the user's interface, context-filter.js:
 * the header's Work / Personal selector. One pill in the style of "Auto handoff" (`.ra-btn`)
 * shows the current mode (All, Work, Personal); a click opens a small menu of the
 * three exclusive choices (`menuitemradio`). The menu closes on a choice, on Escape or on a
 * click outside, and the focus goes back to the pill.
 *
 * The state is read from and written to `localStorage` (`agora.context_filter`, `{work,
 * personal}`); at each change the `agora:context-filter` event tells the screens (projects,
 * threads, documents, For you) to redraw. The selector shows only on those screens. The logic is in context-filter-pure.js. Started by app.js on unlock;
 * nothing at module load.
 */

import { $, appendAll, clear, h } from './core.js';
import { contextLabels, contextMode, filterAppliesTo, filterForMode, loadFilter, modeChoices, nextFilterFromStorage, saveFilter } from './context-filter-pure.js';
import { current } from './state.js';

let filter = null;
let started = false;

/** The current state (read from the storage the first time). */
export function currentContextFilter() {
  if (!filter) filter = loadFilter(globalThis.localStorage);
  return filter;
}

function closePop(focusBtn) {
  const pop = $('#context-filter-pop'); const btn = $('#context-filter-btn');
  if (!pop || pop.hidden) return;
  pop.hidden = true;
  if (btn) {
    btn.setAttribute('aria-expanded', 'false');
    if (focusBtn) btn.focus();
  }
}

function choose(mode, focusBtn = true) {
  if (mode !== contextMode(currentContextFilter())) {
    filter = filterForMode(mode);
    saveFilter(globalThis.localStorage, filter);
    dispatchEvent(new CustomEvent('agora:context-filter', { detail: filter }));
  }
  closePop(focusBtn);
  render();
}

/** Switches the active context mode programmatically (e.g. from the For You guardrail pill). */
export function setContextMode(mode) {
  choose(mode, false);
}

function fillPop(pop) {
  const labels = contextLabels();
  pop.setAttribute('aria-label', labels.group);
  appendAll(clear(pop), modeChoices(currentContextFilter()).map((c) => h('button', {
    class: 'cf-opt' + (c.on ? ' on' : ''), type: 'button', role: 'menuitemradio',
    'aria-checked': c.on ? 'true' : 'false', 'data-mode': c.mode, tabindex: c.on ? '0' : '-1',
    onclick: (ev) => { ev.stopPropagation(); choose(c.mode); },
  }, h('span', { class: 'cf-check', 'aria-hidden': 'true', text: c.on ? '✓' : '' }), h('span', { text: c.label }))));
}

function openPop() {
  const btn = $('#context-filter-btn'); const pop = $('#context-filter-pop');
  if (!btn || !pop) return;
  fillPop(pop);
  pop.hidden = false;
  btn.setAttribute('aria-expanded', 'true');
  const cur = $('.cf-opt.on', pop);
  if (cur) cur.focus();
}

function render() {
  const wrap = $('#context-filter');
  const btn = $('#context-filter-btn'); const pop = $('#context-filter-pop');
  if (!wrap || !btn || !pop) return;
  const labels = contextLabels();
  const mode = contextMode(currentContextFilter());
  // Only on the screens the filter acts on (Network, Sessions… show everything).
  wrap.hidden = !filterAppliesTo(current);
  if (wrap.hidden) closePop(false);
  btn.dataset.mode = mode;
  btn.title = `${labels.group} · ${labels[mode]}`;
  btn.setAttribute('aria-label', btn.title);
  appendAll(clear(btn), [
    h('i', { class: 'ra-p' + (mode === 'both' ? '' : ' marche'), 'aria-hidden': 'true' }),
    h('b', { text: labels[mode] })]);
  if (!pop.hidden) fillPop(pop);
}

function arm() {
  const btn = $('#context-filter-btn'); const pop = $('#context-filter-pop');
  if (!btn || !pop || btn.__armed) return;
  btn.__armed = true;
  btn.addEventListener('click', (ev) => {
    ev.stopPropagation();
    if (!pop.hidden) { closePop(false); return; }
    openPop();
  });
  document.addEventListener('click', (ev) => {
    if (!pop.hidden && !ev.target.closest('#context-filter')) closePop(false);
  });
  document.addEventListener('keydown', (ev) => {
    if (ev.key === 'Escape' && !pop.hidden) closePop(true);
  });
  // Up / Down (and Home / End) move between the three choices, as in a menu.
  pop.addEventListener('keydown', (ev) => {
    const opts = [...pop.querySelectorAll('.cf-opt')];
    const i = opts.indexOf(document.activeElement);
    let j = -1;
    if (ev.key === 'ArrowDown') j = (i + 1) % opts.length;
    else if (ev.key === 'ArrowUp') j = (i - 1 + opts.length) % opts.length;
    else if (ev.key === 'Home') j = 0;
    else if (ev.key === 'End') j = opts.length - 1;
    else if (ev.key === 'Tab') { closePop(false); return; }
    if (j < 0) return;
    ev.preventDefault();
    opts[j].focus();
  });
}

function onStorage(ev) {
  const res = nextFilterFromStorage(currentContextFilter(), globalThis.localStorage, ev ? ev.key : null);
  filter = res.filter;
  if (res.changed) {
    dispatchEvent(new CustomEvent('agora:context-filter', { detail: filter }));
  }
  render();
}

/** Shows or hides the selector for the screen just displayed (called by app.js on navigation). */
export function syncContextFilterView() {
  render();
}

/** Draws the selector and keeps its labels and cross-tab state in step. */
export function startContextFilter() {
  arm();
  render();
  if (!started) {
    started = true;
    addEventListener('agora:lang', render);
    addEventListener('storage', onStorage);
  }
}
