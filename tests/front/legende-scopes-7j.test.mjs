// The multi-scope 7-day curve: the legend shows only the colored dot and the short scope
// label (no peak percentage), and every superposed curve shares one vertical scale.
// plans.js needs a DOM, so this test checks the source of the two functions.
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const src = readFileSync(new URL('../../web/js/plans.js', import.meta.url), 'utf8');
const start = src.indexOf('function weekCurveScopes(');
const scopesFn = src.slice(start, src.indexOf('\nfunction ', start + 1));
const legIdx = src.indexOf("'pl-pop-curve-leg'");
const legend = src.slice(legIdx, src.indexOf('} else if (curve)', legIdx));

test('legend omits the peak percentage', () => {
  assert.ok(legIdx > 0);
  assert.doesNotMatch(legend, /formatPercent/);
  assert.doesNotMatch(legend, /l\.peak/);
  assert.match(legend, /scopeLabel\(l\.scope, \{ short: true \}\)/);
});

test('scope curves share one vertical scale', () => {
  assert.match(scopesFn, /const sharedPeak = Math\.max\(1, \.\.\.curves\.map\(\(c\) => c\.peak \|\| 0\)\)/);
  assert.match(scopesFn, /v \/ sharedPeak/);
  assert.doesNotMatch(scopesFn, /c\.peak \|\| 1/);
});
