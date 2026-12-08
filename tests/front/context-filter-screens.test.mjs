// Pure unit tests for Work / Personal context filtering across the remaining screens,
// the top Activity bar, and the Participant Picker modals (PR 3, agora#43).
// COMMAND: node --test tests/front/context-filter-screens.test.mjs
import test from 'node:test';
import assert from 'node:assert/strict';
import { filterForMode } from '../../web/js/context-filter-pure.js';
import { filterActivityData, topSummary } from '../../web/js/activity-pure.js';
import { filterForYouByContext, filterSilentSessions, forYouBadgeCount, forYouBadgeView, forYouParts, hiddenPendingLabel } from '../../web/js/for-you-pure.js';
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

test('activity: filterActivityData and topSummary hide other-context sessions including waiting ones', () => {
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

  // Work mode hides all personal-only sessions (working 2 AND waiting 5), keeps work, dual and untagged.
  const workSum = topSummary(payload, NOW, WORK);
  assert.deepEqual(workSum.travail.map((s) => s.id), [1]);
  assert.deepEqual(workSum.attend.map((s) => s.id).sort(), [3, 4]);

  // Personal mode hides work-only session 1, brings personal working 2 and waiting 5 back.
  const persoSum = topSummary(payload, NOW, PERSONAL);
  assert.deepEqual(persoSum.travail.map((s) => s.id), [2]);
  assert.deepEqual(persoSum.attend.map((s) => s.id).sort(), [3, 4, 5]);

  // Mode both returns the original object untouched.
  assert.equal(filterActivityData(payload, BOTH), payload);
});

test('for-you: filterForYouByContext hides all other-context pending items, keeps security alerts, computes guardrail', () => {
  const raw = {
    badge: 15,
    questions: [
      { request_id: 1, thread_id: 100, context_tags: ['personal'] },
      { request_id: 2, thread_id: 200, context_tags: ['work'] },
    ],
    threads: [
      { thread_id: 100, awaits_me: true, my_wakeup: false, context_tags: ['personal'] }, // already counted via question 1
      { thread_id: 101, awaits_me: true, my_wakeup: false, context_tags: ['personal'] }, // hidden awaiting thread (+1)
      { thread_id: 102, awaits_me: false, my_wakeup: true, context_tags: ['personal'] }, // hidden wakeup thread (+1)
      { thread_id: 103, awaits_me: false, my_wakeup: false, context_tags: ['personal'] }, // non-waiting hidden thread
      { thread_id: 200, awaits_me: true, my_wakeup: false, context_tags: ['work'] },
      { thread_id: 201, awaits_me: false, my_wakeup: true, context_tags: [] },
    ],
    permissions: [{ id: 10, context_tags: ['personal'] }],
    disconnections: [{ id: 20 }],
    new_logins: [{ id: 30 }],
    enrollments: [{ user_code: 'ABCD' }],
    factor_changes: [{ id: 40 }],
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
      { id: 2, to_review: 3, context_tags: ['personal'] }, // hidden to_review doc (+1, not in badge)
      { id: 10, to_review: 2, context_tags: ['personal'] }, // same id as hidden deck 10 (deduplicated)
      { id: 3, to_review: 0, context_tags: ['work'] },
      { id: 4, to_review: 0, context_tags: [] },
    ],
    decks: [
      { id: 10, to_review: 2, context_tags: ['personal'] },
      { id: 11, to_review: 2, context_tags: ['work'] },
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
      { machine: 'm', key: '/u', context_tags: [] },
    ],
  };

  assert.equal(filterForYouByContext(raw, BOTH), raw);

  const filtered = filterForYouByContext(raw, WORK);
  // Security & disconnection alerts are NEVER hidden.
  assert.equal(filtered.disconnections.length, 1);
  assert.equal(filtered.new_logins.length, 1);
  assert.equal(filtered.enrollments.length, 1);
  assert.equal(filtered.factor_changes.length, 1);

  // Every other-context pending item is hidden under Work mode; work & untagged stay.
  assert.deepEqual(filtered.questions.map((q) => q.request_id), [2]);
  assert.equal(filtered.permissions.length, 0);
  assert.equal(filtered.join_requests.length, 0);
  assert.equal(filtered.pending_agent_invites.length, 0);
  assert.equal(filtered.gateway_proposals.length, 0);
  assert.deepEqual(filtered.unapproved_repositories.map((r) => r.key), ['/w', '/u']);
  assert.deepEqual(filtered.decks.map((d) => d.id), [11]);
  assert.deepEqual(filtered.documents.map((d) => d.id), [3, 4]);
  assert.deepEqual(filtered.compactions.map((c) => c.id), [1]);
  assert.deepEqual(filtered.context_sessions.map((s) => s.session_id), [1]);
  assert.equal(filtered.abandoned_handoffs.length, 0);
  assert.deepEqual(filtered.project_alerts.map((a) => a.id), [1]);

  assert.deepEqual(filtered.threads.map((t) => t.thread_id), [200, 201]);
  assert.equal(filtered.threads_hidden, 4);

  // Hidden server-badge items: 1 question + 1 permission + 1 join_request + 1 invite
  // + 1 gateway + 1 unapproved_repo + 1 deck + 1 compaction + 1 handoff + 1 project_alert = 10.
  // Extra hidden pending items (not in server badge): 2 awaiting/wakeup threads (thread 100
  // deduplicated with hidden question 1) + 1 to_review document (doc 10 deduplicated with deck 10).
  assert.equal(filtered.hidden_pending, 13);
  assert.equal(filtered.badge, 5);
  assert.equal(forYouBadgeCount(filtered, filtered.questions.length), 5);

  // Server counts unapproved_repositories in badge (handlers_ui.go): 3 visible work questions +
  // 2 hidden personal unapproved repos arrive with badge=5 and display as "3 +2".
  const repoMix = filterForYouByContext({
    badge: 5,
    questions: [
      { request_id: 1, thread_id: 1, context_tags: ['work'] },
      { request_id: 2, thread_id: 2, context_tags: ['work'] },
      { request_id: 3, thread_id: 3, context_tags: ['work'] },
    ],
    unapproved_repositories: [
      { machine: 'm', key: '/p1', context_tags: ['personal'] },
      { machine: 'm', key: '/p2', context_tags: ['personal'] },
    ],
  }, WORK);
  assert.equal(repoMix.badge, 3);
  assert.equal(repoMix.hidden_pending, 2);
  assert.equal(forYouBadgeView(forYouBadgeCount(repoMix, repoMix.questions.length), repoMix.hidden_pending, WORK, 'fr').text, '3 +2');

  // forYouParts tracks hidden_pending so header guardrail redraws when other-context items arrive.
  assert.notEqual(
    forYouParts({ ...filtered, hidden_pending: 0 }, new Set()).haut,
    forYouParts({ ...filtered, hidden_pending: 2 }, new Set()).haut,
  );
});

test('for-you guardrail: hiddenPendingLabel and forYouBadgeView signpost hidden waiting items in FR and EN', () => {
  setAppLanguage('fr');
  assert.equal(hiddenPendingLabel(0, WORK, 'fr'), '');
  assert.equal(hiddenPendingLabel(2, BOTH, 'fr'), '');
  assert.equal(hiddenPendingLabel(2, WORK, 'fr'), '2 en attente dans Perso');
  assert.equal(hiddenPendingLabel(1, PERSONAL, 'fr'), '1 en attente dans Pro');

  // Visible 0, hidden 0 -> badge hidden.
  assert.deepEqual(forYouBadgeView(0, 0, WORK, 'fr'), {
    visible: false, text: '0', muted: false, title: '', ariaLabel: '', docTitle: 'Agora',
  });
  // Visible 0, hidden 2 -> muted "+2" badge with full guardrail tooltip and docTitle.
  assert.deepEqual(forYouBadgeView(0, 2, WORK, 'fr'), {
    visible: true, text: '+2', muted: true,
    title: '2 en attente dans Perso', ariaLabel: '2 en attente dans Perso',
    docTitle: '(2 en attente dans Perso) — Agora',
  });
  // Visible 3, hidden 2 -> "3 +2" active badge with full tooltip.
  const bothVisAndHid = forYouBadgeView(3, 2, WORK, 'fr');
  assert.equal(bothVisAndHid.visible, true);
  assert.equal(bothVisAndHid.muted, false);
  assert.equal(bothVisAndHid.text, '3 +2');
  assert.equal(bothVisAndHid.title, '3 · 2 en attente dans Perso');

  setAppLanguage('en');
  assert.equal(hiddenPendingLabel(2, WORK, 'en'), '2 waiting in Personal');
  assert.equal(hiddenPendingLabel(1, PERSONAL, 'en'), '1 waiting in Work');
  setAppLanguage('fr');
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

test('machines: filterMachinesByContext hides other-context sessions & pending repos while keeping untagged and enrollments', () => {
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
      { session_id: 4, state: 'listening', waiting: 'perm', context_tags: ['personal'] },     // waiting personal: hidden
      { session_id: 5, state: 'unreachable', context_tags: ['personal'] },                    // unreachable personal: hidden
    ],
    repositories: [
      { key: '/work', name: 'work', declared: true, checked: false, ignored: false },
      { key: '/perso-ok', name: 'perso-ok', declared: true, checked: true, ignored: false },     // approved personal: hidden
      { key: '/perso-wait', name: 'perso-wait', declared: true, checked: false, ignored: false }, // pending personal: hidden
      { key: '/dual', name: 'dual', declared: true, checked: true, ignored: false },
      { key: '/sheetless', name: 'sheetless', declared: true, checked: false, ignored: false },
    ],
  }];
  const enrollments = { pending: { items: [{ user_code: 'ENRL-1', machine: 'new-host' }] } };

  const unfiltered = filterMachinesByContext(machines, claimed, BOTH);
  assert.equal(unfiltered.hiddenSessions, 0);
  assert.equal(unfiltered.hiddenRepos, 0);
  assert.equal(unfiltered.machines, machines);

  const work = filterMachinesByContext(machines, claimed, WORK);
  assert.equal(work.hiddenSessions, 3);
  assert.equal(work.hiddenRepos, 2);
  assert.deepEqual(work.machines[0].sessions.map((s) => s.session_id), [1, 3]);
  assert.deepEqual(work.machines[0].repositories.map((r) => r.key), ['/work', '/dual', '/sheetless']);

  // Pending actions on filtered machines hide personal pending repo while keeping enrollments,
  // work repos, and untagged/sheetless repos.
  const pending = pendingActions(work.machines, new Map(), enrollments);
  assert.deepEqual(pending.map((p) => p.key), ['ENRL-1', '/sheetless', '/work']);

  setAppLanguage('fr');
  assert.equal(
    formatHiddenMachinesNote(work.hiddenSessions, work.hiddenRepos, WORK, 'fr'),
    ' · 3 sessions masquées, 2 projets masqués (filtre Pro)',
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
