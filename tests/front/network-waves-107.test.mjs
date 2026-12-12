// Unit tests: the waves at the foot of a session in the Network view tell its level, 0 to 4
// (agora#107): their number, their strength, their reach, their drawing read from the theme.
//
// COMMAND (from the repository root):
//   node --test tests/front/network-waves-107.test.mjs

import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const W = await import(new URL('../../web/js/network-waves-pure.js', import.meta.url));
const { G5 } = await import(new URL('../../web/js/network-g5-pure.js', import.meta.url));
const read = (p) => readFileSync(new URL(`../../web/${p}`, import.meta.url), 'utf8');

test('one more wave per level: none for basic, four for max', () => {
  assert.deepEqual(['basic', 'standard', 'advanced', 'expert', 'max'].map(W.waveCount), [0, 1, 2, 3, 4]);
  assert.deepEqual([10, 20, 30, 40, 50].map(W.waveCount), [0, 1, 2, 3, 4]);
});

test('an unknown level draws no wave', () => {
  for (const level of [null, undefined, '', 'unheard-of', 7]) assert.equal(W.waveCount(level), 0);
});

test('full at work, paler at rest, paler still unreachable, almost off under the hover of another', () => {
  const working = W.waveStrength({ working: true }), rest = W.waveStrength();
  const unreachable = W.waveStrength({ unreachable: true });
  const dimmed = W.waveStrength({ working: true, dimmed: true });
  assert.equal(working, 1);
  assert.ok(working > rest && rest > unreachable && unreachable > dimmed && dimmed > 0);
});

test('the waves appear with their session', () => {
  assert.equal(W.waveStrength({ working: true, birth: 0 }), 0);
  assert.equal(W.waveStrength({ working: true, birth: 0.5 }), 0.5);
  assert.equal(W.waveStrength({ working: true, birth: 3 }), 1);
});

test('the waves clear the foot of their column and stop short of the next one', () => {
  assert.ok(W.WAVES.first > G5.rayonColonne * 1.28 + W.WAVES.step, 'the collar is not one more wave');
  assert.ok(W.waveReach(1.5) < G5.airSession + G5.rayonColonne, 'the neighbouring column');
});

test('the drawing comes from the theme, within bounds', () => {
  assert.deepEqual(W.waveDrawing({ color: 'c', sides: 6, stroke: 1.5, dashes: [12, 0.8], fill: 0.2 }),
    { color: 'c', sides: 6, stroke: 1.5, dashes: 12, share: 0.8, fill: 0.2 });
});

test('a missing or absurd drawing falls back to a plain thin circle', () => {
  const plain = { color: 'c', sides: 0, stroke: 1.1, dashes: 0, share: 1, fill: 0 };
  assert.deepEqual(W.waveDrawing({ color: 'c', sides: NaN, stroke: NaN, dashes: [], fill: NaN }), plain);
  assert.equal(W.waveDrawing({ color: 'c', sides: 2 }).sides, 0, 'no polygon of two sides');
  assert.ok(W.waveDrawing({ color: 'c', stroke: 40 }).stroke < W.WAVES.step * 0.6, 'two waves never merge');
});

test('the waves undulate only at work, and never under reduced motion', () => {
  assert.match(read('js/network-scene.js'), /graph\.waves\.add\([\s\S]{0,400}working && !REDUCED, /);
});

test('at work the crests never blink, and the waves stay countable (agora#202)', () => {
  const { beat, speed, foot, first, step, max, push, low, rest } = W.WAVES;
  assert.ok(beat > 1000, 'under three flashes a second, by far');
  assert.ok(foot + beat * speed > first + step * (max - 1), 'a crest crosses the last wave before the next one leaves');
  assert.ok(push < step / 3, 'a wave pushed out keeps clear of the next one');
  assert.ok(low > rest, 'even between two crests, working is brighter than resting');
});

test('each session has its own place in the beat, the same from one frame to the next', () => {
  const ids = ['s:a#1', 's:a#2', 's:b#1'];
  const phases = ids.map(W.wavePhase);
  assert.equal(new Set(phases).size, 3);
  assert.ok(phases.every((p) => p >= 0 && p < 1));
  assert.deepEqual(ids.map(W.wavePhase), phases);
});

test('the legend names the waves, in both languages', () => {
  assert.match(read('js/network-scene.js'), /tp\('net\.lg_waves'\)/);
  assert.equal([...read('js/i18n-pure.js').matchAll(/'net\.lg_waves':/g)].length, 2);
});
