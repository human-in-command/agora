// Pure unit tests: what the card of a cut tool shows of its reconnection, step by
// step.
//
// COMMAND (from the repository root):
//   node --test tests/front/reconnecter-207.test.mjs

import assert from 'node:assert/strict';
import { test } from 'node:test';
import { reconnectState } from '../../web/js/for-you-pure.js';

test('sans flux : le bouton Reconnecter', () => {
  assert.deepEqual(reconnectState(null, 'sentinel'),
    { vue: 'bouton', bouton: 'Reconnecter', ligne: '', suivre: false });
});

test('les étapes en cours se suivent, la page puis le code', () => {
  assert.equal(reconnectState({ step: 'request' }, 'sentinel').ligne, 'Lancement du login sur sentinel…');
  const reqAlias = reconnectState({ step: 'requested' }, 'sentinel');
  assert.equal(reqAlias.vue, 'attente');
  assert.equal(reqAlias.suivre, true);
  assert.equal(reqAlias.ligne, 'Lancement du login sur sentinel…');
  const lien = reconnectState({ step: 'link', awaiting_code: true }, 'sentinel');
  assert.equal(lien.vue, 'lien');
  assert.ok(lien.code && lien.suivre && lien.annuler);
  // ZCode, Cursor: nothing to copy back, the machine waits for the login to finish.
  const attente = reconnectState({ step: 'link', awaiting_code: false }, 'sentinel');
  assert.equal(attente.code, false);
  assert.match(attente.ligne, /J’attends/);
  assert.match(attente.ligne, /la carte se fermera seule/);
  const v = reconnectState({ step: 'verification' }, 'sentinel');
  assert.equal(v.vue, 'attente');
  assert.equal(v.annuler, false);
});

test('les issues : fait, échec à recommencer', () => {
  const f = reconnectState({ step: 'done', message: 'Claude est reconnecté' }, 'sentinel');
  assert.equal(f.vue, 'fait');
  assert.equal(f.suivre, false);
  assert.match(f.ligne, /^✓ Claude est reconnecté/);
  const e = reconnectState({ step: 'failed', message: 'le code n’a pas été accepté' }, 'sentinel');
  assert.deepEqual([e.vue, e.bouton, e.erreur, e.ligne],
    ['bouton', 'Recommencer', true, 'Échec : le code n’a pas été accepté']);
  assert.equal(reconnectState({ step: 'cancelled' }).erreur, false);
  assert.equal(reconnectState({ step: 'expired', message: 'aucun code collé à temps' }).ligne,
    'Expiré : aucun code collé à temps');
});
