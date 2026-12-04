// the last known activity of a card at rest (network-pure.js).
import assert from 'node:assert/strict';
import test from 'node:test';
import { fileURLToPath } from 'node:url';

const R = await import(fileURLToPath(new URL('../../sentinel_agora/v2/static/js/network-pure.js', import.meta.url)));
const MIN = 60000;
const T0 = Date.parse('2026-11-05T12:00:00Z');

test('série vide ou invalide : null', () => {
  assert.equal(R.lastActivity(new Array(48).fill(0), T0, 30, T0 + 1440 * MIN), null);
  assert.equal(R.lastActivity(null, T0, 30, T0), null);
  assert.equal(R.lastActivity([1], NaN, 30, T0), null);
});

test('total de la série et âge depuis la fin de la dernière tranche', () => {
  const s = new Array(48).fill(0);
  s[10] = 100000; s[20] = 42000;
  const fin = T0 + 21 * 30 * MIN;
  assert.deepEqual(R.lastActivity(s, T0, 30, fin + 180 * MIN), { total: 142000, ageMin: 180 });
});

test("l'âge ne devient jamais négatif (tranche en cours)", () => {
  assert.equal(R.lastActivity([0, 5], T0, 30, T0 + 31 * MIN).ageMin, 0);
});

test('la fenêtre du jour : 24 h par 30 min, soit 48 tranches', () => {
  assert.equal(R.DAY_CURVE.minutes / R.DAY_CURVE.pas, 48);
  const hist = { start: '2026-11-05T12:00Z', step_min: 30, sessions: [{ id: 7,
    slices: [{ start: '2026-11-05T15:00Z', output: 900 }] }] };
  const s = R.tokenSeries(hist, 48).get(7);
  assert.equal(s.length, 48);
  assert.equal(s[6], 900);
});
