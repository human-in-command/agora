/*
 * Agora — quota-forecast-pure.js: what the forecasts of `GET /api/v3/ui/quotas/forecast` say
 * in words, for the Usage screen and the credits ribbon alike. The calculation is the
 * server's (server/internal/domain/quota_forecast.go); here only its wording, the choice of
 * the window to show and the geometry of the curve. Pure, tested by
 * tests/front/quota-forecast.test.mjs.
 */

import { tp } from './i18n-pure.js';
import { formatDateTime, formatHourMinute, formatPercent, formatShortDayTime,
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
 * `tone`: bad | warn | calm.
 */
export function forecastSentence(f, resetsAt, nowMs) {
  if (!f) return null;
  const ms = (iso) => (iso ? Date.parse(iso) : null);
  const reset = ms(resetsAt);
  if (reset == null || reset <= nowMs) return null;
  const at = ms(f.full_at), earliest = ms(f.full_earliest), latest = ms(f.full_latest);
  const say = (t) => moment(t, nowMs);
  const back = tp('quota.resets', { quand: moment(reset, nowMs, false) });
  const last = f.points && f.points.length ? f.points[f.points.length - 1][2] : null;
  const about = last == null ? null : tp('quota.about', { pct: formatPercent(Math.min(100, Math.round(last)), 0) });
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
      return { text: tp('quota.likely_holds', { quand: moment(reset, nowMs, false) }), tone: 'warn',
        sub: join(about, earliest == null ? null : tp('quota.at_worst', { quand: say(Math.max(earliest, nowMs)) })) };
    case 'holds':
      return { text: tp('quota.holds', { quand: moment(reset, nowMs, false) }), sub: about || '', tone: 'calm' };
    default:
      return null;
  }
}

/**
 * The curve of a card, in percent of its frame: `x` from some hours ago to the reset, `y`
 * from `floor` (0 %, or higher when everything shown stands high) to 100 %. Returns `{ past,
 * fan, mid, nowX, floor }` as SVG path data, or null without two readings.
 */
export function quotaCurve(card, nowMs) {
  const reset = card.resetsAt ? Date.parse(card.resetsAt) : null;
  const end = reset != null && reset > nowMs ? reset : nowMs;
  const span = Math.min(Math.max((end - nowMs) * 0.8, 6 * HOUR), 7 * 24 * HOUR);
  const start = nowMs - span;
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
    past: line(inside.map(([ms, p]) => [x(ms), y(p)])),
    fan: points.length > 1 ? `${line(high)}${line(low.reverse()).replace('M', 'L')}Z` : null,
    mid: points.length > 1 ? line(upTo(2)) : null,
    nowX: x(nowMs),
    floor,
  };
}
