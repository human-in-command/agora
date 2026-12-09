// Pure unit tests for the /admin "Agent commands" card
// (admin-commands-pure.js — no DOM, no network).
//
// COMMAND (from the repository root):
//   node --test tests/front/admin-commands.test.mjs

import assert from 'node:assert/strict';
import fs from 'node:fs';
import test from 'node:test';
import { setAppLanguage } from '../../web/js/i18n-pure.js';
import * as P from '../../web/js/admin-commands-pure.js';

const agent = (handle, uses, errors, refused = 0) => ({ agent_id: 1, agent_handle: handle, uses, errors, refused });
const payload = (commands, agents = []) => ({ commands: { window_7d: { by_command: commands, by_agent: agents } } });

test('the module is registered in the service worker', () => {
  const sw = fs.readFileSync(new URL('../../web/pwa/sw.js', import.meta.url), 'utf8');
  assert.ok(sw.includes("'admin-commands-pure.js'"));
});

test('the allowlist drops unknown fields and anything that is not a plain name', () => {
  const out = P.sanitizeCommandUsage(payload([
    { command: 'read', uses: 2, errors: 1, arguments: 'PRIVATE', top_errors: [{ error: 'PRIVATE words', uses: 1 }] },
    { command: 'PRIVATE words', uses: 2 },
    { command: 'unused', uses: 0 },
  ], [{ agent_handle: 'a@b', uses: 1, session: 'PRIVATE' }]));
  assert.ok(!JSON.stringify(out).includes('PRIVATE'));
  assert.deepEqual(out.window_7d.by_command.map((c) => c.command), ['read']);
  assert.equal(out.window_30d.by_command.length, 0);
  assert.equal(P.sanitizeCommandUsage(null), null);
  assert.equal(P.sanitizeCommandUsage({}), null);
});

test('refusals stay out of the failure rate', () => {
  setAppLanguage('fr');
  const m = P.buildCommandsCardModel(P.sanitizeCommandUsage(payload([
    { command: 'write', uses: 100, errors: 2, refused: 60, top_errors: [{ error: 'usage', uses: 2 }], p50_ms: 250, p95_ms: 2500 },
    { command: 'read', uses: 300, errors: 0, refused: 0, top_errors: [] },
  ])));
  assert.deepEqual(m.commands.map((c) => c.command), ['read', 'write']);
  const write = m.commands[1];
  assert.equal(write.failures, '2 %');
  assert.equal(write.refused, 60);
  assert.equal(write.tone, '');
  assert.equal(write.error, 'mal écrite');
  assert.equal(write.p50, '250 ms');
  assert.equal(write.p95, '2,5 s');
  assert.equal(m.commands[0].error, '—');
  assert.equal(m.commands[0].p50, '—');
});

test('agents: the most active, and those that fail most often', () => {
  const m = P.buildCommandsCardModel(P.sanitizeCommandUsage(payload([{ command: 'read', uses: 1 }], [
    agent('busy@box', 500, 5),
    agent('clumsy@box', 40, 20),
    agent('new@box', 3, 3), // too few uses to judge
    agent('clean@box', 100, 0, 50),
  ])));
  assert.deepEqual(m.active.map((a) => a.handle), ['busy@box', 'clean@box', 'clumsy@box', 'new@box']);
  assert.deepEqual(m.failing.map((a) => a.handle), ['clumsy@box', 'busy@box']);
  assert.equal(m.failing[0].tone, 'bad');
});

test('windows, caps and absence', () => {
  const many = Array.from({ length: 20 }, (_, i) => ({ command: `c${i}`, uses: 1 }));
  const s = P.sanitizeCommandUsage(payload(many));
  const m = P.buildCommandsCardModel(s, '7d', { maxCommands: 15 });
  assert.equal(m.commands.length, 15);
  assert.equal(m.extraCommands, 5);
  assert.deepEqual([P.buildCommandsCardModel(s, '30d').empty, P.buildCommandsCardModel(s, '30d').days], [true, 30]);
  assert.equal(P.buildCommandsCardModel(null).available, false);
});

test('formats and labels', () => {
  setAppLanguage('en');
  assert.equal(P.formatMs(2500), '2.5 s');
  assert.equal(P.formatMs(120000), '2 min');
  assert.equal(P.formatFailures(1, 1000), '< 1 %');
  assert.equal(P.commandsT('cmd.title'), 'Agent commands');
  setAppLanguage('fr');
  assert.equal(P.commandsT('cmd.title'), 'Commandes des agents');
  assert.equal(P.formatFailures(0, 10), '0 %');
});
