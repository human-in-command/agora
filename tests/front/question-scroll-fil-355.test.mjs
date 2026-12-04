import test from 'node:test';
import assert from 'node:assert/strict';

import {
  stickAfterNewMessages,
  stickAfterThreadResponse,
  pendingQuestionBelow,
} from '../../sentinel_agora/v2/static/js/question-bubble-pure.js';

test('questionEnAttentePlusBas détecte les questions empilées en dessous', () => {
  assert.equal(pendingQuestionBelow(120, []), false);
  assert.equal(pendingQuestionBelow(300, [80, 180]), false);
  assert.equal(pendingQuestionBelow(120, [80, 340]), true);
  assert.equal(pendingQuestionBelow(120, [120]), true);
});

test('colleApresReponseFil fige le scroll tant qu’il reste une question plus bas', () => {
  // Stack of questions touching the very bottom of the thread (`etaitColle: true`):
  // answering the 1st MUST NOT leave the stream stuck at the bottom.
  assert.equal(stickAfterThreadResponse({ etaitColle: true, questionPlusBas: true }), false);
  assert.equal(stickAfterThreadResponse({ etaitColle: false, questionPlusBas: true }), false);

  // Single question at the bottom of the thread: keeps the natural follow of the bottom.
  assert.equal(stickAfterThreadResponse({ etaitColle: true, questionPlusBas: false }), true);

  // Single question higher in the history (user scrolled up): does not jump to the bottom.
  assert.equal(stickAfterThreadResponse({ etaitColle: false, questionPlusBas: false }), false);
});

test('colleApresMessagesNeufs ne rescrolle pas en bas sur la réponse inline à une question', () => {
  const msgHumain = [{ id: 104, author: { agent_type: 'humain' } }];
  const msgAgent = [{ id: 105, author: { agent_type: 'claude-code' } }];

  // Frozen inline answer: the human message created by /api/ui/reponse does NOT force the jump to the bottom.
  assert.equal(stickAfterNewMessages({
    etaitColle: false,
    messages: msgHumain,
    humanType: 'humain',
    reponseFilEnCours: true,
  }), false);

  // Normal message sent from the composer: does stick to the bottom.
  assert.equal(stickAfterNewMessages({
    etaitColle: false,
    messages: msgHumain,
    humanType: 'humain',
    reponseFilEnCours: false,
  }), true);

  // Agent message while reading higher up: stays up.
  assert.equal(stickAfterNewMessages({
    etaitColle: false,
    messages: msgAgent,
    humanType: 'humain',
    reponseFilEnCours: false,
  }), false);

  // Already at the bottom: stays at the bottom.
  assert.equal(stickAfterNewMessages({
    etaitColle: true,
    messages: msgAgent,
    humanType: 'humain',
    reponseFilEnCours: false,
  }), true);
});
