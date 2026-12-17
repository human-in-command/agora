// Pure unit tests: the provider badge of a session of the Network view (GH #933) — the
// single decision (provider, model, tool → nothing, or letter + color token), the model
// families the server names, the unknown provider, the uniqueness of letter and color, the
// tint resolution and the wiring of the scene.
// COMMAND: node --test tests/front/provider-badge-933.test.mjs
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const STATIC = fileURLToPath(new URL('../../web/', import.meta.url));
const { badgeOf, badgeTint } = await import(STATIC + 'js/provider-badge-pure.js');

test('the tool that says its provider has no badge', () => {
  for (const tool of ['claude-code', 'codex', 'gemini', 'grok', 'cursor-ide', 'zcode', 'copilot']) {
    assert.equal(badgeOf('openrouter', 'gpt-5', tool), null, tool);
    assert.equal(badgeOf('', '', tool), null, `${tool} without account`);
  }
});

test('OpenCode always has a badge: its providers, the local machine, the unknown', () => {
  assert.deepEqual(badgeOf('openrouter', 'gpt-5', 'opencode'), { letter: 'O', tint: 'depot-4' });
  assert.deepEqual(badgeOf('kilo', 'glm-5.3', 'opencode'), { letter: 'K', tint: 'depot-9' });
  assert.deepEqual(badgeOf('requesty', '', 'opencode'), { letter: 'R', tint: 'depot-3' });
  assert.deepEqual(badgeOf('opencode', 'kimi-k2', 'opencode'), { letter: 'Z', tint: 'depot-2' });
  assert.deepEqual(badgeOf('zai', 'zai-glm-5-3', 'opencode'), { letter: 'G', tint: 'depot-0' });
  assert.deepEqual(badgeOf('deepseek', 'deepseek-v4-1-flash-1017', 'opencode'), { letter: 'D', tint: 'depot-5' });
  for (const local of ['local', 'local-llm', 'ollama', 'lmstudio', 'vllm']) {
    assert.deepEqual(badgeOf(local, 'qwen3', 'opencode'), { letter: 'L', tint: 'depot-6' }, local);
  }
  assert.deepEqual(badgeOf('', 'qwen3', 'opencode'), { letter: '?', tint: 'compte-autre' },
    'no account known: not the machine, a neutral "?"');
  assert.deepEqual(badgeOf('acme', 'x', 'opencode'), { letter: 'A', tint: 'compte-autre' },
    'unknown: neutral, its first letter');
  assert.deepEqual(badgeOf('groq', '', 'opencode'), { letter: 'G', tint: 'compte-autre' },
    'its first letter, neutral');
  assert.deepEqual(badgeOf('anthropic', 'claude-opus-5-5', 'opencode'), { letter: 'C', tint: 'depot-1' });
  assert.deepEqual(badgeOf('google', 'gemini-3', 'opencode'), { letter: 'G', tint: 'depot-12' });
  assert.deepEqual(badgeOf('cursor', '', 'opencode'), { letter: 'C', tint: 'depot-11' });
});

test('under Vibe the model tells: Mistral is home, GLM says GLM, DeepSeek says D', () => {
  for (const mistral of ['mistral-large-3', 'devstral-medium', 'codestral-latest', 'ministral-8b',
    'magistral-medium', 'zai-mistral-medium-3']) {
    assert.equal(badgeOf('mistral', mistral, 'vibe'), null, mistral);
  }
  assert.equal(badgeOf('mistral', '', 'vibe'), null, 'the account says it');
  // the model names the server sends, with or without a provider prefix
  for (const glm of ['zai-glm-5-3', 'glm-5.3', 'acme/glm-5.4-flash']) {
    assert.deepEqual(badgeOf('mistral', glm, 'vibe'), { letter: 'G', tint: 'depot-0' },
      `${glm}: GLM says GLM, whatever the account`);
    assert.deepEqual(badgeOf('', glm, 'vibe'), { letter: 'G', tint: 'depot-0' }, glm);
  }
  for (const deepseek of ['deepseek-v4-1-flash-1017', 'deepseek-v4']) {
    assert.deepEqual(badgeOf('mistral', deepseek, 'vibe'), { letter: 'D', tint: 'depot-5' }, deepseek);
    assert.deepEqual(badgeOf('', deepseek, 'vibe'), { letter: 'D', tint: 'depot-5' }, deepseek);
  }
  assert.deepEqual(badgeOf('', 'qwen3-235b', 'vibe'), { letter: 'Q', tint: 'compte-autre' },
    'any other model: neutral, its first letter');
  assert.deepEqual(badgeOf('', '', 'vibe'), { letter: '?', tint: 'compte-autre' },
    'no model, no account: a neutral "?"');
});

test('no two providers share a letter and a color', () => {
  const seen = new Set();
  const cases = [['claude-code', 'anthropic'], ['codex', 'openai'], ['gemini', 'google'], ['grok', 'xai'],
    ['cursor-ide', 'cursor'], ['opencode', 'openrouter'], ['opencode', 'kilo'], ['opencode', 'requesty'],
    ['opencode', 'opencode'], ['opencode', 'zai'], ['opencode', 'local'], ['opencode', 'acme'],
    ['opencode', 'deepseek'], ['opencode', 'groq'], ['opencode', 'xai'], ['opencode', 'anthropic'],
    ['opencode', 'openai'], ['opencode', 'google'], ['opencode', 'cursor'], ['vibe', 'mistral'], ['vibe', 'zai']];
  const perProvider = new Map();
  for (const [tool, provider] of cases) {
    const b = badgeOf(provider, '', tool);
    if (!b) continue;
    const key = `${b.letter}|${b.tint}`;
    assert.ok(!perProvider.has(provider) || perProvider.get(provider) === key,
      `${provider} changes badge with the tool`);
    if (perProvider.has(provider)) continue;
    perProvider.set(provider, key);
    assert.ok(!seen.has(key), `${provider} shares ${key}`);
    seen.add(key);
  }
  assert.ok(perProvider.size >= 10, 'the badges tell the providers apart');
});

test('the tint of a badge is a token of the scene palette', () => {
  const P = { depots: ['#79afff', '#fc8c45', '#1acaa4', '#c194ff', '#18c1e8', '#fa7fb3'],
    comptes: { autre: '#9aa0c4' } };
  assert.equal(badgeTint(P, 'depot-4'), '#18c1e8');
  assert.equal(badgeTint(P, 'depot-5'), '#fa7fb3');
  assert.equal(badgeTint(P, 'depot-0'), '#79afff');
  assert.equal(badgeTint(P, 'compte-autre'), '#9aa0c4');
});

test('the scene draws the badge beside the machine pill, in both renderings', () => {
  const scene = readFileSync(STATIC + 'js/network-scene.js', 'utf8');
  const marks = readFileSync(STATIC + 'js/network-badge.js', 'utf8');
  const count = (body, pattern) => body.split(pattern).length - 1;
  assert.equal(count(scene, 'sessionMarks(s,'), 2, 'the two session builders: Advanced and Plain');
  assert.ok(marks.includes('badgeOf('), 'the marks ask the pure decision');
  assert.ok(marks.includes('drawBadge(') && marks.includes('drawMachine('), 'the badge and the pill');
  assert.ok(marks.includes('mark.center.set(-0.35, -0.35)'), 'the badge over the top edge of the icon');
  assert.equal(count(marks, '1.35'), 1, 'only the pill at the bottom');
  const sw = readFileSync(STATIC + 'pwa/sw.js', 'utf8');
  for (const m of ["'network-badge.js'", "'provider-badge-pure.js'"]) {
    assert.ok(sw.includes(m), `${m} registered in the service worker`);
  }
});
