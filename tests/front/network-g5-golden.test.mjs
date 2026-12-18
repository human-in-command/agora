// The golden positions of layoutG5: the fixtures were captured from the function as it was
// on main (tests/front/fixtures/g5-*.json), before any of its code moved; the cold ones were
// recaptured when the crown began to order its islands around the human (network-g5-around-pure.js). Every branch is
// covered — the cold crown, the cold B2 perimeter, the anchored second run, an island lost
// (ghost, shrink, glide at start/mid/end), an island arriving, a tightened ring — and each
// chain feeds the previous run's memoire back, like the view does between two ticks.
//
// The comparison is bit-exact: layoutG5 is deterministic (its clock is a setting), so the
// same operations in the same order give the same floats. A moved pixel is a different
// float and this file goes red.
//
// COMMAND (from the repository root):
//   node --test tests/front/network-g5-golden.test.mjs

import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, readdirSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { layoutG5 } from '../../web/js/network-g5-pure.js';

const DIR = fileURLToPath(new URL('./fixtures/', import.meta.url));

/** Maps and the structures built on them, as plain JSON. */
const canon = (v) => {
  if (v instanceof Map) return { __map: [...v.entries()].map(([k, val]) => [canon(k), canon(val)]) };
  if (Array.isArray(v)) return v.map(canon);
  if (v && typeof v === 'object') {
    const out = {};
    for (const k of Object.keys(v).sort()) out[k] = canon(v[k]);
    return out;
  }
  return v;
};

const files = readdirSync(DIR).filter((f) => f.startsWith('g5-') && f.endsWith('.json'));
assert.ok(files.length >= 6, `expected the g5 fixtures, found ${files.length}`);

for (const f of files) {
  const fx = JSON.parse(readFileSync(DIR + f, 'utf8'));
  test(`layoutG5 keeps the drawn positions to the pixel (${fx.name})`, () => {
    let memoire = null;
    fx.steps.forEach((step, i) => {
      const out = layoutG5(step.entry, memoire ? { ...step.settings, memoire } : step.settings);
      assert.deepEqual(canon(out), step.expected, `step ${i + 1} of ${fx.name} moved`);
      memoire = out.memoire;
    });
  });
}
