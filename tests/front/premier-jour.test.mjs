// without a machine, the machine-only tabs hide while Network remains visible.
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { noMachine } from '../../web/js/first-day-pure.js';

test('no machine: returns true when machines array is empty', () => {
  assert.equal(noMachine({ machines: [] }), true);
});
test('one machine: returns false when at least one machine exists', () => {
  assert.equal(noMachine({ machines: [{ id: 1 }] }), false);
});
test('unreadable response: returns false so nothing is hidden', () => {
  assert.equal(noMachine(null), false);
  assert.equal(noMachine({}), false);
});
test('without-machine CSS keeps Network tab visible and hides machine-only tabs', () => {
  const css = readFileSync(
    fileURLToPath(new URL('../../web/agora.css', import.meta.url)),
    'utf8',
  );
  const blockMatch = css.match(/#app\.without-machine\s+\.top\s+\.nav\s+\.tab:is\(([^)]+)\)/);
  assert.ok(blockMatch, 'expected #app.without-machine nav tab selector in agora.css');
  assert.doesNotMatch(blockMatch[1], /data-view="reseau"/);
  assert.match(blockMatch[1], /data-view="consommation"/);
  assert.match(blockMatch[1], /data-view="sessions"/);
  assert.match(blockMatch[1], /data-view="postes"/);
  assert.match(blockMatch[1], /data-view="abonnements"/);
});
