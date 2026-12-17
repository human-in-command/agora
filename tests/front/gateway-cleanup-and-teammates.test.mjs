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
