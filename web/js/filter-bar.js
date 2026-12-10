/*
 * Agora — filter-bar.js: the filter bar shared by the Usage, Documents and Sessions screens.
 * On one line, right above what it filters: the screen's own leading control (a period, a
 * view), the chips of an inline dimension, then one pill per other dimension. A pill opens a
 * list where several values can be ticked; it stays open while ticking, and the screen
 * redraws underneath. On a phone the list is a sheet at the bottom of the screen.
 *
 * The bar keeps its own node: the screen mounts `bar.el` once and calls `bar.update(…)` at
 * each read, so that an open list, its search and the focus survive the poll. The rules live
 * in filter-bar-pure.js.
 */

import { appendAll, clear, h } from './core.js';
import { tp } from './i18n-pure.js';
import { facetOptions, hasFilters, pillText, searchOptions, toggleValue,
  withValues } from './filter-bar-pure.js';

const SEARCH_FROM = 8;   // a list this long gets a search field

let openBar = null;      // one list open at a time, all bars together

document.addEventListener('click', (ev) => {
  if (openBar && !ev.target.closest('.fb-pop, .fb-pill')) openBar.close(false);
});
document.addEventListener('keydown', (ev) => {
  if (ev.key === 'Escape' && openBar) openBar.close(true);
});

/** The chips of one exclusive choice (a period, a view): `list` is `[[id, label], …]`. */
export function choiceChips(list, current, choose, label) {
  return h('div', { class: 'fb-seg', role: 'group', 'aria-label': label },
    list.map(([id, text]) => h('button', { class: `fb-chip${id === current ? ' on' : ''}`, type: 'button',
      dataset: { fb: `choice:${id}` }, 'aria-pressed': id === current ? 'true' : 'false', text,
      onclick: () => choose(id) })));
}

/**
 * A filter bar. `onChange(state)` is called at each choice.
 * `update({ lead, dims, rows, state, weight, figure })`: `lead` a node or null, `weight(row)`
 * what orders the options, `figure(option)` the number shown beside each.
 */
export function createFilterBar({ onChange }) {
  const el = h('div', { class: 'fb', role: 'search', 'aria-label': tp('filters.aria') });
  let view = { lead: null, dims: [], rows: [], state: {}, weight: () => 1, figure: (o) => String(o.count) };
  let openKey = null;
  let query = '';

  const bar = {
    el,
    update(next) { view = { ...view, ...next }; draw(); },
    close(focus) {
      const key = openKey;
      openKey = null; query = '';
      if (openBar === bar) openBar = null;
      draw();
      if (focus && key) el.querySelector(`[data-fb="pill:${key}"]`)?.focus();
    },
  };

  const change = (state) => { view = { ...view, state }; draw(); onChange(state); };

  function open(key) {
    if (openKey === key) { bar.close(false); return; }
    if (openBar && openBar !== bar) openBar.close(false);
    openBar = bar; openKey = key; query = '';
    draw();
    // With a mouse, typing searches at once; on a phone the keyboard would hide the list.
    if (matchMedia('(hover: hover)').matches) el.querySelector('.fb-search')?.focus({ preventScroll: true });
  }

  // Which controls show does not depend on the other filters: they do not move under the hand.
  function everyOption(dim) {
    return facetOptions(view.rows, view.dims, { [dim.key]: view.state[dim.key] || [] }, dim.key, view.weight);
  }

  function inlineChips(dim) {
    const options = everyOption(dim);
    if (options.length < 2 && !options.some((o) => o.on)) return null;
    return h('div', { class: 'fb-inline', role: 'group', 'aria-label': dim.label },
      options.map((o) => h('button', { class: `fb-chip${o.on ? ' on' : ''}`, type: 'button',
        dataset: { fb: `${dim.key}:${o.value}` }, 'aria-pressed': o.on ? 'true' : 'false',
        onclick: () => change(toggleValue(view.state, dim.key, o.value)) }, o.label)));
  }

  function pill(dim) {
    const { label, choice } = pillText(dim, view.state);
    const isOpen = openKey === dim.key;
    if (!choice && !isOpen && everyOption(dim).length < 2) return null;
    return h('span', { class: 'fb-wrap' },
      h('button', { class: `fb-pill${choice ? ' on' : ''}`, type: 'button', dataset: { fb: `pill:${dim.key}` },
        'aria-haspopup': 'dialog', 'aria-expanded': isOpen ? 'true' : 'false', onclick: () => open(dim.key) },
      h('span', { text: label }), choice ? h('b', { text: choice }) : null,
      h('i', { class: 'fb-caret', 'aria-hidden': 'true' })),
      isOpen ? popover(dim) : null);
  }

  function popover(dim) {
    const options = facetOptions(view.rows, view.dims, view.state, dim.key, view.weight);
    const held = view.state[dim.key] || [];
    const list = h('div', { class: 'fb-list' });
    const fill = () => {
      const shown = searchOptions(options, query);
      appendAll(clear(list), shown.length ? shown.map((o) => h('button', {
        class: `fb-opt${o.on ? ' on' : ''}`, type: 'button', role: 'checkbox',
        'aria-checked': o.on ? 'true' : 'false', dataset: { fb: `opt:${o.value}` },
        onclick: () => change(toggleValue(view.state, dim.key, o.value)) },
      h('span', { class: 'fb-tick', 'aria-hidden': 'true', text: o.on ? '✓' : '' }),
      h('span', { class: 'fb-opt-name', text: o.label, title: o.label }),
      h('span', { class: 'fb-opt-n', text: view.figure(o) })))
        : [h('p', { class: 'fb-none', text: tp('filters.none') })]);
    };
    fill();
    const search = options.length >= SEARCH_FROM ? h('input', { class: 'fb-search', type: 'search',
      'data-poll-free': true, dataset: { fb: 'search' }, placeholder: tp('filters.search'),
      'aria-label': tp('filters.search') }) : null;
    if (search) {
      search.value = query;
      search.addEventListener('input', () => { query = search.value; fill(); });
    }
    return h('div', { class: 'fb-pop', role: 'dialog', 'aria-label': dim.label },
      h('div', { class: 'fb-pop-head' },
        h('b', { text: dim.label }),
        held.length ? h('button', { class: 'fb-link', type: 'button', dataset: { fb: 'reset' },
          text: tp('filters.all'), onclick: () => change(withValues(view.state, dim.key, [])) }) : null,
        h('button', { class: 'fb-link fb-done', type: 'button', text: tp('filters.done'),
          onclick: () => bar.close(true) })),
      search, list);
  }

  function draw() {
    // What the reader holds survives the redraw: the focus, the caret and the scroll.
    const focused = el.contains(document.activeElement) ? document.activeElement : null;
    const mark = focused && focused.dataset.fb;
    const caret = focused && focused.tagName === 'INPUT' ? focused.selectionStart : null;
    const scroll = el.querySelector('.fb-list')?.scrollTop || 0;
    const scrollX = el.querySelector('.fb-dims')?.scrollLeft || 0;
    const on = hasFilters(view.state);
    el.classList.toggle('is-open', openKey != null);
    appendAll(clear(el), [
      view.lead,
      h('div', { class: 'fb-dims' },
        view.dims.filter((d) => d.inline).map(inlineChips),
        view.dims.filter((d) => !d.inline).map(pill),
        on ? h('button', { class: 'fb-link fb-clear', type: 'button', dataset: { fb: 'clear' },
          text: tp('filters.clear'), onclick: () => { openKey = null; change({}); } }) : null),
    ]);
    const dims = el.querySelector('.fb-dims');
    if (dims) dims.scrollLeft = scrollX;
    const list = el.querySelector('.fb-list');
    if (list) list.scrollTop = scroll;
    if (mark) {
      const again = [...el.querySelectorAll('[data-fb]')].find((n) => n.dataset.fb === mark);
      again?.focus({ preventScroll: true });
      if (again && caret != null) again.setSelectionRange(caret, caret);
    }
  }

  return bar;
}
