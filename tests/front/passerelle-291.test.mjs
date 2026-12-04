// Pure unit tests: the gateway seen from the thread (gateway-pure.js).
import test from 'node:test';
import assert from 'node:assert/strict';
import { DEFAULT_DURATION, DURATIONS, actionsList, stateLabel, datesLine, validName } from '../../sentinel_agora/v2/static/js/gateway-pure.js';

const f = (iso) => iso.slice(0, 10);

test('gestes selon l’état', () => {
  assert.deepEqual(actionsList({ state: 'to_activate' }), ['copier_envoi', 'copier_code', 'revoquer']);
  assert.deepEqual(actionsList({ state: 'active' }), ['prolonger', 'revoquer', 'rearmer']);
  assert.deepEqual(actionsList({ state: 'expired' }), ['rearmer']);
  assert.deepEqual(actionsList({ state: 'revoked' }), ['rearmer']);
  assert.deepEqual(actionsList(null), []);
});

test('libellés et dates', () => {
  assert.equal(stateLabel({ state: 'to_activate' }), 'code à transmettre');
  assert.equal(stateLabel({ state: 'active' }), 'entré');
  assert.match(datesLine({ state: 'to_activate', expires_on: '2026-11-21T10:00:00Z' }, f), /usage unique/);
  assert.match(datesLine({ state: 'active', activated_at: '2026-11-20T10:00Z', expires_on: '2026-11-21T10:00Z' }, f), /^entré le 2026-11-20/);
  assert.match(datesLine({ state: 'revoked', revoked_on: '2026-11-20T11:00Z', revoked_by: 'Clara' }, f), /par Clara$/);
});

test('durées et nom', () => {
  assert.ok(DURATIONS.some((d) => d.h === DEFAULT_DURATION));
  assert.ok(validName(' Jean '));
  assert.ok(!validName('J'));
  assert.ok(!validName('x'.repeat(41)));
});
