// Pure unit tests for Work / Personal context filtering across the remaining screens,
// the top Activity bar, and the Participant Picker modals (PR 3, agora#43).
// COMMAND: node --test tests/front/context-filter-screens.test.mjs
import test from 'node:test';
import assert from 'node:assert/strict';
import { filterForMode } from '../../web/js/context-filter-pure.js';
import { filterActivityData, topSummary } from '../../web/js/activity-pure.js';
import { filterForYouByContext, filterSilentSessions, forYouBadgeCount } from '../../web/js/for-you-pure.js';
import { pruneDocumentFilters } from '../../web/js/all-documents-pure.js';
import { repositoriesSummary } from '../../web/js/repositories-pure.js';
import { pruneUsageFilters, regroupModels, usageUnderContext } from '../../web/js/usage-pure.js';
import { filterMachinesByContext, formatHiddenMachinesNote, pendingActions } from '../../web/js/machines-view-pure.js';
import { filterCandidatePayloadByContext, filterOffersByContext, repoIndex } from '../../web/js/machines-pure.js';
import { setAppLanguage } from '../../web/js/i18n-pure.js';

const NOW = Date.parse('2026-12-08T12:00:00Z');
const WORK = filterForMode('work');
const PERSONAL = filterForMode('personal');
const BOTH = filterForMode('both');

test('activity: filterActivityData and topSummary filter working sessions but keep waiting sessions', () => {
  const payload = {
    now: '2026-12-08T12:00:00Z',
    machines: [{
      machine: 'host-a',
      sessions: [
        { id: 1, code: 'w1', agent: 'a', in_turn: true, activity: { state: 'working' }, context_tags: ['work'] },
        { id: 2, code: 'p1', agent: 'b', in_turn: true, activity: { state: 'working' }, context_tags: ['personal'] },
        { id: 3, code: 'd1', agent: 'c', activity: { state: 'waiting' }, context_tags: ['personal', 'work'] },
        { id: 4, code: 'u1', agent: 'd', activity: { state: 'waiting' }, context_tags: [] },
        { id: 5, code: 'pw', agent: 'e', activity: { state: 'waiting' }, context_tags: ['personal'] },
      ],
    }],
  };

  // Unfiltered 2-arg call keeps every session.
  const unfiltered = topSummary(payload, NOW);
  assert.deepEqual(unfiltered.travail.map((s) => s.id).sort(), [1, 2]);
  assert.deepEqual(unfiltered.attend.map((s) => s.id).sort(), [3, 4, 5]);

  // Work mode hides personal-only working session 2, keeps waiting personal session 5 (needs human),
  // plus work, dual and untagged sessions.
  const workSum = topSummary(payload, NOW, WORK);
  assert.deepEqual(workSum.travail.map((s) => s.id), [1]);
  assert.deepEqual(workSum.attend.map((s) => s.id).sort(), [3, 4, 5]);

  // Personal mode hides work-only working session 1.
  const persoSum = topSummary(payload, NOW, PERSONAL);
  assert.deepEqual(persoSum.travail.map((s) => s.id), [2]);
  assert.deepEqual(persoSum.attend.map((s) => s.id).sort(), [3, 4, 5]);

  // Mode both returns the original object untouched.
  assert.equal(filterActivityData(payload, BOTH), payload);
});

test('for-you: filterForYouByContext never hides human-action items, filters non-blocking cards, updates badge', () => {
  const raw = {
    badge: 10,
    questions: [{ request_id: 1, context_tags: ['personal'] }],
    permissions: [{ id: 10, context_tags: ['personal'] }],
    disconnections: [{ id: 20 }],
    new_logins: [{ id: 30 }],
    enrollments: [],
    factor_changes: [],
    compactions: [
      { id: 1, context_tags: ['work'] },
      { id: 2, context_tags: ['personal'] },
    ],
    context_sessions: [
      { session_id: 1, context_tags: ['work'] },
      { session_id: 2, context_tags: ['personal'] },
    ],
    join_requests: [{ id: 1, context_tags: ['personal'] }],
    abandoned_handoffs: [{ id: 1, context_tags: ['personal'] }],
    documents: [
      { id: 1, to_review: 0, context_tags: ['personal'] },
      { id: 2, to_review: 3, context_tags: ['personal'] },
      { id: 3, to_review: 0, context_tags: ['work'] },
    ],
    decks: [
      { id: 10, to_review: 2, context_tags: ['personal'] },
      { id: 11, to_review: 0, context_tags: ['personal'] },
    ],
    project_alerts: [
      { id: 1, context_tags: ['work'] },
      { id: 2, context_tags: ['personal'] },
    ],
    pending_agent_invites: [{ id: 1, context_tags: ['personal'] }],
    gateway_proposals: [{ id: 1, context_tags: ['personal'] }],
    unapproved_repositories: [
      { machine: 'm', key: '/w', context_tags: ['work'] },
      { machine: 'm', key: '/p', context_tags: ['personal'] },
    ],
  };

  assert.equal(filterForYouByContext(raw, BOTH), raw);

  const filtered = filterForYouByContext(raw, WORK);
  // Anything awaiting a human gesture or security decision is NEVER hidden.
  assert.equal(filtered.questions.length, 1);
  assert.equal(filtered.permissions.length, 1);
  assert.equal(filtered.disconnections.length, 1);
  assert.equal(filtered.new_logins.length, 1);
  assert.equal(filtered.join_requests.length, 1);
  assert.equal(filtered.pending_agent_invites.length, 1);
  assert.equal(filtered.gateway_proposals.length, 1);
  assert.equal(filtered.unapproved_repositories.length, 2);

  // Documents and decks keep to_review > 0 even from hidden context, hide 0-to-review personal ones.
  assert.deepEqual(filtered.documents.map((d) => d.id), [2, 3]);
  assert.deepEqual(filtered.decks.map((d) => d.id), [10]);

  // Non-blocking lists drop personal-only items.
  assert.deepEqual(filtered.compactions.map((c) => c.id), [1]);
  assert.deepEqual(filtered.context_sessions.map((s) => s.session_id), [1]);
  assert.equal(filtered.abandoned_handoffs.length, 0);
  assert.deepEqual(filtered.project_alerts.map((a) => a.id), [1]);

  // Hidden badge-counted items: 1 deck (0 to_review) + 1 compaction + 1 handoff
  // + 1 project_alert = 4 hidden -> 10 - 4 = 6.
  assert.equal(filtered.badge, 6);
  assert.equal(forYouBadgeCount(filtered, filtered.questions.length), 6);
});

test('silent-sessions: filterSilentSessions hides other-context threads and sessions and recomputes count', () => {
  const payload = {
    threshold_min: 30,
    sessions: 4,
    threads: [
      {
        thread_id: 1,
        context_tags: ['work'],
        sessions: [
          { session_id: 11, context_tags: ['work'] },
          { session_id: 12, context_tags: ['personal'] },
        ],
      },
      {
        thread_id: 2,
        context_tags: ['personal'],
        sessions: [{ session_id: 21, context_tags: ['personal'] }],
      },
      {
        thread_id: 3,
        context_tags: [],
        sessions: [{ session_id: 31, context_tags: [] }],
      },
    ],
  };

  assert.equal(filterSilentSessions(payload, BOTH), payload);

  const workOnly = filterSilentSessions(payload, WORK);
  assert.deepEqual(workOnly.threads.map((t) => t.thread_id), [1, 3]);
  assert.deepEqual(workOnly.threads[0].sessions.map((s) => s.session_id), [11]);
  assert.equal(workOnly.sessions, 2);
});

test('all-documents: pruneDocumentFilters resets author/thread selection absent from scoped items', () => {
  const items = [
    { id: 1, author: 'alice', thread_id: 10, thread_subject: 'Work thread' },
  ];
  assert.deepEqual(
    pruneDocumentFilters({ vue: 'pour_moi', auteur: 'bob', fil: '20', periode: '7j', groupe: 'fil' }, items),
    { vue: 'pour_moi', auteur: '', fil: '', periode: '7j', groupe: 'fil' },
  );
  assert.deepEqual(
    pruneDocumentFilters({ vue: 'pour_moi', auteur: 'alice', fil: '10', periode: '', groupe: 'fil' }, items),
    { vue: 'pour_moi', auteur: 'alice', fil: '10', periode: '', groupe: 'fil' },
  );
});

test('repositories: repositoriesSummary matches server summary counts on scoped items', () => {
  const items = [
    { id: 1, mark: 'to_review', sheet: { title: 'A' }, current_version: 1, stale: true },
    { id: 2, mark: 'disputed', sheet: { title: 'B' }, current_version: 1, stale: false },
    { id: 3, mark: null, sheet: null, current_version: 0, stale: true },
  ];
  assert.deepEqual(repositoriesSummary(items), { total: 3, to_review: 1, stale: 1 });
});

test('usage: pruneUsageFilters drops repo/model chips absent after context filter switch', () => {
  const usage = {
    totals: { sessions: 2, open: 2, tokens: 300, requests: 2, input: 100, output: 200, cache_read: 0, cache_write: 0, engines: {} },
    repositories: [{ name: 'work-app', color: 1 }, { name: 'perso-app', color: 2 }],
    sessions: [
      { id: 1, open: true, repository: 'work-app', model: 'claude-sonnet-4-6', tokens: 200, requests: 1, context_tags: ['work'] },
      { id: 2, open: true, repository: 'perso-app', model: 'gemini-2.5-pro', tokens: 100, requests: 1, context_tags: ['personal'] },
    ],
  };
  const u = usageUnderContext(usage, WORK);
  const models = regroupModels(u.models);
  assert.deepEqual(
    pruneUsageFilters({ depot: 'perso-app', modele: 'gemini-2.5-pro', ouvertes: true }, u, models),
    { depot: null, modele: null, ouvertes: true },
  );
  assert.deepEqual(
    pruneUsageFilters({ depot: 'work-app', modele: 'claude-sonnet-4-6', ouvertes: true }, u, models),
    { depot: 'work-app', modele: 'claude-sonnet-4-6', ouvertes: true },
  );
});

test('machines: filterMachinesByContext keeps human-needing sessions & unapproved repos, hides other-context ones', () => {
  const claimed = new Map([
    ['host-a|/work', { id: 1, context_tags: ['work'] }],
    ['host-a|/perso-ok', { id: 2, context_tags: ['personal'] }],
    ['host-a|/perso-wait', { id: 3, context_tags: ['personal'] }],
    ['host-a|/dual', { id: 4, context_tags: ['personal', 'work'] }],
  ]);
  const machines = [{
    machine: 'host-a',
    mine: true,
    connector: { alive: true },
    sessions: [
      { session_id: 1, state: 'listening', context_tags: ['work'] },
      { session_id: 2, state: 'listening', context_tags: ['personal'] },                      // hidden
      { session_id: 3, state: 'listening', context_tags: [] },                                // untagged: kept
      { session_id: 4, state: 'listening', context_tags: ['personal'] },                      // waitingIds: kept
      { session_id: 5, state: 'unreachable', context_tags: ['personal'] },                    // unreachable: kept
      { session_id: 6, state: 'unreachable', push_paused_at: '2026-12-08T10:00:00Z', context_tags: ['personal'] }, // paused: hidden
    ],
    repositories: [
      { key: '/work', name: 'work', declared: true, checked: true, ignored: false },
      { key: '/perso-ok', name: 'perso-ok', declared: true, checked: true, ignored: false },     // approved personal: hidden
      { key: '/perso-wait', name: 'perso-wait', declared: true, checked: false, ignored: false }, // awaits approval: kept
      { key: '/dual', name: 'dual', declared: true, checked: true, ignored: false },
      { key: '/sheetless', name: 'sheetless', declared: true, checked: false, ignored: false },
    ],
  }];

  const unfiltered = filterMachinesByContext(machines, claimed, BOTH);
  assert.equal(unfiltered.hiddenSessions, 0);
  assert.equal(unfiltered.hiddenRepos, 0);
  assert.equal(unfiltered.machines, machines);

  const work = filterMachinesByContext(machines, claimed, WORK, new Set([4]));
  assert.equal(work.hiddenSessions, 2);
  assert.equal(work.hiddenRepos, 1);
  assert.deepEqual(work.machines[0].sessions.map((s) => s.session_id), [1, 3, 4, 5]);
  assert.deepEqual(work.machines[0].repositories.map((r) => r.key), ['/work', '/perso-wait', '/dual', '/sheetless']);

  // Pending actions on raw machines never drop detected repositories of any context.
  const pending = pendingActions(machines, new Map(), null);
  assert.deepEqual(pending.map((p) => p.key), ['/perso-wait', '/sheetless']);

  setAppLanguage('fr');
  assert.equal(
    formatHiddenMachinesNote(work.hiddenSessions, work.hiddenRepos, WORK, 'fr'),
    ' · 2 sessions masquées, 1 projet masqué (filtre Pro)',
  );
  setAppLanguage('en');
  assert.equal(
    formatHiddenMachinesNote(2, 0, PERSONAL, 'en'),
    ' · 2 sessions hidden (Personal filter)',
  );
  setAppLanguage('fr');
  assert.equal(formatHiddenMachinesNote(0, 0, WORK, 'fr'), '');
});

test('participant-picker: filterOffersByContext, repoIndex objects, and filterCandidatePayloadByContext', () => {
  const offers = [{
    machine: 'host-a',
    tool: 'claude-code',
    repositories: [
      { name: 'work-app', path: '/srv/work-app', context_tags: ['work'] },
      { name: 'perso-app', path: '/srv/perso-app', context_tags: ['personal'] },
      { name: 'dual-app', path: '/srv/dual-app', context_tags: ['personal', 'work'] },
      { name: 'plain-app', path: '/srv/plain-app', context_tags: [] },
    ],
  }];

  // repoIndex supports object items in `repositories` even without `repository_details`.
  const allIdx = repoIndex(offers);
  assert.deepEqual(allIdx.depots.map((d) => d.nom), ['dual-app', 'perso-app', 'plain-app', 'work-app']);

  const workOffers = filterOffersByContext(offers, WORK);
  assert.deepEqual(repoIndex(workOffers).depots.map((d) => d.nom), ['dual-app', 'plain-app', 'work-app']);

  // Explicit keepRepo preserves an inherited/prefilled repository even under opposing filter.
  const withKeep = filterOffersByContext(offers, WORK, 'perso-app');
  assert.deepEqual(repoIndex(withKeep).depots.map((d) => d.nom), ['dual-app', 'perso-app', 'plain-app', 'work-app']);

  // Candidate payload filtering hides opposing sessions and idle agents, keeps humans & untagged.
  const cands = {
    sessions: [
      { session_id: 1, context_tags: ['work'] },
      { session_id: 2, context_tags: ['personal'] },
      { session_id: 3, context_tags: [] },
    ],
    agents: [
      { name: 'a-work', agent_type: 'claude-code', context_tags: ['work'] },
      { name: 'a-perso', agent_type: 'claude-code', context_tags: ['personal'] },
      { name: 'operator', agent_type: 'human', context_tags: ['personal'] },
    ],
  };
  const filteredCands = filterCandidatePayloadByContext(cands, WORK);
  assert.deepEqual(filteredCands.sessions.map((s) => s.session_id), [1, 3]);
  assert.deepEqual(filteredCands.agents.map((a) => a.name), ['a-work', 'operator']);
});
