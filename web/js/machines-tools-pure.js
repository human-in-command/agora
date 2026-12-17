// @ts-check
/*
 * Odea v2 — machines-tools-pure.js: the order of the proposed tools and the default choice, never a deprecated one, and the short quota summary of a tool. It reads nothing of the other machine modules: layer 0.
 *
 * Pure logic: neither DOM nor network.
 */

import { tp } from './i18n-pure.js';
import { prevails } from './plan-metering.js';
import { quotaGaugeClass } from './account-quota-pure.js';

// -- order of tools and default choice
// --------------------------------------------------------
//
// The server already sorts (non-deprecated, then decreasing level, then name): offers and
// unavailable of GET /v3/ui/launch, installations and inventory of GET /v3/machines. The
// front end keeps this order. The first proposed tool (no choice made yet) is never a
// deprecated one; a deprecated one alone, or already chosen by the user, stays selectable.

/**
 * The readable mark of a deprecated tool, in the interface language (a function, the
 * language can change after loading).
 */
export const deprecatedMark = () => tp('machines.deprecated');

/** The displayed name, with the mark when the server says the tool is deprecated. */
export function toolLabel(name, deprecated) {
  const n = name || '—';
  return deprecated ? tp('machines.tool_deprecated', { nom: n }) : n;
}

/**
 * The tools of `vus`, in the order of the `references` (offers then unavailable, already
 * sorted). A tool absent from these lists follows, at its first encounter. Not re-ranked by
 * another criterion.
 */
export function toolOrder(seenOnes, referenceList) {
  const rank = new Map();
  for (const o of referenceList || []) {
    const id = o && o.tool;
    if (id && !rank.has(id)) rank.set(id, rank.size);
  }
  const view = [];
  const seen = new Set();
  for (const id of seenOnes || []) {
    if (!id || seen.has(id)) continue;
    seen.add(id);
    view.push(id);
  }
  const knownList = view.filter((id) => rank.has(id)).sort((a, b) => rank.get(a) - rank.get(b));
  return [...knownList, ...view.filter((id) => !rank.has(id))];
}

/**
 * The tool choice. `garder`: a choice already made, kept even if deprecated, as long as it
 * is still proposed and allowed. Otherwise the first non-deprecated one; a lone deprecated
 * one remains the choice. `deprecies` and `interdits`: sets or lists of identifiers.
 */
export function defaultToolChoice(tools, opts) {
  const o = opts || {};
  const set = (x) => (x instanceof Set ? x : new Set(x || []));
  const dep = set(o.deprecies);
  const off = set(o.interdits);
  const list = tools || [];
  const allowed = (id) => !off.has(id);
  if (o.garder && list.includes(o.garder) && allowed(o.garder)) return o.garder;
  return list.find((id) => allowed(id) && !dep.has(id)) || list.find(allowed) || null;
}

/**
 * Inserts the identifiers of `extra` (already sorted by the server) at the place this list
 * gives them relative to the common identifiers. `principal` is also already sorted.
 */
export function mergeToolOrder(main, extra) {
  const out = [];
  const seen = new Set();
  for (const id of main || []) {
    if (!id || seen.has(id)) continue;
    seen.add(id);
    out.push(id);
  }
  const place = () => new Map(out.map((id, i) => [id, i]));
  let ou = place();
  for (const id of extra || []) {
    if (!id || ou.has(id)) continue;
    let before = -1;
    for (const neighbor of extra) {
      if (neighbor === id) break;
      if (ou.has(neighbor)) before = ou.get(neighbor);
    }
    out.splice(before + 1, 0, id);
    ou = place();
  }
  return out;
}

/**
 * The display order of a machine's tools: installations and inventory merged (each already
 * sorted by the server), then tools only seen by a session. `sessions`: `{tool}`.
 */
export function toolsInOrder(installations, inventory, sessions) {
  const ids = (xs) => (xs || []).map((o) => o && o.tool).filter(Boolean);
  const fading = mergeToolOrder(ids(installations), ids(inventory));
  const seen = new Set(fading);
  for (const id of ids(sessions)) {
    if (!seen.has(id)) { fading.push(id); seen.add(id); }
  }
  return fading;
}

/**
 * Short summary of a tool's quota from `GET /api/v3/ui/quotas` (`tool_accounts`), to inform the tool
 * choice before spawning.
 */
export function toolQuota(accounts, tool, machineName = '') {
  if (!tool || !Array.isArray(accounts)) return null;
  const cands = accounts.filter((c) => (c.machines || []).some((p) => p.state !== 'excluded'
    && (p.tools || []).includes(tool) && (!machineName || p.machine === machineName)));
  const cs = cands.length ? cands
    : accounts.filter((c) => (c.machines || []).some((p) => p.state !== 'excluded' && (p.tools || []).includes(tool)));
  if (!cs.length) return null;
  const qs = cs.flatMap((c) => c.quotas || []).filter((q) => q && q.unit !== 'amount' && Number.isFinite(Number(q.utilization)));
  if (!qs.length) return null;
  const windowName = { '5h': '5\u00a0h', week: tp('machines.week_short'), cycle: tp('machines.month') };
  const order = ['5h', 'week', 'cycle'];
  const byWindow = new Map();
  for (const q of qs) {
    const cur = byWindow.get(q.window);
    if (prevails(q, cur)) byWindow.set(q.window, q);
  }
  const retainedOnes = order.filter((f) => byWindow.has(f)).map((f) => byWindow.get(f));
  if (!retainedOnes.length) retainedOnes.push(qs[0]);
  const maxPct = Math.max(...retainedOnes.map((q) => Number(q.utilization)));
  const tier = quotaGaugeClass(maxPct);
  const fmt = (n) => Math.round(Number(n) * 10) / 10;
  const text = retainedOnes.map((q) => `${windowName[q.window] || q.window} ${fmt(q.utilization)}\u00a0%`).join(' · ');
  return { texte: text, niveau: tier };
}
