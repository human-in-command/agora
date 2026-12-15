/*
 * Odea v2 — machines-list-pure.js:
 * pure view-model helpers for the compact progressive-disclosure Machines list:
 * view state persistence, per-machine counters, search and status filtering,
 * and client-side pagination for large fleets (20–150+ machines).
 *
 * Pure logic (neither DOM nor network): unit tests in tests/front/machines-list.test.mjs.
 */

// @ts-check

/**
 * Persisted or in-memory view state of the Machines list.
 * @typedef {object} MachineListViewState
 * @property {string|number|null} openMachine
 * @property {string} openTab
 * @property {string} machineQuery
 * @property {string} projectQuery
 * @property {boolean} projectFilterShown
 * @property {string} status
 * @property {boolean} showRights
 * @property {number} limit
 */

/**
 * A pending decision item as `pendingActions()` builds it (machines-view-pure.js).
 * @typedef {object} PendingDecisionItem
 * @property {string} id
 * @property {string} kind
 * @property {number|null} [machineId]
 * @property {string} machine
 * @property {string} label
 * @property {boolean} [enabled]
 * @property {import('../../tests/front/types/api.js').MachineChoiceBody|null} [body]
 */

/**
 * One repository row of a machine host.
 * @typedef {import('../../tests/front/types/api.js').MachineRepository} MachineRepository
 */

/**
 * One tool cell of a machine drawer (`toolsOf(host)`).
 * @typedef {object} MachineToolCell
 * @property {string} outil
 * @property {string} etat
 */

/**
 * The machine host payload: repositories, sessions and tools of one machine.
 * @typedef {object} MachineHost
 * @property {MachineRepository[]} [repositories]
 * @property {Array.<object>} [sessions]
 */

/**
 * One machine column of the list view.
 * @typedef {object} MachineColumn
 * @property {number} id
 * @property {string} name
 * @property {string} [owner]
 * @property {string} [health]
 * @property {MachineHost} [host]
 */

import { foldCard } from './machines-pure.js';

/** Tabs inside an unfolded machine detail drawer, in display order. */
export const MACHINE_TABS = ['tools', 'projects', 'rights', 'advanced'];

/** Status filter keys for the machines toolbar. */
export const MACHINE_STATUS_FILTERS = ['all', 'live', 'away', 'pending'];

/** Number of machine rows revealed per page chunk. */
export const MACHINES_PAGE_SIZE = 25;

/**
 * Merges persisted list view state against the currently visible machine IDs.
 * Drops `openMachine` when that machine is no longer present; `ids == null` keeps all
 * values (used when restoring from sessionStorage before the first fetch).
 */
/** @param {MachineListViewState|null|undefined} prev @param {Array.<string|number>|null} [ids] @returns {MachineListViewState} */
export function mergeListViewState(prev, ids) {
  const p = prev && typeof prev === 'object' ? prev : {};
  const here = (id) => id != null && (ids == null || ids.some((x) => String(x) === String(id)));
  const openTab = MACHINE_TABS.includes(p.openTab) ? p.openTab : 'tools';
  const status = MACHINE_STATUS_FILTERS.includes(p.status) ? p.status : 'all';
  const rawLimit = Number.isInteger(p.limit) && p.limit >= MACHINES_PAGE_SIZE ? p.limit : MACHINES_PAGE_SIZE;
  return {
    openMachine: here(p.openMachine) ? p.openMachine : null,
    openTab,
    machineQuery: typeof p.machineQuery === 'string' ? p.machineQuery : '',
    projectQuery: typeof p.projectQuery === 'string' ? p.projectQuery : '',
    projectFilterShown: p.projectFilterShown === true,
    status,
    showRights: p.showRights === true,
    limit: rawLimit,
  };
}

/**
 * Counts pending decisions per machine ID (excluding cross-machine enrollments).
 * Returns a Map<machineId, number>.
 */
/** @param {PendingDecisionItem[]|null} pendingList @returns {Map.<number, number>} */
export function pendingCountByMachine(pendingList) {
  const counts = new Map();
  for (const x of pendingList || []) {
    if (!x || x.kind === 'enrollment' || x.machineId == null) continue;
    counts.set(x.machineId, (counts.get(x.machineId) || 0) + 1);
  }
  return counts;
}

/**
 * Compact numeric counters for one machine row and its inline drawer tabs:
 * - `tools`: active/used tools (neither absent nor excluded)
 * - `totalTools`: all non-absent tools shown in the Tools tab
 * - `projects`: approved repositories (`checked`)
 * - `totalProjects`: non-ignored repositories shown in the Projects tab
 * - `sessions`: open sessions on this machine
 */
/**
 * @param {MachineColumn|null|undefined} column
 * @param {((host: MachineHost) => MachineToolCell[])|null} [toolsOf]
 * @returns {{tools: number, totalTools: number, projects: number, totalProjects: number, sessions: number}}
 */
export function machineCounters(column, toolsOf) {
  const host = column && column.host;
  if (!host) return { tools: 0, totalTools: 0, projects: 0, totalProjects: 0, sessions: 0 };
  const allTools = toolsOf ? toolsOf(host).filter((o) => o && o.etat !== 'absent') : [];
  const activeTools = allTools.filter((o) => o.etat !== 'excluded');
  const repos = host.repositories || [];
  const visibleRepos = repos.filter((d) => !(d.ignored && !d.checked));
  const approvedRepos = repos.filter((d) => !!d.checked);
  return {
    tools: activeTools.length,
    totalTools: allTools.length,
    projects: approvedRepos.length,
    totalProjects: visibleRepos.length,
    sessions: (host.sessions || []).length,
  };
}

/**
 * Counts machines per status bucket for the toolbar pills.
 */
/**
 * @param {MachineColumn[]|null} columns
 * @param {Map.<number, number>|null} [pendingCounts]
 * @returns {{total: number, live: number, away: number, pending: number}}
 */
export function statusFilterCounts(columns, pendingCounts) {
  const list = columns || [];
  let live = 0;
  let away = 0;
  let pending = 0;
  for (const c of list) {
    if (c.health === 'live') live += 1;
    else away += 1;
    if (pendingCounts && (pendingCounts.get(c.id) || 0) > 0) pending += 1;
  }
  return { total: list.length, live, away, pending };
}

/**
 * Filters machine columns by status bucket and accent/case-insensitive search query
 * matching machine name, owner, installed tool names, and repository names or paths.
 */
/**
 * @param {MachineColumn[]|null} columns
 * @param {{query?: string, status?: string, pendingCounts?: Map.<number, number>|null, toolsOf?: ((host: MachineHost) => MachineToolCell[])|null}} [opts]
 * @returns {MachineColumn[]}
 */
export function filterMachineColumns(columns, { query = '', status = 'all', pendingCounts = null, toolsOf = null } = {}) {
  const q = foldCard(query).trim();
  const mode = MACHINE_STATUS_FILTERS.includes(status) ? status : 'all';
  return (columns || []).filter((c) => {
    const pCount = pendingCounts ? (pendingCounts.get(c.id) || 0) : 0;
    if (mode === 'live' && c.health !== 'live') return false;
    if (mode === 'away' && c.health === 'live') return false;
    if (mode === 'pending' && pCount === 0) return false;
    if (!q) return true;
    const fields = [c.name, c.owner || ''];
    if (c.host) {
      if (toolsOf) {
        for (const t of toolsOf(c.host)) {
          if (t && t.etat !== 'absent') fields.push(t.outil);
        }
      }
      for (const r of c.host.repositories || []) {
        if (r) fields.push(r.name, r.path);
      }
    }
    return fields.filter(Boolean).some((v) => foldCard(v).includes(q));
  });
}

/**
 * Slices a filtered machine list to the active page limit for scalable rendering.
 */
/**
 * @param {MachineColumn[]|null} columns
 * @param {number} [limit]
 * @returns {{visible: MachineColumn[], remaining: number, total: number}}
 */
export function paginateMachines(columns, limit = MACHINES_PAGE_SIZE) {
  const list = columns || [];
  const cap = Number.isInteger(limit) && limit > 0 ? limit : MACHINES_PAGE_SIZE;
  const visible = list.slice(0, cap);
  return {
    visible,
    remaining: Math.max(0, list.length - visible.length),
    total: list.length,
  };
}
