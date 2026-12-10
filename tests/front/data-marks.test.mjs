// Unit tests of the owner's data marks (#211): the ZDR and "supervised" buttons of a
// subscription card.
//
// COMMAND (from the repository root):
//   node --test tests/front/data-marks.test.mjs

import { test } from 'node:test';
import assert from 'node:assert/strict';

import { accountMarkToggles } from '../../web/js/machines-pure.js';
import { setAppLanguage } from '../../web/js/i18n-pure.js';

test('a subscription nobody marked shows no mark in place', () => {
  setAppLanguage('fr');
  for (const account of [{ label: 'Max' }, { label: 'Max', zdr: 'unknown', supervised: false }, null]) {
    const m = accountMarkToggles(account);
    assert.deepEqual(m.zdr.map((b) => [b.label, b.on, b.body]), [
      ['oui', false, { zdr: 'yes' }],
      ['non', false, { zdr: 'no' }],
    ]);
    assert.equal(m.supervised.on, false);
    assert.deepEqual(m.supervised.body, { supervised: true });
    assert.match(m.zdrTip, /non précisé/);
  }
});

test('clicking a mark in place lifts it', () => {
  setAppLanguage('en');
  const m = accountMarkToggles({ label: 'Team', zdr: 'yes', supervised: true });
  assert.deepEqual(m.zdr.map((b) => [b.on, b.body]), [
    [true, { zdr: 'unknown' }],
    [false, { zdr: 'no' }],
  ]);
  assert.equal(m.zdr[0].cssClass, 'cp-mark on');
  assert.equal(m.supervised.label, '✓ Supervised');
  assert.deepEqual(m.supervised.body, { supervised: false });
  assert.match(m.zdr[0].ariaLabel, /Team/);
});
