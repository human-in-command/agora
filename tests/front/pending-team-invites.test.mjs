// Unit tests for Team Sharing pending agent invites (Frontend UI):
// 1-click approval card data/badge helpers, invite_pending thread event rendering,
// and team thread Participants "Pending" group helpers.
//
// COMMAND (from the repository root):
//   node --test tests/front/pending-team-invites.test.mjs

import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

const STATIC = fileURLToPath(new URL('../../web/', import.meta.url));
const FY = await import(STATIC + 'js/for-you-pure.js');
const EV = await import(STATIC + 'js/events-pure.js');
const L = await import(STATIC + 'js/layout-pure.js');
const { setAppLanguage } = await import(STATIC + 'js/i18n-pure.js');

test('pendingInviteView formats requester, agent, context strip, and localized title in FR and EN', () => {
  const sample = {
    id: 42,
    thread_id: 99,
    thread_subject: 'Combat Engine Review',
    team_id: 7,
    team_name: 'Game Studio',
    target_agent_id: 12,
    target_agent_name: 'claude-code',
    target_machine_name: 'workstation',
    target_session_id: null,
    requester_handle: 'gemini@workstation',
    reason: 'Better suited for Go review',
    created_at: '2026-12-04T05:00:00Z',
  };

  setAppLanguage('fr');
  const fr = FY.pendingInviteView(sample);
  assert.equal(fr.id, 42);
  assert.equal(fr.requester, 'gemini');
  assert.equal(fr.agentName, 'claude-code');
  assert.equal(fr.machineName, 'workstation');
  assert.equal(fr.title, 'gemini veut faire entrer claude-code dans « Combat Engine Review »');
  assert.equal(fr.agentMeta, 'workstation · privé');
  assert.equal(fr.teamMeta, 'équipe Game Studio');
  assert.equal(fr.reason, 'Better suited for Go review');

  setAppLanguage('en');
  const en = FY.pendingInviteView(sample);
  assert.equal(en.title, 'gemini wants to add claude-code to “Combat Engine Review”');
  assert.equal(en.agentMeta, 'workstation · private');
  assert.equal(en.teamMeta, 'team Game Studio');

  setAppLanguage('fr');
});

test('forYouBadgeCount includes pending_agent_invites when badge is absent or behind', () => {
  const inv = { id: 1, thread_id: 10, target_agent_id: 5, team_id: 2, reason: '' };
  assert.equal(FY.forYouBadgeCount({ pending_agent_invites: [inv] }, 2), 3);
  assert.equal(FY.forYouBadgeCount({ badge: 0, pending_agent_invites: [inv] }, 0), 1);
  assert.equal(FY.forYouBadgeCount({ badge: 4, pending_agent_invites: [inv] }, 1), 4);
  assert.equal(FY.forYouBadgeCount({ badge: 0, pending_agent_invites: [] }, 0), 0);
});

test('forYouParts detects the newcomer guide changing and leaving', () => {
  const g = (state) => ({ guide: { steps: [{ id: 'connect', state }] } });
  assert.notEqual(FY.forYouParts(g('current'), new Set()).haut, FY.forYouParts(g('done'), new Set()).haut);
  assert.notEqual(FY.forYouParts(g('done'), new Set()).haut, FY.forYouParts({ guide: null }, new Set()).haut);
});

test('forYouParts detects changes in pending_agent_invites', () => {
  const base = { questions: [], threads: [], pending_agent_invites: [] };
  const withInvite = {
    questions: [],
    threads: [],
    pending_agent_invites: [
      { id: 11, thread_id: 20, target_agent_id: 3, team_id: 4, reason: 'review' },
    ],
  };
  const p1 = FY.forYouParts(base, new Set());
  const p2 = FY.forYouParts(withInvite, new Set());
  assert.notEqual(p1.haut, p2.haut);
  assert.equal(p1.fils, p2.fils);
});

test('eventRendering and classifyEvent handle invite_pending in FR and EN with warn tone', () => {
  const msg = {
    id: 500,
    kind: 'system',
    event: 'invite_pending',
    event_data: {
      invite_id: 77,
      agent_id: 12,
      agent_name: 'claude-code',
      owner_user_id: 5,
      owner_name: 'OwnerOne',
      requester_handle: 'gemini@host',
      team_name: 'Game Studio',
    },
    content: 'fallback',
  };

  setAppLanguage('fr');
  const rFr = EV.eventRendering(msg);
  assert.equal(rFr.famille, 'arrivee');
  assert.equal(rFr.ton, 'warn');
  assert.equal(rFr.qui, null);
  assert.equal(rFr.texte, 'Invitation en attente de OwnerOne : claude-code demandé par Gemini');

  const cFr = EV.classifyEvent(msg);
  assert.equal(cFr.niveau, 'alerte');
  assert.equal(cFr.action, 'Invitation en attente de OwnerOne');
  assert.equal(cFr.sousTitre, 'claude-code demandé par Gemini');

  setAppLanguage('en');
  const rEn = EV.eventRendering(msg);
  assert.equal(rEn.ton, 'warn');
  assert.equal(rEn.texte, 'Invitation pending from OwnerOne: claude-code requested by Gemini');

  const cEn = EV.classifyEvent(msg);
  assert.equal(cEn.niveau, 'alerte');
  assert.equal(cEn.action, 'Invitation pending from OwnerOne');
  assert.equal(cEn.sousTitre, 'claude-code requested by Gemini');

  setAppLanguage('fr');
});

test('isPendingInviteForCurrentUser matches owner_user_id and falls back to owner_name', () => {
  const ev = { owner_user_id: 5, owner_name: 'OwnerOne' };
  assert.equal(EV.isPendingInviteForCurrentUser(ev, { id: 5, login: 'other', display_name: 'Other' }), true);
  assert.equal(EV.isPendingInviteForCurrentUser(ev, { id: 9, login: 'ownerone', display_name: 'OwnerOne' }), false);
  assert.equal(EV.isPendingInviteForCurrentUser(ev, { id: null, login: 'ownerone', display_name: 'Other' }), true);
  assert.equal(EV.isPendingInviteForCurrentUser(ev, { id: null, login: 'other', display_name: 'OwnerOne' }), true);
  assert.equal(EV.isPendingInviteForCurrentUser(ev, { id: null, login: 'other', display_name: 'Other' }), false);
  assert.equal(EV.isPendingInviteForCurrentUser(ev, null), false);
});

test('groupTeamParticipants and pendingInviteMeta build the 3rd Pending group cleanly', () => {
  setAppLanguage('fr');
  const participants = [
    { handle: 'member1', agent_type: 'humain' },
    { handle: 'gemini@host', agent_type: 'gemini' },
  ];
  const pendingInvites = [
    {
      id: 88,
      target_agent_id: 12,
      target_agent_name: 'claude-code',
      owner_user_id: 5,
      owner_name: 'OwnerOne',
      requester_handle: 'gemini@host',
      created_at: '2026-12-04T05:10:00Z',
      can_decide: true,
    },
  ];
  const grouped = L.groupTeamParticipants(participants, 'humain', pendingInvites);
  assert.equal(grouped.humans.length, 1);
  assert.equal(grouped.agents.length, 1);
  assert.equal(grouped.pending.length, 1);
  assert.equal(grouped.pending[0].agentName, 'claude-code');
  assert.equal(grouped.pending[0].canDecide, true);
  assert.equal(grouped.pending[0].subtitle, 'privé · demandé par gemini · attend OwnerOne');

  setAppLanguage('en');
  const enMeta = L.pendingInviteMeta(pendingInvites[0]);
  assert.equal(enMeta.subtitle, 'private · requested by gemini · awaiting OwnerOne');
  setAppLanguage('fr');
});

test('UI modules wire pending-invites decide endpoint, participants pending group, and /for-you links', () => {
  const forYouJs = ['js/for-you.js', 'js/for-you-governance.js']
    .map((rel) => readFileSync(STATIC + rel, 'utf8')).join('\n');
  assert.match(forYouJs, /\/api\/v3\/ui\/pending-invites\/\$\{inv\.id\}\/decide/);
  assert.match(forYouJs, /action:\s*'thread_only'/);
  assert.match(forYouJs, /action:\s*'lend_team',\s*direction:\s*'both'/);
  assert.match(forYouJs, /action:\s*'refuse'/);

  const participantsJs = readFileSync(STATIC + 'js/participants.js', 'utf8');
  assert.match(participantsJs, /ppl-group-pending/);
  assert.match(participantsJs, /href:\s*'\/for-you'/);

  const messagesJs = ['js/messages.js', 'js/messages-events.js']
    .map((rel) => readFileSync(STATIC + rel, 'utf8')).join('\n');
  assert.match(messagesJs, /invite_pending/);
  assert.match(messagesJs, /isPendingInviteForCurrentUser/);
  assert.match(messagesJs, /href:\s*'\/for-you'/);
});
