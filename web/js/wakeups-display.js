/*
 * Agora v2 — the user's interface, wakeups-display.js:
 * wake-ups visible right away: the banner under the thread header, the clock and next run in
 * the thread list, the "wake-up …" pill on the card of a "For You" thread. The full list and
 * removal stay in the Wake-ups card of the thread (wakeups-ui.js, thread.js): the banner's
 * "detail" leads there. The logic (the nearest, "+ N others", Paris dates) lives in
 * wakeups-display-pure.js.
 *
 * The line clock reuses the same strokes as that of the Wake-ups card (thread.js,
 * `TRAITS.reveil`): same icon family, stroke: currentColor, no emoji. Native ES module, no
 * build tool; entry point and loading rules: app.js.
 */

import { tn, tp } from './i18n-pure.js';
import { h } from './core.js';
import { dateTime, dateOrTime, shareBanner, wakeupTip } from './wakeups-display-pure.js';

// The two strokes of the clock of the Wake-ups card (thread.js): the dial, the hands and the
// bells.
export const CLOCK_STROKES = ['M12 6a7 7 0 1 1 0 14 7 7 0 0 1 0-14Z',
  'M12 9.5V13l2.5 2M5 4 2.5 6.5M19 4l2.5 2.5'];

/** The line clock, 24 × 24 reduced on screen by CSS. The Network scene draws the same strokes on its wake-up sprite. */
export function clockIcon() {
  const NS = 'http://www.w3.org/2000/svg';
  const svg = document.createElementNS(NS, 'svg');
  for (const [k, v] of [['viewBox', '0 0 24 24'], ['width', '14'], ['height', '14'],
    ['aria-hidden', 'true'], ['class', 'ic ic-clock']]) svg.setAttribute(k, v);
  for (const d of CLOCK_STROKES) {
    const p = document.createElementNS(NS, 'path');
    for (const [k, v] of [['d', d], ['fill', 'none'], ['stroke', 'currentColor'],
      ['stroke-width', '1.7'], ['stroke-linecap', 'round'], ['stroke-linejoin', 'round']]) p.setAttribute(k, v);
    svg.appendChild(p);
  }
  return svg;
}

/**
 * The thread banner, under the header, while at least one wake-up is active; null otherwise.
 * It shows the nearest (truncated text, "next" as Paris date and time) and "+ N others" when
 * there are some (the others in a tooltip); "detail" opens the full list (`onDetail`).
 */
export function wakeupsBanner(wakeups, onDetail, now) {
  const p = shareBanner(wakeups);
  if (!p) return null;
  const whenAt = dateTime(p.proche.next_at, now);
  const others = (wakeups || []).filter((r) => r && r.next_at && r !== p.proche);
  const othersTitle = others.length
    ? others.map((r) => `${r.body || tp('rev.wakeup_word')} — ${dateTime(r.next_at, now) || '?'}`)
      .join('\n')
    : null;
  const b = h('div', { class: 'wakeup-banner', role: 'note',
    title: tp('rev.banner_tip') },
  clockIcon(),
  h('span', { class: 'wakeup-b-body' },
    h('span', { class: 'wakeup-b-tag', text: tp('rev.active') }),
    h('span', { class: 'wakeup-b-text', text: p.proche.body || '' }),
    p.autres ? h('span', { class: 'wakeup-b-more', title: othersTitle,
      text: tp('rev.plus_others', { n: p.autres, autres: tn('rev.n_others', p.autres) }) }) : null,
    whenAt ? h('span', { class: 'wakeup-b-when', text: tp('rev.next_x', { quand: whenAt }) }) : null),
  h('button', { class: 'link wakeup-b-detail', type: 'button',
    title: tp('rev.see_all_tip'),
    onclick: onDetail }, tp('rev.details')));
  return b;
}

/**
 * On phones, the thread's wake-up as a pill in the header line: the clock and the next
 * deadline ("21:30" the same day, "15/11" otherwise); touching it opens the wake-up detail
 * (`onDetail`). null without an active wake-up. CSS only shows it on phones: above, the
 * banner stays.
 */
export function threadPill(wakeups, onDetail, now) {
  const p = shareBanner(wakeups);
  if (!p) return null;
  const whenAt = dateOrTime(p.proche.next_at, now);
  const full = dateTime(p.proche.next_at, now);
  const title = tp('rev.wakeups_next', { suite: p.autres ? `s (${p.autres + 1})` : '', quand: full || '?' });
  return h('button', { class: 'th-wakeup', type: 'button', title: title, 'aria-label': title, onclick: onDetail },
    h('span', { class: 'th-wakeup-p' }, clockIcon(), whenAt ? h('span', { text: whenAt }) : null));
}

/**
 * The thread list: the clock and next run, "09/11", the time alone the same day; null
 * without an active wake-up (`pr`: the server's read field `{a, texte}`). The wake-up text
 * in a tooltip.
 */
export function listClock(pr, now) {
  const at = pr && (pr.at || pr.a);
  if (!at) return null;
  const d = dateOrTime(at, now);
  if (!d) return null;
  const body = pr.body || pr.texte;
  return h('span', { class: 't-wakeup',
    title: tp('rev.wakeups_next', { suite: body ? ` : ${body}` : '', quand: d }) },
  clockIcon(), d);
}

/**
 * The icon alone (without a date) of a thread with an active wake-up in Network; the tooltip
 * says the time. null without an active wake-up.
 */
export function networkWakeupPictogram(pr, now) {
  const title = wakeupTip(pr, now);
  if (!title) return null;
  return h('span', { class: 'ov-wakeup', title: title, role: 'img', 'aria-label': title },
    clockIcon());
}

/**
 * "For You": the "wake-up 09/11 09:00" pill of a thread card; null without an active
 * wake-up.
 */
export function forYouPill(pr, now) {
  if (!pr || !pr.at) return null;
  const d = dateTime(pr.at, now);
  if (!d) return null;
  return h('span', { class: 'pt-frev',
    title: tp('rev.wakeups_next', { suite: pr.body ? ` : ${pr.body}` : '', quand: d }) },
  clockIcon(), tp('rev.wakeup_lower', { quand: d }));
}
