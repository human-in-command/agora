/*
 * Agora v2 — the user's interface, context-filter.js:
 * the header's dynamic Spaces selector. One pill in the style of "Auto handoff" (`.ra-btn`)
 * shows the active space (All by default); a click opens a menu of exclusive choices
 * (`menuitemradio`) populated from `GET /api/v3/ui/spaces`. The menu closes on a choice,
 * on Escape or on a click outside, and focus returns to the pill.
 *
 * The active selection is stored in `localStorage` (`agora.context_filter`, v2 `{mode}`);
 * on each change `agora:context-filter` tells filtered screens to reload. Reloads the
 * spaces list on startup and whenever `agora:spaces-changed` fires, falling back to `all`
 * if the stored space was deleted. A screen that changes the spaces awaits
 * `refreshSpaces()` before reading a filtered list.
 */

import { $, api, appendAll, clear, h } from './core.js';
import {
  SPACE_ALL,
  activeSpaceLabel,
  contextLabels,
  contextMode,
  filterAppliesTo,
  filterForMode,
  loadFilter,
  nextFilterFromStorage,
  reconcileFilter,
  saveFilter,
  spaceChoices,
  spacesCatalogSig,
  unfilteredPath,
} from './context-filter-pure.js';
import { current } from './state.js';

let filter = null;
let spaces = [];
let started = false;

/** The current filter state (read from storage the first time). */
export function currentContextFilter() {
  if (!filter) filter = loadFilter(globalThis.localStorage);
  return filter;
}

/** The cached list of user spaces fetched from GET /api/v3/ui/spaces. */
export function currentSpaces() {
  return spaces;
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
  const next = filterForMode(mode);
  if (contextMode(next) !== contextMode(currentContextFilter())) {
    filter = next;
    saveFilter(globalThis.localStorage, filter);
    dispatchEvent(new CustomEvent('agora:context-filter', { detail: filter }));
  }
  closePop(focusBtn);
  render();
}

/** Switches the active space mode programmatically. */
export function setContextMode(mode) {
  choose(mode, false);
}

function fillPop(pop) {
  const labels = contextLabels();
  pop.setAttribute('aria-label', labels.group);
  appendAll(clear(pop), spaceChoices(currentContextFilter(), spaces).map((c) => h('button', {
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
  const cur = $('.cf-opt.on', pop) || $('.cf-opt', pop);
  if (cur) cur.focus();
}

function render() {
  const wrap = $('#context-filter');
  const btn = $('#context-filter-btn'); const pop = $('#context-filter-pop');
  if (!wrap || !btn || !pop) return;
  const labels = contextLabels();
  const mode = contextMode(currentContextFilter());
  const label = activeSpaceLabel(currentContextFilter(), spaces);
  wrap.hidden = !filterAppliesTo(current);
  if (wrap.hidden) closePop(false);
  btn.dataset.mode = mode;
  btn.title = `${labels.group} · ${label}`;
  btn.setAttribute('aria-label', btn.title);
  appendAll(clear(btn), [
    h('i', { class: 'ra-p' + (mode === SPACE_ALL ? '' : ' marche'), 'aria-hidden': 'true' }),
    h('b', { text: label })]);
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
  // Up / Down / Home / End move across the menu choices.
  pop.addEventListener('keydown', (ev) => {
    const opts = [...pop.querySelectorAll('.cf-opt')];
    if (!opts.length) return;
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
  const res = nextFilterFromStorage(currentContextFilter(), globalThis.localStorage, ev ? ev.key : null, spaces);
  filter = res.filter;
  if (res.changed) {
    dispatchEvent(new CustomEvent('agora:context-filter', { detail: filter }));
  }
  render();
}

/**
 * Reloads spaces from GET /api/v3/ui/spaces and reconciles the active filter. A screen that
 * just changed the spaces awaits this before a filtered read: a deleted active space has
 * then already fallen back to `all`.
 */
export async function refreshSpaces() {
  try {
    const prevSig = spacesCatalogSig(spaces);
    const res = await api('GET', unfilteredPath('/api/v3/ui/spaces'));
    spaces = (res && Array.isArray(res.items)) ? res.items : [];
    const nextSig = spacesCatalogSig(spaces);
    const rec = reconcileFilter(currentContextFilter(), spaces);
    if (rec.changed) {
      filter = rec.filter;
      saveFilter(globalThis.localStorage, filter);
      dispatchEvent(new CustomEvent('agora:context-filter', { detail: filter }));
    }
    render();
    if (nextSig !== prevSig) {
      dispatchEvent(new CustomEvent('agora:spaces-loaded', { detail: spaces }));
    }
  } catch {
    // Keep existing spaces list if offline or locked.
  }
}

/** Shows or hides the selector for the screen just displayed (called by app.js on navigation). */
export function syncContextFilterView() {
  render();
}

/** Draws the selector, loads server spaces, and keeps labels and cross-tab state in step. */
export function startContextFilter() {
  arm();
  render();
  if (!started) {
    started = true;
    addEventListener('agora:lang', render);
    addEventListener('storage', onStorage);
    addEventListener('agora:spaces-changed', () => { refreshSpaces(); });
  }
  refreshSpaces();
}
