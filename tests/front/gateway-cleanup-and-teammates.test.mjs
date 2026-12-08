// Unit tests for guest gateway UI cleanup (history accordion, non-alarmist presence,
// discreet revoke) and human teammate enhancements (3D elevation, last message, tooltip,
// participants panel).
//
// COMMAND (from the repository root):
//   node --test tests/front/gateway-cleanup-and-teammates.test.mjs

import assert from 'node:assert/strict';
import { test } from 'node:test';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

const staticPath = (rel) => fileURLToPath(new URL(`../../web/${rel}`, import.meta.url));
const I = await import(staticPath('js/i18n-pure.js'));
const GW = await import(staticPath('js/gateway-pure.js'));
const GP = await import(staticPath('js/guest-presence-pure.js'));
const HP = await import(staticPath('js/human-presence-pure.js'));
const S = await import(staticPath('js/share-pure.js'));
const G5 = await import(staticPath('js/network-g5-pure.js'));

test('FR/EN i18n parity for new gateway history and human last-message keys', () => {
  const keys = [
    'presence.last_call',
    'presence.actif',
    'pass.history',
    'pass.none_active',
    'hp.last_msg',
    'hp.no_msg',
    'hp.days',
  ];
  for (const k of keys) {
    assert.ok(I.DICT.fr[k], `missing FR key: ${k}`);
    assert.ok(I.DICT.en[k], `missing EN key: ${k}`);
  }
  assert.equal(I.translate('fr', 'pass.history', { n: 3 }), 'Historique (3)');
  assert.equal(I.translate('en', 'pass.history', { n: 3 }), 'History (3)');
  assert.equal(I.translate('fr', 'presence.last_call', { duree: '12 min' }), 'Dernier appel il y a 12 min');
  assert.equal(I.translate('en', 'presence.last_call', { duree: '12 min' }), 'Last call 12 min ago');
  assert.equal(I.translate('fr', 'hp.last_msg', { duree: '3 j' }), 'Dernier message il y a 3 j');
  assert.equal(I.translate('en', 'hp.last_msg', { duree: '3 d' }), 'Last message 3 d ago');
  assert.equal(I.translate('fr', 'hp.no_msg'), 'Aucun message');
  assert.equal(I.translate('en', 'hp.no_msg'), 'No message yet');
});

test('partitionGateways separates active/pending gateways from revoked/expired history', () => {
  const { active, history } = GW.partitionGateways([
    { id: 1, state: 'active' },
    { id: 2, state: 'revoked' },
    { id: 3, state: 'to_activate' },
    { id: 4, state: 'expired' },
  ]);
  assert.deepEqual(active.map((g) => g.id), [1, 3]);
  assert.deepEqual(history.map((g) => g.id), [2, 4]);

  const empty = GW.partitionGateways([{ id: 10, state: 'active' }]);
  assert.equal(empty.active.length, 1);
  assert.equal(empty.history.length, 0);
});

test('guest presence uses calm Last call wording and omits noisy interval on passive/on-demand gateways', () => {
  I.setAppLanguage('fr');
  const silent = GP.presenceLine({
    name: 'connector',
    state: 'active',
    permissions: 'read_ask',
    presence: { state: 'silent', since_s: 3600, pace_s: 1800, read_up_to: 42 },
  });
  assert.equal(silent.texte, 'Dernier appel il y a 1 h · a lu jusqu\'au msg 42');
  assert.doesNotMatch(silent.texte, /muet|intervalle/i);

  const onDemandActive = GP.presenceLine({
    name: 'webhook',
    state: 'active',
    permissions: 'write_only',
    presence: { state: 'active', since_s: 10, pace_s: 30 },
  });
  assert.equal(onDemandActive.texte, 'Actif');

  I.setAppLanguage('en');
  const silentEn = GP.presenceLine({
    name: 'connector',
    state: 'active',
    presence: { state: 'silent', since_s: 900, pace_s: 600 },
  });
  assert.equal(silentEn.texte, 'Last call 15 min ago');
  assert.doesNotMatch(silentEn.texte, /silent|quiet|interval/i);
  I.setAppLanguage('fr');
});

test('thread-gateway panel uses collapsed history details and discreet revoke button', () => {
  const js = readFileSync(staticPath('js/thread-gateway.js'), 'utf8');
  assert.match(js, /partitionGateways\(ps\)/);
  assert.match(js, /h\('details', \{ class: 'pass-history' \}/);
  assert.match(js, /btn small pass-revoke/);
  assert.doesNotMatch(js, /btn small danger/);
  const css = readFileSync(staticPath('css/thread-gateway.css'), 'utf8');
  assert.match(css, /\.pass-act \.pass-revoke/);
  assert.match(css, /\.pass-history > summary/);
});

test('humanLastMessageText and humanDetailLine format presence + last message in FR and EN', () => {
  I.setAppLanguage('fr');
  assert.equal(HP.humanLastMessageText('2026-12-07T16:00:00Z', 720), 'Dernier message il y a 12 min');
  assert.equal(HP.humanLastMessageText(null, null), null);
  assert.equal(HP.humanLastMessageText(null, null, { includeEmpty: true }), 'Aucun message');
  assert.deepEqual(
    HP.humanDetailLine({ state: 'online', since_s: 5, online: true }, '2026-12-07T16:00:00Z', 720),
    { etat: 'online', texte: 'En ligne · Dernier message il y a 12 min' },
  );
  assert.deepEqual(
    HP.humanDetailLine({ state: 'recent', since_s: 7200 }, '2026-12-04T16:00:00Z', 3 * 86400),
    { etat: 'recent', texte: 'Vu il y a 2 h · Dernier message il y a 3 j' },
  );

  I.setAppLanguage('en');
  assert.deepEqual(
    HP.humanDetailLine({ state: 'recent', since_s: 7200 }, '2026-12-04T16:00:00Z', 3 * 86400),
    { etat: 'recent', texte: 'Seen 2 h ago · Last message 3 d ago' },
  );
  assert.equal(HP.humanLastMessageText(null, null, { includeEmpty: true }), 'No message yet');
  I.setAppLanguage('fr');
});

test('share model carries last_message_at and last_message_since_s to teammates', () => {
  const model = S.collectB2SharingModel({
    sharing: { active: true },
    teams: [{
      id: 1, name: 'Product', is_default: false,
      members: [
        { user_id: 1, display_name: 'Me', is_me: true },
        {
          user_id: 2, display_name: 'Teammate One', has_machine: false,
          presence: { state: 'online', since_s: 4, online: true },
          last_message_at: '2026-12-07T16:20:00Z',
          last_message_since_s: 600,
        },
      ],
    }],
  }, [], []);
  assert.equal(model.peers.length, 1);
  assert.equal(model.peers[0].lastMessageAt, '2026-12-07T16:20:00Z');
  assert.equal(model.peers[0].lastMessageSinceS, 600);
});

test('3D network places human teammates at the same elevation as the main human user, even without machines', () => {
  const d = G5.layoutG5({
    sessions: [
      { id: 's:my1', repo: 'app', travaille: true, pct: 50, isMine: true },
    ],
    fils: [
      { id: 't:1', msgs: 5, membres: ['s:my1'], humain: true, shared: true, teamId: 2 },
    ],
    humains: [
      { id: 'h:me', invite: false, teammate: false },
      { id: 'h:teammate-2', invite: false, teammate: true, peerName: 'Peer No Machine', fils: ['t:1'] },
    ],
    sharing: {
      teams: [{
        id: 2, name: 'Core',
        peers: [{ handle: 'teammate-2', name: 'Peer No Machine', hasMachine: false }],
      }],
      standalonePeers: [],
      organization: { name: 'Acme' },
    },
  });
  const me = d.humains.get('h:me');
  const peer = d.humains.get('h:teammate-2');
  assert.ok(me && peer);
  assert.equal(peer.y, me.y);
  assert.equal(peer.y, G5.G5.hautHumain);
});

test('network-scene removes no_machine label on teammates and wires last_message_at in tooltip and participants', () => {
  const scene = readFileSync(staticPath('js/network-scene.js'), 'utf8');
  assert.doesNotMatch(scene, /net\.no_machine/);
  assert.match(scene, /humanLastMessageText\(n\.last_message_at, n\.last_message_since_s/);
  const parts = readFileSync(staticPath('js/participants.js'), 'utf8');
  assert.match(parts, /humanLastMessageText\(p\.last_message_at, p\.last_message_since_s/);
});
