// Unit and regression tests for emoji reaction palette portal placement:
// - places below the trigger button when space permits,
// - flips above the trigger button when near the bottom viewport edge,
// - clamps horizontally and vertically within viewport padding,
// - verifies portal mounting and fixed positioning in reactions.js / css/reactions.css.
//
// COMMAND (from the repository root):
//   node --test tests/front/reactions-palette-position.test.mjs

import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

const { computePalettePosition } = await import(fileURLToPath(new URL(
  '../../web/js/reactions-pure.js', import.meta.url)));

const reactionsSrc = readFileSync(
  fileURLToPath(new URL('../../web/js/reactions.js', import.meta.url)),
  'utf8',
);
const cssSrc = readFileSync(
  fileURLToPath(new URL('../../web/css/reactions.css', import.meta.url)),
  'utf8',
);

test('places palette below trigger when space below is sufficient', () => {
  const pos = computePalettePosition(
    { top: 200, bottom: 222, left: 500, right: 528 },
    { width: 256, height: 160 },
    { width: 1200, height: 800 },
    { align: 'right' },
  );
  assert.equal(pos.placement, 'below');
  assert.equal(pos.top, 228);
  assert.equal(pos.left, 272);
});

test('flips palette above trigger when near bottom viewport edge', () => {
  const pos = computePalettePosition(
    { top: 720, bottom: 742, left: 500, right: 528 },
    { width: 256, height: 160 },
    { width: 1200, height: 800 },
    { align: 'right' },
  );
  assert.equal(pos.placement, 'above');
  assert.equal(pos.top, 554);
  assert.equal(pos.left, 272);
});

test('flips expanded full emoji picker above trigger when bottom space is too small', () => {
  const pos = computePalettePosition(
    { top: 520, bottom: 542, left: 480, right: 508 },
    { width: 320, height: 420 },
    { width: 1200, height: 800 },
    { align: 'right' },
  );
  assert.equal(pos.placement, 'above');
  assert.equal(pos.top, 94);
  assert.equal(pos.left, 188);
});

test('clamps horizontally to left viewport padding when right-aligned near left edge', () => {
  const pos = computePalettePosition(
    { top: 200, bottom: 222, left: 10, right: 38 },
    { width: 256, height: 160 },
    { width: 1200, height: 800 },
    { align: 'right' },
  );
  assert.equal(pos.left, 8);
  assert.equal(pos.placement, 'below');
});

test('clamps horizontally to right viewport padding when left-aligned near right edge', () => {
  const pos = computePalettePosition(
    { top: 200, bottom: 222, left: 1120, right: 1148 },
    { width: 256, height: 160 },
    { width: 1200, height: 800 },
    { align: 'left' },
  );
  assert.equal(pos.left, 1200 - 256 - 8);
  assert.equal(pos.placement, 'below');
});

test('keeps left >= padding when viewport is narrower than palette', () => {
  const pos = computePalettePosition(
    { top: 100, bottom: 122, left: 40, right: 68 },
    { width: 320, height: 160 },
    { width: 300, height: 600 },
    { align: 'right' },
  );
  assert.equal(pos.left, 8);
});

test('clamps top within viewport when neither above nor below fully fits', () => {
  // More space above than below: flips above and clamps top to padding.
  const above = computePalettePosition(
    { top: 250, bottom: 272, left: 200, right: 228 },
    { width: 256, height: 340 },
    { width: 800, height: 400 },
    { align: 'left' },
  );
  assert.equal(above.placement, 'above');
  assert.equal(above.top, 8);

  // More space below than above: stays below and clamps inside viewport.
  const below = computePalettePosition(
    { top: 40, bottom: 62, left: 200, right: 228 },
    { width: 256, height: 340 },
    { width: 800, height: 400 },
    { align: 'left' },
  );
  assert.equal(below.placement, 'below');
  assert.equal(below.top, 400 - 340 - 8);
});

test('reactions.js mounts desktop palette as a body portal and closes on external scroll', () => {
  assert.match(reactionsSrc, /document\.body\.appendChild\(palette\)/);
  assert.match(reactionsSrc, /computePalettePosition\(/);
  assert.match(reactionsSrc, /document\.addEventListener\('scroll'/);
  assert.match(reactionsSrc, /open\.pal\.contains\(ev\.target\)/);
  assert.match(cssSrc, /\.rx-palette\s*\{\s*position:\s*fixed;\s*z-index:\s*90;/);
  assert.match(cssSrc, /\.rx-palette\.tel\s*\{\s*position:\s*absolute;/);
});
