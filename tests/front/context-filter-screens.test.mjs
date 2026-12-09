// Pure unit tests for Work / Personal context filtering across the remaining screens,
// the top Activity bar, and the Participant Picker modals (PR 3, agora#43).
// COMMAND: node --test tests/front/context-filter-screens.test.mjs
import test from 'node:test';
import assert from 'node:assert/strict';
import { filterForMode } from '../../web/js/context-filter-pure.js';
import { topSummary } from '../../web/js/activity-pure.js';
import { pruneDocumentFilters } from '../../web/js/all-documents-pure.js';
import { repositoriesSummary } from '../../web/js/repositories-pure.js';
import { pruneUsageFilters, regroupModels } from '../../web/js/usage-pure.js';
import { filterOffersByContext, repoIndex } from '../../web/js/machines-pure.js';

const NOW = Date.parse('2026-12-08T12:00:00Z');
const WORK = filterForMode('work');

test('activity: topSummary splits working and waiting sessions as served', () => {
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

  const unfiltered = topSummary(payload, NOW);
  assert.deepEqual(unfiltered.travail.map((s) => s.id).sort(), [1, 2]);
  assert.deepEqual(unfiltered.attend.map((s) => s.id).sort(), [3, 4, 5]);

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
  // The Work read, as the server serves it (the personal row is absent).
  const u = {
    totals: { sessions: 1, open: 1, tokens: 200, requests: 1, input: 100, output: 100, cache_read: 0, cache_write: 0, engines: {} },
    repositories: [{ name: 'work-app', color: 1, sessions: 1, tokens: 200, requests: 1 }],
    models: [{ name: 'claude-sonnet-4-6', color: null, sessions: 1, tokens: 200, requests: 1 }],
    sessions: [
      { id: 1, open: true, repository: 'work-app', model: 'claude-sonnet-4-6', tokens: 200, requests: 1, context_tags: ['work'] },
    ],
  };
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

test('participant-picker: filterOffersByContext and repoIndex objects', () => {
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
});
