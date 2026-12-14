// Unit and regression tests for the redesigned "Intelligence levels" panel (#662):
// - Resting view: 5 cognitive tiers with 1st try, honest status, immediate fallback,
//   excluded summary pill, and editorial gold lock treatment on Max tier.
// - Progressive disclosure: exact server-ordered active chain (1..N), same-provider
//   multi-model grouping (+N models), structured excluded reasons (offline, busy,
//   saturated, retry_at cooldown, supervised, manual, non-ZDR, unmeasured, suspended).
// - Graceful fallback when additive backend fields are absent (joining quotaAccounts).
// - Guardrails: line caps, sw.js & index.html parity, acyclic graph, zero innerHTML,
//   zero emojis, token-only WCAG CSS (never color: var(--chart-*)), FR/EN i18n parity.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

import { buildLevelsCascade, groupCandidatesByProvider } from '../../web/js/levels-cascade-pure.js';
import { DICT, setAppLanguage } from '../../web/js/i18n-pure.js';

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..', '..');
const read = (rel) => readFileSync(path.join(ROOT, rel), 'utf8');
const lineCount = (s) => (s.length === 0 ? 0 : s.split(/\r?\n/).length - (s.endsWith('\n') ? 1 : 0));

function stripCssComments(src) {
  let out = '';
  let i = 0;
  while (i < src.length) {
    const start = src.indexOf('/*', i);
    if (start < 0) { out += src.slice(i); break; }
    out += src.slice(i, start);
    const end = src.indexOf('*/', start + 2);
    if (end < 0) break;
    i = end + 2;
  }
  return out;
}

const NOW = Date.parse('2026-12-14T12:00:00Z');

test('buildLevelsCascade renders exact server order, groups multi-model providers, and surfaces retry_at + structured reasons', () => {
  setAppLanguage('fr');
  const view = {
    levels: [
      {
        rank: 20,
        slug: 'standard',
        reason: 'best_quota',
        chosen: { tool: 'opencode', model: 'big-pickle', effort: '', provider: 'opencode', rank: 20 },
        candidates: [
          { tool: 'opencode', model: 'big-pickle', effort: '', provider: 'opencode', billing_tier: 'free', selected: true, eligible: true, saturated: false, reason: 'best_quota', filling: null, pace: null },
          { tool: 'opencode', model: 'free-alt-1', effort: '', provider: 'opencode', billing_tier: 'free', selected: false, eligible: true, saturated: false, reason: 'runner_up', filling: null, pace: null },
          { tool: 'opencode', model: 'free-alt-2', effort: '', provider: 'opencode', billing_tier: 'free', selected: false, eligible: true, saturated: false, reason: 'runner_up', filling: null, pace: null },
          { tool: 'gemini', model: 'gemini-4-neon-medium', effort: 'medium', provider: 'google', billing_tier: 'paid', selected: false, eligible: true, saturated: false, reason: 'runner_up', filling: 31, pace: 0.56 },
          { tool: 'grok', model: 'grok-4.7', effort: '', provider: 'xai', billing_tier: 'free', selected: false, eligible: false, saturated: true, reason: 'saturated', filling: 100, pace: 1.9 },
          { tool: 'opencode', model: 'free-paused', effort: '', provider: 'openrouter', billing_tier: 'free', selected: false, eligible: false, saturated: false, reason: 'quota_paused', retry_at: '2026-12-14T12:14:00Z', retry_attempt: 2, filling: null, pace: null },
          { tool: 'cursor-agent', model: 'composer-2.5', effort: '', provider: 'cursor', billing_tier: 'paid', selected: false, eligible: false, saturated: false, reason: 'supervised', filling: 75, pace: 0.44 },
          { tool: 'vibe', model: 'mistral-large-4.0', effort: '', provider: 'mistral', billing_tier: 'paid', selected: false, eligible: false, saturated: false, reason: 'unknown_filling', filling: null, pace: null },
        ],
      },
      {
        rank: 50,
        slug: 'max',
        reason: 'best_quota',
        chosen: { tool: 'cursor-agent', model: 'claude-fable-5-2', effort: 'high', provider: 'cursor', rank: 50 },
        candidates: [
          { tool: 'cursor-agent', model: 'claude-fable-5-2', effort: 'high', provider: 'cursor', billing_tier: 'paid', selected: true, eligible: true, reason: 'best_quota', filling: 75, pace: 0.44 },
          { tool: 'claude-code', model: 'claude-fable-5-2', effort: '', provider: 'anthropic', billing_tier: 'paid', selected: false, eligible: false, reason: 'suspended', filling: 81, pace: 0.49 },
        ],
      },
    ],
    accounts: [
      { id: 1, provider: 'opencode', label: 'OpenCode Zen', billing_tier: 'free' },
      { id: 2, provider: 'google', label: 'Google', billing_tier: 'paid', filling: 31, pace: 0.56 },
      { id: 3, provider: 'xai', label: 'xAI', billing_tier: 'free', filling: 100 },
      { id: 4, provider: 'openrouter', label: 'OpenRouter', billing_tier: 'free', retry_at: '2026-12-14T12:14:00Z', retry_attempt: 2 },
      { id: 5, provider: 'cursor', label: 'Cursor', billing_tier: 'paid', filling: 75 },
      { id: 6, provider: 'mistral', label: 'Mistral', billing_tier: 'paid' },
      { id: 7, provider: 'anthropic', label: 'Claude', billing_tier: 'paid' },
    ],
  };
  const quotaAccounts = [
    { id: 1, provider: 'opencode', billing_tier: 'free', usage_24h: { tokens: 203_000_000, requests: 1695 } },
  ];

  const items = buildLevelsCascade(view, null, quotaAccounts, NOW);
  assert.equal(items.length, 5);
  const std = items.find((i) => i.rank === 20);
  assert.equal(std.primary.provider, 'opencode');
  assert.equal(std.primary.unmeasuredFree, true);
  assert.equal(std.primary.usage24hTokens, '203 M');
  assert.equal(std.primaryMeta.tierTag, 'Gratuit non-plafonné');
  // Active: 1 selected + 1 grouped opencode runner (+1 extra model) + 1 google paid runner = 3
  assert.equal(std.active.length, 3);
  assert.deepEqual(std.active.map((c) => c.step), [1, 2, 3]);
  assert.deepEqual(std.active[1].extraModels, ['free-alt-2']);
  assert.equal(std.active[2].provider, 'google');
  assert.equal(std.excluded.length, 4);
  assert.equal(std.hasWarnExcluded, true);
  const paused = std.excluded.find((c) => c.reason === 'quota_paused');
  assert.equal(paused.why.badge, '↻ dans 14 min');
  const unm = std.excluded.find((c) => c.reason === 'unknown_filling');
  assert.equal(unm.why.badge, 'Non mesuré');

  const maxTier = items.find((i) => i.rank === 50);
  assert.equal(maxTier.isMax, true);
  assert.equal(maxTier.primaryMeta.tierTone, 'gold');
  assert.match(maxTier.primaryMeta.statusText, /accord explicite humain/i);
});

test('buildLevelsCascade degrades gracefully when additive backend fields are absent', () => {
  setAppLanguage('en');
  const legacyView = {
    levels: [
      {
        rank: 40,
        reason: 'fallback',
        chosen: { tool: 'gemini', model: 'gemini-4-neon-high', effort: 'high', provider: 'google', rank: 30 },
        candidates: [
          { tool: 'claude-code', model: 'claude-opus-5-5', effort: 'high', provider: 'anthropic', reason: 'suspended', filling: 81, pace: 0.49 },
        ],
      },
    ],
    accounts: [
      { id: 2, provider: 'google', label: 'Google', billing_tier: 'paid', filling: 31, pace: 0.56 },
      { id: 7, provider: 'anthropic', label: 'Claude', billing_tier: 'paid' },
    ],
  };
  const items = buildLevelsCascade(legacyView, null, [], NOW);
  const exp = items.find((i) => i.rank === 40);
  assert.equal(exp.warn, true);
  assert.equal(exp.primary.provider, 'google');
  assert.equal(exp.primary.step, 1);
  assert.match(exp.primaryMeta.statusText, /Advanced/);
  assert.equal(exp.excluded.length, 1);
  assert.equal(exp.excluded[0].why.badge, 'Suspended');

  const grouped = groupCandidatesByProvider([
    { provider: 'cursor', reason: 'supervised', eligible: false, model: 'A' },
    { provider: 'cursor', reason: 'supervised', eligible: false, model: 'B' },
    { provider: 'cursor', reason: 'supervised', eligible: false, model: 'C' },
  ]);
  assert.equal(grouped.length, 1);
  assert.deepEqual(grouped[0].extraModels, ['B', 'C']);
  setAppLanguage('fr');
});

test('Levels panel modules pass caps, sw.js & index.html parity, acyclic graph, zero innerHTML, zero emoji, and WCAG token CSS', () => {
  const jsMods = ['levels-panel.js', 'levels-cascade-pure.js', 'levels-panel-pure.js', 'plans.js'];
  const sw = read('web/pwa/sw.js');
  const emojiRe = /[\u{1F300}-\u{1FAFF}\u26A0\u26A1\u2728]/u;
  for (const mod of jsMods) {
    const src = read(path.join('web', 'js', mod));
    assert.ok(lineCount(src) <= 600, `web/js/${mod} exceeds 600 lines (${lineCount(src)})`);
    assert.ok(sw.includes(`'${mod}'`), `web/pwa/sw.js missing '${mod}'`);
    assert.doesNotMatch(src, /\.(?:innerHTML|outerHTML|insertAdjacentHTML)\b/, `${mod} must not inject raw HTML`);
    assert.equal(emojiRe.test(src), false, `${mod} must not contain emojis`);
  }
  assert.doesNotMatch(read('web/js/levels-cascade-pure.js'), /from\s+['"]\.\/levels-panel\.js['"]/);
  assert.doesNotMatch(read('web/js/levels-panel.js'), /from\s+['"]\.\/plans\.js['"]/);

  const html = read('web/index.html');
  const cssSrc = read('web/css/levels-panel.css');
  assert.ok(lineCount(cssSrc) <= 500, `web/css/levels-panel.css exceeds 500 lines (${lineCount(cssSrc)})`);
  assert.ok(html.includes('/static/css/levels-panel.css'), 'web/index.html missing levels-panel.css');
  const cleaned = stripCssComments(cssSrc);
  assert.doesNotMatch(cleaned, /#[0-9a-f]{3,8}\b|\b(?:rgba?|hsla?)\(\s*[\d.]/i, 'levels-panel.css must use tokens only');
  assert.doesNotMatch(cleaned, /(?<![\w-])color\s*:\s*var\(--chart-/, 'levels-panel.css must never use --chart-* on text color');
  assert.equal(emojiRe.test(cssSrc), false, 'levels-panel.css must not contain emojis');

  for (const key of [
    'levels.order_sub', 'levels.tier_free_unmeasured', 'levels.max_lock',
    'levels.sec_active', 'levels.sec_excluded', 'levels.badge_saturated',
    'levels.badge_cooldown', 'levels.badge_unmeasured', 'levels.honest_note',
  ]) {
    assert.ok(DICT.fr[key], `missing FR key ${key}`);
    assert.ok(DICT.en[key], `missing EN key ${key}`);
    assert.equal(emojiRe.test(DICT.fr[key]), false);
    assert.equal(emojiRe.test(DICT.en[key]), false);
  }
});
