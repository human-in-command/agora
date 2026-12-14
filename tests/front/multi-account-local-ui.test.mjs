// Pure unit tests for multi-account UI controls, local provider cards, and
// `subscription · tool` labels across Subscriptions and 3D Network view (#466).
//
// COMMAND (from the repository root): node --test tests/front/multi-account-local-ui.test.mjs

import assert from 'node:assert/strict';
import { beforeEach, test } from 'node:test';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

import { accountAutoPickToggle, isLocalAccount, shownAccounts } from '../../web/js/machines-pure.js';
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

test('accountAutoPickToggle is visible only on unmeasured free accounts and localizes in EN/FR', () => {
  const unmeasuredFree = { id: 5, provider: 'opencode', label: 'OpenCode Zen', type: 'subscription', billing_tier: 'free', effective_billing_tier: 'free', filling_known: false, quotas: [], auto_pick: false };
  const unmeasuredPaid = { id: 8, provider: 'xai', label: 'Grok', type: 'subscription', billing_tier: 'paid', effective_billing_tier: 'paid', filling_known: false, quotas: [], auto_pick: false };
  const freeOverriddenPaid = { id: 9, provider: 'mistral', label: 'Mistral', type: 'subscription', billing_tier: 'paid', detected_billing_tier: 'free', effective_billing_tier: 'paid', filling_known: false, quotas: [], auto_pick: false };
  const paidOverriddenFree = { id: 10, provider: 'cursor', label: 'Cursor', type: 'subscription', billing_tier: 'free', detected_billing_tier: 'paid', effective_billing_tier: 'free', filling_known: false, quotas: [], auto_pick: true };
  const measured = { id: 6, provider: 'anthropic', label: 'Claude', type: 'subscription', billing_tier: 'paid', effective_billing_tier: 'paid', filling_known: true, quotas: [{ window: '5h', utilization: 10 }], auto_pick: false };
  const local = { id: 7, provider: 'local-llm', label: 'Local', type: 'local', billing_tier: 'local', effective_billing_tier: 'local', filling_known: false, quotas: [], auto_pick: false };

  setAppLanguage('en');
  const off = accountAutoPickToggle(unmeasuredFree);
  assert.equal(off.visible, true);
  assert.equal(off.autoPick, false);
  assert.equal(off.next, true);
  assert.equal(off.label, '+ Allow in automatic selection');

  const on = accountAutoPickToggle({ ...unmeasuredFree, auto_pick: true });
  assert.equal(on.visible, true);
  assert.equal(on.autoPick, true);
  assert.equal(on.next, false);
  assert.equal(on.label, '✓ Allow in automatic selection');
  assert.match(on.cssClass, /\bon\b/);

  // Paid accounts never show the ghost auto_pick toggle, even when unmeasured.
  assert.equal(accountAutoPickToggle(unmeasuredPaid).visible, false);
  assert.equal(accountAutoPickToggle(freeOverriddenPaid).visible, false);
  // Paid account overridden to free shows the toggle so the owner can opt out.
  assert.equal(accountAutoPickToggle(paidOverriddenFree).visible, true);
  assert.equal(accountAutoPickToggle(paidOverriddenFree).autoPick, true);
  assert.equal(accountAutoPickToggle(paidOverriddenFree).next, false);
  assert.equal(accountAutoPickToggle(measured).visible, false);
  assert.equal(accountAutoPickToggle(local).visible, false);

  setAppLanguage('fr');
  assert.equal(accountAutoPickToggle(unmeasuredFree).label, '+ Autoriser en choix automatique');
  assert.equal(tp('abonnements.tool_used'), 'Outil utilisé');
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

  const scene = readFileSync(STATIC + 'js/network-scene.js', 'utf8');
  assert.match(scene, /\bformatAgentAddress\b/);
});
