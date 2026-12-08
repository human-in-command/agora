// Pure unit tests: the gateway seen from the thread (gateway-pure.js).
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import {
  DEFAULT_DURATION, DEFAULT_PERMISSION, DURATIONS, PERMISSIONS,
  actionsList, stateLabel, datesLine, validName, normalizePermissions, permissionLabel,
} from '../../web/js/gateway-pure.js';
import { setAppLanguage } from '../../web/js/i18n-pure.js';

const f = (iso) => iso.slice(0, 10);

test('gestes selon l’état', () => {
  assert.deepEqual(actionsList({ state: 'to_activate' }), ['copier_envoi', 'copier_code', 'revoquer']);
  assert.deepEqual(actionsList({ state: 'active' }), ['prolonger', 'revoquer', 'rearmer']);
  assert.deepEqual(actionsList({ state: 'expired' }), ['prolonger', 'rearmer']);
  assert.deepEqual(actionsList({ state: 'revoked' }), ['rearmer']);
  assert.deepEqual(actionsList(null), []);
});

test('expired gateways can be extended or rearmed, revoked ones can only be rearmed', () => {
  const expired = actionsList({ state: 'expired' });
  const revoked = actionsList({ state: 'revoked' });
  assert.ok(expired.includes('prolonger'));
  assert.ok(expired.includes('rearmer'));
  assert.ok(!expired.includes('revoquer'));
  assert.ok(!revoked.includes('prolonger'));
  assert.deepEqual(revoked, ['rearmer']);
});

test('rearm action forwards the selected duration', () => {
  const src = readFileSync(fileURLToPath(new URL('../../web/js/thread-gateway.js', import.meta.url)), 'utf8');
  assert.match(src, /act\('rearm',\s*\{\s*duration_h:\s*chosenDuration\(\)\s*\}\)/);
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
  const hours = DURATIONS.map((d) => d.h);
  assert.ok(hours.includes(720), 'includes 30d preset');
  assert.ok(hours.includes(2160), 'includes 90d preset');
  assert.ok(hours.includes(8760), 'includes 365d preset');
  assert.ok(validName(' Jean '));
  assert.ok(!validName('J'));
  assert.ok(!validName('x'.repeat(41)));
});

test('permissions normalization and FR/EN labels', () => {
  assert.deepEqual(PERMISSIONS.map((p) => p.key), ['read_write', 'read_only', 'write_only', 'read_ask']);
  assert.equal(DEFAULT_PERMISSION, 'read_write');
  assert.equal(normalizePermissions(''), 'read_write');
  assert.equal(normalizePermissions('unknown'), 'read_write');
  assert.equal(normalizePermissions('READ_ASK'), 'read_ask');

  setAppLanguage('fr');
  assert.equal(permissionLabel('read_write'), 'Lecture + écriture');
  assert.equal(permissionLabel('read_only'), 'Lecture seule');
  assert.equal(permissionLabel('write_only'), 'Écriture seule');
  assert.equal(permissionLabel('read_ask'), 'Lecture + questions');

  setAppLanguage('en');
  assert.equal(permissionLabel('read_write'), 'Read + write');
  assert.equal(permissionLabel('read_only'), 'Read only');
  assert.equal(permissionLabel('write_only'), 'Write only');
  assert.equal(permissionLabel('read_ask'), 'Read + ask');
  setAppLanguage('fr');
});
