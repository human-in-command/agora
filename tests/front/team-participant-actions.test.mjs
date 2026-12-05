import test from 'node:test';
import assert from 'node:assert/strict';

import { canRemoveParticipant, threadSessionItems } from '../../sentinel_agora/v2/static/js/session-actions-pure.js';

const teamThreadCreator = {
  id: 42,
  scope: 'team',
  state: 'open',
  created_by_me: true,
  participants: [
    { agent_type: 'humain', name: 'creator', role: 'creator', is_me: true },
    { agent_type: 'claude-code', name: 'ios-liaison', session_id: 101, session_code: 'piven', is_mine: false },
  ],
};

const teamThreadMember = {
  ...teamThreadCreator,
  created_by_me: false,
  participants: [
    { agent_type: 'humain', name: 'creator', role: 'creator', is_me: false },
    { agent_type: 'humain', name: 'member', role: 'member', is_me: true },
    { agent_type: 'claude-code', name: 'ios-liaison', session_id: 101, session_code: 'piven', is_mine: false },
    { agent_type: 'claude-code', name: 'my-agent', session_id: 202, session_code: 'borka', is_mine: true },
  ],
};

test('canRemoveParticipant allows agent owner in a team thread', () => {
  const ownAgent = teamThreadMember.participants[3];
  assert.equal(canRemoveParticipant(teamThreadMember, ownAgent, { login: 'member' }, null), true);
});

test('canRemoveParticipant allows thread creator on another user agent', () => {
  const otherAgent = teamThreadCreator.participants[1];
  assert.equal(canRemoveParticipant(teamThreadCreator, otherAgent, { login: 'creator' }, null), true);
});

test('canRemoveParticipant denies third-party team member on another user agent', () => {
  const otherAgent = teamThreadMember.participants[2];
  assert.equal(canRemoveParticipant(teamThreadMember, otherAgent, { login: 'member' }, null), false);
});

test('canRemoveParticipant denies human participants and archived threads', () => {
  const human = teamThreadCreator.participants[0];
  assert.equal(canRemoveParticipant(teamThreadCreator, human, { login: 'creator' }, null), false);
  const archived = { ...teamThreadCreator, state: 'archived' };
  assert.equal(canRemoveParticipant(archived, teamThreadCreator.participants[1], { login: 'creator' }, null), false);
});

test('threadSessionItems omits remove action when retirer is null', () => {
  const items = threadSessionItems(null, { code: 'piven', retirer: null });
  assert.equal(items.length, 0);
  const creatorItems = threadSessionItems(null, { code: 'piven', retirer: () => {} });
  assert.equal(creatorItems.length, 1);
  assert.equal(creatorItems[0].desactive, false);
});
