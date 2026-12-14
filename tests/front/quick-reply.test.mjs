// Unit tests for quick one-click Reply on agent messages in a thread.
// COMMAND (from the repository root): node --test tests/front/quick-reply.test.mjs
import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import { fileURLToPath } from 'node:url';
import {
  canQuickReply,
  resolveReplyTarget,
  quickReplyState,
} from '../../web/js/quote-pure.js';
import { setAppLanguage, currentAppLanguage, tp } from '../../web/js/i18n-pure.js';

const staticPath = (rel) => fileURLToPath(new URL(`../../web/${rel}`, import.meta.url));

test('canQuickReply allows non-human agent messages only in open threads where the human participates', () => {
  const agentMsg = {
    id: 42,
    kind: 'message',
    author: { agent_type: 'agent', handle: 'worker@host', session_code: 'abc12' },
    content: 'Ready for review.',
  };

  assert.equal(canQuickReply(agentMsg, { participating: true, open: true }), true);
  assert.equal(canQuickReply({ ...agentMsg, kind: 'request' }, { participating: true, open: true }), true);

  // Thread closed or human not participating
  assert.equal(canQuickReply(agentMsg, { participating: true, open: false }), false);
  assert.equal(canQuickReply(agentMsg, { participating: false, open: true }), false);
  assert.equal(canQuickReply(agentMsg), false);

  // System lines, tombstones, hidden messages, withdrawn requests, local placeholders
  assert.equal(canQuickReply({ ...agentMsg, kind: 'system' }, { participating: true, open: true }), false);
  assert.equal(canQuickReply({ ...agentMsg, deleted: true }, { participating: true, open: true }), false);
  assert.equal(canQuickReply({ ...agentMsg, hidden: true }, { participating: true, open: true }), false);
  assert.equal(canQuickReply({ ...agentMsg, removed_at: '2026-12-07T00:00:00Z' }, { participating: true, open: true }), false);
  assert.equal(canQuickReply({ ...agentMsg, _local: true }, { participating: true, open: true }), false);

  // Human and guest authors
  assert.equal(canQuickReply({
    ...agentMsg,
    author: { agent_type: 'human', handle: 'user@host' },
  }, { participating: true, open: true }), false);
  assert.equal(canQuickReply({
    ...agentMsg,
    author: { agent_type: 'humain', handle: 'user@host' },
  }, { participating: true, open: true }), false);
  assert.equal(canQuickReply({
    ...agentMsg,
    author: { agent_type: 'guest', handle: 'guest@host' },
  }, { participating: true, open: true }), false);
  assert.equal(canQuickReply({
    ...agentMsg,
    author: { agent_type: 'invite', handle: 'guest@host' },
  }, { participating: true, open: true }), false);

  // Missing author or handle
  assert.equal(canQuickReply({ ...agentMsg, author: null }, { participating: true, open: true }), false);
  assert.equal(canQuickReply({ ...agentMsg, author: { agent_type: 'agent' } }, { participating: true, open: true }), false);
});

test('resolveReplyTarget prefers exact session, falls back to whole agent, avoids sibling sessions', () => {
  const author = { handle: 'alpha@host', session_code: 's1a2b' };

  // Active session is listed
  assert.equal(
    resolveReplyTarget(author, ['beta@host#99999', 'alpha@host#s1a2b', 'alpha@host']),
    'alpha@host#s1a2b',
  );

  // Session ended / not listed -> fallback to whole agent handle
  assert.equal(
    resolveReplyTarget(author, ['beta@host#99999', 'alpha@host']),
    'alpha@host',
  );

  // Author without session_code -> whole agent handle
  assert.equal(
    resolveReplyTarget({ handle: 'alpha@host' }, ['alpha@host', 'beta@host#11111']),
    'alpha@host',
  );

  // Session ended and no whole-agent fallback (only a different sibling session) -> empty string (all)
  assert.equal(
    resolveReplyTarget(author, ['alpha@host#other', 'beta@host#99999']),
    '',
  );

  // Invalid inputs
  assert.equal(resolveReplyTarget(null, ['alpha@host']), '');
  assert.equal(resolveReplyTarget(author, []), '');
});

test('quickReplyState builds unquoted reply banner state with cleaned preview', () => {
  const state = quickReplyState({
    id: 501,
    content: '## Summary\n**Done** with `tests`.\nSecond line.',
    author: { handle: 'alpha@host' },
  }, 'Builder');

  assert.deepEqual(state, {
    message_id: 501,
    author: 'Builder',
    preview: 'Summary Done with tests. Second line.',
  });
  assert.equal('citation' in state, false);

  const emptyContent = quickReplyState({ id: 502, content: '', author: { handle: 'alpha@host' } });
  assert.deepEqual(emptyContent, {
    message_id: 502,
    author: 'alpha@host',
    preview: '',
  });

  assert.equal(quickReplyState(null), null);
});

test('i18n dictionaries provide FR and EN strings for quick reply', () => {
  const prev = currentAppLanguage();
  try {
    setAppLanguage('fr');
    assert.equal(tp('msg.reply_menu', { nom: 'Builder' }), 'Répondre à Builder');
    assert.equal(tp('msg.reply_tip', { nom: 'Builder' }), 'Répondre directement à Builder');
    assert.equal(tp('fil.reply_to_agent', { nom: 'Builder', n: 42 }), '↩ En réponse à Builder (#42)');
    assert.equal(tp('fil.stop_replying_message'), 'Ne plus répondre à ce message');

    setAppLanguage('en');
    assert.equal(tp('msg.reply_menu', { nom: 'Builder' }), 'Reply to Builder');
    assert.equal(tp('msg.reply_tip', { nom: 'Builder' }), 'Reply directly to Builder');
    assert.equal(tp('fil.reply_to_agent', { nom: 'Builder', n: 42 }), '↩ Replying to Builder (#42)');
    assert.equal(tp('fil.stop_replying_message'), 'Stop replying to this message');
  } finally {
    setAppLanguage(prev);
  }
});

test('messages.js, thread.js, composer.js, and agora.css wire quick reply cleanly', () => {
  const messagesSrc = ['js/messages.js', 'js/messages-actions.js']
    .map((rel) => fs.readFileSync(staticPath(rel), 'utf8')).join('\n');
  const threadSrc = ['js/thread.js', 'js/thread-composer.js']
    .map((rel) => fs.readFileSync(staticPath(rel), 'utf8')).join('\n');
  const composerSrc = fs.readFileSync(staticPath('js/composer.js'), 'utf8');
  const cssSrc = [staticPath('agora.css'), staticPath('css/thread-messages.css'), staticPath('css/reactions.css')]
    .map((p) => fs.readFileSync(p, 'utf8')).join('\n');

  assert.match(messagesSrc, /class:\s*'msg-reply-b'/);
  assert.match(messagesSrc, /agora:repondre-message/);
  assert.match(messagesSrc, /tp\('msg\.reply_menu'/);

  assert.match(threadSrc, /recordParticipation\(t\.id,\s*human,\s*t\.state === 'open'\)/);
  assert.match(threadSrc, /addEventListener\('agora:repondre-message'/);
  assert.match(threadSrc, /resolveReplyTarget\(author,/);
  assert.match(threadSrc, /forWhom\.choose/);

  assert.match(composerSrc, /label\.choose\s*=/);

  assert.match(cssSrc, /\.msg-reply-b\s*\{/);
  assert.match(cssSrc, /\.msg-head \.msg-reply-b/);
});
