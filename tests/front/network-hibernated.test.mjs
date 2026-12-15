// Hibernated sessions stay visible in the Network view: never hidden as terminated,
// never merged into an "N ended" ball, never counted unreachable.
// COMMAND (from repository root):
//   node --test tests/front/network-hibernated.test.mjs

import { test } from 'node:test';
import assert from 'node:assert/strict';

import { listedSessions, shrinkWindow, withoutTerminated } from '../../web/js/network-pure.js';
import { isHibernatedSession } from '../../web/js/warm-hibernate-pure.js';

const sess = (code, state, repo, messages, extra = {}) => ({ session_id: Number(code.replace(/\D/g, '')) || 1,
  code, chain: code, agent_handle: `claude@${repo || 'x'}`, role: `role ${code}`, repo, state,
  color_slot: 2, messages, recent: 0, threads: [], handoff_codes: [], ...extra });
const fil = (id, messages, sessions) => ({ id, subject: `thread ${id}`, messages, recent: 0,
  sessions: sessions.map(([code, m]) => ({ code, messages: m, recent: 0, series: [m, 0] })),
  members: [], humans: [], series: [messages, 0] });

// A hibernated session as the server now sends it (state + flag), and the older
// spelling (handoff state) that other payloads still carry.
const hibernated = (code, repo, messages) => sess(code, 'hibernated', repo, messages, { hibernated: true });
const hibernatedByHandoff = (code, repo, messages) =>
  sess(code, 'ended', repo, messages, { handoff: { state: 'hibernated' } });

test('isHibernatedSession recognizes both spellings', () => {
  assert.equal(isHibernatedSession(hibernated('h1', 'depot/a', 5)), true);
  assert.equal(isHibernatedSession(hibernatedByHandoff('h2', 'depot/a', 5)), true);
  assert.equal(isHibernatedSession(sess('v1', 'occupee', 'depot/a', 5)), false);
  assert.equal(isHibernatedSession(sess('t1', 'ended', 'depot/a', 5)), false);
});

test('withoutTerminated keeps a hibernated session and its thread links', () => {
  const w = {
    h: 3,
    sessions: [sess('v1', 'occupee', 'depot/a', 10), hibernated('h1', 'depot/a', 5), sess('t1', 'ended', 'depot/a', 20)],
    threads: [fil(1, 35, [['v1', 10], ['h1', 5], ['t1', 20]])],
    humans: [],
  };
  const r = withoutTerminated(w);
  assert.deepEqual(r.sessions.map((s) => s.code).sort(), ['h1', 'v1']);
  assert.deepEqual(r.threads[0].sessions.map((p) => p.code).sort(), ['h1', 'v1']);
  // The older spelling (state ended + hibernated handoff) is kept too.
  const w2 = { ...w, sessions: [hibernatedByHandoff('h2', 'depot/a', 5), sess('t1', 'ended', 'depot/a', 20)] };
  const r2 = withoutTerminated(w2);
  assert.deepEqual(r2.sessions.map((s) => s.code), ['h2']);
});

test('listedSessions keeps hibernated sessions out of the hidden ended ones', () => {
  const sessions = [sess('v1', 'occupee', 'depot/a', 10), hibernated('h1', 'depot/a', 5),
    sess('t1', 'ended', 'depot/a', 20), sess('t2', 'ended', 'depot/a', 30)];
  const r = listedSessions({ h: 3, sessions, threads: [], humans: [] });
  assert.deepEqual(r.sessions.map((s) => s.code).sort(), ['h1', 'v1']);
  assert.equal(r.cachees, 2);
  // Even with the server still spelling the state "ended" but flagging the handoff.
  const r2 = listedSessions({ h: 3, sessions: [hibernatedByHandoff('h2', 'depot/a', 5), sess('t1', 'ended', 'depot/a', 20)], threads: [], humans: [] });
  assert.deepEqual(r2.sessions.map((s) => s.code), ['h2']);
  assert.equal(r2.cachees, 1);
});

test('shrinkWindow never merges a hibernated session into an "N ended" ball', () => {
  const w = {
    h: 168, buckets: 2, bucket_min: 240,
    counts: { threads: 3, messages: 100 },
    sessions: [
      hibernated('h1', 'depot/a', 12),
      sess('t1', 'ended', 'depot/a', 20),
      sess('t2', 'ended', 'depot/a', 30),
    ],
    threads: [fil(1, 62, [['h1', 12], ['t1', 20], ['t2', 30]])],
    humans: [],
  };
  const r = shrinkWindow(w, { maxFils: 5 });
  const byCode = new Map(r.sessions.map((s) => [s.code, s]));
  assert.ok(byCode.has('h1'), 'the hibernated session stays one by one');
  assert.equal(byCode.get('h1').agrege, undefined);
  const ball = r.sessions.find((s) => s.agrege && s.repo === 'depot/a');
  assert.ok(ball, 'the ended ball of depot/a exists');
  assert.deepEqual(ball.agrege.codes, ['t1', 't2']);
  // Its thread keeps it as a visible participant (not routed through the ball).
  assert.deepEqual(r.threads[0].sessions.map((p) => p.code).sort(), ['h1', ball.code].sort());
  // The older spelling stays out of the ball too.
  const w2 = { ...w, sessions: [hibernatedByHandoff('h2', 'depot/a', 12), sess('t1', 'ended', 'depot/a', 20), sess('t2', 'ended', 'depot/a', 30)] };
  const r2 = shrinkWindow(w2, { maxFils: 5 });
  const ball2 = r2.sessions.find((s) => s.agrege);
  assert.deepEqual(ball2.agrege.codes, ['t1', 't2'], 'the handoff-spelled hibernated one never joins the ball');
});
