// Pure unit tests: Network view sharing layers, organization summary, shared threads
// list, and visibility filtering (share-pure.js).
//
// COMMAND (from the repository root):
//   node --test tests/front/network-sharing-layers.test.mjs

import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const sharePath = fileURLToPath(new URL(
  '../../sentinel_agora/v2/static/js/share-pure.js', import.meta.url));
const S = await import(sharePath);

test('DEFAULT_NETWORK_LAYERS exposes expected defaults', () => {
  assert.deepEqual(S.DEFAULT_NETWORK_LAYERS, {
    projects: true,
    teams: true,
    organization: true,
    sharedOnly: false,
  });
});

test('hasActiveSharing returns false for solo users and closed-only teams', () => {
  assert.equal(S.hasActiveSharing(null), false);
  assert.equal(S.hasActiveSharing({}), false);
  assert.equal(S.hasActiveSharing({
    liaisons: [],
    sharing: { active: false, organizations: [], teams: [] },
    organizations: [{ id: 1, name: 'SoloOrg', member_count: 1, team_count: 1 }],
    teams: [{ id: 1, name: 'General', agents: [], shared_threads: [] }],
  }), false);
  assert.equal(S.hasActiveSharing({
    liaisons: [],
    sharing: { active: false },
    teams: [{
      id: 2,
      name: 'Studio',
      agents: [],
      shared_threads: [{ id: 10, subject: 'Old', state: 'closed' }],
    }],
  }), false);
});

test('hasActiveSharing returns true when sharing flag, liaisons, team agents, or open team threads exist', () => {
  assert.equal(S.hasActiveSharing({ sharing: { active: true } }), true);
  assert.equal(S.hasActiveSharing({ liaisons: [{ id: 1, name: 'Studio' }] }), true);
  assert.equal(S.hasActiveSharing({
    teams: [{ id: 2, name: 'Studio', agents: [{ agent_id: 7, name: 'helper' }], shared_threads: [] }],
  }), true);
  assert.equal(S.hasActiveSharing({
    teams: [{
      id: 2,
      name: 'Studio',
      agents: [],
      shared_threads: [{ id: 11, subject: 'Planning', state: 'open' }],
    }],
  }), true);
});

test('organizationSummary returns null when nothing is shared, and summary when active', () => {
  const soloOv = {
    sharing: { active: false },
    liaisons: [],
    organizations: [{ id: 1, name: 'SoloOrg', member_count: 1, team_count: 1 }],
    teams: [{ id: 1, name: 'General', agents: [], shared_threads: [] }],
  };
  assert.equal(S.organizationSummary(soloOv), null);

  const activeOv = {
    sharing: { active: true },
    organizations: [{ id: 1, name: 'Acme', member_count: 4, team_count: 2 }],
    teams: [],
  };
  assert.deepEqual(S.organizationSummary(activeOv), {
    name: 'Acme',
    memberCount: 4,
    teamCount: 2,
  });

  const fallbackOv = {
    liaisons: [{ id: 2, name: 'Design' }],
    teams: [
      {
        id: 1,
        name: 'General',
        organization_name: 'Studio',
        members: [{ user_id: 1, display_name: 'owner' }],
        agents: [],
        shared_threads: [],
      },
      {
        id: 2,
        name: 'Design',
        organization_name: 'Studio',
        members: [{ user_id: 1, display_name: 'owner' }, { user_id: 2, display_name: 'teammate' }],
        agents: [{ agent_id: 9, name: 'designer' }],
        shared_threads: [],
      },
    ],
  };
  assert.deepEqual(S.organizationSummary(fallbackOv), {
    name: 'Studio',
    memberCount: 2,
    teamCount: 2,
  });
});

test('sharedThreadsList collects open shared threads from teams and window fallback without duplicates', () => {
  const ov = {
    teams: [
      {
        id: 5,
        name: 'Game Studio',
        organization_name: 'Acme',
        shared_threads: [
          { id: 101, subject: 'Tactics', state: 'open', participant_count: 4, visibility: 'team' },
          { id: 102, subject: 'Archived', state: 'closed', participant_count: 2, visibility: 'team' },
        ],
      },
    ],
    window: {
      threads: [
        {
          id: 101,
          subject: 'Tactics',
          state: 'open',
          team_id: 5,
          sharing: { team: { id: 5, name: 'Game Studio', organization: 'Acme' }, visibility: 'team' },
        },
        {
          id: 103,
          subject: 'Direct sync',
          state: 'open',
          team_id: 5,
          sharing: { team: { id: 5, name: 'Game Studio', organization: 'Acme' }, visibility: 'participants' },
          sessions: [{ code: 'a' }],
          humans: [{ handle: 'u1' }],
        },
        {
          id: 104,
          subject: 'Private note',
          state: 'open',
          sharing: null,
        },
      ],
    },
  };
  const list = S.sharedThreadsList(ov);
  assert.equal(list.length, 2);
  assert.equal(list[0].id, 101);
  assert.equal(list[0].subject, 'Tactics');
  assert.equal(list[0].participantCount, 4);
  assert.equal(list[0].teamLabel, 'Acme › Game Studio');
  assert.equal(list[1].id, 103);
  assert.equal(list[1].visibility, 'participants');
  assert.equal(list[1].participantCount, 2);
});

test('nodeVisibleUnderLayers respects layer toggles and sharedOnly filtering', () => {
  const privateSession = { sess: { code: 'priv', liaisons: [], is_mine: true } };
  const lentSession = { sess: { code: 'lent', liaisons: [{ id: 5, name: 'Studio' }], is_mine: true } };
  const teammateSession = { sess: { code: 'ext', liaisons: [], is_mine: false } };
  const privateThread = { fil: { id: 1, state: 'open', sharing: null } };
  const sharedThread = { fil: { id: 2, state: 'open', team_id: 5, sharing: { team: { id: 5, name: 'Studio' } } } };
  const humanNode = { humain: { handle: 'me' } };
  const teammateNode = { humain: { handle: 'tm1' }, teammate: true };
  const repoEnv = { type: 'repo', equipe: false };
  const teamEnv = { type: 'team', equipe: true };
  const orgEnv = { type: 'organization', organisation: true };

  // Default layers: everything visible
  for (const item of [privateSession, lentSession, teammateSession, privateThread, sharedThread, humanNode, teammateNode, repoEnv, teamEnv, orgEnv]) {
    assert.equal(S.nodeVisibleUnderLayers(item, S.DEFAULT_NETWORK_LAYERS), true);
  }

  // Individual layer toggles
  assert.equal(S.nodeVisibleUnderLayers(repoEnv, { ...S.DEFAULT_NETWORK_LAYERS, projects: false }), false);
  assert.equal(S.nodeVisibleUnderLayers(teamEnv, { ...S.DEFAULT_NETWORK_LAYERS, teams: false }), false);
  assert.equal(S.nodeVisibleUnderLayers(orgEnv, { ...S.DEFAULT_NETWORK_LAYERS, organization: false }), false);

  // sharedOnly: hides private repos, private sessions, private threads; keeps shared items & humans
  const sharedOnly = { ...S.DEFAULT_NETWORK_LAYERS, sharedOnly: true };
  assert.equal(S.nodeVisibleUnderLayers(repoEnv, sharedOnly), false);
  assert.equal(S.nodeVisibleUnderLayers(privateSession, sharedOnly), false);
  assert.equal(S.nodeVisibleUnderLayers(privateThread, sharedOnly), false);
  assert.equal(S.nodeVisibleUnderLayers(lentSession, sharedOnly), true);
  assert.equal(S.nodeVisibleUnderLayers(teammateSession, sharedOnly), true);
  assert.equal(S.nodeVisibleUnderLayers(sharedThread, sharedOnly), true);
  assert.equal(S.nodeVisibleUnderLayers(humanNode, sharedOnly), true);
  assert.equal(S.nodeVisibleUnderLayers(teammateNode, sharedOnly), true);
  assert.equal(S.nodeVisibleUnderLayers(teamEnv, sharedOnly), true);
  assert.equal(S.nodeVisibleUnderLayers(orgEnv, sharedOnly), true);
});

test('teamGroups includes teammate nodes inside their team ring', () => {
  const team = { id: 5, name: 'Studio', organization: 'Acme' };
  const nodes = [
    { sess: { code: 'l1', liaisons: [team] }, x: 0, y: 0, z: 0 },
    { fil: { id: 2, state: 'open', sharing: { team } }, x: 10, y: 0, z: 0 },
    { humain: { handle: 'tm1' }, teammate: true, teams: [team], x: 20, y: 0, z: 0 },
  ];
  const groups = S.teamGroups(nodes);
  assert.equal(groups.size, 1);
  const g = groups.get(5);
  assert.equal(g.noeuds.length, 3);
  assert.equal(g.cx, 10);
});
