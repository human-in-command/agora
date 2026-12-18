import test from 'node:test';
import assert from 'node:assert/strict';
import { offersWithoutModel, withoutBlockedTools } from '../../web/js/machines-participants-pure.js';

test('only a tool that needs a model and declares none is blocked', () => {
  const offers = [
    { machine: 'a', tool: 'opencode', requires_model: true, models: [], accounts: [{ models: [] }] },
    { machine: 'b', tool: 'opencode', requires_model: true, models: [], accounts: [{ models: ['opencode/big-pickle'] }] },
    { machine: 'a', tool: 'claude-code', models: [] },
  ];
  const blocked = offersWithoutModel(offers);
  assert.deepEqual(blocked.map((o) => `${o.machine}/${o.tool}`), ['a/opencode']);
  const tools = withoutBlockedTools(new Map([['a', ['opencode', 'claude-code']], ['b', ['opencode']]]), blocked);
  assert.deepEqual(tools.get('a'), ['claude-code']);
  assert.deepEqual(tools.get('b'), ['opencode']);
});

import { failureReason, formatSpawnRefusalHeadline, launchRefusalText } from '../../web/js/spawn-refusal-pure.js';

test('repository approval refusals read in the interface language, with the remedy (#1039)', () => {
  const err = { status: 409, body: {
    error: 'repository_needs_approval', machine: 'host-a', tool: 'opencode',
    repository: 'odea', path: '/home/dev/odea',
    why: 'Project /home/dev/odea is not yet approved on host-a: opencode requires approval before spawning.',
  } };
  const txt = launchRefusalText(err, { machine: 'host-a', tool: 'opencode' });
  assert.match(txt, /\/home\/dev\/odea/);
  assert.match(txt, /host-a/);
  assert.match(txt, /approuve-le dans la vue Machines/);
  assert.doesNotMatch(txt, /requires approval before spawning/);

  const line = failureReason({
    reason_code: 'repository_needs_approval', repository: 'odea', path: '/home/dev/odea',
    machine: 'host-a', tool: 'opencode', reason: 'Project /home/dev/odea is not yet approved on host-a: opencode requires approval before spawning.',
  });
  assert.match(line, /approuve-le dans la vue Machines/);
  assert.doesNotMatch(line, /requires approval/);
});

test('exhausted and owner-decision refusals are localized too (#1039)', () => {
  const ex = launchRefusalText({ status: 409, body: {
    error: 'account_exhausted', label: 'Anthropic Pro', provider: 'anthropic', tool: 'claude-code',
    resets_at: '2026-01-01T14:00:00Z', why: 'The Anthropic Pro subscription (anthropic) has no credit left for claude-code: its week quota is at the wall.',
  } }, { tool: 'claude-code' });
  assert.match(ex, /Anthropic Pro/);
  assert.match(ex, /plus de crédit/);
  assert.match(ex, /Remise à/);
  assert.doesNotMatch(ex, /has no credit left/);

  const tc = launchRefusalText({ status: 409, body: {
    error: 'tool_to_confirm', tool: 'claude-code', machine: 'host-a',
    why: 'Tool "claude-code" on machine "host-a" is installed and detected, but its owner has not accepted it yet.',
  } }, {});
  assert.match(tc, /claude-code/);
  assert.match(tc, /Machines/);
  assert.equal(launchRefusalText({ status: 409, body: { error: 'unknown_code', why: 'raw' } }, {}), null);
});

test('a model already qualified by its provider is not prefixed by the tool again', () => {
  const h = (tool, model) => formatSpawnRefusalHeadline({ tool, model, state: 'failed' });
  assert.match(h('opencode', 'opencode/muse-ember-1.1-free'), /\(opencode\/muse-ember-1\.1-free\)/);
  assert.doesNotMatch(h('opencode', 'opencode/muse-ember-1.1-free'), /opencode\/opencode/);
  assert.match(h('opencode', 'openrouter/x:free'), /\(opencode\/openrouter\/x:free\)/);
});
