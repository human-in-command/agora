/*
 * Agora v2 — the user's interface, auto-handoff.js:
 * the switch of automatic handoff in the header (the owner decided it must be easy to
 * enable/disable at the top of the window): a button showing the state (on/off) and the
 * threshold; clicking opens the menu: the switch, the threshold (a choice), the day's
 * counter; below, the separate switch for automatic handoff when a subscription is unavailable.
 * The logic is in auto-handoff-pure.js.
 *
 * Data: GET /api/v3/ui/settings/auto-handoff (at startup, then every 60 s while the tab is
 * visible, for the day's counter); PUT of the same path `{active}`, `{threshold}` or `{on_unavailable}` at each
 * action. A failure keeps the display and says so in the menu.
 *
 * Native ES module, no build tool; started by app.js on unlock (`showApp`), nothing at
 * module load.
 */

import { $, api, appendAll, clear, h } from './core.js';
import { registerPoll } from './poll.js';
import { t as tr } from './i18n.js';
import { tp } from './i18n-pure.js';
import { button, counter, explanation, k, thresholds, wakeupsPauseIndicator, wakeupsPauseSwitch } from './auto-handoff-pure.js';

const POLL_MS = 60000;
const PATH = '/api/v3/ui/settings/auto-handoff';

let setting = null;     // the last response read
let error = null;      // the last failure of an action, said in the menu
let timer = null;

function closePop() {
  const pop = $('#releve-auto-pop'); const btn = $('#releve-auto-btn');
  if (!pop || pop.hidden) return;
  pop.hidden = true;
  if (btn) btn.setAttribute('aria-expanded', 'false');
}

async function putDown(body) {
  try {
    setting = await api('PUT', PATH, body);
    error = null;
  } catch (e) {
    error = (e && (e.why || e.message)) || tp('ra.err_not_set');
  }
  render();
}

function toggle(on, label, body, cls = '') {
  return h('button', { class: 'ra-inter' + (cls ? ' ' + cls : '') + (on ? ' on' : ''), type: 'button', role: 'switch',
    'aria-checked': on ? 'true' : 'false', 'aria-label': label,
    onclick: () => putDown(body) },
  h('span', { class: 'ra-swipe', 'aria-hidden': 'true' }),
  h('span', { text: on ? tr('ra.running') : tr('ra.stopped') }));
}

function fillPop(pop) {
  const r = setting;
  const inter = toggle(r.active, tr('ra.title'), { active: !r.active });
  const wp = wakeupsPauseSwitch(r);
  const choice = h('div', { class: 'ra-seuils', role: 'radiogroup', 'aria-label': tr('ra.threshold') },
    thresholds(r).map((s) => h('button', { class: 'chip' + (s.choisi ? ' on' : ''), type: 'button', role: 'radio',
      'aria-checked': s.choisi ? 'true' : 'false', title: s.defaut ? tp('ra.default_threshold') : null, 'data-defaut': s.defaut ? '1' : null,
      text: s.texte,
      onclick: () => { if (!s.choisi) putDown({ threshold: s.valeur }); } })));
  appendAll(clear(pop), [
    h('div', { class: 'ra-pop-h' }, h('b', { text: tr('ra.title') }), inter),
    h('div', { class: 'ra-lbl', text: tr('ra.threshold') }),
    choice,
    h('p', { class: 'ra-expl', text: explanation(r) }),
    r.today ? h('p', { class: 'ra-day', text: counter(r.today) }) : null,
    h('div', { class: 'ra-pop-h ra-quota' }, h('b', { text: tr('ra.unavailable_title') }),
      toggle(r.on_unavailable, tr('ra.unavailable_title'), { on_unavailable: !r.on_unavailable })),
    h('p', { class: 'ra-expl', text: tr('ra.unavailable_explain') }),
    h('div', { class: 'ra-pop-h ra-quota' }, h('b', { text: wp.label }),
      toggle(wp.actif, wp.label, wp.prochain, 'ra-inter-warn')),
    h('p', { class: 'ra-expl', text: wp.aide }),
    error ? h('p', { class: 'ra-err', role: 'alert', text: tp('ra.refused', { erreur: error }) }) : null]);
}

function renderPauseIndicator() {
  const ind = $('#wakeups-paused-ind');
  if (!ind) return;
  const p = wakeupsPauseIndicator(setting);
  ind.hidden = !p;
  if (!p) return;
  ind.title = p.titre;
  ind.setAttribute('aria-label', p.titre);
  appendAll(clear(ind), [
    h('i', { class: 'wk-pause-dot', 'aria-hidden': 'true' }),
    h('span', { class: 'wk-pause-txt', text: p.texte }),
  ]);
}

function render() {
  const wrap = $('#releve-auto');
  if (!wrap) return;
  const b = button(setting);
  wrap.hidden = !b;
  if (!b) { closePop(); renderPauseIndicator(); renderEntryMenu(); return; }
  const btn = $('#releve-auto-btn'); const pop = $('#releve-auto-pop');
  btn.dataset.etat = b.etat;
  btn.title = b.titre;
  btn.setAttribute('aria-label', b.titre);
  appendAll(clear(btn), [
    h('i', { class: `ra-p ${b.etat}`, 'aria-hidden': 'true' }),
    h('span', { class: 'ra-t' }, h('span', { class: 'ra-long', text: tr('ra.label') }),
      h('b', { text: setting.active ? ` ${k(setting.threshold)}` : ` ${tr('ra.off')}` }))]);
  renderPauseIndicator();
  if (!pop.hidden) fillPop(pop);
  renderEntryMenu();
}

// On phones, the pill leaves the header (agora.css); the setting is in the ⋯ menu, an entry
// "Auto handoff · 500 k" that opens the same panel. On desktop, the entry is not shown.
function menuEntry() {
  const menu = $('#menu-pop');
  if (!menu) return null;
  let e = $('.menu-successor', menu);
  if (e) return e;
  const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
  svg.setAttribute('viewBox', '0 0 24 24');
  for (const d of ['M4 12a8 8 0 0 1 13.7-5.6L20 8.5', 'M20 4v4.5h-4.5', 'M20 12a8 8 0 0 1-13.7 5.6L4 15.5', 'M4 20v-4.5h4.5']) {
    const p = document.createElementNS('http://www.w3.org/2000/svg', 'path');
    p.setAttribute('d', d);
    svg.appendChild(p);
  }
  e = h('button', { class: 'menu-item menu-successor', type: 'button', role: 'menuitem', hidden: true,
    onclick: () => {
      // The ⋯ menu closes on this touch (app.js), then the panel opens: after propagation,
      // so the panel's "click outside" does not close it.
      setTimeout(openPop, 0);
    } },
  h('span', { class: 'menu-ic', 'aria-hidden': 'true' }, svg),
  h('span', { class: 'menu-txt' }, h('span', { class: 'menu-name' }),
    h('span', { class: 'menu-help', text: tp('ra.menu_help') })));
  const anchor = $('.menu-item[data-view="personnes"]', menu) || $('.menu-item', menu);
  if (anchor) anchor.before(e); else menu.appendChild(e);
  return e;
}

// On desktop the entry stays `hidden` (not only masked by the stylesheet): the menu arrows
// (app.js) skip hidden entries.
const PHONE = typeof matchMedia === 'function' ? matchMedia('(max-width: 640px)') : null;

function renderEntryMenu() {
  const e = menuEntry();
  if (!e) return;
  const b = button(setting);
  e.hidden = !b || !(PHONE && PHONE.matches);
  if (!b) return;
  $('.menu-name', e).textContent = `${tr('ra.label')} · ${setting.active ? k(setting.threshold) : tr('ra.off')}`;
  e.title = b.titre;
}

function openPop() {
  const btn = $('#releve-auto-btn'); const pop = $('#releve-auto-pop');
  if (!btn || !pop || !setting) return;
  error = null;
  fillPop(pop);
  pop.hidden = false;
  btn.setAttribute('aria-expanded', 'true');
}

function arm() {
  const btn = $('#releve-auto-btn'); const pop = $('#releve-auto-pop');
  if (!btn || !pop || btn.__arme) return;
  btn.__arme = true;
  if (PHONE && PHONE.addEventListener) PHONE.addEventListener('change', renderEntryMenu);
  btn.addEventListener('click', (ev) => {
    ev.stopPropagation();
    if (!pop.hidden) { closePop(); return; }
    openPop();
  });
  const pauseInd = $('#wakeups-paused-ind');
  if (pauseInd) {
    pauseInd.addEventListener('click', (ev) => {
      ev.stopPropagation();
      if (!pop.hidden) { closePop(); return; }
      openPop();
    });
  }
  document.addEventListener('click', (ev) => {
    if (!pop.hidden && !ev.target.closest('#releve-auto') && !ev.target.closest('#wakeups-paused-ind')) closePop();
  });
  document.addEventListener('keydown', (ev) => {
    if (ev.key === 'Escape' && !pop.hidden) { closePop(); btn.focus(); }
  });
}

/**
 * Rereads the setting (and the day's counter); a failing read keeps the display.
 */
export async function readSuccessorAuto(opts) {
  try {
    setting = await api('GET', PATH, undefined, opts);
  } catch (e) { /* keeps the display */ }
  render();
  return setting;
}

/**
 * Starts the indicator: first read, then every 60 s while the tab is visible.
 */
export function startSuccessorAuto() {
  arm();
  readSuccessorAuto();
  if (timer) return;
  timer = registerPoll('auto-handoff', () => {
    readSuccessorAuto({ delaiMs: 15000 });
  }, {
    intervalMs: POLL_MS,
    sse: 'keep',
    respectHidden: true,
    when: () => document.visibilityState === 'visible',
  });
}
