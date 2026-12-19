// @ts-check
/*
 * Odea v2 — usage-metric-pure.js: the metric the Usage screen can really show.
 * Pure: zero DOM, unit-tested (tests/front/usage-short-windows-961.test.mjs).
 */

import { rowMetricValue } from './usage-investigation-pure.js';
import { summarizeCalls } from './usage-calls-pure.js';

/**
 * The quota share needs two readings of a meter, which a short period may not hold:
 * without any, the screen shows the model calls when some tool reports them, else the
 * tokens outside cache: a tool without a call counter would only read zeros.
 * @param {Array<{quota_share_pct?: number|null}>|null|undefined} rows the consuming sessions
 * @param {string} wanted the metric the operator chose @returns {string}
 */
export function measuredMetric(rows, wanted) {
  if (wanted !== 'quota' || !rows || !rows.length) return wanted;
  if (rows.some((s) => s && s.quota_share_pct != null)) return wanted;
  return summarizeCalls(rows).measured ? 'requests' : 'active';
}

/**
 * The groups of a dimension, the biggest first under the metric shown: who gets a color
 * follows what the chart draws.
 * @param {Array<any>|null|undefined} rows @param {(s: any) => string|number|null} dimOf
 * @param {string} [metric] @returns {Array<any>}
 */
export function keysByMetric(rows, dimOf, metric = 'raw') {
  const sums = new Map();
  for (const s of rows || []) {
    const key = dimOf(s);
    if (key == null || key === '') continue;
    sums.set(key, (sums.get(key) || 0) + rowMetricValue(s, metric));
  }
  return [...sums].filter(([, v]) => v > 0).sort((a, b) => b[1] - a[1]).map(([key]) => key);
}
