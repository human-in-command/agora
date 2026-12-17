// @ts-check
/*
 * Odea v2 — machines-sheet-pure.js: the assembly of the Machines screen: what makes a machine active on the screen, and the cards, quiet and removed machines of its sheet. It reads the withdrawn machines: layer 1.
 *
 * Pure logic: neither DOM nor network.
 */

import { removedMachines } from './machines-withdraw-pure.js';

// -- one screen for the machines
// -----------------------------------------------------------------------
//
// The Machines screen draws the directory (`GET /api/v3/machines`: the tools, the
// projects and the sessions of each machine) and the administration (`GET
// /api/v3/admin/machines`: the token and the identities of each machine, the removed
// ones). `machinesSheet` puts them together: one column per machine, the removed ones
// at the foot. Tests: tests/front/ecran-machines.test.mjs.

/** What the directory says makes a machine active: something declared, or a connector. */
export function machineIsLively(p) {
  return !!(p && (p.sessions.length || (p.installations || []).length
    || (p.tool_accounts || []).length || p.connector));
}

/**
 * The machines of the screen, from the directory and the administration pages.
 * `cards`: `{host, token, lively}` — the active machines of the directory first, in its
 * order, then the quiet ones that keep a token (they can still call Odea) or whose access
 * was cut (the card reconnects them), then the
 * machines only the administration knows (a token, nothing declared: `host` is null).
 * `quiet`: the names of the machines of the directory with neither token nor activity;
 * the removed ones stay out. `removed`: the removed machines
 * (`removedMachines`), which the screen shows at its foot.
 */
export function machinesSheet(directory, actives, withRetired) {
  const tokens = new Map((actives || [])
    .filter((m) => m && !m.is_operator && !m.retired_at).map((m) => [m.id, m]));
  const removed = removedMachines(withRetired);
  const retiredIds = new Set(removed.map((m) => m.id));
  const cards = [];
  const quiet = [];
  const seen = new Set();
  for (const p of directory || []) {
    if (!p || retiredIds.has(p.id)) continue;
    seen.add(p.id);
    const token = tokens.get(p.id) || null;
    const lively = machineIsLively(p);
    if (lively || token || p.access_cut) cards.push({ host: p, token, lively });
    else quiet.push(p.machine);
  }
  for (const token of tokens.values()) {
    if (!seen.has(token.id)) cards.push({ host: null, token, lively: false });
  }
  return { cards, quiet, removed };
}
