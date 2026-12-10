// Pure unit tests: the filters of the Sessions screen (sessions-pure.js), on the bar shared
// with Usage and Documents (filter-bar-pure.js).
import test from 'node:test';
import assert from 'node:assert/strict';
import { machineFilter, sessionDims } from '../../web/js/sessions-pure.js';
import { applyFilters, facetOptions } from '../../web/js/filter-bar-pure.js';

const names = { tool: (x) => `T:${x}`, model: (x) => `M:${x}`, end: (x) => `E:${x}`,
  baseModel: (x) => String(x || '').replace(/-high$/, '') };
const S = (id, percent, o = {}) => ({ id, machine: 'host-a', repo: 'alpha', tool: 'claude-code', model: 'm-1',
  metrics: percent == null ? null : { percent }, ...o });
const ids = (l) => l.map((s) => s.id);

test('context: the thresholds add up, the lowest one chosen wins, no measure is left out', () => {
  const dims = sessionDims(false, names);
  const l = [S(1, 49.9), S(2, 50), S(3, null), S(4, 88), S(5, 75)];
  assert.deepEqual(ids(applyFilters(l, dims, { context: ['50'] })), [2, 4, 5]);
  assert.deepEqual(ids(applyFilters(l, dims, { context: ['75'] })), [4, 5]);
  assert.deepEqual(ids(applyFilters(l, dims, { context: ['50', '75'] })), [2, 4, 5]);
  assert.deepEqual(facetOptions(l, dims, {}, 'context').map((o) => [o.label, o.count]), [['≥ 50 %', 3], ['≥ 75 %', 2]]);
});

test('a session without a machine or a project can still be filtered on', () => {
  const dims = sessionDims(false, names);
  const l = [S(1, 10), S(2, 10, { machine: null, repo: null })];
  for (const key of ['machine', 'project']) {
    const none = facetOptions(l, dims, {}, key).find((o) => !['host-a', 'alpha'].includes(o.value));
    assert.ok(none, key);
    assert.deepEqual(ids(applyFilters(l, dims, { [key]: [none.value] })), [2]);
  }
});

test('the effort does not make another model; the ended ones filter by their end, not their context', () => {
  const dims = sessionDims(true, names);
  const l = [S(1, 80, { end_reason: 'detached' }), S(2, 80, { end_reason: 'expired', model: 'm-1-high' })];
  assert.deepEqual(facetOptions(l, dims, {}, 'model').map((o) => [o.label, o.count]), [['M:m-1', 2]]);
  assert.deepEqual(ids(applyFilters(l, dims, { end: ['expired'] })), [2]);
  assert.equal(dims.some((d) => d.key === 'context'), false);
});

test('a machine link chooses its machine, and leaving it lifts only that choice', () => {
  assert.deepEqual(machineFilter(undefined, null, 'host-a'), ['host-a']);
  assert.deepEqual(machineFilter(['host-b', 'host-c'], null, 'host-a'), ['host-a']);
  assert.deepEqual(machineFilter(['host-a'], 'host-a', null), []);
  assert.deepEqual(machineFilter(['host-a', 'host-b'], 'host-a', null), ['host-a', 'host-b']);
  assert.deepEqual(machineFilter(['host-b'], null, null), ['host-b']);
});
