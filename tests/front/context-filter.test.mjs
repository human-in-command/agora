// Tests of the Work / Personal context filter (pure logic, no DOM).
// COMMAND: node --test tests/front/context-filter.test.mjs
import test from 'node:test';
import assert from 'node:assert/strict';
import {
  STORAGE_KEY, defaultFilter, normalizeFilter, loadFilter, saveFilter, nextFilterFromStorage, contextMode, otherContextMode, filterForMode, modeChoices, MODES, contextTagLabel,
  matchesContextFilter, filterByContext, nextTags, tagPills, contextLabels, cleanTags, isFiltering,
  threadAwaitsHuman, threadVisible, filterThreads, hiddenContextNote, filterDocuments, filterAppliesTo,
  filterSessions, withContextParam,
} from '../../web/js/context-filter-pure.js';

const memory = (init = {}) => {
  const m = { ...init };
  return { getItem: (k) => (k in m ? m[k] : null), setItem: (k, v) => { m[k] = String(v); }, m };
};

test('default: both on, shows everything', () => {
  assert.deepEqual(defaultFilter(), { work: true, personal: true });
  for (const tags of [[], ['work'], ['personal'], ['work', 'personal']]) {
    assert.equal(matchesContextFilter(tags, defaultFilter()), true);
  }
  assert.equal(isFiltering(defaultFilter()), false);
});

test('work only hides personal-only items, keeps work, dual and untagged', () => {
  const f = { work: true, personal: false };
  assert.equal(matchesContextFilter(['personal'], f), false);
  assert.equal(matchesContextFilter(['work'], f), true);
  assert.equal(matchesContextFilter(['work', 'personal'], f), true);
  assert.equal(matchesContextFilter([], f), true);
  assert.equal(matchesContextFilter(undefined, f), true);
});

test('personal only hides work-only items, keeps personal, dual and untagged', () => {
  const f = { work: false, personal: true };
  assert.equal(matchesContextFilter(['work'], f), false);
  assert.equal(matchesContextFilter(['personal'], f), true);
  assert.equal(matchesContextFilter(['personal', 'work'], f), true);
  assert.equal(matchesContextFilter([], f), true);
});

test('contextMode reads the three modes; invalid states fall back to both', () => {
  assert.equal(contextMode({ work: true, personal: true }), 'both');
  assert.equal(contextMode({ work: true, personal: false }), 'work');
  assert.equal(contextMode({ work: false, personal: true }), 'personal');
  assert.equal(contextMode({ work: false, personal: false }), 'both');
  assert.equal(contextMode(null), 'both');
  assert.equal(otherContextMode(filterForMode('work')), 'personal');
  assert.equal(otherContextMode(filterForMode('personal')), 'work');
  assert.equal(otherContextMode(filterForMode('both')), null);
});

test('filterForMode keeps the stored {work, personal} format and round-trips', () => {
  assert.deepEqual(filterForMode('both'), { work: true, personal: true });
  assert.deepEqual(filterForMode('work'), { work: true, personal: false });
  assert.deepEqual(filterForMode('personal'), { work: false, personal: true });
  assert.deepEqual(filterForMode('other'), defaultFilter());
  for (const m of MODES) assert.equal(contextMode(filterForMode(m)), m);
  const s = memory();
  saveFilter(s, filterForMode('personal'));
  assert.equal(contextMode(loadFilter(s)), 'personal');
});

test('modeChoices: three exclusive choices in menu order, current one marked', () => {
  const c = modeChoices({ work: true, personal: false }, 'fr');
  assert.deepEqual(c.map((x) => x.mode), ['both', 'work', 'personal']);
  assert.deepEqual(c.map((x) => x.label), ['Tous', 'Pro', 'Perso']);
  assert.deepEqual(c.map((x) => x.on), [false, true, false]);
  assert.deepEqual(modeChoices(defaultFilter(), 'en').map((x) => x.label), ['All', 'Work', 'Personal']);
});

test('normalizeFilter repairs invalid state', () => {
  assert.deepEqual(normalizeFilter(null), defaultFilter());
  assert.deepEqual(normalizeFilter({ work: false, personal: false }), defaultFilter());
  assert.deepEqual(normalizeFilter({ work: false }), { work: false, personal: true });
});

test('load and save round-trip under agora.context_filter', () => {
  assert.equal(STORAGE_KEY, 'agora.context_filter');
  const s = memory();
  assert.deepEqual(loadFilter(s), defaultFilter());
  assert.equal(saveFilter(s, { work: true, personal: false }), true);
  assert.deepEqual(JSON.parse(s.m[STORAGE_KEY]), { work: true, personal: false });
  assert.deepEqual(loadFilter(s), { work: true, personal: false });
  assert.deepEqual(loadFilter(memory({ [STORAGE_KEY]: '{bad' })), defaultFilter());
  assert.equal(saveFilter({ setItem() { throw new Error('quota'); } }, defaultFilter()), false);
  assert.deepEqual(loadFilter(null), defaultFilter());
});

test('filterByContext on lists', () => {
  const items = [{ id: 1, context_tags: ['work'] }, { id: 2, context_tags: ['personal'] },
    { id: 3, context_tags: ['personal', 'work'] }, { id: 4, context_tags: [] }, { id: 5 }];
  assert.equal(filterByContext(items, defaultFilter()).length, 5);
  assert.deepEqual(filterByContext(items, { work: true, personal: false }).map((i) => i.id), [1, 3, 4, 5]);
  assert.deepEqual(filterByContext(items, { work: false, personal: true }).map((i) => i.id), [2, 3, 4, 5]);
  assert.deepEqual(filterByContext(null, { work: true, personal: false }), []);
});

test('nextTags toggles one tag, sorted and deduplicated', () => {
  assert.deepEqual(nextTags([], 'work'), ['work']);
  assert.deepEqual(nextTags(['work'], 'personal'), ['work', 'personal']);
  assert.deepEqual(nextTags(['work', 'personal'], 'work'), ['personal']);
  assert.deepEqual(nextTags(['work'], 'work'), []);
  assert.deepEqual(nextTags(['work'], 'bogus'), ['work']);
  assert.deepEqual(cleanTags(['x', 'personal', 'personal']), ['personal']);
});

test('labels: Pro / Perso in French, Work / Personal in English', () => {
  assert.deepEqual(tagPills(['work'], 'fr').map((p) => [p.tag, p.on, p.label]),
    [['work', true, 'Pro'], ['personal', false, 'Perso']]);
  assert.deepEqual(tagPills([], 'en').map((p) => p.label), ['Work', 'Personal']);
  assert.equal(contextLabels('en').work, 'Work');
  assert.equal(contextLabels('fr').personal, 'Perso');
  assert.equal(contextLabels('en').team_tag_group, 'Team context');
  assert.equal(contextLabels('fr').team_tag_group, 'Contexte de l’équipe');
});

test('nextFilterFromStorage syncs across tabs on STORAGE_KEY or clear, ignores other keys', () => {
  const s = memory({ [STORAGE_KEY]: JSON.stringify({ work: true, personal: false }) });
  assert.deepEqual(nextFilterFromStorage(defaultFilter(), s, 'agora.theme'), {
    changed: false,
    filter: defaultFilter(),
  });
  assert.deepEqual(nextFilterFromStorage(defaultFilter(), s, STORAGE_KEY), {
    changed: true,
    filter: { work: true, personal: false },
  });
  assert.deepEqual(nextFilterFromStorage({ work: true, personal: false }, s, STORAGE_KEY), {
    changed: false,
    filter: { work: true, personal: false },
  });
  const empty = memory();
  assert.deepEqual(nextFilterFromStorage({ work: true, personal: false }, empty, null), {
    changed: true,
    filter: defaultFilter(),
  });
});

test('contextTagLabel: Pro, Perso, Tous (Work, Personal, All), or nothing when untagged', () => {
  assert.equal(contextTagLabel(['work'], 'fr'), 'Pro');
  assert.equal(contextTagLabel(['personal'], 'fr'), 'Perso');
  assert.equal(contextTagLabel(['personal', 'work'], 'fr'), 'Tous');
  assert.equal(contextTagLabel(['work', 'personal'], 'en'), 'All');
  assert.equal(contextTagLabel([], 'fr'), null);
  assert.equal(contextTagLabel(undefined, 'fr'), null);
  assert.equal(contextTagLabel(['other'], 'fr'), null);
});

test('threads: personal-only hidden in Work mode, work, dual, untagged and project-less kept', () => {
  const work = filterForMode('work');
  assert.equal(threadVisible({ id: 1, context_tags: ['personal'] }, work), false);
  assert.equal(threadVisible({ id: 2, context_tags: ['work'] }, work), true);
  assert.equal(threadVisible({ id: 3, context_tags: ['personal', 'work'] }, work), true);
  assert.equal(threadVisible({ id: 4, context_tags: [] }, work), true);
  assert.equal(threadVisible({ id: 5 }, work), true);
  assert.equal(threadVisible({ id: 6, context_tags: ['work'] }, filterForMode('personal')), false);
  assert.equal(threadVisible({ id: 7, context_tags: ['personal'] }, filterForMode('both')), true);
  assert.equal(threadVisible(null, work), false);
});

test('threads: other-context threads are hidden even when awaiting the human or wake-up', () => {
  const work = filterForMode('work');
  assert.equal(threadVisible({ id: 1, context_tags: ['personal'], awaits_me: true }, work), false);
  assert.equal(threadVisible({ id: 2, context_tags: ['personal'], my_wakeup: true }, work), false);
  assert.equal(threadVisible({ id: 3, context_tags: [], awaits_me: true }, work), true);
  assert.equal(threadAwaitsHuman({ awaits_me: true }), true);
  assert.equal(threadAwaitsHuman({ my_wakeup: true }), true);
  assert.equal(threadAwaitsHuman({ awaits_me: false, my_wakeup: false }), false);
  assert.equal(threadAwaitsHuman(undefined), false);
});

test('threads: the thread open on screen stays, by id or For you thread_id', () => {
  const work = filterForMode('work');
  assert.equal(threadVisible({ id: 42, context_tags: ['personal'] }, work, 42), true);
  assert.equal(threadVisible({ id: 42, context_tags: ['personal'] }, work, '42'), true);
  assert.equal(threadVisible({ thread_id: 42, context_tags: ['personal'] }, work, 42), true);
  assert.equal(threadVisible({ thread_id: 43, context_tags: ['personal'] }, work, 42), false);
});

test('filterThreads keeps the order and counts all hidden other-context threads', () => {
  const list = [
    { id: 1, context_tags: ['personal'] },
    { id: 2, context_tags: ['work'] },
    { id: 3, context_tags: ['personal'], awaits_me: true },
    { id: 4, context_tags: ['personal'] },
  ];
  const r = filterThreads(list, filterForMode('work'));
  assert.deepEqual(r.shown.map((t) => t.id), [2]);
  assert.equal(r.hidden, 3);
  const all = filterThreads(list, filterForMode('both'));
  assert.equal(all.shown, list);
  assert.equal(all.hidden, 0);
  assert.deepEqual(filterThreads(null, filterForMode('work')), { shown: [], hidden: 0 });
});

test('hiddenContextNote: empty when nothing hidden, names the active mode otherwise', () => {
  const tn = (k, n, v) => `${k}:${n}:${v.mode}`;
  assert.equal(hiddenContextNote(0, filterForMode('work'), tn, 'fr'), '');
  assert.equal(hiddenContextNote(3, filterForMode('work'), tn, 'fr'), ' · threads.context_hidden:3:Pro');
  assert.equal(hiddenContextNote(1, filterForMode('personal'), tn, 'en'), ' · threads.context_hidden:1:Personal');
  assert.equal(
    hiddenContextNote(2, filterForMode('work'), tn, 'fr', { partial: true }),
    ' · threads.context_hidden_at_least:2:Pro',
  );
});

test('filterDocuments: other side hidden including to_review items, untagged kept', () => {
  const docs = [
    { id: 1, context_tags: ['work'] },
    { id: 2, context_tags: ['personal'] },
    { id: 3, context_tags: [] },
    { id: 4, context_tags: ['personal'], to_review: 2 },
    { id: 5 },
  ];
  const r = filterDocuments(docs, filterForMode('work'));
  assert.deepEqual(r.shown.map((d) => d.id), [1, 3, 5]);
  assert.equal(r.hidden, 2);
  assert.equal(filterDocuments(docs, filterForMode('both')).hidden, 0);
  assert.deepEqual(filterDocuments(undefined, filterForMode('work')), { shown: [], hidden: 0 });
});

test('filterAppliesTo: the selector shows only on the screens it filters', () => {
  for (const v of ['pourtoi', 'threads', 'depots', 'documents', 'reseau', 'sessions', 'consommation', 'personnes', 'postes']) {
    assert.equal(filterAppliesTo(v), true, v);
  }
  for (const v of ['usage', 'abonnements', 'admin', '']) {
    assert.equal(filterAppliesTo(v), false, v);
  }
});

test('filterSessions: other side hidden including waiting, blocked and unreachable sessions', () => {
  const live = { state: 'listening' };
  const list = [
    { id: 1, ...live, context_tags: ['work'] },
    { id: 2, ...live, context_tags: ['personal'] },
    { id: 3, ...live, context_tags: [] },                                  // no project / untagged
    { id: 4, ...live, context_tags: ['personal', 'work'] },
    { id: 5, ...live, context_tags: ['personal'] },                        // waits for a permission
    { id: 6, ...live, context_tags: ['personal'], delivery_blocked: { reason: 'x' } },
    { id: 7, state: 'unreachable', context_tags: ['personal'] },          // error state
    { id: 8, state: 'unreachable', context_tags: ['personal'], ended_at: '2026-12-01T00:00:00Z' },
    { id: 9, state: 'unreachable', paused: true, context_tags: ['personal'] },
  ];
  const r = filterSessions(list, filterForMode('work'));
  assert.deepEqual(r.shown.map((s) => s.id), [1, 3, 4]);
  assert.equal(r.hidden, 6);
  const all = filterSessions(list, filterForMode('both'));
  assert.equal(all.shown, list);
  assert.equal(all.hidden, 0);
  assert.deepEqual(filterSessions(null, filterForMode('work')), { shown: [], hidden: 0 });
});

test('withContextParam: API reads carry the filter, nothing else changes', () => {
  const work = filterForMode('work');
  const personal = filterForMode('personal');
  assert.equal(withContextParam('/api/v3/threads?state=open', work), '/api/v3/threads?state=open&context=work');
  assert.equal(withContextParam('/api/v3/ui/documents', personal), '/api/v3/ui/documents?context=personal');
  assert.equal(withContextParam('/api/v3/threads', defaultFilter()), '/api/v3/threads', 'All: no parameter');
  assert.equal(withContextParam('/static/js/app.js', work), '/static/js/app.js', 'outside the API');
  assert.equal(withContextParam('/api/v3/threads?context=personal', work), '/api/v3/threads?context=personal',
    'an explicit context is kept');
});
