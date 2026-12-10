// Pure unit tests: "Reconnect" on the card of a machine that no longer answers
// (machine-reconnect-pure.js — neither DOM nor network).
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const STATIC = fileURLToPath(new URL('../../web/', import.meta.url));
const R = await import(STATIC + 'js/machine-reconnect-pure.js');

test('canReconnect: a machine of mine that does not answer', () => {
  const p = (over) => ({ machine: 'box', kind: 'machine', mine: true, sessions: [], connector: { alive: false }, ...over });
  assert.ok(R.canReconnect(p()));
  assert.ok(R.canReconnect(p({ connector: null })), 'a machine that lost its connector too');
  assert.ok(!R.canReconnect(p({ connector: { alive: true } })));
  assert.ok(!R.canReconnect(p({ mine: false })), 'the code is bound to a machine of the caller');
  assert.ok(!R.canReconnect(p({ kind: 'application' })));
  assert.ok(!R.canReconnect(null));
});

test('reconnectSystem: one gesture per system, all of them when unknown', () => {
  const on = (system) => R.reconnectSystem({ system });
  assert.equal(on({ os: 'windows' }), 'windows');
  assert.equal(on({ os: 'darwin' }), 'macos');
  assert.equal(on({ os: 'linux', wsl: false }), 'linux');
  assert.equal(on({ os: 'linux', wsl: true }), 'wsl');
  assert.equal(on({ os: 'plan9' }), null);
  assert.equal(on(null), null);
});

const LINE = '& ([scriptblock]::Create((irm https://agora.example.com/api/v3/installer?os=windows))) ABCD-EFGH';

test('windowsFile: the line of the server in a batch file, Windows line endings', () => {
  const f = R.windowsFile('box-2', LINE);
  assert.equal(f.name, 'agora-box-2.cmd');
  assert.ok(f.content.includes(`-Command "${LINE}"\r\n`));
  assert.ok(f.content.startsWith('@echo off\r\n'));
  assert.ok(!/[^\r]\n/.test(f.content), 'no bare line feed');
});

test('windowsFile: refuses what a batch file would read otherwise', () => {
  assert.equal(R.windowsFile('box', LINE + ' "x"'), null);
  assert.equal(R.windowsFile('box', LINE + ' %PATH%'), null);
  assert.equal(R.windowsFile('box', LINE + '\r\ndel x'), null);
  assert.equal(R.windowsFile('../box', LINE), null);
  assert.equal(R.windowsFile('box', ''), null);
});

test('sw.js registers both modules', () => {
  const sw = readFileSync(STATIC + 'pwa/sw.js', 'utf8');
  for (const m of ['machine-reconnect.js', 'machine-reconnect-pure.js']) assert.ok(sw.includes(`'${m}'`), m);
});
