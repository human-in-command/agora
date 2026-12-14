// Unit tests for canonicalAccountName prefix deduplication and orphan-sibling handling:
// avoids "OpenAI · OpenAI (ChatGPT Free)" / "xAI · xAI (Grok Build)" when account.label
// already starts with the canonical provider name, and ignores unbound orphan siblings.
//
// COMMAND (from repository root):
//   node --test tests/front/canonical-account-name.test.mjs

import assert from 'node:assert/strict';
import { test } from 'node:test';

import { canonicalAccountName } from '../../web/js/account-quota-pure.js';

test('canonicalAccountName avoids duplicating a provider prefix already in account.label', () => {
  const openaiTwo = [
    { id: 1, provider: 'openai', label: 'OpenAI (ChatGPT Free)', machines: [{ name: 'host-a' }] },
    { id: 2, provider: 'openai', label: 'OpenAI Plus', suspended: true, machines: [] },
  ];
  assert.equal(canonicalAccountName(openaiTwo[0], openaiTwo), 'OpenAI (ChatGPT Free)');
  assert.equal(canonicalAccountName(openaiTwo[1], openaiTwo), 'OpenAI Plus');

  const xaiTwo = [
    { id: 3, provider: 'xai', label: 'xAI (Grok Build)', machines: [{ name: 'host-a' }] },
    { id: 4, provider: 'xai', label: 'Legacy', suspended: true, machines: [] },
  ];
  assert.equal(canonicalAccountName(xaiTwo[0], xaiTwo), 'xAI (Grok Build)');
  assert.equal(canonicalAccountName(xaiTwo[1], xaiTwo), 'xAI · Legacy');

  // Exact match or separator variants do not duplicate; word-boundary mismatch keeps prefix.
  const variants = [
    { id: 10, provider: 'openai', label: 'OpenAI' },
    { id: 11, provider: 'openai', label: 'openai-work' },
    { id: 12, provider: 'openai', label: 'OpenAI(Team)' },
    { id: 13, provider: 'openai', label: 'OpenAI/Pro' },
    { id: 14, provider: 'openai', label: 'OpenAI · EU' },
    { id: 15, provider: 'openai', label: 'OpenAIPlus' },
  ];
  assert.equal(canonicalAccountName(variants[0], variants), 'OpenAI');
  assert.equal(canonicalAccountName(variants[1], variants), 'openai-work');
  assert.equal(canonicalAccountName(variants[2], variants), 'OpenAI(Team)');
  assert.equal(canonicalAccountName(variants[3], variants), 'OpenAI/Pro');
  assert.equal(canonicalAccountName(variants[4], variants), 'OpenAI · EU');
  assert.equal(canonicalAccountName(variants[5], variants), 'OpenAI · OpenAIPlus');
});

test('canonicalAccountName ignores unbound non-suspended orphan siblings when counting duplicates', () => {
  const withOrphan = [
    { id: 20, provider: 'openai', label: 'ChatGPT Free', machines: [{ name: 'host-a' }] },
    { id: 21, provider: 'openai', label: 'Old Orphan', suspended: false, machines: [] },
  ];
  assert.equal(canonicalAccountName(withOrphan[0], withOrphan), 'OpenAI');

  // A suspended sibling still appears on screen, so disambiguation stays active (without prefix dup).
  const withSuspended = [
    { id: 22, provider: 'openai', label: 'ChatGPT Free', machines: [{ name: 'host-a' }] },
    { id: 23, provider: 'openai', label: 'Legacy', suspended: true, machines: [] },
  ];
  assert.equal(canonicalAccountName(withSuspended[0], withSuspended), 'OpenAI · ChatGPT Free');
});
