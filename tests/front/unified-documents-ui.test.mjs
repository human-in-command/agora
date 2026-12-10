// Pure unit tests for unified documents & files frontend logic:
// - 90-second human carrier + text message merging
// - Standalone carrier capsule detection
// - Document `action === "ready"` event classification, round > 1 badge, draft file-pill hiding
// - Viewer default (G/R/E) and custom (1-4) choice keyboard shortcut mapping
// - Document view filters (draft & agent-note default exclusion, progress bar, round badge)
// - Multi-round review tabs

import test from 'node:test';
import assert from 'node:assert/strict';

import {
  CARRIER_MERGE_WINDOW_MS,
  messageFiles,
  isCarrierMessage,
  isDeckCarrierBubble,
  canMergeCarrierIntoText,
  groupHumanCarriers,
  isStandaloneCarrier,
} from '../../web/js/attachments-pure.js';
import {
  classifyEvent,
  eventRendering,
  isDraftFilePill,
} from '../../web/js/events-pure.js';
import {
  isDefaultChoiceSet,
  viewerChoiceShortcut,
  viewerKeyStroke,
} from '../../web/js/viewer-pure.js';
import {
  DOC_FILTERS,
  CONTENT_TYPES,
  docProgress,
  docRound,
  docPreviewAttachmentIds,
  docExcerpt,
  matchesContentType,
  filterByDocPill,
  filterBy,
} from '../../web/js/all-documents-pure.js';
import {
  deckRoundTabs,
  isDeckLine,
} from '../../web/js/decks-pure.js';

const HUMAN = { handle: 'operator@agora', agent_type: 'human' };
const AGENT = { handle: 'worker-claude@host', agent_type: 'agent' };

function makeHumanCarrier(id, iso, file, extra = {}) {
  return {
    id,
    kind: 'message',
    author: HUMAN,
    content: '',
    carrier: true,
    files: [
      {
        id: file.id || id * 10,
        name: file.name || 'capture.png',
        content_type: file.content_type || 'image/png',
        size_bytes: file.size_bytes || 42000,
        archived: false,
      },
    ],
    created_at: iso,
    ...extra,
  };
}

function makeTextMsg(id, iso, content, author = HUMAN, extra = {}) {
  return {
    id,
    kind: 'message',
    author,
    content,
    carrier: false,
    files: [],
    created_at: iso,
    ...extra,
  };
}

test('human carrier followed within 90s by same-author text merges into one bubble', () => {
  assert.equal(CARRIER_MERGE_WINDOW_MS, 90_000);
  const c1 = makeHumanCarrier(10, '2026-12-03T10:00:00Z', { id: 100, name: 'shot.png' });
  const t1 = makeTextMsg(11, '2026-12-03T10:01:25Z', 'Look at this alignment bug');

  assert.equal(canMergeCarrierIntoText(c1, t1), true);
  const grouped = groupHumanCarriers([c1, t1]);
  assert.equal(grouped.length, 1);
  assert.equal(grouped[0].id, 11);
  assert.equal(grouped[0].content, 'Look at this alignment bug');
  assert.equal(messageFiles(grouped[0]).length, 1);
  assert.equal(messageFiles(grouped[0])[0].id, 100);
  assert.equal(messageFiles(grouped[0])[0].name, 'shot.png');
  assert.equal(messageFiles(grouped[0])[0].type, 'image/png');
  assert.equal(messageFiles(grouped[0])[0].size, 42000);
});

test('multiple consecutive human carriers within 90s merge into the following text bubble', () => {
  const c1 = makeHumanCarrier(20, '2026-12-03T10:00:00Z', { id: 201, name: 'a.png' });
  const c2 = makeHumanCarrier(21, '2026-12-03T10:00:15Z', { id: 202, name: 'b.png' });
  const t1 = makeTextMsg(22, '2026-12-03T10:01:00Z', 'Two screenshots here');

  const grouped = groupHumanCarriers([c1, c2, t1]);
  assert.equal(grouped.length, 1);
  assert.equal(grouped[0].id, 22);
  assert.deepEqual(messageFiles(grouped[0]).map((f) => f.id), [201, 202]);
});

test('human carrier does not merge beyond 90s or across different authors; stays standalone capsule', () => {
  const cLate = makeHumanCarrier(30, '2026-12-03T10:00:00Z', { id: 301, name: 'late.png' });
  const tLate = makeTextMsg(31, '2026-12-03T10:01:31Z', 'Too late to merge');
  assert.equal(canMergeCarrierIntoText(cLate, tLate), false);

  const groupedLate = groupHumanCarriers([cLate, tLate]);
  assert.equal(groupedLate.length, 2);
  assert.equal(isStandaloneCarrier(groupedLate[0]), true);
  assert.equal(isStandaloneCarrier(groupedLate[1]), false);

  const cDiff = makeHumanCarrier(40, '2026-12-03T10:00:00Z', { id: 401, name: 'other.png' });
  const tAgent = makeTextMsg(41, '2026-12-03T10:00:10Z', 'Agent reply', AGENT);
  assert.equal(canMergeCarrierIntoText(cDiff, tAgent), false);
  const groupedDiff = groupHumanCarriers([cDiff, tAgent]);
  assert.equal(groupedDiff.length, 2);
  assert.equal(isStandaloneCarrier(groupedDiff[0]), true);
});

test('standalone carrier detection respects deck carrier hiding and non-carrier messages', () => {
  const solo = makeHumanCarrier(50, '2026-12-03T10:00:00Z', { id: 501, name: 'solo.png' });
  assert.equal(isCarrierMessage(solo), true);
  assert.equal(isStandaloneCarrier(solo), true);

  const deckCarrier = {
    id: 51,
    kind: 'message',
    author: AGENT,
    content: '1 attachment: slide.png (1234 B, image/png)',
    carrier: true,
    attachment: { id: 502, name: 'slide.png', type: 'image/png', size: 1234, in_deck: true, deck_id: 9 },
    created_at: '2026-12-03T10:00:05Z',
  };
  assert.equal(isDeckCarrierBubble(deckCarrier), true);
  assert.equal(isStandaloneCarrier(deckCarrier), false);

  const normalWithFiles = makeTextMsg(52, '2026-12-03T10:00:10Z', 'Here are the exports', AGENT, {
    files: [{ id: 503, name: 'report.pdf', content_type: 'application/pdf', size_bytes: 9000, archived: false }],
  });
  assert.equal(isCarrierMessage(normalWithFiles), false);
  assert.equal(isStandaloneCarrier(normalWithFiles), false);
});

test('classifyEvent handles action === "ready" with nature, round > 1 badge, and attachment thumbnails', () => {
  const readyRound1 = {
    id: 60,
    kind: 'system',
    event: 'document',
    event_data: {
      action: 'ready',
      document: 77,
      titre: 'Design Spec',
      round: 1,
      blocs: 3,
      fichiers: 2,
      nature: 'read',
      qui: 'worker-claude@host',
      par: 'agent',
      attachment_ids: [11, 12],
    },
    created_at: '2026-12-03T10:05:00Z',
  };
  assert.equal(isDeckLine(readyRound1), true);
  const c1 = classifyEvent(readyRound1);
  assert.ok(c1);
  assert.equal(c1.niveau, 'action');
  assert.equal(c1.sousTitre, 'Design Spec');
  assert.equal(c1.nature, 'read');
  assert.equal(c1.round, null);
  assert.deepEqual(c1.attachmentIds, [11, 12]);

  const readyRound2 = {
    ...readyRound1,
    id: 61,
    event_data: {
      ...readyRound1.event_data,
      round: 2,
      nature: 'decide',
      attachment_ids: [21, 22, 23, 24, 25, 26],
    },
  };
  const c2 = classifyEvent(readyRound2);
  assert.ok(c2);
  assert.equal(c2.niveau, 'action');
  assert.equal(c2.nature, 'decide');
  assert.equal(c2.round, 2);
  assert.equal(c2.attachmentIds.length, 6);

  // Reviewed document drops back to discreet Level 3 pill
  assert.equal(classifyEvent(readyRound2, { regle: true }), null);

  // eventRendering produces a readable document sentence
  const r = eventRendering(readyRound1);
  assert.equal(r.famille, 'document');
  assert.match(r.texte, /Design Spec/);
});

test('isDraftFilePill hides draft file-addition pills while keeping historical pills visible', () => {
  const draftPill = {
    id: 70,
    kind: 'system',
    event: 'document',
    event_data: { document: 88, titre: 'Draft Deck', fichiers: 2, state: 'draft', qui: 'worker-claude@host' },
  };
  assert.equal(isDraftFilePill(draftPill), true);
  assert.equal(classifyEvent(draftPill), null);

  const draftViaState = {
    id: 71,
    kind: 'system',
    event: 'document',
    event_data: { document: 88, titre: 'Draft Deck', fichiers: 1, qui: 'worker-claude@host' },
  };
  assert.equal(isDraftFilePill(draftViaState, { state: 'draft' }), true);
  assert.equal(classifyEvent(draftViaState, { state: 'draft' }), null);

  const historicalPill = {
    id: 72,
    kind: 'system',
    event: 'document',
    event_data: { document: 89, titre: 'Legacy Deck', fichiers: 3, qui: 'worker-claude@host' },
  };
  assert.equal(isDraftFilePill(historicalPill), false);
  assert.equal(classifyEvent(historicalPill)?.niveau, 'action');
});

test('viewer choice shortcuts map G/R/E for default 3 choices and 1-4 for custom choices', () => {
  const defaultChoices = [
    { cle: 'kept', libelle: 'Garder' },
    { cle: 'to_redo', libelle: 'Reprendre' },
    { cle: 'discarded', libelle: 'Écarter' },
  ];
  assert.equal(isDefaultChoiceSet(defaultChoices), true);
  assert.deepEqual(
    defaultChoices.map((c, i) => viewerChoiceShortcut(c, i, defaultChoices)),
    ['G', 'R', 'E'],
  );
  assert.deepEqual(viewerKeyStroke('g', defaultChoices), { statut: 'kept' });
  assert.deepEqual(viewerKeyStroke('G', defaultChoices), { statut: 'kept' });
  assert.deepEqual(viewerKeyStroke('r', defaultChoices), { statut: 'to_redo' });
  assert.deepEqual(viewerKeyStroke('e', defaultChoices), { statut: 'discarded' });
  assert.deepEqual(viewerKeyStroke('1', defaultChoices), { statut: 'kept' });
  assert.deepEqual(viewerKeyStroke('2', defaultChoices), { statut: 'to_redo' });
  assert.deepEqual(viewerKeyStroke('3', defaultChoices), { statut: 'discarded' });
  assert.equal(viewerKeyStroke('4', defaultChoices), null);

  const customChoices = [
    { cle: 'track_a', libelle: 'Track A' },
    { cle: 'track_b', libelle: 'Track B' },
    { cle: 'rework', libelle: 'Rework' },
    { cle: 'skip', libelle: 'Skip' },
  ];
  assert.equal(isDefaultChoiceSet(customChoices), false);
  assert.deepEqual(
    customChoices.map((c, i) => viewerChoiceShortcut(c, i, customChoices)),
    ['1', '2', '3', '4'],
  );
  assert.deepEqual(viewerKeyStroke('1', customChoices), { statut: 'track_a' });
  assert.deepEqual(viewerKeyStroke('4', customChoices), { statut: 'skip' });
  assert.equal(viewerKeyStroke('g', customChoices), null);
  assert.equal(viewerKeyStroke('r', customChoices), null);
  assert.equal(viewerKeyStroke('e', customChoices), null);
});

test('documents view filters exclude drafts and agent notes by default, and compute progress + round', () => {
  assert.deepEqual(
    DOC_FILTERS.map((f) => f.cle),
    ['to_decide', 'to_read', 'files', 'agent_notes', 'drafts', 'archived'],
  );
  const items = [
    { id: 1, nature: 'decide', audience: 'human', state: 'ready', blocks: 5, to_review: 2, round: 2 },
    { id: 2, nature: 'read', audience: 'human', state: 'ready', blocks: 1, round: 1 },
    { id: 3, nature: 'read', audience: 'agents', state: 'ready', blocks: 1 },
    { id: 4, nature: 'decide', audience: 'human', state: 'draft', blocks: 2 },
    { id: 5, nature: 'read', audience: 'human', state: 'ready', archived_at: '2026-12-01T00:00:00Z' },
  ];
  assert.deepEqual(filterByDocPill(items, '').map((i) => i.id), [1, 2]);
  assert.deepEqual(filterByDocPill(items, 'to_decide').map((i) => i.id), [1]);
  assert.deepEqual(filterByDocPill(items, 'to_read').map((i) => i.id), [2]);
  assert.deepEqual(filterByDocPill(items, 'agent_notes').map((i) => i.id), [3]);
  assert.deepEqual(filterByDocPill(items, 'drafts').map((i) => i.id), [4]);
  assert.deepEqual(filterByDocPill(items, 'archived').map((i) => i.id), [5]);

  assert.deepEqual(docProgress(items[0]), { decided: 3, total: 5, pct: 60 });
  assert.equal(docProgress(items[1]), null);
  assert.equal(docRound(items[0]), 2);
  assert.equal(docRound(items[1]), null);
});

test('deckRoundTabs returns tabs only for multi-round documents', () => {
  assert.deepEqual(deckRoundTabs({ round: 1, rounds: [{ n: 1 }] }), []);
  const tabs = deckRoundTabs({
    round: 2,
    state: 'ready',
    rounds: [
      { n: 1, ready_at: '2026-12-01T10:00:00Z', reviewed_at: '2026-12-01T11:00:00Z' },
      { n: 2, ready_at: '2026-12-02T10:00:00Z', reviewed_at: null },
    ],
  });
  assert.equal(tabs.length, 2);
  assert.equal(tabs[0].n, 1);
  assert.equal(tabs[0].reviewed, true);
  assert.equal(tabs[0].current, false);
  assert.equal(tabs[1].n, 2);
  assert.equal(tabs[1].reviewed, false);
  assert.equal(tabs[1].current, true);
});

test('document preview helpers extract preview_attachment_ids, excerpt, and filter by content type', () => {
  assert.deepEqual(CONTENT_TYPES.map((c) => c.cle), ['', 'images', 'text', 'files']);

  const imgDeck = {
    id: 10,
    nature: 'decide',
    audience: 'human',
    state: 'ready',
    preview_attachment_ids: [101, 102, 103, 104],
    has_images: true,
    has_files: true,
  };
  const singleImgDeck = {
    id: 11,
    nature: 'decide',
    audience: 'human',
    state: 'ready',
    preview_attachment_id: 201,
  };
  const mdDoc = {
    id: 12,
    nature: 'read',
    audience: 'human',
    state: 'ready',
    excerpt: '  Framework   for the universe\nand art direction.  ',
    has_text: true,
  };
  const fileDoc = {
    id: 13,
    nature: 'read',
    audience: 'human',
    state: 'ready',
    has_files: true,
    files_count: 2,
  };

  assert.deepEqual(docPreviewAttachmentIds(imgDeck), [101, 102, 103, 104]);
  assert.deepEqual(docPreviewAttachmentIds(singleImgDeck), [201]);
  assert.deepEqual(docPreviewAttachmentIds(mdDoc), []);
  assert.equal(docExcerpt(mdDoc), 'Framework for the universe and art direction.');
  assert.equal(docExcerpt(imgDeck), '');

  assert.equal(matchesContentType(imgDeck, 'images'), true);
  assert.equal(matchesContentType(singleImgDeck, 'images'), true);
  assert.equal(matchesContentType(mdDoc, 'images'), false);
  assert.equal(matchesContentType(mdDoc, 'text'), true);
  assert.equal(matchesContentType(imgDeck, 'text'), false);
  assert.equal(matchesContentType(fileDoc, 'files'), true);
  assert.equal(matchesContentType(imgDeck, 'files'), true);
  assert.equal(matchesContentType(mdDoc, 'files'), false);

  const all = [imgDeck, singleImgDeck, mdDoc, fileDoc];
  assert.deepEqual(filterBy(all, { filters: { kind: ['images'] } }).map((i) => i.id), [10, 11]);
  assert.deepEqual(filterBy(all, { filters: { kind: ['text'] } }).map((i) => i.id), [12, 13]);
  assert.deepEqual(filterBy(all, { filters: { kind: ['files'] } }).map((i) => i.id), [10, 11, 13]);
});

test('global and thread Documents views share unified document-card and omit obsolete shape filter', async () => {
  const { readFileSync } = await import('node:fs');
  const allDocsPure = await import('../../web/js/all-documents-pure.js');
  assert.equal('SHAPES' in allDocsPure, false);
  assert.equal('forme' in allDocsPure.viewState({ forme: 'assemblage' }), false);

  const allDocsSrc = readFileSync(new URL('../../web/js/all-documents.js', import.meta.url), 'utf8');
  const docsScreenSrc = readFileSync(new URL('../../web/js/documents-screen.js', import.meta.url), 'utf8');
  assert.match(allDocsSrc, /from '\.\/document-card\.js'/);
  assert.match(docsScreenSrc, /from '\.\/document-card\.js'/);
  assert.doesNotMatch(allDocsSrc, /docs-shapes|data-forme|SHAPES/);
});
