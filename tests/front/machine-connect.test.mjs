// Pure unit tests: "Connect a machine", and "Reconnect" on the card of one that no longer answers
// (machine-connect-pure.js — neither DOM nor network).
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const STATIC = fileURLToPath(new URL('../../web/', import.meta.url));
const R = await import(STATIC + 'js/machine-connect-pure.js');

test('canReconnect: a machine of mine that does not answer', () => {
  const p = (over) => ({ machine: 'box', kind: 'machine', mine: true, sessions: [], connector: { alive: false }, ...over });
  assert.ok(R.canReconnect(p()));
  assert.ok(R.canReconnect(p({ connector: null })), 'a machine that lost its connector too');
  assert.ok(!R.canReconnect(p({ connector: { alive: true } })));
  assert.ok(!R.canReconnect(p({ mine: false })), 'the code is bound to a machine of the caller');
  assert.ok(!R.canReconnect(p({ kind: 'application' })));
  assert.ok(!R.canReconnect(null));
});

test('canReturn: a retired machine of mine, merged into none', () => {
  const m = (over) => ({ name: 'box', kind: 'machine', mine: true, retired_at: '2026-01-02T03:04:05Z', merged_into: null, ...over });
  assert.ok(R.canReturn(m()));
  assert.ok(!R.canReturn(m({ mine: false })));
  assert.ok(!R.canReturn(m({ mine: undefined })));
  assert.ok(!R.canReturn(m({ merged_into: 'desk' })));
  assert.ok(!R.canReturn(m({ retired_at: null })));
  assert.ok(!R.canReturn(m({ kind: 'application' })));
  assert.ok(!R.canReturn(null));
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

test('browserSystem: the computer this browser runs on, or a phone', () => {
  const on = (userAgent, maxTouchPoints = 0) => R.browserSystem({ userAgent, maxTouchPoints });
  assert.equal(on('Mozilla/5.0 (Windows NT 10.0; Win64; x64)'), 'windows');
  assert.equal(on('Mozilla/5.0 (Windows NT 10.0; Win64; x64)', 10), 'windows', 'a touch screen on a PC');
  assert.equal(on('Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)'), 'macos');
  assert.equal(on('Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)', 5), 'phone', 'an iPad says it is a Mac');
  assert.equal(on('Mozilla/5.0 (X11; Linux x86_64)'), 'linux');
  assert.equal(on('Mozilla/5.0 (Linux; Android 15; Pixel 9) Mobile'), 'phone');
  assert.equal(on('Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X)'), 'phone');
  assert.equal(on('curl/8'), null);
  assert.equal(R.browserSystem(null), null);
});

test('newcomer: a machine of mine that did not answer when the panel opened', () => {
  const p = (machine, alive, over) => ({ machine, kind: 'machine', mine: true, sessions: [], connector: { alive }, ...over });
  const before = R.answering([p('desk', true), p('old', false)]);
  assert.deepEqual(before, ['desk']);
  assert.equal(R.newcomer([p('desk', true), p('old', false)], before), null);
  assert.equal(R.newcomer([p('desk', true), p('box', true)], before).machine, 'box');
  assert.equal(R.newcomer([p('old', true)], before).machine, 'old', 'one that came back counts too');
  assert.equal(R.newcomer([p('box', true, { mine: false })], before), null);
  assert.equal(R.newcomer([p('box', false)], before), null, 'enrolled, not there yet');
});

test('sw.js registers both modules', () => {
  const sw = readFileSync(STATIC + 'pwa/sw.js', 'utf8');
  for (const m of ['machine-connect.js', 'machine-connect-pure.js']) assert.ok(sw.includes(`'${m}'`), m);
});
