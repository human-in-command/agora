/*
 * Agora v2 — the user's interface, wakeups-display-pure.js:
 * what wake-ups show right away, apart from the Wake-ups card of the thread that already
 * lists them (wakeups-pure.js): the active wake-up with the nearest deadline (the thread
 * banner, the clock of the thread list, the "For You" pill), how many others follow ("+ N
 * others"), and the next run in Paris time: the time alone the same day for the list, date
 * and time elsewhere.
 *
 * Pure logic (neither DOM nor network; imports only wakeups-pure.js, also pure, and the
 * translation): unit tests in tests/front/reveils-affiche-648.test.mjs.
 * Active wake-ups always carry `prochain_a` (the server requires it); missing or unreadable,
 * the wake-up never wins the "nearest" and the date stays silent.
 */

import { parisOf } from './wakeups-pure.js';
import { tp } from './i18n-pure.js';

/**
 * The instant of a server date (ISO UTC), in ms; Infinity if missing or unreadable.
 */
const momentOf = (iso) => {
  const n = Date.parse(iso);
  return Number.isNaN(n) ? Infinity : n;
};

/**
 * The active wake-up with the next deadline (earliest `prochain_a`), whatever the list
 * order. null: no readable active one: no banner, no clock. Finished, removed and stopped
 * ones (`prochain_a` missing) do not count.
 */
export function theNearest(wakeups) {
  let closest = null;
  let tot = Infinity;
  for (const r of wakeups || []) {
    if (!r || !r.next_at) continue;
    const t = momentOf(r.next_at);
    if (t < tot) { closest = r; tot = t; }
  }
  return closest;
}

/**
 * What the banner of a thread shows: the nearest wake-up and how many actives follow ("+ N
 * others"). null: no active wake-up, no banner.
 */
export function shareBanner(wakeups) {
  const activeOnes = (wakeups || []).filter((r) => r && r.next_at);
  const closest = theNearest(activeOnes);
  return closest ? { proche: closest, autres: activeOnes.length - 1 } : null;
}

/**
 * The next run in Paris time, "DD/MM" or "DD/MM/YYYY" beyond the year; the time alone
 * ("23:05") the same day: the thread list. '': date missing or unreadable.
 */
export function dateOrTime(nextTime, now) {
  const t = momentOf(nextTime);
  if (t === Infinity) return '';
  const d = parisOf(new Date(t));
  const todayKey = parisOf(now || new Date()).date;
  if (d.date === todayKey) return d.heure;
  const jm = `${d.date.slice(8, 10)}/${d.date.slice(5, 7)}`;
  return d.date.slice(0, 4) === todayKey.slice(0, 4) ? jm : `${jm}/${d.date.slice(0, 4)}`;
}

/**
 * The next run with Paris date and time, "DD/MM HH:MM", even the same day: the thread banner
 * ("next 09/11 09:00") and the "For You" pill. '': date missing or unreadable.
 */
export function dateTime(nextTime, now) {
  const t = momentOf(nextTime);
  if (t === Infinity) return '';
  const d = parisOf(new Date(t));
  const todayKey = parisOf(now || new Date()).date;
  const jm = `${d.date.slice(8, 10)}/${d.date.slice(5, 7)}`;
  const day = d.date.slice(0, 4) === todayKey.slice(0, 4) ? jm : `${jm}/${d.date.slice(0, 4)}`;
  return `${day} ${d.heure}`;
}

/**
 * The active wake-ups sorted from nearest to farthest deadline (at equal deadline, by
 * increasing number).
 */
export function sortActiveWakeups(wakeups) {
  return (wakeups || []).slice().sort((a, b) => {
    const ta = momentOf(a && a.next_at);
    const tb = momentOf(b && b.next_at);
    if (ta !== tb) return ta - tb;
    return (Number(a && a.number) || 0) - (Number(b && b.number) || 0);
  });
}

/**
 * A wake-up text on one short line: whitespace collapsed, cut at a word boundary under `max`
 * characters with an ellipsis. '' without text.
 */
export function shortBody(body, max = 60) {
  const s = String(body || '').replace(/\s+/g, ' ').trim();
  if (s.length <= max) return s;
  const cut = s.slice(0, max - 1);
  const sp = cut.lastIndexOf(' ');
  return (sp >= max * 0.6 ? cut.slice(0, sp) : cut).replace(/[\s.,;:!?—-]+$/, '') + '…';
}

/**
 * The short tooltip of the wake-up icon in Network: when, what it writes, how often —
 * "Réveil à 09:59 — Run +30m telemetry check… (une fois)". The date the same way as
 * `wakeupTitle` ("le 10/11 à 14:00" another day); the frequency only when the server says
 * it (`recurring` true or false). '' without a readable active wake-up. Paris time.
 */
export function wakeupTip(pr, now, max = 48) {
  const at = pr && (pr.at || pr.a);
  if (!at) return '';
  const d = dateOrTime(at, now);
  if (!d) return '';
  const whenAt = d.includes(':') ? tp('rev.at_x', { quand: d })
    : tp('rev.on_x_at', { quand: d, heure: dateTime(at, now).slice(-5) });
  const body = shortBody(pr.body || pr.texte, max);
  const freq = pr.recurring === true ? tp('rev.tip_recurring')
    : pr.recurring === false ? tp('rev.tip_once') : '';
  return tp('rev.tip_when', { quand: whenAt }) + (body ? ` — ${body}` : '') + freq;
}
