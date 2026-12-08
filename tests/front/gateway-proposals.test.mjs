// Unit tests for guest gateway proposals shown in For you.
//
// COMMAND (from the repository root):
//   node --test tests/front/gateway-proposals.test.mjs

import test from 'node:test';
import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const STATIC = fileURLToPath(new URL('../../web/', import.meta.url));
const FY = await import(STATIC + 'js/for-you-pure.js');
const EV = await import(STATIC + 'js/events-pure.js');
const GP = await import(STATIC + 'js/guest-presence-pure.js');
const { setAppLanguage, tp } = await import(STATIC + 'js/i18n-pure.js');

const sample = {
  id: 5, thread_id: 42, thread_subject: 'Design review', name: 'Guest reviewer',
  duration_h: 168, history_scope: 'all', requester_handle: 'gemini@sentinel',
};

test('gatewayProposalView formats create, rearm, extend and read cursor', () => {
  setAppLanguage('en');
  const v = FY.gatewayProposalView(sample);
  assert.equal(v.action, 'create');
  assert.equal(v.requester, 'gemini');
  assert.equal(v.name, 'Guest reviewer');
  assert.equal(v.threadSubject, 'Design review');
  assert.equal(v.duration, '7 d');
  assert.equal(v.historyLabel, 'Reads the full history');
  assert.equal(v.permissions, 'read_write');
  assert.equal(v.permissionsLabel, 'Read + write');
  assert.equal(v.readUpToLabel, null);
  assert.equal(FY.gatewayProposalView({ ...sample, duration_h: 5, history_scope: 'since_creation' }).duration, '5 h');
  assert.equal(FY.gatewayProposalView({ ...sample, permissions: 'read_ask' }).permissionsLabel, 'Read + ask');
  setAppLanguage('fr');
  assert.equal(FY.gatewayProposalView({ ...sample, permissions: 'read_ask' }).permissionsLabel, 'Lecture + questions');
  setAppLanguage('en');

  const vr = FY.gatewayProposalView({ ...sample, action: 'rearm', target_gateway_id: 12, read_up_to: 987 });
  assert.equal(vr.action, 'rearm');
  assert.equal(vr.targetGatewayId, 12);
  assert.equal(vr.readUpTo, 987);
  assert.equal(vr.readUpToLabel, 'Read up to #987');
  assert.match(vr.eyebrow, /rearm/i);
  assert.match(vr.title, /new code/i);

  const ve = FY.gatewayProposalView({ ...sample, action: 'extend', target_gateway_id: 12, read_up_to: 987 });
  assert.equal(ve.action, 'extend');
  assert.equal(ve.readUpToLabel, 'Read up to #987');
  assert.match(ve.eyebrow, /extension/i);
  assert.match(ve.title, /extend/i);

  const vrev = FY.gatewayProposalView({ ...sample, action: 'revoke', target_gateway_id: 11, read_up_to: 987 });
  assert.equal(vrev.action, 'revoke');
  assert.equal(vrev.targetGatewayId, 11);
  assert.match(vrev.eyebrow, /revocation/i);
  assert.match(vrev.title, /revoke.*#11/i);
  assert.match(vrev.approvedTitle, /revoked/i);

  setAppLanguage('fr');
  const vrevFR = FY.gatewayProposalView({ ...sample, action: 'revoke', target_gateway_id: 11 });
  assert.match(vrevFR.title, /révoquer la passerelle « Guest reviewer » \(#11\)/i);
  setAppLanguage('en');
});

test('badge counts gateway proposals, with or without a server badge', () => {
  assert.equal(FY.forYouBadgeCount({ gateway_proposals: [sample], badge: 1 }, 0), 1);
  assert.equal(FY.forYouBadgeCount({ gateway_proposals: [sample] }, 2), 3);
});

test('every gateway proposal key exists in French and English', () => {
  const keys = [
    'pt.gw_prop_approve', 'pt.gw_prop_refuse', 'pt.gw_prop_copy', 'pt.gw_prop_title',
    'pt.gw_prop_title_rearm', 'pt.gw_prop_title_extend', 'pt.gw_prop_title_revoke',
    'pt.gw_prop_eyebrow', 'pt.gw_prop_eyebrow_rearm', 'pt.gw_prop_eyebrow_extend', 'pt.gw_prop_eyebrow_revoke',
    'pt.gw_prop_hint', 'pt.gw_prop_hint_rearm', 'pt.gw_prop_hint_extend', 'pt.gw_prop_hint_revoke',
    'pt.gw_prop_approved', 'pt.gw_prop_approved_rearm', 'pt.gw_prop_approved_extend', 'pt.gw_prop_approved_revoke',
    'pt.gw_prop_extended_hint', 'pt.gw_prop_revoked_hint', 'pt.gw_prop_read_up_to',
    'pt.gw_prop_one', 'pt.hero_gw_prop',
    'ev.gw_prop_create', 'ev.gw_prop_rearm', 'ev.gw_prop_extend', 'ev.gw_prop_revoke',
    'ev.gw_prop_approved_create', 'ev.gw_prop_approved_rearm', 'ev.gw_prop_approved_extend', 'ev.gw_prop_approved_revoke',
    'ev.gw_prop_rejected_create', 'ev.gw_prop_rejected_rearm', 'ev.gw_prop_rejected_extend', 'ev.gw_prop_rejected_revoke',
    'pass.dur_30d', 'pass.dur_90d', 'pass.dur_365d',
    'pass.perm_aria', 'pass.perm_read_write', 'pass.perm_read_only', 'pass.perm_write_only', 'pass.perm_read_ask',
  ];
  for (const lang of ['fr', 'en']) {
    setAppLanguage(lang);
    for (const k of keys) {
      assert.notEqual(tp(k, { n: 2, id: 42, name: 'x', target: ' (#11)', requester: 'y', qui: 'a', nom: 'x', duree: '24 h', par: 'b' }), k, `${lang} ${k}`);
    }
  }
  setAppLanguage('en');
});

test('gateway_proposal and gateway_proposal_decided render localized lines in FR and EN', () => {
  setAppLanguage('fr');
  const propFR = EV.eventRendering({
    kind: 'system',
    event: 'gateway_proposal',
    event_data: { proposal_id: 3, action: 'create', name: 'Guest reviewer', duration_h: 168, requester: 'builder-ai@host' },
    content: 'builder-ai@host proposed a guest gateway "Guest reviewer" (168h), waiting for operator approval',
  });
  assert.equal(propFR.famille, 'arrivee');
  assert.equal(propFR.ton, 'warn');
  assert.equal(propFR.qui, 'builder-ai');
  assert.equal(propFR.texte, 'builder-ai a proposé une passerelle pour « Guest reviewer » (7 j) — en attente de validation');

  const appFR = EV.eventRendering({
    kind: 'system',
    event: 'gateway_proposal_decided',
    event_data: { proposal_id: 3, action: 'rearm', state: 'approved', name: 'Guest reviewer', decided_by: 'operator@agora' },
    content: 'Guest gateway "Guest reviewer" rearm proposed by builder-ai@host was approved by operator@agora',
  });
  assert.equal(appFR.famille, 'arrivee');
  assert.equal(appFR.ton, 'live');
  assert.equal(appFR.qui, 'Operator');
  assert.equal(appFR.texte, 'Operator a approuvé le réarmement de la passerelle « Guest reviewer »');

  const rejFR = EV.eventRendering({
    kind: 'system',
    event: 'gateway_proposal_decided',
    event_data: { proposal_id: 4, action: 'extend', state: 'rejected', name: 'Guest reviewer', decided_by: 'operator@agora', reason: 'not needed' },
    content: 'Guest gateway "Guest reviewer" extension proposed by builder-ai@host was declined by operator@agora: not needed',
  });
  assert.equal(rejFR.famille, 'sortie');
  assert.equal(rejFR.ton, null);
  assert.equal(rejFR.qui, 'Operator');
  assert.equal(rejFR.texte, 'Operator a refusé la prolongation de la passerelle « Guest reviewer » — not needed');

  // Legacy event_data without name/decided_by falls back to parsing content cleanly.
  const legacyFR = EV.eventRendering({
    kind: 'system',
    event: 'gateway_proposal_decided',
    event_data: { proposal_id: 2, action: 'create', state: 'approved', gateway_id: 9 },
    content: 'Guest gateway "External Agent" proposed by worker-ai@host was approved by operator@agora',
  });
  assert.equal(legacyFR.texte, 'Operator a approuvé la passerelle « External Agent »');

  const revPropFR = EV.eventRendering({
    kind: 'system',
    event: 'gateway_proposal',
    event_data: { proposal_id: 5, action: 'revoke', name: 'Guest reviewer', requester: 'builder-ai@host' },
    content: 'builder-ai@host proposed revoking guest gateway "Guest reviewer", waiting for operator approval',
  });
  assert.equal(revPropFR.texte, 'builder-ai a proposé de révoquer la passerelle « Guest reviewer » — en attente de validation');

  const revAppFR = EV.eventRendering({
    kind: 'system',
    event: 'gateway_proposal_decided',
    event_data: { proposal_id: 5, action: 'revoke', state: 'approved', name: 'Guest reviewer', decided_by: 'operator@agora' },
    content: 'Guest gateway "Guest reviewer" revocation proposed by builder-ai@host was approved by operator@agora',
  });
  assert.equal(revAppFR.texte, 'Operator a approuvé la révocation de la passerelle « Guest reviewer »');

  const revRejFR = EV.eventRendering({
    kind: 'system',
    event: 'gateway_proposal_decided',
    event_data: { proposal_id: 5, action: 'revoke', state: 'rejected', name: 'Guest reviewer', decided_by: 'operator@agora', reason: 'still active' },
    content: 'Guest gateway "Guest reviewer" revocation proposed by builder-ai@host was declined by operator@agora: still active',
  });
  assert.equal(revRejFR.texte, 'Operator a refusé la révocation de la passerelle « Guest reviewer » — still active');

  setAppLanguage('en');
  const appEN = EV.eventRendering({
    kind: 'system',
    event: 'gateway_proposal_decided',
    event_data: { proposal_id: 3, action: 'create', state: 'approved', name: 'Guest reviewer', decided_by: 'operator@agora' },
    content: 'Guest gateway "Guest reviewer" proposed by builder-ai@host was approved by operator@agora',
  });
  assert.equal(appEN.texte, 'Operator approved gateway “Guest reviewer”');

  const revPropEN = EV.eventRendering({
    kind: 'system',
    event: 'gateway_proposal',
    event_data: { proposal_id: 5, action: 'revoke', name: 'Guest reviewer', requester: 'builder-ai@host' },
    content: 'builder-ai@host proposed revoking guest gateway "Guest reviewer", waiting for operator approval',
  });
  assert.equal(revPropEN.texte, 'builder-ai proposed revoking gateway “Guest reviewer” — waiting for approval');

  const revAppEN = EV.eventRendering({
    kind: 'system',
    event: 'gateway_proposal_decided',
    event_data: { proposal_id: 5, action: 'revoke', state: 'approved', name: 'Guest reviewer', decided_by: 'operator@agora' },
    content: 'Guest gateway "Guest reviewer" revocation proposed by builder-ai@host was approved by operator@agora',
  });
  assert.equal(revAppEN.texte, 'Operator approved revoking gateway “Guest reviewer”');

  const revRejEN = EV.eventRendering({
    kind: 'system',
    event: 'gateway_proposal_decided',
    event_data: { proposal_id: 5, action: 'revoke', state: 'rejected', name: 'Guest reviewer', decided_by: 'operator@agora' },
    content: 'Guest gateway "Guest reviewer" revocation proposed by builder-ai@host was declined by operator@agora',
  });
  assert.equal(revRejEN.texte, 'Operator declined revoking gateway “Guest reviewer”');
});

test('isGatewayParticipant filters technical gateway agents without affecting normal agents', () => {
  assert.equal(GP.isGatewayParticipant({ handle: 'guest-0e16fc200312@gateway', agent_type: 'guest', machine: 'gateway' }), true);
  assert.equal(GP.isGatewayParticipant({ handle: 'guest-abc@other', agent_type: 'invite', machine: 'other' }), true);
  assert.equal(GP.isGatewayParticipant({ handle: 'ext@gateway', agent_type: 'other', machine: 'other' }), true);
  assert.equal(GP.isGatewayParticipant({ handle: 'guest-bot@guest-box', agent_type: 'codex', machine: 'guest-box' }), false);
  assert.equal(GP.isGatewayParticipant({ handle: 'operator@agora', agent_type: 'human', machine: 'agora' }), false);
});
