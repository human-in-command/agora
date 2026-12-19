// @ts-check
/*
 * Odea v2 — the user's interface, wakeups-pure.js:
 * the scheduled wake-ups of a thread (the user wanted to see wake-ups, including those that
 * woke nobody). The "Wake-ups" card of the thread sheet and the line of an occurrence in the
 * thread.
 *
 * Pure logic (neither DOM nor network; imports only the translation, `tp` / `tn` of
 * i18n-pure.js): unit tests in tests/front/reveils.test.mjs. Times arrive already readable
 * from the server (`prochain`, `cadence`: Paris time).
 */

import { tn, tp } from './i18n-pure.js';
import { parisParts } from './formats-pure.js';
import { MESSAGE_MAX } from './message-length-pure.js';

/**
 * "delivered to 2 sessions · received by 1" / "nobody listening": whom an occurrence was
 * delivered to (put in inboxes, at the deadline) and, if the server knows, how many sessions
 * have received it since. null: not a wake-up occurrence.
 */
export function delivery(m) {
  const r = m && m.wakeup;
  if (!r || r.livre_a == null) return null;
  const n = Number(r.livre_a);
  const delivered = n > 0 ? tp('rev.delivered_to', { sessions: tn('rev.n_sessions', n) }) : tp('rev.nobody_listening');
  if (r.recu_par == null || n === 0) return delivered;
  return tp('rev.delivered_received', { livre: delivered, n: Number(r.recu_par) });
}

/**
 * What the thread line adds to its text (which already says "delivered to N sessions"):
 * "received by K", the sessions that received it since. null: not an occurrence, nobody it
 * was delivered to, or nothing known.
 */
export function receivedBy(m) {
  const r = m && m.wakeup;
  if (!r || !r.livre_a || r.recu_par == null) return null;
  return tp('rev.received_by', { n: Number(r.recu_par) });
}

/**
 * The line of an active wake-up in the sheet: "next 20:40 · every 20 min, from 20:20 to
 * 23:00 (9 occurrences at most) · 2 times".
 */
export function wakeupLine(r) {
  const chunkList = [];
  if (r.next_label) chunkList.push(tp('rev.next_x', { quand: r.next_label }));
  if (r.cadence) chunkList.push(r.cadence);
  if (r.times) chunkList.push(tp('rev.n_times', { n: r.times }));
  return chunkList.join(' · ');
}

/**
 * Who set it, for the sheet: "set by x « role »" (the session code failing a role known
 * server side).
 */
export function setBy(r) {
  if (!r.set_by) return '';
  return tp('rev.set_by', { qui: r.set_by_session ? `${r.set_by} #${r.set_by_session}` : r.set_by });
}

/**
 * The card title: "No wake-up" when there is nothing (one line), otherwise the counts: "2
 * active · 1 finished (24 h)".
 */
export function cardSummary(activeOnes, terminatedOnes) {
  const a = (activeOnes || []).length;
  const t = (terminatedOnes || []).length;
  if (!a && !t) return tp('rev.none');
  const nA = a ? tn('rev.n_active', a) : tp('rev.none_active');
  return t ? `${nA} · ${tn('rev.n_done', t)}` : nA;
}

/**
 * The weekdays of an "every" (the words the server reads), in week order.
 */
export const DAYS = [
  { id: 'lun', cle: 'rev.weekday_mon' }, { id: 'mar', cle: 'rev.weekday_tue' }, { id: 'mer', cle: 'rev.weekday_wed' },
  { id: 'jeu', cle: 'rev.weekday_thu' }, { id: 'ven', cle: 'rev.weekday_fri' }, { id: 'sam', cle: 'rev.weekday_sat' },
  { id: 'dim', cle: 'rev.weekday_sun' },
];

/**
 * The checked days, in week order, comma-separated: "lun,jeu". An unknown word is ignored.
 */
export function daysCsv(days) {
  const wantedList = new Set(days || []);
  return DAYS.filter((j) => wantedList.has(j.id)).map((j) => j.id).join(',');
}

/**
 * The cap of a wake-up body (`messages.content_max`: the text of a wake-up follows it, a
 * preset goes in); the server remains the judge. The value lives once in
 * message-length-pure.js.
 */
export const TEXT_MAX = MESSAGE_MAX;
export const TIMES_MAX = 10000;

/**
 * The text of a wake-up: blanks of a line reduced, line breaks of a preset kept (no more
 * than one empty line in a row): the server rule (`domain/reveils.valider_texte`).
 */
function cleanText(v) {
  const lines = String(v || '').replace(/\r\n?/g, '\n').split('\n')
    .map((l) => l.replace(/[ \t\f\v]+/g, ' ').trim());
  return lines.join('\n').replace(/\n{3,}/g, '\n\n').trim();
}

/**
 * The −/+ stepper of the number of times: bounded from 1 to TIMES_MAX; an unreadable input
 * counts as 0 (the first "+" gives 1).
 */
export function stepCount(value, delta) {
  const t = String(value == null ? '' : value).trim();
  const v = /^\d+$/.test(t) ? Number(t) : 0;
  return Math.min(TIMES_MAX, Math.max(1, v + delta));
}

/**
 * The day (YYYY-MM-DD), time (HH:MM) and weekday (1 = Monday … 7 = Sunday) of Paris at that
 * instant, whatever the browser's time zone: Intl follows the change to winter time (02:30
 * of the last Sunday of October exists twice, on the same day).
 */
export function parisOf(moment) {
  const p = parisParts(moment || new Date());
  const date = `${p.year}-${p.month}-${p.day}`;
  const dow = new Date(`${date}T00:00:00Z`).getUTCDay();
  return { date, heure: `${p.hour}:${p.minute}`, jour: dow === 0 ? 7 : dow };
}

/** Today in Paris (YYYY-MM-DD): the lower bound of date pickers. */
export function today(moment) {
  return parisOf(moment).date;
}

/**
 * A YYYY-MM-DD date shifted by `k` days (calendar, never hours: nothing to do with the time
 * change).
 */
export function addDays(date, k) {
  const d = new Date(`${date}T00:00:00Z`);
  d.setUTCDate(d.getUTCDate() + k);
  return d.toISOString().slice(0, 10);
}

const TIME_OK = /^([01]\d|2[0-3]):[0-5]\d$/;
function dateOk(d) {
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(String(d || ''));
  return !!m && Number(m[2]) >= 1 && Number(m[2]) <= 12 && addDays(d, 0) === d;
}

/**
 * The plain-language summary the form shows before validating, from the response of `POST
 * …/reveils/apercu`: "every Monday at 09:00, from … to … (8 times at most) · first deadline
 * 12/10 09:00". '': nothing to say.
 */
export function previewSummary(rep) {
  if (!rep || !rep.summary) return '';
  if (!rep.count || rep.count <= 1 || !rep.first) return rep.summary;
  return tp('rev.first_due', { resume: rep.summary, premier: rep.first });
}

/** The user's presets as list options: { value, label }. */
export function presetOptions(presets) {
  return (presets || []).map((p) => ({ value: String(p.id), label: p.title }));
}

/**
 * The content of the chosen preset (copied into the wake-up at creation); '' if missing.
 */
export function presetText(presets, id) {
  const p = (presets || []).find((x) => String(x.id) === String(id));
  return p ? p.content : '';
}

/**
 * The line of a finished wake-up: "finished 16:01 · 3 times", "removed 16:01", "stopped:
 * thread closed 16:01".
 */
export function terminatedLine(r) {
  const head = [r.end_label, r.finished_label].filter(Boolean).join(' ');
  return [head, r.times ? tp('rev.n_times', { n: r.times }) : ''].filter(Boolean).join(' · ');
}

/**
 * The card fingerprint: what is displayed (the sheet only redraws if it changes).
 */
export function wakeupsSig(list, terminatedOnes) {
  const line = (r) => [r.number, r.body, r.next_label, r.cadence, r.times, r.set_by,
    r.set_by_session, r.end_label, r.finished_label];
  return JSON.stringify([(list || []).map(line), (terminatedOnes || []).map(line)]);
}

// -- notched sliders + 3 modes by intent ------------

/**
 * Implicit horizon of a recurring wake-up left "unbounded" on the UI side: it runs while the
 * thread stays open (stops by itself when the thread closes, and stays renewable beyond a
 * year).
 */
export const DEFAULT_OPEN_END = '1an';

/**
 * The 18 non-linear notches of the "In…" slider (5 min → 1 week). Each `code` is directly
 * accepted by `domain/reveils.analyser_duree`.
 */
export const DURATION_NOTCHES = [
  { code: '5m', minutes: 5, libelle: '5 min', jalon: '5m' },
  { code: '10m', minutes: 10, libelle: '10 min' },
  { code: '15m', minutes: 15, libelle: '15 min', jalon: '15m' },
  { code: '20m', minutes: 20, libelle: '20 min' },
  { code: '30m', minutes: 30, libelle: '30 min', jalon: '30m' },
  { code: '45m', minutes: 45, libelle: '45 min' },
  { code: '1h', minutes: 60, libelle: '1 h' },
  { code: '1h30', minutes: 90, libelle: '1 h 30', jalon: '1h30' },
  { code: '2h', minutes: 120, libelle: '2 h' },
  { code: '3h', minutes: 180, libelle: '3 h' },
  { code: '4h', minutes: 240, libelle: '4 h', jalon: '4h' },
  { code: '6h', minutes: 360, libelle: '6 h' },
  { code: '8h', minutes: 480, libelle: '8 h' },
  { code: '12h', minutes: 720, libelle: '12 h' },
  { code: '1j', minutes: 1440, cle: 'rev.in_1d', jalon: '1j' },
  { code: '2j', minutes: 2880, cle: 'rev.in_2d' },
  { code: '3j', minutes: 4320, cle: 'rev.in_3d', jalon: '3j' },
  { code: '7j', minutes: 10080, cle: 'rev.in_1w', jalon: '1sem' },
];

/**
 * The label of a notch, in the interface language (`cle` is translated, `libelle` is
 * neutral).
 */
export const notchLabel = (notch) => (notch.cle ? tp(notch.cle) : notch.libelle);

/**
 * Short days, in the interface language (a function: the language can change after loading).
 */
export const shortDays = () => [tp('rev.day_short_mon'), tp('rev.day_short_tue'), tp('rev.day_short_wed'),
  tp('rev.day_short_thu'), tp('rev.day_short_fri'), tp('rev.day_short_sat'), tp('rev.day_short_sun')];

/** The index of `DURATION_NOTCHES` for a given code (`'30m'` → 4), or the default (30m). */
export function notchOfDurationCode(code) {
  const idx = DURATION_NOTCHES.findIndex((c) => c.code === code);
  return idx >= 0 ? idx : 4;
}

/** Position in % (0..100) of a value on its slider, for CSS filling. */
export function cursorPercent(val, min, max) {
  const span = Number(max) - Number(min);
  if (!(span > 0)) return 0;
  const p = ((Number(val) - Number(min)) / span) * 100;
  return Math.max(0, Math.min(100, Math.round(p * 10) / 10));
}

/** `'09:30'` → `570` (minutes since midnight), or `540` as fallback if unreadable. */
export function minutesOfTime(hhmm) {
  const s = String(hhmm || '').trim();
  if (!TIME_OK.test(s)) return 9 * 60;
  return Number(s.slice(0, 2)) * 60 + Number(s.slice(3, 5));
}

/** Any minutes → `'HH:MM'` (modulo 24 h, negative values included). */
export function timeOfMinutes(total) {
  const m = ((Math.round(Number(total) || 0) % 1440) + 1440) % 1440;
  const h = Math.floor(m / 60);
  const mi = m % 60;
  return `${String(h).padStart(2, '0')}:${String(mi).padStart(2, '0')}`;
}

/** Notch 0..95 (15 min step) ↔ `'HH:MM'`. */
export function notchOfTime(hhmm) {
  return Math.min(95, Math.max(0, Math.round(minutesOfTime(hhmm) / 15) % 96));
}
export function timeOfNotch(notch) {
  const c = Math.min(95, Math.max(0, Math.round(Number(notch) || 0)));
  return timeOfMinutes(c * 15);
}

/** Shifts an `'HH:MM'` time by `deltaMinutes` (e.g. −15 or +15), modulo 24 h. */
export function shiftTime(hhmm, deltaMinutes) {
  return timeOfMinutes(minutesOfTime(hhmm) + Number(deltaMinutes || 0));
}

/** Short label of an ISO date (`YYYY-MM-DD`) relative to `maintenant` (Paris). */
export function chosenDateLabel(dateIso, now) {
  if (!dateOk(dateIso)) return tp('rev.date');
  const todayKey = parisOf(now).date;
  if (dateIso === todayKey) return tp('rev.today');
  if (dateIso === addDays(todayKey, 1)) return tp('rev.tomorrow');
  const d = new Date(`${dateIso}T00:00:00Z`);
  const dow = d.getUTCDay() === 0 ? 7 : d.getUTCDay();
  return `${shortDays()[dow - 1]} ${dateIso.slice(8, 10)}/${dateIso.slice(5, 7)}`;
}

/**
 * Readable target in Paris time for "In `minutes`": "→ Today 16:12", "→ Tomorrow 09:15" or
 * "→ Thu 26/11 · 14:00".
 */
export function dueIn(now, minuteCount) {
  const base = now instanceof Date ? now : new Date();
  const target = new Date(base.getTime() + Number(minuteCount || 0) * 60000);
  const todayKey = parisOf(base).date;
  const p = parisOf(target);
  if (p.date === todayKey) return tp('rev.due_today', { heure: p.heure });
  if (p.date === addDays(todayKey, 1)) return tp('rev.due_tomorrow', { heure: p.heure });
  return `→ ${shortDays()[p.jour - 1]} ${p.date.slice(8, 10)}/${p.date.slice(5, 7)} · ${p.heure}`;
}

/** The 5 quick day chips for the "At / On" tab (Paris). */
export function upcomingDays(now) {
  const todayKey = parisOf(now).date;
  const out = [
    { date: todayKey, libelle: tp('rev.today_short') },
    { date: addDays(todayKey, 1), libelle: tp('rev.tomorrow') },
  ];
  for (let k = 2; k <= 4; k += 1) {
    const dt = addDays(todayKey, k);
    const d = new Date(`${dt}T00:00:00Z`);
    const dow = d.getUTCDay() === 0 ? 7 : d.getUTCDay();
    out.push({ date: dt, libelle: `${shortDays()[dow - 1]} ${dt.slice(8, 10)}` });
  }
  return out;
}

/** Clean initial state of the panel (Paris time). */
export function initialStateOptionA(now) {
  const { date, heure: time } = parisOf(now);
  const nextRound = `${String((Number(time.slice(0, 2)) + 1) % 24).padStart(2, '0')}:00`;
  return {
    onglet: 'dans',
    cranDuree: 4, // 30 min
    repeterDans: false,
    dateJour: addDays(date, 1),
    heureDate: '09:00',
    prochaineRonde: nextRound,
    joursRecurrent: ['lun', 'mar', 'mer', 'jeu', 'ven'],
    heureRecurrent: '09:00',
    borneMode: 'ouverte', // 'ouverte' | 'fois' | 'date'
    fois: 5,
    finDate: addDays(date, 14),
  };
}

function boundedBody(state) {
  const mode = state.borneMode || 'ouverte';
  if (mode === 'ouverte') return { corps: { until: DEFAULT_OPEN_END } };
  if (mode === 'fois') {
    const t = String(state.fois == null ? '' : state.fois).trim();
    const count = /^\d+$/.test(t) ? Number(t) : NaN;
    if (!(count >= 1 && count <= TIMES_MAX)) {
      return { erreur: tp('rev.err_times', { max: TIMES_MAX }), champ: 'fois' };
    }
    return { corps: { times: count } };
  }
  const d = String(state.finDate || '').trim();
  if (!dateOk(d)) return { erreur: tp('rev.err_end_date'), champ: 'jusqu_a' };
  return { corps: { until: d } };
}

/**
 * Converts the panel state into a server scheduling body (`POST …/reveils/apercu` and `POST
 * …/reveils`).
 */
export function scheduleBodyOptionA(state, now) {
  const tab = state && state.onglet;
  if (tab === 'recurrent') {
    const days = daysCsv(state.joursRecurrent);
    if (!days) return { erreur: tp('rev.err_weekdays'), champ: 'jours' };
    const h = String(state.heureRecurrent || '').trim();
    if (!TIME_OK.test(h)) return { erreur: tp('rev.err_time'), champ: 'valeur' };
    const b = boundedBody(state);
    if (b.erreur) return b;
    return { corps: { to: h, every: days, ...b.corps } };
  }
  if (tab === 'date') {
    const d = String(state.dateJour || '').trim();
    const h = String(state.heureDate || '').trim();
    if (!dateOk(d) || !TIME_OK.test(h)) {
      return { erreur: tp('rev.err_date_time'), champ: 'valeur' };
    }
    const p = parisOf(now);
    // If the chosen day is today (or passed by a midnight slip) and the time is already
    // past, `a` cleanly schedules the next occurrence (tomorrow at that time) without a 422
    // "deadline already passed" refusal.
    if (d <= p.date) return { corps: { to: h } };
    return { corps: { at: `${d} ${h}` } };
  }
  const idx = Number(state && state.cranDuree);
  const notch = Number.isInteger(idx) && idx >= 0 && idx < DURATION_NOTCHES.length ? DURATION_NOTCHES[idx] : null;
  if (!notch) return { erreur: tp('rev.err_in'), champ: 'valeur' };
  if (!state.repeterDans) return { corps: { in: notch.code } };
  const b = boundedBody(state);
  if (b.erreur) return b;
  return { corps: { in: notch.code, every_interval: notch.code, ...b.corps } };
}

/** Full creation body (`texte` + scheduling of the panel). */
export function creationBodyOptionA(rawText, state, now) {
  const text = cleanText(rawText);
  if (!text) return { erreur: tp('rev.err_text'), champ: 'texte' };
  if (text.length > TEXT_MAX) {
    return { erreur: tp('rev.err_text_long', { n: text.length, max: TEXT_MAX }), champ: 'texte' };
  }
  const r = scheduleBodyOptionA(state, now);
  if (r.erreur) return r;
  return { corps: { body: text, ...r.corps } };
}

/**
 * Concise summary displayed at the bottom of the panel from `POST …/reveils/apercu`. When
 * repetition is in "open" mode (no manual bound), the technical one-year count is removed
 * ("from … to … (261 times at most)").
 */
export function summaryOptionA(rep, state) {
  if (!rep || !rep.summary) return '';
  if (!rep.count || rep.count <= 1) return rep.summary;
  const unbounded = !state || !state.borneMode || state.borneMode === 'ouverte';
  if (unbounded) {
    const head = String(rep.summary).split(', de ')[0];
    return rep.first ? tp('rev.from_first', { tete: head, premier: rep.first }) : head;
  }
  return previewSummary(rep);
}
