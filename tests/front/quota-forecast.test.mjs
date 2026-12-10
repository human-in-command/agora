// The wording of the quota forecasts (quota-forecast-pure.js).
// COMMAND: node --test tests/front/quota-forecast.test.mjs
import test from 'node:test';
import assert from 'node:assert/strict';
import { setAppLanguage } from '../../web/js/i18n-pure.js';
import { forecastOf, forecastSentence, moment, quotaCards, quotaCurve } from '../../web/js/quota-forecast-pure.js';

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

test('a window is found under its former spelling', () => {
  assert.equal(forecastOf(DATA, 2, '', 'week').window, 'semaine');
  assert.equal(forecastOf(DATA, 1, '', 'week'), null);
});

test('the curve runs from the readings to the reset, and stops at 100 %', () => {
  const [card] = quotaCards(ACCOUNTS, DATA);
  const c = quotaCurve(card, NOW);
  assert.ok(c.past.startsWith('M'));
  assert.ok(c.mid.endsWith('100 0'));
  assert.ok(c.nowX > 40 && c.nowX < 70);
  assert.equal(quotaCurve({ readings: [], forecast: null, pct: 5, resetsAt: RESET }, NOW), null);
});
