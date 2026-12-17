/*
 * Odea — quota-forecast-pure.js: what the forecasts of `GET /api/v3/ui/quotas/forecast` say
 * in words, for the Usage screen and the credits ribbon alike. The calculation is the
 * server's (server/internal/domain/quota_forecast.go); here only its wording, the choice of
 * the window to show, and the geometry of the curves. Pure, tested by
 * tests/front/quota-forecast.test.mjs.
 */
// @ts-check

/**
 * Row/account shapes as served by /api/v3/ui/quotas and /api/v3/ui/quotas/forecast.
 * @typedef {import('../../tests/front/types/api.js').QuotaAccount} QuotaAccount
 * @typedef {import('../../tests/front/types/api.js').QuotaWindow} QuotaWindow
 */

/** The server's verdict on a window: when it runs out, and with how much certainty. */
/**
 * @typedef {object} QuotaForecast
 * @property {string} verdict
 * @property {string|null} full_at
 * @property {string|null} full_earliest
 * @property {string|null} full_latest
 * @property {number} [recent_pace]
 * @property {Array.<[number, number, number, number]>} [points]
 */

/** One window of the forecast payload: its past readings and the server's projection. */
/**
 * @typedef {object} ForecastEntry
 * @property {number} tool_account_id
 * @property {string} scope
 * @property {string} window
 * @property {Array.<[number, number]>} readings
 * @property {Array.<[number, number]>} gaps
 * @property {string|null} starts_at
 * @property {QuotaForecast|null} forecast
 */

/** The forecast payload of GET /api/v3/ui/quotas/forecast. */
/** @typedef {{quotas?: ForecastEntry[]}} ForecastData */

import { tp } from './i18n-pure.js';
import { formatDateTime, formatDayMonth, formatDecimal, formatHourMinute, formatPercent, formatShortDayTime,
  parisDayKey } from './formats-pure.js';
import { BUCKETS_WEEK, normalizeScope } from './plan-metering.js';

const HOUR = 3600e3;
const RANK = { full: 4, runs_out: 3, likely_runs_out: 2, likely_holds: 1, holds: 0, unknown: 0 };
// The server's spellings of one window, in the history and in the last reading.
const WINDOW_NAME = { semaine: 'week', jour: 'day' };

/** The forecast of a quota window (`{readings, forecast}`), or null. */
/** @param {ForecastData|null} data @param {number} accountId @param {string} scope @param {string} window @returns {ForecastEntry|null} */
export function forecastOf(data, accountId, scope, window) {
  const name = (w) => WINDOW_NAME[w] || w;
  return ((data && data.quotas) || []).find((q) => q.tool_account_id === accountId
    && normalizeScope(q.scope) === normalizeScope(scope) && name(q.window) === name(window)) || null;
}

/** The most pressing quota first: by its verdict, then the first to be full, then its level. */
/** @param {{forecast: QuotaForecast|null, pct?: number}} a @param {{forecast: QuotaForecast|null, pct?: number}} b @returns {number} */
export function byPressure(a, b) {
  const rank = (card) => RANK[card.forecast && card.forecast.verdict] || 0;
  const full = (card) => {
    const t = Date.parse(card.forecast && card.forecast.full_at);
    return Number.isFinite(t) ? t : Infinity;
  };
  return rank(b) - rank(a) || (full(a) - full(b)) || (b.pct || 0) - (a.pct || 0);
}

/**
 * A future instant, rounded to what a forecast can tell: "18:05" today, "jeu. 18:00" within
 * a week, the date beyond.
 */
/** @param {number} ms @param {number} nowMs @param {boolean} [round] @returns {string} */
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
 * end is given as a range. `reset` false: `sub` leaves the reset out, said elsewhere.
 */
/** @param {QuotaForecast|null} f @param {string|null} resetsAt @param {number} nowMs @param {string|null} [startsAt] @param {{reset?: boolean}} [opts] @returns {{text: string, sub: string, tone: string}|null} */
export function forecastSentence(f, resetsAt, nowMs, startsAt = null, { reset: saysReset = true } = {}) {
  if (!f) return null;
  const ms = (iso) => (iso ? Date.parse(iso) : null);
  const reset = ms(resetsAt);
  if (reset == null || reset <= nowMs) return null;
  const at = ms(f.full_at), earliest = ms(f.full_earliest), latest = ms(f.full_latest);
  const say = (t) => moment(t, nowMs);
  // Next to a verdict told with its day, a bare hour says it is today's.
  const today = parisDayKey(new Date(nowMs));
  const aside = (t) => (parisDayKey(new Date(t)) === today && parisDayKey(new Date(at ?? reset)) !== today
    ? tp('quota.today', { heure: say(t) }) : say(t));
  const back = saysReset ? tp('quota.resets', { quand: moment(reset, nowMs, false) }) : null;
  const end = f.points && f.points.length ? f.points[f.points.length - 1] : null;
  const about = end == null ? null : tp('quota.about', { pct: formatPercent(Math.min(100, Math.round(end[2])), 0) });
  const join = (...parts) => parts.filter(Boolean).join(' · ');
  switch (f.verdict) {
    case 'full':
      return { text: tp('quota.full', { quand: moment(reset, nowMs, false) }), sub: '', tone: 'bad' };
    case 'runs_out':
      if (at <= nowMs) return { text: tp('quota.already_full'), sub: join(back), tone: 'bad' };
      return { text: tp('quota.runs_out', { quand: say(at) }), tone: 'bad',
        sub: join(tp('quota.between', { de: aside(Math.max(earliest ?? at, nowMs)), a: aside(latest) }), back) };
    case 'likely_runs_out':
      if (at <= nowMs) return { text: tp('quota.already_full'), sub: join(back), tone: 'bad' };
      return { text: tp('quota.likely_runs_out', { quand: say(at) }), tone: 'warn',
        sub: join(earliest == null ? null : tp('quota.earliest', { quand: aside(Math.max(earliest, nowMs)) }), back) };
    case 'likely_holds':
      if (startsAt && end) return { text: range(end, reset), tone: 'warn',
        sub: earliest == null ? '' : tp('quota.at_worst', { quand: aside(Math.max(earliest, nowMs)) }) };
      return { text: tp('quota.likely_holds', { quand: moment(reset, nowMs, false) }), tone: 'warn',
        sub: join(about, earliest == null ? null : tp('quota.at_worst', { quand: aside(Math.max(earliest, nowMs)) })) };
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

// The steps a curve may take, in hours: the finest that keeps it as light as a week's.
const STEPS = [4, 8, 12, 24];

/**
 * What a limit longer than a week burned since the start of its period, for the curve of
 * its sheet: `{ points, step, days }`, the points used per `step` hours up to now; null when
 * the window is not one. A step without any measure is null, and what was used across it is
 * on none. `entry`: the window in the forecasts; `quota`: its last reading, in /ui/quotas.
 */
/** @param {ForecastEntry|null} entry @param {QuotaWindow|null} quota @param {number} nowMs @returns {{points: Array.<number|null>, step: number, days: number}|null} */
export function periodBurn(entry, quota, nowMs) {
  const start = entry && entry.starts_at ? Date.parse(entry.starts_at) : null;
  if (start == null || !(start < nowMs)) return null;
  const hours = (nowMs - start) / HOUR;
  const step = STEPS.find((s) => hours / s <= BUCKETS_WEEK) || STEPS[STEPS.length - 1];
  const n = Math.max(2, Math.ceil(hours / step));
  const origin = nowMs - n * step * HOUR;
  const at = (ms) => Math.max(0, Math.min(n - 1, Math.floor((ms - origin) / (step * HOUR))));
  const points = new Array(n).fill(0);

  const read = [[start, 0], ...(entry.readings || []).map(([s, p]) => [s * 1000, p])];
  const measured = Date.parse(quota && quota.measured_at), level = Number(quota && quota.utilization);
  if (measured > read[read.length - 1][0] && Number.isFinite(level)) read.push([measured, level]);

  // The stretches without any measure, those at both ends of the period included.
  const gaps = (entry.gaps || []).map(([a, b]) => [a * 1000, b * 1000])
    .concat([[origin - 1, read.length > 1 ? read[1][0] : nowMs], [read[read.length - 1][0], nowMs]]);
  for (let i = 0; i < n; i++) {
    const from = origin + i * step * HOUR;
    if (gaps.some(([a, b]) => from > a && from + step * HOUR <= b)) points[i] = null;
  }
  for (let k = 1; k < read.length; k++) {
    const [from, before] = read[k - 1], [to, after] = read[k];
    const rise = after >= before ? after - before : before - after > 1 && after < before / 2 ? after : 0;
    if (rise && !points.slice(at(from), at(to) + 1).includes(null)) points[at(to)] += rise;
  }
  return { points, step, days: Math.ceil(hours / 24) };
}

