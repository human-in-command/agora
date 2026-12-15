// Unit tests for Team Sharing UX (Lots L1 & L2): pure helpers for team-agent
// grouping, "My shared agents" summary, Machines read-only link summary, and
// participant owner resolution in team threads.
//
// COMMAND (from the repository root):
//   node --test tests/front/team-sharing-ux.test.mjs

import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

const STATIC = fileURLToPath(new URL('../../web/', import.meta.url));
const L = await import(STATIC + 'js/layout-pure.js');
const { setAppLanguage } = await import(STATIC + 'js/i18n-pure.js');

test('allMyAgents extracts and sorts unique agents across multiple machines', () => {
  const machines = [
    {
      machine: 'alpha',
      sessions: [
        { name: 'coder', machine: 'alpha', agent_type: 'claude', code: 'c1', role: 'Lead', state: 'listening' },
        { name: 'coder', machine: 'alpha', agent_type: 'claude', code: 'c2', role: null, state: 'ended' },
      ],
    },
    {
      machine: 'beta',
      sessions: [
        { name: 'analyst', machine: 'beta', agent_type: 'gemini', code: 'g1', role: 'Ops', state: 'busy' },
      ],
    },
  ];
  const res = L.allMyAgents(machines);
  assert.deepEqual(res.map((a) => a.handle), ['analyst@beta', 'coder@alpha']);
  assert.equal(res[1].sessions, 2);
  assert.deepEqual(res[1].ouvertes, [{ code: 'c1', role: 'Lead' }]);
});

test('availableAgentsForTeam excludes agents already shared with that team only', () => {
  const agents = [
    { handle: 'gemini@alpha', name: 'gemini', machine: 'alpha' },
    { handle: 'codex@alpha', name: 'codex', machine: 'alpha' },
  ];
  const avs = [
    { id: 1, agent: { name: 'gemini', machine: 'alpha' }, team: { id: 10, name: 'Studio' } },
    { id: 2, agent: { name: 'codex', machine: 'alpha' }, team: { id: 20, name: 'Design' } },
  ];
  assert.deepEqual(L.availableAgentsForTeam(agents, avs, 10).map((a) => a.handle), ['codex@alpha']);
  assert.deepEqual(L.availableAgentsForTeam(agents, avs, 30).map((a) => a.handle), ['gemini@alpha', 'codex@alpha']);
});

test('mergeTeamAgents puts current user agents first and attaches full availability records', () => {
  const teamAgents = [
    { ref: 'dispo:9', name: 'design-bot', owner: { login: 'teammate', display_name: 'Teammate' }, direction: 'listen', listening: false, opening: false },
    { ref: 'dispo:4', name: 'tactician', owner: { login: 'owner1', display_name: 'Owner One' }, direction: 'both', listening: true, opening: true },
  ];
  const myAvailabilities = [
    {
      id: 4,
      agent: { name: 'tactician', machine: 'alpha' },
      team: { id: 10, name: 'Studio' },
      direction: 'both',
      active: true,
      expires_at: null,
      liaison: { open: true, code: 'l4', role: 'Liaison' },
    },
    {
      id: 7,
      agent: { name: 'archived-bot', machine: 'alpha' },
      team: { id: 10, name: 'Studio' },
      direction: 'listen',
      active: false,
      expires_at: null,
      liaison: { open: false, code: 'l7', role: null },
    },
  ];
  const merged = L.mergeTeamAgents(teamAgents, myAvailabilities, 10, 'owner1');
  assert.deepEqual(merged.map((x) => [x.name, x.isMine, Boolean(x.availability)]), [
    ['archived-bot', true, true],
    ['tactician', true, true],
    ['design-bot', false, false],
  ]);
});

test('myLentAgentsSummary aggregates unique agents, teams, and active liaisons', () => {
  const avs = [
    {
      id: 1,
      agent: { name: 'gemini', machine: 'alpha' },
      team: { id: 10, name: 'Studio', organization: 'Org' },
      direction: 'both',
      active: true,
      liaison: { open: true, role: 'Studio Liaison', code: 's1' },
    },
    {
      id: 2,
      agent: { name: 'gemini', machine: 'alpha' },
      team: { id: 11, name: 'Ops', organization: 'Org' },
      direction: 'listen',
      active: true,
      liaison: { open: false, role: null, code: 's2' },
    },
    {
      id: 3,
      agent: { name: 'tactician', machine: 'alpha' },
      team: { id: 10, name: 'Studio', organization: 'Org' },
      direction: 'both',
      active: true,
      liaison: { open: true, role: null, code: 's3' },
    },
  ];
  const summary = L.myLentAgentsSummary(avs);
  assert.equal(summary.totalAgents, 2);
  assert.equal(summary.totalTeams, 2);
  assert.equal(summary.activeLiaisons, 2);
  assert.equal(summary.items.length, 3);
  assert.deepEqual(summary.items.map((x) => `${x.agentName}:${x.teamName}`), [
    'gemini:Ops',
    'gemini:Studio',
    'tactician:Studio',
  ]);
});

test('machineLentSummary returns null when no active shared agents, else counts and deduplicates teams', () => {
  const avs = [
    { id: 1, agent: { name: 'a1', machine: 'alpha' }, team: { id: 10, name: 'Studio' }, active: true },
    { id: 2, agent: { name: 'a2', machine: 'alpha' }, team: { id: 10, name: 'Studio' }, active: true },
    { id: 3, agent: { name: 'a3', machine: 'alpha' }, team: { id: 11, name: 'Ops' }, active: false },
    { id: 4, agent: { name: 'b1', machine: 'beta' }, team: { id: 10, name: 'Studio' }, active: true },
  ];
  assert.equal(L.machineLentSummary('gamma', avs), null);
  const alpha = L.machineLentSummary('alpha', avs);
  assert.equal(alpha.count, 2);
  assert.deepEqual(alpha.teams, ['Studio']);
});

test('participantOwnerLabel resolves direct fields and team-agents map fallback', () => {
  const map = new Map([['gemini', 'Owner One']]);
  assert.equal(L.participantOwnerLabel({ owner_display_name: 'Alice' }, map), 'Alice');
  assert.equal(L.participantOwnerLabel({ owner: { display_name: 'Bob', login: 'bob' } }, map), 'Bob');
  assert.equal(L.participantOwnerLabel({ owner: { login: 'carol' } }, map), 'carol');
  assert.equal(L.participantOwnerLabel({ lent_by: 'Dave' }, map), 'Dave');
  assert.equal(L.participantOwnerLabel({ name: 'Gemini' }, map), 'Owner One');
  assert.equal(L.participantOwnerLabel({ handle: 'gemini@alpha' }, map), 'Owner One');
  assert.equal(L.participantOwnerLabel({ handle: 'unknown@alpha' }, map), null);
});

test('groupTeamParticipants separates humans and lent agents cleanly', () => {
  const grouped = L.groupTeamParticipants([
    { handle: 'alice', agent_type: 'human' },
    { handle: 'gemini@alpha', agent_type: 'gemini' },
    { handle: 'bob', agent_type: 'human' },
    { handle: 'codex@alpha', agent_type: 'codex' },
  ], 'human');
  assert.deepEqual(grouped.humans.map((p) => p.handle), ['alice', 'bob']);
  assert.deepEqual(grouped.agents.map((p) => p.handle), ['gemini@alpha', 'codex@alpha']);
});

test('expiryLabel localizes FR and EN no-expiry fallback', () => {
  setAppLanguage('fr');
  assert.equal(L.expiryLabel(null), 'sans échéance');
  setAppLanguage('en');
  assert.equal(L.expiryLabel(null), 'no expiry');
  setAppLanguage('fr');
});

test('Teams tab is promoted to top-level nav and Machines no longer embeds sharing form', () => {
  const html = readFileSync(STATIC + 'index.html', 'utf8');
  assert.match(html, /<button class="tab" type="button" data-view="personnes">/);
  const menuPop = html.slice(html.indexOf('id="menu-pop"'), html.indexOf('</header>'));
  assert.doesNotMatch(menuPop, /data-view="personnes"/);

  const machinesJs = [
    readFileSync(STATIC + 'js/machines.js', 'utf8'),
    readFileSync(STATIC + 'js/machines-cells.js', 'utf8'),
  ].join('\n');
  assert.doesNotMatch(machinesJs, /\bdispositionsBlock\b/);
  assert.match(machinesJs, /\bmachineLentSummaryLine\b/);
});
