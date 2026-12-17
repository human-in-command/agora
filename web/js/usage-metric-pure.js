// @ts-check
/*
 * Odea v2 — usage-metric-pure.js: the metric the Usage screen can really show.
 * Pure: zero DOM, unit-tested (tests/front/usage-short-windows-961.test.mjs).
 */

/**
 * The quota share needs two readings of a meter, which a short period may not hold:
 * without any, the screen shows the active tokens, always measured, instead of zeros.
 * @param {Array<{quota_share_pct?: number|null}>|null|undefined} rows the consuming sessions
 * @param {string} wanted the metric the operator chose @returns {string}
 */
export function measuredMetric(rows, wanted) {
  if (wanted !== 'quota' || !rows || !rows.length) return wanted;
  return rows.some((s) => s && s.quota_share_pct != null) ? wanted : 'active';
}
