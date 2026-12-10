/*
 * Agora — quota-forecast-pure.js: what the forecasts of `GET /api/v3/ui/quotas/forecast` say
 * in words, for the Usage screen and the credits ribbon alike. The calculation is the
 * server's (server/internal/domain/quota_forecast.go); here only its wording, the choice of
 * the window to show, the geometry of the curve and the days of a month. Pure, tested by
 * tests/front/quota-forecast.test.mjs.
 */

import { tp } from './i18n-pure.js';
import { formatDateTime, formatDayMonth, formatDecimal, formatHourMinute, formatPercent, formatShortDayTime,
  parisDayKey } from './formats-pure.js';
import { normalizeScope } from './plan-metering.js';

const HOUR = 3600e3;
const RANK = { full: 4, runs_out: 3, likely_runs_out: 2, likely_holds: 1, holds: 0, unknown: 0 };
// The server's spellings of one window, in the history and in the last reading.
const WINDOW_NAME = { semaine: 'week', jour: 'day' };

/** The forecast of a quota window (`{readings, forecast}`), or null. */
export function forecastOf(data, accountId, scope, window) {
  const name = (w) => WINDOW_NAME[w] || w;
  return ((data && data.quotas) || []).find((q) => q.tool_account_id === accountId
    && normalizeScope(q.scope) === normalizeScope(scope) && name(q.window) === name(window)) || null;
}

/** How pressing a quota is: its verdict first, then its level. */
export function pressure(card) {
  return (RANK[card.forecast && card.forecast.verdict] || 0) * 1000 + (card.pct || 0);
}

/**
 * One card per subscription and scope, on its most pressing window, the most pressing card
 * first and the old readings (`isStale(measuredAt)`) last. `accounts`: the `tool_accounts` of
 * /ui/quotas; a suspended one has nothing to tell.
 */
export function quotaCards(accounts, data, isStale = () => false) {
  const best = new Map();
  for (const account of accounts || []) {
    if (account.suspended) continue;
    for (const q of account.quotas || []) {
      if (q.unit === 'amount' || !Number.isFinite(Number(q.utilization))) continue;
      const entry = forecastOf(data, account.id, q.scope, q.window);
      const card = {
        key: `${account.id}:${normalizeScope(q.scope)}`,
        account, scope: normalizeScope(q.scope), window: q.window,
        pct: Number(q.utilization), measuredAt: q.measured_at, resetsAt: q.resets_at,
        readings: (entry && entry.readings) || [], forecast: (entry && entry.forecast) || null,
        gaps: (entry && entry.gaps) || [], startsAt: (entry && entry.starts_at) || null,
      };
      const held = best.get(card.key);
      if (!held || pressure(card) > pressure(held)) best.set(card.key, card);
    }
  }
  return [...best.values()].map((card) => ({ ...card, stale: isStale(card.measuredAt) }))
    .sort((a, b) => (a.stale - b.stale) || pressure(b) - pressure(a));
}

/**
 * A future instant, rounded to what a forecast can tell: "18:05" today, "jeu. 18:00" within
 * a week, the date beyond.
 */
export function moment(ms, nowMs, round = true) {
  const ahead = Math.abs(ms - nowMs);
  const grain = !round || ahead < HOUR ? 60e3 : ahead < 24 * HOUR ? 300e3 : HOUR;
  const d = new Date(Math.round(ms / grain) * grain);
  if (parisDayKey(d) === parisDayKey(new Date(nowMs))) return formatHourMinute(d);
  return ahead < 6.5 * 24 * HOUR ? formatShortDayTime(d) : formatDateTime(d);
}

/**
 * The verdict in words: `{ text, sub, tone }`, or null when there is nothing to foresee.
 * `tone`: bad | warn | calm. `startsAt`: the start of a period longer than a week, whose
 * end is given as a range.
 */
export function forecastSentence(f, resetsAt, nowMs, startsAt = null) {
  if (!f) return null;
  const ms = (iso) => (iso ? Date.parse(iso) : null);
  const reset = ms(resetsAt);
  if (reset == null || reset <= nowMs) return null;
  const at = ms(f.full_at), earliest = ms(f.full_earliest), latest = ms(f.full_latest);
  const say = (t) => moment(t, nowMs);
  const back = tp('quota.resets', { quand: moment(reset, nowMs, false) });
  const end = f.points && f.points.length ? f.points[f.points.length - 1] : null;
  const about = end == null ? null : tp('quota.about', { pct: formatPercent(Math.min(100, Math.round(end[2])), 0) });
  const join = (...parts) => parts.filter(Boolean).join(' · ');
  switch (f.verdict) {
    case 'full':
      return { text: tp('quota.full', { quand: moment(reset, nowMs, false) }), sub: '', tone: 'bad' };
    case 'runs_out':
      if (at <= nowMs) return { text: tp('quota.already_full'), sub: back, tone: 'bad' };
      return { text: tp('quota.runs_out', { quand: say(at) }), tone: 'bad',
        sub: join(tp('quota.between', { de: say(Math.max(earliest ?? at, nowMs)), a: say(latest) }), back) };
    case 'likely_runs_out':
      if (at <= nowMs) return { text: tp('quota.already_full'), sub: back, tone: 'bad' };
      return { text: tp('quota.likely_runs_out', { quand: say(at) }), tone: 'warn',
        sub: join(earliest == null ? null : tp('quota.earliest', { quand: say(Math.max(earliest, nowMs)) }), back) };
    case 'likely_holds':
      if (startsAt && end) return { text: range(end, reset), tone: 'warn',
        sub: earliest == null ? '' : tp('quota.at_worst', { quand: say(Math.max(earliest, nowMs)) }) };
      return { text: tp('quota.likely_holds', { quand: moment(reset, nowMs, false) }), tone: 'warn',
        sub: join(about, earliest == null ? null : tp('quota.at_worst', { quand: say(Math.max(earliest, nowMs)) })) };
    case 'holds':
      if (startsAt && end) return { text: range(end, reset), sub: tp('quota.at_this_pace'), tone: 'calm' };
      return { text: tp('quota.holds', { quand: moment(reset, nowMs, false) }), sub: about || '', tone: 'calm' };
    default:
      return null;
  }
}

/** The last day of a period: a reset at midnight falls on the next one, whatever the zone. */
const lastDay = (reset) => reset - 2 * HOUR - 1;

/** "Between 5 and 9% on 12/31": the level at the reset, in the slow and the fast case. */
function range([, low, , high], reset) {
  const de = Math.floor(low), a = Math.min(100, Math.ceil(high)), jour = formatDayMonth(new Date(lastDay(reset)));
  return a <= de ? tp('quota.month_level', { pct: formatPercent(a, 0), jour })
    : tp('quota.month_range', { de: formatDecimal(de, 0), a: formatPercent(a, 0), jour });
}

/**
 * The days of a period longer than a week, from its start to its reset, or null when the
 * window is not one: `[{ ms, state, used }]`. `state`: past | today | unknown (not a single
 * measure that day) | ahead. `used`: the points used that day; ahead, those of the expected
 * pace; null when unknown. What was used across unknown days is on none of them.
 * `entry`: the window in the forecasts; `quota`: its last reading, in /ui/quotas.
 */
export function monthDays(entry, quota, nowMs) {
  const start = entry && entry.starts_at ? Date.parse(entry.starts_at) : null;
  const reset = quota && quota.resets_at ? Date.parse(quota.resets_at) : null;
  if (start == null || !(reset > start)) return null;
  const days = [];
  const index = new Map();
  for (let t = start + 2 * HOUR; t < reset - 2 * HOUR; t += 6 * HOUR) {
    const key = parisDayKey(new Date(t));
    if (!index.has(key)) index.set(key, days.push({ ms: t, key, used: 0 }) - 1);
  }
  if (!days.length) return null;
  const at = (ms) => {
    const key = parisDayKey(new Date(ms));
    return index.get(key) ?? (key < days[0].key ? 0 : days.length - 1);
  };
  const today = at(nowMs);

  const read = [[start, 0], ...(entry.readings || []).map(([s, p]) => [s * 1000, p])];
  const measured = Date.parse(quota.measured_at), level = Number(quota.utilization);
  if (measured > read[read.length - 1][0] && Number.isFinite(level)) read.push([measured, level]);

  // The days strictly inside a stretch without any measure; at both ends of the period,
  // the first and the last too.
  for (const [f, t] of (entry.gaps || []).map(([a, b]) => [a * 1000, b * 1000])
    .concat([[start, (read[1] || [nowMs])[0]], [read[read.length - 1][0], nowMs]])) {
    if (t - f <= 3 * HOUR) continue;
    for (let i = f <= start ? 0 : at(f) + 1; i < (t >= nowMs ? today + 1 : at(t)); i++) days[i].used = null;
  }
  for (let k = 1; k < read.length; k++) {
    const [from, before] = read[k - 1], [to, after] = read[k];
    const rise = after >= before ? after - before : before - after > 1 && after < before / 2 ? after : 0;
    if (!rise) continue;
    // Across a night without measure, each day takes the part of its hours.
    const parts = at(from) === at(to) ? [at(to)] : Array.from({ length: 24 }, (_, i) => at(from + (to - from) * (i + 0.5) / 24));
    if (parts.some((i) => days[i].used == null)) continue;
    for (const i of parts) days[i].used += rise / parts.length;
  }

  const points = (entry.forecast && entry.forecast.points) || [];
  const [first, end] = [points[0], points[points.length - 1]];
  const pace = points.length > 1 ? (end[2] - first[2]) / (end[0] - first[0]) * 86400 : null;
  return days.map(({ ms, used }, i) => {
    const state = i > today ? 'ahead' : used == null ? 'unknown' : i === today ? 'today' : 'past';
    return { ms, state, used: state === 'ahead' ? pace : state === 'unknown' ? null : used };
  });
}

/**
 * The curve of a card, in percent of its frame: `x` from some hours ago to the reset, `y`
 * from `floor` (0 %, or higher when everything shown stands high) to 100 %. A period longer
 * than a week is drawn from its start. Returns `{ past, fan, mid, nowX, floor, holes }`, SVG
 * path data and the stretches without any measure (`[x, width]`), or null without two
 * readings.
 */
export function quotaCurve(card, nowMs) {
  const reset = card.resetsAt ? Date.parse(card.resetsAt) : null;
  const end = reset != null && reset > nowMs ? reset : nowMs;
  const span = Math.min(Math.max((end - nowMs) * 0.8, 6 * HOUR), 7 * 24 * HOUR);
  const start = card.startsAt ? Date.parse(card.startsAt) : nowMs - span;
  const x = (ms) => Math.round(Math.max(0, Math.min(1, (ms - start) / (end - start))) * 1000) / 10;
  const all = [...card.readings.map(([s, p]) => [s * 1000, p])];
  const measured = card.measuredAt ? Date.parse(card.measuredAt) : null;
  if (measured && (!all.length || measured > all[all.length - 1][0])) all.push([measured, card.pct]);
  const before = all.filter(([ms]) => ms < start);
  const inside = all.filter(([ms]) => ms >= start);
  if (before.length) inside.unshift([start, before[before.length - 1][1]]);
  if (inside.length < 2) return null;
  const floor = Math.floor(Math.max(0, Math.min(...inside.map(([, p]) => p)) - 20) / 10) * 10;
  const y = (pct) => Math.round((100 - Math.max(0, Math.min(100, pct) - floor) * 100 / (100 - floor)) * 10) / 10;
  const line = (points) => points.map(([px, py], i) => `${i ? 'L' : 'M'}${px} ${py}`).join('');
  const holes = (card.gaps || []).map(([a, b]) => [a * 1000, b * 1000]).filter(([, b]) => b > start);
  if (card.startsAt && inside[0][0] - start > 3 * HOUR) holes.push([start, inside[0][0]]);
  const runs = [[]];
  inside.forEach(([ms, p], i) => {
    if (i && holes.some(([a, b]) => a < ms && b > inside[i - 1][0])) runs.push([]);
    runs[runs.length - 1].push([x(ms), y(p)]);
  });
  const points = (card.forecast && card.forecast.points) || [];
  // A course stops where it reaches 100 %: past that, it says nothing more.
  const upTo = (k) => {
    const out = [];
    for (const p of points) {
      out.push([x(p[0] * 1000), y(p[k])]);
      if (p[k] >= 100) break;
    }
    return out;
  };
  const low = points.map((p) => [x(p[0] * 1000), y(p[1])]);
  const high = points.map((p) => [x(p[0] * 1000), y(p[3])]);
  return {
    past: runs.map(line).join(''),
    fan: points.length > 1 ? `${line(high)}${line(low.reverse()).replace('M', 'L')}Z` : null,
    mid: points.length > 1 ? line(upTo(2)) : null,
    nowX: x(nowMs),
    floor,
    holes: holes.map(([a, b]) => [x(a), Math.round((x(b) - x(a)) * 10) / 10]),
  };
}
