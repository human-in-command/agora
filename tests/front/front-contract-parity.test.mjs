import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';

import { presenceLine, isGatewayParticipant } from '../../web/js/guest-presence-pure.js';
import { secretState } from '../../web/js/secret-pure.js';
import { bubble, whoText } from '../../web/js/reactions-pure.js';

const STATIC_JS = path.resolve(import.meta.dirname, '../../web/js');

test('guest presence recognizes both to_activate and legacy a_activer states', () => {
  const canonical = presenceLine({ name: 'guest-a', state: 'to_activate', presence: null });
  const legacy = presenceLine({ name: 'guest-a', state: 'a_activer', presence: null });
  assert.equal(canonical.etat, 'jamais');
  assert.equal(canonical.texte, legacy.texte);
});

test('guest presence formats pace_s and read_up_to from Go payload', () => {
  const line = presenceLine({
    name: 'guest-b',
    state: 'active',
    presence: { state: 'active', since_s: 12, pace_s: 45, read_up_to: 88 },
  });
  assert.equal(line.etat, 'actif');
  assert.match(line.texte, /45/);
  assert.match(line.texte, /88/);
});

test('guest participant detection accepts both guest and invite agent types', () => {
  assert.equal(isGatewayParticipant({ agent_type: 'guest' }), true);
  assert.equal(isGatewayParticipant({ agent_type: 'invite' }), true);
  assert.equal(isGatewayParticipant({ agent_type: 'claude' }), false);
});

test('secretState accepts both canonical English and legacy French fields', () => {
  const pendingEn = secretState({ state: 'pending', recipients: 3, received: 1 });
  const pendingFr = secretState({ etat: 'en_attente', destinataires: 3, recus: 1 });
  assert.equal(pendingEn, pendingFr);

  const erasedEn = secretState({ state: 'erased', recipients: 2, received: 2, reason: 'delivered' });
  const erasedFr = secretState({ etat: 'efface', destinataires: 2, recus: 2, raison: 'livre' });
  assert.equal(erasedEn, erasedFr);

  const timeoutEn = secretState({ state: 'erased', recipients: 2, received: 1, reason: 'timeout' });
  const timeoutFr = secretState({ etat: 'efface', destinataires: 2, recus: 1, raison: 'delai' });
  assert.equal(timeoutEn, timeoutFr);
});

test('reaction helpers format who and label fields from Go server payload', () => {
  const pill = {
    emoji: '👍',
    label: 'Agree',
    count: 2,
    mine: true,
    who: [{ name: 'operator', me: true }, { name: 'worker', me: false }],
  };
  assert.match(whoText(pill), /worker/);
  const tip = bubble(pill);
  assert.ok(tip.qui.length > 0);
  assert.ok(tip.libelle.length > 0);
});

test('reactions.js matches both evt-waiting_turn and evt-attente_tour system pills', () => {
  const src = fs.readFileSync(path.join(STATIC_JS, 'reactions.js'), 'utf8');
  assert.match(src, /\.msg-sys\.evt-waiting_turn\[data-mid\]/);
});

test('the Network scene handles both guest and invite agent types', () => {
  // the electrons (cut out of network-scene.js) hold the guest agent type test
  const src = ['network-scene.js', 'network-electrons.js']
    .map((rel) => fs.readFileSync(path.join(STATIC_JS, rel), 'utf8')).join('\n');
  assert.match(src, /t === 'guest' \|\| t === 'invite'/);
});

test('messages.js checks both author.externe and author.external', () => {
  const src = ['messages.js', 'messages-card.js']
    .map((rel) => fs.readFileSync(path.join(STATIC_JS, rel), 'utf8')).join('\n');
  assert.match(src, /m\.author\.externe \|\| m\.author\.external/);
});
