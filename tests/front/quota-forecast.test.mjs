// The wording of the quota forecasts (quota-forecast-pure.js).
// COMMAND: node --test tests/front/quota-forecast.test.mjs
import test from 'node:test';
import assert from 'node:assert/strict';
import { setAppLanguage } from '../../web/js/i18n-pure.js';
import { byPressure, forecastOf, forecastSentence, moment, periodBurn, quotaCards, quotaCurve, resetMoment } from '../../web/js/quota-forecast-pure.js';

setAppLanguage('fr');
const NOW = Date.parse('2026-12-08T12:00:00Z');            // 13:00 in Paris
const RESET = '2026-12-08T17:00:00Z';
const at = (hhmm) => `2026-12-08T${hhmm}:00Z`;
const unix = (hhmm) => Date.parse(at(hhmm)) / 1000;

test('the verdict comes first, then its margin', () => {
  const say = (f, reset = RESET) => forecastSentence(f, reset, NOW);
  assert.deepEqual(say({ verdict: 'runs_out', full_at: at('12:48'), full_earliest: at('12:36'), full_latest: at('13:20') }),
    { text: 'Plein vers 13:48', sub: 'entre 13:36 et 14:20 · remise à zéro 18:00', tone: 'bad' });
  assert.equal(say({ verdict: 'likely_runs_out', full_at: at('15:02'), full_earliest: at('13:00') }).text,
    'Sans doute plein vers 16:00');
  assert.deepEqual(say({ verdict: 'holds', points: [[0, 40, 50, 60]] }),
    { text: 'Tient jusqu’à 18:00', sub: 'environ 50 % à ce moment-là', tone: 'calm' });
  assert.equal(say({ verdict: 'full' }).text, 'Plein jusqu’à 18:00');
});

test('a full time already behind us is not announced for later', () => {
  assert.equal(forecastSentence({ verdict: 'runs_out', full_at: at('11:50'), full_latest: at('12:30') }, RESET, NOW).text,
    'Sans doute déjà plein');
});

test('an hour told next to another day says it is today', () => {
  const tomorrow = '2026-12-09T17:00:00Z';
  assert.match(forecastSentence({ verdict: 'likely_runs_out', full_at: '2026-12-09T15:00:00Z', full_earliest: at('20:00') }, tomorrow, NOW).sub,
    /^au plus tôt aujourd’hui 21:00/);
});

test('when a quota comes back: its day, its hour, and how far', () => {
  const plain = (r) => [r.when.replace(/\s/g, ' '), r.left.replace(/\s/g, ' ')];
  assert.deepEqual(plain(resetMoment('2026-12-10T16:59:59.900Z', NOW)), ['jeu. 10/12 18:00', 'dans 2 j']);
  assert.equal(plain(resetMoment(RESET, NOW))[1], 'dans 5 h');
  assert.equal(resetMoment(at('11:00'), NOW), null);
});

test('nothing to say: no forecast, unknown, or a reset already past', () => {
  assert.equal(forecastSentence(null, RESET, NOW), null);
  assert.equal(forecastSentence({ verdict: 'unknown' }, RESET, NOW), null);
  assert.equal(forecastSentence({ verdict: 'holds', points: [] }, at('11:00'), NOW), null);
});

test('a far instant is not given to the minute', () => {
  assert.equal(moment(Date.parse('2026-12-10T09:52:00Z'), NOW), moment(Date.parse('2026-12-10T10:10:00Z'), NOW));
});

const ACCOUNTS = [
  { id: 1, provider: 'a', quotas: [
    { scope: '', window: '5h', utilization: 10, resets_at: RESET, measured_at: at('11:50') },
    { scope: '', window: 'week', utilization: 80, resets_at: RESET, measured_at: at('11:50') }] },
  { id: 2, provider: 'b', quotas: [{ scope: '', window: 'week', utilization: 60, resets_at: RESET, measured_at: at('11:50') }] },
  { id: 3, provider: 'c', suspended: true, quotas: [{ scope: '', window: 'week', utilization: 99, resets_at: RESET, measured_at: at('11:50') }] },
];
const DATA = { quotas: [
  { tool_account_id: 2, scope: '', window: 'semaine', readings: [[unix('10:00'), 40], [unix('11:00'), 60]],
    forecast: { verdict: 'runs_out', points: [[unix('11:00'), 60, 60, 60], [unix('17:00'), 101, 120, 150]] } }] };

test('one card per subscription, on its most pressing window, the most pressing first', () => {
  const cards = quotaCards(ACCOUNTS, DATA);
  assert.deepEqual(cards.map((c) => [c.account.id, c.window]), [[2, 'week'], [1, 'week']]);
  const stale = quotaCards(ACCOUNTS, DATA, (iso) => iso && cards[0].measuredAt === iso);
  assert.ok(stale.every((c) => c.stale));
});

test('of two quotas under the same verdict, the first to be full comes first', () => {
  const card = (pct, verdict, full) => ({ pct, forecast: verdict ? { verdict, full_at: full ? at(full) : null } : null });
  const late = card(85, 'likely_runs_out', '22:00'), soon = card(81, 'likely_runs_out', '17:00');
  const sure = card(40, 'runs_out', '23:00'), holds = card(90, 'holds'), calm = card(10, 'holds'), none = card(95);
  assert.deepEqual([calm, late, none, holds, soon, sure].sort(byPressure), [sure, soon, late, none, holds, calm]);
});

test('invalid full_at values sort after valid times without breaking comparator transitivity', () => {
  const card = (full, pct) => ({ pct, forecast: { verdict: 'runs_out', full_at: full } });
  const early = card('2026-12-09T12:00:00Z', 20);
  const late = card('2026-12-09T13:00:00Z', 10);
  const invalid = card('not-a-date', 90);
  assert.ok(byPressure(early, late) < 0);
  assert.ok(byPressure(late, invalid) < 0);
  assert.ok(byPressure(early, invalid) < 0);
});

test('a window is found under its former spelling', () => {
  assert.equal(forecastOf(DATA, 2, '', 'week').window, 'semaine');
  assert.equal(forecastOf(DATA, 1, '', 'week'), null);
});

test('the curve runs from the readings to the reset, and stops at 100 %', () => {
  const [card] = quotaCards(ACCOUNTS, DATA);
  const c = quotaCurve(card, NOW);
  assert.ok(c.past.startsWith('M'));
  assert.ok(c.mid.endsWith('100 0'));
  assert.equal(c.fullX, 100);
  assert.ok(c.area.includes(' 40') && c.area.endsWith('Z'), 'on the same scale from 0 to 100 %');
  assert.ok(c.nowX > 40 && c.nowX < 70);
  assert.equal(quotaCurve({ readings: [], forecast: null, pct: 5, resetsAt: RESET }, NOW), null);
});

// -- a limit longer than a week ----------------------------------------------------

const sec = (iso) => Date.parse(`2026-12-${iso}:00Z`) / 1000;
const MONTH_START = '2026-12-01T00:00:00Z', MONTH_END = '2027-01-01T00:00:00Z';
// One point burned every morning from the 1st to the 5th and on the 8th; three more while
// nothing was measured, from the 5th at noon to the 8th at eight.
const MONTH = {
  starts_at: MONTH_START, gaps: [[sec('05T12:00'), sec('08T08:00')]],
  readings: [1, 2, 3, 4, 5].flatMap((d) => [[sec(`0${d}T08:00`), d - 1], [sec(`0${d}T12:00`), d]])
    .concat([[sec('08T08:00'), 8], [sec('08T11:00'), 9]]),
  forecast: { verdict: 'holds', points: [[sec('08T11:00'), 9, 9, 9], [Date.parse(MONTH_END) / 1000, 25.4, 33, 41.2]] },
};
const MONTH_QUOTA = { utilization: 9, measured_at: '2026-12-08T11:00:00Z', resets_at: MONTH_END };

test('a month is drawn from its start to now, in no more points than a week', () => {
  const { points, step, days } = periodBurn(MONTH, MONTH_QUOTA, NOW);
  assert.deepEqual([points.length, step, days], [23, 8, 8]);
  const end = periodBurn(MONTH, MONTH_QUOTA, Date.parse('2026-12-31T12:00:00Z'));
  assert.deepEqual([end.points.length, end.step, end.days], [31, 24, 31]);
  assert.equal(periodBurn(MONTH, MONTH_QUOTA, Date.parse('2026-12-04T12:00:00Z')).step, 4);
});

test('a stretch without measure is empty, and what was used meanwhile is not put on its end', () => {
  const { points } = periodBurn(MONTH, MONTH_QUOTA, NOW);
  assert.deepEqual(points, [null, 0, 1, 0, 0, 1, 0, 0, 1, 0, 0, 1, 0, 0, 1, ...new Array(7).fill(null), 1]);
});

test('empty too: since the last measure, and before the first', () => {
  const late = periodBurn(MONTH, MONTH_QUOTA, Date.parse('2026-12-10T12:00:00Z'));
  assert.deepEqual(late.points.slice(22), [1, null, null, null, null, null, null]);
  const joined = periodBurn({ starts_at: MONTH_START, readings: [[sec('04T08:00'), 30], [sec('04T12:00'), 31]] },
    { ...MONTH_QUOTA, utilization: 31, measured_at: '2026-12-04T12:00:00Z' }, Date.parse('2026-12-04T13:00:00Z'));
  assert.deepEqual(joined.points, [...new Array(20).fill(null), 0, 1]);
});

test('a window of a week or less has no period to draw', () => {
  assert.equal(periodBurn({ ...MONTH, starts_at: null }, MONTH_QUOTA, NOW), null);
  assert.equal(periodBurn(null, MONTH_QUOTA, NOW), null);
});

test('the end of a month is told as a range', () => {
  const say = (points, start = MONTH_START) => forecastSentence({ verdict: 'holds', points: [points] }, MONTH_END, NOW, start);
  const plain = (s) => s.replace(/\s/g, ' ');
  assert.equal(plain(say([0, 25.4, 33, 41.2]).text), 'Entre 25 et 42 % le 31/12');
  assert.equal(plain(say([0, 33, 33, 33]).text), '33 % le 31/12');
  assert.match(say([0, 25.4, 33, 41.2], null).text, /^Tient/);
});

test('the curve of a month starts with it, and a stretch without measure stays empty', () => {
  const c = quotaCurve({ ...MONTH, startsAt: MONTH_START, pct: 9, measuredAt: MONTH_QUOTA.measured_at, resetsAt: MONTH_END }, NOW);
  assert.ok(c.nowX > 20 && c.nowX < 30);
  assert.equal(c.holes.length, 2, 'before the first measure, and the gap');
  assert.equal(c.past.split('M').length - 1, 2, 'the line is broken there');
});
