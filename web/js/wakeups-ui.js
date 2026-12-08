/*
 * Agora v2 — the user's interface, wakeups-ui.js: the "New wake-up" panel of the thread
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

import { tp } from './i18n-pure.js';
import { api, clear, errorBox, h } from './core.js';
import { t as tr } from './i18n.js';
import { loadPresets } from './composer.js';
import {
  today, creationBodyOptionA, scheduleBodyOptionA, notchOfDurationCode, notchOfTime,
  DURATION_NOTCHES, shiftTime, dueIn, initialStateOptionA, TIMES_MAX, timeOfNotch,
  DAYS, shortDays, upcomingDays, notchLabel, chosenDateLabel, presetOptions, parisOf,
  stepCount, cursorPercent, summaryOptionA, presetText,
} from './wakeups-pure.js';
import { clockIcon } from './wakeups-display.js';

const PREVIEW_WAITING_MS = 220;
const NS = 'http://www.w3.org/2000/svg';

function iconSvg(paths, size = 14) {
  const s = document.createElementNS(NS, 'svg');
  s.setAttribute('viewBox', '0 0 16 16');
  s.setAttribute('width', String(size));
  s.setAttribute('height', String(size));
  s.setAttribute('fill', 'none');
  s.setAttribute('stroke', 'currentColor');
  s.setAttribute('stroke-width', '1.7');
  s.setAttribute('stroke-linecap', 'round');
  s.setAttribute('stroke-linejoin', 'round');
  s.setAttribute('aria-hidden', 'true');
  s.classList.add('rev-ic');
  for (const [tag, attrs] of paths) {
    const el = document.createElementNS(NS, tag);
    for (const [k, v] of Object.entries(attrs)) el.setAttribute(k, v);
    s.appendChild(el);
  }
  return s;
}

const icIn = () => iconSvg([['circle', { cx: '8', cy: '8.5', r: '5.5' }], ['path', { d: 'M8 5.5v3.2l2.2 1.3M6 1.8h4' }]]);
const icCalendar = () => iconSvg([['rect', { x: '2.2', y: '3.2', width: '11.6', height: '10.6', rx: '2' }],
  ['path', { d: 'M5.2 1.8v2.6M10.8 1.8v2.6M2.2 6.6h11.6' }]]);
const icLoop = () => iconSvg([['path', { d: 'M13 5.5H4.5a2.5 2.5 0 0 0 0 5H6M11 3.5l2 2-2 2' }],
  ['path', { d: 'M3 10.5h8.5a2.5 2.5 0 0 0 0-5H10M5 12.5l-2-2 2-2' }]]);
const icPresets = () => iconSvg([['rect', { x: '3', y: '2.2', width: '10', height: '11.6', rx: '1.8' }],
  ['path', { d: 'M5.5 5.8h5M5.5 8.5h5M5.5 11.2h3' }]], 12);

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
  const TABS = [
    ['dans', 'rev.tab_in', icIn],
    ['date', 'rev.tab_at', icCalendar],
    ['recurrent', 'rev.tab_recurring', icLoop],
  ];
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

  // -- Styled slider (follows `--p` for progressive filling)
  const updateFilling = (inp) => {
    inp.style.setProperty('--p', `${cursorPercent(inp.value, inp.min, inp.max)}%`);
  };

  // ==================== TAB 1: IN… ====================
  const inValTxt = h('span', { class: 'rev-big-accent' });
  const inLarge = h('div', { class: 'rev-big-val' }, h('span', { text: tp('rev.in_label') }), inValTxt);
  const inMeta = h('div', { class: 'rev-big-meta' });
  const durationSlider = h('input', {
    type: 'range', class: 'rev-filed', min: '0', max: String(DURATION_NOTCHES.length - 1), step: '1',
    value: String(state.cranDuree), 'aria-label': tp('rev.in_aria'),
  });
  const durationMilestones = DURATION_NOTCHES
    .map((c, idx) => (c.jalon ? { idx, el: h('button', {
      type: 'button', class: 'rev-tick', text: c.jalon,
      onclick: () => { state.cranDuree = idx; syncUI(); preview(); },
    }) } : null))
    .filter(Boolean);
  const durationMilestonesBar = h('div', { class: 'rev-ticks' }, durationMilestones.map((j) => j.el));

  const inChips = [
    { code: '15m', libelle: '15 min' },
    { code: '45m', libelle: '45 min' },
    { code: '2h', libelle: '2 h' },
  ].map((p) => ({
    code: p.code,
    el: h('button', {
      class: 'chip rev-chip', type: 'button', text: p.libelle,
      onclick: () => {
        state.cranDuree = notchOfDurationCode(p.code);
        syncUI();
        preview();
      },
    }),
  }));
  const tomorrow9hChip = h('button', {
    class: 'chip rev-chip cyan', type: 'button', text: tp('rev.tomorrow_9'),
    onclick: () => {
      const p = parisOf(new Date());
      state.onglet = 'date';
      state.dateJour = upcomingDays(new Date())[1].date;
      state.heureDate = '09:00';
      openOtherDate = false;
      void p;
      syncUI();
      preview();
    },
  });
  const repeatInLbl = h('span', { class: 'rev-rep-lbl' });
  const repeatInBtn = h('button', {
    class: 'rev-switch-pill', type: 'button',
    onclick: () => {
      state.repeterDans = !state.repeterDans;
      syncUI();
      preview();
    },
  });
  const inBlock = h('div', { class: 'rev-box' },
    h('div', { class: 'rev-readout' }, inLarge, inMeta),
    h('div', { class: 'rev-track-wrap' }, durationSlider, durationMilestonesBar),
    h('div', { class: 'rev-chips' }, ...inChips.map((p) => p.el), tomorrow9hChip),
    h('div', { class: 'rev-rep-row' }, repeatInLbl, repeatInBtn));

  durationSlider.addEventListener('input', () => {
    state.cranDuree = Number(durationSlider.value);
    syncUI();
    preview();
  });

  // ==================== TAB 2: AT / ON ====================
  const txtDayDate = h('span');
  const txtTimeDate = h('span', { class: 'rev-big-accent' });
  const largeDate = h('div', { class: 'rev-big-val' }, txtDayDate, h('span', { text: ' · ' }), txtTimeDate);
  const dateMeta = h('div', { class: 'rev-big-meta' });
  const nextDaysRow = h('div', { class: 'rev-chips', role: 'group', 'aria-label': tp('rev.day_aria') });
  const otherDateInput = h('input', { type: 'date', class: 'rev-date-native', 'aria-label': tp('rev.other_date_aria'), hidden: true });

  const dateTimeSlider = h('input', {
    type: 'range', class: 'rev-filed', min: '0', max: '95', step: '1',
    value: String(notchOfTime(state.heureDate)), 'aria-label': tp('rev.time_aria'),
  });
  const TIME_MILESTONES = [['00:00', '00h'], ['06:00', '06h'], ['09:00', '09h'], ['12:00', '12h'], ['15:00', '15h'], ['18:00', '18h'], ['22:00', '22h']];
  const buildTicksTime = (setterTarget) => h('div', { class: 'rev-ticks' },
    TIME_MILESTONES.map(([hhmm, lbl]) => h('button', {
      type: 'button', class: 'rev-tick', text: lbl,
      onclick: () => { setterTarget(hhmm); syncUI(); preview(); },
    })));
  const stepTime = (delta, getter, setter) => h('button', {
    type: 'button', class: 'chip rev-nudge', text: delta > 0 ? `+${delta}m` : `−${Math.abs(delta)}m`,
    'aria-label': delta > 0 ? tp('rev.plus_minutes', { n: delta }) : tp('rev.minus_minutes', { n: Math.abs(delta) }),
    onclick: () => { setter(shiftTime(getter(), delta)); syncUI(); preview(); },
  });

  const dateBlock = h('div', { class: 'rev-box', hidden: true },
    h('div', { class: 'rev-readout' }, largeDate, dateMeta),
    nextDaysRow,
    otherDateInput,
    h('div', { class: 'rev-track-wrap' },
      dateTimeSlider,
      buildTicksTime((v) => { state.heureDate = v; })),
    h('div', { class: 'rev-nudge-row' },
      h('span', { class: 'cmp-hint', text: tp('rev.adjust_time') }),
      stepTime(-15, () => state.heureDate, (v) => { state.heureDate = v; }),
      stepTime(15, () => state.heureDate, (v) => { state.heureDate = v; }),
      stepTime(5, () => state.heureDate, (v) => { state.heureDate = v; })));

  dateTimeSlider.addEventListener('input', () => {
    state.heureDate = timeOfNotch(dateTimeSlider.value);
    syncUI();
    preview();
  });
  otherDateInput.addEventListener('change', () => {
    if (otherDateInput.value) {
      state.dateJour = otherDateInput.value;
      syncUI();
      preview();
    }
  });

  const drawDaysNext = () => {
    clear(nextDaysRow);
    const list = upcomingDays(new Date());
    const inList = list.some((j) => j.date === state.dateJour);
    for (const j of list) {
      const isActive = j.date === state.dateJour && !openOtherDate;
      nextDaysRow.appendChild(h('button', {
        class: 'chip rev-chip', type: 'button', text: j.libelle,
        'aria-pressed': String(isActive),
        onclick: () => {
          const todayKey = today(new Date());
          state.dateJour = j.date;
          if (j.date === todayKey && state.heureDate === '09:00') state.heureDate = state.prochaineRonde;
          openOtherDate = false;
          syncUI();
          preview();
        },
      }));
    }
    const otherBtn = h('button', {
      class: 'chip rev-chip', type: 'button',
      'aria-pressed': String(!inList || openOtherDate),
      title: tp('rev.pick_date_tip'),
      onclick: () => {
        openOtherDate = !openOtherDate;
        syncUI();
        if (openOtherDate) otherDateInput.focus();
      },
    }, icCalendar(), h('span', { text: !inList ? chosenDateLabel(state.dateJour, new Date()) : tp('rev.other') }));
    nextDaysRow.appendChild(otherBtn);
  };

  // ==================== TAB 3: RECURRING ====================
  const opensBtn = h('button', {
    class: 'chip rev-chip', type: 'button', text: tp('rev.weekdays_btn'),
    onclick: () => { state.joursRecurrent = ['lun', 'mar', 'mer', 'jeu', 'ven']; syncUI(); preview(); },
  });
  const daysAllBtn = h('button', {
    class: 'chip rev-chip', type: 'button', text: tp('rev.every_day'),
    onclick: () => { state.joursRecurrent = DAYS.map((j) => j.id); syncUI(); preview(); },
  });
  const weekButtons = DAYS.map((j, i) => h('button', {
    class: 'chip rev-day', type: 'button', text: shortDays()[i],
    title: tp(j.cle), 'aria-label': tp(j.cle), 'aria-pressed': 'false',
    onclick: () => {
      const s = new Set(state.joursRecurrent);
      if (s.has(j.id)) s.delete(j.id); else s.add(j.id);
      state.joursRecurrent = DAYS.filter((x) => s.has(x.id)).map((x) => x.id);
      syncUI();
      preview();
    },
  }));
  const valTimeRec = h('span', { class: 'rev-rec-time' });
  const recTimeSlider = h('input', {
    type: 'range', class: 'rev-filed', min: '0', max: '95', step: '1',
    value: String(notchOfTime(state.heureRecurrent)), 'aria-label': tp('rev.recur_time_aria'),
  });
  const recurringBlock = h('div', { class: 'rev-box', hidden: true },
    h('div', { class: 'rev-chips' }, opensBtn, daysAllBtn),
    h('div', { class: 'rev-days-grid', role: 'group', 'aria-label': tp('rev.weekdays_aria') }, weekButtons),
    h('div', { class: 'rev-rec-time-row' },
      valTimeRec,
      recTimeSlider,
      stepTime(-15, () => state.heureRecurrent, (v) => { state.heureRecurrent = v; }),
      stepTime(15, () => state.heureRecurrent, (v) => { state.heureRecurrent = v; })),
    buildTicksTime((v) => { state.heureRecurrent = v; }));

  recTimeSlider.addEventListener('input', () => {
    state.heureRecurrent = timeOfNotch(recTimeSlider.value);
    syncUI();
    preview();
  });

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

    // Tab 1: In
    const notch = DURATION_NOTCHES[state.cranDuree] || DURATION_NOTCHES[4];
    durationSlider.value = String(state.cranDuree);
    updateFilling(durationSlider);
    inValTxt.textContent = notchLabel(notch);
    inMeta.textContent = dueIn(now, notch.minutes);
    durationMilestones.forEach((j) => j.el.classList.toggle('on', j.idx === state.cranDuree));
    inChips.forEach((p) => {
      const on = notch.code === p.code;
      p.el.setAttribute('aria-pressed', String(on));
    });
    repeatInLbl.textContent = state.repeterDans ? tp('rev.repeat_on') : tp('rev.rings_once');
    repeatInBtn.classList.toggle('on', state.repeterDans);
    repeatInBtn.setAttribute('aria-pressed', String(state.repeterDans));
    clear(repeatInBtn).append(icLoop(), h('span', {
      text: state.repeterDans ? tp('rev.every_x', { x: notchLabel(notch) }) : tp('rev.repeat_over_x', { x: notchLabel(notch) }),
    }));

    // Tab 2: At / On
    drawDaysNext();
    otherDateInput.value = state.dateJour;
    otherDateInput.hidden = !openOtherDate;
    dateTimeSlider.value = String(notchOfTime(state.heureDate));
    updateFilling(dateTimeSlider);
    txtDayDate.textContent = chosenDateLabel(state.dateJour, now);
    txtTimeDate.textContent = state.heureDate;
    const pNow = parisOf(now);
    dateMeta.textContent = (state.dateJour <= pNow.date && state.heureDate <= pNow.heure)
      ? tp('rev.due_tomorrow', { heure: state.heureDate }) : '';

    // Tab 3: Recurring
    const jCsv = state.joursRecurrent.join(',');
    opensBtn.setAttribute('aria-pressed', String(jCsv === 'lun,mar,mer,jeu,ven'));
    daysAllBtn.setAttribute('aria-pressed', String(jCsv === 'lun,mar,mer,jeu,ven,sam,dim'));
    const setJ = new Set(state.joursRecurrent);
    weekButtons.forEach((b, i) => b.setAttribute('aria-pressed', String(setJ.has(DAYS[i].id))));
    valTimeRec.textContent = state.heureRecurrent;
    recTimeSlider.value = String(notchOfTime(state.heureRecurrent));
    updateFilling(recTimeSlider);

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
