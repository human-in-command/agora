// Pure unit tests: obsolescence tokens when switching threads quickly
// (`creerJetonsCourse` in `core-pure.js`).
//
// Covers:
// - simple switch A -> B (the first token expires by sequence and by target);
// - quick round trip A -> B -> A (same `threadId === A` at the end, but the first
//   load of A stays stale by sequence number);
// - return to the list on a phone (`threadId === null`) before a new `loadThread`
//   starts: stale at once by target divergence;
// - concurrent double reload of the same thread A (`Actualiser` + structure
//   re-read).

import test from 'node:test';
import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const dossier = '../../sentinel_agora/v2/static/js/';
const { createRaceTokens } = await import(
  fileURLToPath(new URL(dossier + 'core-pure.js', import.meta.url))
);

test('creerJetonsCourse : bascule A -> B invalide immédiatement A', () => {
  const course = createRaceTokens();
  const perimeA = course.nouveau(10);
  assert.equal(perimeA(10), false);
  // The address changed to 20 even before the call to nouveau(20)
  assert.equal(perimeA(20), true);
  assert.equal(perimeA(null), true);

  const perimeB = course.nouveau(20);
  assert.equal(perimeA(20), true);
  assert.equal(perimeB(20), false);
});

test('creerJetonsCourse : aller-retour rapide A -> B -> A invalide le premier A', () => {
  const course = createRaceTokens();
  const perimeA1 = course.nouveau(10);
  const perimeB = course.nouveau(20);
  const perimeA2 = course.nouveau(10);

  // Even if `threadId` is 10 again, A1 and B are stale, only A2 is valid
  assert.equal(perimeA1(10), true);
  assert.equal(perimeB(10), true);
  assert.equal(perimeA2(10), false);
});

test('creerJetonsCourse : double rechargement du même fil ne garde que le dernier', () => {
  const course = createRaceTokens();
  const premier = course.nouveau(42);
  const second = course.nouveau(42);
  assert.equal(premier(42), true);
  assert.equal(second(42), false);
});
