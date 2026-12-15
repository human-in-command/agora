// Pure unit tests for the compact grouped "To decide" box (#728, Lot 2):
// per-kind breakdown, per-machine grouping, safe bulk-approve filtering (never enrollments),
// progressive folding beyond 2 groups / 2 rows per group, state reconciliation, and bulk
// outcome summaries.
// COMMAND: node --test tests/front/machines-pending.test.mjs
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

const P = await import(fileURLToPath(new URL('../../web/js/machines-pending-pure.js', import.meta.url)));
const V = await import(fileURLToPath(new URL('../../web/js/machines-view-pure.js', import.meta.url)));
const STATIC = fileURLToPath(new URL('../../web/', import.meta.url));

const makeItem = (kind, machineId, machine, key, extra = {}) => ({
  id: `${kind}|${machine}|${key}`,
  kind,
  machineId,
  machine,
  key,
  label: extra.label || key,
  detail: null,
  body: kind === 'enrollment' ? null : { kind, key },
  enabled: extra.enabled !== undefined ? extra.enabled : true,
  reason: extra.enabled === false ? 'machines.no_service_tip' : null,
  ...extra,
});

const makeEnrollment = (code, machine) => ({
  id: `enrollment||${code}`,
  kind: 'enrollment',
  machine,
  key: code,
  label: machine || code,
  detail: code,
  at: '2026-12-15T12:00:00Z',
  body: null,
  enabled: true,
  reason: null,
});

test('isSafeBulkItem and bulkApprovePayload strictly exclude enrollments and disabled items', () => {
  const enr = makeEnrollment('ABC-123', 'new-box');
  const enrWithFakeBody = { ...enr, machineId: 9, body: { kind: 'enrollment', key: 'ABC-123' } };
  const repo = makeItem('repository', 1, 'alpha', '/src/app');
  const tool = makeItem('tool', 1, 'alpha', 'codex');
  const root = makeItem('root', 1, 'alpha', '/work');
  const disabled = makeItem('repository', 2, 'beta', '/src/off', { enabled: false });
  const account = makeItem('tool_account', 1, 'alpha', '7', { body: { kind: 'tool_account', tool_account_id: 7 } });

  assert.equal(P.isSafeBulkItem(enr), false);
  assert.equal(P.isSafeBulkItem(enrWithFakeBody), false, 'enrollments are never bulk-approvable even with a body');
  assert.equal(P.isSafeBulkItem(disabled), false);
  assert.equal(P.isSafeBulkItem(account), false);
  assert.equal(P.isSafeBulkItem(repo), true);
  assert.equal(P.isSafeBulkItem(tool), true);
  assert.equal(P.isSafeBulkItem(root), true);

  assert.equal(P.bulkApprovePayload(enr), null);
  assert.equal(P.bulkApprovePayload(disabled), null);
  assert.deepEqual(P.bulkApprovePayload(repo), { machine_id: 1, state: 'confirmed', kind: 'repository', key: '/src/app' });
  assert.deepEqual(P.bulkApprovePayload(tool), { machine_id: 1, state: 'confirmed', kind: 'tool', key: 'codex' });
});

test('pendingKindCounts tallies non-zero kinds in canonical summary order', () => {
  const items = [
    makeItem('repository', 1, 'a', '/r1'),
    makeItem('repository', 1, 'a', '/r2'),
    makeItem('tool', 2, 'b', 'opencode'),
    makeEnrollment('XYZ-999', 'new-host'),
  ];
  assert.deepEqual(P.pendingKindCounts(items), [
    { kind: 'enrollment', count: 1 },
    { kind: 'tool', count: 1 },
    { kind: 'repository', count: 2 },
  ]);
  assert.deepEqual(P.pendingKindCounts([]), []);
});

test('groupPendingByMachine separates enrollments, sorts groups stably by machine name, and computes safe bulk eligibility', () => {
  const items = [
    makeItem('repository', 2, 'zeta', '/z/b', { label: 'b' }),
    makeItem('repository', 2, 'zeta', '/z/a', { label: 'a' }),
    makeItem('tool', 2, 'zeta', 'gemini', { label: 'gemini' }),
    makeItem('root', 1, 'alpha', '/data', { label: '/data' }),
    makeItem('repository', 3, 'no-conn', '/x/1', { enabled: false }),
    makeItem('repository', 3, 'no-conn', '/x/2', { enabled: false }),
    makeEnrollment('K7Q-2LM', 'ws-lab'),
  ];
  const grouped = P.groupPendingByMachine(items);
  assert.equal(grouped.total, 7);
  assert.deepEqual(grouped.enrollments.map((e) => e.key), ['K7Q-2LM']);
  assert.deepEqual(grouped.groups.map((g) => g.machine), ['alpha', 'no-conn', 'zeta']);

  // Single safe item: no bulk button needed (canBulkApprove false).
  assert.equal(grouped.groups[0].total, 1);
  assert.equal(grouped.groups[0].canBulkApprove, false);

  // Disabled items without connector: never bulk-approvable.
  assert.equal(grouped.groups[1].total, 2);
  assert.equal(grouped.groups[1].safeItems.length, 0);
  assert.equal(grouped.groups[1].canBulkApprove, false);

  // Multiple safe items: sorted by kind rank (tool before repository) then label.
  const zeta = grouped.groups[2];
  assert.deepEqual(zeta.items.map((x) => x.id), [
    'tool|zeta|gemini',
    'repository|zeta|/z/a',
    'repository|zeta|/z/b',
  ]);
  assert.equal(zeta.safeItems.length, 3);
  assert.equal(zeta.canBulkApprove, true);
});

test('slicePendingGroups folds cleanly at scale (12 machines, 30 pending items)', () => {
  const items = [];
  for (let m = 1; m <= 12; m++) {
    const name = `node-${String(m).padStart(2, '0')}`;
    const count = m <= 6 ? 3 : 2; // 18 + 12 = 30 items
    for (let j = 1; j <= count; j++) {
      items.push(makeItem(j === 1 && m <= 6 ? 'tool' : 'repository', m, name, `/p/${m}/${j}`, { label: `item-${j}` }));
    }
  }
  const { groups } = P.groupPendingByMachine(items);
  assert.equal(groups.length, 12);

  // Default collapsed state: 2 groups visible, 2 rows per group, 10 hidden groups.
  const collapsed = P.slicePendingGroups(groups, {});
  assert.equal(collapsed.visibleGroups.length, P.PENDING_GROUPS_VISIBLE);
  assert.equal(collapsed.hiddenGroupsCount, 10);
  assert.equal(collapsed.anyFoldable, true);
  assert.equal(collapsed.isFullyExpanded, false);
  assert.equal(collapsed.visibleGroups[0].visibleItems.length, P.PENDING_ITEMS_PER_GROUP);
  assert.equal(collapsed.visibleGroups[0].hiddenItemsCount, 1);

  // Expanding one machine group reveals only its remaining rows.
  const oneOpen = P.slicePendingGroups(groups, { expandedGroups: new Set([groups[0].key]) });
  assert.equal(oneOpen.visibleGroups[0].visibleItems.length, 3);
  assert.equal(oneOpen.visibleGroups[0].hiddenItemsCount, 0);
  assert.equal(oneOpen.visibleGroups[1].visibleItems.length, 2);
  assert.equal(oneOpen.hiddenGroupsCount, 10);

  // Expanding all machine groups reveals all 12 groups while keeping per-group folding intact.
  const allGroups = P.slicePendingGroups(groups, { showAllGroups: true });
  assert.equal(allGroups.visibleGroups.length, 12);
  assert.equal(allGroups.hiddenGroupsCount, 0);
  assert.equal(allGroups.visibleGroups[0].hiddenItemsCount, 1);
  assert.equal(allGroups.isFullyExpanded, false);

  // Global "Show all" expands every group and every item.
  const full = P.slicePendingGroups(groups, { showAll: true });
  assert.equal(full.visibleGroups.length, 12);
  assert.equal(full.visibleGroups.every((g) => g.hiddenItemsCount === 0), true);
  assert.equal(full.isFullyExpanded, true);
});

test('reconcilePendingView preserves valid expansions across refreshes and prunes vanished groups', () => {
  const { groups } = P.groupPendingByMachine([
    makeItem('repository', 1, 'a', '/1'),
    makeItem('repository', 1, 'a', '/2'),
    makeItem('repository', 1, 'a', '/3'),
    makeItem('repository', 2, 'b', '/1'),
  ]);
  const kept = P.reconcilePendingView(
    { showAll: false, showAllGroups: true, expandedGroups: new Set(['1', '2', '99']) },
    groups,
  );
  assert.deepEqual([...kept.expandedGroups], ['1'], 'drops non-foldable group 2 and vanished group 99');
  assert.equal(kept.showAllGroups, false, 'resets showAllGroups when <= 2 groups remain');

  // When nothing is foldable anymore, all expansion flags reset cleanly.
  const tiny = P.groupPendingByMachine([makeItem('repository', 1, 'a', '/1')]).groups;
  const reset = P.reconcilePendingView({ showAll: true, showAllGroups: true, expandedGroups: new Set(['1']) }, tiny);
  assert.equal(reset.showAll, false);
  assert.equal(reset.showAllGroups, false);
  assert.equal(reset.expandedGroups.size, 0);
});

test('summarizeBulkResult and focusAfterGroupBulk handle full success and partial failure cleanly', () => {
  const err = new Error('conflict');
  const summary = P.summarizeBulkResult([
    { item: { id: 'a' }, ok: true, error: null },
    { item: { id: 'b' }, ok: false, error: err },
    { item: { id: 'c' }, ok: true, error: null },
  ]);
  assert.equal(summary.total, 3);
  assert.equal(summary.succeeded, 2);
  assert.equal(summary.failed.length, 1);
  assert.equal(summary.firstError, err);

  const { groups } = P.groupPendingByMachine([
    makeItem('repository', 1, 'alpha', '/1'),
    makeItem('repository', 1, 'alpha', '/2'),
    makeItem('repository', 2, 'beta', '/1'),
    makeItem('repository', 2, 'beta', '/2'),
    makeItem('tool', 3, 'gamma', 'codex'),
  ]);
  assert.equal(P.focusAfterGroupBulk(groups, '1'), 'pending-bulk|2');
  assert.equal(P.focusAfterGroupBulk(groups, '2'), 'pending|tool|gamma|codex');
  assert.equal(P.focusAfterGroupBulk(groups, '3'), 'pending-bulk|2');
  assert.equal(P.focusAfterGroupBulk(groups.slice(0, 1), '1'), 'title');
});

test('tool accounts never appear in PENDING_KINDS and accountsLines never offers Confirm', () => {
  assert.equal(V.PENDING_KINDS.includes('tool_account'), false);
  const invJs = readFileSync(STATIC + 'js/machines-inventory.js', 'utf8');
  const fnStart = invJs.indexOf('export function accountsLines(');
  const fnEnd = invJs.indexOf('\n}\n', fnStart);
  const fnBody = invJs.slice(fnStart, fnEnd + 3);
  assert.doesNotMatch(fnBody, /'detected'/, 'accountsLines must never fall back to detected (no Confirm button)');
  assert.match(fnBody, /state === 'excluded'/, 'accountsLines preserves excluded state for Restore');
});
