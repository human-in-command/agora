// Pure unit tests for public agent naming across threads, For You cards,
// team views, and Network view (GH #16).
//
// COMMAND (from the repository root):
//   node --test tests/front/agent-public-name.test.mjs

import assert from 'node:assert/strict';
import test from 'node:test';

import { setAppLanguage } from '../../web/js/i18n-pure.js';
import {
  externalAgentAddress,
  externalAgentDisplayName,
  isExternalAgent,
  localizedPublicName,
  neutralAgentLabel,
  shouldAppendOwner,
} from '../../web/js/agent-name-pure.js';
import { readableName } from '../../web/js/events-pure.js';
import { who } from '../../web/js/share-pure.js';
import { mergeTeamAgents, teamAgentOptions } from '../../web/js/layout-pure.js';
import { cardAuthor, questionAuthor, requestAuthor } from '../../web/js/for-you-pure.js';

test('neutralAgentLabel localizes in French and English', () => {
  setAppLanguage('fr');
  assert.equal(neutralAgentLabel('Alice', 'claude-code'), 'agent de Alice · Claude Code');
  assert.equal(neutralAgentLabel('Alice', 'gemini'), 'agent de Alice · Gemini');
  assert.equal(neutralAgentLabel('Alice', 'app'), 'agent de Alice');
  assert.equal(neutralAgentLabel('', 'codex'), 'agent externe · Codex');
  assert.equal(neutralAgentLabel('', ''), 'agent externe');

  setAppLanguage('en');
  assert.equal(neutralAgentLabel('Alice', 'claude-code'), 'agent of Alice · Claude Code');
  assert.equal(neutralAgentLabel('Alice', 'app'), 'agent of Alice');
  assert.equal(neutralAgentLabel('', 'gemini'), 'external agent · Gemini');
  assert.equal(neutralAgentLabel('', ''), 'external agent');

  setAppLanguage('fr');
});

test('externalAgentDisplayName uses sheet title or localized fallback and never leaks raw handle', () => {
  setAppLanguage('fr');
  assert.equal(
    externalAgentDisplayName({
      name: 'Billing Platform · Claude Code',
      public_name_source: 'sheet',
      owner_display_name: 'Alice',
      agent_type: 'claude-code',
      external: true,
    }),
    'Billing Platform · Claude Code',
  );

  assert.equal(
    externalAgentDisplayName({
      name: 'agent of Alice · Gemini',
      public_name_source: 'fallback',
      owner_display_name: 'Alice',
      agent_type: 'gemini',
      external: true,
    }),
    'agent de Alice · Gemini',
  );

  // Defensive: even if a raw handle slips into an external object, never render it.
  const defensive = externalAgentDisplayName({
    name: 'secret-client-claude@workstation',
    handle: 'secret-client-claude@workstation',
    owner_display_name: 'Alice',
    agent_type: 'claude-code',
    external: true,
  });
  assert.equal(defensive, 'agent de Alice · Claude Code');
  assert.ok(!defensive.includes('secret-client'));
  assert.ok(!defensive.includes('workstation'));
});

test('isExternalAgent distinguishes external coding agents from humans, guests, and own agents', () => {
  assert.equal(isExternalAgent({ external: true, agent_type: 'claude-code' }), true);
  assert.equal(isExternalAgent({ is_mine: false, agent_type: 'gemini' }), true);
  assert.equal(isExternalAgent({ external: true, agent_type: 'human' }), false);
  assert.equal(isExternalAgent({ external: true, agent_type: 'guest' }), false);
  assert.equal(isExternalAgent({ external: false, is_mine: true, agent_type: 'claude-code' }), false);
});

test('externalAgentAddress returns opaque ref only and never a raw handle', () => {
  assert.equal(externalAgentAddress({ ref: 'dispo:12', handle: 'secret@box' }), 'dispo:12');
  assert.equal(externalAgentAddress({ ref: 'agent:42', handle: 'secret@box' }), 'agent:42');
  assert.equal(externalAgentAddress({ ref: 'secret@box' }), '');
  assert.equal(externalAgentAddress({ handle: 'secret@box' }), '');
});

test('share-pure who() avoids duplicating owner on neutral fallback', () => {
  setAppLanguage('fr');
  assert.equal(
    who({
      name: 'Billing Platform · Claude Code',
      owner: 'Alice',
      public_name_source: 'sheet',
      agent_type: 'claude-code',
    }),
    'Billing Platform · Claude Code (Alice)',
  );
  assert.equal(
    who({
      name: 'agent of Alice · Gemini',
      owner: 'Alice',
      public_name_source: 'fallback',
      agent_type: 'gemini',
    }),
    'agent de Alice · Gemini',
  );
  assert.equal(shouldAppendOwner({ public_name_source: 'fallback' }), false);
  assert.equal(shouldAppendOwner({ public_name_source: 'sheet' }), true);
});

test('layout-pure teamAgentOptions and mergeTeamAgents localize fallback without duplicating owner', () => {
  setAppLanguage('fr');
  const items = [
    {
      ref: 'dispo:10',
      name: 'Billing Platform · Claude Code',
      public_name_source: 'sheet',
      agent_type: 'claude-code',
      is_mine: false,
      owner: { login: 'alice', display_name: 'Alice' },
      listening: true,
    },
    {
      ref: 'dispo:11',
      name: 'agent of Alice · Gemini',
      public_name_source: 'fallback',
      agent_type: 'gemini',
      is_mine: false,
      owner: { login: 'alice', display_name: 'Alice' },
      listening: true,
    },
    {
      ref: 'dispo:12',
      name: 'my-own-folder-codex',
      agent_type: 'codex',
      is_mine: true,
      owner: { login: 'bob', display_name: 'Bob' },
      listening: true,
    },
  ];

  const opts = teamAgentOptions(items);
  assert.deepEqual(
    opts.map((o) => [o.ref, o.libelle]),
    [
      ['dispo:10', 'Billing Platform · Claude Code · Alice'],
      ['dispo:11', 'agent de Alice · Gemini'],
      ['dispo:12', 'my-own-folder-codex · Bob'],
    ],
  );

  const merged = mergeTeamAgents(items, [], 1, 'bob');
  assert.equal(merged[0].name, 'my-own-folder-codex');
  assert.equal(merged[1].name, 'agent de Alice · Gemini');
  assert.equal(merged[2].name, 'Billing Platform · Claude Code');
});

test('for-you-pure masks external question and join request authors without leaking folder names', () => {
  setAppLanguage('fr');

  const extQuestion = questionAuthor({
    author_handle: 'agent of Alice · Gemini',
    author_agent_type: 'gemini',
    author_external: true,
    author_public_name_source: 'fallback',
    author_owner_display_name: 'Alice',
    author_ref: 'dispo:7',
    author_session_code: null,
    author_session_role: null,
    author_repo: null,
  });
  assert.equal(extQuestion.nom, 'agent de Alice · Gemini');
  assert.equal(extQuestion.adresse, 'dispo:7');
  assert.equal(extQuestion.depot, null);

  const extSheetQuestion = cardAuthor({
    name: 'Billing Platform · Claude Code',
    external: true,
    public_name_source: 'sheet',
    owner_display_name: 'Alice',
    agent_type: 'claude-code',
    ref: 'agent:99',
  });
  assert.equal(extSheetQuestion.nom, 'Billing Platform · Claude Code');
  assert.equal(extSheetQuestion.adresse, 'agent:99');
  assert.equal(extSheetQuestion.depot, null);

  const extJoinReq = requestAuthor({
    who: 'agent of Alice · Gemini',
    agent: 'agent of Alice · Gemini',
    agent_type: 'gemini',
    external: true,
    public_name_source: 'fallback',
    owner_display_name: 'Alice',
    ref: 'agent:55',
    repository: 'should-never-appear',
  });
  assert.equal(extJoinReq.nom, 'agent de Alice · Gemini');
  assert.equal(extJoinReq.adresse, 'agent:55');
  assert.equal(extJoinReq.depot, null);
});

test('a colleague\'s agent in a system line: its session name whole, the neutral label localized', () => {
  setAppLanguage('fr');
  assert.equal(readableName('agent of Alice · Claude Code#Rédacteur presse'), 'Rédacteur presse');
  assert.equal(readableName('agent of Alice · Claude Code'), 'agent de Alice · Claude Code');
  assert.equal(readableName('agent of Alice'), 'agent de Alice');
  assert.equal(localizedPublicName('external agent · Codex'), 'agent externe · Codex');
  assert.equal(localizedPublicName('external agent'), 'agent externe');
  assert.equal(localizedPublicName('Billing Platform · Claude Code'), 'Billing Platform · Claude Code');
  setAppLanguage('en');
  assert.equal(readableName('agent of Alice · Claude Code'), 'agent of Alice · Claude Code');
});
