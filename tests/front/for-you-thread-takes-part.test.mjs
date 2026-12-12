// "For You" files a thread the signed-in human does not take part in (a personal thread
// between agents only, a thread they only follow) apart from their own threads, under the
// rule of the thread column: never under "My threads" nor "Quiet", always "Between agents".
// COMMAND: node --test tests/front/for-you-thread-takes-part.test.mjs
import test from 'node:test';
import assert from 'node:assert/strict';
import { classifyThreads } from '../../web/js/thread-sections-pure.js';
import { forYouThreadTakesPart } from '../../web/js/for-you-pure.js';

const NOW = Date.parse('2026-12-12T12:00:00Z');
const ago = (hours) => new Date(NOW - hours * 3600e3).toISOString();
// A thread as `GET /api/v3/ui/for-you` serves it: personal, participated, active.
const fil = (threadId, extra) => ({ thread_id: threadId, state: 'open', scope: 'personal',
  me_participant: true, last_activity_at: ago(1), ...extra });
// The same from a server that does not send the field.
const withoutField = (threadId, extra) => { const f = fil(threadId, extra); delete f.me_participant; return f; };
// The sections of "For You", as [section, thread ids].
const sections = (items) => classifyThreads(items, { maintenantMs: NOW, participe: forYouThreadTakesPart })
  .map((s) => [s.cle, s.items.map((t) => t.thread_id)]);

test('forYouThreadTakesPart: the server says; the field absent says yes; a followed thread no', () => {
  assert.equal(forYouThreadTakesPart({ me_participant: true }), true);
  assert.equal(forYouThreadTakesPart({ me_participant: false }), false);
  // Absent (older server, fixture without the field): participated, as before.
  assert.equal(forYouThreadTakesPart({ thread_id: 1 }), true);
  assert.equal(forYouThreadTakesPart({ me_participant: undefined }), true);
  // Followed only: not participated, whatever a stale field says.
  assert.equal(forYouThreadTakesPart({ suivi: true }), false);
  assert.equal(forYouThreadTakesPart({ suivi: true, me_participant: true }), false);
  assert.equal(forYouThreadTakesPart(null), false);
  assert.equal(forYouThreadTakesPart(undefined), false);
});

test('mine, quiet, between agents: each thread in its section, in the display order', () => {
  assert.deepEqual(sections([
    fil(1, { me_participant: false }), // between agents, active
    fil(2), // mine, active
    fil(3, { last_activity_at: ago(30) }), // mine, quiet
    fil(4, { me_participant: false, last_activity_at: ago(30) }), // between agents, quiet
  ]), [['miens', [2]], ['calmes', [3]], ['agents', [1, 4]]]);
});

test('a personal thread between agents, quiet or not, goes under Between agents, never Quiet', () => {
  assert.deepEqual(sections([
    fil(1, { me_participant: false, last_activity_at: ago(24.01) }),
    fil(2, { me_participant: false, last_activity_at: ago(500) }),
    fil(3, { me_participant: false }),
  ]), [['agents', [1, 2, 3]]]);
});

test('a thread the human takes part in stays theirs: active under My threads, quiet under Quiet', () => {
  assert.deepEqual(sections([
    fil(1, { last_activity_at: ago(30) }),
    fil(2),
  ]), [['miens', [2]], ['calmes', [1]]]);
});

test('without the field (older server), every thread counts as participated', () => {
  assert.deepEqual(sections([
    withoutField(1, { last_activity_at: ago(30) }),
    withoutField(2),
  ]), [['miens', [2]], ['calmes', [1]]]);
});

test('a team thread the human has not joined is to join, never between agents', () => {
  assert.deepEqual(sections([fil(1, { scope: 'team', me_participant: false })]), [['equipe', [1]]]);
  assert.deepEqual(sections([fil(1, { scope: 'team', me_participant: true })]), [['miens', [1]]]);
});

test('a thread only followed goes under Between agents, whatever the field says', () => {
  assert.deepEqual(sections([
    fil(1, { suivi: true, me_participant: true }),
    fil(2, { suivi: true, last_activity_at: ago(30) }),
  ]), [['agents', [1, 2]]]);
});

test('a mark keeps its thread in the section of the mark, between agents or not', () => {
  assert.deepEqual(sections([
    fil(1, { me_participant: false, pinned: true }),
    fil(2, { me_participant: false, mark: { kind: 'waiting' } }),
  ]), [['epingles', [1]], ['attente', [2]]]);
});
