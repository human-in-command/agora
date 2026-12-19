// Pure unit tests for multi-account UI controls, local provider cards, and
// `subscription · tool` labels across Subscriptions and 3D Network view (#466).
//
// COMMAND (from the repository root): node --test tests/front/multi-account-local-ui.test.mjs

import assert from 'node:assert/strict';
import { beforeEach, test } from 'node:test';
import { readFileSync } from 'node:fs';
import { sceneSource } from './network-scene-source.mjs';
import { fileURLToPath } from 'node:url';

import { isLocalAccount, shownAccounts } from '../../web/js/machines-pure.js';
import { formatAgentAddress } from '../../web/js/agent-address-pure.js';
import { setAppLanguage, tp } from '../../web/js/i18n-pure.js';

const STATIC = fileURLToPath(new URL('../../web/', import.meta.url));

beforeEach(() => setAppLanguage('en'));

test('isLocalAccount and shownAccounts keep local provider accounts visible', () => {
  const local = { id: 1, provider: 'local-llm', type: 'local', billing_tier: 'local', filling_known: false, machines: [], quotas: [] };
  const paid = { id: 2, provider: 'anthropic', type: 'subscription', billing_tier: 'paid', filling_known: true, machines: [], quotas: [{ window: '5h', utilization: 20 }] };
  const ghost = { id: 3, provider: 'xai', type: 'subscription', billing_tier: 'paid', filling_known: false, machines: [], quotas: [] };
  assert.equal(isLocalAccount(local), true);
  assert.equal(isLocalAccount(paid), false);
  assert.deepEqual(shownAccounts([paid, local, ghost]).map((c) => c.id), [2, 1]);
});


test('formatAgentAddress formats tool and subscription cleanly for 3D Network view', () => {
  const opts = { includeMachine: false, includeModel: false, includeId: false };
  assert.equal(formatAgentAddress({ agent_type: 'claude-code', model: 'claude-opus-5-5' }, opts), 'Claude Code · Claude');
  assert.equal(formatAgentAddress({ agent_type: 'opencode', provider: 'openrouter', model: 'openrouter/free' }, opts), 'OpenCode · OpenRouter');
  assert.equal(formatAgentAddress({ agent_type: 'opencode', provider: 'opencode', account_label: 'OpenCode Zen' }, opts), 'OpenCode · OpenCode Zen');
  assert.equal(formatAgentAddress({ agent_type: 'opencode', provider: 'local', account_label: 'Local GPU' }, opts), 'OpenCode · Local GPU');
  assert.equal(formatAgentAddress({ agent_type: 'opencode', provider: 'requesty', account_label: 'Requesty' }, opts), 'OpenCode · Requesty');
  assert.equal(formatAgentAddress({ agent_type: 'opencode', provider: 'kilo', account_label: 'Kilo Gateway' }, opts), 'OpenCode · Kilo Gateway');
  assert.equal(formatAgentAddress({ agent_type: 'zcode', model: 'glm-5.3' }, opts), 'ZCode · GLM');
  assert.equal(formatAgentAddress({ agent_type: 'cursor-agent', model: 'claude-sonnet-5-5' }, opts), 'Cursor');
  assert.equal(formatAgentAddress(null, opts), '');
});

test('subscriptions.js, network.js and network-scene.js wire #466 controls and agent address', () => {
  const subs = [readFileSync(STATIC + 'js/subscriptions.js', 'utf8'),
    readFileSync(STATIC + 'js/subscriptions-drawer.js', 'utf8')].join('\n');
  assert.match(subs, /\/api\/v3\/ui\/tool-accounts\/\$\{c\.id\}\/preferred-tool/);
  assert.match(subs, /\/api\/v3\/ui\/tool-accounts\/\$\{c\.id\}\/auto-pick/);
  assert.match(subs, /\/api\/v3\/ui\/tool-accounts'/);
  assert.match(subs, /errorBox\(e\)/);
  assert.match(subs, /localStatusBlock\(c\)/);

  const net = ['js/network.js', 'js/network-panels.js']
    .map((rel) => readFileSync(STATIC + rel, 'utf8')).join('\n');
  assert.match(net, /\bformatAgentAddress\b/);

  const scene = sceneSource();
  assert.match(scene, /\bformatAgentAddress\b/);
});
