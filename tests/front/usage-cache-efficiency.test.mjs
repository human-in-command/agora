// Unit tests for the cache efficiency additions to the Consumption screen (#823):
// the cold-reload signal, the status-tag enrichment for the filter bar, and the
// per-(tool, provider) aggregation of the server-computed `cache_efficiency` blocks
// (usage-cache-pure.js — no DOM, no network).
//
// COMMAND (from the repository root):
//   node --test tests/front/usage-cache-efficiency.test.mjs

import test from 'node:test';
import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const P = await import(fileURLToPath(new URL('../../web/js/usage-cache-pure.js', import.meta.url)));

const eff = (over = {}) => ({
  prompt_tokens: 0, uncached_tokens: 0, cache_read_tokens: 0, hit_rate_pct: null,
  active_uncached_tokens: 0, startup_uncached_tokens: 0,
  cold_reload_tokens: 0, cold_reload_events: 0, cold_reload_share_pct: null,
  gap_active: { events: 0, uncached_tokens: 0, cache_read_tokens: 0, hit_rate_pct: null },
  gap_5_30m: { events: 0, uncached_tokens: 0, cache_read_tokens: 0, hit_rate_pct: null },
  gap_30_60m: { events: 0, uncached_tokens: 0, cache_read_tokens: 0, hit_rate_pct: null },
  gap_over_60m: { events: 0, uncached_tokens: 0, cache_read_tokens: 0, hit_rate_pct: null },
  ...over,
});
const ses = (id, over = {}) => ({ id, tool: 'claude-code', provider: 'anthropic', cache_efficiency: null, ...over });

// -- cold reload signal ----------------------------------------------------------

test('sessionColdReloadSignal: non-null only with events and wasted tokens', () => {
  const sig = P.sessionColdReloadSignal(ses(1, {
    cache_efficiency: eff({ cold_reload_tokens: 180_000, cold_reload_events: 2, cold_reload_share_pct: 34.2, hit_rate_pct: 71.5 }),
  }));
  assert.deepEqual(sig, { tokens: 180_000, events: 2, sharePct: 34.2, hitRatePct: 71.5 });
  assert.equal(P.sessionColdReloadSignal(ses(1)), null);
  assert.equal(P.sessionColdReloadSignal(ses(1, { cache_efficiency: eff() })), null);
  assert.equal(P.sessionColdReloadSignal(ses(1, { cache_efficiency: eff({ cold_reload_events: 2 }) })), null);
  assert.equal(P.sessionColdReloadSignal(ses(1, { cache_efficiency: eff({ cold_reload_tokens: 180_000 }) })), null);
  assert.equal(P.sessionColdReloadSignal(null), null);
});

test('sessionColdReloadSignal: works without cache_write (Gemini/GLM/OpenCode/Codex)', () => {
  // The signal reads the server-computed counters only; a tool that never writes cache
  // still gets flagged when the server saw cold reloads on its uncached inputs.
  const sig = P.sessionColdReloadSignal(ses(1, {
    tool: 'gemini', provider: 'google', cache_write: 0,
    cache_efficiency: eff({ cold_reload_tokens: 60_000, cold_reload_events: 1 }),
  }));
  assert.ok(sig && sig.tokens === 60_000);
});

// -- status tags -----------------------------------------------------------------

test('sessionStatusTagsWithCache adds cold_reload and anomaly without duplicating', () => {
  const cold = ses(1, { cache_efficiency: eff({ cold_reload_tokens: 10, cold_reload_events: 1 }) });
  assert.deepEqual(P.sessionStatusTagsWithCache(cold, ['open']), ['open', 'cold_reload', 'anomaly']);
  assert.deepEqual(P.sessionStatusTagsWithCache(cold, ['open', 'anomaly']), ['open', 'anomaly', 'cold_reload']);
  assert.deepEqual(P.sessionStatusTagsWithCache(cold, ['open', 'cold_reload']), ['open', 'cold_reload', 'anomaly']);
  assert.deepEqual(P.sessionStatusTagsWithCache(ses(2), ['ended']), ['ended']);
});

// -- aggregation -----------------------------------------------------------------

test('summarizeCacheEfficiency: continuous work has no cold waste', () => {
  const r = P.summarizeCacheEfficiency([ses(1, {
    cache_efficiency: eff({
      prompt_tokens: 1_000_000, uncached_tokens: 100_000, cache_read_tokens: 900_000,
      active_uncached_tokens: 100_000, hit_rate_pct: 90,
      gap_active: { events: 40, uncached_tokens: 100_000, cache_read_tokens: 900_000, hit_rate_pct: null },
    }),
  })]);
  assert.equal(r.total.hasData, true);
  assert.equal(r.total.sessions, 1);
  assert.equal(r.total.cold_reload_sessions, 0);
  assert.equal(r.total.cold_reload_tokens, 0);
  assert.equal(r.total.cold_reload_share_pct, 0);
  assert.equal(r.total.hit_rate_pct, 90);
  assert.equal(r.byTool.length, 1);
  assert.equal(r.byTool[0].tone, 'ok');
  assert.equal(r.byTool[0].gap_active.hit_rate_pct, 90);
});

test('summarizeCacheEfficiency: a 5 m Cursor expiry and a 1 h Claude expiry aggregate', () => {
  const r = P.summarizeCacheEfficiency([
    ses(1, { tool: 'cursor', provider: 'cursor', cache_efficiency: eff({
      prompt_tokens: 400_000, uncached_tokens: 200_000, cache_read_tokens: 200_000,
      cold_reload_tokens: 120_000, cold_reload_events: 3, active_uncached_tokens: 80_000,
      gap_5_30m: { events: 3, uncached_tokens: 120_000, cache_read_tokens: 10_000, hit_rate_pct: null },
    }) }),
    ses(2, { tool: 'claude-code', provider: 'anthropic', cache_efficiency: eff({
      prompt_tokens: 2_000_000, uncached_tokens: 300_000, cache_read_tokens: 1_700_000,
      cold_reload_tokens: 200_000, cold_reload_events: 1, active_uncached_tokens: 100_000,
      gap_over_60m: { events: 1, uncached_tokens: 200_000, cache_read_tokens: 0, hit_rate_pct: null },
    }) }),
  ]);
  assert.equal(r.total.sessions, 2);
  assert.equal(r.total.cold_reload_sessions, 2);
  assert.equal(r.total.cold_reload_tokens, 320_000);
  // Global percentages recomputed on the summed counters.
  assert.equal(r.total.hit_rate_pct, Math.round((1_900_000 / 2_400_000) * 1000) / 10);
  assert.equal(r.total.cold_reload_share_pct, Math.round((320_000 / 500_000) * 1000) / 10);
  // Sorted by cold_reload_tokens desc: claude-code first.
  assert.deepEqual(r.byTool.map((t) => t.tool), ['claude-code', 'cursor']);
  assert.equal(r.byTool[0].gap_over_60m.hit_rate_pct, 0);
  assert.equal(r.byTool[1].gap_5_30m.hit_rate_pct, Math.round((10_000 / 130_000) * 1000) / 10);
});

test('summarizeCacheEfficiency: tones ok / warn / bad by cold share', () => {
  const mk = (share) => ses(1, { tool: `t${share}`, provider: 'p', cache_efficiency: eff({
    uncached_tokens: 100_000, cold_reload_tokens: share * 1000, cold_reload_events: 1,
  }) });
  const r = P.summarizeCacheEfficiency([mk(5), mk(15), mk(45)]);
  const tones = Object.fromEntries(r.byTool.map((t) => [t.tool, t.tone]));
  assert.equal(tones.t5, 'ok');
  assert.equal(tones.t15, 'warn');
  assert.equal(tones.t45, 'bad');
});

test('summarizeCacheEfficiency: no data stays hasData:false; server rows are the fallback', () => {
  const empty = P.summarizeCacheEfficiency([ses(1), ses(2, { cache_efficiency: null })]);
  assert.equal(empty.total.hasData, false);
  assert.deepEqual(empty.byTool, []);
  const fb = P.summarizeCacheEfficiency(null, [{ ...eff({
    tool: 'codex', provider: 'openai', sessions: 4, cold_reload_sessions: 1,
    uncached_tokens: 100_000, cold_reload_tokens: 40_000, cold_reload_events: 2,
  }) }]);
  assert.equal(fb.total.hasData, true);
  assert.equal(fb.total.sessions, 4);
  assert.equal(fb.total.cold_reload_share_pct, 40);
  assert.equal(fb.byTool[0].tone, 'bad');
});
