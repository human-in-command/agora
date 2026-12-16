/*
 * Odea v2 — the user's interface, first-day-pure.js:
 * a newcomer without a machine does not see the machine-only screens (Consumption,
 * Sessions, Subscriptions) nor "Auto handoff", while keeping Machines (where to connect one)
 * and Network (shared team threads) visible. Pure logic, tested by node tests/front/premier-jour.test.mjs;
 * the drawing lives in app.js (class `without-machine` on #app) and odea.css.
 */

// @ts-check

/**
 * Does the response of `/api/v3/machines` (the user's machines only) say "no machine"? An
 * unreadable response removes nothing.
 */
/** @param {{machines?: unknown[]}|null|undefined} d @returns {boolean} */
export function noMachine(d) {
  if (!d || !Array.isArray(d.machines)) return false;
  return d.machines.length === 0;
}
