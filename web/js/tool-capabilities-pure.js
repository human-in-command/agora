/*
 * Odea v2 — tool-capabilities-pure.js:
 * pure filtering, lack-counting, and refresh reconciliation helpers for the
 * "Tools & capabilities" view (/machines/tools, #728 Lot 3).
 *
 * Strictly counts `unsupported` as a real lack; `unavailable` (local/transient
 * precondition), `not_applicable` (execution mode), and `unseen` are never counted
 * as tool lacks.
 *
 * Pure logic (neither DOM nor network): unit tests in tests/front/tool-capabilities.test.mjs.
 */

// @ts-check

/**
 * The filter state of the "Tools & capabilities" view.
 * @typedef {object} CapabilityFilters
 * @property {boolean} onlyMissing
 * @property {string} machineId
 * @property {string} subject
 * @property {string} tool
 * @property {string} query
 */

/**
 * One machine column as the Machines screen builds it.
 * @typedef {object} CapMachineColumn
 * @property {number|string} id
 * @property {object|null} [host]
 */

/**
 * One row of the capability comparison table (`compareRows()` of tool-sheet-pure.js).
 * @typedef {object} CapabilityRow
 * @property {string} id
 * @property {string} subject
 * @property {string|null} name
 * @property {Map.<string, string>} answers
 */

/**
 * One tool column of the comparison table.
 * @typedef {object} CapabilityToolRow
 * @property {string} tool
 * @property {Map.<string, string>} cells
 */

import { foldCard } from './machines-pure.js';
import { SUBJECTS } from './tool-sheet-pure.js';

/** Default filter state for /machines/tools. */
export const DEFAULT_CAP_FILTERS = Object.freeze({
  onlyMissing: false,
  machineId: 'all',
  subject: 'all',
  tool: 'all',
  query: '',
});

/** Whether a structured status represents a real tool lack. */
/** @param {string} status @returns {boolean} */
export const isMissingStatus = (status) => status === 'unsupported';

/**
 * Reconciles persisted capability filters against the currently available machines,
 * tools, and subjects so polling/SSE refreshes keep valid selections and drop vanished ones.
 */
/**
 * @param {CapabilityFilters|null|undefined} prev
 * @param {{machineIds?: Array.<number|string>, tools?: string[], subjects?: string[]}} [opts]
 * @returns {CapabilityFilters}
 */
export function reconcileCapFilters(prev, { machineIds = [], tools = [], subjects = [] } = {}) {
  const p = prev && typeof prev === 'object' ? prev : {};
  const hasMachine = p.machineId && p.machineId !== 'all'
    && machineIds.some((id) => String(id) === String(p.machineId));
  const hasTool = p.tool && p.tool !== 'all' && tools.includes(p.tool);
  const hasSubject = p.subject && p.subject !== 'all' && subjects.includes(p.subject);
  return {
    onlyMissing: p.onlyMissing === true,
    machineId: hasMachine ? String(p.machineId) : 'all',
    subject: hasSubject ? p.subject : 'all',
    tool: hasTool ? p.tool : 'all',
    query: typeof p.query === 'string' ? p.query : '',
  };
}

/** Whether any filter diverges from the default unfiltered view. */
/** @param {CapabilityFilters|null} filters @returns {boolean} */
export function hasActiveCapFilters(filters) {
  if (!filters) return false;
  return !!filters.onlyMissing
    || (filters.machineId != null && filters.machineId !== 'all')
    || (filters.subject != null && filters.subject !== 'all')
    || (filters.tool != null && filters.tool !== 'all')
    || String(filters.query || '').trim() !== '';
}

/**
 * Resolves the subset of host objects passed into `compareRows()` for the selected machine.
 */
/**
 * @param {CapMachineColumn[]|null} columns
 * @param {string} machineId
 * @returns {Array.<object>}
 */
export function machinesForCapFilter(columns, machineId) {
  const list = columns || [];
  if (!machineId || machineId === 'all') return list.map((c) => c.host).filter(Boolean);
  const found = list.find((c) => String(c.id) === String(machineId));
  return found && found.host ? [found.host] : list.map((c) => c.host).filter(Boolean);
}

/**
 * Resolves the tool names present on the selected machine (or all tools when `machineId === 'all'`).
 */
/**
 * @param {CapabilityToolRow[]|null} toolRows
 * @param {string} machineId
 * @returns {string[]}
 */
export function toolsForCapFilter(toolRows, machineId) {
  const rows = toolRows || [];
  if (!machineId || machineId === 'all') return rows.map((r) => r.tool);
  const onMachine = rows.filter((r) => [...r.cells.keys()].some((id) => String(id) === String(machineId))).map((r) => r.tool);
  return onMachine.length ? onMachine : rows.map((r) => r.tool);
}

/** Subjects actually present in `rows`, in canonical `SUBJECTS` order. */
/** @param {CapabilityRow[]|null} rows @returns {string[]} */
export function availableSubjects(rows) {
  const present = new Set((rows || []).map((r) => r.subject));
  return SUBJECTS.filter((s) => present.has(s));
}

/**
 * Counts real lacks (`unsupported`), local unavailabilities (`unavailable`), and supported
 * abilities (`yes`) per tool across `rows`.
 */
/**
 * @param {CapabilityRow[]|null} rows
 * @param {string[]|null} tools
 * @returns {Array.<{tool: string, missing: number, unavailable: number, yes: number, total: number}>}
 */
export function toolLackCounts(rows, tools) {
  const list = rows || [];
  return (tools || []).map((tool) => {
    let missing = 0;
    let unavailable = 0;
    let yes = 0;
    for (const r of list) {
      const a = r.answers.get(tool);
      if (a === 'unsupported') missing += 1;
      else if (a === 'unavailable') unavailable += 1;
      else if (a === 'yes') yes += 1;
    }
    return { tool, missing, unavailable, yes, total: list.length };
  });
}

/**
 * Filters `compareRows` according to active `filters`:
 * - `tool`: isolates a single tool column when set (not `'all'`)
 * - `subject`: restricts to one subject
 * - `query`: accent/case-insensitive match against capability name, id, or consequence text
 * - `onlyMissing`: keeps only rows where at least one active tool has status `'unsupported'`
 */
/**
 * @param {CapabilityRow[]|null} rows
 * @param {CapabilityFilters|null} [filters]
 * @param {{tools?: string[], nameOf?: ((row: CapabilityRow) => string)|null, detailOf?: ((row: CapabilityRow) => string)|null}} [opts]
 * @returns {{rows: CapabilityRow[], activeTools: string[], missingRowCount: number, hasActiveFilters: boolean}}
 */
export function filterCapabilityRows(rows, filters = DEFAULT_CAP_FILTERS, { tools = [], nameOf = null, detailOf = null } = {}) {
  const f = filters || DEFAULT_CAP_FILTERS;
  const activeTools = f.tool && f.tool !== 'all' && tools.includes(f.tool) ? [f.tool] : tools;
  const q = foldCard(f.query || '').trim();

  const filtered = (rows || []).filter((r) => {
    if (f.subject && f.subject !== 'all' && r.subject !== f.subject) return false;
    if (f.onlyMissing && !activeTools.some((t) => isMissingStatus(r.answers.get(t)))) return false;
    if (!q) return true;
    const fields = [r.id, nameOf ? nameOf(r) : r.name, detailOf ? detailOf(r) : null];
    return fields.filter(Boolean).some((v) => foldCard(v).includes(q));
  });

  const missingRowCount = (rows || []).filter((r) => activeTools.some((t) => isMissingStatus(r.answers.get(t)))).length;
  return {
    rows: filtered,
    activeTools,
    missingRowCount,
    hasActiveFilters: hasActiveCapFilters(f),
  };
}
