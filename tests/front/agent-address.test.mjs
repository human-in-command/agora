// Pure unit tests for the single canonical agent-address formatter:
// `machine · tool · subscription · model` + session identifier.
//
// COMMAND (from the repository root): node --test tests/front/agent-address.test.mjs

import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

import {
  agentAddressParts,
  formatAgentAddress,
  formatLaunchAddress,
  offerModelSubscription,
} from '../../web/js/agent-address-pure.js';

const STATIC = fileURLToPath(new URL('../../web/', import.meta.url));

test('formatAgentAddress composes machine · tool · subscription · model · #code', () => {
  const session = {
    machine: 'workstation',
    agent_type: 'opencode',
    provider: 'requesty',
    account_label: 'Requesty',
    model: 'requesty/coding/gemini-2.5-pro',
    code: 'abc12',
    session_id: 42,
  };
  assert.equal(
    formatAgentAddress(session, { shortModel: false }),
    'workstation · OpenCode · Requesty · requesty/coding/gemini-2.5-pro · #abc12',
  );
  assert.equal(
    formatAgentAddress(session),
    'workstation · OpenCode · Requesty · gemini-2.5-pro · #abc12',
  );
  assert.equal(
    formatAgentAddress(session, { includeModel: false, includeId: false }),
    'workstation · OpenCode · Requesty',
  );
});

test('formatAgentAddress supports participant and overview shapes (session_code / code / id)', () => {
  assert.equal(
    formatAgentAddress({
      machine: 'devbox',
      agent_type: 'opencode',
      provider: 'kilo',
      account_label: 'Kilo Gateway',
      model: 'kilo/z-ai/glm-5.3:free',
      session_id: 99,
      session_code: 'xy78z',
    }, { shortModel: false }),
    'devbox · OpenCode · Kilo Gateway · kilo/z-ai/glm-5.3:free · #xy78z',
  );

  // Overview shape carries both session_id and code (not session_code).
  assert.equal(
    formatAgentAddress({
      agent_handle: 'worker-opencode@workstation',
      agent_type: 'opencode',
      provider: 'local',
      account_label: 'Local GPU',
      model: 'localbox/qwen-35b',
      session_id: 105,
      code: 'loc99',
    }, { shortModel: false }),
    'workstation · OpenCode · Local GPU · localbox/qwen-35b · #loc99',
  );

  // Usage row without code falls back to numeric #id.
  assert.equal(
    formatAgentAddress({
      id: 312,
      machine: 'workstation',
      tool: 'claude-code',
      provider: 'anthropic',
      account_label: 'Claude',
      model: 'claude-sonnet-5-5',
    }, { shortModel: false }),
    'workstation · Claude Code · Claude · claude-sonnet-5-5 · #312',
  );
});

test('formatAgentAddress never guesses a subscription for multi-account opencode when absent', () => {
  const parts = agentAddressParts({
    machine: 'workstation',
    agent_type: 'opencode',
    model: 'localbox/qwen-35b',
    code: 'noacc',
  });
  assert.equal(parts.subscription, '');
  assert.equal(
    formatAgentAddress({
      machine: 'workstation',
      agent_type: 'opencode',
      model: 'localbox/qwen-35b',
      code: 'noacc',
    }, { shortModel: false }),
    'workstation · OpenCode · localbox/qwen-35b · #noacc',
  );
});

test('formatAgentAddress avoids duplicating tool and subscription when identical (Cursor)', () => {
  assert.equal(
    formatAgentAddress({
      machine: 'workstation',
      agent_type: 'cursor-agent',
      provider: 'cursor',
      account_label: 'Cursor',
      model: 'gpt-5.3',
      code: 'cur01',
    }, { shortModel: false }),
    'workstation · Cursor · gpt-5.3 · #cur01',
  );
});

test('formatAgentAddress masks foreign/external agents and passes humans through', () => {
  assert.equal(
    formatAgentAddress({
      external: true,
      ref: 'dispo:7',
      display_name: 'Partner Agent',
      machine: 'secret-host',
      agent_type: 'claude-code',
      account_label: 'Secret Plan',
      model: 'claude-opus-5-5',
      code: 'priv1',
    }),
    'dispo:7',
  );
  assert.equal(
    formatAgentAddress({ agent_type: 'human', handle: 'owner@agora', display_name: 'Owner' }),
    'owner@agora',
  );
  assert.equal(formatAgentAddress(null), '');
});

test('offerModelSubscription and formatLaunchAddress strictly follow per-account model catalogs', () => {
  const opencodeOffer = {
    machine: 'workstation',
    tool: 'opencode',
    provider: 'opencode',
    account_label: 'OpenCode Zen',
    accounts: [
      { tool_account_id: 1, provider: 'opencode', label: 'OpenCode Zen', is_default: true, models: ['opencode/zen-free'] },
      { tool_account_id: 2, provider: 'requesty', label: 'Requesty', is_default: false, models: ['requesty/coding/gemini-2.5-pro'] },
      { tool_account_id: 3, provider: 'kilo', label: 'Kilo Gateway', is_default: false, models: ['kilo/z-ai/glm-5.3:free'] },
      { tool_account_id: 4, provider: 'local', label: 'Local GPU', is_default: false, models: ['localbox/qwen-35b'] },
    ],
  };

  assert.equal(offerModelSubscription(opencodeOffer, 'requesty/coding/gemini-2.5-pro'), 'Requesty');
  assert.equal(offerModelSubscription(opencodeOffer, 'kilo/z-ai/glm-5.3:free'), 'Kilo Gateway');
  assert.equal(offerModelSubscription(opencodeOffer, 'localbox/qwen-35b'), 'Local GPU');
  assert.equal(offerModelSubscription(opencodeOffer, 'opencode/zen-free'), 'OpenCode Zen');
  // Explicit model outside every account's list must NEVER fall back to OpenCode Zen.
  assert.equal(offerModelSubscription(opencodeOffer, 'unknown/model-x'), '');
  // Empty/default model resolves to the default account.
  assert.equal(offerModelSubscription(opencodeOffer, ''), 'OpenCode Zen');

  assert.equal(
    formatLaunchAddress(opencodeOffer, 'requesty/coding/gemini-2.5-pro', { shortModel: false }),
    'workstation · OpenCode · Requesty · requesty/coding/gemini-2.5-pro',
  );
  assert.equal(
    formatLaunchAddress(opencodeOffer, 'kilo/z-ai/glm-5.3:free', { shortModel: false }),
    'workstation · OpenCode · Kilo Gateway · kilo/z-ai/glm-5.3:free',
  );
});

test('all aligned UI surfaces import formatAgentAddress or formatLaunchAddress from agent-address-pure.js', () => {
  const files = [
    'js/sessions-shared.js',
    'js/sessions-cards.js',
    'js/network-panels.js',
    'js/network-tips.js',   // the scene's cards and tooltips (cut out of network-scene.js)
    'js/network-curves.js',
    'js/network-monitor.js',
    'js/participants.js',
    'js/messages-card.js',
    'js/usage.js',
    'js/participant-picker-launch-ui.js',
    'js/participant-picker-models.js',
    'js/participant-picker-catalog.js',
    'js/session-actions-strips.js',
  ];
  for (const rel of files) {
    const src = readFileSync(STATIC + rel, 'utf8');
    assert.match(src, /agent-address-pure\.js/, `${rel} must import agent-address-pure.js`);
  }
  const usageSrc = readFileSync(STATIC + 'js/usage.js', 'utf8');
  assert.doesNotMatch(usageSrc, /agent_type:\s*'claude-code'/, 'usage.js must not hardcode claude-code for menuButton');
});
