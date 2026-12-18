// @ts-check
// The one sentence of a session that will not answer for now (#895): the moment it
// carries, and the reason the server decided.
import test from 'node:test';
import assert from 'node:assert/strict';

import { answerMoment, sessionAnswerLine, sessionAnswerState } from '../../web/js/session-answer-pure.js';

const NOON = Date.parse('2026-01-01T12:00:00Z');

test('answerMoment reads an hour the same day, the date otherwise, nothing when absent', () => {
  assert.equal(answerMoment('2026-01-01T11:05:00Z', NOON), '12:05');
  assert.equal(answerMoment('2025-12-30T11:05:00Z', NOON), '30/12 12:05');
  assert.equal(answerMoment(null, NOON), null);
  assert.equal(answerMoment('not a date', NOON), null);
});

test('sessionAnswerLine says the reason, with the moment when there is one', () => {
  assert.equal(sessionAnswerLine({ reason: 'subscription_suspended' }, NOON),
    'abonnement suspendu par son propriétaire');
  assert.equal(sessionAnswerLine({ reason: 'subscription_paused', until: '2026-01-01T12:30:00Z' }, NOON),
    'hors crédit ou pause de quota, jusqu’à 13:30');
  assert.equal(sessionAnswerLine({ reason: 'subscription_paused' }, NOON),
    'hors crédit ou en pause de quota');
  // A turn that measures nothing is not a reason: the server cannot tell a working
  // tool from a stuck one (#895), so nothing is said for it.
  assert.equal(sessionAnswerLine({ reason: 'no_progress' }, NOON), null);
});

test('an answer the server did not give says nothing', () => {
  assert.equal(sessionAnswerLine(null, NOON), null);
  assert.equal(sessionAnswerLine({}, NOON), null);
  assert.equal(sessionAnswerLine({ reason: 'something_else' }, NOON), null);
});

test('sessionAnswerState names the subscription in the state column, never "Available"', () => {
  assert.equal(sessionAnswerState({ reason: 'subscription_suspended' }), 'Abonnement suspendu');
  assert.equal(sessionAnswerState({ reason: 'subscription_paused' }), 'Abonnement en pause');
  assert.equal(sessionAnswerState({ reason: 'no_progress' }), null);
  assert.equal(sessionAnswerState(null), null);
});
