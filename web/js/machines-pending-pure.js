/*
 * Odea v2 — machines-pending-pure.js:
 * pure view-model helpers for the compact gold-framed "To decide" box (#728, Lot 2):
 * per-kind header counters, per-machine grouping, safe bulk-approval filtering
 * (never enrollments), progressive folding beyond 2 groups / 2 rows per group,
 * state reconciliation across beat refreshes, and bulk outcome summaries.
 *
 * Pure logic (neither DOM nor network): unit tests in tests/front/machines-pending.test.mjs.
 */

// @ts-check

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
 * One machine group of pending decisions.
 * @typedef {object} PendingGroup
 * @property {string} key
 * @property {number|null} machineId
 * @property {string} machine
 * @property {PendingDecisionItem[]} items
 * @property {number} total
 * @property {PendingDecisionItem[]} safeItems
 * @property {boolean} canBulkApprove
 */

/**
 * The expansion state of the "To decide" box.
 * @typedef {object} PendingViewState
 * @property {boolean} showAll
 * @property {boolean} showAllGroups
 * @property {Set.<string>} expandedGroups
 */

/**
 * The outcome of one bulk approval POST.
 * @typedef {object} BulkApprovalResult
 * @property {PendingDecisionItem} item
 * @property {boolean} ok
 * @property {Error|null} [error]
 */

import { PENDING_KINDS } from './machines-view-pure.js';

/** Maximum machine groups shown before folding behind "Show the N other machines". */
export const PENDING_GROUPS_VISIBLE = 2;

/** Maximum rows shown inside a folded machine group before "+ N more on <machine>". */
export const PENDING_ITEMS_PER_GROUP = 2;

/**
 * Pending kinds eligible for per-group one-click bulk approval.
 * Enrollments are explicitly excluded: every enrollment must be examined individually.
 */
export const SAFE_BULK_KINDS = ['tool', 'root', 'repository'];

/** Display order for per-kind header breakdown counters. */
export const PENDING_SUMMARY_KINDS = ['enrollment', 'tool', 'root', 'repository'];

const byText = (a, b) => String(a).localeCompare(String(b), 'fr', { sensitivity: 'base' });
const kindRank = (k) => {
  const i = PENDING_KINDS.indexOf(k);
  return i < 0 ? PENDING_KINDS.length : i;
};

/**
 * Whether a pending item is eligible for per-group bulk approval:
 * strictly a non-enrollment inventory item with an active connector (`enabled: true`)
 * and a valid choices payload (`body`).
 */
/** @param {PendingDecisionItem|null|undefined} item @returns {boolean} */
export function isSafeBulkItem(item) {
  return !!item
    && typeof item === 'object'
    && SAFE_BULK_KINDS.includes(item.kind)
    && item.enabled === true
    && item.machineId != null
    && item.body != null
    && typeof item.body === 'object';
}

/**
 * Builds the `POST /api/v3/ui/machines/choices` request body to approve one safe item
 * during a bulk approval run, or `null` when the item is not eligible (e.g. enrollment).
 */
/**
 * @param {PendingDecisionItem|null|undefined} item
 * @returns {{machine_id: number, state: string, kind: string, key: string}|null}
 */
export function bulkApprovePayload(item) {
  if (!isSafeBulkItem(item)) return null;
  return { machine_id: item.machineId, state: 'confirmed', ...item.body };
}

/**
 * Counts pending items per kind in `PENDING_SUMMARY_KINDS` order, omitting zero counts.
 * Returns `Array<{ kind: string, count: number }>`.
 */
/** @param {PendingDecisionItem[]|null} list @returns {Array.<{kind: string, count: number}>} */
export function pendingKindCounts(list) {
  const tally = new Map();
  for (const item of list || []) {
    if (!item || !item.kind) continue;
    tally.set(item.kind, (tally.get(item.kind) || 0) + 1);
  }
  return PENDING_SUMMARY_KINDS
    .map((kind) => ({ kind, count: tally.get(kind) || 0 }))
    .filter((entry) => entry.count > 0);
}

/**
 * Groups pending items into:
 * - `enrollments`: cross-machine enrollment requests (always examined individually, never bulk-approved)
 * - `groups`: per-machine groups sorted stably by machine name (so approving one item never
 *   reorders groups under the user's cursor), with items inside each group sorted by kind rank
 *   (`tool`, `root`, `repository`) then label.
 */
/**
 * @param {PendingDecisionItem[]|null} list
 * @returns {{enrollments: PendingDecisionItem[], groups: PendingGroup[], total: number}}
 */
export function groupPendingByMachine(list) {
  const enrollments = [];
  const byKey = new Map();
  for (const item of list || []) {
    if (!item) continue;
    if (item.kind === 'enrollment') {
      enrollments.push(item);
      continue;
    }
    const key = item.machineId != null ? String(item.machineId) : `name:${item.machine || ''}`;
    let group = byKey.get(key);
    if (!group) {
      group = { key, machineId: item.machineId ?? null, machine: item.machine || '', items: [] };
      byKey.set(key, group);
    }
    group.items.push(item);
  }
  const groups = [...byKey.values()]
    .sort((a, b) => byText(a.machine, b.machine))
    .map((g) => {
      const items = [...g.items].sort((a, b) => (kindRank(a.kind) - kindRank(b.kind)) || byText(a.label, b.label));
      const safeItems = items.filter(isSafeBulkItem);
      return {
        ...g,
        items,
        total: items.length,
        safeItems,
        canBulkApprove: safeItems.length >= 2,
      };
    });
  return {
    enrollments,
    groups,
    total: enrollments.length + groups.reduce((n, g) => n + g.total, 0),
  };
}

/**
 * Reconciles in-memory pending expansion state against the current groups across polling/SSE
 * refreshes: drops vanished or no-longer-foldable groups and resets global expansion flags
 * when nothing remains foldable.
 */
/**
 * @param {PendingViewState|null|undefined} prev
 * @param {PendingGroup[]|null} groups
 * @param {{maxGroups?: number, maxPerGroup?: number}} [opts]
 * @returns {PendingViewState}
 */
export function reconcilePendingView(
  prev,
  groups,
  { maxGroups = PENDING_GROUPS_VISIBLE, maxPerGroup = PENDING_ITEMS_PER_GROUP } = {},
) {
  const p = prev && typeof prev === 'object' ? prev : {};
  const list = groups || [];
  const foldableKeys = new Set(list.filter((g) => g.items.length > maxPerGroup).map((g) => g.key));
  const rawExpanded = p.expandedGroups instanceof Set ? [...p.expandedGroups] : (Array.isArray(p.expandedGroups) ? p.expandedGroups : []);
  const expandedGroups = new Set(rawExpanded.filter((k) => foldableKeys.has(k)));
  const hasManyGroups = list.length > maxGroups;
  const anyFoldable = hasManyGroups || foldableKeys.size > 0;
  const showAll = anyFoldable && p.showAll === true;
  const showAllGroups = showAll || (hasManyGroups && p.showAllGroups === true);
  return { showAll, showAllGroups, expandedGroups };
}

/**
 * Computes the visible slice of machine groups and rows according to progressive folding:
 * - At most `maxGroups` machine groups by default (2)
 * - At most `maxPerGroup` rows per folded group by default (2)
 */
/**
 * @param {PendingGroup[]|null} groups
 * @param {PendingViewState|null} [state]
 * @param {{maxGroups?: number, maxPerGroup?: number}} [opts]
 * @returns {{visibleGroups: Array.<PendingGroup & {canFold: boolean, expanded: boolean, visibleItems: PendingDecisionItem[], hiddenItemsCount: number}>, hiddenGroupsCount: number, hiddenGroupsItemsCount: number, anyFoldable: boolean, hasHiddenAnything: boolean, isFullyExpanded: boolean}}
 */
export function slicePendingGroups(
  groups,
  state = /** @type {PendingViewState} */ ({}),
  { maxGroups = PENDING_GROUPS_VISIBLE, maxPerGroup = PENDING_ITEMS_PER_GROUP } = {},
) {
  const list = groups || [];
  const showAll = !!state.showAll;
  const showAllGroups = showAll || !!state.showAllGroups;
  const expandedSet = state.expandedGroups instanceof Set
    ? state.expandedGroups
    : new Set(Array.isArray(state.expandedGroups) ? state.expandedGroups : []);
  const visibleCount = showAllGroups ? list.length : Math.min(list.length, maxGroups);
  const visibleGroups = list.slice(0, visibleCount).map((g) => {
    const canFold = g.items.length > maxPerGroup;
    const expanded = !canFold || showAll || expandedSet.has(g.key);
    const visibleItems = expanded ? g.items : g.items.slice(0, maxPerGroup);
    return {
      ...g,
      canFold,
      expanded,
      visibleItems,
      hiddenItemsCount: Math.max(0, g.items.length - visibleItems.length),
    };
  });
  const hiddenGroupsCount = Math.max(0, list.length - visibleGroups.length);
  const hiddenGroupsItemsCount = list.slice(visibleCount).reduce((sum, g) => sum + g.items.length, 0);
  const anyFoldable = list.length > maxGroups || list.some((g) => g.items.length > maxPerGroup);
  const hasHiddenAnything = hiddenGroupsCount > 0 || visibleGroups.some((g) => g.hiddenItemsCount > 0);
  return {
    visibleGroups,
    hiddenGroupsCount,
    hiddenGroupsItemsCount,
    anyFoldable,
    hasHiddenAnything,
    isFullyExpanded: anyFoldable && !hasHiddenAnything,
  };
}

/**
 * Summarizes the outcomes of a sequential per-group bulk approval run.
 * `results`: `Array<{ item, ok: boolean, error?: Error | null }>`.
 */
/**
 * @param {BulkApprovalResult[]|null} results
 * @returns {{total: number, succeeded: number, failed: Array.<{item: PendingDecisionItem, error: Error|null}>, firstError: Error|null}}
 */
export function summarizeBulkResult(results) {
  const list = results || [];
  let succeeded = 0;
  const failed = [];
  for (const r of list) {
    if (r && r.ok) succeeded += 1;
    else if (r) failed.push({ item: r.item, error: r.error || null });
  }
  return {
    total: list.length,
    succeeded,
    failed,
    firstError: failed.length ? failed[0].error : null,
  };
}

/**
 * Computes the next keyboard focus target `data-key` after bulk-approving group `groupKey`:
 * prefers the next remaining group's bulk button (or first row), else the previous group,
 * else `'title'`.
 */
/**
 * @param {PendingGroup[]|null} groups
 * @param {string} groupKey
 * @returns {string}
 */
export function focusAfterGroupBulk(groups, groupKey) {
  const list = groups || [];
  const idx = list.findIndex((g) => g.key === groupKey);
  if (idx < 0) return 'title';
  const next = list[idx + 1] || list[idx - 1] || null;
  if (!next) return 'title';
  if (next.canBulkApprove) return `pending-bulk|${next.key}`;
  return next.items.length ? `pending|${next.items[0].id}` : 'title';
}
