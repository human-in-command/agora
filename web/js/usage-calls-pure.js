// @ts-check
/*
 * Odea v2 — usage-calls-pure.js: which sessions really measure their model calls.
 * A tool that reports tokens without a call counter makes the server mark its sessions
 * `requests_measure: 'not_reported'` (domain.RequestsMeasure): their `requests` says
 * nothing, so no total, average or share counts it as zero. Never a tool name here.
 * Pure: zero DOM, unit-tested (tests/front/usage-calls-not-measured-1104.test.mjs).
 */

/** The server's closed list: `measured` or `not_reported` (absent reads as measured). */
export const CALLS_NOT_REPORTED = 'not_reported';

/** @param {Record<string, any>|null|undefined} s any usage row: only `requests_measure` is read @returns {boolean} */
export function callsReported(s) {
  return !!s && s.requests_measure !== CALLS_NOT_REPORTED;
}

/**
 * Model calls summed over the sessions that report them, with how many do not.
 * @param {Array<Record<string, any>>|null|undefined} rows any usage rows: `requests`, `requests_measure`
 * @returns {{calls: number, reportedRows: number, unreportedRows: number, measured: boolean}}
 */
export function summarizeCalls(rows) {
  let calls = 0;
  let reportedRows = 0;
  let unreportedRows = 0;
  for (const s of rows || []) {
    if (!s) continue;
    if (callsReported(s)) { calls += Number(s.requests) || 0; reportedRows += 1; } else unreportedRows += 1;
  }
  return { calls, reportedRows, unreportedRows, measured: reportedRows > 0 };
}
