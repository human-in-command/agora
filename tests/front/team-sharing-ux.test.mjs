// Unit tests for Team Sharing UX: the Machines read-only loan summary, the loan
// lines of the Teams screen, and participant owner resolution in team threads.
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

test('lentAgentLines lists the loans of one team, sorted, with the raw availability', () => {
  const avs = [
    { id: 4, agent: { name: 'zeta', machine: 'alpha' }, team: { id: 10 }, direction: 'both',
      expires_at: '2026-10-31T22:30:00Z', liaison: { open: true } },
    { id: 2, agent: { name: 'beta-bot', machine: 'beta' }, team: { id: 10 }, direction: 'listen',
      expires_at: null, liaison: null },
    { id: 3, agent: { name: 'ops-bot', machine: 'beta' }, team: { id: 11 }, direction: 'listen',
      expires_at: null, liaison: null },
  ];
  const lines = L.lentAgentLines(avs, 10);
  assert.deepEqual(lines.map((x) => [x.id, x.name, x.machine, x.liaisonOpen]), [
    [2, 'beta-bot', 'beta', false],
    [4, 'zeta', 'alpha', true],
  ]);
  assert.equal(lines[1].raw, avs[0]);
  assert.deepEqual(L.lentAgentLines(avs, 12), []);
});

test('canOpenTeamManage admits managers and anyone with a loan in the team', () => {
  assert.equal(L.canOpenTeamManage(true, []), true);
  assert.equal(L.canOpenTeamManage(false, [{ id: 1 }]), true);
  assert.equal(L.canOpenTeamManage(false, []), false);
});

test('hasLoansInTeams keeps a plain member drawer open while a loan lives there', () => {
  assert.equal(L.hasLoansInTeams([{ team: { id: 11 } }], [{ id: 11 }, { id: 12 }]), true);
  assert.equal(L.hasLoansInTeams([{ team: { id: 99 } }], [{ id: 11 }]), false);
  assert.equal(L.hasLoansInTeams([], [{ id: 11 }]), false);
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
