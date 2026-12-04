import test from 'node:test';
import assert from 'node:assert/strict';
import * as T from '../../sentinel_agora/v2/static/js/tints-pure.js';

const EDITORIAL_SLOTS = [
  '#6fb6ff', '#b79bff', '#ff8fbf', '#ff9a63', '#4fd3e6', '#a9b9d6', '#d48bf0',
  '#6fb6ff', '#b79bff', '#ff8fbf', '#ff9a63', '#4fd3e6', '#a9b9d6', '#d48bf0',
];

test('createTints uses custom Editorial slot palette when resolver returns one and keeps free colors winning', () => {
  let active = EDITORIAL_SLOTS;
  const reg = T.createTints((i, pal) => T.sessionFold(i, T.DARK_BACKGROUNDS, pal), T.DARK_BACKGROUNDS, () => active);
  reg.poser({
    slots: { 'repo-a': 2, 'repo-b': 6, 'repo-free': 2 },
    colors: { 'repo-free': '#e9c46f' },
    takeovers: {},
  });

  // Slot 2 in Editorial is rose (#ff8fbf), NOT Halo teal (#1acaa4)
  assert.equal(reg.couleur('s1', 'repo-a'), '#ff8fbf');
  // Slot 6 in Editorial is orchid (#d48bf0), NOT Halo anise green (#90c045)
  assert.equal(reg.couleur('s2', 'repo-b'), '#d48bf0');
  // Human free color always wins over slot
  assert.equal(reg.couleur('s3', 'repo-free'), '#e9c46f');
  // Fallback without repo uses Editorial palette instead of Halo greens
  assert.equal(reg.couleur('s4', ''), '#6fb6ff');
  // Contrast holds >= 4.5:1 on all dark backgrounds
  for (const col of [reg.couleur('s1', 'repo-a'), reg.couleur('s2', 'repo-b'), reg.couleur('s3', 'repo-free')]) {
    for (const bg of T.DARK_BACKGROUNDS) {
      assert.ok(T.contrast(col, bg) >= T.CONTRAST_MIN, `${col} on ${bg}`);
    }
  }

  // Switching away from Editorial restores Halo SLOT_COLORS immediately
  active = null;
  assert.equal(reg.couleur('s1', 'repo-a'), T.SLOT_COLORS[2]);
});

test('createTints maintains WCAG AA contrast on light backgrounds with Editorial slot palette', () => {
  const reg = T.createTints((i, pal) => T.sessionFold(i, T.LIGHT_BACKGROUNDS, pal), T.LIGHT_BACKGROUNDS, () => EDITORIAL_SLOTS);
  reg.poser({ slots: { 'repo-a': 0, 'repo-b': 3 }, colors: {}, takeovers: {} });
  const c0 = reg.couleur('s1', 'repo-a');
  const c3 = reg.couleur('s2', 'repo-b');
  for (const col of [c0, c3]) {
    for (const bg of T.LIGHT_BACKGROUNDS) {
      assert.ok(T.contrast(col, bg) >= T.CONTRAST_MIN, `${col} on ${bg}`);
    }
  }
});
