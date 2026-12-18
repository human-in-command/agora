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

import { formatSpawnRefusalHeadline } from '../../web/js/spawn-refusal-pure.js';

test('a model already qualified by its provider is not prefixed by the tool again', () => {
  const h = (tool, model) => formatSpawnRefusalHeadline({ tool, model, state: 'failed' });
  assert.match(h('opencode', 'opencode/muse-ember-1.1-free'), /\(opencode\/muse-ember-1\.1-free\)/);
  assert.doesNotMatch(h('opencode', 'opencode/muse-ember-1.1-free'), /opencode\/opencode/);
  assert.match(h('opencode', 'openrouter/x:free'), /\(opencode\/openrouter\/x:free\)/);
});
