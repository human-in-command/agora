/*
 * Odea v2 — the user's interface, wakeups-ui.js: the "New wake-up" panel of the thread
 * sheet (redesigned following the owner's choice: easily create a wake-up with sliders,
 * intuitive things, in 2-3 clicks, add a bit of text and done).
 *
 * Three modes by intent:
 *  1. "In…" (default): smooth notched slider (5 min → 1 week), 4 one-click chips and a
 *     "Repeat / <duration>" pill;
 *  2. "At / On": one-click day chips (Today, Tomorrow, coming days or discreet calendar) +
 *     15 min time slider and −15m / +15m steps;
 *  3. "Recurring": Working days (Mon–Fri), Every day or Mon..Sun grid + 15 min time slider,
 *     without a forced "5 times" end (active while the thread is open, with an unfoldable
 *     "Bound…" option).
 *
 * Logic without DOM: wakeups-pure.js (tests: tests/front). Native ES module.
 */

import { tn, tp } from './i18n-pure.js';
import { api, clear, errorBox, h } from './core.js';
import { t as tr } from './i18n.js';
import { loadPresets } from './composer.js';
import {
  today, creationBodyOptionA, scheduleBodyOptionA, initialStateOptionA, TIMES_MAX,
  chosenDateLabel, presetOptions, stepCount, summaryOptionA, presetText,
} from './wakeups-pure.js';
import { clockIcon } from './wakeups-display.js';
import {
  icIn, icCalendar, icLoop, icPresets,
  buildInTab, buildDateTab, buildRecurringTab,
} from './wakeups-ui-sections.js';

const PREVIEW_WAITING_MS = 220;

/**
 * The panel to create a wake-up of thread `t`: `{ bouton, boutonTete, panneau, montrer }`.
 */
export function formWakeup(t) {
  let state = initialStateOptionA(new Date());
  let expandedBound = false;
  let openOtherDate = false;
  let openPresets = false;
  let presets = [];
  let readPresets = false;

  const status = h('div', { class: 'cmp-stat', role: 'status' });

  // -- Panel header
  const closeX = h('button', { class: 'rev-close', type: 'button', text: '×',
    'aria-label': tp('rev.close_panel_aria'), title: tp('cp.close_esc') });
  const header = h('div', { class: 'rev-top' },
    clockIcon(),
    h('span', { class: 'rev-top-t', text: tp('rev.new') }),
    h('span', { class: 'sub', text: 'Paris' }),
    closeX);

  // -- 3 tabs by intent
  const TABS = /** @type {Array<[string, string, () => SVGSVGElement]>} */ ([
    ['dans', 'rev.tab_in', icIn],
    ['date', 'rev.tab_at', icCalendar],
    ['recurrent', 'rev.tab_recurring', icLoop],
  ]);
  const tabsBtn = TABS.map(([id, label, icFn]) => h('button', {
    class: 'rev-tab', type: 'button', dataset: { onglet: id },
    'aria-pressed': String(id === 'dans'),
    onclick: () => {
      state.onglet = id;
      syncUI();
      preview();
    },
  }, icFn(), h('span', { text: tp(label) })));
  const tabsBar = h('div', { class: 'rev-tabs', role: 'group', 'aria-label': tp('rev.mode_aria') }, tabsBtn);

  const onTabChange = () => {
    syncUI();
    preview();
  };

  // ==================== TABS 1–3 ====================
  const inTab = buildInTab({
    getState: () => state,
    onChange: onTabChange,
    onPickTomorrow9: () => { openOtherDate = false; onTabChange(); },
  });
  const dateTab = buildDateTab({
    getState: () => state,
    onChange: onTabChange,
    isOpenOtherDate: () => openOtherDate,
    setOpenOtherDate: (v) => { openOtherDate = v; },
  });
  const recTab = buildRecurringTab({
    getState: () => state,
    onChange: onTabChange,
  });
  const inBlock = inTab.block;
  const dateBlock = dateTab.block;
  const otherDateInput = dateTab.otherDateInput;
  const recurringBlock = recTab.block;
  const weekButtons = recTab.weekButtons;

  // ==================== OPTIONAL BOUND (RECURRING) ====================
  const summaryBound = h('span', { class: 'rev-bound-txt' });
  const clampBtn = h('button', {
    class: 'rev-link-btn', type: 'button', text: tp('rev.bound'),
    onclick: () => {
      expandedBound = !expandedBound;
      if (expandedBound && state.borneMode === 'ouverte') state.borneMode = 'fois';
      syncUI();
      preview();
    },
  });
  const modesBound = [
    ['ouverte', 'rev.bound_none'],
    ['fois', 'rev.bound_after'],
    ['date', 'rev.bound_until'],
  ].map(([id, lbl]) => h('button', {
    class: 'chip rev-chip', type: 'button', text: tp(lbl), dataset: { bm: id },
    onclick: () => {
      state.borneMode = id;
      if (id === 'ouverte') expandedBound = false;
      syncUI();
      preview();
    },
  }));
  const timesInput = h('input', {
    type: 'number', inputmode: 'numeric', min: '1', max: String(TIMES_MAX), step: '1',
    class: 'rev-nb-times', value: String(state.fois), 'aria-label': tp('rev.n_occurrences_aria'),
  });
  const timesBoundRow = h('div', { class: 'rev-stepper' },
    h('button', { class: 'chip rev-pas', type: 'button', text: '−', 'aria-label': tp('rev.one_less'),
      onclick: () => { state.fois = stepCount(timesInput.value, -1); syncUI(); preview(); } }),
    timesInput,
    h('button', { class: 'chip rev-pas', type: 'button', text: '+', 'aria-label': tp('rev.one_more'),
      onclick: () => { state.fois = stepCount(timesInput.value, 1); syncUI(); preview(); } }),
    h('span', { class: 'cmp-hint', text: tp('rev.times_word') }));
  const dateBoundInput = h('input', {
    type: 'date', class: 'rev-date-native', value: state.finDate, 'aria-label': tp('rev.until_date_aria'),
  });
  const boundDetail = h('div', { class: 'rev-bound-detail', hidden: true },
    h('div', { class: 'rev-chips' }, modesBound),
    timesBoundRow,
    dateBoundInput);
  const boundBlock = h('div', { class: 'rev-bound', hidden: true },
    h('div', { class: 'rev-bound-head' }, summaryBound, clampBtn),
    boundDetail);

  timesInput.addEventListener('input', () => { state.fois = timesInput.value; preview(); });
  dateBoundInput.addEventListener('change', () => { state.finDate = dateBoundInput.value; syncUI(); preview(); });

  // ==================== TEXT AREA + PRESETS ====================
  const btnPresets = h('button', {
    class: 'rev-preset-pill', type: 'button', 'aria-expanded': 'false',
    title: tp('rev.preset_tip'),
  }, icPresets(), h('span', { text: 'Presets ▾' }));
  const presetsList = h('div', { class: 'rev-presets-list', hidden: true });
  const free = h('textarea', {
    class: 'rev-textarea', rows: '2',
    placeholder: tp('rev.text_ph'),
    'aria-label': tp('rev.text_aria'),
  });
  const textBlock = h('div', { class: 'rev-txt-wrap' },
    h('div', { class: 'rev-txt-top' },
      h('label', { text: tp('rev.text_label') }),
      btnPresets),
    presetsList,
    free);

  const drawPresets = () => {
    clear(presetsList);
    const opts = presetOptions(presets);
    if (!opts.length) {
      presetsList.appendChild(h('div', { class: 'faint rev-presets-empty',
        text: tp('rev.no_preset') }));
      return;
    }
    for (const o of opts) {
      presetsList.appendChild(h('button', {
        class: 'chip rev-chip cyan', type: 'button', text: o.label,
        onclick: () => {
          free.value = presetText(presets, o.value);
          openPresets = false;
          presetsList.hidden = true;
          btnPresets.setAttribute('aria-expanded', 'false');
          free.focus();
        },
      }));
    }
  };
  btnPresets.addEventListener('click', () => {
    openPresets = !openPresets;
    presetsList.hidden = !openPresets;
    btnPresets.setAttribute('aria-expanded', String(openPresets));
    if (openPresets && !readPresets) {
      readPresets = true;
      clear(presetsList).appendChild(h('span', { class: 'faint rev-presets-empty', text: tp('common.loading') }));
      loadPresets().then((items) => {
        presets = items;
        drawPresets();
      }, (e) => {
        readPresets = false;
        openPresets = false;
        presetsList.hidden = true;
        clear(status).appendChild(errorBox(e));
      });
    } else if (openPresets) {
      drawPresets();
    }
  });

  // ==================== LIVE PREVIEW & VALIDATION ====================
  const summary = h('div', { class: 'rev-live', 'aria-live': 'polite' });
  const cancel = h('button', { class: 'btn small', type: 'button', text: tp('common.cancel') });
  const putDown = h('button', { class: 'btn small primary rev-submit', type: 'button', text: tp('rev.schedule') });

  let timer = null;
  let rank = 0;
  const preview = () => {
    clearTimeout(timer);
    const me = ++rank;
    const r = scheduleBodyOptionA(state, new Date());
    if (r.erreur) {
      summary.className = 'rev-live attente';
      summary.textContent = r.erreur;
      return;
    }
    summary.className = 'rev-live attente';
    summary.textContent = '…';
    timer = setTimeout(async () => {
      try {
        const rep = await api('POST', `/api/v3/ui/threads/${t.id}/wakeups/preview`, r.corps);
        if (me !== rank) return;
        summary.className = 'rev-live';
        summary.replaceChildren(
          h('b', { class: 'rev-pret', text: tp('rev.ready') }),
          document.createTextNode(` · ${summaryOptionA(rep, state)}`),
        );
      } catch (e) {
        if (me !== rank) return;
        summary.className = 'rev-live attente';
        summary.textContent = (e && e.body && e.body.why) || (e && e.message) || 'Programmation illisible.';
      }
    }, PREVIEW_WAITING_MS);
  };

  // ==================== DOM SYNCHRONIZATION ====================
  const syncUI = () => {
    const now = new Date();
    const todayKey = today(now);
    for (const d of [otherDateInput, dateBoundInput]) d.min = todayKey;

    tabsBtn.forEach((b) => {
      const on = b.dataset.onglet === state.onglet;
      b.classList.toggle('on', on);
      b.setAttribute('aria-pressed', String(on));
    });
    inBlock.hidden = state.onglet !== 'dans';
    dateBlock.hidden = state.onglet !== 'date';
    recurringBlock.hidden = state.onglet !== 'recurrent';

    inTab.sync(now, state);
    dateTab.sync(now, state);
    recTab.sync(state);

    // Bound (visible on every recurring wake-up)
    const isRecurring = state.onglet === 'recurrent' || (state.onglet === 'dans' && state.repeterDans);
    boundBlock.hidden = !isRecurring;
    if (isRecurring) {
      if (state.borneMode === 'ouverte' && !expandedBound) {
        summaryBound.textContent = tp('rev.active_while_open');
        clampBtn.textContent = tp('rev.bound');
        boundDetail.hidden = true;
      } else {
        summaryBound.textContent = state.borneMode === 'fois'
          ? tp('rev.bounded_to', { n: state.fois, occurrences: tn('rev.n_occurrences', Number(state.fois)) })
          : state.borneMode === 'date' ? tp('rev.until_x', { quand: chosenDateLabel(state.finDate, now) })
            : tp('rev.active_while_open');
        clampBtn.textContent = boundDetail.hidden && !expandedBound ? tp('rev.edit') : tp('rev.collapse');
        boundDetail.hidden = !expandedBound;
        modesBound.forEach((b) => b.setAttribute('aria-pressed', String(b.dataset.bm === state.borneMode)));
        timesInput.value = String(state.fois);
        dateBoundInput.value = state.finDate;
        timesBoundRow.hidden = state.borneMode !== 'fois';
        dateBoundInput.hidden = state.borneMode !== 'date';
      }
    }
  };

  const panel = h('div', { class: 'close-panel card confirm wakeup-panel', hidden: true },
    header,
    tabsBar,
    inBlock,
    dateBlock,
    recurringBlock,
    boundBlock,
    textBlock,
    h('div', { class: 'rev-act' }, summary, h('div', { class: 'rev-act-btns' }, cancel, putDown)),
    status);

  const putBack = () => {
    state = initialStateOptionA(new Date());
    expandedBound = false;
    openOtherDate = false;
    openPresets = false;
    presetsList.hidden = true;
    btnPresets.setAttribute('aria-expanded', 'false');
    syncUI();
    // once closed, each input finds its own reference again so that `busy(viewEl)` lets the
    // thread heartbeat resume.
    for (const d of panel.querySelectorAll('input')) d.defaultValue = d.value;
  };

  const button = h('button', {
    class: 'chip poser wakeup-new', type: 'button',
    'aria-label': tp('rev.schedule_aria'),
    title: tp('rev.schedule_tip'),
  }, h('span', { text: tr('threads.schedule') }), h('span', { class: 'wakeup-new-suite', text: '' }));

  const headButton = h('button', {
    class: 'chip poser wakeup-head-btn', type: 'button',
    'aria-label': tr('threads.schedule'),
    title: tr('threads.schedule'),
    text: tr('threads.schedule'),
  });

  const show = (on) => {
    panel.hidden = !on;
    button.hidden = on;
    button.setAttribute('aria-expanded', String(on));
    headButton.setAttribute('aria-expanded', String(on));
    if (on) {
      putBack();
      preview();
      free.focus();
    } else {
      clear(status);
      putBack();
    }
  };

  button.addEventListener('click', () => show(panel.hidden));
  closeX.addEventListener('click', () => show(false));
  cancel.addEventListener('click', () => show(false));

  panel.addEventListener('keydown', (ev) => {
    if (ev.key === 'Escape') {
      ev.stopPropagation();
      if (openPresets) {
        openPresets = false;
        presetsList.hidden = true;
        btnPresets.setAttribute('aria-expanded', 'false');
        return;
      }
      show(false);
      return;
    }
    if (ev.key === 'Enter' && ev.target.tagName === 'INPUT') {
      ev.preventDefault();
      putDown.click();
    }
    if (ev.key === 'Enter' && (ev.ctrlKey || ev.metaKey) && ev.target === free) {
      ev.preventDefault();
      putDown.click();
    }
  });

  putDown.addEventListener('click', async () => {
    const r = creationBodyOptionA(free.value, state, new Date());
    if (r.erreur) {
      clear(status).appendChild(h('div', { class: 'error-line', role: 'alert', text: r.erreur }));
      if (r.champ === 'texte') free.focus();
      else if (r.champ === 'fois') timesInput.focus();
      else if (r.champ === 'jusqu_a') dateBoundInput.focus();
      else if (r.champ === 'jours') weekButtons[0].focus();
      return;
    }
    putDown.disabled = true;
    clear(status);
    try {
      await api('POST', `/api/v3/ui/threads/${t.id}/wakeups`, r.corps);
      free.value = '';
      show(false);
    } catch (e) {
      if (e.status !== 401) clear(status).appendChild(errorBox(e));
    }
    putDown.disabled = false;
  });

  putBack();
  return { bouton: button, boutonTete: headButton, panneau: panel, montrer: show };
}
