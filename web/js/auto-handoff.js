/*
 * Odea v2 — the user's interface, auto-handoff.js:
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

/** @template {keyof import('../../tests/front/types/api.generated.js').Routes} R @typedef {import('../../tests/front/types/api.generated.js').Reply<R>} Reply */
import { $, api, appendAll, clear, h } from './core.js';
import { registerPoll } from './poll.js';
import { t as tr } from './i18n.js';
import { tp } from './i18n-pure.js';
import { button, counter, explanation, k, thresholds, wakeupsPauseIndicator, wakeupsPauseSwitch } from './auto-handoff-pure.js';
import {
  WARM_HIBERNATE_BOUNDS,
  validateWarmHibernateForm,
  warmHibernatePayloadDiff,
  warmHibernateState,
} from './warm-hibernate-pure.js';

const POLL_MS = 60000;
const PATH = '/api/v3/ui/settings/auto-handoff';

/** @type {Reply<'GET /api/v3/ui/settings/auto-handoff'> | null} */
let setting = null;     // the last response read
let error = null;      // the last failure of an action, said in the menu
let whError = null;    // inline validation error for the warm hibernation form
let whSaved = false;   // brief confirmation after saving warm hibernation thresholds
let whFallbackOpen = false;
let timer = null;

function closePop() {
  const pop = $('#releve-auto-pop'); const btn = $('#releve-auto-btn');
  if (!pop || pop.hidden) return;
  pop.hidden = true;
  if (btn) btn.setAttribute('aria-expanded', 'false');
}

async function putDown(body, opts = {}) {
  try {
    setting = /** @type {Reply<'PUT /api/v3/ui/settings/auto-handoff'>} */ (await api('PUT', PATH, body));
    error = null;
    if (opts.whForm) {
      whError = null;
      whSaved = true;
    }
  } catch (e) {
    const msg = (e && (e.why || e.message)) || tp('ra.err_not_set');
    if (opts.whForm) {
      whError = msg;
      whSaved = false;
    } else {
      error = msg;
    }
  }
  render(true);
}

function toggle(on, label, body, cls = '') {
  return h('button', { class: 'ra-inter' + (cls ? ' ' + cls : '') + (on ? ' on' : ''), type: 'button', role: 'switch',
    'aria-checked': on ? 'true' : 'false', 'aria-label': label,
    onclick: () => putDown(body) },
  h('span', { class: 'ra-swipe', 'aria-hidden': 'true' }),
  h('span', { text: on ? tr('ra.running') : tr('ra.stopped') }));
}

function warmHibernateSection(r) {
  const wh = warmHibernateState(r);
  const b = WARM_HIBERNATE_BOUNDS;
  const idleInput = h('input', {
    class: 'wh-input',
    type: 'number',
    inputmode: 'numeric',
    name: 'warm_hibernate_idle_minutes',
    min: String(b.idleMinutes.min),
    max: String(b.idleMinutes.max),
    step: '5',
    value: String(wh.idleMinutes),
    'aria-label': tp('wh.idle_label'),
  });
  const ctxInput = h('input', {
    class: 'wh-input',
    type: 'number',
    inputmode: 'numeric',
    name: 'warm_hibernate_context_min',
    min: String(b.contextMin.min),
    max: String(b.contextMin.max),
    step: '5000',
    value: String(wh.contextMin),
    'aria-label': tp('wh.context_label'),
  });
  const reqInput = h('input', {
    class: 'wh-input',
    type: 'number',
    inputmode: 'numeric',
    name: 'warm_hibernate_fallback_requests',
    min: String(b.fallbackRequests.min),
    max: String(b.fallbackRequests.max),
    step: '1',
    value: wh.fallbackRequests != null ? String(wh.fallbackRequests) : '',
    placeholder: String(b.fallbackRequests.default),
    'aria-label': tp('wh.fallback_requests_label'),
  });
  const tokInput = h('input', {
    class: 'wh-input',
    type: 'number',
    inputmode: 'numeric',
    name: 'warm_hibernate_fallback_tokens',
    min: String(b.fallbackTokens.min),
    max: String(b.fallbackTokens.max),
    step: '10000',
    value: wh.fallbackTokens != null ? String(wh.fallbackTokens) : '',
    placeholder: String(b.fallbackTokens.default),
    'aria-label': tp('wh.fallback_tokens_label'),
  });

  const statusEl = h('p', {
    class: whError ? 'ra-err wh-status' : 'wh-saved wh-status',
    role: whError ? 'alert' : 'status',
    hidden: !whError && !whSaved,
    text: whError || (whSaved ? tp('wh.saved') : ''),
  });

  const clearStatus = () => {
    if (whError || whSaved) {
      whError = null;
      whSaved = false;
      statusEl.hidden = true;
      statusEl.textContent = '';
    }
  };
  for (const inp of [idleInput, ctxInput, reqInput, tokInput]) {
    inp.addEventListener('input', clearStatus);
  }

  const fallbackDetails = h('details', { class: 'wh-fallback', open: whFallbackOpen },
    h('summary', { class: 'wh-fallback-sum', text: tp('wh.fallback_summary') }),
    h('div', { class: 'wh-grid wh-fallback-grid' },
      h('label', { class: 'wh-field' },
        h('span', { class: 'wh-field-lbl', text: tp('wh.fallback_requests_label') }),
        reqInput,
        h('small', { class: 'wh-hint', text: tp('wh.fallback_hint', { def: b.fallbackRequests.default }) })),
      h('label', { class: 'wh-field' },
        h('span', { class: 'wh-field-lbl', text: tp('wh.fallback_tokens_label') }),
        tokInput,
        h('small', { class: 'wh-hint', text: tp('wh.fallback_hint', { def: k(b.fallbackTokens.default) }) }))));
  fallbackDetails.addEventListener('toggle', () => { whFallbackOpen = fallbackDetails.open; });

  const form = h('form', {
    class: 'wh-form',
    novalidate: true,
    onsubmit: (ev) => {
      ev.preventDefault();
      const check = validateWarmHibernateForm({
        idleMinutes: idleInput.value,
        contextMin: ctxInput.value,
        fallbackRequests: reqInput.value,
        fallbackTokens: tokInput.value,
      });
      if (!check.ok) {
        whError = /** @type {{ ok: false, field: string, error: string }} */ (check).error;
        whSaved = false;
        statusEl.className = 'ra-err wh-status';
        statusEl.setAttribute('role', 'alert');
        statusEl.textContent = /** @type {{ ok: false, field: string, error: string }} */ (check).error;
        statusEl.hidden = false;
        return;
      }
      const diff = warmHibernatePayloadDiff(setting, check.payload);
      if (!diff) {
        whError = null;
        whSaved = true;
        statusEl.className = 'wh-saved wh-status';
        statusEl.setAttribute('role', 'status');
        statusEl.textContent = tp('wh.saved');
        statusEl.hidden = false;
        return;
      }
      putDown(diff, { whForm: true });
    },
  },
  h('div', { class: 'wh-grid' },
    h('label', { class: 'wh-field' },
      h('span', { class: 'wh-field-lbl', text: tp('wh.idle_label') }),
      idleInput,
      h('small', { class: 'wh-hint', text: tp('wh.idle_hint', { min: b.idleMinutes.min, max: b.idleMinutes.max }) })),
    h('label', { class: 'wh-field' },
      h('span', { class: 'wh-field-lbl', text: tp('wh.context_label') }),
      ctxInput,
      h('small', { class: 'wh-hint', text: tp('wh.context_hint', { min: k(b.contextMin.min), max: k(b.contextMin.max) }) }))),
  fallbackDetails,
  h('div', { class: 'wh-actions' },
    h('button', { class: 'btn small wh-save', type: 'submit', text: tp('wh.save') }),
    statusEl));

  return [
    h('div', { class: 'ra-pop-h ra-quota' },
      h('b', { text: tp('wh.title') }),
      toggle(wh.enabled, tp('wh.title'), { warm_hibernate_enabled: !wh.enabled })),
    h('p', { class: 'ra-expl', text: tp('wh.explain') }),
    form,
  ];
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
    ...warmHibernateSection(r),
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

function render(forcePop = false) {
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
  const editingInside = !forcePop && pop.contains(document.activeElement) && document.activeElement.tagName === 'INPUT';
  if (!pop.hidden && !editingInside) fillPop(pop);
  renderEntryMenu();
}

// On phones, the pill leaves the header (odea.css); the setting is in the ⋯ menu, an entry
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
  whError = null;
  whSaved = false;
  fillPop(pop);
  pop.hidden = false;
  btn.setAttribute('aria-expanded', 'true');
}

function arm() {
  const btn = $('#releve-auto-btn'); const pop = $('#releve-auto-pop');
  if (!btn || !pop || btn.__arme) return;
  btn.__arme = true;
  if (PHONE && PHONE.addEventListener) PHONE.addEventListener('change', renderEntryMenu);
  window.addEventListener('odea:lang', () => { if (setting) render(true); });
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
    if (!pop.hidden && !/** @type {Element} */ (ev.target).closest('#releve-auto') && !/** @type {Element} */ (ev.target).closest('#wakeups-paused-ind')) closePop();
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
    setting = /** @type {Reply<'GET /api/v3/ui/settings/auto-handoff'>} */ (await api('GET', PATH, undefined, opts));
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
