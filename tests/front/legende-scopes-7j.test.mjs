// The multi-scope 7-day activity view: one stacked curve per scope in canonical order,
// each scaled to its own peak with its own color dot, short label and peak text, while
// the global header omits a misleading merged peak and keeps the 7-day token tooltip.
// plans-popover.js needs a DOM, so this test checks the source of the two functions.
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const src = readFileSync(new URL('../../web/js/plans-popover.js', import.meta.url), 'utf8');
const start = src.indexOf('function weekCurveScopes(');
const scopesFn = src.slice(start, src.indexOf('\nfunction ', start + 1));
const headIdx = src.indexOf("'pl-pop-trend-head'");
const renderBlock = src.slice(headIdx, src.indexOf('} else if (curve)', headIdx));

test('each scope curve uses its own vertical scale and formats its own peak', () => {
  assert.ok(start > 0);
  assert.match(scopesFn, /stackedScopeCurves\(curves\)/);
  assert.doesNotMatch(scopesFn, /sharedPeak/);
  assert.match(scopesFn, /tp\('forfaits\.credit_peak', \{ pic: formatPercent\(c\.peak, 1\), pas: step \}\)/);
  assert.match(scopesFn, /scopeLabel\(c\.scope, \{ short: true \}\)/);
});

test('multi-scope header omits the merged peak and keeps the 7-day token tooltip', () => {
  assert.ok(headIdx > 0);
  assert.match(renderBlock, /'pl-pop-trend-head', title: scopesDraw \? tokensTip : null/);
  assert.match(renderBlock, /curve && !scopesDraw \? h\('span', \{ text: headRight, title: tokensTip \}\)/);
  assert.match(renderBlock, /: dayHeadRight \? h\('span', \{ text: dayHeadRight \}\) : null/);
});

test('stacked curves render one row per scope and a single shared 7d/24h axis', () => {
  assert.match(renderBlock, /'pl-pop-curves'/);
  assert.match(renderBlock, /'pl-pop-scope-curve'/);
  assert.match(renderBlock, /'pl-pop-scope-curve-peak', text: s\.peakText/);
  assert.match(renderBlock, /'pl-pop-curves-axis'/);
  assert.doesNotMatch(renderBlock, /'pl-pop-curve-leg'/);
});
