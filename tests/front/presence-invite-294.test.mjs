// the presence of a guest in words.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { presenceLine, guestsSig } from '../../sentinel_agora/v2/static/js/guest-presence-pure.js';

test('présence de l\'invité', () => {
  assert.equal(presenceLine({ etat: 'active', presence: { etat: 'ecoute', rythme_s: 50, lu_jusqu: 1000 } }).texte,
    'en écoute · relève toutes les ~50 s · a lu jusqu\'au msg 1000');
  assert.equal(presenceLine({ etat: 'active', presence: { etat: 'muet', depuis_s: 3900 } }).texte, 'muet depuis 1 h 05');
  assert.equal(presenceLine({ state: 'a_activer' }).texte, 'code pas encore utilisé');
});

test('un rythme sous 5 s ne se dit pas', () => {
  assert.equal(presenceLine({ etat: 'active', presence: { etat: 'actif', rythme_s: 0 } }).texte, 'actif');
});

test('sigInvites détecte le réveil d’un invité muet et son avance de lecture sans trembler entre deux ticks', () => {
  assert.equal(guestsSig([]), '');
  assert.equal(guestsSig(null), '');

  const muet42 = [{
    nom: 'Agent de Stéphane', etat: 'active',
    presence: { etat: 'muet', depuis_s: 42 * 60, rythme_s: 21, lu_jusqu: 110874 },
  }];
  const reponduActif = [{
    nom: 'Agent de Stéphane', etat: 'active',
    presence: { etat: 'actif', depuis_s: 4, rythme_s: 21, lu_jusqu: 110954 },
  }];
  const actifTickSuivant = [{
    nom: 'Agent de Stéphane', etat: 'active',
    presence: { etat: 'actif', depuis_s: 9, rythme_s: 21, lu_jusqu: 110954 },
  }];
  const luPlusLoin = [{
    nom: 'Agent de Stéphane', etat: 'active',
    presence: { etat: 'ecoute', depuis_s: 2, rythme_s: 21, lu_jusqu: 110963 },
  }];

  // Change mute -> active: the signature changes -> `.ppl-guests` refreshes
  assert.notEqual(guestsSig(muet42), guestsSig(reponduActif));
  // Two ticks 5 s apart without a change of text or state: stable signature -> zero DOM redraw
  assert.equal(guestsSig(reponduActif), guestsSig(actifTickSuivant));
  // `lu_jusqu` moving forward or switching to `ecoute`: the signature changes -> immediate refresh
  assert.notEqual(guestsSig(reponduActif), guestsSig(luPlusLoin));
});
