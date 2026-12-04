import test from 'node:test';
import assert from 'node:assert/strict';

import { isDeckCarrierBubble } from '../../sentinel_agora/v2/static/js/attachments-pure.js';
import { mergeEvents, classifyEvent } from '../../sentinel_agora/v2/static/js/events-pure.js';

function makeCarrier(id, name, inDeck, extra = {}) {
  return {
    id,
    kind: 'message',
    content: `1 attachment: ${name} (1234 B, image/png)`,
    attachment: {
      id: id * 10,
      name,
      type: 'image/png',
      size: 1234,
      archived: false,
      in_deck: inDeck,
      ...(inDeck ? { deck_id: 42 } : {}),
    },
    created_at: `2026-12-03T10:00:${String(id % 60).padStart(2, '0')}Z`,
    ...extra,
  };
}

function makeFilePill(id, { deck = 42, who = 'worker-gemini@host', title = 'Bestiary', files = 1 } = {}) {
  return {
    id,
    kind: 'system',
    event: 'document',
    content: `${who} added ${files} file to "${title}"`,
    event_data: {
      par: 'agent',
      qui: who,
      titre: title,
      document: deck,
      travail: true,
      fichiers: files,
    },
    created_at: `2026-12-03T10:01:${String(id % 60).padStart(2, '0')}Z`,
  };
}

test('isDeckCarrierBubble hides legacy carrier messages whose attachment is in a deck', () => {
  assert.equal(isDeckCarrierBubble(makeCarrier(1, 'a.png', true)), true);
  assert.equal(isDeckCarrierBubble(makeCarrier(2, 'b.png', true, { content: '' })), true);
  assert.equal(
    isDeckCarrierBubble(makeCarrier(3, 'c.png', true, {
      content: '1 pièce jointe : c.png (12 Ko, image/png) — `agora piece 10 30`',
    })),
    true,
  );
});

test('isDeckCarrierBubble keeps standalone attachments and messages with user text', () => {
  assert.equal(isDeckCarrierBubble(makeCarrier(10, 'solo.png', false)), false);
  assert.equal(
    isDeckCarrierBubble(makeCarrier(11, 'noted.png', true, {
      content: 'Look at this corner\n1 attachment: noted.png (1234 B, image/png)',
    })),
    false,
  );
  assert.equal(isDeckCarrierBubble(makeCarrier(12, 'reply.png', true, { reply_to: 5 })), false);
  assert.equal(isDeckCarrierBubble(makeFilePill(13)), false);
});

test('mergeEvents collapses consecutive file-addition pills for the same deck and author', () => {
  const items = [
    makeFilePill(101, { deck: 42, who: 'worker-gemini@host', title: 'Bestiary', files: 1 }),
    makeFilePill(102, { deck: 42, who: 'worker-gemini@host', title: 'Bestiary', files: 1 }),
    makeFilePill(103, { deck: 42, who: 'worker-gemini@host', title: 'Bestiary', files: 2 }),
  ];
  const groups = mergeEvents(items);
  assert.equal(groups.length, 1);
  assert.equal(groups[0].membres.length, 3);
  assert.equal(groups[0].rendu.mergedData.fichiers, 4);
  assert.match(groups[0].rendu.texte, /4 fichiers/);
  assert.match(groups[0].rendu.texte, /Bestiary/);

  const level = classifyEvent({ ...groups[0].m, event_data: groups[0].rendu.mergedData });
  assert.ok(level);
  assert.equal(level.niveau, 'action');
  assert.match(level.action, /4 fichiers/);
  assert.equal(level.sousTitre, 'Bestiary');
});

test('filtering deck carrier bubbles lets interleaved legacy file pills collapse into one', () => {
  const rawThread = [
    makeCarrier(200, 'a.png', true),
    makeFilePill(201, { deck: 42, who: 'worker-gemini@host', title: 'Bestiary', files: 1 }),
    makeCarrier(202, 'b.png', true),
    makeFilePill(203, { deck: 42, who: 'worker-gemini@host', title: 'Bestiary', files: 1 }),
    makeCarrier(204, 'c.png', true),
    makeFilePill(205, { deck: 42, who: 'worker-gemini@host', title: 'Bestiary', files: 1 }),
  ];

  const visible = rawThread.filter((m) => !isDeckCarrierBubble(m));
  assert.equal(visible.length, 3);

  const groups = mergeEvents(visible);
  assert.equal(groups.length, 1);
  assert.equal(groups[0].membres.length, 3);
  assert.equal(groups[0].rendu.mergedData.fichiers, 3);
  assert.match(groups[0].rendu.texte, /3 fichiers/);
});

test('mergeEvents does not merge file pills across different decks, authors, or intervening messages', () => {
  const items = [
    makeFilePill(301, { deck: 42, who: 'worker-gemini@host', title: 'Deck A', files: 1 }),
    makeFilePill(302, { deck: 99, who: 'worker-gemini@host', title: 'Deck B', files: 1 }),
    makeFilePill(303, { deck: 99, who: 'worker-claude@host', title: 'Deck B', files: 1 }),
    { id: 304, kind: 'message', content: 'Checking the batch', created_at: '2026-12-03T10:02:00Z' },
    makeFilePill(305, { deck: 99, who: 'worker-claude@host', title: 'Deck B', files: 1 }),
  ];
  const groups = mergeEvents(items);
  assert.equal(groups.length, 5);
});
